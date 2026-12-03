package oneimage

import (
	"context"
	"encoding/binary"
	"image"
	"math"
	"sync"

	"recursiveai.org/go/oneimage/internal/resample"
)

// Transfer curves for linear-light work. Colour is decoded from sRGB with a
// table (exact for 8 and 16 bits) and encoded back through an interpolated
// table whose error is far below one 8-bit step.

const resizeEncSteps = 1 << 14

var (
	resizeLUTOnce sync.Once
	resizeLin8    [256]float32
	resizeID8     [256]float32
	resizeLin16   []float32
	resizeID16    []float32
	resizeEncTab  []float32
)

func resizeS2L(v float64) float64 {
	if v < 0 {
		return -resizeS2L(-v)
	}
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func resizeL2S(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

func resizeInitLUTs() {
	resizeLUTOnce.Do(func() {
		for i := range resizeLin8 {
			resizeLin8[i] = float32(resizeS2L(float64(i) / 255))
			resizeID8[i] = float32(float64(i) / 255)
		}
		resizeLin16 = make([]float32, 65536)
		resizeID16 = make([]float32, 65536)
		for i := range resizeLin16 {
			resizeLin16[i] = float32(resizeS2L(float64(i) / 65535))
			resizeID16[i] = float32(float64(i) / 65535)
		}
		resizeEncTab = make([]float32, resizeEncSteps+2)
		for i := range resizeEncTab {
			resizeEncTab[i] = float32(resizeL2S(math.Min(float64(i)/resizeEncSteps, 1)))
		}
	})
}

// resizeEncode maps linear light in 0..1 to the sRGB-encoded value.
func resizeEncode(v float32) float32 {
	x := v * resizeEncSteps
	i := int(x)
	f := x - float32(i)
	t := resizeEncTab[i : i+2 : i+2]
	return t[0] + (t[1]-t[0])*f
}

func resizeClamp01(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// resizeSpec describes the working form of one pixel format: nc interleaved
// float32 channels, colour first (premultiplied by alpha when alpha is set).
type resizeSpec struct {
	cc, nc int
	alpha  bool
	linear bool
}

func newResizeSpec(f PixelFormat, linear bool) resizeSpec {
	cc := f.Model.colorChannels()
	s := resizeSpec{cc: cc, nc: f.Channels(), alpha: f.HasAlpha()}
	s.linear = linear && (f.Model == Gray || f.Model == RGB)
	return s
}

// resizeStraight returns the form the engine works on: straight alpha, and
// 8-bit, 16-bit or float32 samples. ok is false when p already has it.
func resizeStraight(p *Pixmap) (*Pixmap, bool, error) {
	f := p.Format
	if f.Alpha != AlphaPremultiplied && f.Sample != Float16 {
		return p, false, nil
	}
	g := f
	if g.Alpha == AlphaPremultiplied {
		g.Alpha = AlphaStraight
	}
	if f.Sample == Uint8 && f.Alpha == AlphaPremultiplied && opaque8(p) {
		// Straight and premultiplied bytes are equal when alpha is 255
		// everywhere, so the same samples serve under the straight label.
		v := *p
		v.Format = g
		return &v, true, nil
	}
	if g.Sample == Float16 {
		g.Sample = Float32
	}
	q, err := p.Convert(g)
	return q, true, err
}

// resizeUnpack converts one row of a Uint8 or Uint16 pixmap to work form.
func resizeUnpack[T uint8 | uint16](row []T, lut []float32, amax float32, s resizeSpec, dst []float32) {
	nc := s.nc
	n := len(dst) / nc
	row = row[:n*nc]
	switch {
	case s.alpha && s.cc == 3:
		for i := 0; i < n; i++ {
			q := row[i*4 : i*4+4 : i*4+4]
			a := float32(q[3]) * amax
			d := dst[i*4 : i*4+4 : i*4+4]
			d[0] = lut[q[0]] * a
			d[1] = lut[q[1]] * a
			d[2] = lut[q[2]] * a
			d[3] = a
		}
	case !s.alpha && s.cc == 3:
		for i := 0; i < n; i++ {
			q := row[i*3 : i*3+3 : i*3+3]
			d := dst[i*3 : i*3+3 : i*3+3]
			d[0] = lut[q[0]]
			d[1] = lut[q[1]]
			d[2] = lut[q[2]]
		}
	case !s.alpha && s.cc == 1:
		for i, v := range row {
			dst[i] = lut[v]
		}
	case s.alpha && s.cc == 1:
		for i := 0; i < n; i++ {
			a := float32(row[i*2+1]) * amax
			dst[i*2] = lut[row[i*2]] * a
			dst[i*2+1] = a
		}
	default:
		for i := 0; i < n; i++ {
			a := float32(1)
			if s.alpha {
				a = float32(row[i*nc+nc-1]) * amax
			}
			for c := 0; c < s.cc; c++ {
				dst[i*nc+c] = lut[row[i*nc+c]] * a
			}
			if s.alpha {
				dst[i*nc+s.cc] = a
			}
		}
	}
}

// resizeUnpackF converts one row of a Float32 pixmap to work form.
func resizeUnpackF(row []float32, s resizeSpec, dst []float32) {
	nc := s.nc
	n := len(dst) / nc
	for i := 0; i < n; i++ {
		a := float32(1)
		if s.alpha {
			a = resizeClamp01(row[i*nc+nc-1])
		}
		for c := 0; c < s.cc; c++ {
			v := row[i*nc+c]
			if s.linear {
				v = float32(resizeS2L(float64(v)))
			}
			dst[i*nc+c] = v * a
		}
		if s.alpha {
			dst[i*nc+s.cc] = a
		}
	}
}

// resizePack converts a work row back into a row of the pixmap's format.
func resizePack[T uint8 | uint16](dst []T, w []float32, maxv float32, s resizeSpec) {
	nc := s.nc
	n := len(w) / nc
	dst = dst[:n*nc]
	for i := 0; i < n; i++ {
		q := w[i*nc : i*nc+nc : i*nc+nc]
		d := dst[i*nc : i*nc+nc : i*nc+nc]
		if s.alpha {
			a := resizeClamp01(q[nc-1])
			var inv float32
			if a > 0 {
				inv = 1 / a
			}
			for c := 0; c < s.cc; c++ {
				v := resizeClamp01(q[c] * inv)
				if s.linear {
					v = resizeEncode(v)
				}
				d[c] = T(v*maxv + 0.5)
			}
			d[nc-1] = T(a*maxv + 0.5)
			continue
		}
		for c := 0; c < s.cc; c++ {
			v := resizeClamp01(q[c])
			if s.linear {
				v = resizeEncode(v)
			}
			d[c] = T(v*maxv + 0.5)
		}
	}
}

func resizePackF(dst []float32, w []float32, s resizeSpec) {
	nc := s.nc
	n := len(w) / nc
	for i := 0; i < n; i++ {
		a := float32(1)
		if s.alpha {
			a = resizeClamp01(w[i*nc+nc-1])
		}
		var inv float32
		if a > 0 {
			inv = 1 / a
		}
		for c := 0; c < s.cc; c++ {
			v := resizeClamp01(w[i*nc+c] * inv)
			if s.linear {
				v = resizeEncode(v)
			}
			dst[i*nc+c] = v
		}
		if s.alpha {
			dst[i*nc+nc-1] = a
		}
	}
}

// resizeUnpackRow reads row y (in the pixmap's coordinates) into work form.
func resizeUnpackRow(p *Pixmap, y int, s resizeSpec, dst []float32) {
	switch p.Format.Sample {
	case Uint8:
		lut := resizeID8[:]
		if s.linear {
			lut = resizeLin8[:]
		}
		resizeUnpack(p.Row8(y), lut, 1.0/255, s, dst)
	case Uint16:
		lut := resizeID16
		if s.linear {
			lut = resizeLin16
		}
		resizeUnpack(p.Row16(y), lut, 1.0/65535, s, dst)
	default:
		resizeUnpackF(p.RowF(y), s, dst)
	}
}

func resizePackRow(p *Pixmap, y int, w []float32, s resizeSpec) {
	switch p.Format.Sample {
	case Uint8:
		resizePack(p.Row8(y), w, 255, s)
	case Uint16:
		resizePack(p.Row16(y), w, 65535, s)
	default:
		resizePackF(p.RowF(y), w, s)
	}
}

// resizeHRow resamples one work row along x with table t.
func resizeHRow(dst, src []float32, t *resample.Table, nc int) {
	n := len(t.Start)
	switch nc {
	case 4:
		for o := 0; o < n; o++ {
			st, cnt := int(t.Start[o]), int(t.Count[o])
			ws := t.W[t.Off[o] : int(t.Off[o])+cnt]
			px := src[st*4 : (st+cnt)*4]
			var a0, a1, a2, a3 float32
			for k, w := range ws {
				q := px[k*4 : k*4+4 : k*4+4]
				a0 += w * q[0]
				a1 += w * q[1]
				a2 += w * q[2]
				a3 += w * q[3]
			}
			d := dst[o*4 : o*4+4 : o*4+4]
			d[0], d[1], d[2], d[3] = a0, a1, a2, a3
		}
	case 3:
		for o := 0; o < n; o++ {
			st, cnt := int(t.Start[o]), int(t.Count[o])
			ws := t.W[t.Off[o] : int(t.Off[o])+cnt]
			px := src[st*3 : (st+cnt)*3]
			var a0, a1, a2 float32
			for k, w := range ws {
				q := px[k*3 : k*3+3 : k*3+3]
				a0 += w * q[0]
				a1 += w * q[1]
				a2 += w * q[2]
			}
			d := dst[o*3 : o*3+3 : o*3+3]
			d[0], d[1], d[2] = a0, a1, a2
		}
	case 2:
		for o := 0; o < n; o++ {
			st, cnt := int(t.Start[o]), int(t.Count[o])
			ws := t.W[t.Off[o] : int(t.Off[o])+cnt]
			px := src[st*2 : (st+cnt)*2]
			var a0, a1 float32
			for k, w := range ws {
				q := px[k*2 : k*2+2 : k*2+2]
				a0 += w * q[0]
				a1 += w * q[1]
			}
			d := dst[o*2 : o*2+2 : o*2+2]
			d[0], d[1] = a0, a1
		}
	default:
		for o := 0; o < n; o++ {
			st, cnt := int(t.Start[o]), int(t.Count[o])
			ws := t.W[t.Off[o] : int(t.Off[o])+cnt]
			for c := 0; c < nc; c++ {
				var a float32
				for k, w := range ws {
					a += w * src[(st+k)*nc+c]
				}
				dst[o*nc+c] = a
			}
		}
	}
}

// resizeBoxRow averages blocks of f pixels (the last block may be shorter).
func resizeBoxRow(dst, src []float32, f, nc int) {
	n := len(src) / nc
	m := len(dst) / nc
	// Each channel sums its samples in order, whatever the layout, so the
	// unrolled forms give the same bits as the general loop.
	switch nc {
	case 4:
		for o := 0; o < m; o++ {
			lo, hi := o*f, min(o*f+f, n)
			inv := 1 / float32(hi-lo)
			var a0, a1, a2, a3 float32
			s := src[lo*4 : hi*4]
			for i := 0; i+4 <= len(s); i += 4 {
				q := (*[4]float32)(s[i : i+4])
				a0 += q[0]
				a1 += q[1]
				a2 += q[2]
				a3 += q[3]
			}
			d := dst[o*4 : o*4+4 : o*4+4]
			d[0], d[1], d[2], d[3] = a0*inv, a1*inv, a2*inv, a3*inv
		}
		return
	case 3:
		for o := 0; o < m; o++ {
			lo, hi := o*f, min(o*f+f, n)
			inv := 1 / float32(hi-lo)
			var a0, a1, a2 float32
			s := src[lo*3 : hi*3]
			for i := 0; i+3 <= len(s); i += 3 {
				q := s[i : i+3 : i+3]
				a0 += q[0]
				a1 += q[1]
				a2 += q[2]
			}
			d := dst[o*3 : o*3+3 : o*3+3]
			d[0], d[1], d[2] = a0*inv, a1*inv, a2*inv
		}
		return
	}
	for o := 0; o < m; o++ {
		lo, hi := o*f, o*f+f
		if hi > n {
			hi = n
		}
		inv := 1 / float32(hi-lo)
		for c := 0; c < nc; c++ {
			var a float32
			for i := lo; i < hi; i++ {
				a += src[i*nc+c]
			}
			dst[o*nc+c] = a * inv
		}
	}
}

// resizeWorkers returns how many goroutines (at most par; 0 means the process-wide
// setting) to use for a job of the given
// number of units; results never depend on it.
func resizeWorkers(par int, units int, cost int64) int {
	if cost < 1<<16 {
		return 1
	}
	n := workersFor(par)
	if n > units {
		n = units
	}
	if n < 1 {
		n = 1
	}
	return n
}

// opRows is resizeParallel for the kernels of operations: when ctx can be
// cancelled each worker's range is cut into blocks of a few rows and ctx is
// checked between them, so a cancelled call stops within a block instead of
// after the whole image. The caller sees ctx.Err() and drops the partial
// result. A nil ctx, or one that never cancels, runs exactly as resizeParallel.
func opRows(ctx context.Context, n, workers int, fn func(lo, hi int)) {
	if ctx == nil || ctx.Done() == nil {
		resizeParallel(n, workers, fn)
		return
	}
	const block = 32
	resizeParallel(n, workers, func(lo, hi int) {
		for y := lo; y < hi; y += block {
			if ctx.Err() != nil {
				return
			}
			fn(y, min(y+block, hi))
		}
	})
}

func resizeParallel(n, workers int, fn func(lo, hi int)) {
	if workers <= 1 {
		fn(0, n)
		return
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo, hi := n*w/workers, n*(w+1)/workers
		if lo == hi {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(lo, hi)
		}()
	}
	wg.Wait()
}

func resizeKernelFilter(f Filter, shrink bool) resample.Filter {
	switch f {
	case FilterNearest:
		return resample.Nearest
	case FilterBox:
		return resample.Box
	case FilterBilinear:
		return resample.Bilinear
	case FilterCatmullRom:
		return resample.CatmullRom
	case FilterMitchell:
		return resample.Mitchell
	case FilterLanczos2:
		return resample.Lanczos2
	case FilterLanczos3:
		return resample.Lanczos3
	case FilterLanczos5:
		return resample.Lanczos5
	case FilterLanczos8:
		return resample.Lanczos8
	case FilterHermite:
		return resample.Hermite
	case FilterRobidoux:
		return resample.Robidoux
	case FilterRobidouxSharp:
		return resample.RobidouxSharp
	case FilterSpline:
		return resample.Spline
	case FilterWelch:
		return resample.Welch
	}
	if shrink {
		return resample.Lanczos3
	}
	return resample.CatmullRom
}

// resizePixmap scales p to nw x nh. The caller has checked the sizes.
func resizePixmap(ctx context.Context, par int, p *Pixmap, nw, nh int, filter Filter, linear bool) (*Pixmap, error) {
	sw, sh := p.Rect.Dx(), p.Rect.Dy()
	if sw == nw && sh == nh {
		return p, nil
	}
	src, converted, err := resizeStraight(p)
	if err != nil {
		return nil, err
	}
	resizeInitLUTs()
	hf := resizeKernelFilter(filter, nw < sw)
	vf := resizeKernelFilter(filter, nh < sh)
	var out *Pixmap
	if filter == FilterNearest {
		out = resizeNearest(src, nw, nh)
	} else {
		out = resizeSeparable(ctx, par, src, nw, nh, hf, vf, newResizeSpec(src.Format, linear))
	}
	if converted {
		return out.Convert(p.Format)
	}
	return out, nil
}

func resizeNearest(src *Pixmap, nw, nh int) *Pixmap {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	xt := resample.New(sw, nw, resample.Nearest)
	yt := resample.New(sh, nh, resample.Nearest)
	out := NewPixmap(image.Rect(0, 0, nw, nh), src.Format)
	ch := src.Format.Channels()
	switch src.Format.Sample {
	case Uint8:
		resizeNearestRows(out, nh, ch, xt, yt, src, src.Row8, out.Row8)
	case Uint16:
		resizeNearestRows(out, nh, ch, xt, yt, src, src.Row16, out.Row16)
	default:
		resizeNearestRows(out, nh, ch, xt, yt, src, src.RowF, out.RowF)
	}
	return out
}

func resizeNearestRows[T uint8 | uint16 | float32](out *Pixmap, nh, ch int, xt, yt *resample.Table, src *Pixmap, srow, drow func(int) []T) {
	for y := 0; y < nh; y++ {
		s := srow(src.Rect.Min.Y + int(yt.Start[y]))
		d := drow(y)
		for x, sx := range xt.Start {
			copy(d[x*ch:x*ch+ch], s[int(sx)*ch:int(sx)*ch+ch])
		}
	}
}

func resizeSeparable(ctx context.Context, par int, src *Pixmap, nw, nh int, hf, vf resample.Filter, s resizeSpec) *Pixmap {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	nc := s.nc
	// Large reductions first average whole blocks of floor(ratio/2) samples
	// per axis, which keeps the kernel's support small.
	rx, ry := 1, 1
	if sw/nw >= 4 {
		rx = sw / (2 * nw)
	}
	if sh/nh >= 4 {
		ry = sh / (2 * nh)
	}
	w2, h2 := (sw+rx-1)/rx, (sh+ry-1)/ry
	var ht, vt *resample.Table
	if w2 != nw {
		ht = resample.NewSpan(w2, float64(sw)/float64(rx), nw, hf)
	}
	if h2 != nh {
		vt = resample.NewSpan(h2, float64(sh)/float64(ry), nh, vf)
	}
	out := NewPixmap(image.Rect(0, 0, nw, nh), src.Format)
	ringN := 1
	if vt != nil {
		ringN = vt.MaxCount
	}
	cost := int64(sw) * int64(sh) * int64(nc)
	workers := resizeWorkers(par, nh, cost)
	resizeParallel(nh, workers, func(lo, hi int) {
		srcRow := make([]float32, sw*nc)
		mid := make([]float32, w2*nc)
		var redRow []float32
		if rx > 1 {
			redRow = make([]float32, w2*nc)
		}
		ring := make([][]float32, ringN)
		have := make([]int, ringN)
		for i := range ring {
			ring[i] = make([]float32, nw*nc)
			have[i] = -1
		}
		row := make([]float32, nw*nc)
		// reduced reads vertical row j after the box pre-reduce, in w2 columns.
		reduced := func(j int, into []float32) {
			if ry == 1 {
				if rx == 1 {
					resizeUnpackRow(src, src.Rect.Min.Y+j, s, into)
				} else {
					resizeUnpackRow(src, src.Rect.Min.Y+j, s, srcRow)
					resizeBoxRow(into, srcRow, rx, nc)
				}
				return
			}
			a, b := j*ry, j*ry+ry
			if b > sh {
				b = sh
			}
			for r := a; r < b; r++ {
				dst := redRow
				resizeUnpackRow(src, src.Rect.Min.Y+r, s, srcRow)
				if rx == 1 {
					dst = srcRow
				} else {
					resizeBoxRow(dst, srcRow, rx, nc)
				}
				if r == a {
					copy(into, dst)
				} else {
					for i, v := range dst {
						into[i] += v
					}
				}
			}
			inv := 1 / float32(b-a)
			for i := range into {
				into[i] *= inv
			}
		}
		for y := lo; y < hi; y++ {
			// Stop between rows once the call is cancelled; the caller sees
			// ctx.Err() and drops the partial result.
			if ctx != nil && y&15 == 0 && ctx.Err() != nil {
				return
			}
			if vt == nil {
				// No vertical resampling: output row y is reduced row y.
				if ht == nil {
					reduced(y, row)
				} else {
					reduced(y, mid)
					resizeHRow(row, mid, ht, nc)
				}
				resizePackRow(out, y, row, s)
				continue
			}
			st, cnt := int(vt.Start[y]), int(vt.Count[y])
			ws := vt.W[vt.Off[y] : int(vt.Off[y])+cnt]
			for k := 0; k < cnt; k++ {
				j := st + k
				slot := j % ringN
				if have[slot] == j {
					continue
				}
				have[slot] = j
				if ht == nil {
					reduced(j, ring[slot])
				} else {
					reduced(j, mid)
					resizeHRow(ring[slot], mid, ht, nc)
				}
			}
			for i := range row {
				row[i] = 0
			}
			for k, w := range ws {
				r := ring[(st+k)%ringN][:len(row)]
				for i := range row {
					row[i] += w * r[i]
				}
			}
			resizePackRow(out, y, row, s)
		}
	})
	return out
}

// opaque8 reports whether every pixel of an 8-bit pixmap with alpha has alpha
// 255.
func opaque8(p *Pixmap) bool {
	nc := p.Format.Channels()
	w := p.Rect.Dx()
	for y := 0; y < p.Rect.Dy(); y++ {
		row := p.Pix8[y*p.Stride : y*p.Stride+w*nc]
		if nc == 4 {
			if !opaqueRGBA(row) {
				return false
			}
			continue
		}
		for i := nc - 1; i < len(row); i += nc {
			if row[i] != 255 {
				return false
			}
		}
	}
	return true
}

// opaqueRGBA reports whether every fourth byte of row, from the fourth, is
// 255. Two pixels are tested per 64-bit load.
func opaqueRGBA(row []byte) bool {
	i := 0
	for ; i+8 <= len(row); i += 8 {
		if binary.LittleEndian.Uint64(row[i:])&0xFF000000FF000000 != 0xFF000000FF000000 {
			return false
		}
	}
	for ; i+4 <= len(row); i += 4 {
		if row[i+3] != 255 {
			return false
		}
	}
	return true
}
