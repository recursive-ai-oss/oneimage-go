package svg

import (
	"math"
	"strings"

	"recursiveai.org/go/oneimage/internal/geom"
)

type mvertex struct {
	x, y     float64
	in, out  [2]float64 // unit tangents; zero when absent
	hasIn    bool
	hasOut   bool
	startsSP bool
	endsSP   bool
	curved   bool // a curve meets here: decides which way exactly opposite directions bisect
}

func unit(dx, dy float64) ([2]float64, bool) {
	l := math.Hypot(dx, dy)
	if l == 0 || math.IsNaN(l) {
		return [2]float64{}, false
	}
	return [2]float64{dx / l, dy / l}, true
}

// pathVertices lists the vertices of p with the directions of the segments
// that meet there (SVG 1.1 section 11.6.2).
func pathVertices(p geom.Path) []mvertex {
	var vs []mvertex
	pi := 0
	var cx, cy, sx, sy float64
	spStart := -1
	first := func(dx, dy float64) {} // placeholder to keep code shape simple
	_ = first
	setOut := func(i int, dx, dy float64) {
		if d, ok := unit(dx, dy); ok && !vs[i].hasOut {
			vs[i].out, vs[i].hasOut = d, true
		}
	}
	for _, v := range p.Verbs {
		switch v {
		case geom.MoveTo:
			cx, cy = p.Pts[pi], p.Pts[pi+1]
			pi += 2
			sx, sy = cx, cy
			vs = append(vs, mvertex{x: cx, y: cy, startsSP: true})
			spStart = len(vs) - 1
		case geom.LineTo:
			x, y := p.Pts[pi], p.Pts[pi+1]
			pi += 2
			if len(vs) > 0 {
				setOut(len(vs)-1, x-cx, y-cy)
			}
			nv := mvertex{x: x, y: y}
			nv.in, nv.hasIn = unit(x-cx, y-cy)
			vs = append(vs, nv)
			cx, cy = x, y
		case geom.QuadTo:
			c1x, c1y, x, y := p.Pts[pi], p.Pts[pi+1], p.Pts[pi+2], p.Pts[pi+3]
			pi += 4
			if len(vs) > 0 {
				if _, ok := unit(c1x-cx, c1y-cy); ok {
					setOut(len(vs)-1, c1x-cx, c1y-cy)
				} else {
					setOut(len(vs)-1, x-cx, y-cy)
				}
			}
			nv := mvertex{x: x, y: y, curved: true}
			if len(vs) > 0 {
				vs[len(vs)-1].curved = true
			}
			if d, ok := unit(x-c1x, y-c1y); ok {
				nv.in, nv.hasIn = d, true
			} else {
				nv.in, nv.hasIn = unit(x-cx, y-cy)
			}
			vs = append(vs, nv)
			cx, cy = x, y
		case geom.CubicTo:
			c1x, c1y, c2x, c2y, x, y := p.Pts[pi], p.Pts[pi+1], p.Pts[pi+2], p.Pts[pi+3], p.Pts[pi+4], p.Pts[pi+5]
			pi += 6
			if len(vs) > 0 {
				switch {
				case c1x != cx || c1y != cy:
					setOut(len(vs)-1, c1x-cx, c1y-cy)
				case c2x != cx || c2y != cy:
					setOut(len(vs)-1, c2x-cx, c2y-cy)
				default:
					setOut(len(vs)-1, x-cx, y-cy)
				}
			}
			nv := mvertex{x: x, y: y, curved: true}
			if len(vs) > 0 {
				vs[len(vs)-1].curved = true
			}
			switch {
			case x != c2x || y != c2y:
				nv.in, nv.hasIn = unit(x-c2x, y-c2y)
			case x != c1x || y != c1y:
				nv.in, nv.hasIn = unit(x-c1x, y-c1y)
			default:
				nv.in, nv.hasIn = unit(x-cx, y-cy)
			}
			vs = append(vs, nv)
			cx, cy = x, y
		case geom.Close:
			if len(vs) > 0 {
				setOut(len(vs)-1, sx-cx, sy-cy)
			}
			nv := mvertex{x: sx, y: sy, endsSP: true}
			nv.in, nv.hasIn = unit(sx-cx, sy-cy)
			_ = spStart // the start and end vertices of a closed subpath keep their own directions
			vs = append(vs, nv)
			cx, cy = sx, sy
		}
	}
	return vs
}

// angleAt is the marker direction at v: the bisector of the incoming and
// outgoing directions, or whichever exists.
func (v *mvertex) angle() float64 {
	switch {
	case v.hasIn && v.hasOut:
		a1 := math.Atan2(v.in[1], v.in[0])
		a2 := math.Atan2(v.out[1], v.out[0])
		d := a2 - a1
		switch {
		case math.Abs(math.Abs(d)-math.Pi) < 1e-9:
			// Exactly opposite directions have two bisectors. Lines turn
			// clockwise and curves counter-clockwise, as the reference renders do.
			d = math.Pi
			if v.curved {
				d = -math.Pi
			}
		case d > math.Pi:
			d -= 2 * math.Pi
		}
		for d < -math.Pi {
			d += 2 * math.Pi
		}
		return a1 + d/2
	case v.hasIn:
		return math.Atan2(v.in[1], v.in[0])
	case v.hasOut:
		return math.Atan2(v.out[1], v.out[0])
	}
	return 0
}

// parseAngle reads a CSS angle in degrees: deg, grad, rad, turn or a bare number.
func parseAngle(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	for _, u := range []struct {
		suf string
		k   float64
	}{{"deg", 1}, {"grad", 0.9}, {"rad", 180 / math.Pi}, {"turn", 360}} {
		if strings.HasSuffix(s, u.suf) {
			f, ok := parseNumber(s[:len(s)-len(u.suf)])
			return f * u.k, ok
		}
	}
	return parseNumber(s)
}

func (r *renderer) drawMarkers(n *node, c *rctx, path geom.Path, bb rect) error {
	st := c.st
	if !st.hasMarker[0] && !st.hasMarker[1] && !st.hasMarker[2] {
		return nil
	}
	vs := pathVertices(path)
	if len(vs) == 0 {
		return nil
	}
	for i := range vs {
		kind := 1
		if i == 0 {
			kind = 0
		} else if i == len(vs)-1 {
			kind = 2
		}
		if !st.hasMarker[kind] {
			continue
		}
		if kind == 1 && vs[i].endsSP {
			// A closing vertex that is followed by another subpath is not
			// marked: the reference renders show only the subpath's start marker.
			continue
		}
		mk := r.doc.ids[st.markers[kind]]
		if mk == nil || mk.ns != nsSVG || mk.name != "marker" {
			continue
		}
		if err := r.drawMarker(mk, c, &vs[i], kind == 0, bb); err != nil {
			return err
		}
	}
	return nil
}

func (r *renderer) drawMarker(mk *node, c *rctx, v *mvertex, isStart bool, bb rect) error {
	// A marker is never drawn inside itself, however far back it started.
	for _, s := range r.refStack {
		if s == mk {
			return nil
		}
	}
	ok, err := r.pushRef(mk)
	if err != nil || !ok {
		return err
	}
	defer r.popRef()
	base := r.refBase
	r.refBase = len(r.refStack)
	defer func() { r.refBase = base }()
	if err := r.countInstance(); err != nil {
		return err
	}
	r.inUse++
	defer func() { r.inUse-- }()
	r.reread(mk)
	mst := r.styleOf(mk)
	mw := r.attrLen(mk, "markerWidth", 'x', mst, c.vp, 3)
	mh := r.attrLen(mk, "markerHeight", 'y', mst, c.vp, 3)
	if !(mw > 0) || !(mh > 0) {
		return nil
	}
	sw := 1.0
	if u, ok := mk.get("markerUnits"); !ok || keyword(u) != "userspaceonuse" {
		sw = lengthPx(c.st.strokeWidth, 'd', c.vp)
	}
	angle := 0.0
	if o, ok := mk.get("orient"); ok {
		switch ov := keyword(o); ov {
		case "auto":
			angle = v.angle()
		case "auto-start-reverse":
			angle = v.angle()
			if isStart {
				angle += math.Pi
			}
		default:
			if f, ok := parseAngle(ov); ok {
				angle = f * math.Pi / 180
			}
		}
	}
	s, co := math.Sincos(angle)
	m0 := c.ctm.mul(translate(v.x, v.y)).mul(mat{co, s, -s, co, 0, 0}).mul(scaleM(sw, sw))
	vbT := ident
	vp := c.vp
	if vv, ok := mk.get("viewBox"); ok {
		if vb, ok := parseViewBox(vv); ok {
			a := defaultAspect
			if pa, ok := mk.get("preserveAspectRatio"); ok {
				a = parseAspect(pa)
			}
			vbT = viewBoxTransform(vb, a, mw, mh)
			vp = [2]float64{vb.w, vb.h}
		}
	}
	rx := r.attrLen(mk, "refX", 'x', mst, c.vp, 0)
	ry := r.attrLen(mk, "refY", 'y', mst, c.vp, 0)
	px, py := vbT.apply(rx, ry)
	m1 := m0.mul(translate(-px, -py))
	cctx := &rctx{ctm: m1.mul(vbT), st: mst, vp: vp, dst: c.dst}
	// Context paints: the shape's fill and stroke.
	cst := *mst
	cst.ctxFill = r.mkContext(c.st.fill, c.st, bb, c.ctm)
	cst.ctxStroke = r.mkContext(c.st.stroke, c.st, bb, c.ctm)
	cctx.st = &cst
	clip := !overflowVisible(mk)
	if !clip {
		return r.drawChildren(mk, cctx)
	}
	return r.withClipPath(c, rectPath(0, 0, mw, mh, 0, 0), m1, func(lc *rctx) error {
		cc := *cctx
		cc.dst = lc.dst
		return r.drawChildren(mk, &cc)
	})
}

// overflowVisible reports whether n's overflow property lets content show
// outside its viewport. inherit takes the parent's value; the root's initial
// value is visible (CSS Overflow 3).
func overflowVisible(n *node) bool {
	for first := true; n != nil; n, first = n.parent, false {
		v, ok := n.get("overflow")
		if !ok {
			if first {
				return false
			}
			continue // an inherited value that nobody set is the initial one
		}
		switch keyword(v) {
		case "visible", "auto":
			return true
		case "inherit":
			continue
		}
		return false
	}
	return true
}
