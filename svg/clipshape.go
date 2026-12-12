package svg

import (
	"image"
	"math"
	"strings"

	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
)

// Basic shapes and reference boxes as clip-path values (CSS Masking 1
// section 5.1, CSS Shapes 1 section 3): inset(), circle(), ellipse(),
// polygon(), path(), shape(), rect() and xywh(), each optionally followed by a
// <geometry-box>, or a <geometry-box> on its own.

// clipRef is a clip-path value that is a basic shape or a box, not a url().
type clipRef struct {
	fn   string // lower-case function name; empty when only a box was given
	args string // the text between the parentheses
	box  string // fill-box, stroke-box or view-box; empty when none was given
}

// parseClipShape reads a clip-path value. ok is false for none, for a url()
// reference (the caller handles those) and for anything that is not valid:
// an invalid declaration clips nothing.
func parseClipShape(v string) (ref clipRef, ok bool) {
	toks, good := splitTopLevel(v, func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' })
	if !good || len(toks) == 0 || len(toks) > 2 {
		return clipRef{}, false
	}
	for _, t := range toks {
		low := asciiLower(t)
		switch low {
		case "fill-box", "content-box", "padding-box":
			if ref.box != "" {
				return clipRef{}, false
			}
			ref.box = "fill-box"
			continue
		case "stroke-box", "border-box", "margin-box":
			if ref.box != "" {
				return clipRef{}, false
			}
			ref.box = "stroke-box"
			continue
		case "view-box":
			if ref.box != "" {
				return clipRef{}, false
			}
			ref.box = "view-box"
			continue
		}
		open := strings.IndexByte(low, '(')
		if open <= 0 || !strings.HasSuffix(low, ")") || ref.fn != "" {
			return clipRef{}, false
		}
		name := low[:open]
		switch name {
		case "inset", "circle", "ellipse", "polygon", "path", "rect", "xywh", "shape":
		default:
			return clipRef{}, false
		}
		ref.fn = name
		ref.args = t[open+1 : len(t)-1]
	}
	return ref, true
}

// splitTopLevel splits s at the bytes sep accepts that are outside
// parentheses and quotes, dropping empty pieces made by runs of whitespace
// separators. ok is false when the brackets or quotes do not close.
func splitTopLevel(s string, sep func(byte) bool) (out []string, ok bool) {
	depth := 0
	var quote byte
	start := 0
	flush := func(end int) {
		if p := strings.TrimSpace(s[start:end]); p != "" {
			out = append(out, p)
		}
	}
	comma := sep(',')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth < 0 {
				return nil, false
			}
		case depth == 0 && sep(c):
			if comma {
				if p := strings.TrimSpace(s[start:i]); p == "" {
					out = append(out, "")
				} else {
					out = append(out, p)
				}
			} else {
				flush(i)
			}
			start = i + 1
		}
	}
	if depth != 0 || quote != 0 {
		return nil, false
	}
	if comma {
		out = append(out, strings.TrimSpace(s[start:]))
	} else {
		flush(len(s))
	}
	return out, true
}

func isSpaceByte(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }
func isCommaByte(c byte) bool { return c == ',' }

// fields splits at whitespace outside parentheses.
func clipFields(s string) ([]string, bool) { return splitTopLevel(s, isSpaceByte) }

// ---- Lengths, percentages and calc() ----

// clipLP is a <length-percentage> as pct percent of a reference length plus
// px pixels.
type clipLP struct{ pct, px float64 }

func (v clipLP) at(ref float64) float64 { return v.pct/100*ref + v.px }

// clipCalcMaxDepth bounds the nesting of parentheses inside calc().
const clipCalcMaxDepth = 16

type clipCalc struct {
	s     string
	i     int
	st    *style
	depth int
}

// calcVal is a value inside calc(): a length-percentage, or a plain number
// (num set, held in px) that can scale one.
type calcVal struct {
	clipLP
	num bool
}

func (p *clipCalc) ws() {
	for p.i < len(p.s) && isSpaceByte(p.s[p.i]) {
		p.i++
	}
}

func (p *clipCalc) expr() (calcVal, bool) {
	v, ok := p.term()
	if !ok {
		return v, false
	}
	for {
		p.ws()
		if p.i >= len(p.s) || (p.s[p.i] != '+' && p.s[p.i] != '-') {
			return v, true
		}
		op := p.s[p.i]
		// CSS Values 4 section 10.1: + and - need whitespace on both sides.
		if p.i+1 >= len(p.s) || !isSpaceByte(p.s[p.i+1]) || !isSpaceByte(p.s[p.i-1]) {
			return v, false
		}
		p.i++
		w, ok := p.term()
		if !ok || v.num != w.num {
			return v, false
		}
		if op == '-' {
			w.pct, w.px = -w.pct, -w.px
		}
		v.pct += w.pct
		v.px += w.px
	}
}

func (p *clipCalc) term() (calcVal, bool) {
	v, ok := p.factor()
	if !ok {
		return v, false
	}
	for {
		p.ws()
		if p.i >= len(p.s) || (p.s[p.i] != '*' && p.s[p.i] != '/') {
			return v, true
		}
		op := p.s[p.i]
		p.i++
		w, ok := p.factor()
		if !ok {
			return v, false
		}
		if op == '*' {
			switch {
			case w.num:
				v.pct, v.px = v.pct*w.px, v.px*w.px
			case v.num:
				v = calcVal{clipLP{w.pct * v.px, w.px * v.px}, false}
			default:
				return v, false
			}
			continue
		}
		if !w.num || w.px == 0 {
			return v, false
		}
		v.pct, v.px = v.pct/w.px, v.px/w.px
	}
}

func (p *clipCalc) factor() (calcVal, bool) {
	p.ws()
	if p.i >= len(p.s) {
		return calcVal{}, false
	}
	if p.s[p.i] == '(' || (len(p.s)-p.i >= 5 && asciiLower(p.s[p.i:p.i+5]) == "calc(") {
		if p.s[p.i] == '(' {
			p.i++
		} else {
			p.i += 5
		}
		p.depth++
		if p.depth > clipCalcMaxDepth {
			return calcVal{}, false
		}
		v, ok := p.expr()
		p.ws()
		if !ok || p.i >= len(p.s) || p.s[p.i] != ')' {
			return v, false
		}
		p.i++
		p.depth--
		return v, true
	}
	sc := scanner{s: p.s, i: p.i}
	l, ok := sc.length()
	if !ok {
		return calcVal{}, false
	}
	hasUnit := sc.i > p.i && !(p.s[sc.i-1] >= '0' && p.s[sc.i-1] <= '9') && p.s[sc.i-1] != '.'
	p.i = sc.i
	switch {
	case l.unit == unitPct:
		return calcVal{clipLP{l.v, 0}, false}, true
	case l.unit == unitEm:
		return calcVal{clipLP{0, l.v * p.st.fontSize}, false}, true
	case l.unit == unitEx:
		return calcVal{clipLP{0, l.v * p.st.fontSize / 2}, false}, true
	case hasUnit:
		return calcVal{clipLP{0, l.v}, false}, true
	}
	return calcVal{clipLP{0, l.v}, true}, true
}

// parseClipLP reads one <length-percentage>: a length with a unit, a
// percentage, a bare 0, or calc().
func parseClipLP(tok string, st *style) (clipLP, bool) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return clipLP{}, false
	}
	p := &clipCalc{s: tok, st: st}
	v, ok := p.expr()
	p.ws()
	if !ok || p.i != len(tok) {
		return clipLP{}, false
	}
	if v.num && v.px != 0 {
		return clipLP{}, false // a bare number other than 0 is not a length
	}
	return v.clipLP, true
}

// ---- Reference boxes ----

// clipReferenceBox is the box the shape's percentages and offsets refer to.
// Without a <geometry-box> the border-box is used, which for an SVG element
// without a CSS layout box is the stroke bounding box (CSS Masking 1
// section 5.1).
func (r *renderer) clipReferenceBox(box string, n *node, c *rctx, bbox func() (rect, bool)) rect {
	switch box {
	case "view-box":
		// The box sits at the origin of the user coordinate system, with the
		// size of the viewBox (or of the viewport without one).
		return rect{0, 0, c.vp[0], c.vp[1]}
	case "fill-box":
		b, _ := bbox()
		return b
	}
	b, _ := r.strokeBBox(n, c)
	return b
}

// clipShapePath builds the clipping path of ref in the user space of the
// element, over the reference box rb. ok is false for an invalid shape. An
// empty path is valid and clips everything.
func (r *renderer) clipShapePath(ref clipRef, rb rect, st *style) (geom.Path, raster.Rule, bool, error) {
	rule := raster.NonZero
	w, h := rb.w(), rb.h()
	if ref.fn == "" {
		return rectPath(rb.x0, rb.y0, w, h, 0, 0), rule, true, nil
	}
	args, ok := clipFields(ref.args)
	if !ok {
		return geom.Path{}, rule, false, nil
	}
	switch ref.fn {
	case "inset", "rect", "xywh":
		box, ok := clipInsetBox(ref.fn, args, rb, st)
		if !ok {
			return geom.Path{}, rule, false, nil
		}
		return box, rule, true, nil
	case "circle", "ellipse":
		p, ok := clipRound(ref.fn, args, rb, st)
		return p, rule, ok, nil
	case "polygon":
		parts, ok := splitTopLevel(ref.args, isCommaByte)
		if !ok || len(parts) == 0 {
			return geom.Path{}, rule, false, nil
		}
		if low := asciiLower(strings.TrimSpace(parts[0])); low == "nonzero" || low == "evenodd" {
			if low == "evenodd" {
				rule = raster.EvenOdd
			}
			parts = parts[1:]
		}
		if len(parts) == 0 {
			return geom.Path{}, rule, false, nil
		}
		if err := r.countClipSegments(len(parts)); err != nil {
			return geom.Path{}, rule, false, err
		}
		var b geom.Builder
		for i, part := range parts {
			xy, ok := clipFields(part)
			if !ok || len(xy) != 2 {
				return geom.Path{}, rule, false, nil
			}
			x, ok1 := parseClipLP(xy[0], st)
			y, ok2 := parseClipLP(xy[1], st)
			if !ok1 || !ok2 {
				return geom.Path{}, rule, false, nil
			}
			px, py := rb.x0+x.at(w), rb.y0+y.at(h)
			if i == 0 {
				b.MoveTo(px, py)
			} else {
				b.LineTo(px, py)
			}
		}
		b.Close()
		return finishPath(&b), rule, true, nil
	case "shape":
		return r.clipShapeFunc(ref.args, rb, st)
	case "path":
		parts, ok := splitTopLevel(ref.args, isCommaByte)
		if !ok || len(parts) == 0 || len(parts) > 2 {
			return geom.Path{}, rule, false, nil
		}
		if len(parts) == 2 {
			switch asciiLower(parts[0]) {
			case "nonzero":
			case "evenodd":
				rule = raster.EvenOdd
			default:
				return geom.Path{}, rule, false, nil
			}
		}
		d := strings.TrimSpace(parts[len(parts)-1])
		if len(d) < 2 || (d[0] != '"' && d[0] != '\'') || d[len(d)-1] != d[0] {
			return geom.Path{}, rule, false, nil
		}
		p, segs := parsePathData(d[1 : len(d)-1])
		if err := r.countClipSegments(segs); err != nil {
			return geom.Path{}, rule, false, err
		}
		if p.Empty() {
			return geom.Path{}, rule, false, nil
		}
		// Coordinates are relative to the reference box's origin.
		return p.Transform(geom.Matrix(translate(rb.x0, rb.y0))), rule, true, nil
	}
	return geom.Path{}, rule, false, nil
}

// countClipSegments counts the points of a clip shape against the document's
// path segment limit, so that instancing a large shape cannot multiply it.
func (r *renderer) countClipSegments(n int) error {
	if v := r.budget.segments.Add(int64(n)); v > int64(r.lim.MaxPathSegments) {
		return errLimit("path segments", v, int64(r.lim.MaxPathSegments))
	}
	return nil
}

// clipInsetBox handles inset(), rect() and xywh(): a box with optional
// rounded corners (CSS Shapes 1 sections 3.1.1 to 3.1.3).
func clipInsetBox(fn string, args []string, rb rect, st *style) (geom.Path, bool) {
	w, h := rb.w(), rb.h()
	var vals []string
	var round []string
	for i, a := range args {
		if asciiLower(a) == "round" {
			round = args[i+1:]
			break
		}
		vals = append(vals, a)
	}
	if len(round) == 0 && len(vals) < len(args) {
		return geom.Path{}, false // round with no radii
	}
	var x0, y0, x1, y1 float64
	switch fn {
	case "inset":
		if len(vals) < 1 || len(vals) > 4 {
			return geom.Path{}, false
		}
		var lp [4]clipLP
		for i, v := range vals {
			p, ok := parseClipLP(v, st)
			if !ok {
				return geom.Path{}, false
			}
			lp[i] = p
		}
		t, rr, b, l := lp[0], lp[0], lp[0], lp[0]
		switch len(vals) {
		case 2:
			rr, l, b = lp[1], lp[1], lp[0]
		case 3:
			rr, l, b = lp[1], lp[1], lp[2]
		case 4:
			rr, b, l = lp[1], lp[2], lp[3]
		}
		x0, y0, x1, y1 = rb.x0+l.at(w), rb.y0+t.at(h), rb.x1-rr.at(w), rb.y1-b.at(h)
	case "rect":
		if len(vals) != 4 {
			return geom.Path{}, false
		}
		var v [4]float64
		for i, s := range vals {
			if asciiLower(s) == "auto" {
				// auto is the box's own edge: 0 for top and left, the full
				// size for right and bottom.
				v[i] = [4]float64{0, w, h, 0}[i]
				continue
			}
			p, ok := parseClipLP(s, st)
			if !ok {
				return geom.Path{}, false
			}
			if i%2 == 0 {
				v[i] = p.at(h)
			} else {
				v[i] = p.at(w)
			}
		}
		x0, y0, x1, y1 = rb.x0+v[3], rb.y0+v[0], rb.x0+v[1], rb.y0+v[2]
	case "xywh":
		if len(vals) != 4 {
			return geom.Path{}, false
		}
		var v [4]float64
		for i, s := range vals {
			p, ok := parseClipLP(s, st)
			if !ok {
				return geom.Path{}, false
			}
			if i%2 == 0 {
				v[i] = p.at(w)
			} else {
				v[i] = p.at(h)
			}
		}
		if v[2] < 0 || v[3] < 0 {
			return geom.Path{}, false
		}
		x0, y0, x1, y1 = rb.x0+v[0], rb.y0+v[1], rb.x0+v[0]+v[2], rb.y0+v[1]+v[3]
	}
	if !(x1 > x0) || !(y1 > y0) || math.IsNaN(x0+y0+x1+y1) {
		return geom.Path{}, true // an empty box clips everything
	}
	var rx, ry [4]float64
	if len(round) > 0 {
		var ok bool
		rx, ry, ok = clipCornerRadii(round, x1-x0, y1-y0, st)
		if !ok {
			return geom.Path{}, false
		}
	}
	return clipRoundedBox(x0, y0, x1, y1, rx, ry), true
}

// clipCornerRadii reads a <'border-radius'> value: up to four horizontal
// radii, optionally a slash and up to four vertical ones, in the order top
// left, top right, bottom right, bottom left. Percentages refer to the
// width and height of the box; radii that would overlap are scaled down
// together (CSS Backgrounds 3 section 5.5).
func clipCornerRadii(toks []string, w, h float64, st *style) (rx, ry [4]float64, ok bool) {
	var hs, vs []string
	slash := false
	for _, t := range toks {
		switch {
		case t == "/":
			if slash {
				return rx, ry, false
			}
			slash = true
		case slash:
			vs = append(vs, t)
		default:
			// A slash may be glued to a value: "10px/20px".
			if i := strings.IndexByte(t, '/'); i >= 0 && !strings.Contains(t, "(") {
				if slash {
					return rx, ry, false
				}
				slash = true
				if t[:i] != "" {
					hs = append(hs, t[:i])
				}
				if t[i+1:] != "" {
					vs = append(vs, t[i+1:])
				}
				continue
			}
			hs = append(hs, t)
		}
	}
	expand := func(list []string, ref float64) ([4]float64, bool) {
		var out [4]float64
		if len(list) < 1 || len(list) > 4 {
			return out, false
		}
		var v [4]float64
		for i, s := range list {
			p, ok := parseClipLP(s, st)
			if !ok {
				return out, false
			}
			if v[i] = p.at(ref); v[i] < 0 {
				return out, false // a negative radius is invalid
			}
		}
		switch len(list) {
		case 1:
			return [4]float64{v[0], v[0], v[0], v[0]}, true
		case 2:
			return [4]float64{v[0], v[1], v[0], v[1]}, true
		case 3:
			return [4]float64{v[0], v[1], v[2], v[1]}, true
		}
		return v, true
	}
	if rx, ok = expand(hs, w); !ok {
		return rx, ry, false
	}
	if slash {
		if ry, ok = expand(vs, h); !ok {
			return rx, ry, false
		}
	} else {
		ry, _ = expand(hs, h)
	}
	f := 1.0
	scale := func(sum, side float64) {
		if sum > side && sum > 0 {
			f = math.Min(f, side/sum)
		}
	}
	scale(rx[0]+rx[1], w)
	scale(rx[3]+rx[2], w)
	scale(ry[0]+ry[3], h)
	scale(ry[1]+ry[2], h)
	for i := range rx {
		rx[i] *= f
		ry[i] *= f
		if rx[i] == 0 || ry[i] == 0 {
			rx[i], ry[i] = 0, 0 // a corner with a zero radius is square
		}
	}
	return rx, ry, true
}

// clipRoundedBox is the box with elliptical corners rx, ry in the order top
// left, top right, bottom right, bottom left.
func clipRoundedBox(x0, y0, x1, y1 float64, rx, ry [4]float64) geom.Path {
	var b geom.Builder
	b.MoveTo(x0+rx[0], y0)
	b.LineTo(x1-rx[1], y0)
	if rx[1] > 0 && ry[1] > 0 {
		b.CubicTo(x1-rx[1]+rx[1]*kappa, y0, x1, y0+ry[1]-ry[1]*kappa, x1, y0+ry[1])
	}
	b.LineTo(x1, y1-ry[2])
	if rx[2] > 0 && ry[2] > 0 {
		b.CubicTo(x1, y1-ry[2]+ry[2]*kappa, x1-rx[2]+rx[2]*kappa, y1, x1-rx[2], y1)
	}
	b.LineTo(x0+rx[3], y1)
	if rx[3] > 0 && ry[3] > 0 {
		b.CubicTo(x0+rx[3]-rx[3]*kappa, y1, x0, y1-ry[3]+ry[3]*kappa, x0, y1-ry[3])
	}
	b.LineTo(x0, y0+ry[0])
	if rx[0] > 0 && ry[0] > 0 {
		b.CubicTo(x0, y0+ry[0]-ry[0]*kappa, x0+rx[0]-rx[0]*kappa, y0, x0+rx[0], y0)
	}
	b.Close()
	return finishPath(&b)
}

// clipRound handles circle() and ellipse(): "[radius(es)]? [at position]?".
func clipRound(fn string, args []string, rb rect, st *style) (geom.Path, bool) {
	w, h := rb.w(), rb.h()
	var radii, pos []string
	for i, a := range args {
		if asciiLower(a) == "at" {
			radii, pos = args[:i], args[i+1:]
			if len(pos) == 0 {
				return geom.Path{}, false
			}
			break
		}
		if i == len(args)-1 {
			radii = args
		}
	}
	cx, cy, ok := clipPosition(pos, rb, st)
	if !ok {
		return geom.Path{}, false
	}
	// Distances to the box's sides, for closest-side and farthest-side.
	dx0, dx1 := math.Abs(cx-rb.x0), math.Abs(cx-rb.x1)
	dy0, dy1 := math.Abs(cy-rb.y0), math.Abs(cy-rb.y1)
	radius := func(tok string, side0, side1, ref float64) (float64, bool) {
		switch asciiLower(tok) {
		case "closest-side":
			return math.Min(side0, side1), true
		case "farthest-side":
			return math.Max(side0, side1), true
		}
		p, ok := parseClipLP(tok, st)
		if !ok {
			return 0, false
		}
		v := p.at(ref)
		return v, v >= 0
	}
	var rx, ry float64
	switch fn {
	case "circle":
		if len(radii) > 1 {
			return geom.Path{}, false
		}
		// Percentages refer to sqrt((w^2 + h^2) / 2) (CSS Shapes 1 section 3.1.4).
		ref := math.Sqrt((w*w + h*h) / 2)
		s0, s1 := math.Min(dx0, dx1), math.Min(dy0, dy1)
		f0, f1 := math.Max(dx0, dx1), math.Max(dy0, dy1)
		tok := "closest-side"
		if len(radii) == 1 {
			tok = radii[0]
		}
		var ok bool
		switch asciiLower(tok) {
		case "closest-side":
			rx = math.Min(s0, s1)
		case "farthest-side":
			rx = math.Max(f0, f1)
		default:
			rx, ok = radius(tok, 0, 0, ref)
			if !ok {
				return geom.Path{}, false
			}
		}
		ry = rx
	case "ellipse":
		switch len(radii) {
		case 0:
			rx, ry = math.Min(dx0, dx1), math.Min(dy0, dy1)
		case 2:
			var ok1, ok2 bool
			rx, ok1 = radius(radii[0], math.Min(dx0, dx1), math.Max(dx0, dx1), w)
			ry, ok2 = radius(radii[1], math.Min(dy0, dy1), math.Max(dy0, dy1), h)
			if !ok1 || !ok2 {
				return geom.Path{}, false
			}
			if asciiLower(radii[0]) == "farthest-side" {
				rx = math.Max(dx0, dx1)
			}
			if asciiLower(radii[1]) == "farthest-side" {
				ry = math.Max(dy0, dy1)
			}
		default:
			return geom.Path{}, false
		}
	}
	if !(rx > 0) || !(ry > 0) || math.IsInf(rx+ry, 0) {
		return geom.Path{}, true
	}
	return ellipsePath(cx, cy, rx, ry), true
}

// clipPosition reads a <position> (CSS Values 4 section 9.3) in the
// reference box; no tokens is the centre.
func clipPosition(toks []string, rb rect, st *style) (x, y float64, ok bool) {
	w, h := rb.w(), rb.h()
	x, y = rb.x0+w/2, rb.y0+h/2
	isKW := func(s string) bool {
		switch asciiLower(s) {
		case "left", "right", "top", "bottom", "center":
			return true
		}
		return false
	}
	// at resolves one axis from a keyword and an optional offset.
	setX := func(kw string, off clipLP, has bool) {
		switch asciiLower(kw) {
		case "left":
			x = rb.x0 + off.at(w)
		case "right":
			x = rb.x1 - off.at(w)
		default:
			x = rb.x0 + w/2
		}
	}
	setY := func(kw string, off clipLP, has bool) {
		switch asciiLower(kw) {
		case "top":
			y = rb.y0 + off.at(h)
		case "bottom":
			y = rb.y1 - off.at(h)
		default:
			y = rb.y0 + h/2
		}
	}
	switch len(toks) {
	case 0:
		return x, y, true
	case 1:
		t := toks[0]
		if isKW(t) {
			switch asciiLower(t) {
			case "left", "right":
				setX(t, clipLP{}, false)
			case "top", "bottom":
				setY(t, clipLP{}, false)
			}
			return x, y, true
		}
		p, ok := parseClipLP(t, st)
		if !ok {
			return 0, 0, false
		}
		x = rb.x0 + p.at(w)
		return x, y, true
	case 2:
		a, b := toks[0], toks[1]
		la, lb := asciiLower(a), asciiLower(b)
		if isKW(a) && isKW(b) {
			if la == "top" || la == "bottom" || lb == "left" || lb == "right" {
				a, b, la, lb = b, a, lb, la
			}
			if la == "top" || la == "bottom" || lb == "left" || lb == "right" {
				return 0, 0, false
			}
			setX(a, clipLP{}, false)
			setY(b, clipLP{}, false)
			return x, y, true
		}
		if isKW(a) {
			if la == "top" || la == "bottom" {
				return 0, 0, false
			}
			setX(a, clipLP{}, false)
		} else {
			p, ok := parseClipLP(a, st)
			if !ok {
				return 0, 0, false
			}
			x = rb.x0 + p.at(w)
		}
		if isKW(b) {
			if lb == "left" || lb == "right" {
				return 0, 0, false
			}
			setY(b, clipLP{}, false)
		} else {
			p, ok := parseClipLP(b, st)
			if !ok {
				return 0, 0, false
			}
			y = rb.y0 + p.at(h)
		}
		return x, y, true
	case 3, 4:
		type group struct {
			kw  string
			off clipLP
			has bool
		}
		var gs []group
		for i := 0; i < len(toks); i++ {
			if !isKW(toks[i]) {
				return 0, 0, false
			}
			g := group{kw: asciiLower(toks[i])}
			if i+1 < len(toks) && !isKW(toks[i+1]) {
				if g.kw == "center" {
					return 0, 0, false
				}
				p, ok := parseClipLP(toks[i+1], st)
				if !ok {
					return 0, 0, false
				}
				g.off, g.has = p, true
				i++
			}
			gs = append(gs, g)
		}
		if len(gs) != 2 || len(toks) != 2+boolInt(gs[0].has)+boolInt(gs[1].has) {
			return 0, 0, false
		}
		xset, yset := false, false
		for _, g := range gs {
			switch g.kw {
			case "left", "right":
				if xset {
					return 0, 0, false
				}
				setX(g.kw, g.off, g.has)
				xset = true
			case "top", "bottom":
				if yset {
					return 0, 0, false
				}
				setY(g.kw, g.off, g.has)
				yset = true
			}
		}
		// center fills the axis that is left.
		return x, y, true
	}
	return 0, 0, false
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// shapeClipMask is the coverage of a basic-shape or box clip-path over lr in
// device space. apply is false when the value is invalid, which clips
// nothing.
func (r *renderer) shapeClipMask(ref clipRef, n *node, c *rctx, bbox func() (rect, bool), lr image.Rectangle) (mask []float32, apply bool, err error) {
	rb := r.clipReferenceBox(ref.box, n, c, bbox)
	p, rule, ok, err := r.clipShapePath(ref, rb, c.st)
	if err != nil || !ok {
		return nil, false, err
	}
	fl, ferr := p.Transform(geom.Matrix(c.ctm)).Flatten(flatTol, nil)
	if ferr != nil {
		return make([]float32, lr.Dx()*lr.Dy()), true, nil
	}
	return coverage(lr, &fl, rule, true), true, nil
}

// ---- The stroke bounding box ----

// strokeBBox is the bounding box of n including the area its strokes paint,
// in n's own user space (CSS Masking 1 stroke-box; SVG 2 section 8.7). Dashes
// are not taken into account, as the stroke bounding box need not be tight.
func (r *renderer) strokeBBox(n *node, c *rctx) (rect, bool) {
	prev := r.bboxStroke
	r.bboxStroke = true
	defer func() { r.bboxStroke = prev }()
	return r.nodeBBox(n, c)
}

// strokeOutlineOf is the outline of the stroke of path under st, in the
// path's own coordinates, without dashes (so it can only be larger than the
// painted stroke).
func (r *renderer) strokeOutlineOf(path geom.Path, st *style, vp [2]float64) (geom.Path, bool) {
	if st.stroke.kind == paintNone {
		return geom.Path{}, false
	}
	w := lengthPx(st.strokeWidth, 'd', vp)
	if !(w > 0) || st.miter < 1 {
		return geom.Path{}, false
	}
	fl, err := path.Flatten(r.strokeCentreTol(), nil)
	if err != nil {
		return geom.Path{}, false
	}
	o, err := geom.Stroke(&fl, geom.Style{Width: w, Join: st.join, Cap: st.cap, MiterLimit: st.miter})
	if err != nil {
		return geom.Path{}, false
	}
	return o, true
}
