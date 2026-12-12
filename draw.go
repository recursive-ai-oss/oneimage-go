package oneimage

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"sync"

	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/par"
	"recursiveai.org/go/oneimage/internal/raster"
	"recursiveai.org/go/oneimage/internal/shape"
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
	var o drawOpts
	err := initDrawOpts(&o, opts)
	return o, err
}

// initDrawOpts is newDrawOpts into o, which keeps the caller from copying it.
func initDrawOpts(o *drawOpts, opts []DrawOption) error {
	*o = drawOpts{opacity: 1, m: IdentityMatrix, aa: true, tol: DefaultFlatnessTolerance}
	for _, f := range opts {
		if f != nil {
			f(o)
		}
	}
	if o.err != nil {
		return o.err
	}
	if !o.m.finite() {
		return fmt.Errorf("%w: transform is not finite", ErrOperation)
	}
	return nil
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
	j := new(drawJob)
	if err := j.init(dp, p, brush, o); err != nil {
		return nil, err
	}
	return j, nil
}

// init prepares j, which keeps its row buffers, to paint brush on p through dp.
func (j *drawJob) init(dp *drawPix, p *Pixmap, brush Brush, o *drawOpts) error {
	if brush == nil {
		return fmt.Errorf("%w: drawing without a brush", ErrOperation)
	}
	if !dp.hasA && !o.comp.keepsOpaque() {
		return fmt.Errorf("%w: composition %s would make an image without alpha transparent", ErrOperation, o.comp)
	}
	*j = drawJob{dp: dp, o: o, pt: j.pt, bd: j.bd}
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
	return nil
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
		t := bandTaskPool.Get().(*bandTask)
		t.r, t.j, t.first, t.nw, t.bh = r, j, first, nw, bh
		par.Run(workersFor(0), end-first, int64(nw)*int64(r.Y1-r.Y0)*8, t)
		t.r, t.j = nil, nil
		bandTaskPool.Put(t)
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

// bandTask paints a range of the bands of one shape; the workers of par.Run
// each take a range. It is kept between fills so that spreading a large
// shape over goroutines allocates nothing.
type bandTask struct {
	r             *raster.Rasterizer
	j             *drawJob
	first, nw, bh int
}

var bandTaskPool = sync.Pool{New: func() any { return new(bandTask) }}

func (t *bandTask) Range(lo, hi int) {
	rc, jc := *t.r, *t.j
	rc.ResetScratch()
	sc := drawScratchPool.Get().(*drawScratch)
	jc.pt, jc.bd = sc.pt, sc.bd
	rc.SetScratch(sc.rz)
	nw, bh := t.nw, t.bh
	if cap(sc.cov) < bh*nw {
		sc.cov = make([]float32, bh*nw)
	}
	cov := sc.cov[:bh*nw]
	for b := t.first + lo; b < t.first+hi; b++ {
		y0, y1 := rc.Rows(b, cov)
		for y := y0; y < y1; y++ {
			jc.row(y, rc.X0, cov[(y-y0)*nw:(y-y0+1)*nw], rc.Live(y-y0))
		}
	}
	sc.pt, sc.bd, sc.rz = jc.pt, jc.bd, rc.Scratch()
	drawScratchPool.Put(sc)
}

// rowLive paints a row of a solid fast job through its live blocks, joining
// neighbouring blocks into one run.
func (j *drawJob) rowLive(y, x0 int, cov []float32, live []uint64) {
	p := j.dp.p
	row := p.Pix8[y*p.Stride+x0*4 : y*p.Stride+(x0+len(cov))*4]
	shape.SolidLive(row, cov, live, nil, &j.solid, j.solid[3]*float32(j.o.opacity))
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
	op := float32(j.o.opacity)
	if j.isSolid {
		shape.SolidRow(row, cov[:n], &j.solid, j.solid[3]*op)
		return
	}
	j.painter.paintRow(x, y, nil, pt, false)
	for i := 0; i < n; i++ {
		c := cov[i]
		if c <= 0 {
			continue
		}
		d := row[4*i : 4*i+4 : 4*i+4]
		cs := [4]float32{pt[4*i], pt[4*i+1], pt[4*i+2], pt[4*i+3]}
		shape.BlendPixel8(d, &cs, cs[3]*op, c)
	}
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
	st := fillStatePool.Get().(*fillState)
	defer st.release()
	if err := initDrawOpts(&st.o, opts); err != nil {
		return err
	}
	if err := st.dp.init(p); err != nil {
		return err
	}
	if err := st.job.init(&st.dp, p, brush, &st.o); err != nil {
		return err
	}
	w, h := p.drawSize()
	if w == 0 || h == 0 {
		return nil
	}
	fl, err := shape.FillFlat(path.g, geom.Matrix(st.o.m), st.o.tol, w, h, &st.sc)
	if err != nil {
		return mapGeomErr(err)
	}
	return p.paintFlatWith(&st.ras, &st.job, &fl, raster.Rule(st.o.rule))
}

// fillState is what one FillPath works in, kept between calls so that filling
// small shapes in a loop allocates nothing once it has warmed up.
type fillState struct {
	o   drawOpts
	dp  drawPix
	job drawJob
	sc  shape.Scratch
	ras raster.Rasterizer
}

var fillStatePool = sync.Pool{New: func() any { return new(fillState) }}

// release drops what the call referred to and gives the state back. A state
// that grew past a few hundred kilobytes is left to the collector.
func (st *fillState) release() {
	st.o = drawOpts{}
	st.dp = drawPix{}
	st.job = drawJob{pt: st.job.pt, bd: st.job.bd}
	if st.ras.Edges() > 1<<14 {
		st.ras = raster.Rasterizer{}
	}
	st.sc.Trim(1 << 14)
	fillStatePool.Put(st)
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
	fl, err := shape.FillFlat(g, geom.Matrix(o.m), o.tol, w, h, nil)
	if err != nil {
		return mapGeomErr(err)
	}
	return p.paintFlat(j, &fl, rule)
}

func (p *Pixmap) paintFlat(j *drawJob, fl *geom.Flat, rule raster.Rule) error {
	return p.paintFlatWith(nil, j, fl, rule)
}

func (p *Pixmap) paintFlatWith(r *raster.Rasterizer, j *drawJob, fl *geom.Flat, rule raster.Rule) error {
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
	if r == nil {
		var err error
		if r, err = raster.New(fl, w, h, bh, rule, j.o.aa); err != nil {
			return mapRasterErr(err)
		}
	} else if err := r.Reset(fl, w, h, bh, rule, j.o.aa); err != nil {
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
	ofl, err := shape.StrokeFlat(path.g, st, m, o.tol, w, h, workersFor(0), nil)
	if err != nil {
		return mapGeomErr(err)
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
