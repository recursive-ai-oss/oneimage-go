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
	c := make([]qpt, 0, min(n, quickMaxPoints+1))
	for i := 0; i < n; i++ {
		x, y := pts[2*i], pts[2*i+1]
		if !(math.Abs(x) <= MaxCoord && math.Abs(y) <= MaxCoord) {
			return poly, false
		}
		p := qpt{int64(math.Round(x * Grid)), int64(math.Round(y * Grid))}
		if len(c) > 0 && c[len(c)-1] == p {
			continue
		}
		if len(c) == quickMaxPoints {
			return poly, false // too many distinct points for the quadratic checks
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
	if !qsimple(c) {
		return poly, false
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

// qstrips is how many horizontal strips the edge tests of a polygon of n
// points sort their edges into: a pair of edges can only meet within a strip
// both reach, so the pairs tested are the neighbours in a strip, not all.
func qstrips(n int) int { return min(max(int(math.Sqrt(float64(n))), 1), 24) }

// qedgeRange is the lowest and highest y of the edge from a to b.
func qedgeRange(a, b qpt) (lo, hi int64) {
	if a[1] < b[1] {
		return a[1], b[1]
	}
	return b[1], a[1]
}

// qbuckets sorts the edges of the closed polygon c into k strips of its own y
// range: edge i is in strips first[i] to last[i], and strip s holds
// list[start[s]:start[s+1]], ascending.
type qbuckets struct {
	minY, span int64
	k          int
	first      [quickMaxPoints]int8
	last       [quickMaxPoints]int8
	start      [26]int32
	list       []int16
}

func (q *qbuckets) strip(y int64) int {
	return min(int((y-q.minY)*int64(q.k)/q.span), q.k-1)
}

func (q *qbuckets) build(c []qpt) {
	n := len(c)
	q.k = qstrips(n)
	minY, maxY := c[0][1], c[0][1]
	for _, p := range c {
		minY, maxY = min(minY, p[1]), max(maxY, p[1])
	}
	q.minY, q.span = minY, maxY-minY+1
	q.start = [26]int32{}
	total := 0
	for i := 0; i < n; i++ {
		lo, hi := qedgeRange(c[i], c[(i+1)%n])
		q.first[i], q.last[i] = int8(q.strip(lo)), int8(q.strip(hi))
		for s := q.first[i]; s <= q.last[i]; s++ {
			q.start[s+1]++
			total++
		}
	}
	for s := 0; s < q.k; s++ {
		q.start[s+1] += q.start[s]
	}
	q.list = make([]int16, total)
	var fill [26]int32
	for i := 0; i < n; i++ {
		for s := q.first[i]; s <= q.last[i]; s++ {
			q.list[q.start[s]+fill[s]] = int16(i)
			fill[s]++
		}
	}
}

// qsimple reports whether the closed polygon c (at least three points, no
// repeated neighbours) is simple: no two edges meet except neighbours at their
// shared vertex, and no edge folds back along its neighbour.
func qsimple(c []qpt) bool {
	n := len(c)
	for i := 0; i < n; i++ {
		// Neighbours: collinear and folding back is a spike.
		a, b, d := c[i], c[(i+1)%n], c[(i+2)%n]
		if qorient(a, b, d) == 0 && (b[0]-a[0])*(d[0]-b[0])+(b[1]-a[1])*(d[1]-b[1]) < 0 {
			return false
		}
	}
	var q qbuckets
	q.build(c)
	for s := 0; s < q.k; s++ {
		l := q.list[q.start[s]:q.start[s+1]]
		for x, i := range l {
			for _, j := range l[x+1:] {
				// the pair is tested in the first strip both edges reach
				if int(max(q.first[i], q.first[j])) != s {
					continue
				}
				if j == i+1 || (i == 0 && int(j) == n-1) {
					continue
				}
				if qmeet(c[i], c[(int(i)+1)%n], c[j], c[(int(j)+1)%n]) {
					return false
				}
			}
		}
	}
	return true
}

// qcross reports whether an edge of polygon a meets an edge of polygon b.
func qcross(a, b []qpt) bool {
	var q qbuckets
	q.build(b)
	maxY := q.minY + q.span - 1
	for k, p := range a {
		r := a[(k+1)%len(a)]
		lo, hi := qedgeRange(p, r)
		if hi < q.minY || lo > maxY {
			continue
		}
		for s := q.strip(max(lo, q.minY)); s <= q.strip(min(hi, maxY)); s++ {
			for _, m := range q.list[q.start[s]:q.start[s+1]] {
				if qmeet(p, r, b[m], b[(int(m)+1)%len(b)]) {
					return true
				}
			}
		}
	}
	return false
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
			if qcross(a.pts, b.pts) {
				return geom.Flat{}, false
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
