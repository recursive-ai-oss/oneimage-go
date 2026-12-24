// Package boolean computes unions, intersections, differences and exclusive
// ors of regions bounded by polygons, exactly on a fixed grid.
//
// Every coordinate is rounded to a grid of 1/256, intersection points are
// rounded to it too, and every decision (which side, which order, what
// crosses) is made in exact integer arithmetic, so collinear and coincident
// edges, shared vertices, spikes and slivers need no tolerances. The
// rounding is snap rounding: every vertex and every rounded crossing is a
// "hot pixel", and each input edge becomes the polyline through the centres of
// the hot pixels it touches, which leaves edges meeting only at shared
// vertices. A sweep then gives each edge the winding numbers of both
// operands on its two sides, the edges that separate inside from outside
// form the result, and they are linked into closed contours with the
// interior on the left.
package boolean

import (
	"errors"
	"math"
	"slices"
	"sort"

	"recursiveai.org/go/oneimage/internal/geom"
)

// Op is a boolean operation.
type Op uint8

// Operations. Subtract keeps the first operand minus the second.
const (
	Union Op = iota
	Intersect
	Subtract
	Xor
)

// Rule is how an operand's winding number decides what is inside.
type Rule uint8

// Rules.
const (
	NonZero Rule = iota
	EvenOdd
)

// Grid is the number of grid steps per unit; coordinates are multiples of 1/Grid.
const Grid = 256

// Bounds on the work a single operation may do.
const (
	MaxCoord    = 1 << 25 // largest |coordinate| in units
	MaxSegments = 1 << 22 // input edges
	MaxPieces   = 1 << 23 // edges after rounding
	MaxTests    = 1 << 31 // pairwise tests and pixel tests
)

// ErrLimit is returned when an operation exceeds a bound above.
var ErrLimit = errors.New("boolean: input exceeds a limit")

type pt struct{ x, y int64 }

// less is the sweep order: by y, then by x.
func less(p, q pt) bool { return p.y < q.y || p.y == q.y && p.x < q.x }

// seg is an edge from a (the top, first in sweep order) to b.
type seg struct {
	a, b pt
	op   uint8 // operand
	d    int8  // +1 when the input edge ran a to b, -1 when it ran b to a
}

// piece is a rounded edge; delta holds the winding change of each operand
// crossing it from its left to its right (the left is the side with the
// smaller x on a downward edge).
type piece struct {
	a, b   pt
	delta  [2]int32
	wl, wr [2]int32
}

func snap(v float64) (int64, bool) {
	if !(math.Abs(v) <= MaxCoord) {
		return 0, false
	}
	return int64(math.Round(v * Grid)), true
}

func addSegments(segs []seg, fl *geom.Flat, op uint8) ([]seg, error) {
	if fl == nil {
		return segs, nil
	}
	for _, f := range fl.Figs {
		pts := fl.Points(f)
		n := len(pts) / 2
		if n < 2 {
			continue
		}
		var prev pt
		var first pt
		for i := 0; i < n; i++ {
			x, ok1 := snap(pts[2*i])
			y, ok2 := snap(pts[2*i+1])
			if !ok1 || !ok2 {
				return nil, ErrLimit
			}
			p := pt{x, y}
			if i == 0 {
				first = p
			} else if p != prev {
				segs = appendSeg(segs, prev, p, op)
			}
			prev = p
		}
		if prev != first {
			segs = appendSeg(segs, prev, first, op)
		}
		if len(segs) > MaxSegments {
			return nil, ErrLimit
		}
	}
	return segs, nil
}

func appendSeg(segs []seg, p, q pt, op uint8) []seg {
	if less(q, p) {
		return append(segs, seg{q, p, op, -1})
	}
	return append(segs, seg{p, q, op, 1})
}

// Do combines the regions of a and b (either may be nil).
func Do(op Op, a *geom.Flat, ra Rule, b *geom.Flat, rb Rule) (geom.Flat, error) {
	var segs []seg
	var err error
	if segs, err = addSegments(segs, a, 0); err != nil {
		return geom.Flat{}, err
	}
	if segs, err = addSegments(segs, b, 1); err != nil {
		return geom.Flat{}, err
	}
	if len(segs) == 0 {
		return geom.Flat{}, nil
	}
	pieces, _, err := snapRound(segs, budget{MaxPieces, MaxTests})
	if err != nil {
		return geom.Flat{}, err
	}
	return assemble(op, pieces, ra, rb)
}

// What a stroke outline may ask of a resolve: at least StrokeCrossings
// crossings with itself, or StrokeCrossingsPerEdge for each of its edges, and
// at least StrokeTests pairs of edges to look at, or StrokeTestsPerEdge each.
// An honest outline crosses itself about once or twice per edge; one that
// runs over itself again and again has crossings in the square of its edges,
// and resolving them costs seconds and gigabytes.
const (
	StrokeCrossings        = 1 << 18
	StrokeCrossingsPerEdge = 4
	StrokeTests            = 1 << 26
	StrokeTestsPerEdge     = 64
)

// Work is what a resolve found to do.
type Work struct {
	Crossings int   // proper crossings of input edges
	Tests     int64 // pairs of edges, and edges and grid points, looked at
}

// budget is the most a resolve may do.
type budget struct {
	crossings int
	tests     int64
}

// ResolveStroke is Resolve under the non-zero rule for a stroke outline. It
// gives up with ErrLimit, early, when the outline crosses itself too often;
// the caller then fills the outline as it is, which the non-zero rule covers
// the same way except along anti-aliased edges that run over one another.
// The work done is returned in either case.
func ResolveStroke(a *geom.Flat) (geom.Flat, Work, error) {
	segs, err := addSegments(nil, a, 0)
	if err != nil || len(segs) == 0 {
		return geom.Flat{}, Work{}, err
	}
	pieces, w, err := snapRound(segs, budget{
		max(StrokeCrossings, StrokeCrossingsPerEdge*len(segs)),
		max(StrokeTests, StrokeTestsPerEdge*int64(len(segs))),
	})
	if err != nil {
		return geom.Flat{}, w, err
	}
	res, err := assemble(Union, pieces, NonZero, NonZero)
	return res, w, err
}

func assemble(op Op, pieces []piece, ra, rb Rule) (geom.Flat, error) {
	inside := func(w [2]int32) bool {
		ia := inRule(w[0], ra)
		ib := inRule(w[1], rb)
		switch op {
		case Union:
			return ia || ib
		case Intersect:
			return ia && ib
		case Subtract:
			return ia && !ib
		}
		return ia != ib
	}
	if err := sweep(pieces); err != nil {
		return geom.Flat{}, err
	}
	return link(pieces, inside), nil
}

func inRule(w int32, r Rule) bool {
	if r == EvenOdd {
		return w&1 != 0
	}
	return w != 0
}

// Resolve rewrites the region of a as non-overlapping polygons.
func Resolve(a *geom.Flat, r Rule) (geom.Flat, error) {
	return Do(Union, a, r, nil, NonZero)
}

// UnionAll merges any number of regions, each read under its own rule. Each
// one is resolved first, so a path wound the other way or with holes does
// not cancel its neighbours.
func UnionAll(list []*geom.Flat, rules []Rule) (geom.Flat, error) {
	var all geom.Flat
	for i, fl := range list {
		r := NonZero
		if i < len(rules) {
			r = rules[i]
		}
		res, err := Resolve(fl, r)
		if err != nil {
			return geom.Flat{}, err
		}
		off := len(all.Pts) / 2
		all.Pts = append(all.Pts, res.Pts...)
		for _, f := range res.Figs {
			all.Figs = append(all.Figs, geom.Fig{Start: f.Start + off, End: f.End + off, Closed: true})
		}
	}
	// Resolved regions wind alike (interior on the left), so non-zero adds
	// overlaps up instead of cancelling them.
	return Resolve(&all, NonZero)
}

// ---------------------------------------------------------------- snap rounding

type hotSet struct {
	pts   []pt
	shift uint
	minX  int64
	minY  int64
	head  map[uint64]int32
	next  []int32
}

func (h *hotSet) key(cx, cy int64) uint64 { return uint64(cx)<<32 | uint64(cy)&0xffffffff }

func snapRound(segs []seg, most budget) ([]piece, Work, error) {
	// 1. crossings of input edges, rounded to the grid, join the vertices as hot pixels
	var tests int64
	cross, err := crossings(segs, &tests, min(most.crossings, MaxPieces), min(most.tests, MaxTests))
	if err != nil {
		return nil, Work{len(cross), tests}, err
	}
	all := make([]pt, 0, 2*len(segs)+len(cross))
	for _, s := range segs {
		all = append(all, s.a, s.b)
	}
	all = append(all, cross...)
	slices.SortFunc(all, func(p, q pt) int {
		switch {
		case less(p, q):
			return -1
		case less(q, p):
			return 1
		}
		return 0
	})
	hot := all[:0]
	for i, p := range all {
		if i == 0 || p != all[i-1] {
			hot = append(hot, p)
		}
	}
	hs := newHotSet(hot)

	// 2. each edge becomes the polyline through the hot pixels it touches
	var pieces []piece
	var hits []pt
	var keys []i128
	idx := make([]int, 0, 16)
	for _, s := range segs {
		hits = hits[:0]
		hs.forCandidates(s, func(h pt) bool {
			tests++
			if h != s.a && h != s.b && hitsPixel(s, h) {
				hits = append(hits, h)
			}
			return true
		})
		if tests > min(most.tests, MaxTests) {
			return nil, Work{len(cross), tests}, ErrLimit
		}
		// order along the edge by the projection of the centres
		dx, dy := s.b.x-s.a.x, s.b.y-s.a.y
		if len(hits) > 1 {
			keys = keys[:0]
			idx = idx[:0]
			for i, h := range hits {
				keys = append(keys, mul128(h.x-s.a.x, dx).add(mul128(h.y-s.a.y, dy)))
				idx = append(idx, i)
			}
			sort.Slice(idx, func(i, j int) bool {
				c := keys[idx[i]].cmp(keys[idx[j]])
				if c != 0 {
					return c < 0
				}
				return less(hits[idx[i]], hits[idx[j]])
			})
			sorted := make([]pt, len(hits))
			for i, k := range idx {
				sorted[i] = hits[k]
			}
			copy(hits, sorted)
		}
		prev := s.a
		emit := func(q pt) {
			if q == prev {
				return
			}
			p := piece{a: prev, b: q}
			d := int32(s.d)
			if less(q, prev) {
				p.a, p.b = q, prev
				d = -d
			}
			p.delta[s.op] = d
			pieces = append(pieces, p)
			prev = q
		}
		for _, h := range hits {
			emit(h)
		}
		emit(s.b)
		if len(pieces) > MaxPieces {
			return nil, Work{len(cross), tests}, ErrLimit
		}
	}

	// 3. merge coincident pieces, summing their winding changes
	slices.SortFunc(pieces, func(p, q piece) int {
		switch {
		case less(p.a, q.a):
			return -1
		case less(q.a, p.a):
			return 1
		case less(p.b, q.b):
			return -1
		case less(q.b, p.b):
			return 1
		}
		return 0
	})
	out := pieces[:0]
	for _, p := range pieces {
		if n := len(out); n > 0 && out[n-1].a == p.a && out[n-1].b == p.b {
			out[n-1].delta[0] += p.delta[0]
			out[n-1].delta[1] += p.delta[1]
			continue
		}
		out = append(out, p)
	}
	pieces = out[:0]
	for _, p := range out {
		if p.delta[0] != 0 || p.delta[1] != 0 {
			pieces = append(pieces, p)
		}
	}
	return pieces, Work{len(cross), tests}, nil
}

func newHotSet(hot []pt) *hotSet {
	h := &hotSet{pts: hot, head: make(map[uint64]int32, len(hot)), next: make([]int32, len(hot))}
	minX, minY := hot[0].x, hot[0].y
	maxX, maxY := minX, minY
	for _, p := range hot {
		minX, maxX = min(minX, p.x), max(maxX, p.x)
		minY, maxY = min(minY, p.y), max(maxY, p.y)
	}
	h.minX, h.minY = minX, minY
	ext := max(maxX-minX, maxY-minY)
	want := int64(32 + 2*math.Sqrt(float64(len(hot))))
	h.shift = 8
	for ext>>h.shift > want {
		h.shift++
	}
	for i, p := range hot {
		k := h.key((p.x-minX)>>h.shift, (p.y-minY)>>h.shift)
		if old, ok := h.head[k]; ok {
			h.next[i] = old
		} else {
			h.next[i] = -1
		}
		h.head[k] = int32(i)
	}
	return h
}

// forCandidates calls f for every hot pixel whose square may touch s.
func (h *hotSet) forCandidates(s seg, f func(pt) bool) {
	const margin = 2
	xmin := min(s.a.x, s.b.x) - margin
	xmax := max(s.a.x, s.b.x) + margin
	cs := int64(1) << h.shift
	c0 := (xmin - h.minX) >> h.shift
	c1 := (xmax - h.minX) >> h.shift
	if c0 < 0 {
		c0 = 0
	}
	dx := s.b.x - s.a.x
	dy := s.b.y - s.a.y
	for c := c0; c <= c1; c++ {
		lo := max(h.minX+c*cs-margin, xmin)
		hi := min(h.minX+(c+1)*cs+margin, xmax)
		if lo > hi {
			continue
		}
		var ylo, yhi float64
		if dx == 0 {
			ylo, yhi = float64(s.a.y), float64(s.b.y)
		} else {
			y1 := float64(s.a.y) + float64(lo-s.a.x)*float64(dy)/float64(dx)
			y2 := float64(s.a.y) + float64(hi-s.a.x)*float64(dy)/float64(dx)
			ylo, yhi = math.Min(y1, y2), math.Max(y1, y2)
			ylo, yhi = math.Max(ylo, float64(s.a.y)), math.Min(yhi, float64(s.b.y))
		}
		ylo -= margin
		yhi += margin
		r0 := int64(math.Floor((ylo - float64(h.minY)) / float64(cs)))
		r1 := int64(math.Floor((yhi - float64(h.minY)) / float64(cs)))
		if r0 < 0 {
			r0 = 0
		}
		for r := r0; r <= r1; r++ {
			i, ok := h.head[h.key(c, r)]
			if !ok {
				continue
			}
			for ; i >= 0; i = h.next[i] {
				if !f(h.pts[i]) {
					return
				}
			}
		}
	}
}

// hitsPixel reports whether the closed square of side 1 around grid point h
// meets the edge s. Coordinates are doubled so the corners are integers.
func hitsPixel(s seg, h pt) bool {
	// bounding boxes (doubled): the square is [2h-1, 2h+1]
	if max(s.a.x, s.b.x)*2 < 2*h.x-1 || min(s.a.x, s.b.x)*2 > 2*h.x+1 {
		return false
	}
	if max(s.a.y, s.b.y)*2 < 2*h.y-1 || min(s.a.y, s.b.y)*2 > 2*h.y+1 {
		return false
	}
	a := pt{2 * s.a.x, 2 * s.a.y}
	b := pt{2 * s.b.x, 2 * s.b.y}
	pos, neg := false, false
	for _, c := range [4]pt{{2*h.x - 1, 2*h.y - 1}, {2*h.x + 1, 2*h.y - 1}, {2*h.x + 1, 2*h.y + 1}, {2*h.x - 1, 2*h.y + 1}} {
		switch orient(a, b, c) {
		case 1:
			pos = true
		case -1:
			neg = true
		default:
			return true
		}
	}
	return pos && neg
}

// crossings finds the proper crossings of the input edges and returns them
// rounded to the grid. Touching edges need no entry: the touching vertex is
// already a hot pixel.
func crossings(segs []seg, tests *int64, maxCross int, maxTests int64) ([]pt, error) {
	order := make([]int32, len(segs))
	for i := range order {
		order[i] = int32(i)
	}
	slices.SortFunc(order, func(i, j int32) int {
		a, b := segs[i].a.y, segs[j].a.y
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		}
		return 0
	})
	var out []pt
	active := make([]int32, 0, 64)
	for _, si := range order {
		s := &segs[si]
		w := 0
		for _, ti := range active {
			if segs[ti].b.y >= s.a.y {
				active[w] = ti
				w++
			}
		}
		active = active[:w]
		sxmin, sxmax := min(s.a.x, s.b.x), max(s.a.x, s.b.x)
		for _, ti := range active {
			t := &segs[ti]
			if max(t.a.x, t.b.x) < sxmin || min(t.a.x, t.b.x) > sxmax {
				continue
			}
			*tests++
			if p, ok := properCrossing(s, t); ok {
				out = append(out, p)
				if len(out) > maxCross {
					return out, ErrLimit
				}
			}
		}
		if *tests > maxTests {
			return out, ErrLimit
		}
		active = append(active, si)
	}
	return out, nil
}

// properCrossing returns the grid point nearest the crossing of s and t when
// they cross at a point interior to both.
func properCrossing(s, t *seg) (pt, bool) {
	o1 := orient(s.a, s.b, t.a)
	o2 := orient(s.a, s.b, t.b)
	if o1 == 0 || o2 == 0 || o1 == o2 {
		return pt{}, false
	}
	o3 := orient(t.a, t.b, s.a)
	o4 := orient(t.a, t.b, s.b)
	if o3 == 0 || o4 == 0 || o3 == o4 {
		return pt{}, false
	}
	// p + r*u with u = cross(q-p, v) / cross(r, v)
	rx, ry := s.b.x-s.a.x, s.b.y-s.a.y
	vx, vy := t.b.x-t.a.x, t.b.y-t.a.y
	qx, qy := t.a.x-s.a.x, t.a.y-s.a.y
	den := mul128(rx, vy).sub(mul128(ry, vx))
	num := mul128(qx, vy).sub(mul128(qy, vx))
	u := num.float() / den.float()
	fx := float64(s.a.x) + float64(rx)*u
	fy := float64(s.a.y) + float64(ry)*u
	var p pt
	if nearlyHalf(fx) || nearlyHalf(fy) || math.Abs(fx) > 1<<50 {
		nb, db := num.big(), den.big()
		bx := new(bigInt).Mul(bigFrom(rx), nb)
		bx.Add(bx, new(bigInt).Mul(bigFrom(s.a.x), db))
		by := new(bigInt).Mul(bigFrom(ry), nb)
		by.Add(by, new(bigInt).Mul(bigFrom(s.a.y), db))
		p = pt{roundDiv(bx, db), roundDiv(by, db)}
	} else {
		p = pt{int64(math.Floor(fx + 0.5)), int64(math.Floor(fy + 0.5))}
	}
	return p, true
}
