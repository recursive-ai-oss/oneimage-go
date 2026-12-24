package svg

import (
	"image"
	"math"
	"sync"

	"recursiveai.org/go/oneimage/internal/blend"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
)

// layer is a premultiplied float32 RGBA raster over a rectangle of device
// space. Layers are the offscreen buffers of groups, masks, patterns and
// filters.
type layer struct {
	r   image.Rectangle
	pix []float32
	// dirty bounds every pixel written through span; it is only a bound for
	// layers made by getLayer, whose other writers all go through span too.
	dirty  image.Rectangle
	pooled bool
}

func newLayer(r image.Rectangle) *layer {
	r = r.Canon()
	return &layer{r: r, pix: make([]float32, 4*r.Dx()*r.Dy())}
}

// bandLayerPool keeps the float buffers of finished bands (zeroed on the way
// out), so rendering small images over and over does not allocate one each
// time. Only buffers of up to 1 MiB are kept.
var bandLayerPool sync.Pool

func newBandLayer(r image.Rectangle) *layer {
	r = r.Canon()
	n := 4 * r.Dx() * r.Dy()
	if b, ok := bandLayerPool.Get().(*[]float32); ok && cap(*b) >= n {
		pix := (*b)[:n]
		clear(pix)
		return &layer{r: r, pix: pix}
	}
	return &layer{r: r, pix: make([]float32, n)}
}

// putBandLayer gives the buffer of a finished band layer back.
func putBandLayer(l *layer) {
	if l == nil || cap(l.pix) == 0 || cap(l.pix) > 1<<18 {
		return
	}
	pix := l.pix[:cap(l.pix)]
	l.pix = nil
	bandLayerPool.Put(&pix)
}

// span returns the pixels of row y between x0 and x1 (within the layer).
func (l *layer) span(y, x0, x1 int) []float32 {
	if x0 < x1 {
		l.dirty = l.dirty.Union(image.Rect(x0, y, x1, y+1))
	}
	o := 4 * ((y-l.r.Min.Y)*l.r.Dx() + x0 - l.r.Min.X)
	return l.pix[o : o+4*(x1-x0)]
}

// getLayer returns a transparent layer over r, reusing a buffer given back
// with putLayer. Buffers in the pool are all zero.
func (r *renderer) getLayer(rc image.Rectangle) *layer {
	rc = rc.Canon()
	n := 4 * rc.Dx() * rc.Dy()
	for i, b := range r.layerPool {
		if cap(b) >= n {
			r.layerPool = append(r.layerPool[:i], r.layerPool[i+1:]...)
			return &layer{r: rc, pix: b[:n], pooled: true}
		}
	}
	return &layer{r: rc, pix: make([]float32, n), pooled: true}
}

// putLayer gives a layer from getLayer back, clearing the rows it dirtied.
// Layers that did not come from getLayer are left to the collector.
func (r *renderer) putLayer(l *layer) {
	if l == nil || !l.pooled || len(r.layerPool) >= 8 || cap(l.pix) > 1<<24 {
		return
	}
	d := l.dirty.Intersect(l.r)
	w := l.r.Dx()
	for y := d.Min.Y; y < d.Max.Y; y++ {
		o := 4 * ((y-l.r.Min.Y)*w + d.Min.X - l.r.Min.X)
		clear(l.pix[o : o+4*d.Dx()])
	}
	l.pooled = false
	r.layerPool = append(r.layerPool, l.pix[:cap(l.pix)])
}

// painter produces premultiplied source pixels for a row of device pixels.
type painter interface {
	// paintRow fills out (4 floats per pixel) for n pixels starting at (x, y).
	paintRow(x, y, n int, out []float32)
}

type solidPainter struct{ c [4]float32 }

func (s *solidPainter) paintRow(_, _, n int, out []float32) {
	for i := 0; i < n; i++ {
		copy(out[4*i:4*i+4], s.c[:])
	}
}

func premulColor(c color, opacity float64) [4]float32 {
	a := clamp01(c.a * opacity)
	return [4]float32{float32(c.r * a), float32(c.g * a), float32(c.b * a), float32(a)}
}

// svgRasterScratch holds the buffers a fill reuses.
type svgRasterScratch struct {
	rz  raster.Scratch
	cov []float32
}

var svgRasterPool = sync.Pool{New: func() any { return new(svgRasterScratch) }}

// fillFlat paints the coverage of the flattened shape fl (device
// coordinates) with p onto dst.
func (r *renderer) fillFlat(dst *layer, fl *geom.Flat, rule raster.Rule, aa bool, p painter) error {
	w, h := dst.r.Dx(), dst.r.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	// raster works in canvas-local coordinates.
	if dst.r.Min.X != 0 || dst.r.Min.Y != 0 {
		ox, oy := float64(dst.r.Min.X), float64(dst.r.Min.Y)
		shifted := geom.Flat{Pts: make([]float64, len(fl.Pts)), Figs: fl.Figs}
		for i := 0; i+1 < len(fl.Pts); i += 2 {
			shifted.Pts[i], shifted.Pts[i+1] = fl.Pts[i]-ox, fl.Pts[i+1]-oy
		}
		fl = &shifted
	}
	bh := max(1, min(64, (1<<18)/max(w, 1)))
	rz, err := raster.New(fl, w, h, bh, rule, aa)
	if err != nil {
		return nil // an over-large shape is skipped, not fatal
	}
	if rz.Empty() {
		return nil
	}
	painted := int64(workShape + workPoint*len(fl.Pts)/2)
	nw := rz.X1 - rz.X0
	// The coverage and accumulation buffers are reused between shapes.
	sc := svgRasterPool.Get().(*svgRasterScratch)
	defer func() {
		sc.rz = rz.Scratch()
		svgRasterPool.Put(sc)
	}()
	rz.SetScratch(sc.rz)
	if cap(sc.cov) < bh*nw {
		sc.cov = make([]float32, bh*nw)
	}
	cov := sc.cov[:bh*nw]
	var src []float32
	sp, solid := p.(*solidPainter)
	if !solid {
		src = make([]float32, 4*nw)
	}
	// run paints the columns [i0, i1) of one coverage row.
	run := func(row []float32, y, i0, i1 int) {
		gy := y + dst.r.Min.Y
		gx := rz.X0 + i0 + dst.r.Min.X
		d := dst.span(gy, gx, gx+(i1-i0))
		painted += int64(i1 - i0)
		if solid {
			c := sp.c
			for i := i0; i < i1; i++ {
				cv := row[i]
				if cv <= 0 {
					continue
				}
				o := 4 * (i - i0)
				if cv >= 1 && c[3] >= 1 {
					d[o], d[o+1], d[o+2], d[o+3] = c[0], c[1], c[2], 1
					continue
				}
				sa := c[3] * cv
				k := 1 - sa
				d[o] = c[0]*cv + d[o]*k
				d[o+1] = c[1]*cv + d[o+1]*k
				d[o+2] = c[2]*cv + d[o+2]*k
				d[o+3] = sa + d[o+3]*k
			}
			return
		}
		p.paintRow(gx, gy, i1-i0, src[:4*(i1-i0)])
		for i := i0; i < i1; i++ {
			cv := row[i]
			if cv <= 0 {
				continue
			}
			o := 4 * (i - i0)
			sa := src[o+3] * cv
			k := 1 - sa
			d[o] = src[o]*cv + d[o]*k
			d[o+1] = src[o+1]*cv + d[o+1]*k
			d[o+2] = src[o+2]*cv + d[o+2]*k
			d[o+3] = sa + d[o+3]*k
		}
	}
	nblk := (nw + 2 + 1<<raster.BlockShift - 1) >> raster.BlockShift
	first, end := rz.Bands()
	for b := first; b < end; b++ {
		y0, y1 := rz.Rows(b, cov)
		for y := y0; y < y1; y++ {
			row := cov[(y-y0)*nw : (y-y0+1)*nw]
			if live := rz.Live(y - y0); live != nil {
				// Only the live blocks can hold coverage; neighbours join into one run.
				for k := 0; k < nblk; {
					if live[k>>6]>>(k&63)&1 == 0 {
						k++
						continue
					}
					e := k + 1
					for e < nblk && live[e>>6]>>(e&63)&1 != 0 {
						e++
					}
					if lo, hi := k<<raster.BlockShift, min(e<<raster.BlockShift, nw); lo < hi {
						run(row, y, lo, hi)
					}
					k = e
				}
				continue
			}
			i0, i1 := 0, nw
			for i0 < i1 && row[i0] <= 0 {
				i0++
			}
			for i1 > i0 && row[i1-1] <= 0 {
				i1--
			}
			if i0 < i1 {
				run(row, y, i0, i1)
			}
		}
		// Counted band by band, so that a shape stops as soon as the sum is passed.
		if err := r.charge(painted); err != nil {
			return err
		}
		painted = 0
	}
	return nil
}

// coverage rasterises a device-space shape into a single-channel mask over
// rect (one float per pixel).
func coverage(rect image.Rectangle, fl *geom.Flat, rule raster.Rule, aa bool) []float32 {
	w, h := rect.Dx(), rect.Dy()
	out := make([]float32, w*h)
	if w <= 0 || h <= 0 {
		return out
	}
	if rect.Min.X != 0 || rect.Min.Y != 0 {
		ox, oy := float64(rect.Min.X), float64(rect.Min.Y)
		shifted := geom.Flat{Pts: make([]float64, len(fl.Pts)), Figs: fl.Figs}
		for i := 0; i+1 < len(fl.Pts); i += 2 {
			shifted.Pts[i], shifted.Pts[i+1] = fl.Pts[i]-ox, fl.Pts[i+1]-oy
		}
		fl = &shifted
	}
	bh := max(1, min(64, (1<<18)/max(w, 1)))
	rz, err := raster.New(fl, w, h, bh, rule, aa)
	if err != nil || rz.Empty() {
		return out
	}
	nw := rz.X1 - rz.X0
	buf := make([]float32, bh*nw)
	first, end := rz.Bands()
	for b := first; b < end; b++ {
		y0, y1 := rz.Rows(b, buf)
		for y := y0; y < y1; y++ {
			copy(out[y*w+rz.X0:y*w+rz.X1], buf[(y-y0)*nw:(y-y0+1)*nw])
		}
	}
	return out
}

// multiplyMask scales every pixel of l by the mask (one value per pixel of l.r).
func (l *layer) multiplyMask(m []float32) {
	for i, v := range m {
		if v >= 1 {
			continue
		}
		p := l.pix[4*i : 4*i+4]
		p[0], p[1], p[2], p[3] = p[0]*v, p[1]*v, p[2]*v, p[3]*v
	}
}

// composite draws src over dst (the layers' rectangles may differ) with an
// opacity and a blend mode (blend.ModeNormal for plain source-over).
func compositeLayer(dst, src *layer, opacity float32, mode uint8) {
	compositeLayerComp(dst, src, opacity, mode, blend.CompSrcOver)
}

// compositeArea is the part of dst that compositing src onto it visits.
func compositeArea(dst, src *layer, comp uint8) image.Rectangle {
	a := dst.r.Intersect(src.r)
	if src.pooled && (comp == blend.CompSrcOver || comp == blend.CompDestOver || comp == blend.CompDest || comp == blend.CompSrcAtop || comp == blend.CompPlus) {
		// Nothing outside the dirty bound was drawn, so nothing there changes dst.
		a = a.Intersect(src.dirty)
	}
	return a
}

// compositeLayerComp is compositeLayer with a Porter-Duff operator (the
// plus-lighter blend of Compositing 2 is the plus operator).
func compositeLayerComp(dst, src *layer, opacity float32, mode, comp uint8) {
	a := compositeArea(dst, src, comp)
	x0, x1, y0, y1 := a.Min.X, a.Max.X, a.Min.Y, a.Max.Y
	if x0 >= x1 || y0 >= y1 {
		return
	}
	for y := y0; y < y1; y++ {
		d := dst.span(y, x0, x1)
		s := src.span(y, x0, x1)
		if mode != blend.ModeNormal || comp != blend.CompSrcOver {
			blend.Row(d, s, mode, comp, opacity)
			continue
		}
		for i := 0; i < len(d); i += 4 {
			sa := s[i+3] * opacity
			if sa <= 0 {
				continue
			}
			k := 1 - sa
			d[i] = s[i]*opacity + d[i]*k
			d[i+1] = s[i+1]*opacity + d[i+1]*k
			d[i+2] = s[i+2]*opacity + d[i+2]*k
			d[i+3] = sa + d[i+3]*k
		}
	}
}

// toStraight8 converts the layer to straight 8-bit RGBA; pixels of rect outside
// the layer are transparent.
func (l *layer) toStraight8(dst []uint8, stride int, rect image.Rectangle) {
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		out := dst[(y-rect.Min.Y)*stride : (y-rect.Min.Y)*stride+4*rect.Dx()]
		clear(out)
		if y < l.r.Min.Y || y >= l.r.Max.Y {
			continue
		}
		x0, x1 := max(rect.Min.X, l.r.Min.X), min(rect.Max.X, l.r.Max.X)
		if x0 >= x1 {
			continue
		}
		src := l.pix[4*((y-l.r.Min.Y)*l.r.Dx()+x0-l.r.Min.X):]
		src = src[:4*(x1-x0)]
		o := out[4*(x0-rect.Min.X):]
		for i := 0; i+3 < len(src); i += 4 {
			r, g, b, a := src[i], src[i+1], src[i+2], src[i+3]
			switch {
			case a == 1:
				o[i], o[i+1], o[i+2], o[i+3] = q8(r), q8(g), q8(b), 255
			case a > 0:
				o[i], o[i+1], o[i+2], o[i+3] = q8(r/a), q8(g/a), q8(b/a), q8(a)
			case r != 0 || g != 0 || b != 0:
				o[i], o[i+1], o[i+2] = q8(r), q8(g), q8(b) // alpha is 0 (the row was cleared)
			}
		}
	}
}

func q8(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(float64(v)*255 + 0.5) // v is in (0, 1): truncation is the floor
}

// warpLayer maps src through m (source space to device space) onto a layer
// over the part of want that the mapped source can touch, sampling bilinearly
// at pixel centres. Pixels outside the source are transparent.
func warpLayer(src *layer, m mat, want image.Rectangle) *layer {
	inv, ok := m.invert()
	if !ok {
		return newLayer(want)
	}
	b := rect{float64(src.r.Min.X), float64(src.r.Min.Y), float64(src.r.Max.X), float64(src.r.Max.Y)}
	bounds := image.Rectangle{}
	xs := [4]float64{b.x0, b.x1, b.x0, b.x1}
	ys := [4]float64{b.y0, b.y0, b.y1, b.y1}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for i := range xs {
		x, y := m.apply(xs[i], ys[i])
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	if math.IsNaN(minX+maxX+minY+maxY) || math.IsInf(minX+maxX+minY+maxY, 0) {
		return newLayer(want)
	}
	bounds = image.Rect(int(math.Floor(math.Max(minX, -1e9))), int(math.Floor(math.Max(minY, -1e9))), int(math.Ceil(math.Min(maxX, 1e9))), int(math.Ceil(math.Min(maxY, 1e9))))
	out := newLayer(want)
	bounds = bounds.Intersect(want)
	w, h := src.r.Dx(), src.r.Dy()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		drow := out.span(y, bounds.Min.X, bounds.Max.X)
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			fx, fy := inv.apply(float64(x)+0.5, float64(y)+0.5)
			fx -= float64(src.r.Min.X) + 0.5
			fy -= float64(src.r.Min.Y) + 0.5
			x0, y0 := int(math.Floor(fx)), int(math.Floor(fy))
			ax, ay := float32(fx-float64(x0)), float32(fy-float64(y0))
			o := 4 * (x - bounds.Min.X)
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					sx, sy := x0+dx, y0+dy
					if sx < 0 || sy < 0 || sx >= w || sy >= h {
						continue
					}
					wt := ax
					if dx == 0 {
						wt = 1 - ax
					}
					if dy == 0 {
						wt *= 1 - ay
					} else {
						wt *= ay
					}
					p := src.pix[4*(sy*w+sx):]
					drow[o] += p[0] * wt
					drow[o+1] += p[1] * wt
					drow[o+2] += p[2] * wt
					drow[o+3] += p[3] * wt
				}
			}
		}
	}
	return out
}

// underlay composites the layer over a premultiplied background colour, so
// that a pixel the layer leaves transparent takes the colour. A fully
// transparent colour changes nothing.
func (l *layer) underlay(bg [4]float32) {
	if bg[3] <= 0 {
		return
	}
	for i := 0; i < len(l.pix); i += 4 {
		k := 1 - l.pix[i+3]
		l.pix[i] += bg[0] * k
		l.pix[i+1] += bg[1] * k
		l.pix[i+2] += bg[2] * k
		l.pix[i+3] += bg[3] * k
	}
}
