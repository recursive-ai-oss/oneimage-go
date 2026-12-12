package geom

import (
	"errors"
	"math"
	"slices"
)

// Join is the shape of a stroke's corner.
type Join uint8

// Joins. Miter falls back to Bevel past the miter limit (SVG 1.1 11.4.4).
// Square is the library's own join: the corner is cut flat at half the stroke
// width from the vertex, between a bevel and a miter.
const (
	JoinMiter Join = iota
	JoinRound
	JoinBevel
	JoinSquare
	// JoinMiterClip is SVG 2's miter-clip: a miter past the limit is cut by a
	// line square to the bisector at half the miter limit times the width
	// from the vertex, instead of falling back to a bevel (SVG 2 section 13.5).
	JoinMiterClip
)

// Cap is the shape of a stroke's open ends.
type Cap uint8

// Caps (SVG 1.1 11.4.3).
const (
	CapButt Cap = iota
	CapRound
	CapSquare
)

// Style describes a stroke.
type Style struct {
	Width      float64
	Join       Join
	Cap        Cap
	MiterLimit float64
	Dash       []float64
	DashOffset float64
	// Cull, when set (x0, y0, x1, y1 in the stroked path's own space), says
	// that only the part of the stroke inside the box is wanted: dashes along
	// stretches of the path that stay farther from the box than the stroke
	// can reach are not generated. What lies inside the box is unchanged.
	Cull *[4]float64
}

// Limits of the stroker.
const (
	MaxStrokeWidth  = 1 << 24
	MaxDashEntries  = 1 << 16
	MaxDashes       = 1 << 22
	MaxOutlineVerbs = 1 << 23
)

// Errors of the stroker.
var (
	ErrBadStyle = errors.New("geom: invalid stroke style")
)

// Validate checks a style.
func (s Style) Validate() error {
	if !(s.Width >= 0 && s.Width <= MaxStrokeWidth) || !(s.MiterLimit >= 1) || math.IsInf(s.MiterLimit, 0) {
		return ErrBadStyle
	}
	if s.Join > JoinMiterClip || s.Cap > CapSquare {
		return ErrBadStyle
	}
	if len(s.Dash) > MaxDashEntries || math.IsNaN(s.DashOffset) || math.IsInf(s.DashOffset, 0) {
		return ErrBadStyle
	}
	sum := 0.0
	for _, d := range s.Dash {
		if !(d >= 0) || math.IsInf(d, 0) {
			return ErrBadStyle
		}
		sum += d
	}
	if len(s.Dash) > 0 && !(sum > 0) {
		return ErrBadStyle
	}
	return nil
}

type v2 struct{ x, y float64 }

func (a v2) sub(b v2) v2      { return v2{a.x - b.x, a.y - b.y} }
func (a v2) add(b v2) v2      { return v2{a.x + b.x, a.y + b.y} }
func (a v2) mul(s float64) v2 { return v2{a.x * s, a.y * s} }
func (a v2) dot(b v2) float64 { return a.x*b.x + a.y*b.y }
func (a v2) cross(b v2) float64 {
	return a.x*b.y - a.y*b.x
}
func (a v2) isZero() bool { return a.x == 0 && a.y == 0 }
func (a v2) norm() v2 {
	l := math.Hypot(a.x, a.y)
	return v2{a.x / l, a.y / l}
}

// polyline is one figure to stroke.
type polyline struct {
	pts    []v2
	closed bool
	// tin and tout, when not nil, hold the exact direction of the path
	// arriving at and leaving each point (zero where the chord is exact).
	tin, tout []v2
	// dir is the direction of a dot (a dash of zero length), used to orient
	// a square cap.
	dir v2
}

// Stroke returns the outline of the stroke of the flattened figures: closed
// contours that, filled non-zero, cover exactly the stroke. There is one
// contour per open figure or dash and two per closed figure. Width 0 gives an
// empty path.
func Stroke(fl *Flat, st Style) (Path, error) { return StrokeInto(nil, fl, st) }

// StrokeInto is Stroke building the outline in the storage of *buf (when buf
// is not nil), which is left holding the result's storage for the next call:
// the outline is valid until then.
func StrokeInto(buf *Path, fl *Flat, st Style) (Path, error) {
	if err := st.Validate(); err != nil {
		return Path{}, err
	}
	if st.Width == 0 {
		return Path{}, nil
	}
	var lines []polyline
	ti := 0 // cursor into fl.Tans
	for _, f := range fl.Figs {
		pts := fl.Points(f)
		var ps, tin, tout []v2
		for ti < len(fl.Tans) && fl.Tans[ti].Idx < f.Start {
			ti++
		}
		tj := ti
		for i := 0; i+1 < len(pts); i += 2 {
			p := v2{pts[i], pts[i+1]}
			var ti2, to2 v2
			if tj < len(fl.Tans) && fl.Tans[tj].Idx == f.Start+i/2 {
				ti2, to2 = v2{fl.Tans[tj].In[0], fl.Tans[tj].In[1]}, v2{fl.Tans[tj].Out[0], fl.Tans[tj].Out[1]}
				tj++
			}
			if n := len(ps); n > 0 && ps[n-1] == p {
				// repeated points are ignored; the tangents of both count
				if !ti2.isZero() && tin[n-1].isZero() {
					tin[n-1] = ti2
				}
				if !to2.isZero() {
					tout[n-1] = to2
				}
				continue
			}
			ps = append(ps, p)
			if len(fl.Tans) > 0 {
				tin, tout = append(tin, ti2), append(tout, to2)
			}
		}
		closed := f.Closed
		if closed && len(ps) > 1 && ps[0] == ps[len(ps)-1] {
			ps = ps[:len(ps)-1]
			if tin != nil {
				if !tin[len(ps)].isZero() {
					tin[0] = tin[len(ps)]
				}
				tin, tout = tin[:len(ps)], tout[:len(ps)]
			}
		}
		if len(ps) == 1 {
			// M p L p Z is a dot for round and square caps; anything else
			// with one distinct point draws nothing
			if f.Closed && f.End-f.Start >= 2 && st.Cap != CapButt {
				lines = append(lines, polyline{pts: ps, dir: v2{1, 0}})
			}
			continue
		}
		if len(ps) < 2 {
			continue
		}
		if closed && len(ps) == 2 {
			// a closed two-point figure is a line there and back
			closed = false
			ps = []v2{ps[0], ps[1]}
			tin, tout = nil, nil
		}
		if len(st.Dash) > 0 {
			var err error
			lines, err = dashPolyline(lines, polyline{pts: ps, closed: closed, tin: tin, tout: tout}, st)
			if err != nil {
				return Path{}, err
			}
			continue
		}
		lines = append(lines, polyline{pts: ps, closed: closed, tin: tin, tout: tout})
	}
	var b Builder
	// A vertex gives about two outline points a side (one for a miter, two for
	// a bevel); sizing for that up front avoids the doubling copies that
	// appending a million-point outline would make.
	n := 0
	for _, ln := range lines {
		n += len(ln.pts)
	}
	if buf != nil {
		b.p.Pts, b.p.Verbs = buf.Pts[:0], buf.Verbs[:0]
	}
	b.p.Pts = slices.Grow(b.p.Pts, min(8*n+16, 2*MaxOutlineVerbs))
	b.p.Verbs = slices.Grow(b.p.Verbs, min(4*n+8, MaxOutlineVerbs))
	s := stroker{b: &b, st: st, h: st.Width / 2}
	for _, ln := range lines {
		if len(b.p.Verbs) > MaxOutlineVerbs {
			return Path{}, ErrTooLarge
		}
		s.strokeLine(ln)
	}
	p, err := b.take()
	if buf != nil {
		buf.Pts, buf.Verbs = b.p.Pts, b.p.Verbs
	}
	return p, err
}

type stroker struct {
	b  *Builder
	st Style
	h  float64
}

func (s *stroker) strokeLine(ln polyline) {
	if len(ln.pts) == 1 {
		s.dot(ln.pts[0], ln.dir)
		return
	}
	if ln.closed {
		s.loop(ln.pts, ln.tin, ln.tout)
		rpts, rin, rout := reversed(ln.pts, ln.tin, ln.tout)
		s.loop(rpts, rin, rout)
		return
	}
	// left side forward, end cap, left side of the reversed line (the right
	// side of the original, backwards), start cap
	pts := ln.pts
	rpts, rin, rout := reversed(pts, ln.tin, ln.tout)
	n := len(pts)
	d0 := dirOut(pts, ln.tout, 0)
	start := pts[0].add(normal(d0).mul(s.h))
	s.b.MoveTo(start.x, start.y)
	s.side(pts, ln.tin, ln.tout)
	dl := dirIn(pts, ln.tin, n-1)
	s.cap(pts[n-1], dl)
	s.side(rpts, rin, rout)
	s.cap(pts[0], d0.mul(-1))
	s.b.Close()
}

// reversed returns the points of a figure walked backwards, with the
// tangents turned around to match.
func reversed(pts, tin, tout []v2) (rp, rin, rout []v2) {
	n := len(pts)
	rp = make([]v2, n)
	for i, p := range pts {
		rp[n-1-i] = p
	}
	if tin != nil {
		rin, rout = make([]v2, n), make([]v2, n)
		for i := range pts {
			rin[n-1-i] = tout[i].mul(-1)
			rout[n-1-i] = tin[i].mul(-1)
		}
	}
	return
}

// dirIn is the direction of the figure arriving at point i: the exact
// tangent where known, else the chord from the previous point (wrapping on a
// closed figure).
func dirIn(pts, tin []v2, i int) v2 {
	if tin != nil && !tin[i].isZero() {
		return tin[i]
	}
	j := i - 1
	if j < 0 {
		j += len(pts)
	}
	return pts[i].sub(pts[j]).norm()
}

// joinDirs returns the directions of the figure arriving at and leaving the
// vertex i for a join. They are the exact tangents of curves, except where
// those turn by less than a degree: such a vertex is a smooth junction of
// curves, and its flattened chords describe it as well as the tangents do
// while keeping the offset edges of neighbouring chords continuous.
func joinDirs(pts, tin, tout []v2, i int) (d0, d1 v2) {
	d0, d1 = dirIn(pts, tin, i), dirOut(pts, tout, i)
	if tin != nil && d0.dot(d1) > smoothJoinCos {
		d0, d1 = dirIn(pts, nil, i), dirOut(pts, nil, i)
	}
	return d0, d1
}

// smoothJoinCos is the cosine of the turn below which a join between curves
// counts as smooth.
var smoothJoinCos = math.Cos(math.Pi / 180)

// dirOut is the direction of the figure leaving point i.
func dirOut(pts, tout []v2, i int) v2 {
	if tout != nil && !tout[i].isZero() {
		return tout[i]
	}
	return pts[(i+1)%len(pts)].sub(pts[i]).norm()
}

// normal rotates d by +90 degrees.
func normal(d v2) v2 { return v2{-d.y, d.x} }

// dot draws a figure of one point: a disc (round cap) or a square along dir.
func (s *stroker) dot(p, dir v2) {
	h := s.h
	if s.st.Cap == CapRound {
		s.b.MoveTo(p.x+h, p.y)
		s.arc(p, h, 0, 2*math.Pi)
		s.b.Close()
		return
	}
	n := normal(dir)
	a := p.add(dir.mul(h)).add(n.mul(h))
	b := p.add(dir.mul(h)).sub(n.mul(h))
	c := p.sub(dir.mul(h)).sub(n.mul(h))
	d := p.sub(dir.mul(h)).add(n.mul(h))
	s.b.MoveTo(a.x, a.y)
	s.b.LineTo(b.x, b.y)
	s.b.LineTo(c.x, c.y)
	s.b.LineTo(d.x, d.y)
	s.b.Close()
}

// loop emits the left offset of a closed polyline as one closed contour.
func (s *stroker) loop(pts, tin, tout []v2) {
	n := len(pts)
	// start where the offset of the last segment ends, at the first vertex
	dl, d1 := joinDirs(pts, tin, tout, 0)
	first := pts[0].add(normal(dl).mul(s.h))
	from := 0
	if m, ok := s.innerMeet(pts[n-1], pts[0], pts[1%n], dl, d1); ok {
		// The first join is a single point: the contour starts there.
		s.b.MoveTo(m.x, m.y)
		from = 1
	} else {
		s.b.MoveTo(first.x, first.y)
	}
	for i := from; i < n; i++ {
		prev := pts[(i+n-1)%n]
		next := pts[(i+1)%n]
		d0, d1 := joinDirs(pts, tin, tout, i)
		s.joinAt(prev, pts[i], next, d0, d1)
	}
	s.b.Close()
}

// side emits the left offset of an open polyline: the start point must
// already be the current point. It ends at the offset of the last point.
func (s *stroker) side(pts, tin, tout []v2) {
	n := len(pts)
	for i := 1; i < n-1; i++ {
		d0, d1 := joinDirs(pts, tin, tout, i)
		s.joinAt(pts[i-1], pts[i], pts[i+1], d0, d1)
	}
	d := dirIn(pts, tin, n-1)
	e := pts[n-1].add(normal(d).mul(s.h))
	s.b.LineTo(e.x, e.y)
}

// innerMeet returns the point where the left offsets of the segments prev-p
// and p-next meet when the left side is the inside of the turn at p, and the
// offsets meet within half of each segment. There the two offsets simply end
// at that point, which leaves the outline free of the loop that the detour
// through the vertex makes (and so lets the caller skip merging overlaps); the
// halves keep neighbouring joins from reaching each other.
func (s *stroker) innerMeet(prev, p, next, d0, d1 v2) (v2, bool) {
	cr, dt := d0.cross(d1), d0.dot(d1)
	if !(cr > 0) || dt <= -0.999 {
		return v2{}, false
	}
	h := s.h
	reach := h * cr / (1 + dt)
	if reach > 0.5*math.Min(math.Hypot(p.x-prev.x, p.y-prev.y), math.Hypot(next.x-p.x, next.y-p.y)) {
		return v2{}, false
	}
	return p.add(normal(d0).add(normal(d1)).mul(h / (1 + dt))), true
}

// joinAt emits the left offset around vertex p between the segments prev-p
// and p-next, arriving from the end offset of the first and leaving at the
// start offset of the second.
//
// d0 and d1 are the directions of the path arriving at and leaving p: the
// exact tangents of curves, not their flattened chords (SVG 2 section 13.5).
func (s *stroker) joinAt(prev, p, next, d0, d1 v2) {
	h := s.h
	n0, n1 := normal(d0), normal(d1)
	a := p.add(n0.mul(h))
	bq := p.add(n1.mul(h))
	cr := d0.cross(d1)
	dt := d0.dot(d1)
	if cr == 0 && dt > 0 {
		s.b.LineTo(a.x, a.y)
		return
	}
	if cr > 0 {
		if m, ok := s.innerMeet(prev, p, next, d0, d1); ok {
			s.b.LineTo(m.x, m.y)
			return
		}
		// the left side is the inside of the turn: pass through the vertex so
		// no gap opens however wide the pen is
		s.b.LineTo(a.x, a.y)
		s.b.LineTo(p.x, p.y)
		s.b.LineTo(bq.x, bq.y)
		return
	}
	s.b.LineTo(a.x, a.y)
	switch s.st.Join {
	case JoinRound:
		sweep := math.Atan2(n0.cross(n1), n0.dot(n1))
		if cr == 0 {
			sweep = -math.Pi
		}
		s.arc(p, h, math.Atan2(n0.y, n0.x), sweep)
	case JoinMiter, JoinMiterClip:
		cosA := n0.dot(n1)
		half := math.Sqrt(math.Max(0, (1+cosA)/2)) // cos(alpha/2)
		if half > 1e-12 && 1/half <= s.st.MiterLimit {
			m := p.add(n0.add(n1).mul(h / (1 + cosA)))
			s.b.LineTo(m.x, m.y)
		} else if s.st.Join == JoinMiterClip {
			u := n0.add(n1)
			if l := math.Hypot(u.x, u.y); l > 1e-12 {
				u = u.mul(1 / l)
			} else {
				u = d0 // a full reversal: the bisector points straight on
			}
			s.cutCorner(p, a, bq, d0, d1, u, h*s.st.MiterLimit)
		}
	case JoinSquare:
		u := n0.add(n1)
		if l := math.Hypot(u.x, u.y); l > 1e-12 {
			s.cutCorner(p, a, bq, d0, d1, u.mul(1/l), h)
		}
	}
	s.b.LineTo(bq.x, bq.y)
}

// cutCorner ends the offset segments that meet at p on the line square to u,
// dist from p: the corner of a square or clipped-miter join. a and bq are
// the offset points before and after the corner, d0 and d1 the directions
// of the segments.
func (s *stroker) cutCorner(p, a, bq, d0, d1, u v2, dist float64) {
	du0 := d0.dot(u)
	du1 := d1.dot(u)
	if math.Abs(du0) > 1e-12 && math.Abs(du1) > 1e-12 {
		t0 := (dist - a.sub(p).dot(u)) / du0
		t1 := (dist - bq.sub(p).dot(u)) / du1
		if t0 > 0 && t1 < 0 {
			a2 := a.add(d0.mul(t0))
			b2 := bq.add(d1.mul(t1))
			s.b.LineTo(a2.x, a2.y)
			s.b.LineTo(b2.x, b2.y)
		}
	}
}

// cap emits the end cap at p for a line arriving along d, from the left
// offset point to the right offset point.
func (s *stroker) cap(p, d v2) {
	h := s.h
	n := normal(d)
	switch s.st.Cap {
	case CapRound:
		// from +n through d to -n: a rotation of -180 degrees
		s.arc(p, h, math.Atan2(n.y, n.x), -math.Pi)
	case CapSquare:
		a := p.add(n.mul(h)).add(d.mul(h))
		b := p.sub(n.mul(h)).add(d.mul(h))
		s.b.LineTo(a.x, a.y)
		s.b.LineTo(b.x, b.y)
	}
	e := p.sub(n.mul(h))
	s.b.LineTo(e.x, e.y)
}

// arc emits the circular arc of radius r around c from angle a0 turning by
// sweep (radians, either sign) as cubics of at most 90 degrees; the current
// point is the arc's start.
func (s *stroker) arc(c v2, r, a0, sweep float64) {
	n := int(math.Ceil(math.Abs(sweep)/(math.Pi/2) - 1e-9))
	if n < 1 {
		n = 1
	}
	step := sweep / float64(n)
	t := 4.0 / 3.0 * math.Tan(step/4)
	for i := 0; i < n; i++ {
		x0, x1 := a0+float64(i)*step, a0+float64(i+1)*step
		c0, s0 := math.Cos(x0), math.Sin(x0)
		c1, s1 := math.Cos(x1), math.Sin(x1)
		s.b.CubicTo(c.x+r*(c0-t*s0), c.y+r*(s0+t*c0), c.x+r*(c1+t*s1), c.y+r*(s1-t*c1), c.x+r*c1, c.y+r*s1)
	}
}

// dashPolyline splits one figure into dashes (SVG 1.1 11.4.5) and appends
// them to lines. A closed figure that is on at both its start and its end
// gets one dash across the start; a dash of zero length is a dot.
func dashPolyline(lines []polyline, ln polyline, st Style) ([]polyline, error) {
	pat := st.Dash
	if len(pat)%2 == 1 {
		pat = append(append([]float64(nil), pat...), pat...)
	}
	period := 0.0
	for _, d := range pat {
		period += d
	}
	pts, tin, tout := ln.pts, ln.tin, ln.tout
	if ln.closed {
		pts = append(append([]v2(nil), pts...), pts[0])
		if tin != nil {
			// the closing copy of the first point is the same vertex
			tin = append(append([]v2(nil), tin...), tin[0])
			tout = append(append([]v2(nil), tout...), tout[0])
		}
	}
	// vtx is the vertex i of the figure with its exact tangents, if any.
	vtx := func(i int) vertex {
		if tin == nil {
			return vertex{p: pts[i]}
		}
		return vertex{pts[i], tin[i], tout[i]}
	}
	cum := make([]float64, len(pts))
	for i := 1; i < len(pts); i++ {
		cum[i] = cum[i-1] + math.Hypot(pts[i].x-pts[i-1].x, pts[i].y-pts[i-1].y)
	}
	total := cum[len(cum)-1]
	// lo[i]..hi[i] is the stretch of segment i (as arc length along the
	// figure) that can show ink inside the cull box; the rest is skipped.
	var lo, hi []float64
	visible := total
	if st.Cull != nil {
		reach := st.Width/2*math.Max(st.MiterLimit, 1.5) + 1
		box := [4]float64{st.Cull[0] - reach, st.Cull[1] - reach, st.Cull[2] + reach, st.Cull[3] + reach}
		lo, hi = make([]float64, len(pts)-1), make([]float64, len(pts)-1)
		visible = 0
		for i := range lo {
			t0, t1, ok := segmentBoxRange(pts[i], pts[i+1], box)
			l := cum[i+1] - cum[i]
			if !ok {
				lo[i], hi[i] = cum[i+1], cum[i+1]
				continue
			}
			lo[i], hi[i] = cum[i]+t0*l, cum[i]+t1*l
			visible += hi[i] - lo[i]
		}
	}
	if est := visible / period * float64(len(pat)/2); est > MaxDashes {
		return nil, ErrTooLarge
	}
	off := math.Mod(st.DashOffset, period)
	if off < 0 {
		off += period
	}
	idx := 0
	for off > 0 && off >= pat[idx] {
		off -= pat[idx]
		idx = (idx + 1) % len(pat)
	}
	remain := pat[idx] - off
	type span struct{ a, b float64 }
	var spans []span
	seg := 0
	for s := 0.0; s <= total; {
		if lo != nil {
			for seg < len(lo)-1 && cum[seg+1] <= s {
				seg++
			}
			// Jump over a hidden stretch, moving the pattern as far as
			// walking it dash by dash would.
			to := s
			switch {
			case s < lo[seg]:
				to = lo[seg]
			case s > hi[seg] && s < cum[seg+1]:
				to = cum[seg+1]
			}
			if to > s {
				idx, remain = dashAdvance(pat, period, idx, remain, to-s)
				s = to
				continue
			}
		}
		// a dash that would start at the very end has no length (unless the
		// pattern itself says zero), so it draws nothing
		if idx%2 == 0 && (s < total || remain == 0) {
			spans = append(spans, span{s, math.Min(s+remain, total)})
			if len(spans) > MaxDashes {
				return nil, ErrTooLarge
			}
		}
		s += remain
		idx = (idx + 1) % len(pat)
		remain = pat[idx]
	}
	if len(spans) == 0 {
		return lines, nil
	}
	if ln.closed && len(spans) > 1 && spans[0].a == 0 && spans[len(spans)-1].b >= total {
		// one dash across the start
		last := spans[len(spans)-1]
		spans = spans[:len(spans)-1]
		spans[0].a = last.a - total // negative start: continues from the end
	}
	if ln.closed && len(spans) == 1 && spans[0].a == 0 && spans[0].b >= total {
		return append(lines, polyline{pts: ln.pts, closed: true, tin: ln.tin, tout: ln.tout}), nil
	}
	k := 0
	pointAt := func(s float64) (v2, v2) {
		for k < len(pts)-2 && cum[k+1] <= s {
			k++
		}
		a, b := pts[k], pts[k+1]
		d := b.sub(a)
		l := cum[k+1] - cum[k]
		dir := d.norm()
		if l == 0 {
			return a, dir
		}
		return a.add(d.mul((s - cum[k]) / l)), dir
	}
	wrap := func(s float64) float64 { // position on the figure for a negative start
		if s < 0 {
			return s + total
		}
		return s
	}
	for _, sp := range spans {
		if sp.a < 0 {
			// the dash runs over the end of a closed figure: end part, then start part
			k = 0
			p0, _ := pointAt(wrap(sp.a))
			pl := []vertex{{p: p0}}
			for i := 1; i < len(pts); i++ {
				if cum[i] > wrap(sp.a) {
					pl = append(pl, vtx(i))
				}
			}
			k = 0
			for i := 1; i < len(pts)-1; i++ {
				if cum[i] < sp.b {
					pl = append(pl, vtx(i))
				}
			}
			e, _ := pointAt(sp.b)
			pl = append(pl, vertex{p: e})
			lines = append(lines, dedupe(pl, tin != nil))
			continue
		}
		k = 0
		p0, d0 := pointAt(sp.a)
		if sp.b == sp.a {
			lines = append(lines, polyline{pts: []v2{p0}, dir: d0})
			continue
		}
		pl := []vertex{{p: p0}}
		for i := 1; i < len(pts)-1; i++ {
			if cum[i] > sp.a && cum[i] < sp.b {
				pl = append(pl, vtx(i))
			}
		}
		e, _ := pointAt(sp.b)
		pl = append(pl, vertex{p: e})
		dl := dedupe(pl, tin != nil)
		if len(dl.pts) == 1 {
			dl.dir = d0
		}
		lines = append(lines, dl)
	}
	return lines, nil
}

// vertex is a point of a figure with the exact directions of the path
// arriving at and leaving it (zero where the chord is exact).
type vertex struct{ p, in, out v2 }

// dedupe drops repeated points and returns the figure as a polyline, keeping
// the tangents when withTans is set.
func dedupe(pl []vertex, withTans bool) polyline {
	var out polyline
	for _, v := range pl {
		if n := len(out.pts); n > 0 && out.pts[n-1] == v.p {
			if withTans {
				if !v.in.isZero() && out.tin[n-1].isZero() {
					out.tin[n-1] = v.in
				}
				if !v.out.isZero() {
					out.tout[n-1] = v.out
				}
			}
			continue
		}
		out.pts = append(out.pts, v.p)
		if withTans {
			out.tin, out.tout = append(out.tin, v.in), append(out.tout, v.out)
		}
	}
	return out
}

// dashAdvance moves a position in the dash pattern (entry idx with remain
// left in it) forward by dist and returns the new position.
func dashAdvance(pat []float64, period float64, idx int, remain, dist float64) (int, float64) {
	if dist < remain {
		return idx, remain - dist
	}
	dist -= remain
	idx = (idx + 1) % len(pat)
	dist = math.Mod(dist, period)
	for dist >= pat[idx] {
		dist -= pat[idx]
		idx = (idx + 1) % len(pat)
	}
	return idx, pat[idx] - dist
}

// segmentBoxRange returns the part [t0, t1] of the segment a-b, as fractions
// of its length, that lies inside the box (x0, y0, x1, y1); ok is false when
// the segment misses it (Liang-Barsky clipping).
func segmentBoxRange(a, b v2, box [4]float64) (t0, t1 float64, ok bool) {
	t0, t1 = 0, 1
	d := b.sub(a)
	clip := func(p, q float64) bool {
		if p == 0 {
			return q >= 0
		}
		r := q / p
		if p < 0 {
			if r > t1 {
				return false
			}
			t0 = math.Max(t0, r)
		} else {
			if r < t0 {
				return false
			}
			t1 = math.Min(t1, r)
		}
		return true
	}
	ok = clip(-d.x, a.x-box[0]) && clip(d.x, box[2]-a.x) && clip(-d.y, a.y-box[1]) && clip(d.y, box[3]-a.y)
	return t0, t1, ok
}
