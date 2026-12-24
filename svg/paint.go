package svg

import (
	"image"
	"math"
	"strings"

	"recursiveai.org/go/oneimage/internal/boolean"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
)

// shapeGeometry builds the path of a basic shape or path element in user
// units; ok is false when the element draws nothing (SVG 1.1 section 9).
func (r *renderer) shapeGeometry(n *node, c *rctx) (geom.Path, bool) {
	st, vp := c.st, c.vp
	switch n.name {
	case "path", "polyline", "polygon":
		if n.geo == nil || n.geo.Empty() {
			return geom.Path{}, false
		}
		return *n.geo, true
	case "rect":
		x := r.attrLen(n, "x", 'x', st, vp, 0)
		y := r.attrLen(n, "y", 'y', st, vp, 0)
		w := r.attrLen(n, "width", 'x', st, vp, 0)
		h := r.attrLen(n, "height", 'y', st, vp, 0)
		if !(w > 0) || !(h > 0) {
			return geom.Path{}, false
		}
		rx := r.attrLen(n, "rx", 'x', st, vp, -1)
		ry := r.attrLen(n, "ry", 'y', st, vp, -1)
		switch {
		case rx < 0 && ry < 0:
			rx, ry = 0, 0
		case rx < 0:
			rx = ry
		case ry < 0:
			ry = rx
		}
		rx, ry = math.Min(rx, w/2), math.Min(ry, h/2)
		return rectPath(x, y, w, h, rx, ry), true
	case "circle":
		rr := r.attrLen(n, "r", 'd', st, vp, 0)
		if !(rr > 0) {
			return geom.Path{}, false
		}
		return ellipsePath(r.attrLen(n, "cx", 'x', st, vp, 0), r.attrLen(n, "cy", 'y', st, vp, 0), rr, rr), true
	case "ellipse":
		rx := r.attrLen(n, "rx", 'x', st, vp, -1)
		ry := r.attrLen(n, "ry", 'y', st, vp, -1)
		switch {
		case rx < 0 && ry < 0:
			return geom.Path{}, false
		case rx < 0:
			rx = ry
		case ry < 0:
			ry = rx
		}
		if !(rx > 0) || !(ry > 0) {
			return geom.Path{}, false
		}
		return ellipsePath(r.attrLen(n, "cx", 'x', st, vp, 0), r.attrLen(n, "cy", 'y', st, vp, 0), rx, ry), true
	case "line":
		var b geom.Builder
		b.MoveTo(r.attrLen(n, "x1", 'x', st, vp, 0), r.attrLen(n, "y1", 'y', st, vp, 0))
		b.LineTo(r.attrLen(n, "x2", 'x', st, vp, 0), r.attrLen(n, "y2", 'y', st, vp, 0))
		p := finishPath(&b)
		return p, !p.Empty()
	}
	return geom.Path{}, false
}

func pathRect(p geom.Path) (rect, bool) {
	x0, y0, x1, y1, ok := p.Bounds()
	return rect{x0, y0, x1, y1}, ok
}

func (r *renderer) drawShape(n *node, c *rctx) error {
	path, ok := r.shapeGeometry(n, c)
	if !ok {
		return nil
	}
	st := c.st
	bb, _ := pathRect(path)
	for _, step := range st.order {
		var err error
		switch {
		case st.hidden:
		case step == 0:
			err = r.fillPathWith(c, path, bb)
		case step == 1:
			err = r.strokePathWith(c, path, bb)
		case !st.hidden:
			err = r.drawMarkers(n, c, path, bb)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *renderer) fillPathWith(c *rctx, path geom.Path, bb rect) error {
	st := c.st
	if st.fill.kind == paintNone {
		return nil
	}
	p, err := r.makePainter(st.fill, st.fillOpacity, c, bb, true)
	if err != nil || p == nil {
		return err
	}
	fl, err := path.Transform(geom.Matrix(c.ctm)).Flatten(flatTol, &[4]float64{
		float64(c.dst.r.Min.X) - 1, float64(c.dst.r.Min.Y) - 1, float64(c.dst.r.Max.X) + 1, float64(c.dst.r.Max.Y) + 1})
	if err != nil {
		return nil
	}
	rule := raster.NonZero
	if st.fillEvenOdd {
		rule = raster.EvenOdd
	}
	return r.fillFlat(c.dst, &fl, rule, !st.crisp, p)
}

func (r *renderer) strokePathWith(c *rctx, path geom.Path, bb rect) error {
	st := c.st
	if st.stroke.kind == paintNone {
		return nil
	}
	if (st.stroke.kind == paintColor || st.stroke.kind == paintCurrent) && r.strokeOutsideLayer(c, bb) {
		return nil
	}
	ofl, ok := r.strokeOutline(c, path)
	if !ok {
		return nil
	}
	p, err := r.makePainter(st.stroke, st.strokeO, c, bb, false)
	if err != nil || p == nil {
		return err
	}
	return r.fillFlat(c.dst, ofl, raster.NonZero, !st.crisp, p)
}

// strokeOutsideLayer reports whether the stroke of a shape with the user-space
// box bb cannot reach the layer being drawn: the box mapped to device space
// and grown by the farthest a join or cap can stick out (a miter by the miter
// limit, a square cap by its corner) misses the layer. Drawing such a stroke
// would change nothing, and a render in bands relies on not paying for the
// strokes of the other bands.
func (r *renderer) strokeOutsideLayer(c *rctx, bb rect) bool {
	st := c.st
	w := lengthPx(st.strokeWidth, 'd', c.vp)
	if !(w > 0) || st.miter < 1 || math.IsNaN(bb.x0+bb.y0+bb.x1+bb.y1) || math.IsInf(bb.x0+bb.y0+bb.x1+bb.y1, 0) {
		return false
	}
	m := geom.Matrix(c.ctm)
	scale := m.MaxScale()
	if st.nonScaling {
		scale = 1
	}
	if !(scale > 0) || math.IsInf(scale, 0) {
		return false
	}
	reach := 0.5*w*math.Max(st.miter, 1.5)*scale + 2
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range [4][2]float64{{bb.x0, bb.y0}, {bb.x1, bb.y0}, {bb.x1, bb.y1}, {bb.x0, bb.y1}} {
		x, y := c.ctm.apply(p[0], p[1])
		x0, x1 = math.Min(x0, x), math.Max(x1, x)
		y0, y1 = math.Min(y0, y), math.Max(y1, y)
	}
	if st.nonScaling {
		// The outline is made in device space around the same shape.
		reach = 0.5*w*math.Max(st.miter, 1.5) + 2
	}
	d := c.dst.r
	return x1+reach < float64(d.Min.X) || x0-reach > float64(d.Max.X) ||
		y1+reach < float64(d.Min.Y) || y0-reach > float64(d.Max.Y)
}

// strokeResolveMaxPoints is the largest stroke outline whose overlaps are resolved.
const strokeResolveMaxPoints = 1 << 19

// strokeOutline returns the device-space outline of the stroke of path.
func (r *renderer) strokeOutline(c *rctx, path geom.Path) (*geom.Flat, bool) {
	st := c.st
	w := lengthPx(st.strokeWidth, 'd', c.vp)
	if !(w > 0) || st.miter < 1 {
		return nil, false
	}
	gs := geom.Style{Width: w, Join: st.join, Cap: st.cap, MiterLimit: st.miter}
	if len(st.dash) > 0 {
		for _, l := range st.dash {
			gs.Dash = append(gs.Dash, lengthPx(l, 'd', c.vp))
		}
		if len(gs.Dash)%2 == 1 {
			gs.Dash = append(gs.Dash, gs.Dash...)
		}
		gs.DashOffset = lengthPx(st.dashOffset, 'd', c.vp)
		sum := 0.0
		for i, d := range gs.Dash {
			sum += d
			if i%2 == 0 && d == 0 && st.cap == geom.CapButt {
				gs.Dash[i] = 1e-6 // a zero-length dash with butt caps draws nothing
			}
		}
		if !(sum > 0) {
			gs.Dash = nil
		}
	}
	cull := &[4]float64{float64(c.dst.r.Min.X) - 1, float64(c.dst.r.Min.Y) - 1, float64(c.dst.r.Max.X) + 1, float64(c.dst.r.Max.Y) + 1}
	m := geom.Matrix(c.ctm)
	var outline geom.Path
	if st.nonScaling {
		dp := path.Transform(m)
		fl, err := dp.Flatten(flatTol, nil)
		if err != nil {
			return nil, false
		}
		gs.Cull = cull
		outline, err = geom.Stroke(&fl, gs)
		if err != nil {
			return nil, false
		}
		if st.cap != geom.CapButt && len(gs.Dash) == 0 {
			outline = r.addZeroLengthCaps(outline, dp, gs)
		}
	} else {
		sc := m.MaxScale()
		if !(sc > 0) || math.IsInf(sc, 0) {
			return nil, false
		}
		fl, err := path.Flatten(r.strokeCentreTol()/sc, nil)
		if err != nil {
			return nil, false
		}
		gs.Cull = m.PreimageBox(*cull)
		outline, err = geom.Stroke(&fl, gs)
		if err != nil {
			return nil, false
		}
		if st.cap != geom.CapButt && len(gs.Dash) == 0 {
			outline = r.addZeroLengthCaps(outline, path, gs)
		}
		outline.TransformInPlace(m) // a stroke's outline is its own
	}
	ofl, err := outline.Flatten(flatTol, cull)
	if err != nil {
		return nil, false
	}
	// Resolving overlaps keeps joins and self-crossings from double counting
	// coverage. It needs memory in proportion to the outline, so the outline
	// of a path with millions of segments is rasterised as it is.
	if len(ofl.Pts) <= 2*strokeResolveMaxPoints {
		if res, ok := boolean.ResolveQuick(&ofl); ok {
			ofl = res
		} else {
			res, work, err := boolean.ResolveStroke(&ofl)
			if err == nil {
				ofl = res
			}
			// Resolving is work the painted pixels don't show, so what goes
			// beyond an honest outline's counts as painted pixels. A sum over
			// the limit stays over it and the next check reports it.
			extra := max(0, int64(work.Crossings)-strokeFreeCrossings)*workCrossing +
				max(0, work.Tests-strokeFreeTests)/workTests
			if extra > 0 {
				_ = r.charge(extra)
			}
		}
	}
	return &ofl, true
}

// addZeroLengthCaps adds the dot or square a round or square cap leaves at a
// subpath of zero length (SVG 1.1 section 11.4).
func (r *renderer) addZeroLengthCaps(outline, path geom.Path, gs geom.Style) geom.Path {
	var b geom.Builder
	b.AddPath(outline)
	pi := 0
	var fx, fy float64
	have, moved := false, false // a figure is open; it has drawn anything
	flush := func() {
		if have && !moved {
			h := gs.Width / 2
			if gs.Cap == geom.CapRound {
				b.AddPath(ellipsePath(fx, fy, h, h))
			} else {
				b.AddPath(rectPath(fx-h, fy-h, gs.Width, gs.Width, 0, 0))
			}
		}
	}
	for _, v := range path.Verbs {
		switch v {
		case geom.MoveTo:
			flush()
			fx, fy = path.Pts[pi], path.Pts[pi+1]
			pi += 2
			have, moved = true, false
		case geom.LineTo:
			if path.Pts[pi] != fx || path.Pts[pi+1] != fy {
				moved = true
			}
			pi += 2
		case geom.QuadTo:
			for k := 0; k < 4; k += 2 {
				if path.Pts[pi+k] != fx || path.Pts[pi+k+1] != fy {
					moved = true
				}
			}
			pi += 4
		case geom.CubicTo:
			for k := 0; k < 6; k += 2 {
				if path.Pts[pi+k] != fx || path.Pts[pi+k+1] != fy {
					moved = true
				}
			}
			pi += 6
		}
	}
	flush()
	res, err := b.Path()
	if err != nil {
		return outline
	}
	return res
}

// ---- Paint servers ----

// makePainter builds the painter of a fill or stroke. bb is the object
// bounding box (fill geometry in user space). A nil painter means nothing
// is painted.
func (r *renderer) makePainter(p paint, opacity float64, c *rctx, bb rect, isFill bool) (painter, error) {
	switch p.kind {
	case paintCurrent:
		// currentColor is resolved where it is used: a descendant that sets
		// color changes what an inherited currentColor paints (CSS Color 4).
		return &solidPainter{premulColor(c.st.color, opacity)}, nil
	case paintNone:
		return nil, nil
	case paintColor:
		return &solidPainter{premulColor(p.c, opacity)}, nil
	case paintContextFill, paintContextStroke:
		cp := c.st.ctxFill
		if p.kind == paintContextStroke {
			cp = c.st.ctxStroke
		}
		if cp == nil || !cp.has {
			return nil, nil
		}
		// A context paint is the paint of the shape the marker or use
		// stands for; its own opacity is replaced by this element's.
		inner := *cp.p.clone()
		cc := *c
		cc.st = cp.st
		cc.ctm = cp.ctm // a gradient or pattern lives in the context element's space
		return r.makePainter(inner, opacity, &cc, cp.bbox, isFill)
	case paintURL:
		t := r.doc.ids[p.url]
		if t == nil || t.ns != nsSVG {
			return r.fallbackPainter(p, opacity, c, bb, isFill)
		}
		switch t.name {
		case "linearGradient", "radialGradient":
			pt, ok, err := r.gradientPainter(t, opacity, c, bb)
			if err != nil {
				return nil, err
			}
			if !ok {
				return r.fallbackPainter(p, opacity, c, bb, isFill)
			}
			return pt, nil
		case "pattern":
			pt, ok, err := r.patternPainter(t, opacity, c, bb)
			if err != nil {
				return nil, err
			}
			if !ok {
				return r.fallbackPainter(p, opacity, c, bb, isFill)
			}
			return pt, nil
		}
		return r.fallbackPainter(p, opacity, c, bb, isFill)
	}
	return nil, nil
}

func (p *paint) clone() *paint { q := *p; return &q }

func (r *renderer) fallbackPainter(p paint, opacity float64, c *rctx, bb rect, isFill bool) (painter, error) {
	if p.hasFB {
		return r.makePainter(*p.fallback, opacity, c, bb, isFill)
	}
	return nil, nil
}

type stopT struct {
	off float64
	c   color
}

type gradPainter struct {
	inv     mat // device pixel -> gradient space
	radial  bool
	x1, y1  float64 // linear: x1,y1,x2,y2; radial: cx,cy,r in x1,y1,x2 and focal in fx,fy
	x2, y2  float64
	fx, fy  float64
	fr      float64
	stops   []stopT
	spread  uint8 // 0 pad, 1 reflect, 2 repeat
	opacity float64
}

func (g *gradPainter) paintRow(x, y, n int, out []float32) {
	for i := 0; i < n; i++ {
		px, py := g.inv.apply(float64(x+i)+0.5, float64(y)+0.5)
		var t float64
		ok := true
		if !g.radial {
			dx, dy := g.x2-g.x1, g.y2-g.y1
			den := dx*dx + dy*dy
			t = ((px-g.x1)*dx + (py-g.y1)*dy) / den
		} else {
			t, ok = g.radialT(px, py)
		}
		o := out[4*i : 4*i+4]
		if !ok {
			o[0], o[1], o[2], o[3] = 0, 0, 0, 0
			continue
		}
		switch g.spread {
		case 1:
			t = math.Mod(t, 2)
			if t < 0 {
				t += 2
			}
			if t > 1 {
				t = 2 - t
			}
		case 2:
			t -= math.Floor(t)
		}
		c := g.colorAt(t)
		a := clamp01(c.a * g.opacity)
		o[0], o[1], o[2], o[3] = float32(c.r*a), float32(c.g*a), float32(c.b*a), float32(a)
	}
}

func (g *gradPainter) radialT(px, py float64) (float64, bool) {
	dx, dy := g.x1-g.fx, g.y1-g.fy // centre minus focal
	dr := g.x2 - g.fr
	qx, qy := px-g.fx, py-g.fy
	a := dx*dx + dy*dy - dr*dr
	b := qx*dx + qy*dy + g.fr*dr
	c0 := qx*qx + qy*qy - g.fr*g.fr
	if math.Abs(a) < 1e-9*(dx*dx+dy*dy+dr*dr) || a == 0 {
		if dx == 0 && dy == 0 && dr == 0 {
			// fr == r on one centre: only the disc is painted, with the last stop
			if qx*qx+qy*qy <= g.fr*g.fr {
				return 0, true
			}
			return 1, true
		}
		if b == 0 {
			return 0, false
		}
		t := c0 / (2 * b)
		return t, g.fr+t*dr >= 0
	}
	disc := b*b - a*c0
	if disc < 0 {
		return 0, false
	}
	sq := math.Sqrt(disc)
	t1, t2 := (b+sq)/a, (b-sq)/a
	if t1 < t2 {
		t1, t2 = t2, t1
	}
	if g.fr+t1*dr >= 0 {
		return t1, true
	}
	if g.fr+t2*dr >= 0 {
		return t2, true
	}
	return 0, false
}

func (g *gradPainter) colorAt(t float64) color {
	s := g.stops
	if t <= s[0].off {
		return s[0].c
	}
	last := s[len(s)-1]
	if t >= last.off {
		return last.c
	}
	for i := 1; i < len(s); i++ {
		if t < s[i].off {
			a, b := s[i-1], s[i]
			if b.off == a.off {
				return b.c
			}
			f := (t - a.off) / (b.off - a.off)
			return color{a.c.r + (b.c.r-a.c.r)*f, a.c.g + (b.c.g-a.c.g)*f, a.c.b + (b.c.b-a.c.b)*f, a.c.a + (b.c.a-a.c.a)*f}
		}
	}
	return last.c
}

// inheritedAttr reads a non-inherited property, following the keyword
// inherit to the parent element.
func inheritedAttr(n *node, name string) (string, bool) {
	for p := n; p != nil; p = p.parent {
		v, ok := p.get(name)
		if !ok {
			return "", false
		}
		if keyword(v) != "inherit" {
			return v, true
		}
	}
	return "", false
}

// styleOf computes the style of n by resolving its ancestors from the root,
// once a render for each element: every reference to a clip path, mask, marker
// or pattern asks again. The result is shared and must not be changed.
func (r *renderer) styleOf(n *node) *style {
	var chain []*node
	var st *style
	for p := n; p != nil; p = p.parent {
		if st = r.styled[p]; st != nil {
			break
		}
		chain = append(chain, p)
	}
	if st == nil {
		st = r.rootStyle()
	}
	if r.styled == nil {
		r.styled = map[*node]*style{}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		st = r.resolveStyle(chain[i], st)
		r.styled[chain[i]] = st
	}
	return st
}

// hrefChain follows xlink:href of n through elements accepted by ok,
// stopping at cycles and at the reference depth.
func (r *renderer) hrefChain(n *node, ok func(*node) bool) []*node {
	r.reread(n)
	chain := []*node{n}
	seen := map[*node]bool{n: true}
	for len(chain) <= r.lim.MaxReferenceDepth {
		t := r.lookupHref(chain[len(chain)-1])
		if t == nil || t.ns != nsSVG || seen[t] || !ok(t) {
			break
		}
		seen[t] = true
		r.reread(t)
		chain = append(chain, t)
	}
	return chain
}

func firstAttr(chain []*node, name string) (string, *node, bool) {
	for _, n := range chain {
		if v, ok := n.get(name); ok {
			return v, n, true
		}
	}
	return "", nil, false
}

func isGradient(n *node) bool { return n.name == "linearGradient" || n.name == "radialGradient" }

// stopsOf reads the colour stops of a gradient element, once a render: every
// shape the gradient paints asks for them again.
func (r *renderer) stopsOf(stopsSrc *node) []stopT {
	if stops, ok := r.stops[stopsSrc]; ok {
		return stops
	}
	var stops []stopT
	prev := 0.0
	for _, k := range stopsSrc.kids {
		if k.isText() || k.ns != nsSVG || k.name != "stop" {
			continue
		}
		off := 0.0
		if v, ok := k.get("offset"); ok {
			v = strings.TrimSpace(v)
			if strings.HasSuffix(v, "%") {
				if f, ok := parseNumber(v[:len(v)-1]); ok {
					off = f / 100
				}
			} else if f, ok := parseNumber(v); ok {
				off = f
			}
		}
		off = clamp01(off)
		if off < prev {
			off = prev
		}
		prev = off
		sst := r.styleOf(k)
		col := color{0, 0, 0, 1}
		if v, ok := inheritedAttr(k, "stop-color"); ok {
			switch kv := keyword(v); kv {
			case "currentcolor":
				col = sst.color
			default:
				if cc, n, ok := parseColorPrefix(strings.TrimSpace(v)); ok && n == len(strings.TrimSpace(v)) {
					col = cc
				}
			}
		}
		if v, ok := inheritedAttr(k, "stop-opacity"); ok {
			if f, ok := parseOpacity(v); ok {
				col.a *= f
			}
		}
		stops = append(stops, stopT{off, col})
	}
	if r.stops == nil {
		r.stops = map[*node][]stopT{}
	}
	r.stops[stopsSrc] = stops
	return stops
}

func (r *renderer) gradientPainter(g *node, opacity float64, c *rctx, bb rect) (painter, bool, error) {
	chain := r.hrefChain(g, isGradient)
	// Stops come from the first gradient in the chain that has any.
	var stopsSrc *node
	for _, n := range chain {
		for _, k := range n.kids {
			if !k.isText() && k.ns == nsSVG && k.name == "stop" {
				stopsSrc = n
				break
			}
			if !k.isText() {
				r.reread(k)
			}
		}
		if stopsSrc != nil {
			break
		}
	}
	if stopsSrc == nil {
		return nil, false, nil
	}
	stops := r.stopsOf(stopsSrc)
	if len(stops) == 0 {
		return nil, false, nil
	}
	if len(stops) == 1 {
		return &solidPainter{premulColor(stops[0].c, opacity)}, true, nil
	}
	obb := true
	if v, _, ok := firstAttr(chain, "gradientUnits"); ok && keyword(v) == "userspaceonuse" {
		obb = false
	}
	gt := ident
	if _, gn, ok := firstAttr(chain, "gradientTransform"); ok {
		if t, ok := r.attrTransform(gn, "gradientTransform", c, c.st, nil); ok {
			gt = t
		}
	}
	spread := uint8(0)
	if v, _, ok := firstAttr(chain, "spreadMethod"); ok {
		switch keyword(v) {
		case "reflect":
			spread = 1
		case "repeat":
			spread = 2
		}
	}
	m := c.ctm
	vp := c.vp
	if obb {
		if !(bb.w() > 0) || !(bb.h() > 0) {
			return nil, false, nil
		}
		m = m.mul(mat{bb.w(), 0, 0, bb.h(), bb.x0, bb.y0})
		vp = [2]float64{1, 1}
	}
	if gt.det() != 0 && gt.finite() {
		m = m.mul(gt) // a singular gradientTransform is ignored
	}
	inv, ok := m.invert()
	if !ok {
		return nil, false, nil
	}
	// Coordinates: percentages are fractions in bounding box units.
	coord := func(name string, axis byte, def float64) float64 {
		v, _, ok := firstAttr(chain, name)
		if !ok {
			return def
		}
		l, ok := parseLength(v)
		if !ok {
			return def
		}
		switch l.unit {
		case unitPct:
			if obb {
				return l.v / 100
			}
			return lengthPx(l, axis, vp)
		case unitEm:
			return l.v * c.st.fontSize
		case unitEx:
			return l.v * c.st.fontSize / 2
		}
		return l.v
	}
	pct := func(f float64, axis byte) float64 { // default percentages
		if obb {
			return f
		}
		return lengthPx(length{f * 100, unitPct}, axis, vp)
	}
	gp := &gradPainter{inv: inv, stops: stops, spread: spread, opacity: opacity}
	// The kind comes from the element the paint refers to; geometry
	// attributes only come from gradients of the same kind.
	var kindChain []*node
	for _, n := range chain {
		if n.name == g.name {
			kindChain = append(kindChain, n)
		}
	}
	chain = kindChain
	if g.name == "linearGradient" {
		gp.x1, gp.y1 = coord("x1", 'x', pct(0, 'x')), coord("y1", 'y', pct(0, 'y'))
		gp.x2, gp.y2 = coord("x2", 'x', pct(1, 'x')), coord("y2", 'y', pct(0, 'y'))
		if gp.x1 == gp.x2 && gp.y1 == gp.y2 {
			// a zero-length vector paints the last stop's colour
			return &solidPainter{premulColor(stops[len(stops)-1].c, opacity)}, true, nil
		}
		return gp, true, nil
	}
	gp.radial = true
	cx, cy := coord("cx", 'x', pct(.5, 'x')), coord("cy", 'y', pct(.5, 'y'))
	rad := coord("r", 'd', pct(.5, 'd'))
	fx, fy := cx, cy
	if _, _, ok := firstAttr(chain, "fx"); ok {
		fx = coord("fx", 'x', cx)
	}
	if _, _, ok := firstAttr(chain, "fy"); ok {
		fy = coord("fy", 'y', cy)
	}
	fr := coord("fr", 'd', 0)
	if !(rad > 0) {
		// a zero or negative radius paints the last stop's colour
		return &solidPainter{premulColor(stops[len(stops)-1].c, opacity)}, true, nil
	}
	if fr < 0 {
		fr = 0
	}
	gp.x1, gp.y1, gp.x2 = cx, cy, rad
	gp.fx, gp.fy, gp.fr = fx, fy, fr
	return gp, true, nil
}

// ---- Patterns ----

type patternPainter struct {
	tile    *layer
	inv     mat     // device -> tile space (units of the pattern tile)
	w, h    float64 // the period in tile pixels: the tile's size rounded up
	cx, cy  float64 // tile pixels per unit of tile space
	tw, th  int
	opacity float32
	nearest bool // axis-aligned: texels are sampled without blurring
}

func (p *patternPainter) paintRow(x, y, n int, out []float32) {
	for i := 0; i < n; i++ {
		u, v := p.inv.apply(float64(x+i)+0.5, float64(y)+0.5)
		u, v = u*p.cx, v*p.cy
		u -= math.Floor(u/p.w) * p.w
		v -= math.Floor(v/p.h) * p.h
		if p.nearest {
			sx := min(p.tw-1, int(u))
			sy := min(p.th-1, int(v))
			px := p.tile.pix[4*(sy*p.tw+sx):]
			o := out[4*i : 4*i+4]
			o[0], o[1], o[2], o[3] = px[0]*p.opacity, px[1]*p.opacity, px[2]*p.opacity, px[3]*p.opacity
			continue
		}
		fx := u - 0.5
		fy := v - 0.5
		x0, y0 := math.Floor(fx), math.Floor(fy)
		ax, ay := float32(fx-x0), float32(fy-y0)
		ix, iy := int(x0), int(y0)
		var acc [4]float32
		for k := 0; k < 4; k++ {
			dx, dy := k&1, k>>1
			wx, wy := 1-ax, 1-ay
			if dx == 1 {
				wx = ax
			}
			if dy == 1 {
				wy = ay
			}
			wgt := wx * wy
			sx := ((ix+dx)%p.tw + p.tw) % p.tw
			sy := ((iy+dy)%p.th + p.th) % p.th
			px := p.tile.pix[4*(sy*p.tw+sx):]
			acc[0] += px[0] * wgt
			acc[1] += px[1] * wgt
			acc[2] += px[2] * wgt
			acc[3] += px[3] * wgt
		}
		o := out[4*i : 4*i+4]
		o[0], o[1], o[2], o[3] = acc[0]*p.opacity, acc[1]*p.opacity, acc[2]*p.opacity, acc[3]*p.opacity
	}
}

func (r *renderer) patternPainter(pn *node, opacity float64, c *rctx, bb rect) (painter, bool, error) {
	chain := r.hrefChain(pn, func(n *node) bool { return n.name == "pattern" })
	obb := true
	if v, _, ok := firstAttr(chain, "patternUnits"); ok && keyword(v) == "userspaceonuse" {
		obb = false
	}
	contentOBB := false
	if v, _, ok := firstAttr(chain, "patternContentUnits"); ok && keyword(v) == "objectboundingbox" {
		contentOBB = true
	}
	var content *node
	for _, n := range chain {
		for _, k := range n.kids {
			if !k.isText() && k.ns == nsSVG {
				content = n
				break
			}
		}
		if content != nil {
			break
		}
	}
	if content == nil {
		return nil, false, nil
	}
	pt := ident
	if _, pn, ok := firstAttr(chain, "patternTransform"); ok {
		if t, ok := r.attrTransform(pn, "patternTransform", c, c.st, nil); ok {
			pt = t
		}
	}
	get := func(name string, axis byte) float64 {
		v, _, ok := firstAttr(chain, name)
		if !ok {
			return 0
		}
		l, ok := parseLength(v)
		if !ok {
			return 0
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
	x, y, w, h := get("x", 'x'), get("y", 'y'), get("width", 'x'), get("height", 'y')
	if obb {
		if !(bb.w() > 0) || !(bb.h() > 0) {
			return nil, false, nil
		}
		x, y, w, h = bb.x0+x*bb.w(), bb.y0+y*bb.h(), w*bb.w(), h*bb.h()
	}
	if !(w > 0) || !(h > 0) {
		return nil, false, nil
	}
	if pt.det() == 0 || !pt.finite() {
		pt = ident // a singular patternTransform is ignored
	}
	P := c.ctm.mul(pt).mul(translate(x, y))
	inv, ok := P.invert()
	if !ok {
		return nil, false, nil
	}
	sx, sy := math.Hypot(P[0], P[1]), math.Hypot(P[2], P[3])
	tw, th := w*sx, h*sy
	// The tile is drawn at device resolution; a tile beyond the pixel budget
	// (halved per nesting level) is drawn coarser, never refused.
	budget := float64(r.lim.MaxPatternTilePixels) / math.Pow(2, float64(r.patDepth))
	const side = 16384.0
	k := 1.0
	if tw > side {
		k = math.Min(k, side/tw)
	}
	if th > side {
		k = math.Min(k, side/th)
	}
	if a := tw * th * k * k; a > budget {
		k = math.Min(k, math.Sqrt(budget/(tw*th)))
	}
	tw, th = tw*k, th*k
	itw, ith := max(1, int(math.Ceil(tw-1e-9))), max(1, int(math.Ceil(th-1e-9)))
	ok2, err := r.pushRef(pn)
	if err != nil {
		return nil, false, err
	}
	if !ok2 {
		return nil, false, nil
	}
	defer r.popRef()
	if r.layerDepth+1 > r.lim.MaxLayerDepth {
		return nil, false, errLimit("layer depth", int64(r.layerDepth+1), int64(r.lim.MaxLayerDepth))
	}
	r.layerDepth++
	r.patDepth++
	r.inUse++
	defer func() { r.layerDepth--; r.patDepth--; r.inUse-- }()
	// The content keeps the scale the tile is seen at; the tile repeats with
	// its pixel size as the period, so it is not stretched to the exact period
	// (the reference renderings round the period up to whole pixels).
	cm := scaleM(tw/w, th/h)
	vp := c.vp
	if v, _, ok := firstAttr(chain, "viewBox"); ok {
		if vb, ok := parseViewBox(v); ok {
			a := defaultAspect
			if pa, _, ok := firstAttr(chain, "preserveAspectRatio"); ok {
				a = parseAspect(pa)
			}
			cm = cm.mul(viewBoxTransform(vb, a, w, h))
			vp = [2]float64{vb.w, vb.h}
		}
	} else if contentOBB {
		cm = cm.mul(scaleM(bb.w(), bb.h()))
	}
	// Inside another reference what is drawn can depend on the chain, so only
	// a tile asked for directly is kept.
	direct := len(r.refStack) == 1 && r.refBase == 0
	key := tileKey{content, itw, ith, cm, vp}
	var tile *layer
	if direct {
		tile = r.budget.tiles.get(key)
	}
	if tile == nil {
		if err := r.charge(int64(itw) * int64(ith)); err != nil {
			return nil, false, err
		}
		tile = newLayer(image.Rect(0, 0, itw, ith))
		st := r.styleOf(content)
		tc := &rctx{ctm: cm, st: st, vp: vp, dst: tile}
		if err := r.drawChildren(content, tc); err != nil {
			return nil, false, err
		}
		if direct {
			r.budget.tiles.put(key, tile, r.lim.MaxPatternTilePixels)
		}
	}
	return &patternPainter{tile: tile, inv: inv, w: float64(itw), h: float64(ith), cx: tw / w, cy: th / h, tw: itw, th: ith, opacity: float32(opacity),
		nearest: math.Abs(P[1]) < 1e-9 && math.Abs(P[2]) < 1e-9}, true, nil
}

// strokeCentreTol is the flattening tolerance of a stroke's centre line in
// device pixels. Shape strokes follow the reference renderings best with
// chords a little coarser than the fill tolerance (measured over the whole
// resvg set: four more renderings land inside the pixel budget with 0.15 than
// with 0.1, and none leaves it); glyph outlines are small and dense, so their
// strokes keep flatTol.
func (r *renderer) strokeCentreTol() float64 {
	if r.glyphStroke {
		return flatTol
	}
	return 0.15
}

// flatTol is the flattening tolerance in device pixels. Finer values moved
// edge coverage away from the reference renderings, coarser ones lost shape.
const flatTol = 0.1
