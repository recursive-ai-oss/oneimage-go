package geom

import "math"

// Fig is one flattened figure: the points Pts[2*Start : 2*End].
type Fig struct {
	Start, End int
	Closed     bool
}

// Flat is a path flattened to polylines.
type Flat struct {
	Pts  []float64
	Figs []Fig
	// Tans holds the exact end tangents of the curves that were flattened, by
	// ascending point index. A stroke joins segments along them instead of
	// along the flattened chords (SVG 2 section 13.5). A nil Tans means every
	// join uses the chords.
	Tans []Tan
}

// Tan is the exact direction of the path at point Idx: In arrives along it
// and Out leaves along it. Each is a unit vector, or zero where the adjoining
// segment is a straight line (its chord is already exact).
type Tan struct {
	Idx     int
	In, Out [2]float64
}

// Points returns the x, y pairs of figure f.
func (fl *Flat) Points(f Fig) []float64 { return fl.Pts[2*f.Start : 2*f.End] }

// DefaultTolerance is the flattening tolerance in pixels.
const DefaultTolerance = 0.1

// maxSegmentsPerCurve bounds the subdivision of one curve, so a curve with
// absurd control points cannot make a flattening take forever; the point
// budget of the whole path is the real limit.
const maxSegmentsPerCurve = 1 << 14

// Flatten turns curves into line segments that stay within tol of the true
// curve. A curve whose control polygon lies wholly outside cull (x0, y0, x1,
// y1; skipped when nil) is replaced by its chord, which has the same winding
// effect inside the rectangle. Flattening fails with ErrTooLarge when the
// result would exceed MaxFlattenedPoints and with ErrNonFinite for a
// non-finite coordinate.
func (p Path) Flatten(tol float64, cull *[4]float64) (Flat, error) {
	var fl Flat
	// Most points of most paths are the path's own; sizing for them avoids the
	// copies that growing by appends makes of a path with millions of points.
	fl.Pts = make([]float64, 0, len(p.Pts))
	if err := p.FlattenInto(&fl, tol, cull); err != nil {
		return Flat{}, err
	}
	return fl, nil
}

// FlattenInto is Flatten into fl, whose buffers are emptied and reused: a
// caller that flattens many paths in turn keeps one Flat and allocates only
// when a path outgrows it. On an error fl holds nothing useful.
func (p Path) FlattenInto(fl *Flat, tol float64, cull *[4]float64) error {
	fl.Pts, fl.Figs, fl.Tans = fl.Pts[:0], fl.Figs[:0], fl.Tans[:0]
	if !(tol > 0) {
		tol = DefaultTolerance
	}
	pi := 0
	start := 0
	open := false
	var cx, cy, sx, sy float64
	push := func(x, y float64) bool {
		if len(fl.Pts)/2 >= MaxFlattenedPoints {
			return false
		}
		fl.Pts = append(fl.Pts, x, y)
		return true
	}
	endFig := func(closed bool) {
		if !open {
			return
		}
		n := len(fl.Pts) / 2
		if n-start >= 1 {
			if n-start > 1 || closed {
				fl.Figs = append(fl.Figs, Fig{start, n, closed})
			} else {
				fl.Pts = fl.Pts[:2*start]
				fl.dropTans(start)
			}
		} else {
			fl.Pts = fl.Pts[:2*start]
			fl.dropTans(start)
		}
		open = false
	}
	for _, v := range p.Verbs {
		switch v {
		case MoveTo:
			endFig(false)
			cx, cy = p.Pts[pi], p.Pts[pi+1]
			sx, sy = cx, cy
			pi += 2
			start = len(fl.Pts) / 2
			open = true
			if !push(cx, cy) {
				return ErrTooLarge
			}
		case LineTo:
			cx, cy = p.Pts[pi], p.Pts[pi+1]
			pi += 2
			if !push(cx, cy) {
				return ErrTooLarge
			}
		case QuadTo:
			x1, y1, x2, y2 := p.Pts[pi], p.Pts[pi+1], p.Pts[pi+2], p.Pts[pi+3]
			pi += 4
			n := 1
			keep := cull == nil || !outside(cull, cx, cy, x1, y1, x2, y2)
			if keep {
				d := math.Hypot(cx-2*x1+x2, cy-2*y1+y2)
				n = segCount(math.Sqrt(d / (4 * tol)))
			}
			if len(fl.Pts)/2+n > MaxFlattenedPoints {
				return ErrTooLarge
			}
			si := len(fl.Pts)/2 - 1
			for i := 1; i < n; i++ {
				t := float64(i) / float64(n)
				mt := 1 - t
				fl.Pts = append(fl.Pts, mt*mt*cx+2*mt*t*x1+t*t*x2, mt*mt*cy+2*mt*t*y1+t*t*y2)
			}
			if keep {
				fl.addTans(si, tol, cx, cy, x1, y1, x2, y2)
			}
			fl.Pts = append(fl.Pts, x2, y2)
			if keep {
				fl.addTanEnd(tol, cx, cy, x1, y1, x2, y2)
			}
			cx, cy = x2, y2
		case CubicTo:
			x1, y1, x2, y2, x3, y3 := p.Pts[pi], p.Pts[pi+1], p.Pts[pi+2], p.Pts[pi+3], p.Pts[pi+4], p.Pts[pi+5]
			pi += 6
			n := 1
			keep := cull == nil || !outside(cull, cx, cy, x1, y1, x2, y2, x3, y3)
			if keep {
				m := math.Max(math.Hypot(cx-2*x1+x2, cy-2*y1+y2), math.Hypot(x1-2*x2+x3, y1-2*y2+y3))
				n = segCount(math.Sqrt(0.75 * m / tol))
			}
			if len(fl.Pts)/2+n > MaxFlattenedPoints {
				return ErrTooLarge
			}
			si := len(fl.Pts)/2 - 1
			for i := 1; i < n; i++ {
				t := float64(i) / float64(n)
				mt := 1 - t
				a, b, c, d := mt*mt*mt, 3*mt*mt*t, 3*mt*t*t, t*t*t
				fl.Pts = append(fl.Pts, a*cx+b*x1+c*x2+d*x3, a*cy+b*y1+c*y2+d*y3)
			}
			if keep {
				fl.addTans(si, tol, cx, cy, x1, y1, x2, y2, x3, y3)
			}
			fl.Pts = append(fl.Pts, x3, y3)
			if keep {
				fl.addTanEnd(tol, cx, cy, x1, y1, x2, y2, x3, y3)
			}
			cx, cy = x3, y3
		case Close:
			endFig(true)
			cx, cy = sx, sy // after a close the pen is back at the figure's start
		}
	}
	endFig(false)
	for _, v := range fl.Pts {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return ErrNonFinite
		}
	}
	return nil
}

// dropTans forgets the tangents at point index start and after.
func (fl *Flat) dropTans(start int) {
	for len(fl.Tans) > 0 && fl.Tans[len(fl.Tans)-1].Idx >= start {
		fl.Tans = fl.Tans[:len(fl.Tans)-1]
	}
}

// unitFrom returns the unit vector from (x0, y0) to the first of the points
// that differs from it, and false when they all coincide.
func unitFrom(x0, y0 float64, pts ...float64) ([2]float64, bool) {
	for i := 0; i+1 < len(pts); i += 2 {
		dx, dy := pts[i]-x0, pts[i+1]-y0
		if l := math.Hypot(dx, dy); l > 0 && !math.IsInf(l, 0) {
			return [2]float64{dx / l, dy / l}, true
		}
	}
	return [2]float64{}, false
}

// tanAt returns the record for point idx, adding it when the last one is for
// another point.
func (fl *Flat) tanAt(idx int) *Tan {
	if n := len(fl.Tans); n > 0 && fl.Tans[n-1].Idx == idx {
		return &fl.Tans[n-1]
	}
	fl.Tans = append(fl.Tans, Tan{Idx: idx})
	return &fl.Tans[len(fl.Tans)-1]
}

// nearlyStraight reports whether a curve from (cx, cy) with these control and
// end points stays within the flattening tolerance tol of its chord: it is a line
// drawn as a curve, and its ends point along the chord, however the control
// points lean.
func nearlyStraight(tol, cx, cy float64, pts []float64) bool {
	n := len(pts)
	ex, ey := pts[n-2], pts[n-1]
	dx, dy := ex-cx, ey-cy
	l := math.Hypot(dx, dy)
	for i := 0; i+3 < n; i += 2 {
		var d float64
		if l > tol {
			d = math.Abs((pts[i]-cx)*dy-(pts[i+1]-cy)*dx) / l
		} else {
			d = math.Hypot(pts[i]-cx, pts[i+1]-cy)
		}
		if d > tol {
			return false
		}
	}
	return l > tol
}

// addTans records the direction a curve leaves its start point, point si. pts
// are the curve's control points after its start, ending with its end point;
// a coincident control point defers to the next one (SVG 2 section 13.5,
// zero-length segments).
func (fl *Flat) addTans(si int, tol, cx, cy float64, pts ...float64) {
	if nearlyStraight(tol, cx, cy, pts) {
		return
	}
	if d, ok := unitFrom(cx, cy, pts...); ok && si >= 0 {
		fl.tanAt(si).Out = d
	}
}

// addTanEnd records the direction a curve arrives at its end point (the last
// point flattened), looking back from the end through the control points to
// the start (cx, cy).
func (fl *Flat) addTanEnd(tol, cx, cy float64, pts ...float64) {
	if nearlyStraight(tol, cx, cy, pts) {
		return
	}
	n := len(pts)
	ex, ey := pts[n-2], pts[n-1]
	for i := n - 4; i >= -2; i -= 2 {
		qx, qy := cx, cy
		if i >= 0 {
			qx, qy = pts[i], pts[i+1]
		}
		dx, dy := ex-qx, ey-qy
		if l := math.Hypot(dx, dy); l > 0 && !math.IsInf(l, 0) {
			fl.tanAt(len(fl.Pts)/2 - 1).In = [2]float64{dx / l, dy / l}
			return
		}
	}
}

func segCount(f float64) int {
	if !(f > 1) {
		return 1
	}
	if f >= maxSegmentsPerCurve {
		return maxSegmentsPerCurve
	}
	return int(math.Ceil(f))
}

func outside(r *[4]float64, pts ...float64) bool {
	left, right, top, bot := true, true, true, true
	for i := 0; i+1 < len(pts); i += 2 {
		if pts[i] >= r[0] {
			left = false
		}
		if pts[i] <= r[2] {
			right = false
		}
		if pts[i+1] >= r[1] {
			top = false
		}
		if pts[i+1] <= r[3] {
			bot = false
		}
	}
	return left || right || top || bot
}

// Length returns the length of the path flattened to tol, closing segments
// of closed figures included.
func (p Path) Length(tol float64) (float64, error) {
	fl, err := p.Flatten(tol, nil)
	if err != nil {
		return 0, err
	}
	total := 0.0
	for _, f := range fl.Figs {
		pts := fl.Points(f)
		for i := 2; i+1 < len(pts); i += 2 {
			total += math.Hypot(pts[i]-pts[i-2], pts[i+1]-pts[i-1])
		}
		if f.Closed && len(pts) >= 4 {
			total += math.Hypot(pts[0]-pts[len(pts)-2], pts[1]-pts[len(pts)-1])
		}
	}
	return total, nil
}
