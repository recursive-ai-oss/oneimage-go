package svg

import (
	"image"
	"math"
	"strings"

	"recursiveai.org/go/oneimage/internal/blend"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
)

// ---- Bounding boxes ----

// nodeBBox is the object bounding box of n in its own user space (after its
// transform): the union of its geometry, strokes not included.
func (r *renderer) nodeBBox(n *node, c *rctx) (rect, bool) {
	var acc rect
	has := false
	r.bboxAcc(n, c.st, c.vp, ident, &acc, &has, 0)
	return acc, has
}

func (r *renderer) bboxChildren(n *node, m mat, st *style, vp [2]float64, depth int) (rect, bool) {
	var acc rect
	has := false
	for _, k := range n.kids {
		if !k.isText() && k.ns == nsSVG {
			r.bboxElem(k, st, vp, m, &acc, &has, depth+1)
		}
	}
	return acc, has
}

func (r *renderer) bboxAdd(acc *rect, has *bool, b rect) {
	if !*has {
		*acc, *has = b, true
	} else {
		*acc = acc.union(b)
	}
}

// bboxElem adds the bounds of child element k, with its own transform.
func (r *renderer) bboxElem(k *node, parent *style, vp [2]float64, m mat, acc *rect, has *bool, depth int) {
	if !isGraphic(k.name) || isDisplayNone(k) || depth > 400 {
		return
	}
	if len(r.refStack) > 0 && !r.measureAgain(k) {
		return
	}
	ks := r.resolveStyle(k, parent)
	km := m
	if t, ok := r.elemTransform(k, &rctx{ctm: ident, st: ks, vp: vp}, ks, nil); ok {
		km = m.mul(t)
	}
	r.bboxAcc(k, ks, vp, km, acc, has, depth)
}

func (r *renderer) bboxAcc(n *node, st *style, vp [2]float64, m mat, acc *rect, has *bool, depth int) {
	if depth > 400 {
		return
	}
	switch n.name {
	case "g", "a", "svg", "switch":
		for _, k := range n.kids {
			if !k.isText() && k.ns == nsSVG {
				if n.name == "switch" && !r.conditionsPass(k) {
					continue
				}
				r.bboxElem(k, st, vp, m, acc, has, depth+1)
				if n.name == "switch" && isGraphic(k.name) {
					break
				}
			}
		}
	case "use":
		t := r.lookupHref(n)
		if t == nil || t.ns != nsSVG || r.useCycles(n, t) || len(r.refStack) > r.lim.MaxReferenceDepth {
			return
		}
		x := r.attrLen(n, "x", 'x', st, vp, 0)
		y := r.attrLen(n, "y", 'y', st, vp, 0)
		r.refStack = append(r.refStack, t)
		defer func() { r.refStack = r.refStack[:len(r.refStack)-1] }()
		um := m.mul(translate(x, y))
		if t.name == "symbol" || t.name == "svg" {
			for _, k := range t.kids {
				if !k.isText() && k.ns == nsSVG {
					r.bboxElem(k, st, vp, um, acc, has, depth+1)
				}
			}
			return
		}
		r.bboxElem(t, st, vp, um, acc, has, depth+1)
	case "image":
		w := r.attrLen(n, "width", 'x', st, vp, 0)
		h := r.attrLen(n, "height", 'y', st, vp, 0)
		x := r.attrLen(n, "x", 'x', st, vp, 0)
		y := r.attrLen(n, "y", 'y', st, vp, 0)
		if w > 0 && h > 0 {
			p, _ := rectPath(x, y, w, h, 0, 0), 0
			if b, ok := pathRect(p.Transform(geom.Matrix(m))); ok {
				r.bboxAdd(acc, has, b)
			}
		}
	case "text":
		if b, ok := r.textBBox(n, st, vp, m); ok {
			r.bboxAdd(acc, has, b)
		}
	case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon":
		p, ok := r.shapeGeometry(n, &rctx{st: st, vp: vp})
		if !ok {
			return
		}
		if b, ok := pathRect(p.Transform(geom.Matrix(m))); ok {
			r.bboxAdd(acc, has, b)
		}
		if r.bboxStroke {
			if o, ok := r.strokeOutlineOf(p, st, vp); ok {
				if b, ok := pathRect(o.Transform(geom.Matrix(m))); ok {
					r.bboxAdd(acc, has, b)
				}
			}
		}
	}
}

// measureAgain counts k measured through a reference, and reports whether the
// walk may go on. Uses of groups of uses make a number of copies that doubles
// with each level, and they are measured before any of them is drawn. A sum
// past its limit fails the render at the next call of cancelled.
func (r *renderer) measureAgain(k *node) bool {
	r.reread(k)
	r.measured++
	if r.measured&1023 == 0 && r.ctx != nil && r.ctx.Err() != nil {
		return false
	}
	return r.measured <= r.maxMeasured() && r.budget.read.Load() <= int64(r.lim.MaxInstancedContent)
}

func (r *renderer) maxMeasured() int64 { return 2 * int64(r.lim.MaxInstances) }

// ---- Clip paths ----

// maskLinkLoops is linkLoops for the mask links of mn, followed once a
// render: every element the mask applies to asks again.
func (r *renderer) maskLinkLoops(mn *node) bool {
	loops, ok := r.maskLoops[mn]
	if !ok {
		if r.maskLoops == nil {
			r.maskLoops = map[*node]bool{}
		}
		loops = r.linkLoops(mn, "mask", "mask")
		r.maskLoops[mn] = loops
	}
	return loops
}

// linkLoops reports whether following the attr links of start (each to an
// element called want) comes back to start.
func (r *renderer) linkLoops(start *node, attr, want string) bool {
	cur := start
	for i := 0; i < 64; i++ {
		v, ok := cur.get(attr)
		if !ok {
			return false
		}
		id, _, ok := parseURLRef(strings.TrimSpace(v))
		if !ok || id == "" {
			return false
		}
		t := r.doc.ids[id]
		if t == nil || t.name != want {
			return false
		}
		if t == start {
			return true
		}
		cur = t
	}
	return true
}

func onesMask(lr image.Rectangle) []float32 {
	m := make([]float32, lr.Dx()*lr.Dy())
	for i := range m {
		m[i] = 1
	}
	return m
}

func unitsOBB(n *node, attr string, def bool) bool {
	if v, ok := n.get(attr); ok {
		switch keyword(v) {
		case "objectboundingbox":
			return true
		case "userspaceonuse":
			return false
		}
	}
	return def
}

func bboxMatrix(b rect) mat { return mat{b.w(), 0, 0, b.h(), b.x0, b.y0} }

// clipMask returns the coverage of clipPath cp over lr in device space, or
// nil when the clipped element is not drawn at all.
func (r *renderer) clipMask(cp *node, c *rctx, bbox rect, bbOK bool, lr image.Rectangle) ([]float32, error) {
	ok, err := r.pushRef(cp)
	if err != nil {
		return nil, err
	}
	if !ok {
		return onesMask(lr), nil // a reference cycle: the link is ignored
	}
	defer r.popRef()
	m := c.ctm
	if t, ok := r.elemTransform(cp, &rctx{ctm: ident, st: r.resolveStyle(cp, c.st), vp: c.vp}, c.st, nil); ok {
		m = m.mul(t)
	}
	if unitsOBB(cp, "clipPathUnits", false) {
		if !bbOK || !(bbox.w() > 0) || !(bbox.h() > 0) {
			return nil, nil
		}
		m = m.mul(bboxMatrix(bbox))
	}
	w, h := lr.Dx(), lr.Dy()
	cov := make([]float32, w*h)
	r.reread(cp)
	cst := r.styleOf(cp)
	r.inUse++
	defer func() { r.inUse-- }()
	for _, k := range cp.kids {
		if k.isText() {
			continue
		}
		r.reread(k)
		if err := r.cancelled(); err != nil {
			return nil, err
		}
		if k.ns != nsSVG || isDisplayNone(k) {
			continue
		}
		if err := r.countInstance(); err != nil {
			return nil, err
		}
		if !r.conditionsPass(k) {
			continue
		}
		child := k
		km := m
		ks := r.resolveStyle(k, cst)
		if t, ok := r.elemTransform(k, &rctx{ctm: ident, st: ks, vp: c.vp}, ks, nil); ok {
			km = km.mul(t)
		}
		if k.name == "use" {
			t := r.lookupHref(k)
			if t == nil || t.ns != nsSVG || r.useCycles(k, t) {
				continue
			}
			switch t.name {
			case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "text":
			default:
				continue
			}
			km = km.mul(translate(r.attrLen(k, "x", 'x', ks, c.vp, 0), r.attrLen(k, "y", 'y', ks, c.vp, 0)))
			child = t
			r.reread(t)
			ks = r.resolveStyle(t, ks)
			if tt, ok := r.elemTransform(t, &rctx{ctm: ident, st: ks, vp: c.vp}, ks, nil); ok {
				km = km.mul(tt)
			}
			if isDisplayNone(t) {
				continue
			}
		}
		if ks.hidden {
			continue
		}
		// Each child of a clip path is drawn into a mask of its own.
		if err := r.chargeArea(lr); err != nil {
			return nil, err
		}
		var childCov []float32
		switch child.name {
		case "text":
			cl := newLayer(lr)
			cc := &rctx{ctm: km, st: ks, vp: c.vp, dst: cl}
			ks2 := *ks
			ks2.fill = paint{kind: paintColor, c: color{0, 0, 0, 1}}
			ks2.stroke = paint{kind: paintNone}
			ks2.fillOpacity = 1
			cc.st = &ks2
			if err := r.drawText(child, cc); err != nil {
				return nil, err
			}
			childCov = make([]float32, w*h)
			for i := range childCov {
				childCov[i] = cl.pix[4*i+3]
			}
		default:
			path, ok := r.shapeGeometry(child, &rctx{st: ks, vp: c.vp})
			if !ok {
				continue
			}
			fl, err := path.Transform(geom.Matrix(km)).Flatten(flatTol, nil)
			if err != nil {
				continue
			}
			rule := raster.NonZero
			if ks.clipEvenOdd {
				rule = raster.EvenOdd
			}
			childCov = coverage(lr, &fl, rule, !ks.crisp)
		}
		if v, ok := k.get("clip-path"); ok {
			if id, _, ok := parseURLRef(strings.TrimSpace(v)); ok && id != "" {
				if t := r.doc.ids[id]; t != nil && t.name == "clipPath" {
					cb, cok := rect{}, false
					if p, ok := r.shapeGeometry(child, &rctx{st: ks, vp: c.vp}); ok {
						cb, cok = pathRect(p)
					}
					cc := &rctx{ctm: km, st: ks, vp: c.vp, dst: nil}
					sub, err := r.clipMask(t, cc, cb, cok, lr)
					if err != nil {
						return nil, err
					}
					if sub == nil {
						continue
					}
					for i := range childCov {
						childCov[i] *= sub[i]
					}
				}
			}
		}
		for i, v := range childCov {
			if v > 0 {
				cov[i] = cov[i] + v - cov[i]*v
			}
		}
	}
	// A clip-path on the clipPath element itself intersects, unless the
	// links loop back to this clipPath.
	if v, ok := cp.get("clip-path"); ok {
		if id, _, ok := parseURLRef(strings.TrimSpace(v)); ok && id != "" {
			if t := r.doc.ids[id]; t != nil && t.name == "clipPath" {
				sub, err := r.clipMask(t, c, bbox, bbOK, lr)
				if err != nil {
					return nil, err
				}
				if sub == nil {
					return nil, nil
				}
				for i := range cov {
					cov[i] *= sub[i]
				}
			}
		}
	}
	return cov, nil
}

// ---- Masks ----

func (r *renderer) maskCoverage(mn *node, c *rctx, bbox rect, bbOK bool, lr image.Rectangle) ([]float32, error) {
	ok, err := r.pushRef(mn)
	if err != nil {
		return nil, err
	}
	if !ok {
		return onesMask(lr), nil // a reference cycle: the link is ignored
	}
	defer r.popRef()
	if r.layerDepth+1 > r.lim.MaxLayerDepth {
		return nil, errLimit("layer depth", int64(r.layerDepth+1), int64(r.lim.MaxLayerDepth))
	}
	obb := unitsOBB(mn, "maskUnits", true)
	contentOBB := unitsOBB(mn, "maskContentUnits", false)
	if (obb || contentOBB) && (!bbOK || !(bbox.w() > 0) || !(bbox.h() > 0)) {
		return nil, nil
	}
	get := func(name string, axis byte, def float64) float64 {
		v, ok := mn.get(name)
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
	var x, y, w, h float64
	if obb {
		x, y, w, h = get("x", 'x', -0.1), get("y", 'y', -0.1), get("width", 'x', 1.2), get("height", 'y', 1.2)
		x, y, w, h = bbox.x0+x*bbox.w(), bbox.y0+y*bbox.h(), w*bbox.w(), h*bbox.h()
	} else {
		x = get("x", 'x', -0.1*c.vp[0])
		y = get("y", 'y', -0.1*c.vp[1])
		w = get("width", 'x', 1.2*c.vp[0])
		h = get("height", 'y', 1.2*c.vp[1])
	}
	if !(w > 0) || !(h > 0) {
		return nil, nil
	}
	r.layerDepth++
	r.inUse++
	defer func() { r.layerDepth--; r.inUse-- }()
	if err := r.chargeArea(lr); err != nil {
		return nil, err
	}
	l := newLayer(lr)
	m := c.ctm
	if contentOBB {
		m = m.mul(bboxMatrix(bbox))
	}
	r.reread(mn)
	mst := r.styleOf(mn)
	cc := &rctx{ctm: m, st: mst, vp: c.vp, dst: l}
	if err := r.drawChildren(mn, cc); err != nil {
		return nil, err
	}
	// Region clip.
	fl, err := rectPath(x, y, w, h, 0, 0).Transform(geom.Matrix(c.ctm)).Flatten(flatTol, nil)
	if err != nil {
		return nil, nil
	}
	region := coverage(lr, &fl, raster.NonZero, true)
	alphaMask := false
	if v, ok := mn.get("mask-type"); ok && keyword(v) == "alpha" {
		alphaMask = true
	}
	out := make([]float32, len(region))
	linear := false // color-interpolation does not change how a mask is read
	for i := range out {
		px := l.pix[4*i : 4*i+4]
		a := px[3]
		if a <= 0 {
			continue
		}
		var v float32
		if alphaMask {
			v = a
		} else {
			rr, gg, bb2 := px[0], px[1], px[2]
			if linear {
				rr, gg, bb2 = srgbToLinearF(rr/a)*a, srgbToLinearF(gg/a)*a, srgbToLinearF(bb2/a)*a
			}
			v = 0.2125*rr + 0.7154*gg + 0.0721*bb2
		}
		out[i] = v * region[i]
	}
	if v, ok := mn.get("mask"); ok && !r.maskLinkLoops(mn) {
		if id, _, ok := parseURLRef(strings.TrimSpace(v)); ok && id != "" {
			if t := r.doc.ids[id]; t != nil && t.name == "mask" {
				sub, err := r.maskCoverage(t, c, bbox, bbOK, lr)
				if err != nil {
					return nil, err
				}
				if sub == nil {
					return nil, nil
				}
				for i := range out {
					out[i] *= sub[i]
				}
			}
		}
	}
	return out, nil
}

func srgbToLinearF(v float32) float32 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return float32(math.Pow(float64(v)+0.055, 2.4) / math.Pow(1.055, 2.4))
}

var _ = blend.ModeNormal
