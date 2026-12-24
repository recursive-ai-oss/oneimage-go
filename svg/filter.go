package svg

import (
	"image"
	"math"
	"strings"
)

// filterItem is one entry of a filter property: a reference to a filter
// element or a CSS filter function.
type filterItem struct {
	ref  *node
	fn   string
	args []string // raw function arguments
}

type filterSpec struct {
	items   []filterItem
	invalid bool
}

// filterRegion is where one filter works: its region in device pixels.
type filterRegion struct {
	dev image.Rectangle
}

// parseFilterList reads the filter property: url() references and CSS
// filter functions in order.
//
// A list with a syntax error or an invalid function argument is ignored as a
// whole and the element is drawn unfiltered (Filter Effects 1 section 5: an
// invalid value is dropped). A reference to a missing filter is skipped when
// other items remain; when none remain the element is not rendered (section
// 3.1: a reference to a non-existent object is an error).
func (r *renderer) parseFilterList(v string) ([]filterItem, filterState) {
	v = strings.TrimSpace(v)
	if v == "" || keyword(v) == "none" {
		return nil, filterOK
	}
	var items []filterItem
	missing := false
	i := 0
	for i < len(v) {
		for i < len(v) && (isXMLSpace(v[i]) || v[i] == ',') {
			i++
		}
		if i >= len(v) {
			break
		}
		rest := v[i:]
		if len(rest) >= 4 && asciiLower(rest[:4]) == "url(" {
			id, n, ok := parseURLRef(rest)
			if !ok {
				return nil, filterIgnore
			}
			i += n
			t := r.doc.ids[id]
			if id == "" || t == nil || t.name != "filter" || t.ns != nsSVG {
				missing = true
				continue
			}
			items = append(items, filterItem{ref: t})
			continue
		}
		j := 0
		for j < len(rest) && (rest[j] >= 'a' && rest[j] <= 'z' || rest[j] >= 'A' && rest[j] <= 'Z' || rest[j] == '-') {
			j++
		}
		if j == 0 || j >= len(rest) || rest[j] != '(' {
			return nil, filterIgnore
		}
		depth, k := 0, j
		for k < len(rest) {
			if rest[k] == '(' {
				depth++
			} else if rest[k] == ')' {
				depth--
				if depth == 0 {
					break
				}
			}
			k++
		}
		if k >= len(rest) {
			return nil, filterIgnore
		}
		name := asciiLower(rest[:j])
		switch name {
		case "blur", "brightness", "contrast", "drop-shadow", "grayscale", "hue-rotate", "invert", "opacity", "saturate", "sepia":
		default:
			return nil, filterIgnore
		}
		if !filterArgValid(name, rest[j+1:k]) {
			return nil, filterIgnore
		}
		items = append(items, filterItem{fn: name, args: []string{rest[j+1 : k]}})
		i += k + 1
	}
	if len(items) == 0 && missing {
		return nil, filterRemove
	}
	return items, filterOK
}

type filterState uint8

const (
	filterOK     filterState = iota
	filterIgnore             // draw the element unfiltered
	filterRemove             // do not draw the element
)

// filterArgValid checks the argument of a CSS filter function against its
// grammar (Filter Effects 1 section 5): amounts are non-negative numbers or
// percentages, blur takes a non-negative length, hue-rotate an angle with a
// unit (or zero), drop-shadow two or three lengths and at most one colour.
func filterArgValid(name, arg string) bool {
	arg = strings.TrimSpace(arg)
	switch name {
	case "blur":
		if arg == "" {
			return true
		}
		l, ok := parseLength(arg)
		return ok && l.unit != unitPct && l.v >= 0
	case "hue-rotate":
		if arg == "" {
			return true
		}
		if f, ok := parseNumber(arg); ok {
			return f == 0
		}
		_, ok := parseAngle(arg)
		return ok
	case "drop-shadow":
		_, _, _, ok := splitDropShadow(arg)
		return ok || arg == ""
	}
	if arg == "" {
		return true
	}
	num := arg
	if strings.HasSuffix(arg, "%") {
		num = arg[:len(arg)-1]
	}
	f, ok := parseNumber(num)
	return ok && f >= 0
}

func (r *renderer) filterSpec(n *node, c *rctx) (filterSpec, bool, error) {
	v, ok := n.get("filter")
	if !ok {
		return filterSpec{}, false, nil
	}
	items, st := r.parseFilterList(v)
	if st == filterIgnore || len(items) == 0 && st == filterOK {
		return filterSpec{}, false, nil
	}
	if st == filterRemove {
		// A filter that cannot be used removes the element (Filter Effects 1).
		return filterSpec{invalid: true}, true, nil
	}
	return filterSpec{items: items}, true, nil
}

// region of one filter item in user space; ok is false when unusable.
func (r *renderer) itemRegion(it *filterItem, c *rctx, bb func() (rect, bool)) (rect, bool) {
	if it.ref == nil {
		b, ok := bb()
		if !ok {
			return rect{}, false
		}
		return rect{b.x0 - 0.1*b.w(), b.y0 - 0.1*b.h(), b.x1 + 0.1*b.w(), b.y1 + 0.1*b.h()}, true
	}
	chain := r.hrefChain(it.ref, func(n *node) bool { return n.name == "filter" })
	obb := true
	if v, _, ok := firstAttr(chain, "filterUnits"); ok && keyword(v) == "userspaceonuse" {
		obb = false
	}
	get := func(name string, axis byte, def float64) float64 {
		v, _, ok := firstAttr(chain, name)
		if !ok {
			return def
		}
		l, ok := parseLength(v)
		if !ok {
			return def
		}
		if obb {
			if l.unit == unitPct {
				return l.v / 100
			}
			return l.v
		}
		if l.unit == unitEm {
			return l.v * c.st.fontSize
		}
		return lengthPx(l, axis, c.vp)
	}
	if obb {
		b, ok := bb()
		if !ok || !(b.w() > 0) || !(b.h() > 0) {
			return rect{}, false
		}
		x, y, w, h := get("x", 'x', -0.1), get("y", 'y', -0.1), get("width", 'x', 1.2), get("height", 'y', 1.2)
		if !(w > 0) || !(h > 0) {
			return rect{}, false
		}
		return rect{b.x0 + x*b.w(), b.y0 + y*b.h(), b.x0 + (x+w)*b.w(), b.y0 + (y+h)*b.h()}, true
	}
	x, y := get("x", 'x', -0.1*c.vp[0]), get("y", 'y', -0.1*c.vp[1])
	w, h := get("width", 'x', 1.2*c.vp[0]), get("height", 'y', 1.2*c.vp[1])
	if !(w > 0) || !(h > 0) {
		return rect{}, false
	}
	return rect{x, y, x + w, y + h}, true
}

func (r *renderer) devRect(m mat, b rect) image.Rectangle { return r.devRectMode(m, b, false) }

// devRectMode maps a user rectangle to device pixels, rounding out. With snap an
// axis-aligned region keeps its origin rounded down and its size rounded up
// on their own, so a filter region never grows by the origin's fraction.
func (r *renderer) devRectMode(m mat, b rect, snap bool) image.Rectangle {
	xs := [4]float64{b.x0, b.x1, b.x0, b.x1}
	ys := [4]float64{b.y0, b.y0, b.y1, b.y1}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for i := 0; i < 4; i++ {
		x, y := m.apply(xs[i], ys[i])
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	clampI := func(v float64) int { return int(math.Max(-1e9, math.Min(1e9, v))) }
	if snap && m[1] == 0 && m[2] == 0 {
		x0, y0 := math.Floor(minX+1e-6), math.Floor(minY+1e-6)
		return image.Rect(clampI(x0), clampI(y0), clampI(x0+math.Ceil(maxX-minX-1e-6)), clampI(y0+math.Ceil(maxY-minY-1e-6)))
	}
	return image.Rect(clampI(math.Floor(minX+1e-6)), clampI(math.Floor(minY+1e-6)), clampI(math.Ceil(maxX-1e-6)), clampI(math.Ceil(maxY-1e-6)))
}

// filterRegionFor computes the device rectangle the element's layer needs:
// the union of the filter regions of all items.
func (r *renderer) filterRegionFor(f *filterSpec, c *rctx, bb func() (rect, bool), visible image.Rectangle) (*filterRegion, error) {
	var out image.Rectangle
	for i := range f.items {
		if f.items[i].ref == nil {
			// A filter function works on the whole visible area: its effect may
			// spill far beyond the element's box.
			if i == 0 {
				out = visible
			} else {
				out = out.Union(visible)
			}
			continue
		}
		ur, ok := r.itemRegion(&f.items[i], c, bb)
		if !ok {
			return nil, nil // the element is not rendered
		}
		d := r.devRectMode(c.ctm, ur, true)
		if d.Empty() {
			return nil, nil
		}
		if i == 0 {
			out = d
		} else {
			out = out.Union(d)
		}
	}
	// What the output can use is the canvas plus the margin the primitives
	// reach (Filter Effects 1 section 6: the region only says where the filter
	// may draw). Clipping to that keeps the cost of a filter on a huge element
	// proportional to the picture instead of the element.
	if !out.In(visible) {
		if reach, ok := r.filterSpecReach(f, c, bb); ok {
			m := int(math.Ceil(reach)) + 4
			if cl := out.Intersect(visible.Inset(-m)); !cl.Empty() {
				out = cl
			}
		}
	}
	if int64(out.Dx())*int64(out.Dy()) > int64(r.lim.MaxFilterPixels) {
		margin := 512
		clip := visible.Inset(-margin)
		if cl := out.Intersect(clip); !cl.Empty() {
			out = cl
		}
		if int64(out.Dx())*int64(out.Dy()) > int64(r.lim.MaxFilterPixels) {
			return nil, errLimit("filter pixels", int64(out.Dx())*int64(out.Dy()), int64(r.lim.MaxFilterPixels))
		}
	}
	return &filterRegion{dev: out}, nil
}

// ---- Filter images ----

type fimg struct {
	r      image.Rectangle
	pix    []float32       // premultiplied RGBA
	linear bool            // the colour space the values are in
	sub    image.Rectangle // the subregion of the primitive that made it; empty for standard inputs
	cell   image.Rectangle // what feTile repeats when it differs from sub (feOffset keeps its input's)
	// tainted marks a result that depends on a value a page could use to
	// read what it must not (currentcolor); it spreads to every result made
	// from it (Filter Effects 1 section 15.1).
	tainted bool
}

func newFimg(r image.Rectangle, linear bool) *fimg {
	return &fimg{r: r, pix: make([]float32, 4*r.Dx()*r.Dy()), linear: linear}
}

func (f *fimg) clone() *fimg {
	c := &fimg{r: f.r, linear: f.linear, sub: f.sub, cell: f.cell, tainted: f.tainted, pix: make([]float32, len(f.pix))}
	copy(c.pix, f.pix)
	return c
}

var srgbToLinLUT, linToSrgbLUT [4097]float32

func init() {
	for i := range srgbToLinLUT {
		v := float64(i) / 4096
		if v <= 0.04045 {
			srgbToLinLUT[i] = float32(v / 12.92)
		} else {
			srgbToLinLUT[i] = float32(math.Pow((v+0.055)/1.055, 2.4))
		}
		if v <= 0.0031308 {
			linToSrgbLUT[i] = float32(v * 12.92)
		} else {
			linToSrgbLUT[i] = float32(1.055*math.Pow(v, 1/2.4) - 0.055)
		}
	}
}

func lutEval(t *[4097]float32, v float32) float32 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	f := v * 4096
	i := int(f)
	a := f - float32(i)
	return t[i]*(1-a) + t[i+1]*a
}

// toSpace returns f in the requested colour space (f itself when it already is).
func (f *fimg) toSpace(linear bool) *fimg {
	if f.linear == linear {
		return f
	}
	out := &fimg{r: f.r, linear: linear, sub: f.sub, cell: f.cell, tainted: f.tainted, pix: make([]float32, len(f.pix))}
	t := &srgbToLinLUT
	if !linear {
		t = &linToSrgbLUT
	}
	for i := 0; i < len(f.pix); i += 4 {
		a := f.pix[i+3]
		if a <= 0 {
			continue
		}
		out.pix[i] = lutEval(t, f.pix[i]/a) * a
		out.pix[i+1] = lutEval(t, f.pix[i+1]/a) * a
		out.pix[i+2] = lutEval(t, f.pix[i+2]/a) * a
		out.pix[i+3] = a
	}
	return out
}

type fctx struct {
	r       *renderer
	c       *rctx
	reg     image.Rectangle
	ureg    rect // the filter region in user space, before rounding to pixels
	bb      func() (rect, bool)
	source  *fimg
	results map[string]*fimg
	last    *fimg
	sx, sy  float64
	prim    *node
	pst     *style
	obbPrim bool
	bbox    rect
	hasBBox bool
}

// runFilters applies the filter chain to the layer l (which covers the
// filter region) and returns the filtered layer.
func (r *renderer) runFilters(f *filterSpec, reg *filterRegion, c *rctx, l *layer, bb func() (rect, bool)) (*layer, error) {
	cur := l
	for i := range f.items {
		var err error
		cur, err = r.runFilterItem(&f.items[i], c, cur, bb)
		if err != nil {
			return nil, err
		}
	}
	return cur, nil
}

func (r *renderer) runFilterItem(it *filterItem, c *rctx, l *layer, bb func() (rect, bool)) (*layer, error) {
	if err := r.cancelled(); err != nil {
		return nil, err
	}
	if r.filtDepth+1 > r.lim.MaxFilterDepth {
		return nil, errLimit("filter depth", int64(r.filtDepth+1), int64(r.lim.MaxFilterDepth))
	}
	r.filtDepth++
	defer func() { r.filtDepth-- }()
	reg := l.r
	var ureg rect
	if it.ref != nil {
		ur, ok := r.itemRegion(it, c, bb)
		ureg = ur
		if !ok {
			return newLayer(l.r), nil
		}
		reg = r.devRectMode(c.ctm, ur, true).Intersect(l.r)
	}
	if reg.Empty() {
		return newLayer(l.r), nil
	}
	if int64(reg.Dx())*int64(reg.Dy()) > int64(r.lim.MaxFilterPixels) {
		return nil, errLimit("filter pixels", int64(reg.Dx())*int64(reg.Dy()), int64(r.lim.MaxFilterPixels))
	}
	src := newFimg(reg, false)
	for y := reg.Min.Y; y < reg.Max.Y; y++ {
		copy(src.pix[4*(y-reg.Min.Y)*reg.Dx():], l.span(y, reg.Min.X, reg.Max.X))
	}
	fc := &fctx{r: r, c: c, reg: reg, ureg: ureg, bb: bb, source: src, results: map[string]*fimg{}}
	fc.sx, fc.sy = math.Hypot(c.ctm[0], c.ctm[1]), math.Hypot(c.ctm[2], c.ctm[3])
	fc.bbox, fc.hasBBox = bb()
	var out *fimg
	var err error
	if it.ref != nil {
		out, err = fc.runElement(it.ref)
	} else {
		if err := r.chargeArea(reg); err != nil {
			return nil, err
		}
		out, err = fc.runFunction(it)
	}
	if err != nil {
		return nil, err
	}
	res := newLayer(l.r)
	if out != nil {
		o := out.toSpace(false)
		for y := reg.Min.Y; y < reg.Max.Y; y++ {
			copy(res.span(y, reg.Min.X, reg.Max.X), o.pix[4*(y-reg.Min.Y)*reg.Dx():4*(y-reg.Min.Y+1)*reg.Dx()])
		}
	}
	return res, nil
}

// runElement evaluates the primitives of a filter element (with href
// inheritance of attributes and children).
func (fc *fctx) runElement(fe *node) (*fimg, error) {
	r := fc.r
	chain := r.hrefChain(fe, func(n *node) bool { return n.name == "filter" })
	ok, err := r.pushRef(fe)
	if err != nil {
		return nil, err
	}
	if !ok {
		// The filter is part of its own input: it is ignored there.
		return fc.source, nil
	}
	defer r.popRef()
	var content *node
	for _, n := range chain {
		for _, k := range n.kids {
			if !k.isText() && k.ns == nsSVG && strings.HasPrefix(k.name, "fe") {
				content = n
				break
			}
		}
		if content != nil {
			break
		}
	}
	if content == nil {
		return nil, nil // no primitives: the element disappears
	}
	if v, _, ok := firstAttr(chain, "primitiveUnits"); ok && keyword(v) == "objectboundingbox" {
		fc.obbPrim = true
	}
	count := 0
	for _, k := range content.kids {
		if !k.isText() && k.ns == nsSVG && strings.HasPrefix(k.name, "fe") {
			count++
		}
	}
	if count > r.lim.MaxFilterPrimitives {
		return nil, errLimit("filter primitives", int64(count), int64(r.lim.MaxFilterPrimitives))
	}
	if err := r.charge(int64(count) * (int64(fc.reg.Dx())*int64(fc.reg.Dy()) + workShape)); err != nil {
		return nil, err
	}
	fst := r.styleOf(content)
	for _, k := range content.kids {
		if k.isText() || k.ns != nsSVG || !strings.HasPrefix(k.name, "fe") {
			continue
		}
		if err := r.cancelled(); err != nil {
			return nil, err
		}
		// A primitive reads its children again at every application.
		r.budget.read.Add(int64(len(k.kids)))
		fc.prim = k
		fc.pst = r.resolveStyle(k, fst)
		out, err := fc.primitive(k)
		if err != nil {
			return nil, err
		}
		if out == nil {
			// An invalid primitive makes the whole filter output transparent.
			return newFimg(fc.reg, false), nil
		}
		fc.last = out
		if nm, ok := k.get("result"); ok && nm != "" {
			fc.results[nm] = out
		}
	}
	return fc.last, nil
}

// input resolves an in/in2 value.
func (fc *fctx) input(name string) *fimg {
	switch name {
	case "SourceGraphic":
		return fc.source
	case "SourceAlpha":
		o := newFimg(fc.reg, false)
		for i := 3; i < len(o.pix); i += 4 {
			o.pix[i] = fc.source.pix[i]
		}
		return o
	case "BackgroundImage", "BackgroundAlpha", "FillPaint", "StrokePaint":
		// Filter Effects 1 removed these inputs; user agents treat them as
		// the source graphic, and so does the reference rendering.
		return fc.source
	}
	if name != "" {
		if v, ok := fc.results[name]; ok {
			return v
		}
	}
	if fc.last != nil {
		return fc.last
	}
	return fc.source
}

// numbers reads a number-list attribute of the primitive.
func (fc *fctx) numbers(name string) ([]float64, bool) {
	v, ok := fc.prim.get(name)
	if !ok {
		return nil, false
	}
	l, ok2 := parseNumberList(v)
	return l, ok && ok2
}

func (fc *fctx) num(name string, def float64) float64 {
	if v, ok := fc.prim.get(name); ok {
		if f, ok := parseNumber(v); ok {
			return f
		}
	}
	return def
}

// scale2 converts a pair of user-space (or bbox-fraction) numbers to device
// pixels along x and y.
func (fc *fctx) scale2(x, y float64) (float64, float64) {
	if fc.obbPrim && fc.hasBBox {
		x, y = x*fc.bbox.w(), y*fc.bbox.h()
	}
	return x * fc.sx, y * fc.sy
}

// defaultSub is the primitive's subregion when it names none: the filter
// region (the reference renderings do this; Filter Effects 1 section 9.3
// would take the union of the inputs' subregions).
func (fc *fctx) defaultSub(k *node) image.Rectangle {
	return fc.reg
}

// subregion is the device rectangle of the primitive's output: its x, y,
// width and height, each defaulting to the default subregion def.
func (fc *fctx) subregion(k *node, def image.Rectangle) image.Rectangle {
	has := false
	for _, a := range []string{"x", "y", "width", "height"} {
		if _, ok := k.get(a); ok {
			has = true
		}
	}
	if !has {
		return def
	}
	ur := fc.userRegion(k, def)
	return fc.r.devRect(fc.c.ctm, ur).Intersect(fc.reg)
}

// userRegion is x, y, width, height of the primitive in user space; missing
// values default to the filter region (in user space).
func (fc *fctx) userRegion(k *node, def image.Rectangle) rect {
	ur, _ := fc.r.userOfDev(fc, def)
	if def == fc.reg && fc.ureg.w() > 0 {
		ur = fc.ureg
	}
	get := func(name string, axis byte, def float64, size float64, origin float64) float64 {
		v, ok := k.get(name)
		if !ok {
			return def
		}
		l, ok := parseLength(v)
		if !ok {
			return def
		}
		if fc.obbPrim && fc.hasBBox {
			if l.unit == unitPct {
				l.v /= 100
			}
			if name == "x" || name == "y" {
				return origin + l.v*size
			}
			return l.v * size
		}
		if l.unit == unitEm {
			return l.v * fc.pst.fontSize
		}
		return lengthPx(l, axis, fc.c.vp)
	}
	if fc.obbPrim && fc.hasBBox && !obbBoxPrimitive(k.name) {
		return fc.userRegionScaled(k, ur)
	}
	x := get("x", 'x', ur.x0, fc.bbox.w(), fc.bbox.x0)
	y := get("y", 'y', ur.y0, fc.bbox.h(), fc.bbox.y0)
	w := get("width", 'x', ur.w(), fc.bbox.w(), 0)
	h := get("height", 'y', ur.h(), fc.bbox.h(), 0)
	return rect{x, y, x + w, y + h}
}

// userOfDev maps a device rectangle back to user space.
func (r *renderer) userOfDev(fc *fctx, d image.Rectangle) (rect, bool) {
	inv, ok := fc.c.ctm.invert()
	if !ok {
		return rect{}, false
	}
	x0, y0 := inv.apply(float64(d.Min.X), float64(d.Min.Y))
	x1, y1 := inv.apply(float64(d.Max.X), float64(d.Max.Y))
	return rect{math.Min(x0, x1), math.Min(y0, y1), math.Max(x0, x1), math.Max(y0, y1)}, true
}

// crop clears everything outside the sub-rectangle.
func (f *fimg) crop(sub image.Rectangle) {
	for y := f.r.Min.Y; y < f.r.Max.Y; y++ {
		row := f.pix[4*(y-f.r.Min.Y)*f.r.Dx() : 4*(y-f.r.Min.Y+1)*f.r.Dx()]
		if y < sub.Min.Y || y >= sub.Max.Y {
			clear(row)
			continue
		}
		for x := f.r.Min.X; x < f.r.Max.X; x++ {
			if x < sub.Min.X || x >= sub.Max.X {
				clear(row[4*(x-f.r.Min.X) : 4*(x-f.r.Min.X)+4])
			}
		}
	}
}

// filterSpecReach is how far, in device pixels, the output of the filter
// chain at one pixel can depend on input pixels away from it: the sum over the
// chain of each primitive's reach. It is false when some primitive has no
// bound (feTile repeats a region, feImage and stitched turbulence depend on
// the region itself), and the region is then kept whole.
func (r *renderer) filterSpecReach(f *filterSpec, c *rctx, bb func() (rect, bool)) (float64, bool) {
	total := 0.0
	for i := range f.items {
		it := &f.items[i]
		if it.ref == nil {
			continue // a filter function already works on the visible area
		}
		v, ok := r.filterElementReach(it.ref, c, bb)
		if !ok {
			return 0, false
		}
		total += v
	}
	return total, true
}

func (r *renderer) filterElementReach(fe *node, c *rctx, bb func() (rect, bool)) (float64, bool) {
	chain := r.hrefChain(fe, func(n *node) bool { return n.name == "filter" })
	var content *node
	for _, n := range chain {
		for _, k := range n.kids {
			if !k.isText() && k.ns == nsSVG && strings.HasPrefix(k.name, "fe") {
				content = n
				break
			}
		}
		if content != nil {
			break
		}
	}
	if content == nil {
		return 0, true
	}
	// User units to device pixels: the larger scale of the two axes, and the
	// box size when primitiveUnits is objectBoundingBox.
	scale := math.Max(math.Hypot(c.ctm[0], c.ctm[1]), math.Hypot(c.ctm[2], c.ctm[3]))
	if v, _, ok := firstAttr(chain, "primitiveUnits"); ok && keyword(v) == "objectboundingbox" {
		b, ok := bb()
		if !ok {
			return 0, false
		}
		scale *= math.Max(b.w(), b.h())
	}
	if math.IsNaN(scale) || math.IsInf(scale, 0) {
		return 0, false
	}
	maxAbs := func(k *node, name string, def float64) float64 {
		v, ok := k.get(name)
		if !ok {
			return def
		}
		l, ok := parseNumberList(v)
		if !ok {
			return def
		}
		m := 0.0
		for _, x := range l {
			m = math.Max(m, math.Abs(x))
		}
		return m
	}
	total := 0.0
	for _, k := range content.kids {
		if k.isText() {
			continue
		}
		// A primitive reads its own children too (transfer functions, merge
		// nodes, lights).
		r.reread(k)
		for _, g := range k.kids {
			if !g.isText() {
				r.reread(g)
			}
		}
		if k.ns != nsSVG || !strings.HasPrefix(k.name, "fe") {
			continue
		}
		switch k.name {
		case "feTile", "feImage":
			return 0, false
		case "feTurbulence":
			if v, ok := k.get("stitchTiles"); ok && keyword(v) == "stitch" {
				return 0, false
			}
		case "feGaussianBlur":
			total += (4*maxAbs(k, "stdDeviation", 0) + 1) * scale
		case "feDropShadow":
			total += (4*maxAbs(k, "stdDeviation", 2) + maxAbs(k, "dx", 2) + maxAbs(k, "dy", 2) + 1) * scale
		case "feOffset":
			total += (maxAbs(k, "dx", 0) + maxAbs(k, "dy", 0)) * scale
		case "feMorphology":
			total += (maxAbs(k, "radius", 0) + 1) * scale
		case "feDisplacementMap":
			total += (maxAbs(k, "scale", 0) + 1) * scale
		case "feConvolveMatrix":
			total += maxAbs(k, "order", 3) + 1
		case "feDiffuseLighting", "feSpecularLighting":
			total += 2
		}
	}
	return total, true
}

// obbBoxPrimitive reports whether a primitive measures the fractions of its
// subregion in the object's box under primitiveUnits=objectBoundingBox. The
// others follow userRegionScaled.
func obbBoxPrimitive(name string) bool {
	return name == "feFlood" || name == "feOffset" || name == "feImage"
}

// userRegionScaled places a subregion given as fractions under
// primitiveUnits=objectBoundingBox for primitives other than feFlood,
// feOffset and feImage.
//
// Filter Effects 1, "Filter primitive subregion": a specified x, y, width or
// height is a fraction (or percentage) of the element's bounding box, so
// x="25%" width="50%" on a 160 unit box starts 40 units into it and is 80
// wide. That is what an axis does whenever its x (or y) is given.
//
// When an axis names no x (or y) but a width (or height), the spec leaves the
// origin at the filter region's and the size at the fraction of the box. The
// reference renderings for that case (subregion-and-primitiveUnits=
// objectBoundingBox-1 and -2) instead scale the whole filter region by the
// fraction, so width 0.5 on the region 4..196 ends at 98. We keep that
// reading for the unspecified-origin case only, as it is the one the
// references pin down and the spec does not reproduce.
func (fc *fctx) userRegionScaled(k *node, ur rect) rect {
	frac := func(name string, def float64) (float64, bool) {
		v, ok := k.get(name)
		if !ok {
			return def, false
		}
		l, ok := parseLength(v)
		if !ok {
			return def, false
		}
		if l.unit == unitPct {
			return l.v / 100, true
		}
		return l.v, true
	}
	axis := func(lo, size float64, name, sname string, origin, boxSize float64) (float64, float64) {
		sf, hasSize := frac(sname, 1)
		if xf, ok := frac(name, 0); ok {
			left := origin + xf*boxSize
			if hasSize {
				return left, left + sf*boxSize
			}
			return left, left + size
		}
		left := lo * sf
		return left, left + size*sf
	}
	x0, x1 := axis(ur.x0, ur.w(), "x", "width", fc.bbox.x0, fc.bbox.w())
	y0, y1 := axis(ur.y0, ur.h(), "y", "height", fc.bbox.y0, fc.bbox.h())
	return rect{x0, y0, x1, y1}
}
