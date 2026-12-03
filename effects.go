package oneimage

import (
	"context"
	"image"
	"image/color"
	"math"
)

// Median replaces each sample by the median of the (2·radius+1)² window
// around it, radius 1 to 127, on the stored (straight) values of every
// channel including alpha. It is exact at every depth: 8- and 16-bit samples
// are ranked on a sliding two-level histogram. The default edge is
// [EdgeClamp]; a constant edge counts as zeros.
func Median(radius int, opts ...OpOption) Op {
	c := newOpConfig(opts)
	par := c.par
	e, eerr := filterEdgeParam(c, EdgeClamp)
	params := opParams(Param{"radius", radius}, Param{"edge", e.String()})
	if radius < 1 || radius > 127 {
		return filterFail("median", params, toneBad("radius must lie in 1..127"))
	}
	if eerr != nil {
		return filterFail("median", params, eerr)
	}
	return &filterOp{name: "median", params: params, cfg: c, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		wk, restore, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		w, h := wk.Rect.Dx(), wk.Rect.Dy()
		nc := wk.Format.Channels()
		planes := make([][]uint16, nc)
		for c := range planes {
			planes[c] = make([]uint16, w*h)
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				o := y*wk.Stride + x*nc
				for c := 0; c < nc; c++ {
					var v uint16
					switch wk.Format.Sample {
					case Uint8:
						v = uint16(wk.Pix8[o+c]) * 257
					case Uint16:
						v = wk.Pix16[o+c]
					default:
						v = uint16(toneClamp(float64(wk.PixF[o+c]))*65535 + 0.5)
					}
					planes[c][y*w+x] = v
				}
			}
		}
		out := NewPixmap(image.Rect(0, 0, w, h), wk.Format)
		for c := 0; c < nc; c++ {
			m := effectMedianPlane(ctx, par, planes[c], w, h, radius, e)
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					o := y*out.Stride + x*nc + c
					v := m[y*w+x]
					switch wk.Format.Sample {
					case Uint8:
						out.Pix8[o] = uint8(v / 257)
					case Uint16:
						out.Pix16[o] = v
					default:
						out.PixF[o] = float32(v) / 65535
					}
				}
			}
		}
		return restore(out)
	}}
}

func effectMedianPlane(ctx context.Context, par int, a []uint16, w, h, r int, e Edge) []uint16 {
	out := make([]uint16, w*h)
	span := 2*r + 1
	total := int32(span * span)
	k := total / 2
	opRows(ctx, h, resizeWorkers(par, h, int64(w)*int64(h)*int64(span)*2), func(lo, hi int) {
		fine := make([]int32, 65536)
		coarse := make([]int32, 256)
		rows := make([]int, span)
		for y := lo; y < hi; y++ {
			clear(fine)
			clear(coarse)
			for j := range rows {
				rows[j] = filtIndex(y+j-r, h, e)
			}
			add := func(col int, sign int32) {
				sx := filtIndex(col, w, e)
				for _, ry := range rows {
					var v uint16
					if ry >= 0 && sx >= 0 {
						v = a[ry*w+sx]
					}
					fine[v] += sign
					coarse[v>>8] += sign
				}
			}
			for dx := -r; dx <= r; dx++ {
				add(dx, 1)
			}
			for x := 0; x < w; x++ {
				if x > 0 {
					add(x-1-r, -1)
					add(x+r, 1)
				}
				var cum int32
				b := 0
				for ; b < 256; b++ {
					if cum+coarse[b] > k {
						break
					}
					cum += coarse[b]
				}
				v := b << 8
				for ; v < 65536; v++ {
					if cum+fine[v] > k {
						break
					}
					cum += fine[v]
				}
				out[y*w+x] = uint16(v)
			}
		}
	})
	return out
}

// Pixelate replaces each size-by-size block (size 1 or more) by the sample at
// its centre, (block start + size/2, clamped to the image), keeping the
// stored format. Size 1 returns the image unchanged.
func Pixelate(size int) Op {
	params := opParams(Param{"size", size})
	if size < 1 {
		return filterFail("pixelate", params, toneBad("size must be at least 1"))
	}
	return &filterOp{name: "pixelate", params: params, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		if size == 1 {
			return p, nil
		}
		w, h := p.Rect.Dx(), p.Rect.Dy()
		nc := p.Format.Channels()
		out := NewPixmap(image.Rect(0, 0, w, h), p.Format)
		for y := 0; y < h; y++ {
			sy := min((y/size)*size+size/2, h-1)
			for x := 0; x < w; x++ {
				sx := min((x/size)*size+size/2, w-1)
				so, do := sy*p.Stride+sx*nc, y*out.Stride+x*nc
				switch {
				case p.Pix8 != nil:
					copy(out.Pix8[do:do+nc], p.Pix8[so:so+nc])
				case p.Pix16 != nil:
					copy(out.Pix16[do:do+nc], p.Pix16[so:so+nc])
				default:
					copy(out.PixF[do:do+nc], p.PixF[so:so+nc])
				}
			}
		}
		return out, nil
	}}
}

// OilPaint paints with an oil brush: in the brushSize-square window around
// each pixel (1..255, shifted so it is centred; clamped at the edges) pixels
// are binned by their mean 8-bit intensity into levels bins (1..1024), and
// the pixel becomes the average colour of the fullest bin (the brightest of
// equally full bins). Alpha is unchanged.
func OilPaint(levels, brushSize int) Op {
	params := opParams(Param{"levels", levels}, Param{"brush_size", brushSize})
	if levels < 1 || levels > 1024 || brushSize < 1 || brushSize > 255 {
		return filterFail("oil_paint", params, toneBad("oil paint argument out of range"))
	}
	return &filterOp{name: "oil_paint", params: params, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		wk, restore, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		planes, w, h := toneChannelPlanes(wk)
		bins := make([]int32, w*h)
		var col [3][]int32
		for c := range col {
			col[c] = make([]int32, w*h)
		}
		for i := range bins {
			var s float64
			for c := 0; c < 3; c++ {
				v := math.Floor(planes[c][i]*255 + 0.5)
				col[c][i] = int32(v)
				s += v
			}
			inten := s / 3
			bins[i] = int32(math.Min(math.Floor(inten/255*float64(levels-1)+0.5), float64(levels-1)))
		}
		res := [3][]float64{make([]float64, w*h), make([]float64, w*h), make([]float64, w*h)}
		r0 := brushSize / 2
		opRows(ctx, h, resizeWorkers(0, h, int64(w)*int64(h)*int64(brushSize)), func(lo, hi int) {
			cnt := make([]int32, levels)
			sum := make([][3]int32, levels)
			rows := make([]int, brushSize)
			for y := lo; y < hi; y++ {
				clear(cnt)
				clear(sum)
				for j := range rows {
					rows[j] = min(max(y-r0+j, 0), h-1)
				}
				add := func(cx int, sign int32) {
					cx = min(max(cx, 0), w-1)
					for _, ry := range rows {
						i := ry*w + cx
						b := bins[i]
						cnt[b] += sign
						sum[b][0] += sign * col[0][i]
						sum[b][1] += sign * col[1][i]
						sum[b][2] += sign * col[2][i]
					}
				}
				for i := 0; i < brushSize; i++ {
					add(i-r0, 1)
				}
				for x := 0; x < w; x++ {
					if x > 0 {
						add(x-1-r0, -1)
						add(x-r0+brushSize-1, 1)
					}
					best := 0
					for b := 1; b < levels; b++ {
						if cnt[b] >= cnt[best] {
							best = b
						}
					}
					n := float64(cnt[best])
					for c := 0; c < 3; c++ {
						res[c][y*w+x] = float64(sum[best][c]) / n / 255
					}
				}
			}
		})
		return restore(filterFromPlanes(wk.Format, w, h, [4][]float64{res[0], res[1], res[2], planes[3]}))
	}}
}

// effectBlendOver blends colour c over every pixel with per-pixel strength
// amt(x, y) in 0..1, source-over on stored straight values. A gray image takes
// the colour's luma.
func effectBlendOver(ctx context.Context, par int, p *Pixmap, c color.Color, amt func(x, y int) float64) (*Pixmap, error) {
	wk, restore, err := toneWorking(p)
	if err != nil {
		return nil, err
	}
	r, g, b, a := opNRGBA(c)
	col := [3]float64{float64(r) / 255, float64(g) / 255, float64(b) / 255}
	if wk.Format.Model == Gray {
		y := toneLuma709(col[0], col[1], col[2])
		col = [3]float64{y, y, y}
	}
	w, h := wk.Rect.Dx(), wk.Rect.Dy()
	out := NewPixmap(image.Rect(0, 0, w, h), wk.Format)
	opRows(ctx, h, resizeWorkers(par, h, int64(w)*int64(h)*8), func(lo, hi int) {
		buf := make([][4]float64, w)
		for y := lo; y < hi; y++ {
			toneLoad(wk, y, buf)
			for x := range buf {
				px := &buf[x]
				sa := float64(a) / 255 * amt(x, y)
				da := px[3]
				oa := sa + da*(1-sa)
				for k := 0; k < 3; k++ {
					if oa > 0 {
						px[k] = (col[k]*sa + px[k]*da*(1-sa)) / oa
					} else {
						px[k] = 0
					}
				}
				px[3] = oa
			}
			toneStore(out, y, buf)
		}
	})
	return restore(out)
}

func effectArea(c *opConfig, w, h int) image.Rectangle {
	if c.x.area.Empty() {
		return image.Rect(0, 0, w, h)
	}
	return c.x.area
}

// Vignette darkens (or tints) the edges: colour c is blended over each pixel
// with strength min(1, 0.9·d/|(rx, ry)|), d being the distance from the centre
// of the area. radiusX and radiusY default to half the area's width and
// height (a value of 0 means the default; negative values fail). The area is
// set with [WithArea] (default the whole image); nothing changes outside it.
func Vignette(c color.Color, radiusX, radiusY float64, opts ...OpOption) Op {
	cfg := newOpConfig(opts)
	par := cfg.par
	if c == nil {
		c = color.NRGBA{A: 255}
	}
	ar := cfg.x.area
	params := opParams(Param{"color", opColorParam(c, [4]int{0, 0, 0, 255})}, Param{"radius_x", radiusX}, Param{"radius_y", radiusY},
		Param{"area", []int{ar.Min.X, ar.Min.Y, ar.Dx(), ar.Dy()}})
	if radiusX < 0 || radiusY < 0 || !opFinite(radiusX, radiusY) {
		return filterFail("vignette", params, toneBad("radius must not be negative"))
	}
	return &filterOp{name: "vignette", params: params, cfg: cfg, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		a := effectArea(cfg, p.Rect.Dx(), p.Rect.Dy())
		cx, cy := a.Min.X+a.Dx()/2, a.Min.Y+a.Dy()/2
		rx, ry := radiusX, radiusY
		if rx == 0 {
			rx = float64(a.Dx()) / 2
		}
		if ry == 0 {
			ry = float64(a.Dy()) / 2
		}
		norm := math.Hypot(rx, ry)
		return effectBlendOver(ctx, par, p, c, func(x, y int) float64 {
			if !(image.Point{x, y}.In(a)) {
				return 0
			}
			return toneClamp(0.9 * math.Hypot(float64(x-cx), float64(y-cy)) / norm)
		})
	}}
}

// Glow lays a soft spot of colour c over the centre of the area: strength
// max(0, 1 − 0.95·d/radius), radius defaulting to (and limited by) half the
// area's width. [WithArea] sets the area (default the whole image); nothing
// changes outside it.
func Glow(c color.Color, radius float64, opts ...OpOption) Op {
	cfg := newOpConfig(opts)
	par := cfg.par
	if c == nil {
		c = color.NRGBA{A: 255}
	}
	ar := cfg.x.area
	params := opParams(Param{"color", opColorParam(c, [4]int{0, 0, 0, 255})}, Param{"radius", radius},
		Param{"area", []int{ar.Min.X, ar.Min.Y, ar.Dx(), ar.Dy()}})
	if radius < 0 || !opFinite(radius) {
		return filterFail("glow", params, toneBad("radius must not be negative"))
	}
	return &filterOp{name: "glow", params: params, cfg: cfg, run: func(ctx context.Context, p *Pixmap) (*Pixmap, error) {
		a := effectArea(cfg, p.Rect.Dx(), p.Rect.Dy())
		cx, cy := a.Min.X+a.Dx()/2, a.Min.Y+a.Dy()/2
		rad := radius
		if rad == 0 {
			rad = float64(a.Dx()) / 2
		}
		rad = math.Min(rad, float64(a.Dx())/2)
		return effectBlendOver(ctx, par, p, c, func(x, y int) float64 {
			if !(image.Point{x, y}.In(a)) || rad <= 0 {
				return 0
			}
			return toneClamp(1 - 0.95*math.Hypot(float64(x-cx), float64(y-cy))/rad)
		})
	}}
}

// composedOp runs several operations as one named step.
type composedOp struct {
	name string
	ops  []Op
}

func (o *composedOp) Name() string    { return o.name }
func (o *composedOp) Params() []Param { return nil }
func (o *composedOp) Apply(img *Image) (*Image, error) {
	return Apply(img, o.ops...)
}

// Lomograph gives the saturated, vignetted look of a toy camera: a colour
// matrix that lifts red and green, then a [Vignette] tinted (0, 10, 0).
func Lomograph() Op {
	m := colorMatrixFromRows([3][3]float64{{1.5, 0, 0}, {0, 1.45, 0}, {0, 0, 1.16}}, [3]float64{-0.1, -0.05, -0.05})
	return &composedOp{name: "lomograph", ops: []Op{
		toneMatrixOp("apply_color_matrix", nil, m, false),
		Vignette(color.NRGBA{0, 10, 0, 255}, 0, 0),
	}}
}

// Polaroid gives the faded, warm look of an instant print: a colour matrix, a
// [Vignette] tinted (102, 34, 0) and a [Glow] of (255, 153, 102) at half
// alpha reaching a quarter of the width.
func Polaroid() Op {
	m := colorMatrixFromRows([3][3]float64{{1.438, -0.062, -0.062}, {-0.122, 1.378, -0.122}, {-0.016, -0.016, 1.483}}, [3]float64{-0.03, 0.05, -0.02})
	return &polaroidOp{m: m}
}

type polaroidOp struct{ m ColorMatrix }

func (o *polaroidOp) Name() string    { return "polaroid" }
func (o *polaroidOp) Params() []Param { return nil }
func (o *polaroidOp) Apply(img *Image) (*Image, error) {
	return Apply(img,
		toneMatrixOp("apply_color_matrix", nil, o.m, false),
		Vignette(color.NRGBA{102, 34, 0, 255}, 0, 0),
		Glow(color.NRGBA{255, 153, 102, 128}, float64(img.Width())/4))
}
