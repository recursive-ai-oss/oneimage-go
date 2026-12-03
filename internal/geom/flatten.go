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
	fl.Pts, fl.Figs = fl.Pts[:0], fl.Figs[:0]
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
			}
		} else {
			fl.Pts = fl.Pts[:2*start]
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
			if cull == nil || !outside(cull, cx, cy, x1, y1, x2, y2) {
				d := math.Hypot(cx-2*x1+x2, cy-2*y1+y2)
				n = segCount(math.Sqrt(d / (4 * tol)))
			}
			if len(fl.Pts)/2+n > MaxFlattenedPoints {
				return ErrTooLarge
			}
			for i := 1; i < n; i++ {
				t := float64(i) / float64(n)
				mt := 1 - t
				fl.Pts = append(fl.Pts, mt*mt*cx+2*mt*t*x1+t*t*x2, mt*mt*cy+2*mt*t*y1+t*t*y2)
			}
			fl.Pts = append(fl.Pts, x2, y2)
			cx, cy = x2, y2
		case CubicTo:
			x1, y1, x2, y2, x3, y3 := p.Pts[pi], p.Pts[pi+1], p.Pts[pi+2], p.Pts[pi+3], p.Pts[pi+4], p.Pts[pi+5]
			pi += 6
			n := 1
			if cull == nil || !outside(cull, cx, cy, x1, y1, x2, y2, x3, y3) {
				m := math.Max(math.Hypot(cx-2*x1+x2, cy-2*y1+y2), math.Hypot(x1-2*x2+x3, y1-2*y2+y3))
				n = segCount(math.Sqrt(0.75 * m / tol))
			}
			if len(fl.Pts)/2+n > MaxFlattenedPoints {
				return ErrTooLarge
			}
			for i := 1; i < n; i++ {
				t := float64(i) / float64(n)
				mt := 1 - t
				a, b, c, d := mt*mt*mt, 3*mt*mt*t, 3*mt*t*t, t*t*t
				fl.Pts = append(fl.Pts, a*cx+b*x1+c*x2+d*x3, a*cy+b*y1+c*y2+d*y3)
			}
			fl.Pts = append(fl.Pts, x3, y3)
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
