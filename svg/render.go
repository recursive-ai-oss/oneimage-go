package svg

import (
	"context"
	"image"
	"math"
	"strings"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/blend"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/par"
	"recursiveai.org/go/oneimage/internal/raster"
)

type rect struct{ x0, y0, x1, y1 float64 }

func (a rect) w() float64 { return a.x1 - a.x0 }
func (a rect) h() float64 { return a.y1 - a.y0 }
func (a rect) union(b rect) rect {
	return rect{math.Min(a.x0, b.x0), math.Min(a.y0, b.y0), math.Max(a.x1, b.x1), math.Max(a.y1, b.y1)}
}

// renderer is the state of one render: the budgets and the chain of
// references being followed.
type renderer struct {
	// lineAbove and lineBelow are the line box of the text being laid out,
	// measured from its baseline, for baseline-shift keywords that align to it.
	lineAbove, lineBelow float64
	// ctx is the render call's context; nil when nothing can cancel it.
	// pictureBlur is set for a filter applied to a picture from elsewhere.
	pictureBlur bool
	ctx         context.Context
	doc         *Document
	cfg         *config
	lim         *Limits
	refStack    []*node
	// refBase is where the innermost marker's content starts in refStack: a
	// use may instantiate again what an enclosing marker's content already
	// instantiates, because a marker is never drawn inside itself, which
	// ends the recursion one level down (SVG 2, section 11.6).
	refBase int
	// glyphStroke is set while the strokes of text glyphs are drawn.
	glyphStroke bool
	layerDepth  int
	filtDepth   int
	inst        int64
	// budget counts what a render and the image documents it draws share:
	// image bytes, text characters, and the path segments of nested documents
	// parsed while drawing. It starts from the document's own parse totals and
	// belongs to this render alone, so rendering twice, or at the same time,
	// gives the same result.
	budget   *sharedBudget
	inUse    int
	cycCache map[*node]bool
	// measured counts elements measured for bounding boxes through
	// references; maskLoops remembers which masks lead back to themselves.
	measured  int64
	maskLoops map[*node]bool
	patDepth  int
	// pending is painted pixels not yet added to the budget, and stops the
	// colour stops of the gradients already read.
	pending     int64
	stops       map[*node][]stopT
	styled      map[*node]*style // styleOf results
	layerPool   [][]float32      // zeroed buffers of finished layers
	filterOwner *node            // the element whose filter is running
	canvas      image.Rectangle  // the whole render, for work that must not depend on the band
	// bboxStroke makes bounding boxes include strokes (the stroke-box).
	bboxStroke bool
}

// cancelled reports the render context's error, wrapped, once it is done.
func (r *renderer) cancelled() error {
	if max := int64(r.lim.MaxInstancedContent); r.budget.read.Load() > max {
		return errLimit("instanced content", max+1, max)
	}
	if max := r.maxMeasured(); r.measured > max {
		return errLimit("instances", max+1, max)
	}
	if r.ctx == nil {
		return nil
	}
	return ctxErr(r.ctx)
}

// newRenderer starts a renderer for d that counts against b; a nil b is a
// fresh budget holding what parsing already counted.
func newRenderer(d *Document, b *sharedBudget) *renderer {
	if b == nil {
		b = newBudget(d.cfg.budget.segments.Load())
	}
	return &renderer{doc: d, cfg: d.cfg, lim: &d.cfg.limits, budget: b}
}

// Blurs follow the deviation at which a renderer turns from the exact kernel
// to box blurs: documents drawn on their own use 2 (the point the SVG test
// collection's references change over at), and a filter applied to a picture
// from elsewhere uses 6, where the CSS blur() of a page does, so the two
// give the same pixels (Filter Effects 1 section 9.15 defines blur() as
// feGaussianBlur).
const (
	documentExactBlurTo = 2 - 1e-9 // exact strictly below 2
	pictureExactBlurTo  = 6
)

func (r *renderer) exactBlurTo() float64 {
	if r.pictureBlur {
		return pictureExactBlurTo
	}
	return documentExactBlurTo
}

// rctx is the drawing context passed down the tree.
type rctx struct {
	ctm mat
	st  *style
	vp  [2]float64 // viewport size in user units, for percentages
	dst *layer
}

func (r *renderer) countInstance() error {
	if r.inUse > 0 {
		r.inst++
		if r.inst > int64(r.lim.MaxInstances) {
			return errLimit("instances", r.inst, int64(r.lim.MaxInstances))
		}
	}
	return nil
}

func (r *renderer) pushRef(n *node) (bool, error) {
	for _, s := range r.refStack[r.refBase:] {
		if s == n {
			return false, nil // a cycle: the reference is dangling
		}
	}
	if len(r.refStack)+1 > r.lim.MaxReferenceDepth {
		return false, errLimit("reference depth", int64(len(r.refStack)+1), int64(r.lim.MaxReferenceDepth))
	}
	r.refStack = append(r.refStack, n)
	return true, nil
}
func (r *renderer) popRef() { r.refStack = r.refStack[:len(r.refStack)-1] }

// ---- Document rendering ----

func checkOutput(w, h int, lim oneimage.Limits) error {
	if w <= 0 || h <= 0 {
		return &oneimage.FormatError{Format: formatName, Msg: "the output size must be positive"}
	}
	return lim.CheckFrame(formatName, w, h)
}

// renderSize resolves a requested output size by [oneimage.FitRenderSize].
func (d *Document) renderSize(width, height int) (int, int, error) {
	return oneimage.FitRenderSize(d.w, d.h, width, height)
}

// Render draws the document at width by height pixels. Both zero means the
// natural size rounded up; one zero side follows the document's aspect ratio
// (rounded up, at least 1). With both given, the document's natural-size box
// is stretched to fill exactly the raster, so choose a size with its aspect
// ratio unless stretching is wanted. The result is an 8-bit NRGBA pixmap,
// transparent where nothing is drawn unless [WithBackground] says otherwise.
func (d *Document) Render(width, height int, opts ...RenderOption) (*oneimage.Pixmap, error) {
	return d.RenderContext(context.Background(), width, height, opts...)
}

// RenderContext is [Document.Render] that stops when ctx is done. The context
// is checked before each element is drawn, before each filter primitive and
// between the bands of the render, so a cancelled render does at most one
// element's more work; the error wraps ctx.Err().
func (d *Document) RenderContext(ctx context.Context, width, height int, opts ...RenderOption) (*oneimage.Pixmap, error) {
	width, height, err := d.renderSize(width, height)
	if err != nil {
		return nil, err
	}
	return d.RenderRegionContext(ctx, width, height, image.Rect(0, 0, width, height), opts...)
}

// RenderRegion draws only region of the width by height render; the size
// follows the rules of [Document.Render]. The result has the region's size and
// its pixels equal that part of a whole render.
func (d *Document) RenderRegion(width, height int, region image.Rectangle, opts ...RenderOption) (*oneimage.Pixmap, error) {
	return d.RenderRegionContext(context.Background(), width, height, region, opts...)
}

// RenderRegionContext is [Document.RenderRegion] that stops when ctx is done;
// see [Document.RenderContext].
func (d *Document) RenderRegionContext(ctx context.Context, width, height int, region image.Rectangle, opts ...RenderOption) (*oneimage.Pixmap, error) {
	pm, _, err := d.renderRegion(ctx, width, height, region, opts)
	return pm, err
}

// renderRegion is RenderRegionContext that also returns the budget the render
// counted against, so tests can compare totals.
func (d *Document) renderRegion(ctx context.Context, width, height int, region image.Rectangle, opts []RenderOption) (*oneimage.Pixmap, *sharedBudget, error) {
	width, height, err := d.renderSize(width, height)
	if err != nil {
		return nil, nil, err
	}
	rc := renderConfig{bg: d.cfg.bg}
	for _, o := range opts {
		if o != nil {
			o.applyRender(&rc)
		}
	}
	if err := checkOutput(width, height, d.cfg.imgLimits); err != nil {
		return nil, nil, err
	}
	region = region.Intersect(image.Rect(0, 0, width, height))
	if region.Empty() {
		return nil, nil, &oneimage.FormatError{Format: formatName, Msg: "the region is outside the render"}
	}
	if err := d.cfg.imgLimits.CheckFrame(formatName, region.Dx(), region.Dy()); err != nil {
		return nil, nil, err
	}
	out := oneimage.NewPixmap(image.Rect(0, 0, region.Dx(), region.Dy()), oneimage.NRGBA8)
	// The text, image and path-segment budgets are those of the render, not of
	// a band: the first band is charged to the render's counters, and the
	// bands after it draw the same elements again for their own rows without
	// being charged twice, so the total does not depend on how many bands the
	// size splits into. Each later band is still held to the limits alone.
	rb := newBudget(d.cfg.budget.segments.Load())
	// Offscreen work goes band by band so memory follows the region's width.
	// A large region is cut into at most svgBands bands whatever the machine,
	// and the bands are drawn side by side: a band draws only what reaches its
	// rows, and a region renders to the same pixels as the whole.
	bandRows := max(1, min(region.Dy(), (4<<20)/region.Dx()))
	if region.Dx()*region.Dy() >= svgBandMinPixels {
		bandRows = min(bandRows, max(svgBandMinRows, (region.Dy()+svgBands-1)/svgBands))
	}
	nb := (region.Dy() + bandRows - 1) / bandRows
	budgets := make([]*sharedBudget, nb)
	// The whole picture sets what may be painted, so that a region of a
	// picture that renders whole renders too.
	rb.maxPaint = paintBudget(d.cfg.limits.MaxPaintPasses, width, height)
	budgets[0] = rb
	for i := 1; i < nb; i++ {
		budgets[i] = newBudget(d.cfg.budget.segments.Load())
		// What is painted adds up over the bands.
		budgets[i].painted = rb.painted
		budgets[i].maxPaint = rb.maxPaint
		budgets[i].tiles = rb.tiles
		budgets[i].pictures = rb.pictures
	}
	errs := make([]error, nb)
	one := func(i int) {
		if err := ctxErr(ctx); err != nil {
			errs[i] = err
			return
		}
		y := region.Min.Y + i*bandRows
		band := image.Rect(region.Min.X, y, region.Max.X, min(y+bandRows, region.Max.Y))
		l, err := d.renderBand(ctx, width, height, band, budgets[i])
		if err != nil {
			errs[i] = err
			return
		}
		l.underlay(rc.bg)
		off := (band.Min.Y - region.Min.Y) * out.Stride
		l.toStraight8(out.Pix8[off:], out.Stride, band)
		putBandLayer(l)
	}
	// With patterns the first band is drawn alone: the bands beside each other
	// after it find its tiles made, instead of each holding its own.
	first := 0
	if nb > 1 && d.hasPattern() {
		one(0)
		first = 1
	}
	par.Rows(oneimage.Parallelism(), nb-first, int64(region.Dx())*int64(region.Dy())*16, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			one(first + i)
		}
	})
	for _, err := range errs {
		if err != nil {
			return nil, nil, err
		}
	}
	return out, rb, nil
}

func (d *Document) hasPattern() bool {
	for _, n := range d.ids {
		if n.name == "pattern" {
			return true
		}
	}
	return false
}

func (d *Document) renderBand(ctx context.Context, width, height int, band image.Rectangle, b *sharedBudget) (*layer, error) {
	r := newRenderer(d, b)
	r.ctx = ctx
	r.canvas = image.Rect(0, 0, width, height)
	l := newBandLayer(band)
	if err := d.drawOnto(r, l, scaleM(float64(width)/d.w, float64(height)/d.h)); err != nil {
		putBandLayer(l)
		return nil, err
	}
	return l, nil
}

// drawOnto draws the document onto l with base mapping the document's natural
// size (width by height user units) to device pixels.
func (d *Document) drawOnto(r *renderer, l *layer, base mat) error {
	vp := [2]float64{d.w, d.h}
	root := d.root
	st := r.resolveStyle(root, r.rootStyle())
	if isDisplayNone(root) || !r.conditionsPass(root) {
		return nil
	}
	// The root's transform works on the viewport, after the viewBox mapping,
	// around the centre of the viewport unless transform-origin says otherwise
	// (SVG 2 section 8.5, CSS Transforms 1).
	m := base
	if _, ok := root.get("transform"); ok {
		rn := *root
		rn.attrs = append([]attr(nil), root.attrs...)
		if _, ok := rn.get("transform-origin"); !ok {
			rn.attrs = append(rn.attrs, attr{"transform-origin", "50% 50%"})
		}
		if t, ok := r.elemTransform(&rn, &rctx{ctm: ident, st: st, vp: vp, dst: l}, st, nil); ok {
			m = m.mul(t)
		}
	}
	if d.hasVB {
		vp = [2]float64{d.vb.w, d.vb.h}
		m = m.mul(viewBoxTransform(d.vb, d.aspect, d.w, d.h))
	}
	if v, ok := root.get("background-color"); ok {
		if bc, n, ok := parseColorPrefix(strings.TrimSpace(v)); ok && n == len(strings.TrimSpace(v)) {
			p := premulColor(bc, 1)
			for i := 0; i < len(l.pix); i += 4 {
				copy(l.pix[i:i+4], p[:])
			}
		}
	}
	if err := r.renderRoot(root, &rctx{ctm: m, st: st, vp: vp, dst: l}); err != nil {
		return err
	}
	return r.flushWork()
}

func (r *renderer) renderRoot(root *node, c *rctx) error {
	return r.drawEffects(root, c, func(nc *rctx) error { return r.drawChildren(root, nc) })
}

// ---- Element dispatch ----

func isGraphic(name string) bool {
	switch name {
	case "g", "a", "svg", "use", "switch", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "image", "text":
		return true
	}
	return false
}

func (r *renderer) languageMatches(v string) bool {
	for _, tag := range strings.Split(v, ",") {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		for _, u := range r.cfg.languages {
			if asciiEqualFold(tag, u) {
				return true
			}
			if i := strings.IndexByte(tag, '-'); i > 0 && asciiEqualFold(tag[:i], u) {
				return true
			}
			if i := strings.IndexByte(u, '-'); i > 0 && asciiEqualFold(u[:i], tag) {
				return true
			}
		}
	}
	return false
}

// conditionsPass evaluates the conditional processing attributes (SVG 1.1
// section 5.8).
func (r *renderer) conditionsPass(n *node) bool {
	if v, ok := n.get("systemLanguage"); ok && !r.languageMatches(v) {
		return false
	}
	if v, ok := n.get("requiredExtensions"); ok && strings.TrimSpace(v) != "" || ok && v == "" {
		return false
	}
	return true
}

func (r *renderer) drawChildren(n *node, c *rctx) error {
	for _, k := range n.kids {
		if k.isText() {
			continue
		}
		if k.ns != nsSVG {
			r.rereadUsed(k)
			continue
		}
		if err := r.renderElement(k, c); err != nil {
			return err
		}
	}
	return nil
}

func isDisplayNone(n *node) bool {
	v, ok := n.get("display")
	return ok && keyword(v) == "none"
}

// renderElement draws one element with its transform and group effects.
func (r *renderer) renderElement(n *node, c *rctx) error {
	if err := r.cancelled(); err != nil {
		return err
	}
	r.rereadUsed(n)
	if !isGraphic(n.name) || isDisplayNone(n) || !r.conditionsPass(n) {
		return nil
	}
	if err := r.countInstance(); err != nil {
		return err
	}
	return r.renderResolved(n, c, r.resolveStyle(n, c.st))
}

func (r *renderer) renderResolved(n *node, c *rctx, st *style) error {
	m := c.ctm
	if t, ok := r.elemTransform(n, c, st, nil); ok {
		m = m.mul(t)
	}
	if !m.finite() || m.det() == 0 {
		return nil
	}
	nc := &rctx{ctm: m, st: st, vp: c.vp, dst: c.dst}
	return r.drawEffects(n, nc, func(cc *rctx) error { return r.drawContent(n, cc) })
}

// elemTransform is the matrix of n's transform attribute, with the
// transform-origin and transform-box properties applied (CSS Transforms 1
// section 6). An invalid transform is ignored.
func (r *renderer) elemTransform(n *node, c *rctx, st *style, bb *rect) (mat, bool) {
	return r.attrTransform(n, "transform", c, st, bb)
}

// attrTransform is elemTransform for a transform-valued attribute with another
// name (gradientTransform, patternTransform); the node's transform-origin
// applies to it as well.
func (r *renderer) attrTransform(n *node, attrName string, c *rctx, st *style, bb *rect) (mat, bool) {
	t := ident
	have := false
	if v, ok := n.get(attrName); ok {
		if m, ok := parseTransform(v); ok {
			t, have = m, true
		}
	}
	// The individual transform properties come before transform: the matrix
	// is translate, rotate, scale, then transform (CSS Transforms 2 section 3).
	var indiv [3]string
	hasIndiv := false
	if attrName == "transform" {
		for i, name := range [3]string{"css-translate", "css-rotate", "css-scale"} {
			if v, ok := n.get(name); ok && keyword(v) != "none" {
				indiv[i], hasIndiv = v, true
			}
		}
	}
	if !have && !hasIndiv {
		return ident, false
	}
	// box is the transform-box: the nearest viewport by default
	// (CSS Transforms 1 section 6: view-box).
	box := rect{0, 0, c.vp[0], c.vp[1]}
	if tb, ok := n.get("transform-box"); ok {
		switch keyword(tb) {
		case "fill-box", "content-box", "stroke-box", "border-box":
			if bb == nil {
				if b, ok := r.nodeBBox(n, &rctx{ctm: ident, st: st, vp: c.vp, dst: c.dst}); ok {
					box = b
				}
			} else {
				box = *bb
			}
		}
	}
	if hasIndiv {
		t = individualTransform(indiv, box, st.fontSize).mul(t)
		if !t.finite() {
			t = ident
		}
		have = true
	}
	ov, ok := n.get("transform-origin")
	if !ok {
		return t, have
	}
	f := strings.Fields(keyword(ov))
	if len(f) == 0 || len(f) > 3 {
		return t, true
	}
	axis := func(s string, horiz bool, size float64, lo float64) (float64, bool) {
		switch s {
		case "left", "top":
			return lo, true
		case "center":
			return lo + size/2, true
		case "right", "bottom":
			return lo + size, true
		}
		l, ok := parseLength(s)
		if !ok {
			return 0, false
		}
		switch l.unit {
		case unitPct:
			return lo + size*l.v/100, true
		case unitEm:
			return lo + l.v*st.fontSize, true
		case unitEx:
			return lo + l.v*st.fontSize/2, true
		}
		return lo + l.v, true
	}
	// keywords may come in either order: "top left"
	x, y := f[0], "center"
	if len(f) >= 2 {
		y = f[1]
	}
	if len(f) == 1 && (x == "top" || x == "bottom") {
		x, y = "center", x
	}
	if len(f) >= 2 && (x == "top" || x == "bottom" || y == "left" || y == "right") {
		x, y = y, x
	}
	ox, ok1 := axis(x, true, box.w(), box.x0)
	oy, ok2 := axis(y, false, box.h(), box.y0)
	if !ok1 || !ok2 {
		return t, true
	}
	return translate(ox, oy).mul(t).mul(translate(-ox, -oy)), true
}

// individualTransform builds the matrix of the translate, rotate and scale
// properties (CSS Transforms 2 sections 4-6). Percentages in translate are
// relative to the reference box. A value that does not parse is ignored, as
// an invalid declaration is. Rotations about an axis other than z, and the
// z components, have no effect in a flat drawing.
func individualTransform(v [3]string, box rect, fontSize float64) mat {
	m := ident
	if v[0] != "" {
		f := strings.Fields(keyword(v[0]))
		if len(f) >= 1 && len(f) <= 3 {
			var d [3]float64
			ok := true
			for i, s := range f {
				l, lok := parseLength(s)
				if !lok || (l.unit == unitNone && l.v != 0 && !endsWithUnit(s)) {
					ok = false
					break
				}
				size := box.w()
				if i == 1 {
					size = box.h()
				}
				switch l.unit {
				case unitPct:
					d[i] = size * l.v / 100
				case unitEm:
					d[i] = l.v * fontSize
				case unitEx:
					d[i] = l.v * fontSize / 2
				default:
					d[i] = l.v
				}
			}
			if ok {
				m = m.mul(translate(d[0], d[1]))
			}
		}
	}
	if v[1] != "" {
		if a, ok := parseRotateProperty(keyword(v[1])); ok {
			sn, cs := math.Sincos(a)
			m = m.mul(mat{cs, sn, -sn, cs, 0, 0})
		}
	}
	if v[2] != "" {
		f := strings.Fields(keyword(v[2]))
		if len(f) >= 1 && len(f) <= 3 {
			var d [3]float64
			ok := true
			for i, s := range f {
				if strings.HasSuffix(s, "%") {
					n, nok := parseNumber(strings.TrimSuffix(s, "%"))
					d[i], ok = n/100, ok && nok
				} else {
					n, nok := parseNumber(s)
					d[i], ok = n, ok && nok
				}
			}
			if ok {
				if len(f) == 1 {
					d[1] = d[0]
				}
				m = m.mul(scaleM(d[0], d[1]))
			}
		}
	}
	return m
}

// parseRotateProperty reads the rotate property's value as a rotation in
// radians about the z axis: an angle alone, or with the axis z or 0 0 1.
func parseRotateProperty(s string) (float64, bool) {
	f := strings.Fields(s)
	var ang string
	switch {
	case len(f) == 1:
		ang = f[0]
	case len(f) == 2 && f[0] == "z":
		ang = f[1]
	case len(f) == 2 && f[1] == "z":
		ang = f[0]
	case len(f) == 4 && f[0] == "0" && f[1] == "0":
		if z, ok := parseNumber(f[2]); ok && z > 0 {
			ang = f[3]
		} else {
			return 0, false
		}
	default:
		return 0, false
	}
	return parseCSSAngle(ang)
}

// parseCSSAngle reads <angle> (deg, grad, rad, turn); a bare zero is allowed.
func parseCSSAngle(s string) (float64, bool) {
	s = asciiLower(strings.TrimSpace(s))
	scale := math.Pi / 180
	switch {
	case strings.HasSuffix(s, "deg"):
		s = s[:len(s)-3]
	case strings.HasSuffix(s, "grad"):
		s, scale = s[:len(s)-4], math.Pi/200
	case strings.HasSuffix(s, "rad"):
		s, scale = s[:len(s)-3], 1
	case strings.HasSuffix(s, "turn"):
		s, scale = s[:len(s)-4], 2*math.Pi
	default:
		if n, ok := parseNumber(s); ok && n == 0 {
			return 0, true
		}
		return 0, false
	}
	n, ok := parseNumber(s)
	if !ok {
		return 0, false
	}
	return n * scale, true
}

func (r *renderer) drawContent(n *node, c *rctx) error {
	switch n.name {
	case "g", "a":
		return r.drawChildren(n, c)
	case "svg":
		return r.drawNestedSVG(n, c, nil)
	case "use":
		return r.drawUse(n, c)
	case "switch":
		for _, k := range n.kids {
			if k.isText() || k.ns != nsSVG || !isGraphic(k.name) {
				continue
			}
			if !r.conditionsPass(k) {
				r.rereadUsed(k)
				continue
			}
			return r.renderElement(k, c)
		}
		return nil
	case "image":
		return r.drawImage(n, c)
	case "text":
		return r.drawText(n, c)
	case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon":
		return r.drawShape(n, c)
	}
	return nil
}

// ---- Group effects ----

var blendModes = map[string]uint8{
	"normal": blend.ModeNormal, "multiply": blend.ModeMultiply, "screen": blend.ModeScreen, "overlay": blend.ModeOverlay,
	"darken": blend.ModeDarken, "lighten": blend.ModeLighten, "color-dodge": blend.ModeColorDodge,
	"color-burn": blend.ModeColorBurn, "hard-light": blend.ModeHardLight, "soft-light": blend.ModeSoftLight,
	"difference": blend.ModeDifference, "exclusion": blend.ModeExclusion, "hue": blend.ModeHue,
	"saturation": blend.ModeSaturation, "color": blend.ModeColor, "luminosity": blend.ModeLuminosity,
}

// drawEffects runs draw, on an offscreen layer when the element has
// opacity, a filter, a clip path, a mask, a blend mode or isolation. The
// order is filter, clip, mask, opacity (SVG 1.1 section 14.2 and Filter
// Effects).
func (r *renderer) drawEffects(n *node, c *rctx, draw func(*rctx) error) error {
	opacity := 1.0
	if v, ok := n.get("opacity"); ok {
		if f, ok := parseOpacity(v); ok {
			opacity = f
		}
	}
	mode := blend.ModeNormal
	comp := blend.CompSrcOver
	if v, ok := n.get("mix-blend-mode"); ok {
		if m, ok := blendModes[keyword(v)]; ok {
			mode = m
		} else if keyword(v) == "plus-lighter" {
			comp = blend.CompPlus
		}
	}
	isolate := false
	if v, ok := n.get("isolation"); ok && keyword(v) == "isolate" {
		isolate = true
	}
	var clipNode, maskNode *node
	if v, ok := n.get("clip-path"); ok {
		if id, _, ok := parseURLRef(strings.TrimSpace(v)); ok && id != "" {
			if t := r.doc.ids[id]; t != nil && t.name == "clipPath" && t.ns == nsSVG {
				clipNode = t
			} else if t == nil || t.name != "clipPath" {
				clipNode = nil
			}
		}
	}
	var clipShape *clipRef
	if v, ok := n.get("clip-path"); ok && clipNode == nil {
		if ref, ok := parseClipShape(v); ok {
			clipShape = &ref
		}
	}
	if v, ok := n.get("mask"); ok {
		if id, _, ok := parseURLRef(strings.TrimSpace(v)); ok && id != "" {
			if t := r.doc.ids[id]; t != nil && t.name == "mask" && t.ns == nsSVG {
				maskNode = t
			}
		}
	}
	maskLayers := maskLayerSpecs(n)
	fspec, fok, ferr := r.filterSpec(n, c)
	if ferr != nil {
		return ferr
	}
	if fok && fspec.invalid {
		return nil // the element is not rendered (an unusable filter)
	}
	if fok && r.geometryDisablesRendering(n, c) {
		return nil // nothing is rendered, so there is nothing to filter (SVG 2 section 11.2; Filter Effects 1 section 4.1)
	}
	if opacity >= 1 && mode == blend.ModeNormal && comp == blend.CompSrcOver && !isolate && clipNode == nil && clipShape == nil && maskNode == nil && maskLayers == nil && !fok {
		return draw(c)
	}
	if opacity <= 0 && !fok {
		return nil
	}
	if r.layerDepth+1 > r.lim.MaxLayerDepth {
		return errLimit("layer depth", int64(r.layerDepth+1), int64(r.lim.MaxLayerDepth))
	}
	var bb rect
	var bbOK, bbDone bool
	getBBox := func() (rect, bool) {
		if !bbDone {
			bb, bbOK = r.nodeBBox(n, c)
			bbDone = true
		}
		return bb, bbOK
	}
	lrect := c.dst.r
	var freg *filterRegion
	// fc is the context the content and the filter work in. With a rotating or
	// skewing transform the filter runs in a canvas-aligned space that only has
	// the transform's scale; the result is then mapped to the device
	// (Filter Effects 1 section 6: the filter works in the user coordinate
	// system's pixel grid).
	fc := c
	var toDev mat
	warp := false
	if fok && (math.Abs(c.ctm[1]) > 1e-9 || math.Abs(c.ctm[2]) > 1e-9) {
		sc := scaleM(math.Hypot(c.ctm[0], c.ctm[1]), math.Hypot(c.ctm[2], c.ctm[3]))
		if inv, ok := sc.invert(); ok && sc.finite() {
			toDev = c.ctm.mul(inv)
			warp = true
			cp := *c
			cp.ctm = sc
			fc = &cp
		}
	}
	if fok {
		visible := r.canvas.Union(c.dst.r)
		if warp {
			if inv, ok := toDev.invert(); ok {
				visible = r.devRect(inv, rect{float64(visible.Min.X), float64(visible.Min.Y), float64(visible.Max.X), float64(visible.Max.Y)})
			}
		}
		fr, err := r.filterRegionFor(&fspec, fc, getBBox, visible)
		if err != nil {
			return err
		}
		if fr == nil {
			return nil
		}
		freg = fr
		lrect = fr.dev
	}
	r.layerDepth++
	defer func() { r.layerDepth-- }()
	l := r.getLayer(lrect)
	defer r.putLayer(l)
	// Each clip or mask is another buffer of the layer's size; the layer itself
	// counts what is composited from it, below.
	for _, on := range [...]bool{clipNode != nil, clipShape != nil, maskNode != nil, maskLayers != nil, fok} {
		if on {
			if err := r.chargeArea(l.r); err != nil {
				return err
			}
		}
	}
	cc := *fc
	cc.dst = l
	if err := draw(&cc); err != nil {
		return err
	}
	if fok {
		prevOwner := r.filterOwner
		r.filterOwner = n
		out, err := r.runFilters(&fspec, freg, fc, l, getBBox)
		r.filterOwner = prevOwner
		if err != nil {
			return err
		}
		l = out
		if warp {
			l = warpLayer(l, toDev, c.dst.r)
		}
	}
	if clipNode != nil {
		bbox, ok := getBBox()
		m, err := r.clipMask(clipNode, c, bbox, ok, l.r)
		if err != nil {
			return err
		}
		if m == nil {
			return nil
		}
		l.multiplyMask(m)
	}
	if clipShape != nil {
		m, apply, err := r.shapeClipMask(*clipShape, n, c, getBBox, l.r)
		if err != nil {
			return err
		}
		if apply {
			l.multiplyMask(m)
		}
	}
	if maskNode != nil {
		bbox, ok := getBBox()
		m, err := r.maskCoverage(maskNode, c, bbox, ok, l.r)
		if err != nil {
			return err
		}
		if m == nil {
			return nil
		}
		l.multiplyMask(m)
	}
	if maskLayers != nil {
		m, err := r.maskImageCoverage(maskLayers, n, c, getBBox, l.r)
		if err != nil {
			return err
		}
		l.multiplyMask(m)
	}
	if err := r.chargeArea(compositeArea(c.dst, l, comp)); err != nil {
		return err
	}
	compositeLayerComp(c.dst, l, float32(opacity), mode, comp)
	return nil
}

// ---- Nested viewports, use ---

// drawNestedSVG draws an svg element's content in its own viewport.
// override carries the use element's width and height when it instantiates
// the svg.
func (r *renderer) drawNestedSVG(n *node, c *rctx, override *[2]float64) error {
	if n == r.doc.root {
		return r.drawChildren(n, c)
	}
	x := r.attrLen(n, "x", 'x', c.st, c.vp, 0)
	y := r.attrLen(n, "y", 'y', c.st, c.vp, 0)
	w := r.attrLen(n, "width", 'x', c.st, c.vp, c.vp[0])
	h := r.attrLen(n, "height", 'y', c.st, c.vp, c.vp[1])
	if override != nil {
		// A use element's own width and height replace the svg's (SVG 1.1
		// section 5.6).
		if !math.IsNaN(override[0]) {
			w = override[0]
		}
		if !math.IsNaN(override[1]) {
			h = override[1]
		}
	}
	return r.drawViewport(n, c, x, y, w, h)
}

// drawViewport establishes a viewport at x,y of size w,h and draws n's
// children in it (SVG 1.1 section 7.7 for svg and symbol).
func (r *renderer) drawViewport(n *node, c *rctx, x, y, w, h float64) error {
	if !(w > 0) || !(h > 0) {
		return nil
	}
	m := c.ctm
	vp := [2]float64{w, h}
	inner := m.mul(translate(x, y))
	if v, ok := n.get("viewBox"); ok {
		if vb, ok := parseViewBox(v); ok {
			a := defaultAspect
			if pa, ok := n.get("preserveAspectRatio"); ok {
				a = parseAspect(pa)
			}
			inner = inner.mul(viewBoxTransform(vb, a, w, h))
			vp = [2]float64{vb.w, vb.h}
		}
	}
	clip := !overflowVisible(n)
	nc := &rctx{ctm: inner, st: c.st, vp: vp, dst: c.dst}
	if !clip {
		return r.drawChildren(n, nc)
	}
	// Clip to the viewport rectangle.
	cr := rectPath(x, y, w, h, 0, 0)
	return r.withClipPath(c, cr, m, func(layerCtx *rctx) error {
		lc := *nc
		lc.dst = layerCtx.dst
		return r.drawChildren(n, &lc)
	})
}

// withClipPath draws into a layer and keeps only what falls inside the path
// (in the space of m), compositing the result onto c.dst.
func (r *renderer) withClipPath(c *rctx, p geom.Path, m mat, draw func(*rctx) error) error {
	if r.layerDepth+1 > r.lim.MaxLayerDepth {
		return errLimit("layer depth", int64(r.layerDepth+1), int64(r.lim.MaxLayerDepth))
	}
	r.layerDepth++
	defer func() { r.layerDepth-- }()
	// Nothing outside the path is kept, so the layer need not be larger.
	box := rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	if outline, err := p.Transform(geom.Matrix(m)).Flatten(flatTol, nil); err == nil {
		for i := 0; i+1 < len(outline.Pts); i += 2 {
			box = box.union(rect{outline.Pts[i], outline.Pts[i+1], outline.Pts[i], outline.Pts[i+1]})
		}
	}
	lr := c.dst.r
	if box.x0 <= box.x1 && box.y0 <= box.y1 {
		at := func(v float64) int { return int(min(max(v, -1<<30), 1<<30)) }
		lr = lr.Intersect(image.Rect(at(math.Floor(box.x0))-1, at(math.Floor(box.y0))-1, at(math.Ceil(box.x1))+1, at(math.Ceil(box.y1))+1))
	}
	if err := r.chargeArea(lr); err != nil {
		return err
	}
	l := r.getLayer(lr)
	defer r.putLayer(l)
	cc := *c
	cc.dst = l
	if err := draw(&cc); err != nil {
		return err
	}
	fl, err := p.Transform(geom.Matrix(m)).Flatten(flatTol, nil)
	if err != nil {
		return nil
	}
	l.multiplyMask(coverage(l.r, &fl, raster.NonZero, true))
	compositeLayer(c.dst, l, 1, blend.ModeNormal)
	return nil
}

// mkContext makes the context paint a use element or a marked shape hands
// to its content: its own paint, or the one it was handed when its paint is
// itself a context keyword.
func (r *renderer) mkContext(p paint, st *style, bb rect, ctm mat) *contextPaint {
	switch p.kind {
	case paintContextFill:
		return st.ctxFill
	case paintContextStroke:
		return st.ctxStroke
	}
	return &contextPaint{p: p, st: st, bbox: bb, has: p.kind != paintNone, ctm: ctm}
}

func hrefOf(n *node) string {
	if v, ok := n.get("href"); ok {
		return v
	}
	v, _ := n.get("xlink:href")
	return v
}

// lookupHref resolves "#id"; anything else is dangling (nothing is fetched).
func (r *renderer) lookupHref(n *node) *node {
	h := strings.TrimSpace(hrefOf(n))
	if !strings.HasPrefix(h, "#") {
		return nil
	}
	return r.doc.ids[h[1:]]
}

func isAncestor(a, n *node) bool {
	for p := n; p != nil; p = p.parent {
		if p == a {
			return true
		}
	}
	return false
}

// useCycles reports whether following the use elements at or below t leads
// back to t, to n, or to an ancestor of n.
func (r *renderer) useCycles(n, t *node) bool {
	if r.cycCache == nil {
		r.cycCache = map[*node]bool{}
	}
	if v, ok := r.cycCache[n]; ok {
		return v
	}
	seen := map[*node]bool{}
	var res bool
	stack := []*node{t}
	above := map[*node]bool{} // n and its ancestors
	for p := n; p != nil; p = p.parent {
		above[p] = true
	}
	for len(stack) > 0 && !res {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if x.isText() || seen[x] {
			continue
		}
		seen[x] = true
		// The walk reads the target again for each use element, drawn or not.
		r.budget.read.Add(16)
		if above[x] {
			res = true
			break
		}
		if x.name == "use" {
			if tt := r.lookupHref(x); tt != nil {
				if isAncestor(tt, x) || above[tt] {
					res = true
					break
				}
				stack = append(stack, tt)
			}
		}
		stack = append(stack, x.kids...)
	}
	r.cycCache[n] = res
	return res
}

func (r *renderer) drawUse(n *node, c *rctx) error {
	t := r.lookupHref(n)
	if t == nil || t.ns != nsSVG || r.useCycles(n, t) {
		return nil
	}
	x := r.attrLen(n, "x", 'x', c.st, c.vp, 0)
	y := r.attrLen(n, "y", 'y', c.st, c.vp, 0)
	// The use element is the context of what it instantiates.
	var ubb rect
	if c.st.fill.kind == paintURL || c.st.stroke.kind == paintURL {
		ubb, _ = r.nodeBBox(n, c)
	}
	ust := *c.st
	ust.ctxFill = r.mkContext(c.st.fill, c.st, ubb, c.ctm)
	ust.ctxStroke = r.mkContext(c.st.stroke, c.st, ubb, c.ctm)
	c = &rctx{ctm: c.ctm, st: &ust, vp: c.vp, dst: c.dst}
	ok, err := r.pushRef(t)
	if err != nil || !ok {
		return err
	}
	defer r.popRef()
	r.inUse++
	defer func() { r.inUse-- }()
	nc := &rctx{ctm: c.ctm.mul(translate(x, y)), st: c.st, vp: c.vp, dst: c.dst}
	switch t.name {
	case "symbol":
		if isDisplayNone(t) {
			return nil
		}
		w := r.attrLen(n, "width", 'x', c.st, c.vp, math.NaN())
		h := r.attrLen(n, "height", 'y', c.st, c.vp, math.NaN())
		if math.IsNaN(w) {
			w = r.attrLen(t, "width", 'x', c.st, c.vp, c.vp[0])
		}
		if math.IsNaN(h) {
			h = r.attrLen(t, "height", 'y', c.st, c.vp, c.vp[1])
		}
		r.reread(t)
		st := r.resolveStyle(t, c.st)
		sc := &rctx{ctm: nc.ctm, st: st, vp: c.vp, dst: c.dst}
		return r.drawEffects(t, sc, func(cc *rctx) error {
			// symbol's own x/y are not used; the use's translation is
			return r.drawViewport(t, cc, 0, 0, w, h)
		})
	case "svg":
		if isDisplayNone(t) || !r.conditionsPass(t) {
			return nil
		}
		var ov *[2]float64
		w := r.attrLen(n, "width", 'x', c.st, c.vp, math.NaN())
		h := r.attrLen(n, "height", 'y', c.st, c.vp, math.NaN())
		if !math.IsNaN(w) || !math.IsNaN(h) {
			ov = &[2]float64{w, h}
		}
		r.reread(t)
		st := r.resolveStyle(t, c.st)
		sc := &rctx{ctm: nc.ctm, st: st, vp: c.vp, dst: c.dst}
		if v, ok := t.get("transform"); ok {
			if tm, ok := parseTransform(v); ok {
				sc.ctm = sc.ctm.mul(tm)
			}
		}
		return r.drawEffects(t, sc, func(cc *rctx) error { return r.drawNestedSVG(t, cc, ov) })
	}
	return r.renderElement(t, nc)
}

var _ = oneimage.ErrFormat

// A region of at least svgBandMinPixels pixels is drawn in at most svgBands
// bands of at least svgBandMinRows rows. The split depends on the size alone,
// so the budgets and the pixels do not depend on how many bands run at once.
const (
	svgBandMinPixels = 1 << 17
	svgBands         = 8
	svgBandMinRows   = 16
)

// geometryDisablesRendering reports whether n is a shape or image whose
// geometry means it is not rendered at all: a rect, circle or ellipse with a
// computed size of zero (SVG 2 chapter 7 and section 11.2), a path with no
// segments or a polyline or polygon with no points (section 8.5.2), or an
// image with a zero width or height (section 11.3). A filter has no element
// to work on then. A path of a lone moveto and a polyline of one point do
// have segments and points, so a filter still applies to them.
func (r *renderer) geometryDisablesRendering(n *node, c *rctx) bool {
	switch n.name {
	case "path", "polygon", "polyline":
		return n.segs == 0
	case "rect", "circle", "ellipse":
		_, ok := r.shapeGeometry(n, c)
		return !ok
	case "image":
		w := r.attrLen(n, "width", 'x', c.st, c.vp, math.NaN())
		h := r.attrLen(n, "height", 'y', c.st, c.vp, math.NaN())
		return (!math.IsNaN(w) && !(w > 0)) || (!math.IsNaN(h) && !(h > 0))
	}
	return false
}
