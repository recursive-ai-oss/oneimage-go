package geom

import "sync"

// ClipTo returns fl with every closed figure that reaches outside the box
// (x0, y0, x1, y1) cut to the box. Figures wholly inside are copied
// unchanged, open figures are dropped (they have no area to fill).
//
// The cut is Sutherland-Hodgman against the four sides. It keeps the winding
// number of every point inside the box, which is all a fill of the box
// reads; the edges it adds run along the box sides. A stroke outline that
// crosses the picture with endpoints a billion pixels away would otherwise
// make the exact union work on edges that can never touch a pixel, and a
// zigzag of thousands of such edges crosses itself quadratically often.
func (fl *Flat) ClipTo(x0, y0, x1, y1 float64) Flat {
	if fl.insideBox(x0, y0, x1, y1) {
		return *fl // nothing to cut or drop: the result shares the points
	}
	var out Flat
	out.Pts = make([]float64, 0, len(fl.Pts)+16)
	sc := clipPool.Get().(*clipScratch)
	defer clipPool.Put(sc)
	a, b := sc.a, sc.b
	defer func() { sc.a, sc.b = a, b }()
	for _, f := range fl.Figs {
		if !f.Closed {
			continue
		}
		pts := fl.Points(f)
		inside := true
		for i := 0; i+1 < len(pts); i += 2 {
			if pts[i] < x0 || pts[i] > x1 || pts[i+1] < y0 || pts[i+1] > y1 {
				inside = false
				break
			}
		}
		start := len(out.Pts) / 2
		if inside {
			out.Pts = append(out.Pts, pts...)
		} else {
			a = append(a[:0], pts...)
			for side := 0; side < 4 && len(a) >= 6; side++ {
				b = clipSide(b[:0], a, side, x0, y0, x1, y1)
				a, b = b, a
			}
			if len(a) < 6 {
				continue
			}
			out.Pts = append(out.Pts, a...)
		}
		out.Figs = append(out.Figs, Fig{Start: start, End: len(out.Pts) / 2, Closed: true})
	}
	return out
}

// insideBox reports whether every figure is closed and every point lies in the
// box.
func (fl *Flat) insideBox(x0, y0, x1, y1 float64) bool {
	for _, f := range fl.Figs {
		if !f.Closed {
			return false
		}
	}
	pts := fl.Pts
	for i := 0; i+1 < len(pts); i += 2 {
		if pts[i] < x0 || pts[i] > x1 || pts[i+1] < y0 || pts[i+1] > y1 {
			return false
		}
	}
	return true
}

// clipScratch holds the two polygons a cut ping-pongs between.
type clipScratch struct{ a, b []float64 }

var clipPool = sync.Pool{New: func() any { return new(clipScratch) }}

// clipSide keeps the part of the polygon in on the inner side of one box
// side (0 left, 1 top, 2 right, 3 bottom).
func clipSide(dst, in []float64, side int, x0, y0, x1, y1 float64) []float64 {
	in1 := func(x, y float64) bool {
		switch side {
		case 0:
			return x >= x0
		case 1:
			return y >= y0
		case 2:
			return x <= x1
		}
		return y <= y1
	}
	cross := func(px, py, qx, qy float64) (float64, float64) {
		switch side {
		case 0, 2:
			x := x0
			if side == 2 {
				x = x1
			}
			t := (x - px) / (qx - px)
			return x, py + t*(qy-py)
		}
		y := y0
		if side == 3 {
			y = y1
		}
		t := (y - py) / (qy - py)
		return px + t*(qx-px), y
	}
	n := len(in) / 2
	px, py := in[2*n-2], in[2*n-1]
	pin := in1(px, py)
	for i := 0; i < n; i++ {
		qx, qy := in[2*i], in[2*i+1]
		qin := in1(qx, qy)
		if qin != pin {
			cx, cy := cross(px, py, qx, qy)
			dst = append(dst, cx, cy)
		}
		if qin {
			dst = append(dst, qx, qy)
		}
		px, py, pin = qx, qy, qin
	}
	return dst
}
