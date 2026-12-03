package boolean

import (
	"math"

	"recursiveai.org/go/oneimage/internal/geom"
)

// Limits of the quick test: its edge checks are quadratic.
const (
	quickMaxFigs   = 16
	quickMaxPoints = 160
)

type qpt [2]int64

func qorient(a, b, p qpt) int {
	v := (b[0]-a[0])*(p[1]-a[1]) - (b[1]-a[1])*(p[0]-a[0])
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

// qmeet reports whether the segments ab and pq cannot be told apart from
// meeting: their boxes overlap and they cross, touch or overlap.
func qmeet(a, b, p, q qpt) bool {
	if max(a[0], b[0]) < min(p[0], q[0]) || max(p[0], q[0]) < min(a[0], b[0]) ||
		max(a[1], b[1]) < min(p[1], q[1]) || max(p[1], q[1]) < min(a[1], b[1]) {
		return false
	}
	o1, o2 := qorient(a, b, p), qorient(a, b, q)
	o3, o4 := qorient(p, q, a), qorient(p, q, b)
	return o1 != o2 && o3 != o4 || o1 == 0 || o2 == 0 || o3 == 0 || o4 == 0
}

// quickPoly is one contour snapped to the grid.
type quickPoly struct {
	pts                     []qpt
	x0, y0, x1, y1          int64 // box
	area2                   int64
	winding, windingOutside int
}

// qsnap rounds a figure to the grid, drops repeated points, and reports
// whether the polygon is simple: no two edges meet except neighbours at their
// shared vertex, and no edge folds back along its neighbour. A figure that
// collapses to fewer than three points is returned with ok set and no points.
func qsnap(pts []float64) (poly quickPoly, ok bool) {
	n := len(pts) / 2
	if n > quickMaxPoints {
		return poly, false
	}
	c := make([]qpt, 0, n)
	for i := 0; i < n; i++ {
		x, y := pts[2*i], pts[2*i+1]
		if !(math.Abs(x) <= MaxCoord && math.Abs(y) <= MaxCoord) {
			return poly, false
		}
		p := qpt{int64(math.Round(x * Grid)), int64(math.Round(y * Grid))}
		if len(c) > 0 && c[len(c)-1] == p {
			continue
		}
		c = append(c, p)
	}
	if len(c) > 1 && c[0] == c[len(c)-1] {
		c = c[:len(c)-1]
	}
	n = len(c)
	if n < 3 {
		return poly, true
	}
	for i := 0; i < n; i++ {
		a, b := c[i], c[(i+1)%n]
		for j := i + 1; j < n; j++ {
			p, q := c[j], c[(j+1)%n]
			if j == i+1 || (i == 0 && j == n-1) {
				// Neighbours: collinear and folding back is a spike.
				s, t, u := a, b, q
				if j != i+1 {
					s, t, u = p, q, b
				}
				if qorient(s, t, u) == 0 && (t[0]-s[0])*(u[0]-t[0])+(t[1]-s[1])*(u[1]-t[1]) < 0 {
					return poly, false
				}
				continue
			}
			if qmeet(a, b, p, q) {
				return poly, false
			}
		}
	}
	poly.pts = c
	poly.x0, poly.y0, poly.x1, poly.y1 = c[0][0], c[0][1], c[0][0], c[0][1]
	for i, p := range c {
		poly.x0, poly.x1 = min(poly.x0, p[0]), max(poly.x1, p[0])
		poly.y0, poly.y1 = min(poly.y0, p[1]), max(poly.y1, p[1])
		q := c[(i+1)%n]
		poly.area2 += p[0]*q[1] - q[0]*p[1]
	}
	if poly.area2 == 0 {
		return poly, false
	}
	return poly, true
}

// qinside reports whether the point p is inside the polygon (even-odd
// crossing count); p is not on its boundary.
func qinside(poly *quickPoly, p qpt) bool {
	in := false
	c := poly.pts
	for i, a := range c {
		b := c[(i+1)%len(c)]
		if (a[1] > p[1]) != (b[1] > p[1]) {
			// x of the edge at p's row, compared without dividing
			d := (b[0]-a[0])*(p[1]-a[1]) - (p[0]-a[0])*(b[1]-a[1])
			if (d > 0) == (b[1] > a[1]) {
				in = !in
			}
		}
	}
	return in
}

// ResolveQuick returns the non-zero region of fl as non-overlapping polygons
// when that needs no sweep: every contour is simple and no two contours meet
// (a stroked ring of a rectangle or an ellipse, an isolated dash, a filled
// shape). The polygons are on the same grid as [Resolve]'s and wound the same
// way, interior on the left, holes the other way round. It reports false when
// any contour touches itself or another, or the input is large, and then
// Resolve must be used.
func ResolveQuick(fl *geom.Flat) (geom.Flat, bool) {
	if len(fl.Figs) > quickMaxFigs {
		return geom.Flat{}, false
	}
	var buf [quickMaxFigs]quickPoly
	polys := buf[:0]
	for _, f := range fl.Figs {
		p, ok := qsnap(fl.Points(f))
		if !ok {
			return geom.Flat{}, false
		}
		if len(p.pts) >= 3 {
			polys = append(polys, p)
		}
	}
	for i := range polys {
		for j := i + 1; j < len(polys); j++ {
			a, b := &polys[i], &polys[j]
			if a.x1 < b.x0 || b.x1 < a.x0 || a.y1 < b.y0 || b.y1 < a.y0 {
				continue
			}
			for k, p := range a.pts {
				q := a.pts[(k+1)%len(a.pts)]
				for m, r := range b.pts {
					if qmeet(p, q, r, b.pts[(m+1)%len(b.pts)]) {
						return geom.Flat{}, false
					}
				}
			}
		}
	}
	// Winding just inside and just outside each contour: its own turn plus
	// that of every contour around it.
	for i := range polys {
		a := &polys[i]
		sign := 1
		if a.area2 < 0 {
			sign = -1
		}
		around := 0
		for j := range polys {
			if i == j {
				continue
			}
			b := &polys[j]
			if a.x0 < b.x0 || a.x1 > b.x1 || a.y0 < b.y0 || a.y1 > b.y1 {
				continue
			}
			if qinside(b, a.pts[0]) {
				if b.area2 < 0 {
					around--
				} else {
					around++
				}
			}
		}
		a.windingOutside, a.winding = around, around+sign
	}
	var out geom.Flat
	for i := range polys {
		a := &polys[i]
		inside, outside := a.winding != 0, a.windingOutside != 0
		if inside == outside {
			continue // not on the edge of the region
		}
		// Interior on the left is a positive area; a hole is the reverse.
		reverse := (a.area2 > 0) != inside
		start := len(out.Pts) / 2
		n := len(a.pts)
		for k := 0; k < n; k++ {
			p := a.pts[k]
			if reverse {
				p = a.pts[n-1-k]
			}
			out.Pts = append(out.Pts, float64(p[0])/Grid, float64(p[1])/Grid)
		}
		out.Figs = append(out.Figs, geom.Fig{Start: start, End: len(out.Pts) / 2, Closed: true})
	}
	return out, true
}
