// Package shape holds the pieces of drawing a filled or stroked shape that
// do not depend on the pixmap: turning a path into the merged outline that is
// rasterised, and the arithmetic that lays a solid colour over 8-bit pixels.
// The drawing engine and the metafile renderer share them, so a shape that
// is prepared once and painted in several places gives the pixels a direct
// draw would.
package shape

import (
	"math"
	"sort"

	"recursiveai.org/go/oneimage/internal/boolean"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/par"
)

// Resolve is boolean.Resolve under the non-zero rule, done separately for
// each group of contours whose bounding boxes touch: contours of different
// groups cannot meet, so the union of the whole is the union of the groups,
// and the groups are independent work (every dash of a dashed line is
// usually a group of its own).
func Resolve(fl *geom.Flat, workers int) (geom.Flat, error) {
	return resolveGroups(fl, workers, resolveNonZero)
}

// ResolveStroke is Resolve for a stroke outline: a group that crosses itself
// too often fails early (see boolean.ResolveStroke) and the caller fills the
// outline as it is.
func ResolveStroke(fl *geom.Flat, workers int) (geom.Flat, error) {
	return resolveGroups(fl, workers, func(a *geom.Flat) (geom.Flat, error) {
		res, _, err := boolean.ResolveStroke(a)
		return res, err
	})
}

func resolveNonZero(a *geom.Flat) (geom.Flat, error) { return boolean.Resolve(a, boolean.NonZero) }

func resolveGroups(fl *geom.Flat, workers int, resolve func(*geom.Flat) (geom.Flat, error)) (geom.Flat, error) {
	n := len(fl.Figs)
	if n < 8 {
		return resolveOne(fl, resolve)
	}
	type box struct{ x0, y0, x1, y1 float64 }
	boxes := make([]box, n)
	for i, f := range fl.Figs {
		b := box{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		p := fl.Points(f)
		for k := 0; k+1 < len(p); k += 2 {
			b.x0, b.x1 = math.Min(b.x0, p[k]), math.Max(b.x1, p[k])
			b.y0, b.y1 = math.Min(b.y0, p[k+1]), math.Max(b.y1, p[k+1])
		}
		boxes[i] = b
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return boxes[order[a]].x0 < boxes[order[b]].x0 })
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	var active []int
	for _, i := range order {
		bi := boxes[i]
		keep := active[:0]
		for _, a := range active {
			ba := boxes[a]
			if ba.x1 < bi.x0 {
				continue
			}
			keep = append(keep, a)
			if ba.y1 >= bi.y0 && ba.y0 <= bi.y1 {
				parent[find(a)] = find(i)
			}
		}
		active = append(keep, i)
	}
	// Groups in order of their first contour.
	groupOf := map[int]int{}
	var groups [][]int
	for i := 0; i < n; i++ {
		r := find(i)
		g, ok := groupOf[r]
		if !ok {
			g = len(groups)
			groupOf[r] = g
			groups = append(groups, nil)
		}
		groups[g] = append(groups[g], i)
	}
	if len(groups) == 1 {
		return resolveOne(fl, resolve)
	}
	results := make([]geom.Flat, len(groups))
	errs := make([]error, len(groups))
	par.Rows(workers, len(groups), int64(len(fl.Pts))*64, func(lo, hi int) {
		for g := lo; g < hi; g++ {
			var sub geom.Flat
			for _, i := range groups[g] {
				f := fl.Figs[i]
				start := len(sub.Pts) / 2
				sub.Pts = append(sub.Pts, fl.Points(f)...)
				sub.Figs = append(sub.Figs, geom.Fig{Start: start, End: len(sub.Pts) / 2, Closed: f.Closed})
			}
			results[g], errs[g] = resolveOne(&sub, resolve)
		}
	})
	var out geom.Flat
	for g := range results {
		if errs[g] != nil {
			return geom.Flat{}, errs[g]
		}
		off := len(out.Pts) / 2
		out.Pts = append(out.Pts, results[g].Pts...)
		for _, f := range results[g].Figs {
			out.Figs = append(out.Figs, geom.Fig{Start: f.Start + off, End: f.End + off, Closed: f.Closed})
		}
	}
	return out, nil
}

// resolveOne merges the contours of one group: untouching simple contours
// need no sweep.
func resolveOne(fl *geom.Flat, resolve func(*geom.Flat) (geom.Flat, error)) (geom.Flat, error) {
	if res, ok := boolean.ResolveQuick(fl); ok {
		return res, nil
	}
	return resolve(fl)
}
