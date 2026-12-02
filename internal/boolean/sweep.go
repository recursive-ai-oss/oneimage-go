package boolean

import (
	"math/big"
	"slices"
	"sort"

	"recursiveai.org/go/oneimage/internal/geom"
)

type bigInt = big.Int

func bigFrom(v int64) *big.Int { return big.NewInt(v) }

// sweep gives every piece the winding numbers of both operands on its two
// sides. Pieces never cross, so the order of the active pieces along the
// sweep line only changes at vertices; a new piece is placed by testing its
// top point against the active ones.
func sweep(pieces []piece) error {
	n := len(pieces)
	ends := make([]int32, n)
	for i := range ends {
		ends[i] = int32(i)
	}
	slices.SortFunc(ends, func(i, j int32) int {
		switch {
		case less(pieces[i].b, pieces[j].b):
			return -1
		case less(pieces[j].b, pieces[i].b):
			return 1
		}
		return 0
	})
	active := make([]int32, 0, 64)
	si, ei := 0, 0
	for si < n || ei < n {
		var p pt
		switch {
		case si >= n:
			p = pieces[ends[ei]].b
		case ei >= n:
			p = pieces[si].a
		default:
			p = pieces[ends[ei]].b
			if less(pieces[si].a, p) {
				p = pieces[si].a
			}
		}
		// pieces ending here leave
		for ei < n && pieces[ends[ei]].b == p {
			id := ends[ei]
			for k, a := range active {
				if a == id {
					active = slices.Delete(active, k, k+1)
					break
				}
			}
			ei++
		}
		// pieces starting here enter, left to right by direction
		sj := si
		for sj < n && pieces[sj].a == p {
			sj++
		}
		if sj > si {
			group := make([]int32, 0, sj-si)
			for k := si; k < sj; k++ {
				group = append(group, int32(k))
			}
			if len(group) > 1 {
				sort.Slice(group, func(i, j int) bool {
					return orient(p, pieces[group[j]].b, pieces[group[i]].b) > 0
				})
			}
			pos := sort.Search(len(active), func(k int) bool {
				e := &pieces[active[k]]
				return orient(e.a, e.b, p) > 0
			})
			var w [2]int32
			if pos > 0 {
				w = pieces[active[pos-1]].wr
			}
			for _, id := range group {
				pc := &pieces[id]
				pc.wl = w
				w[0] += pc.delta[0]
				w[1] += pc.delta[1]
				pc.wr = w
			}
			active = slices.Insert(active, pos, group...)
			si = sj
		}
	}
	return nil
}

type dedge struct {
	from, to pt
	used     bool
}

// link keeps the pieces that separate inside from outside, directs them with
// the interior on the left, and chains them into closed contours.
func link(pieces []piece, inside func([2]int32) bool) geom.Flat {
	var ds []dedge
	for i := range pieces {
		p := &pieces[i]
		il, ir := inside(p.wl), inside(p.wr)
		if il == ir {
			continue
		}
		if il {
			ds = append(ds, dedge{from: p.a, to: p.b})
		} else {
			ds = append(ds, dedge{from: p.b, to: p.a})
		}
	}
	slices.SortFunc(ds, func(x, y dedge) int {
		switch {
		case less(x.from, y.from):
			return -1
		case less(y.from, x.from):
			return 1
		case less(x.to, y.to):
			return -1
		case less(y.to, x.to):
			return 1
		}
		return 0
	})
	// out(v) is the range of ds starting at v
	outRange := func(v pt) (int, int) {
		lo := sort.Search(len(ds), func(i int) bool { return !less(ds[i].from, v) })
		hi := lo
		for hi < len(ds) && ds[hi].from == v {
			hi++
		}
		return lo, hi
	}
	var res geom.Flat
	var contour []pt
	for si := range ds {
		if ds[si].used {
			continue
		}
		start := ds[si].from
		contour = contour[:0]
		cur := si
		for {
			ds[cur].used = true
			contour = append(contour, ds[cur].from)
			v := ds[cur].to
			lo, hi := outRange(v)
			best := -1
			for k := lo; k < hi; k++ {
				if ds[k].used && !(v == start && k == si) {
					continue
				}
				if best < 0 || turnsBefore(ds[cur].from, v, ds[k].to, ds[best].to) {
					best = k
				}
			}
			if best < 0 || best == si {
				break
			}
			cur = best
		}
		contour = simplify(contour)
		if len(contour) < 3 {
			continue
		}
		start32 := len(res.Pts) / 2
		for _, p := range contour {
			res.Pts = append(res.Pts, float64(p.x)/Grid, float64(p.y)/Grid)
		}
		res.Figs = append(res.Figs, geom.Fig{Start: start32, End: len(res.Pts) / 2, Closed: true})
	}
	return res
}

// turnsBefore reports whether leaving v towards w1 comes before leaving
// towards w2, when going round v from the direction back along the incoming
// edge (u to v) through the interior side. Choosing the first one keeps
// regions that only touch at v apart.
func turnsBefore(u, v, w1, w2 pt) bool {
	bx, by := u.x-v.x, u.y-v.y
	h := func(w pt) int {
		dx, dy := w.x-v.x, w.y-v.y
		c := crossSign(bx, by, dx, dy)
		switch {
		case c < 0:
			return 0
		case c == 0:
			if mul128(bx, dx).add(mul128(by, dy)).sign() < 0 {
				return 1
			}
			return 3
		}
		return 2
	}
	h1, h2 := h(w1), h(w2)
	if h1 != h2 {
		return h1 < h2
	}
	return crossSign(w1.x-v.x, w1.y-v.y, w2.x-v.x, w2.y-v.y) < 0
}

// simplify drops vertices that lie on the straight line between their
// neighbours and repeated vertices.
func simplify(c []pt) []pt {
	for changed := true; changed && len(c) >= 3; {
		changed = false
		out := c[:0:0]
		n := len(c)
		for i := 0; i < n; i++ {
			p, q, r := c[(i+n-1)%n], c[i], c[(i+1)%n]
			if q == p || (crossSign(q.x-p.x, q.y-p.y, r.x-q.x, r.y-q.y) == 0 &&
				mul128(q.x-p.x, r.x-q.x).add(mul128(q.y-p.y, r.y-q.y)).sign() > 0) {
				changed = true
				continue
			}
			out = append(out, q)
		}
		c = out
	}
	return c
}
