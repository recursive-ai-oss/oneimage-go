package pdf

import (
	"errors"
	"image"
	"math"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
	"recursiveai.org/go/oneimage/internal/shape"
)

// surface is the raster a page is drawn on: 8-bit RGBA with straight alpha,
// rows top to bottom, no padding.
//
// A group's surface covers only part of the page: (ox, oy) is the frame pixel
// its first pixel stands for, so painting always uses frame coordinates.
type surface struct {
	w, h   int
	ox, oy int
	pix    []uint8
}

func newSurface(w, h int) *surface { return &surface{w: w, h: h, pix: make([]uint8, 4*w*h)} }

// clipMask is the area the page's clips leave open: the pixels of box, each
// with the coverage mask gives (0..255), or fully open when mask is nil.
//
// A clip that nothing has painted under yet is kept as its outline (lazy) and
// only turned into a mask when the first paint asks for it, so content that
// pushes clips it never draws through costs a bounding box each.
type clipMask struct {
	box  image.Rectangle
	mask []uint8 // box.Dx() * box.Dy() bytes, or nil

	owned   bool      // mask was allocated for this clip (and counts in maskBytes)
	lazy    *lazyClip // the outline still to be applied to the clip below; box bounds the result
	lazyOwn int64     // bytes of the outline counted in lazyBytes
}

// lazyClip is a clip outline not yet turned into a mask.
type lazyClip struct {
	fl   geom.Flat
	rule raster.Rule
}

// maxLazyClipBytes bounds the outlines kept for clips that are not drawn through yet.
const maxLazyClipBytes = 64 << 20

// maxClipMaskBytes bounds the memory of all the clip masks alive at once.
const maxClipMaskBytes = 1 << 30

// pageDevice draws the calls of the interpreter onto a surface. It is the
// page device of the package: everything the interpreter resolved (fonts,
// colour spaces, images) arrives as plain data, and the device only paints.
//
// A device draws one page and is not safe for concurrent use. Painting always
// goes through d.surf, the paint helpers and the clip stack, so the groups,
// patterns, text and annotation code in the device_*.go files share one
// target: they swap d.surf for a group's own surface and push clips like the
// path operators do.
type pageDevice struct {
	device.Base

	cfg  *config
	page device.Page

	// post maps the interpreter's output space to the pixels of the frame;
	// the identity unless the page is stretched to a requested size.
	post geom.Matrix

	fw, fh int      // size of the frame in pixels, fixed before the page is drawn
	w, h   int      // the same, as the page was set up (BeginPage)
	surf   *surface // current paint target
	base   *surface // the page's own surface (surf is a group's while one is open)

	clips     []clipMask
	maskBytes int64
	lazyBytes int64

	err error // first fatal error (a limit); painting stops once set

	sc shape.Scratch
	rz raster.Scratch // the rasteriser's buffers, kept from shape to shape
	// live and full are the blocks of the row being painted that may hold
	// coverage and that hold coverage 1 (raster.Rasterizer.Live and Full);
	// set only while forCoverageIn calls its callback, nil when not known.
	live, full []uint64
	cov        []float32
	rowb       []float32

	colours *colourCache
	pics    *pictureCache

	// nesting is the number of groups, soft masks and pattern cells open at
	// once, checked against Limits.MaxNesting by enter.
	nesting int

	// decodedPixels counts the image pixels drawn on this page, against
	// Limits.MaxDecodedImagePixels.
	decodedPixels int64
	decoded       map[*device.Image]struct{}

	g groupState

	// jobs are the fills and strokes waiting to be painted (device_batch.go).
	jobs      []shapeJob
	jobPoints int
	pending   chan error // the batch being painted, if any
	workers   []*batchWorker

	// textPaths caches glyph outlines converted to engine paths (device_text.go).
	textPaths map[*device.Path]geom.Path
}

func newPageDevice(cfg *config, colours *colourCache, pics *pictureCache) *pageDevice {
	return &pageDevice{cfg: cfg, post: geom.Identity, colours: colours, pics: pics}
}

// fail records the first fatal error; later painting is skipped.
func (d *pageDevice) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}

func limitErr(what string, value, max int64) error {
	return &oneimage.LimitError{Format: "pdf", Limit: what, Value: value, Max: max}
}

// enter counts one more open group, soft mask or pattern cell and reports
// false (after recording the limit error) when that is past the nesting
// limit. Every successful enter is paired with a leave.
func (d *pageDevice) enter() bool {
	if lim := d.cfg.limits.MaxNesting; lim > 0 && d.nesting >= lim {
		d.fail(limitErr("nesting depth of groups, soft masks and patterns", int64(d.nesting+1), int64(lim)))
		return false
	}
	d.nesting++
	return true
}

func (d *pageDevice) leave() { d.nesting-- }

// BeginPage allocates the page's surface and puts the background on it.
func (d *pageDevice) BeginPage(p *device.Page) {
	d.page = *p
	d.w, d.h = d.fw, d.fh
	if d.w <= 0 || d.h <= 0 {
		d.w, d.h = roundSide(p.Width), roundSide(p.Height)
	}
	d.base = newSurface(d.w, d.h)
	d.surf = d.base
	bg := d.cfg.background
	if bg.A != 0 || bg.R != 0 || bg.G != 0 || bg.B != 0 {
		pix := d.base.pix
		for i := 0; i+3 < len(pix); i += 4 {
			pix[i], pix[i+1], pix[i+2], pix[i+3] = bg.R, bg.G, bg.B, bg.A
		}
	}
	d.clips = append(d.clips[:0], clipMask{box: image.Rect(0, 0, d.w, d.h)})
}

// roundSide is a side in pixels: the nearest whole number, at least 1.
func roundSide(v float64) int {
	if !(v >= 1) {
		return 1
	}
	if v > 1<<24 {
		return 1 << 24
	}
	return int(math.Floor(v + 0.5))
}

// topClip is the clip in force, with its mask made if it was still an outline.
func (d *pageDevice) topClip() *clipMask {
	if d.clips[len(d.clips)-1].lazy != nil {
		d.materializeClips()
	}
	return &d.clips[len(d.clips)-1]
}

// materializeClips turns the outlines of the clips on top of the stack into
// masks, from the lowest outline up, so a parent is always done before its child.
func (d *pageDevice) materializeClips() {
	b := len(d.clips) - 1
	for b > 0 && d.clips[b].lazy != nil {
		b--
	}
	for j := b + 1; j < len(d.clips); j++ {
		c := d.clips[j]
		if c.lazy == nil {
			continue
		}
		d.lazyBytes -= c.lazyOwn
		n := d.intersectNow(d.clips[j-1], &c.lazy.fl, c.lazy.rule)
		d.clips[j] = n
	}
}

// matrix is the transform from a call's user space to frame pixels.
func (d *pageDevice) matrix(m device.Matrix) geom.Matrix {
	g := geom.Matrix{m.A, m.B, m.C, m.D, m.E, m.F}
	if d.post == geom.Identity {
		return g
	}
	return g.Mul(d.post)
}

// geomPath converts a path of the interpreter to the engine's. A path with
// a non-finite coordinate is reported false: it draws nothing.
func geomPath(p *device.Path) (geom.Path, bool) {
	g := geom.Path{Verbs: make([]geom.Verb, 0, len(p.Verbs)), Pts: make([]float64, 0, 2*len(p.Points))}
	i := 0
	for _, v := range p.Verbs {
		n := v.Points()
		if i+n > len(p.Points) {
			break
		}
		switch v {
		case device.VerbMove:
			g.Verbs = append(g.Verbs, geom.MoveTo)
		case device.VerbLine:
			g.Verbs = append(g.Verbs, geom.LineTo)
		case device.VerbCubic:
			g.Verbs = append(g.Verbs, geom.CubicTo)
		case device.VerbClose:
			g.Verbs = append(g.Verbs, geom.Close)
		}
		for _, q := range p.Points[i : i+n] {
			if math.IsNaN(q.X) || math.IsInf(q.X, 0) || math.IsNaN(q.Y) || math.IsInf(q.Y, 0) {
				return geom.Path{}, false
			}
			g.Pts = append(g.Pts, q.X, q.Y)
		}
		i += n
	}
	return g, true
}

func rasterRule(r device.FillRule) raster.Rule {
	if r == device.EvenOdd {
		return raster.EvenOdd
	}
	return raster.NonZero
}

// flatTolerance is the flattening tolerance in pixels.
const flatTolerance = 0.1

// bandRows is how many rows one coverage band holds for a canvas w wide: about
// a quarter of a million coverage values.
func bandRows(w int) int { return max(1, min(256, (1<<18)/max(w, 1))) }

// forCoverage rasterises fl (frame pixels) and hands fn the coverage of every
// row it touches, cut to the clip in force when useClip is set. fn gets the
// row y, the first column x0 and the coverage of the columns from x0 on; it
// may change the slice, which is reused afterwards.
func (d *pageDevice) forCoverage(fl *geom.Flat, rule raster.Rule, useClip bool, fn func(y, x0 int, cov []float32)) {
	if d.err != nil || len(fl.Figs) == 0 {
		return
	}
	d.flushShapes()
	var c *clipMask
	if useClip {
		c = d.topClip()
	}
	d.forCoverageIn(fl, rule, c, fn)
}

// forCoverageIn is forCoverage cut to the clip c (the whole page when nil).
func (d *pageDevice) forCoverageIn(fl *geom.Flat, rule raster.Rule, c *clipMask, fn func(y, x0 int, cov []float32)) {
	if d.err != nil || len(fl.Figs) == 0 {
		return
	}
	box := image.Rect(0, 0, d.w, d.h)
	var mask []uint8
	if c != nil {
		box, mask = c.box, c.mask
	}
	if box.Empty() {
		return
	}
	r, err := raster.New(fl, d.w, d.h, bandRows(d.w), rule, true)
	if err != nil {
		if errors.Is(err, raster.ErrTooLarge) {
			d.fail(limitErr("edges of one shape", 0, raster.MaxEdges))
		}
		return
	}
	// The accumulation buffer is as large as the rows of a band times the
	// shape's width and is all zero between shapes, so one page's thousands of
	// shapes share it instead of each allocating and clearing its own.
	// A nested call (a paint that draws shapes itself) finds it taken and
	// allocates its own.
	r.SetScratch(d.rz)
	d.rz = raster.Scratch{}
	defer func() {
		d.rz = r.Scratch()
		r.Release()
	}()
	if r.Empty() {
		return
	}
	nw := r.X1 - r.X0
	need := r.BH * nw
	if cap(d.cov) < need {
		d.cov = make([]float32, need)
	}
	buf := d.cov[:need]
	first, end := r.Bands()
	for b := first; b < end; b++ {
		coverageBand(r, b, box, mask, buf, func(y, x0 int, row []float32, live, full []uint64) {
			d.live, d.full = live, full
			fn(y, x0, row)
			d.live, d.full = nil, nil
		})
	}
}

// coverageBand computes band b of r and hands fn every row of it inside box,
// with the coverage multiplied by the clip mask (nil when the clip is a box).
// buf holds r.BH rows of the shape's width. live and full are the liveness
// bits of the row (see raster.Rasterizer.Live and Full), or nil when the row
// does not start at the shape's left edge, where they would not line up, or,
// for full, when a mask changed the coverage.
func coverageBand(r *raster.Rasterizer, b int, box image.Rectangle, mask []uint8, buf []float32, fn func(y, x0 int, row []float32, live, full []uint64)) {
	nw := r.X1 - r.X0
	bw := box.Dx()
	y0, y1 := r.Rows(b, buf)
	lo, hi := max(r.X0, box.Min.X), min(r.X1, box.Max.X)
	if lo >= hi {
		return
	}
	for y := max(y0, box.Min.Y); y < min(y1, box.Max.Y); y++ {
		row := buf[(y-y0)*nw+(lo-r.X0) : (y-y0)*nw+(hi-r.X0)]
		if mask != nil {
			m := mask[(y-box.Min.Y)*bw+(lo-box.Min.X):]
			m = m[:len(row)]
			for i, v := range m {
				row[i] *= float32(v) * (1.0 / 255)
			}
		}
		// The liveness bits are counted from the shape's own left edge, so
		// they describe the row only when it starts there. A clip mask
		// changes the coverage, so blocks of coverage 1 are no longer known.
		var live, full []uint64
		if lo == r.X0 {
			live = r.Live(y - y0)
			if mask == nil {
				full = r.Full(y - y0)
			}
		}
		fn(y, lo, row, live, full)
	}
}

// paint is what a shape is filled with.
type paint struct {
	// cs holds the colour (red, green, blue in 0..1) and alpha its constant
	// opacity (ca or CA).
	cs    [4]float32
	alpha float32
	// src, when set, gives the colour of every pixel (shading and tiling
	// patterns) and cs is unused.
	src rowSource
	// blend is the blend mode and mask the soft mask of the graphics state;
	// the group code applies them (device_group.go).
	blend device.BlendMode
	mask  *device.SoftMask
}

// rowSource gives the colour of a run of pixels as straight-alpha RGBA
// floats, four per pixel, for the row y from column x0.
type rowSource interface {
	fillRow(y, x0 int, dst []float32)
}

// simple reports whether the paint is a plain source-over of one colour or
// a row source, with nothing from the group machinery to apply.
func (p *paint) simple() bool { return p.blend == device.BlendNormal && p.mask == nil }

// compositeRow lays the paint over row y from column x0 with the coverage
// cov: the one place pixels of a shape reach the surface.
func (d *pageDevice) compositeRow(y, x0 int, cov []float32, p *paint) {
	if !p.simple() || d.g.special {
		d.compositeAdvanced(y, x0, cov, p)
		return
	}
	d.compositeSimple(d.surf, y, x0, cov, p)
}

func (d *pageDevice) compositeSimple(s *surface, y, x0 int, cov []float32, p *paint) {
	n := len(cov)
	o := ((y-s.oy)*s.w + x0 - s.ox) * 4
	row := s.pix[o : o+n*4]
	if p.src == nil {
		if s != d.surf {
			shape.SolidRow(row, cov, &p.cs, p.alpha)
			return
		}
		compositeSolid(row, cov, p, d.live, d.full)
		return
	}
	compositeSource(row, cov, d.rowBuf(4*n), y, x0, p)
}

// compositeSource lays the colours p.src gives over row, with the coverage
// cov; buf holds four floats a pixel.
func compositeSource(row []uint8, cov, buf []float32, y, x0 int, p *paint) {
	p.src.fillRow(y, x0, buf)
	for i, c := range cov {
		if c <= 0 {
			continue
		}
		cs := [4]float32{buf[4*i], buf[4*i+1], buf[4*i+2], 0}
		shape.BlendPixel8(row[4*i:4*i+4:4*i+4], &cs, buf[4*i+3]*p.alpha, c)
	}
}

// compositeSolid lays the solid colour of p over row, whose coverage is cov;
// live and full, when set, are the liveness bits of the row (see
// raster.Rasterizer.Live and Full).
func compositeSolid(row []uint8, cov []float32, p *paint, live, full []uint64) {
	if live != nil {
		shape.SolidLive(row, cov, live, full, &p.cs, p.alpha)
		return
	}
	shape.SolidRow(row, cov, &p.cs, p.alpha)
}

func (d *pageDevice) rowBuf(n int) []float32 {
	if cap(d.rowb) < n {
		d.rowb = make([]float32, n)
	}
	return d.rowb[:n]
}

// fillFlat paints the area of fl with p, cut to the clip.
func (d *pageDevice) fillFlat(fl *geom.Flat, rule raster.Rule, p *paint) {
	d.forCoverage(fl, rule, true, func(y, x0 int, cov []float32) { d.compositeRow(y, x0, cov, p) })
}

// FillPath fills path with the fill colour of st.
func (d *pageDevice) FillPath(path *device.Path, rule device.FillRule, st *device.State) {
	if d.err != nil {
		return
	}
	p := d.paintFor(st.Fill, st.FillAlpha, st)
	if p == nil {
		return
	}
	g, ok := geomPath(path)
	if !ok {
		return
	}
	if d.batchable(p) {
		d.queueShape(shapeJob{g: g, m: d.matrix(st.CTM), rule: rasterRule(rule)}, p)
		return
	}
	fl, err := shape.FillFlat(g, d.matrix(st.CTM), flatTolerance, d.w, d.h, &d.sc)
	if err != nil {
		return
	}
	d.fillFlat(&fl, rasterRule(rule), p)
}

// StrokePath strokes path with the stroke colour and line parameters of st.
func (d *pageDevice) StrokePath(path *device.Path, st *device.State) {
	if d.err != nil {
		return
	}
	p := d.paintFor(st.Stroke, st.StrokeAlpha, st)
	if p == nil {
		return
	}
	g, ok := geomPath(path)
	if !ok {
		return
	}
	m := d.matrix(st.CTM)
	scale := m.MaxScale()
	if !(scale > 0) || math.IsInf(scale, 0) {
		return // the whole path collapses to a point
	}
	if d.batchable(p) {
		d.queueShape(shapeJob{g: g, m: m, rule: raster.NonZero, stroke: true, style: strokeStyle(st, scale)}, p)
		return
	}
	fl, err := shape.StrokeFlat(g, strokeStyle(st, scale), m, flatTolerance, d.w, d.h, 1, &d.sc)
	if err != nil {
		return
	}
	d.fillFlat(&fl, raster.NonZero, p)
}

// strokeStyle maps the line parameters of the graphics state. A width of 0
// is the thinnest line the device can draw (ISO 32000-2 8.4.3.2): one pixel.
func strokeStyle(st *device.State, scale float64) geom.Style {
	s := geom.Style{Width: st.LineWidth, MiterLimit: st.MiterLimit}
	if !(s.Width > 0) {
		s.Width = 1 / scale
	}
	switch st.Join {
	case device.RoundJoin:
		s.Join = geom.JoinRound
	case device.BevelJoin:
		s.Join = geom.JoinBevel
	}
	switch st.Cap {
	case device.RoundCap:
		s.Cap = geom.CapRound
	case device.ProjectingCap:
		s.Cap = geom.CapSquare
	}
	if !(s.MiterLimit >= 1) {
		s.MiterLimit = 10
	}
	if dash := st.Dash; len(dash) > 0 {
		sum, ok := 0.0, true
		for _, v := range dash {
			if !(v >= 0) || math.IsInf(v, 0) {
				ok = false
			}
			sum += v
		}
		// A dash array of only zeros, or with a negative entry, is not a
		// pattern: the line is solid.
		if ok && sum > 0 {
			s.Dash = append([]float64(nil), dash...)
			if len(s.Dash)%2 == 1 {
				s.Dash = append(s.Dash, dash...) // an odd array repeats with on and off swapped (8.4.3.6)
			}
			s.DashOffset = st.DashPhase
		}
	}
	return s
}

// Clip intersects the clip with path.
func (d *pageDevice) Clip(path *device.Path, rule device.FillRule, st *device.State) {
	if d.err != nil {
		d.pushClip(*d.topClip())
		return
	}
	g, ok := geomPath(path)
	if !ok {
		d.pushClip(*d.topClip())
		return
	}
	fl, err := shape.FillFlat(g, d.matrix(st.CTM), flatTolerance, d.w, d.h, &d.sc)
	if err != nil {
		d.pushClip(*d.topClip())
		return
	}
	d.pushClip(d.intersectClip(&fl, rasterRule(rule)))
}

// pushClip adds c to the clip stack, counting the limit on its depth.
func (d *pageDevice) pushClip(c clipMask) {
	if lim := d.cfg.limits.MaxClipDepth; lim > 0 && len(d.clips)-1 >= lim {
		d.fail(limitErr("clip depth", int64(len(d.clips)), int64(lim)))
	}
	// A copy of the clip in force shares its mask; the original owns it.
	if c.mask != nil && sameMask(c.mask, d.clips[len(d.clips)-1].mask) {
		c.owned = false
	}
	d.clips = append(d.clips, c)
}

// PopClip undoes the most recent clip.
func (d *pageDevice) PopClip() {
	if len(d.clips) > 1 {
		t := d.clips[len(d.clips)-1]
		if t.owned {
			d.maskBytes -= int64(len(t.mask))
		}
		d.lazyBytes -= t.lazyOwn
		d.clips = d.clips[:len(d.clips)-1]
	}
}

func sameMask(a, b []uint8) bool { return len(a) > 0 && len(b) > 0 && &a[0] == &b[0] }

// clipAlignedRect reports whether fl is one axis-aligned rectangle whose
// edges lie on pixel boundaries, and the pixels it covers.
func clipAlignedRect(fl *geom.Flat) (image.Rectangle, bool) {
	if len(fl.Figs) != 1 {
		return image.Rectangle{}, false
	}
	p := fl.Points(fl.Figs[0])
	n := len(p) / 2
	if n == 5 && p[0] == p[8] && p[1] == p[9] {
		n = 4 // the figure repeats its first point
	}
	if n != 4 {
		return image.Rectangle{}, false
	}
	var v [8]int
	for i := 0; i < 8; i++ {
		r := math.Round(p[i])
		if math.Abs(p[i]-r) > 1e-6 || math.Abs(r) > 1<<20 {
			return image.Rectangle{}, false
		}
		v[i] = int(r)
	}
	// Corners in order: each step moves along one axis only, alternating.
	vertical := v[0] == v[2] && v[3] == v[5] && v[4] == v[6] && v[7] == v[1]
	horizontal := v[1] == v[3] && v[2] == v[4] && v[5] == v[7] && v[6] == v[0]
	if !vertical && !horizontal {
		return image.Rectangle{}, false
	}
	return image.Rect(min(v[0], v[2], v[4], v[6]), min(v[1], v[3], v[5], v[7]),
		max(v[0], v[2], v[4], v[6]), max(v[1], v[3], v[5], v[7])), true
}

// intersectClip returns the top clip narrowed to the area of fl. The mask is
// made later, when something is painted under it, unless the outlines kept
// for that have grown large.
func (d *pageDevice) intersectClip(fl *geom.Flat, rule raster.Rule) clipMask {
	parent := d.clips[len(d.clips)-1]
	if parent.box.Empty() {
		return clipMask{}
	}
	size := int64(len(fl.Pts))*8 + int64(len(fl.Figs))*24 + 64
	if d.lazyBytes+size > maxLazyClipBytes {
		return d.intersectNow(*d.topClip(), fl, rule)
	}
	box := parent.box.Intersect(flatPixelBounds(fl))
	if box.Empty() {
		return clipMask{}
	}
	cp := geom.Flat{Pts: append([]float64(nil), fl.Pts...), Figs: append([]geom.Fig(nil), fl.Figs...)}
	d.lazyBytes += size
	return clipMask{box: box, lazy: &lazyClip{fl: cp, rule: rule}, lazyOwn: size}
}

// flatPixelBounds is the pixels a flattened path can touch.
func flatPixelBounds(fl *geom.Flat) image.Rectangle {
	if len(fl.Pts) < 2 {
		return image.Rectangle{}
	}
	x0, y0, x1, y1 := fl.Pts[0], fl.Pts[1], fl.Pts[0], fl.Pts[1]
	for i := 2; i+1 < len(fl.Pts); i += 2 {
		x0, x1 = min(x0, fl.Pts[i]), max(x1, fl.Pts[i])
		y0, y1 = min(y0, fl.Pts[i+1]), max(y1, fl.Pts[i+1])
	}
	const lim = 1 << 24
	c := func(v float64) int { return int(math.Max(-lim, math.Min(lim, v))) }
	return image.Rect(c(math.Floor(x0)), c(math.Floor(y0)), c(math.Ceil(x1)), c(math.Ceil(y1)))
}

// intersectNow is parent (a clip with its mask made) narrowed to the area of
// fl, with the new mask made at once.
func (d *pageDevice) intersectNow(parent clipMask, fl *geom.Flat, rule raster.Rule) clipMask {
	parent.owned, parent.lazy, parent.lazyOwn = false, nil, 0
	if parent.box.Empty() {
		return parent
	}
	// A rectangle on whole pixels (the usual form BBox or W n on a pixel
	// grid) is a box: no mask to rasterise, so a page that clips a million
	// times costs a million small steps.
	if rc, ok := clipAlignedRect(fl); ok {
		box := parent.box.Intersect(rc)
		switch {
		case box.Empty():
			return clipMask{}
		case parent.mask == nil:
			return clipMask{box: box}
		case box == parent.box:
			return parent
		}
	}
	r, err := raster.New(fl, d.w, d.h, bandRows(d.w), rule, true)
	if err != nil || r.Empty() {
		if err == nil {
			r.Release()
		}
		return clipMask{} // nothing is inside: everything is clipped away
	}
	box := parent.box.Intersect(image.Rect(r.X0, r.Y0, r.X1, r.Y1))
	r.Release()
	if box.Empty() {
		return clipMask{}
	}
	if d.maskBytes+int64(box.Dx())*int64(box.Dy()) > maxClipMaskBytes {
		d.fail(limitErr("memory of clip masks", d.maskBytes, maxClipMaskBytes))
		return parent
	}
	mask := make([]uint8, box.Dx()*box.Dy())
	bw := box.Dx()
	// forCoverage applies the parent clip, so the mask is the intersection.
	d.forCoverageIn(fl, rule, &parent, func(y, x0 int, cov []float32) {
		m := mask[(y-box.Min.Y)*bw+(x0-box.Min.X):]
		for i, c := range cov {
			m[i] = uint8(c*255 + 0.5)
		}
	})
	full := true
	for _, v := range mask {
		if v != 255 {
			full = false
			break
		}
	}
	if full {
		return clipMask{box: box}
	}
	d.maskBytes += int64(len(mask))
	return clipMask{box: box, mask: mask, owned: true}
}
