package oneimage

import (
	"context"
	"image"
	"math"
)

// filterOp is an operation that maps each frame's pixmap through run.
type filterOp struct {
	name   string
	params []Param
	err    error
	run    func(ctx context.Context, p *Pixmap) (*Pixmap, error)
	cfg    *opConfig // the options the op was built with, for Describe
}

func (o *filterOp) Name() string    { return o.name }
func (o *filterOp) Params() []Param { return o.params }
func (o *filterOp) Apply(img *Image) (*Image, error) {
	if o.err != nil {
		return nil, o.err
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) { return o.run(imgCtx(img), p) })
}

func filterFail(name string, params []Param, err error) *filterOp {
	return &filterOp{name: name, params: params, err: err}
}

func filterEdgeParam(c *opConfig, def Edge) (Edge, error) {
	e := c.edgeOr(def)
	return e, filtCheckEdge(e)
}

// GaussianBlur blurs with a Gaussian of standard deviation sigma (pixels, 0 or
// more) along x and, with [WithSigmaY], a different one along y; a sigma of 0
// leaves its axis alone. The kernel reaches ceil(3·sigma) pixels. The default
// space is linear light with premultiplied alpha ([WithLinear] changes it);
// the default edge is [EdgeClamp] ([WithEdge]: clamp, mirror or constant; wrap
// is refused). A kernel wider than the image is folded back onto it. A blur
// whose tables would exceed about 64 million weights fails with [ErrLimit].
func GaussianBlur(sigma float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	par := c.par
	lin := c.linearOr(true)
	sy := sigma
	if c.x.sigmaYSet {
		sy = c.x.sigmaY
	}
	e, eerr := filterEdgeParam(c, EdgeClamp)
	params := opParams(Param{"sigma", sigma}, Param{"sigma_y", sy}, Param{"linear", lin}, Param{"edge", e.String()})
	if !(sigma >= 0 && sy >= 0) || !opFinite(sigma, sy) {
		return filterFail("gaussian_blur", params, toneBad("sigma must not be negative"))
	}
	if eerr != nil {
		return filterFail("gaussian_blur", params, eerr)
	}
	return &filterOp{name: "gaussian_blur", params: params, cfg: c, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		if sigma == 0 && sy == 0 {
			return p, nil
		}
		var kx, ky []float64
		if sigma > 0 {
			kx = filtGaussKernel(sigma)
		}
		if sy > 0 {
			ky = filtGaussKernel(sy)
		}
		return filterRun(ctx, par, p, lin, func(pl *filtPlane) (*filtPlane, error) { return filtSeparable(ctx, par, pl, kx, ky, e) })
	}}
}

func filterRun(ctx context.Context, par int, p *Pixmap, lin bool, fn func(*filtPlane) (*filtPlane, error)) (*Pixmap, error) {
	pl, back, err := filtLoad(ctx, par, p, lin)
	if err != nil {
		return nil, err
	}
	out, err := fn(pl)
	if err != nil {
		return nil, err
	}
	return back(out)
}

// BoxBlur blurs with a box of 2·radius+1 pixels along each axis, radius 1 to
// 4096. Space and edge options are those of [GaussianBlur].
func BoxBlur(radius int, opts ...OpOption) Op {
	c := newOpConfig(opts)
	par := c.par
	lin := c.linearOr(true)
	e, eerr := filterEdgeParam(c, EdgeClamp)
	params := opParams(Param{"radius", radius}, Param{"linear", lin}, Param{"edge", e.String()})
	if radius < 1 || radius > 4096 {
		return filterFail("box_blur", params, toneBad("radius must lie in 1..4096"))
	}
	if eerr != nil {
		return filterFail("box_blur", params, eerr)
	}
	k := make([]float64, 2*radius+1)
	for i := range k {
		k[i] = 1 / float64(len(k))
	}
	return &filterOp{name: "box_blur", params: params, cfg: c, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		return filterRun(ctx, par, p, lin, func(pl *filtPlane) (*filtPlane, error) { return filtSeparable(ctx, par, pl, k, k, e) })
	}}
}

// Sharpen sharpens with an unsharp mask: each colour value moves away from
// its Gaussian blur (standard deviation radius) by amount times the
// difference; differences smaller than threshold (0..1) are left alone. Alpha
// is unchanged and colour stays within [0, alpha]. Options as [GaussianBlur]
// (default space linear light).
func Sharpen(amount, radius, threshold float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	par := c.par
	lin := c.linearOr(true)
	e, eerr := filterEdgeParam(c, EdgeClamp)
	params := opParams(Param{"amount", amount}, Param{"radius", radius}, Param{"threshold", threshold}, Param{"linear", lin}, Param{"edge", e.String()})
	if !(radius >= 0 && threshold >= 0 && threshold <= 1) || !opFinite(amount, radius) {
		return filterFail("sharpen", params, toneBad("sharpen argument out of range"))
	}
	if eerr != nil {
		return filterFail("sharpen", params, eerr)
	}
	return &filterOp{name: "sharpen", params: params, cfg: c, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		return filterRun(ctx, par, p, lin, func(pl *filtPlane) (*filtPlane, error) {
			var k []float64
			if radius > 0 {
				k = filtGaussKernel(radius)
			}
			bl, err := filtSeparable(ctx, par, pl, k, k, e)
			if err != nil {
				return nil, err
			}
			nc, cc := pl.spec.nc, pl.spec.cc
			out := newFiltPlane(pl.w, pl.h, pl.spec)
			amt, thr := float32(amount), float32(threshold)
			opRows(ctx, pl.h, resizeWorkers(par, pl.h, int64(pl.w)*int64(pl.h)), func(lo, hi int) {
				for y := lo; y < hi; y++ {
					s, b, d := pl.row(y), bl.row(y), out.row(y)
					for i := 0; i < pl.w; i++ {
						a := float32(1)
						if pl.spec.alpha {
							a = s[i*nc+nc-1]
							d[i*nc+nc-1] = a
						}
						for ch := 0; ch < cc; ch++ {
							v := s[i*nc+ch]
							diff := v - b[i*nc+ch]
							if diff < 0 {
								diff = -diff
							}
							if diff >= thr {
								v += amt * (s[i*nc+ch] - b[i*nc+ch])
							}
							if v < 0 {
								v = 0
							} else if v > a {
								v = a
							}
							d[i*nc+ch] = v
						}
					}
				}
			})
			return out, nil
		})
	}}
}

// GaussianSharpen sharpens with a two-pass kernel (twice the identity minus a
// Gaussian of standard deviation sigma, 0..42). The first pass is clamped to
// the valid range before the second. A sigma of 0 returns the image
// unchanged. The default space is the stored values and the default edge
// [EdgeClamp].
func GaussianSharpen(sigma float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	par := c.par
	lin := c.linearOr(false)
	e, eerr := filterEdgeParam(c, EdgeClamp)
	params := opParams(Param{"sigma", sigma}, Param{"linear", lin}, Param{"edge", e.String()})
	if !(sigma >= 0 && sigma <= 42) {
		return filterFail("gaussian_sharpen", params, toneBad("sigma must lie in 0..42"))
	}
	if eerr != nil {
		return filterFail("gaussian_sharpen", params, eerr)
	}
	return &filterOp{name: "gaussian_sharpen", params: params, cfg: c, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		if sigma == 0 {
			return p, nil
		}
		k := filtGaussKernel(sigma)
		for i := range k {
			k[i] = -k[i]
		}
		k[len(k)/2] += 2
		return filterRun(ctx, par, p, lin, func(pl *filtPlane) (*filtPlane, error) {
			a, err := filtSeparable(ctx, par, pl, k, nil, e)
			if err != nil {
				return nil, err
			}
			for i, v := range a.pix {
				a.pix[i] = resizeClamp01(v)
			}
			return filtSeparable(ctx, par, a, nil, k, e)
		})
	}}
}

// Convolve correlates the image with kernel (rows of equal odd length, an odd
// number of rows; the kernel is not flipped), divides by divisor (0 means the
// sum of the weights, or 1 when that is 0) and adds offset to each colour
// channel (of the premultiplied plane). Alpha is convolved too and clamped.
// Defaults: linear light, [EdgeClamp].
func Convolve(kernel [][]float64, divisor, offset float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	par := c.par
	lin := c.linearOr(true)
	e, eerr := filterEdgeParam(c, EdgeClamp)
	flat := []float64{}
	for _, r := range kernel {
		flat = append(flat, r...)
	}
	params := opParams(Param{"kernel", flat}, Param{"divisor", divisor}, Param{"offset", offset}, Param{"linear", lin}, Param{"edge", e.String()})
	ok := len(kernel) > 0 && len(kernel)%2 == 1 && len(kernel[0])%2 == 1
	var sum float64
	for _, r := range kernel {
		if len(r) != len(kernel[0]) {
			ok = false
		}
		for _, v := range r {
			if !opFinite(v) {
				ok = false
			}
			sum += v
		}
	}
	if !ok || !opFinite(divisor, offset) {
		return filterFail("convolve", params, toneBad("the kernel needs odd sizes and finite weights"))
	}
	if eerr != nil {
		return filterFail("convolve", params, eerr)
	}
	div := divisor
	if div == 0 {
		div = sum
		if div == 0 {
			div = 1
		}
	}
	kern := make([][]float64, len(kernel))
	for i, r := range kernel {
		kern[i] = make([]float64, len(r))
		for j, v := range r {
			kern[i][j] = v / div
		}
	}
	return &filterOp{name: "convolve", params: params, cfg: c, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		return filterRun(ctx, par, p, lin, func(pl *filtPlane) (*filtPlane, error) {
			out := filtCorrelate(ctx, par, pl, kern, e)
			if offset != 0 {
				nc, cc := pl.spec.nc, pl.spec.cc
				for i := 0; i < len(out.pix); i += nc {
					for ch := 0; ch < cc; ch++ {
						out.pix[i+ch] += float32(offset)
					}
				}
			}
			return out, nil
		})
	}}
}

// BokehBlur blurs with a disc-shaped aperture of the given radius (1..255
// pixels), the look of an out-of-focus lens. components (1..6) is the number
// of kernel components of the aperture model; the disc here is evaluated
// directly, so it only has to lie in range. Colour is raised to gamma (above
// 0, up to 8) before averaging and lowered afterwards, so bright spots bloom;
// a gamma of 1 is a plain disc average. Alpha is blurred like colour; the
// default edge is [EdgeClamp] and the work is on stored values.
func BokehBlur(radius, components int, gamma float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	par := c.par
	e, eerr := filterEdgeParam(c, EdgeClamp)
	params := opParams(Param{"radius", radius}, Param{"components", components}, Param{"gamma", gamma}, Param{"edge", e.String()})
	if radius < 1 || radius > 255 || components < 1 || components > 6 || !(gamma > 0 && gamma <= 8) {
		return filterFail("bokeh_blur", params, toneBad("bokeh blur argument out of range"))
	}
	if eerr != nil {
		return filterFail("bokeh_blur", params, eerr)
	}
	return &filterOp{name: "bokeh_blur", params: params, cfg: c, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		return filterRun(ctx, par, p, false, func(pl *filtPlane) (*filtPlane, error) { return filtBokeh(ctx, par, pl, radius, gamma, e), nil })
	}}
}

// filtBokeh averages a disc with horizontal prefix sums: every row of the disc
// is one chord.
func filtBokeh(ctx context.Context, par int, pl *filtPlane, r int, gamma float64, e Edge) *filtPlane {
	nc := pl.spec.nc
	w, h := pl.w, pl.h
	cc := pl.spec.cc
	// Chord half-widths of the disc of radius r (pixel centres within r).
	half := make([]int, 2*r+1)
	var total float64
	for j := -r; j <= r; j++ {
		half[j+r] = int(math.Floor(math.Sqrt(float64(r*r - j*j))))
		total += float64(2*half[j+r] + 1)
	}
	// Prefix sums per row over the padded span [-r, w+r), in float64, of the
	// gamma-raised premultiplied values.
	pw := w + 2*r
	pre := make([][]float64, h)
	opRows(ctx, h, resizeWorkers(par, h, int64(w)*int64(h)*2), func(lo, hi int) {
		for y := lo; y < hi; y++ {
			s := pl.row(y)
			p := make([]float64, (pw+1)*nc)
			for x := 0; x < pw; x++ {
				sx := filtIndex(x-r, w, e)
				for ch := 0; ch < nc; ch++ {
					var v float64
					if sx >= 0 {
						v = float64(s[sx*nc+ch])
						if ch < cc || !pl.spec.alpha {
							v = math.Pow(math.Max(v, 0), gamma)
						}
					}
					p[(x+1)*nc+ch] = p[x*nc+ch] + v
				}
			}
			pre[y] = p
		}
	})
	dst := newFiltPlane(w, h, pl.spec)
	inv := 1 / total
	opRows(ctx, h, resizeWorkers(par, h, int64(w)*int64(h)*int64(2*r+1)), func(lo, hi int) {
		acc := make([]float64, nc)
		for y := lo; y < hi; y++ {
			d := dst.row(y)
			ys := make([][]float64, 2*r+1)
			for j := -r; j <= r; j++ {
				if sy := filtIndex(y+j, h, e); sy >= 0 {
					ys[j+r] = pre[sy]
				}
			}
			for x := 0; x < w; x++ {
				for ch := range acc {
					acc[ch] = 0
				}
				for j := range ys {
					p := ys[j]
					if p == nil {
						continue
					}
					hw := half[j]
					a, b := (x+r-hw)*nc, (x+r+hw+1)*nc
					for ch := 0; ch < nc; ch++ {
						acc[ch] += p[b+ch] - p[a+ch]
					}
				}
				for ch := 0; ch < nc; ch++ {
					v := acc[ch] * inv
					if ch < cc || !pl.spec.alpha {
						v = math.Pow(math.Max(v, 0), 1/gamma)
					}
					d[x*nc+ch] = float32(v)
				}
			}
		}
	})
	return dst
}

// EdgeDetector selects the kernel of [DetectEdges].
type EdgeDetector uint8

// The detectors. The gradient kinds (Sobel, Prewitt, Scharr, Roberts cross,
// Kayyali) combine two kernels as the square root of the sum of squares; the
// Laplacians use one kernel; Kirsch and Robinson take the largest response of
// eight compass kernels.
const (
	EdgeSobel EdgeDetector = iota
	EdgePrewitt
	EdgeScharr
	EdgeRobertsCross
	EdgeKayyali
	EdgeLaplacian3x3
	EdgeLaplacian5x5
	EdgeLaplacianOfGaussian
	EdgeKirsch
	EdgeRobinson
)

var edgeDetectorNames = []string{"sobel", "prewitt", "scharr", "roberts-cross", "kayyali", "laplacian3x3", "laplacian5x5",
	"laplacian-of-gaussian", "kirsch", "robinson"}

// String returns the name of the EdgeDetector, spelled as its text form and Parse function read it.
func (d EdgeDetector) String() string { return opEnumName(edgeDetectorNames, int(d), "EdgeDetector") }

// ParseEdgeDetector reads a detector name as String writes it.
func ParseEdgeDetector(s string) (EdgeDetector, error) {
	i, err := opEnumParse("edge detector", s, edgeDetectorNames)
	return EdgeDetector(i), err
}

func filterTranspose(k [][]float64) [][]float64 {
	t := make([][]float64, len(k[0]))
	for i := range t {
		t[i] = make([]float64, len(k))
		for j := range k {
			t[i][j] = k[j][i]
		}
	}
	return t
}

func filterCompass(vals [8]float64) [][][]float64 {
	ring := [8][2]int{{-1, -1}, {0, -1}, {1, -1}, {1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}}
	var out [][][]float64
	for s := 0; s < 8; s++ {
		k := [][]float64{{0, 0, 0}, {0, 0, 0}, {0, 0, 0}}
		for n, d := range ring {
			k[d[1]+1][d[0]+1] = vals[((n-s)%8+8)%8]
		}
		out = append(out, k)
	}
	return out
}

// filterEdgeKernels returns the kind ("mag", "one", "max") and kernels.
func filterEdgeKernels(d EdgeDetector) (string, [][][]float64) {
	fill := func(n int, v, centre float64) [][]float64 {
		k := make([][]float64, n)
		for i := range k {
			k[i] = make([]float64, n)
			for j := range k[i] {
				k[i][j] = v
			}
		}
		k[n/2][n/2] = centre
		return k
	}
	switch d {
	case EdgePrewitt:
		gx := [][]float64{{-1, 0, 1}, {-1, 0, 1}, {-1, 0, 1}}
		return "mag", [][][]float64{gx, filterTranspose(gx)}
	case EdgeScharr:
		gx := [][]float64{{-3, 0, 3}, {-10, 0, 10}, {-3, 0, 3}}
		return "mag", [][][]float64{gx, filterTranspose(gx)}
	case EdgeRobertsCross:
		return "mag", [][][]float64{{{1, 0, 0}, {0, -1, 0}, {0, 0, 0}}, {{0, 1, 0}, {-1, 0, 0}, {0, 0, 0}}}
	case EdgeKayyali:
		return "mag", [][][]float64{{{6, 0, -6}, {0, 0, 0}, {-6, 0, 6}}, {{-6, 0, 6}, {0, 0, 0}, {6, 0, -6}}}
	case EdgeLaplacian3x3:
		return "one", [][][]float64{fill(3, -1, 8)}
	case EdgeLaplacian5x5:
		return "one", [][][]float64{fill(5, -1, 24)}
	case EdgeLaplacianOfGaussian:
		return "one", [][][]float64{{{0, 0, -1, 0, 0}, {0, -1, -2, -1, 0}, {-1, -2, 16, -2, -1}, {0, -1, -2, -1, 0}, {0, 0, -1, 0, 0}}}
	case EdgeKirsch:
		return "max", filterCompass([8]float64{5, 5, 5, -3, -3, -3, -3, -3})
	case EdgeRobinson:
		return "max", filterCompass([8]float64{1, 2, 1, 0, -1, -2, -1, 0})
	}
	gx := [][]float64{{-1, 0, 1}, {-2, 0, 2}, {-1, 0, 1}}
	return "mag", [][][]float64{gx, filterTranspose(gx)}
}

// filterCorrelate1 correlates a single float64 plane with a kernel.
func filterCorrelate1(ctx context.Context, par int, a []float64, w, h int, k [][]float64, e Edge) []float64 {
	kh, kw := len(k), len(k[0])
	cy, cx := kh/2, kw/2
	out := make([]float64, w*h)
	opRows(ctx, h, resizeWorkers(par, h, int64(w)*int64(h)*int64(kh*kw)), func(lo, hi int) {
		for y := lo; y < hi; y++ {
			for x := 0; x < w; x++ {
				var s float64
				for j := 0; j < kh; j++ {
					sy := filtIndex(y+j-cy, h, e)
					if sy < 0 {
						continue
					}
					for i := 0; i < kw; i++ {
						if k[j][i] == 0 {
							continue
						}
						if sx := filtIndex(x+i-cx, w, e); sx >= 0 {
							s += k[j][i] * a[sy*w+sx]
						}
					}
				}
				out[y*w+x] = s
			}
		}
	})
	return out
}

func filterEdgePlane(ctx context.Context, par int, a []float64, w, h int, d EdgeDetector, e Edge) []float64 {
	kind, ks := filterEdgeKernels(d)
	rs := make([][]float64, len(ks))
	for i, k := range ks {
		rs[i] = filterCorrelate1(ctx, par, a, w, h, k, e)
	}
	out := make([]float64, w*h)
	for i := range out {
		var v float64
		switch kind {
		case "mag":
			v = math.Sqrt(rs[0][i]*rs[0][i] + rs[1][i]*rs[1][i])
		case "one":
			v = rs[0][i]
		default:
			v = rs[0][i]
			for _, r := range rs[1:] {
				v = math.Max(v, r[i])
			}
		}
		out[i] = toneClamp(v)
	}
	return out
}

// toneChannelPlanes reads a working pixmap as float64 planes (r, g, b, a).
func toneChannelPlanes(p *Pixmap) (planes [4][]float64, w, h int) {
	w, h = p.Rect.Dx(), p.Rect.Dy()
	for c := range planes {
		planes[c] = make([]float64, w*h)
	}
	buf := make([][4]float64, w)
	for y := 0; y < h; y++ {
		toneLoad(p, y, buf)
		for x := range buf {
			for c := 0; c < 4; c++ {
				planes[c][y*w+x] = buf[x][c]
			}
		}
	}
	return
}

func filterFromPlanes(f PixelFormat, w, h int, planes [4][]float64) *Pixmap {
	out := NewPixmap(image.Rect(0, 0, w, h), f)
	buf := make([][4]float64, w)
	for y := 0; y < h; y++ {
		for x := range buf {
			for c := 0; c < 4; c++ {
				if planes[c] != nil {
					buf[x][c] = planes[c][y*w+x]
				}
			}
		}
		toneStore(out, y, buf)
	}
	return out
}

// DetectEdges finds edges with the chosen detector. With grayscale true (the
// default of the descriptor; pass false for per-channel) the 8-bit luma is
// filtered and the result is a gray image without alpha; with false each
// colour channel is filtered and alpha is kept. Responses are clamped to
// 0..1, so negative Laplacian responses read black. The default edge is
// [EdgeClamp].
func DetectEdges(detector EdgeDetector, grayscale bool, opts ...OpOption) Op {
	c := newOpConfig(opts)
	par := c.par
	e, eerr := filterEdgeParam(c, EdgeClamp)
	params := opParams(Param{"detector", detector.String()}, Param{"grayscale", grayscale}, Param{"edge", e.String()})
	if eerr != nil {
		return filterFail("detect_edges", params, eerr)
	}
	return &filterOp{name: "detect_edges", params: params, cfg: c, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		wk, restore, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		planes, w, h := toneChannelPlanes(wk)
		if grayscale {
			y := make([]float64, w*h)
			for i := range y {
				v := toneLuma709(planes[0][i], planes[1][i], planes[2][i])
				if wk.Format.Sample == Uint8 {
					v = math.Floor(v*255+0.5) / 255
				}
				y[i] = v
			}
			r := filterEdgePlane(ctx, par, y, w, h, detector, e)
			out := filterFromPlanes(PixelFormat{Gray, wk.Format.Sample, AlphaNone}, w, h, [4][]float64{r, r, r, nil})
			return out, nil
		}
		for ch := 0; ch < 3; ch++ {
			planes[ch] = filterEdgePlane(ctx, par, planes[ch], w, h, detector, e)
		}
		return restore(filterFromPlanes(wk.Format, w, h, planes))
	}}
}

// Sobel is the gray Sobel gradient magnitude of the luma: scale·√(gx²+gy²)/4,
// clamped to 1 (scale above 0, 1 by default in the descriptor). The result is
// a gray image without alpha. The default edge is [EdgeClamp].
func Sobel(scale float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	par := c.par
	e, eerr := filterEdgeParam(c, EdgeClamp)
	params := opParams(Param{"scale", scale}, Param{"edge", e.String()})
	if !(scale > 0 && opFinite(scale)) {
		return filterFail("sobel", params, toneBad("scale must be positive"))
	}
	if eerr != nil {
		return filterFail("sobel", params, eerr)
	}
	gx := [][]float64{{-1, 0, 1}, {-2, 0, 2}, {-1, 0, 1}}
	gy := filterTranspose(gx)
	return &filterOp{name: "sobel", params: params, cfg: c, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		wk, _, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		planes, w, h := toneChannelPlanes(wk)
		y := make([]float64, w*h)
		for i := range y {
			y[i] = toneLuma709(planes[0][i], planes[1][i], planes[2][i])
		}
		a, b := filterCorrelate1(ctx, par, y, w, h, gx, e), filterCorrelate1(ctx, par, y, w, h, gy, e)
		for i := range y {
			y[i] = math.Min(1, scale*math.Sqrt(a[i]*a[i]+b[i]*b[i])/4)
		}
		return filterFromPlanes(PixelFormat{Gray, wk.Format.Sample, AlphaNone}, w, h, [4][]float64{y, y, y, nil}), nil
	}}
}

func (o *filterOp) options() *opConfig { return o.cfg }
