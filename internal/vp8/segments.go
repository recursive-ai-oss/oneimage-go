package vp8

import "sort"

// assignSegments groups macroblocks by activity with a one-dimensional
// k-means and gives each group its own quantizer index: busy groups a higher
// (coarser) one, flat groups a lower one, spread by SNS.
func (e *encoder) assignSegments(base int) {
	n := e.mbw * e.mbh
	e.seg = make([]uint8, n)
	k := e.opt.Segments
	if k < 1 {
		k = 1
	}
	if k > 4 {
		k = 4
	}
	if n < 4*k || e.opt.SNS <= 0 {
		k = 1
	}
	e.nseg = k
	for s := range e.qs {
		e.qs[s] = newQuantSet(base)
	}
	if k == 1 {
		return
	}
	act := make([]int, n)
	// Each macroblock's activity depends only on the source, so rows of
	// macroblocks are measured side by side.
	parallelRows(e.opt.Workers, e.mbh, n*1024, func(lo, hi int) {
		for my := lo; my < hi; my++ {
			for mx := 0; mx < e.mbw; mx++ {
				act[my*e.mbw+mx] = e.activity(mx, my)
			}
		}
	})
	sorted := append([]int(nil), act...)
	sort.Ints(sorted)
	centers := make([]int, k)
	for s := range centers {
		centers[s] = sorted[(2*s+1)*n/(2*k)]
	}
	for it := 0; it < 8; it++ {
		sum := make([]int, k)
		cnt := make([]int, k)
		for _, a := range act {
			s := nearest(centers, a)
			sum[s] += a
			cnt[s]++
		}
		for s := range centers {
			if cnt[s] > 0 {
				centers[s] = sum[s] / cnt[s]
			}
		}
	}
	// Order segments by centre so segment 0 is the flattest.
	order := make([]int, k)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return centers[order[a]] < centers[order[b]] })
	rank := make([]uint8, k)
	for r, s := range order {
		rank[s] = uint8(r)
	}
	for i, a := range act {
		e.seg[i] = rank[nearest(centers, a)]
	}
	// Quantizer offsets: -spread .. +spread across the ranks.
	spread := (e.opt.SNS*base*2 + 500) / 1000
	for r := 0; r < k; r++ {
		d := 0
		if k > 1 {
			d = -spread + 2*spread*r/(k-1)
		}
		e.qs[r] = newQuantSet(clampQ(base + d))
	}
}

func nearest(centers []int, a int) int {
	best, bd := 0, 1<<62
	for s, c := range centers {
		d := a - c
		if d < 0 {
			d = -d
		}
		if d < bd {
			best, bd = s, d
		}
	}
	return best
}

// activity measures how much detail a macroblock has: the summed magnitude
// of the AC coefficients of its luma blocks.
func (e *encoder) activity(mx, my int) int {
	src, ss := e.srcY(mx, my)
	total := 0
	for j := 0; j < 16; j++ {
		var res, co [16]int
		for r := 0; r < 4; r++ {
			for c := 0; c < 4; c++ {
				res[4*r+c] = int(src[((j>>2)*4+r)*ss+(j&3)*4+c])
			}
		}
		fdct(&res, &co)
		for i := 1; i < 16; i++ {
			v := co[i]
			if v < 0 {
				v = -v
			}
			total += v
		}
	}
	return total
}
