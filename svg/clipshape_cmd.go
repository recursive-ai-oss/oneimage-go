package svg

import (
	"math"

	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
)

// The shape() function of CSS Shapes 1 section 3.1.1: path commands written
// with CSS values instead of a path string,
//
//	shape([<fill-rule>] from <position>, <command>#)
//
// where a command is move, line, hline, vline, curve, smooth, arc or close.
// Lengths and percentages resolve against the reference box like the other
// basic shapes.

// clipShapeFunc builds the path of a shape() value. ok is false for a value
// that is not valid, which clips nothing.
func (r *renderer) clipShapeFunc(args string, rb rect, st *style) (p geom.Path, rule raster.Rule, ok bool, err error) {
	rule = raster.NonZero
	parts, good := splitTopLevel(args, isCommaByte)
	if !good || len(parts) < 2 {
		return geom.Path{}, rule, false, nil
	}
	if err := r.countClipSegments(len(parts)); err != nil {
		return geom.Path{}, rule, false, err
	}
	head, good := clipFields(parts[0])
	if !good || len(head) == 0 {
		return geom.Path{}, rule, false, nil
	}
	switch asciiLower(head[0]) {
	case "nonzero":
		head = head[1:]
	case "evenodd":
		rule = raster.EvenOdd
		head = head[1:]
	}
	if len(head) < 2 || asciiLower(head[0]) != "from" {
		return geom.Path{}, rule, false, nil
	}
	sx, sy, good := clipPosition(head[1:], rb, st)
	if !good {
		return geom.Path{}, rule, false, nil
	}
	sc := &shapeCmds{rb: rb, st: st, w: rb.w(), h: rb.h()}
	sc.b.MoveTo(sx, sy)
	for _, part := range parts[1:] {
		toks, good := slashFields(part)
		if !good || len(toks) == 0 || !sc.command(toks) {
			return geom.Path{}, rule, false, nil
		}
	}
	return finishPath(&sc.b), rule, true, nil
}

// slashFields splits at whitespace like clipFields and also makes a "/"
// outside parentheses a token of its own, as in "with 1px 2px / 3px 4px".
func slashFields(s string) ([]string, bool) {
	out := make([]byte, 0, len(s)+8)
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '(':
			depth++
			out = append(out, c)
		case c == ')':
			depth--
			out = append(out, c)
		case c == '/' && depth == 0:
			out = append(out, ' ', '/', ' ')
		default:
			out = append(out, c)
		}
	}
	return clipFields(string(out))
}

// shapeCmds accumulates the path of a shape() and the state the smooth
// command needs: the last control point of the previous curve.
type shapeCmds struct {
	b    geom.Builder
	rb   rect
	st   *style
	w, h float64

	prevKind byte // 'c' cubic, 'q' quadratic, 0 anything else
	px, py   float64
}

func (s *shapeCmds) command(toks []string) bool {
	name := asciiLower(toks[0])
	args := toks[1:]
	prev := s.prevKind
	s.prevKind = 0
	cx, cy := s.b.CurrentPoint()
	switch name {
	case "close":
		if len(args) != 0 {
			return false
		}
		s.b.Close()
		return true
	case "move", "line":
		x, y, n, ok := s.endPoint(args, cx, cy)
		if !ok || n != len(args) {
			return false
		}
		if name == "move" {
			s.b.MoveTo(x, y)
		} else {
			s.b.LineTo(x, y)
		}
		return true
	case "hline", "vline":
		if len(args) != 2 {
			return false
		}
		v, ok := s.axis(name == "hline", args[0], args[1])
		if !ok {
			return false
		}
		by := asciiLower(args[0]) == "by"
		switch {
		case name == "hline" && by:
			s.b.LineTo(cx+v, cy)
		case name == "hline":
			s.b.LineTo(v, cy)
		case by:
			s.b.LineTo(cx, cy+v)
		default:
			s.b.LineTo(cx, v)
		}
		return true
	case "curve", "smooth":
		return s.curve(name == "smooth", args, prev, cx, cy)
	case "arc":
		return s.arc(args, cx, cy)
	}
	return false
}

// endPoint reads "to <position>" or "by <coordinate-pair>" from the front of
// args and returns the point and how many tokens it used. A position may be
// one to four tokens, so a to-point takes every token up to a word that
// starts the next part of the command.
func (s *shapeCmds) endPoint(args []string, cx, cy float64) (x, y float64, used int, ok bool) {
	if len(args) < 2 {
		return 0, 0, 0, false
	}
	end := len(args)
	for i := 1; i < len(args); i++ {
		switch asciiLower(args[i]) {
		case "with", "of", "cw", "ccw", "large", "small", "rotate":
			end = i
		}
		if end != len(args) {
			break
		}
	}
	switch asciiLower(args[0]) {
	case "to":
		if end == 1 {
			return 0, 0, 0, false
		}
		x, y, ok = clipPosition(args[1:end], s.rb, s.st)
		return x, y, end, ok
	case "by":
		if end != 3 {
			return 0, 0, 0, false
		}
		dx, ok1 := parseClipLP(args[1], s.st)
		dy, ok2 := parseClipLP(args[2], s.st)
		if !ok1 || !ok2 {
			return 0, 0, 0, false
		}
		return cx + dx.at(s.w), cy + dy.at(s.h), 3, true
	}
	return 0, 0, 0, false
}

// axis reads the argument of hline or vline: for to, a coordinate in the
// reference box (a length-percentage from its origin, or a keyword); for by,
// the offset.
func (s *shapeCmds) axis(horizontal bool, mode, v string) (float64, bool) {
	low := asciiLower(v)
	ref, org := s.h, s.rb.y0
	if horizontal {
		ref, org = s.w, s.rb.x0
	}
	switch asciiLower(mode) {
	case "by":
		p, ok := parseClipLP(v, s.st)
		return p.at(ref), ok
	case "to":
		if horizontal {
			switch low {
			case "left", "x-start":
				return org, true
			case "center":
				return org + ref/2, true
			case "right", "x-end":
				return org + ref, true
			}
		} else {
			switch low {
			case "top", "y-start":
				return org, true
			case "center":
				return org + ref/2, true
			case "bottom", "y-end":
				return org + ref, true
			}
		}
		p, ok := parseClipLP(v, s.st)
		return org + p.at(ref), ok
	}
	return 0, false
}

// controlPoint reads one control point: a position, or a coordinate pair
// optionally followed by from start, end or origin. Under to a pair without
// from is a position from the box's origin; under by it is relative to the
// command's start point. startX/Y and endX/Y are the command's end points.
func (s *shapeCmds) controlPoint(toks []string, byMode bool, startX, startY, endX, endY float64) (x, y float64, ok bool) {
	from := ""
	if n := len(toks); n >= 2 && asciiLower(toks[n-2]) == "from" {
		from = asciiLower(toks[n-1])
		toks = toks[:n-2]
		switch from {
		case "start", "end", "origin":
		default:
			return 0, 0, false
		}
	}
	if from == "" && !byMode {
		if len(toks) == 0 {
			return 0, 0, false
		}
		return clipPosition(toks, s.rb, s.st)
	}
	if len(toks) != 2 {
		return 0, 0, false
	}
	dx, ok1 := parseClipLP(toks[0], s.st)
	dy, ok2 := parseClipLP(toks[1], s.st)
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	bx, by := startX, startY
	switch from {
	case "end":
		bx, by = endX, endY
	case "origin":
		bx, by = s.rb.x0, s.rb.y0
	}
	return bx + dx.at(s.w), by + dy.at(s.h), true
}

// curve handles curve and smooth: a quadratic or cubic Bezier whose control
// points follow "with", the first of a smooth one being implied.
func (s *shapeCmds) curve(smooth bool, args []string, prev byte, cx, cy float64) bool {
	byMode := len(args) > 0 && asciiLower(args[0]) == "by"
	x, y, used, ok := s.endPoint(args, cx, cy)
	if !ok {
		return false
	}
	rest := args[used:]
	var cps [][]string
	if len(rest) > 0 {
		if asciiLower(rest[0]) != "with" {
			return false
		}
		cur := []string{}
		for _, t := range rest[1:] {
			if t == "/" {
				cps = append(cps, cur)
				cur = []string{}
				continue
			}
			cur = append(cur, t)
		}
		cps = append(cps, cur)
	}
	// curve takes one or two control points; smooth takes none or one.
	lo, hi := 1, 2
	if smooth {
		lo, hi = 0, 1
	}
	if len(cps) < lo || len(cps) > hi {
		return false
	}
	var pts [2][2]float64
	for i, c := range cps {
		px, py, ok := s.controlPoint(c, byMode, cx, cy, x, y)
		if !ok {
			return false
		}
		pts[i] = [2]float64{px, py}
	}
	switch {
	case !smooth && len(cps) == 1:
		s.b.QuadTo(pts[0][0], pts[0][1], x, y)
		s.prevKind, s.px, s.py = 'q', pts[0][0], pts[0][1]
	case !smooth:
		s.b.CubicTo(pts[0][0], pts[0][1], pts[1][0], pts[1][1], x, y)
		s.prevKind, s.px, s.py = 'c', pts[1][0], pts[1][1]
	case len(cps) == 0:
		// A smooth quadratic reflects the previous quadratic's control
		// point about the start, or uses the start itself.
		qx, qy := cx, cy
		if prev == 'q' {
			qx, qy = 2*cx-s.px, 2*cy-s.py
		}
		s.b.QuadTo(qx, qy, x, y)
		s.prevKind, s.px, s.py = 'q', qx, qy
	default:
		// A smooth cubic reflects the previous cubic's second control
		// point, or uses the start.
		qx, qy := cx, cy
		if prev == 'c' {
			qx, qy = 2*cx-s.px, 2*cy-s.py
		}
		s.b.CubicTo(qx, qy, pts[0][0], pts[0][1], x, y)
		s.prevKind, s.px, s.py = 'c', pts[0][0], pts[0][1]
	}
	return true
}

// arc handles arc: an elliptical arc to the end point with the radii after
// "of", a sweep (ccw by default), a size (small by default) and a rotation.
func (s *shapeCmds) arc(args []string, cx, cy float64) bool {
	x, y, used, ok := s.endPoint(args, cx, cy)
	if !ok {
		return false
	}
	rest := args[used:]
	var rx, ry float64
	haveOf, haveSweep, haveSize, haveRot := false, false, false, false
	cw, large := false, false
	rot := 0.0
	isKW := func(t string) bool {
		switch asciiLower(t) {
		case "of", "cw", "ccw", "large", "small", "rotate":
			return true
		}
		return false
	}
	for i := 0; i < len(rest); i++ {
		switch asciiLower(rest[i]) {
		case "of":
			if haveOf {
				return false
			}
			haveOf = true
			var lps []clipLP
			for i+1 < len(rest) && !isKW(rest[i+1]) && len(lps) < 2 {
				p, ok := parseClipLP(rest[i+1], s.st)
				if !ok {
					return false
				}
				lps = append(lps, p)
				i++
			}
			switch len(lps) {
			case 1:
				// One value is both radii; a percentage refers to the
				// direction-agnostic size, as for circle().
				ref := math.Sqrt((s.w*s.w + s.h*s.h) / 2)
				rx = lps[0].at(ref)
				ry = rx
			case 2:
				rx, ry = lps[0].at(s.w), lps[1].at(s.h)
			default:
				return false
			}
		case "cw", "ccw":
			if haveSweep {
				return false
			}
			haveSweep, cw = true, asciiLower(rest[i]) == "cw"
		case "large", "small":
			if haveSize {
				return false
			}
			haveSize, large = true, asciiLower(rest[i]) == "large"
		case "rotate":
			if haveRot || i+1 >= len(rest) {
				return false
			}
			a, ok := parseCSSAngle(rest[i+1])
			if !ok {
				return false
			}
			haveRot, rot = true, a*180/math.Pi
			i++
		default:
			return false
		}
	}
	if !haveOf {
		return false
	}
	// SVG's error handling for radii (implementation notes F.6.2) is the
	// builder's: a zero radius is a line and radii too small are scaled up.
	s.b.ArcTo(math.Abs(rx), math.Abs(ry), rot, large, cw, x, y)
	return true
}
