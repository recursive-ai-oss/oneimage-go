package oneimage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"sync"

	"recursiveai.org/go/oneimage/internal/boolean"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/par"
	"recursiveai.org/go/oneimage/internal/raster"
)

// DrawOption adjusts a drawing call.
type DrawOption func(*drawOpts)

type drawOpts struct {
	opacity  float64
	mode     BlendMode
	comp     AlphaComposition
	linear   bool
	m        Matrix3x2
	aa       bool
	rule     FillRule
	clip     *Path
	clipRule FillRule
	tol      float64
	err      error
}

// WithDrawOpacity multiplies the alpha of the paint, 0..1 (default 1).
func WithDrawOpacity(v float64) DrawOption {
	return func(o *drawOpts) {
		if !(v >= 0 && v <= 1) {
			o.err = fmt.Errorf("%w: opacity %v is outside 0..1", ErrOperation, v)
		}
		o.opacity = v
	}
}

// WithDrawBlend sets how the paint's colour combines with the colour under it
// (default [BlendNormal]); a mode outside the defined ones makes the call
// fail with [ErrOperation].
func WithDrawBlend(m BlendMode) DrawOption {
	return func(o *drawOpts) {
		if int(m) >= len(blendNames) {
			o.err = fmt.Errorf("%w: unknown blend mode %d", ErrOperation, m)
		}
		o.mode = m
	}
}

// WithDrawComposition sets the Porter-Duff operator (default [CompSrcOver]).
// On a pixmap without alpha only the operators that keep it opaque are
// allowed (src-over, src-atop, dest, dest-over).
func WithDrawComposition(c AlphaComposition) DrawOption {
	return func(o *drawOpts) {
		if int(c) >= len(compNames) {
			o.err = fmt.Errorf("%w: unknown composition %d", ErrOperation, c)
		}
		o.comp = c
	}
}

// WithLinearLight blends in linear light instead of the stored (encoded)
// values: brush colours and pixels are converted with the sRGB curve, mixed,
// and converted back. Gradient colours then interpolate in linear light too.
func WithLinearLight() DrawOption { return func(o *drawOpts) { o.linear = true } }

// WithTransform maps the path before filling or stroking it. It moves only
// the path: a brush stays in the pixel grid. A stroke's width is scaled by it
// (SVG). A singular or non-finite matrix is refused.
func WithTransform(m Matrix3x2) DrawOption { return func(o *drawOpts) { o.m = m } }

// WithoutAntialiasing covers a pixel when its centre is inside the shape
// instead of by the exact area under it.
func WithoutAntialiasing() DrawOption { return func(o *drawOpts) { o.aa = false } }

// WithFillRule sets the rule of a fill (default [FillNonZero]); strokes are
// always non-zero.
func WithFillRule(r FillRule) DrawOption { return func(o *drawOpts) { o.rule = r } }

// WithClipPath limits a fill or stroke to the inside of clip under rule: the
// clip's coverage is multiplied into the shape's, so only pixels inside both
// change and the clip edge is anti-aliased like any other. The clip is in
// pixel coordinates; [WithTransform] does not move it.
func WithClipPath(clip Path, rule FillRule) DrawOption {
	return func(o *drawOpts) { c := clip; o.clip, o.clipRule = &c, rule }
}

// WithFlatness sets the flattening tolerance in pixels (default
// [DefaultFlatnessTolerance]); it must be positive.
func WithFlatness(tolerance float64) DrawOption {
	return func(o *drawOpts) {
		if !(tolerance > 0) || math.IsInf(tolerance, 0) {
			o.err = fmt.Errorf("%w: flatness tolerance must be positive", ErrOperation)
		}
		o.tol = tolerance
	}
}

func newDrawOpts(opts []DrawOption) (drawOpts, error) {
	o := drawOpts{opacity: 1, m: IdentityMatrix, aa: true, tol: DefaultFlatnessTolerance}
	for _, f := range opts {
		if f != nil {
			f(&o)
		}
	}
	if o.err != nil {
		return o, o.err
	}
	if !o.m.finite() {
		return o, fmt.Errorf("%w: transform is not finite", ErrOperation)
	}
	return o, nil
}

func (o *drawOpts) identity() bool { return o.m == IdentityMatrix }

func mapRasterErr(err error) error {
	if errors.Is(err, raster.ErrTooLarge) {
		return &LimitError{Limit: "shape edges", Max: raster.MaxEdges}
	}
	return mapGeomErr(err)
}

// bandHeight picks the rows per band so a band's coverage stays small.
func drawBandHeight(w int) int { return max(1, min(64, (1<<18)/max(w, 1))) }

// drawJob paints coverage with one brush onto one pixmap.
type drawJob struct {
	dp       *drawPix
	o        *drawOpts
	solid    [4]float32
	isSolid  bool
	painter  brushPainter
	backdrop bool
	fast     bool
	bd, pt   []float32
}

// newDrawJob prepares the painting of brush.
func newDrawJob(p *Pixmap, brush Brush, o *drawOpts) (*drawJob, error) {
	dp, err := newDrawPix(p)
	if err != nil {
		return nil, err
	}
	if brush == nil {
		return nil, fmt.Errorf("%w: drawing without a brush", ErrOperation)
	}
	if !dp.hasA && !o.comp.keepsOpaque() {
		return nil, fmt.Errorf("%w: composition %s would make an image without alpha transparent", ErrOperation, o.comp)
	}
	j := &drawJob{dp: dp, o: o}
	switch b := brush.(type) {
	case SolidColorBrush:
		if c, ok := b.SolidColor(); ok {
			j.solid, j.isSolid = c, true
		}
	}
	if !j.isSolid {
		if bp, ok := brush.(brushPainter); ok {
			j.painter = bp
		} else {
			j.painter = &customPainter{b: brush}
		}
		_, j.backdrop = brush.(BackdropBrush)
	}
	if j.isSolid {
		for i := range j.solid {
			j.solid[i] = drawClamp01(j.solid[i])
		}
	}
	j.fast = p.Format.Sample == Uint8 && !dp.gray && dp.hasA && !dp.premul && o.mode == BlendNormal &&
		o.comp == CompSrcOver && !o.linear && !j.backdrop
	return j, nil
}

// customPainter drives a caller's Brush: values it writes are encoded, and
// are cleaned of NaN and out-of-range numbers.
type customPainter struct {
	b   Brush
	tmp []float32
}

func (c *customPainter) paintRow(x, y int, backdrop, out []float32, linear bool) {
	if bb, ok := c.b.(BackdropBrush); ok && backdrop != nil {
		enc := backdrop
		if linear {
			c.tmp = append(c.tmp[:0], backdrop...)
			drawRowToEncoded(c.tmp, len(c.tmp)/4)
			enc = c.tmp
		}
		bb.FillRowOver(x, y, enc, out)
	} else {
		c.b.FillRow(x, y, out)
	}
	for i, v := range out {
		if !(v > 0) {
			out[i] = 0
		} else if v > 1 {
			out[i] = 1
		}
	}
	if linear {
		drawRowToLinear(out, len(out)/4)
	}
}

// run paints the coverage of r (clipped by clip when set) band by band.
func (j *drawJob) run(r, clip *raster.Rasterizer) {
	if r.Empty() || (clip != nil && clip.Empty()) {
		return
	}
	nw := r.X1 - r.X0
	bh := r.BH
	first, end := r.Bands()
	if clip == nil && j.isSolid && end-first > 1 && int64(nw)*int64(r.Y1-r.Y0) >= 1<<13 {
		// A solid brush keeps no state between rows, and bands cover separate
		// rows, so bands can be painted side by side. Each worker has its own
		// rasteriser scratch, coverage buffer and row buffers.
		par.Rows(workersFor(0), end-first, int64(nw)*int64(r.Y1-r.Y0)*8, func(lo, hi int) {
			rc, jc := *r, *j
			rc.ResetScratch()
			sc := drawScratchPool.Get().(*drawScratch)
			defer drawScratchPool.Put(sc)
			jc.pt, jc.bd = sc.pt, sc.bd
			rc.SetScratch(sc.rz)
			if cap(sc.cov) < bh*nw {
				sc.cov = make([]float32, bh*nw)
			}
			cov := sc.cov[:bh*nw]
			defer func() { sc.pt, sc.bd, sc.rz = jc.pt, jc.bd, rc.Scratch() }()
			for b := first + lo; b < first+hi; b++ {
				y0, y1 := rc.Rows(b, cov)
				for y := y0; y < y1; y++ {
					jc.row(y, rc.X0, cov[(y-y0)*nw:(y-y0+1)*nw], rc.Live(y-y0))
				}
			}
		})
		return
	}
	sc := drawScratchPool.Get().(*drawScratch)
	r.SetScratch(sc.rz)
	defer func() {
		sc.rz = r.Scratch()
		r.ResetScratch()
		drawScratchPool.Put(sc)
	}()
	if cap(sc.cov) < bh*nw {
		sc.cov = make([]float32, bh*nw)
	}
	cov := sc.cov[:bh*nw]
	var ccov []float32
	var cfirst, cend, cnw int
	if clip != nil {
		cnw = clip.X1 - clip.X0
		ccov = make([]float32, bh*cnw)
		cfirst, cend = clip.Bands()
	}
	for b := first; b < end; b++ {
		y0, y1 := r.Rows(b, cov)
		if clip != nil {
			if b < cfirst || b >= cend {
				continue
			}
			cy0, cy1 := clip.Rows(b, ccov)
			for y := y0; y < y1; y++ {
				row := cov[(y-y0)*nw : (y-y0+1)*nw]
				if y < cy0 || y >= cy1 {
					clear(row)
					continue
				}
				crow := ccov[(y-cy0)*cnw : (y-cy0+1)*cnw]
				for i := range row {
					x := r.X0 + i - clip.X0
					if x < 0 || x >= cnw {
						row[i] = 0
					} else {
						row[i] *= crow[x]
					}
				}
			}
		}
		var live func(int) []uint64
		if clip == nil {
			live = r.Live
		}
		for y := y0; y < y1; y++ {
			var lv []uint64
			if live != nil {
				lv = live(y - y0)
			}
			j.row(y, r.X0, cov[(y-y0)*nw:(y-y0+1)*nw], lv)
		}
	}
}

// rowLive paints a row of a solid fast job through its live blocks, joining
// neighbouring blocks into one run.
func (j *drawJob) rowLive(y, x0 int, cov []float32, live []uint64) {
	nw := len(cov)
	nblk := (nw + 2 + 1<<raster.BlockShift - 1) >> raster.BlockShift
	for b := 0; b < nblk; {
		if live[b>>6]>>(b&63)&1 == 0 {
			b++
			continue
		}
		e := b + 1
		for e < nblk && live[e>>6]>>(e&63)&1 != 0 {
			e++
		}
		lo, hi := b<<raster.BlockShift, min(e<<raster.BlockShift, nw)
		if lo < hi {
			j.rowFast(y, x0+lo, hi-lo, cov[lo:hi], nil)
		}
		b = e
	}
}

// drawScratch holds the buffers one band worker reuses between fills.
type drawScratch struct {
	cov, pt, bd []float32
	rz          raster.Scratch
}

var drawScratchPool = sync.Pool{New: func() any { return new(drawScratch) }}

// row paints one row: cov[i] is the coverage of column x0+i. live, when not
// nil, has the bits of [raster.Rasterizer.Live]: columns outside the set
// blocks have no coverage and are not looked at.
func (j *drawJob) row(y, x0 int, cov []float32, live []uint64) {
	if live != nil && j.fast && j.isSolid {
		j.rowLive(y, x0, cov, live)
		return
	}
	i0, i1 := 0, len(cov)
	for i0 < i1 && cov[i0] <= 0 {
		i0++
	}
	for i1 > i0 && cov[i1-1] <= 0 {
		i1--
	}
	n := i1 - i0
	if n <= 0 {
		return
	}
	cov = cov[i0:i1]
	x := x0 + i0
	if cap(j.pt) < 4*n {
		j.pt = make([]float32, 4*n)
		j.bd = make([]float32, 4*n)
	}
	pt := j.pt[:4*n]
	if j.fast {
		j.rowFast(y, x, n, cov, pt)
		return
	}
	o := j.o
	bd := j.bd[:4*n]
	j.dp.load(y, x, n, bd)
	if o.linear {
		drawRowToLinear(bd, n)
	}
	if j.isSolid {
		c := j.solid
		if o.linear {
			c[0], c[1], c[2] = drawToLinear(c[0]), drawToLinear(c[1]), drawToLinear(c[2])
		}
		for i := 0; i < n; i++ {
			pt[4*i], pt[4*i+1], pt[4*i+2], pt[4*i+3] = c[0], c[1], c[2], c[3]
		}
	} else if j.backdrop {
		j.painter.paintRow(x, y, bd, pt, o.linear)
	} else {
		j.painter.paintRow(x, y, nil, pt, o.linear)
	}
	op := float32(o.opacity)
	for i := 0; i < n; i++ {
		c := cov[i]
		if c <= 0 {
			continue
		}
		b := bd[4*i : 4*i+4]
		s := pt[4*i : 4*i+4]
		rgb, a := drawBlendPixel(o.mode, o.comp, drawRGB{b[0], b[1], b[2]}, b[3], drawRGB{s[0], s[1], s[2]}, s[3]*op, c)
		b[0], b[1], b[2], b[3] = rgb[0], rgb[1], rgb[2], a
	}
	if o.linear {
		drawRowToEncoded(bd, n)
	}
	j.dp.store(y, x, n, bd, cov)
}

// rowFast is the common case: 8-bit NRGBA, normal blend, source-over,
// encoded values.
func (j *drawJob) rowFast(y, x, n int, cov, pt []float32) {
	p := j.dp.p
	row := p.Pix8[y*p.Stride+x*4 : y*p.Stride+(x+n)*4]
	if !j.isSolid {
		j.painter.paintRow(x, y, nil, pt, false)
	}
	op := float32(j.o.opacity)
	cs := j.solid
	// Under a solid colour a fully covered pixel is a function of the pixel
	// beneath it alone, and flat areas repeat the same pixel, so the result
	// for the previous one is reused when the pixel is the same again.
	var memoIn, memoOut uint32
	memo := false
	for i := 0; i < n; i++ {
		c := cov[i]
		if c <= 0 {
			continue
		}
		d := row[4*i : 4*i+4 : 4*i+4]
		if j.isSolid && c == 1 {
			in := binary.LittleEndian.Uint32(d)
			if memo && in == memoIn {
				binary.LittleEndian.PutUint32(d, memoOut)
				continue
			}
			drawBlendPixel8(d, &cs, cs[3]*op, c)
			memoIn, memoOut, memo = in, binary.LittleEndian.Uint32(d), true
			continue
		}
		if !j.isSolid {
			cs = [4]float32{pt[4*i], pt[4*i+1], pt[4*i+2], pt[4*i+3]}
		}
		drawBlendPixel8(d, &cs, cs[3]*op, c)
	}
}

// drawBlendPixel8 composites the colour cs (alpha as, already scaled by the
// opacity) over the NRGBA pixel d with coverage c.
func drawBlendPixel8(d []uint8, cs *[4]float32, as, c float32) {
	if as >= 1 && c >= 1 {
		d[0], d[1], d[2], d[3] = q8(cs[0]), q8(cs[1]), q8(cs[2]), 255
		return
	}
	if d[3] == 0 {
		// Over a transparent pixel the result is the source colour at
		// alpha c*as; the general formula below reaches the same bytes
		// through a multiply and a divide by the same factor.
		a := c * as
		if !(a > 0) {
			return
		}
		d[0], d[1], d[2], d[3] = q8(cs[0]), q8(cs[1]), q8(cs[2]), q8(a)
		return
	}
	ab := float32(d[3]) * (1.0 / 255)
	ao := as + ab*(1-as)
	a := ab + c*(ao-ab)
	if !(a > 0) {
		d[0], d[1], d[2], d[3] = 0, 0, 0, 0
		return
	}
	wb := ab * (1 - as)
	inv := 1 / a
	for k := 0; k < 3; k++ {
		cb := float32(d[k]) * (1.0 / 255)
		pb := cb * ab
		co := as*cs[k] + wb*cb
		d[k] = q8((pb + c*(co-pb)) * inv)
	}
	d[3] = q8(a)
}

func q8(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

func drawClamp01(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// ---------------------------------------------------------------- fills

func (p *Pixmap) drawSize() (w, h int) { return p.Rect.Dx(), p.Rect.Dy() }

// FillPath paints brush where path covers the pixmap. Coordinates are in
// pixels from the top-left of the pixmap's bounds; pixel (i, j) covers
// [i, i+1) x [j, j+1) and its centre is (i+0.5, j+0.5).
//
// Coverage is the exact area of the shape inside each pixel (the signed-area
// method) under the fill rule, or the pixel-centre test with
// [WithoutAntialiasing]. The brush's colour is combined with the pixels under
// it by the blend mode and composition at full strength, then mixed back by
// the coverage on premultiplied values. Colours are those of the pixmap's own
// values; nothing is converted unless [WithLinearLight] is given. Gray
// pixmaps take the Rec. 709 luma of the result. CMYK and Lab pixmaps are not
// supported.
//
// A path that flattens to more than [MaxFlattenedPoints] points, or a
// transform that leaves the finite range, fails; the pixmap is unchanged in
// that case unless the failure comes after painting began (it cannot).
func (p *Pixmap) FillPath(brush Brush, path Path, opts ...DrawOption) error {
	o, err := newDrawOpts(opts)
	if err != nil {
		return err
	}
	return p.fillPath(brush, path.g, &o, raster.Rule(o.rule))
}

func (p *Pixmap) fillPath(brush Brush, g geom.Path, o *drawOpts, rule raster.Rule) error {
	j, err := newDrawJob(p, brush, o)
	if err != nil {
		return err
	}
	w, h := p.drawSize()
	if w == 0 || h == 0 {
		return nil
	}
	if !o.identity() {
		g = g.Transform(geom.Matrix(o.m))
	}
	cull := [4]float64{-1, -1, float64(w) + 1, float64(h) + 1}
	fl, err := g.Flatten(o.tol, &cull)
	if err != nil {
		return mapGeomErr(err)
	}
	return p.paintFlat(j, &fl, rule)
}

func (p *Pixmap) paintFlat(j *drawJob, fl *geom.Flat, rule raster.Rule) error {
	w, h := p.drawSize()
	bh := drawBandHeight(w)
	if j.isSolid && j.o.clip == nil && bh > 16 {
		// A small shape gets thin bands so that its rows can be painted by
		// several goroutines.
		minY, maxY := math.Inf(1), math.Inf(-1)
		for i := 1; i < len(fl.Pts); i += 2 {
			minY, maxY = math.Min(minY, fl.Pts[i]), math.Max(maxY, fl.Pts[i])
		}
		if maxY-minY <= 512 {
			bh = 16
		}
	}
	r, err := raster.New(fl, w, h, bh, rule, j.o.aa)
	if err != nil {
		return mapRasterErr(err)
	}
	var clip *raster.Rasterizer
	if j.o.clip != nil {
		cull := [4]float64{-1, -1, float64(w) + 1, float64(h) + 1}
		cf, err := j.o.clip.g.Flatten(j.o.tol, &cull)
		if err != nil {
			return mapGeomErr(err)
		}
		if clip, err = raster.New(&cf, w, h, bh, raster.Rule(j.o.clipRule), j.o.aa); err != nil {
			return mapRasterErr(err)
		}
	}
	j.run(r, clip)
	return nil
}

// StrokePath paints the stroke of path with the pen's brush. The stroke is the
// outline of [Path.Outline] filled non-zero, transformed by [WithTransform]
// (which scales the width too, as in SVG) and positioned as SVG positions
// strokes: centred on the path. Curves are flattened to a tolerance of
// 0.1 pixel after the transform. A pen of width 0 draws nothing; a pen
// without a brush is an error. Other options are as for [Pixmap.FillPath]
// (the fill rule is ignored).
func (p *Pixmap) StrokePath(pen Pen, path Path, opts ...DrawOption) error {
	o, err := newDrawOpts(opts)
	if err != nil {
		return err
	}
	st, err := pen.style()
	if err != nil {
		return err
	}
	if pen.brush == nil {
		return fmt.Errorf("%w: pen without a brush", ErrOperation)
	}
	j, err := newDrawJob(p, pen.brush, &o)
	if err != nil {
		return err
	}
	w, h := p.drawSize()
	if w == 0 || h == 0 || st.Width == 0 {
		return nil
	}
	m := geom.Matrix(o.m)
	scale := m.MaxScale()
	if !(scale > 0) || math.IsInf(scale, 0) {
		if math.IsNaN(scale) || math.IsInf(scale, 0) {
			return fmt.Errorf("%w: transform is not finite", ErrOperation)
		}
		return nil // everything collapses to a point
	}
	fl, err := path.g.Flatten(o.tol/scale, nil)
	if err != nil {
		return mapGeomErr(err)
	}
	// Dashes that stay away from the pixmap are not worth generating.
	st.Cull = m.PreimageBox([4]float64{-1, -1, float64(w) + 1, float64(h) + 1})
	outline, err := geom.Stroke(&fl, st)
	if err != nil {
		return mapGeomErr(err)
	}
	if !o.identity() {
		outline.TransformInPlace(m) // a stroke's outline is its own
	}
	cull := [4]float64{-1, -1, float64(w) + 1, float64(h) + 1}
	ofl, err := outline.Flatten(o.tol, &cull)
	if err != nil {
		return mapGeomErr(err)
	}
	// The outline's contours overlap at joins, caps and dashes. Summed signed
	// areas would count an overlap twice inside an edge pixel, so merge the
	// contours into their union first; a shape too big for the merge is
	// painted as it is. Contours that reach beyond the pixmap are cut to it
	// first, so the merge never works on edges far outside the picture.
	ofl = ofl.ClipTo(cull[0], cull[1], cull[2], cull[3])
	if res, err := drawResolve(&ofl); err == nil {
		ofl = res
	}
	return p.paintFlat(j, &ofl, raster.NonZero)
}

// FillColor paints one colour over the whole pixmap with the options' blend
// mode, composition, opacity and linear-light setting; there is no shape, so
// transform, clip and rule options are ignored.
func (p *Pixmap) FillColor(c color.NRGBA, opts ...DrawOption) error {
	o, err := newDrawOpts(opts)
	if err != nil {
		return err
	}
	o.clip = nil
	j, err := newDrawJob(p, SolidBrush(c), &o)
	if err != nil {
		return err
	}
	w, h := p.drawSize()
	if w == 0 || h == 0 {
		return nil
	}
	ones := make([]float32, w)
	for i := range ones {
		ones[i] = 1
	}
	for y := 0; y < h; y++ {
		j.row(y, 0, ones, nil)
	}
	return nil
}

// ClearColor replaces every pixel with c (converted to the pixmap's format;
// an alpha-less pixmap is mixed with its content by c's alpha).
func (p *Pixmap) ClearColor(c color.NRGBA) error {
	dp, err := newDrawPix(p)
	if err != nil {
		return err
	}
	w, h := p.drawSize()
	if w == 0 || h == 0 {
		return nil
	}
	if !dp.hasA && c.A < 255 {
		// no alpha to hold the transparency: mix with what is there
		return p.FillColor(c)
	}
	f := nrgbaF(c)
	buf := make([]float32, 4*w)
	ones := make([]float32, w)
	for i := 0; i < w; i++ {
		buf[4*i], buf[4*i+1], buf[4*i+2], buf[4*i+3] = f[0], f[1], f[2], f[3]
		ones[i] = 1
	}
	for y := 0; y < h; y++ {
		dp.store(y, 0, w, buf, ones)
	}
	return nil
}

// ClipPath runs fn on a copy of the pixmap and keeps its result only inside
// path: pixels outside are left as they are, pixels inside become the copy's
// result, and pixels along the edge mix the two by the path's coverage (exact
// area, or the pixel-centre test with [WithoutAntialiasing]) on premultiplied
// values of the stored encoding. fn sees the whole pixmap, so a blur at the
// edge draws on pixels outside the path; it must return a pixmap of the same
// size, which is converted back to the pixmap's format if it differs. Options
// are WithFillRule, WithoutAntialiasing, WithTransform and WithFlatness.
func (p *Pixmap) ClipPath(path Path, fn func(*Pixmap) (*Pixmap, error), opts ...DrawOption) error {
	o, err := newDrawOpts(opts)
	if err != nil {
		return err
	}
	dp, err := newDrawPix(p)
	if err != nil {
		return err
	}
	w, h := p.drawSize()
	if w == 0 || h == 0 {
		return nil
	}
	res, err := fn(p.Clone())
	if err != nil {
		return err
	}
	if res == nil || res.Rect.Dx() != w || res.Rect.Dy() != h {
		return fmt.Errorf("%w: the clipped operations must keep the pixmap's size", ErrOperation)
	}
	if res.Format != p.Format {
		if res, err = res.Convert(p.Format); err != nil {
			return err
		}
	}
	rp, err := newDrawPix(res)
	if err != nil {
		return err
	}
	g := path.g
	if !o.identity() {
		g = g.Transform(geom.Matrix(o.m))
	}
	cull := [4]float64{-1, -1, float64(w) + 1, float64(h) + 1}
	fl, err := g.Flatten(o.tol, &cull)
	if err != nil {
		return mapGeomErr(err)
	}
	r, err := raster.New(&fl, w, h, drawBandHeight(w), raster.Rule(o.rule), o.aa)
	if err != nil {
		return mapRasterErr(err)
	}
	if r.Empty() {
		return nil
	}
	nw := r.X1 - r.X0
	cov := make([]float32, r.BH*nw)
	a := make([]float32, 4*nw)
	b := make([]float32, 4*nw)
	first, end := r.Bands()
	for band := first; band < end; band++ {
		y0, y1 := r.Rows(band, cov)
		for y := y0; y < y1; y++ {
			c := cov[(y-y0)*nw : (y-y0+1)*nw]
			dp.load(y, r.X0, nw, a)
			rp.load(y, r.X0, nw, b)
			for i := 0; i < nw; i++ {
				if c[i] <= 0 {
					continue
				}
				pa, pb := a[4*i:4*i+4], b[4*i:4*i+4]
				var m [4]float32
				for k := 0; k < 3; k++ {
					x, z := pa[k]*pa[3], pb[k]*pb[3]
					m[k] = x + c[i]*(z-x)
				}
				m[3] = pa[3] + c[i]*(pb[3]-pa[3])
				if m[3] > 0 {
					pa[0], pa[1], pa[2], pa[3] = m[0]/m[3], m[1]/m[3], m[2]/m[3], m[3]
				} else {
					pa[0], pa[1], pa[2], pa[3] = 0, 0, 0, 0
				}
			}
			dp.store(y, r.X0, nw, a, c)
		}
	}
	return nil
}

// CloneRegion returns a copy of the pixels in r (relative to the pixmap's
// bounds). A rectangle that is empty or reaches outside the pixmap is an
// error.
func (p *Pixmap) CloneRegion(r image.Rectangle) (*Pixmap, error) {
	w, h := p.drawSize()
	if r.Empty() || r.Min.X < 0 || r.Min.Y < 0 || r.Max.X > w || r.Max.Y > h {
		return nil, fmt.Errorf("%w: region %v is not inside the %dx%d pixmap", ErrOperation, r, w, h)
	}
	return p.SubImage(r.Add(p.Rect.Min)).(*Pixmap).Clone(), nil
}

// CopyFromImage replaces the pixels at (x, y) (relative to the pixmap's
// bounds) with those of src, converted to the pixmap's format. A source that
// reaches outside the pixmap is an error and nothing changes.
func (p *Pixmap) CopyFromImage(src image.Image, x, y int) error {
	s := FromImage(src)
	if s == nil {
		return errNoPixels()
	}
	w, h := p.drawSize()
	sw, sh := s.Rect.Dx(), s.Rect.Dy()
	if x < 0 || y < 0 || x+sw > w || y+sh > h {
		return fmt.Errorf("%w: a %dx%d source at (%d, %d) does not fit the %dx%d pixmap", ErrOperation, sw, sh, x, y, w, h)
	}
	q, err := s.Convert(p.Format)
	if err != nil {
		return err
	}
	ch := p.Format.Channels()
	for row := 0; row < sh; row++ {
		do := (y+row)*p.Stride + x*ch
		so := row * q.Stride
		switch {
		case p.Pix8 != nil:
			copy(p.Pix8[do:do+sw*ch], q.Pix8[so:so+sw*ch])
		case p.Pix16 != nil:
			copy(p.Pix16[do:do+sw*ch], q.Pix16[so:so+sw*ch])
		default:
			copy(p.PixF[do:do+sw*ch], q.PixF[so:so+sw*ch])
		}
	}
	return nil
}

// drawResolve is boolean.Resolve under the non-zero rule, done separately for
// each group of contours whose bounding boxes touch: contours of different
// groups cannot meet, so the union of the whole is the union of the groups,
// and the groups are independent work (every dash of a dashed line is
// usually a group of its own).
func drawResolve(fl *geom.Flat) (geom.Flat, error) {
	n := len(fl.Figs)
	if n < 8 {
		return drawResolveOne(fl)
	}
	type box struct{ x0, y0, x1, y1 float64 }
	boxes := make([]box, n)
	for i, f := range fl.Figs {
		b := box{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		p := fl.Points(f)
		for k := 0; k+1 < len(p); k += 2 {
			b.x0, b.x1 = math.Min(b.x0, p[k]), math.Max(b.x1, p[k])
			b.y0, b.y1 = math.Min(b.y0, p[k+1]), math.Max(b.y1, p[k+1])
		}
		boxes[i] = b
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return boxes[order[a]].x0 < boxes[order[b]].x0 })
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	var active []int
	for _, i := range order {
		bi := boxes[i]
		keep := active[:0]
		for _, a := range active {
			ba := boxes[a]
			if ba.x1 < bi.x0 {
				continue
			}
			keep = append(keep, a)
			if ba.y1 >= bi.y0 && ba.y0 <= bi.y1 {
				parent[find(a)] = find(i)
			}
		}
		active = append(keep, i)
	}
	// Groups in order of their first contour.
	groupOf := map[int]int{}
	var groups [][]int
	for i := 0; i < n; i++ {
		r := find(i)
		g, ok := groupOf[r]
		if !ok {
			g = len(groups)
			groupOf[r] = g
			groups = append(groups, nil)
		}
		groups[g] = append(groups[g], i)
	}
	if len(groups) == 1 {
		return drawResolveOne(fl)
	}
	results := make([]geom.Flat, len(groups))
	errs := make([]error, len(groups))
	par.Rows(workersFor(0), len(groups), int64(len(fl.Pts))*64, func(lo, hi int) {
		for g := lo; g < hi; g++ {
			var sub geom.Flat
			for _, i := range groups[g] {
				f := fl.Figs[i]
				start := len(sub.Pts) / 2
				sub.Pts = append(sub.Pts, fl.Points(f)...)
				sub.Figs = append(sub.Figs, geom.Fig{Start: start, End: len(sub.Pts) / 2, Closed: f.Closed})
			}
			results[g], errs[g] = drawResolveOne(&sub)
		}
	})
	var out geom.Flat
	for g := range results {
		if errs[g] != nil {
			return geom.Flat{}, errs[g]
		}
		off := len(out.Pts) / 2
		out.Pts = append(out.Pts, results[g].Pts...)
		for _, f := range results[g].Figs {
			out.Figs = append(out.Figs, geom.Fig{Start: f.Start + off, End: f.End + off, Closed: f.Closed})
		}
	}
	return out, nil
}

// drawResolveOne merges the contours of one group: untouching simple contours
// need no sweep.
func drawResolveOne(fl *geom.Flat) (geom.Flat, error) {
	if res, ok := boolean.ResolveQuick(fl); ok {
		return res, nil
	}
	return boolean.Resolve(fl, boolean.NonZero)
}
