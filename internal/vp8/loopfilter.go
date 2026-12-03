package vp8

// Loop filter (RFC 6386 section 15). It runs over the whole frame after
// reconstruction, macroblock by macroblock in raster order: left edge, inner
// vertical edges, top edge, inner horizontal edges.

// applyLoopFilter filters a reconstructed frame in place.
func applyLoopFilter(workers int, f *Frame, mbw, mbh int, filters []mbFilter, simple bool) {
	wavefront(workers, mbw, mbh, func(mx, my int) {
		filterMB(f, mbw, mx, my, filters, simple)
	})
}

// sampledRow reports whether macroblock row my belongs to the sample taken at
// the given step.
func sampledRow(my, step int) bool { return my%step == step/2 }

// applyLoopFilterRows filters only the sampled macroblock rows, in order.
func applyLoopFilterRows(f *Frame, mbw, mbh int, filters []mbFilter, step int) {
	for my := 0; my < mbh; my++ {
		if sampledRow(my, step) {
			for mx := 0; mx < mbw; mx++ {
				filterMB(f, mbw, mx, my, filters, false)
			}
		}
	}
}

// filterMB filters the edges of one macroblock.
func filterMB(f *Frame, mbw, mx, my int, filters []mbFilter, simple bool) {
	ys, cs := f.YStride, f.UVStride
	flt := filters[my*mbw+mx]
	if flt.limit == 0 {
		return
	}
	limit, il, hev := int(flt.limit), int(flt.ilevel), int(flt.hev)
	mbLim := limit + 4
	yo := my*16*ys + mx*16
	co := my*8*cs + mx*8
	if simple {
		if mx > 0 {
			simpleEdge(f.Y, yo, 1, ys, 16, mbLim)
		}
		if flt.inner {
			for k := 4; k < 16; k += 4 {
				simpleEdge(f.Y, yo+k, 1, ys, 16, limit)
			}
		}
		if my > 0 {
			simpleEdge(f.Y, yo, ys, 1, 16, mbLim)
		}
		if flt.inner {
			for k := 4; k < 16; k += 4 {
				simpleEdge(f.Y, yo+k*ys, ys, 1, 16, limit)
			}
		}
		return
	}
	if mx > 0 {
		normalEdge(f.Y, yo, 1, ys, 16, mbLim, il, hev, true)
		normalEdge(f.U, co, 1, cs, 8, mbLim, il, hev, true)
		normalEdge(f.V, co, 1, cs, 8, mbLim, il, hev, true)
	}
	if flt.inner {
		for k := 4; k < 16; k += 4 {
			normalEdge(f.Y, yo+k, 1, ys, 16, limit, il, hev, false)
		}
		normalEdge(f.U, co+4, 1, cs, 8, limit, il, hev, false)
		normalEdge(f.V, co+4, 1, cs, 8, limit, il, hev, false)
	}
	if my > 0 {
		normalEdge(f.Y, yo, ys, 1, 16, mbLim, il, hev, true)
		normalEdge(f.U, co, cs, 1, 8, mbLim, il, hev, true)
		normalEdge(f.V, co, cs, 1, 8, mbLim, il, hev, true)
	}
	if flt.inner {
		for k := 4; k < 16; k += 4 {
			normalEdge(f.Y, yo+k*ys, ys, 1, 16, limit, il, hev, false)
		}
		normalEdge(f.U, co+4*cs, cs, 1, 8, limit, il, hev, false)
		normalEdge(f.V, co+4*cs, cs, 1, 8, limit, il, hev, false)
	}
}

func sc(v int) int {
	if v < -128 {
		return -128
	}
	if v > 127 {
		return 127
	}
	return v
}

func iabs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// simpleEdge applies the simple filter along an edge: i indexes q0 of the
// first pixel, step crosses the edge and along moves to the next pixel.
func simpleEdge(pl []byte, i, step, along, n, limit int) {
	for ; n > 0; n, i = n-1, i+along {
		p1, p0, q0, q1 := int(pl[i-2*step]), int(pl[i-step]), int(pl[i]), int(pl[i+step])
		if iabs(p0-q0)*2+iabs(p1-q1)>>1 > limit {
			continue
		}
		a := sc(sc(p1-q1) + 3*(q0-p0))
		b := sc(a+3) >> 3
		a = sc(a+4) >> 3
		pl[i] = byte(sc(q0-128-a) + 128)
		pl[i-step] = byte(sc(p0-128+b) + 128)
	}
}

// normalEdge applies the normal filter (macroblock edge or subblock edge).
func normalEdge(pl []byte, i, step, along, n, edgeLim, interior, hevT int, mbEdge bool) {
	for ; n > 0; n, i = n-1, i+along {
		p3, p2, p1, p0 := int(pl[i-4*step]), int(pl[i-3*step]), int(pl[i-2*step]), int(pl[i-step])
		q0, q1, q2, q3 := int(pl[i]), int(pl[i+step]), int(pl[i+2*step]), int(pl[i+3*step])
		if iabs(p0-q0)*2+iabs(p1-q1)>>1 > edgeLim {
			continue
		}
		if iabs(p3-p2) > interior || iabs(p2-p1) > interior || iabs(p1-p0) > interior ||
			iabs(q1-q0) > interior || iabs(q2-q1) > interior || iabs(q3-q2) > interior {
			continue
		}
		hev := iabs(p1-p0) > hevT || iabs(q1-q0) > hevT
		P2, P1, P0, Q0, Q1, Q2 := p2-128, p1-128, p0-128, q0-128, q1-128, q2-128
		if mbEdge && !hev {
			w := sc(sc(P1-Q1) + 3*(Q0-P0))
			a := sc((27*w + 63) >> 7)
			pl[i] = byte(sc(Q0-a) + 128)
			pl[i-step] = byte(sc(P0+a) + 128)
			a = sc((18*w + 63) >> 7)
			pl[i+step] = byte(sc(Q1-a) + 128)
			pl[i-2*step] = byte(sc(P1+a) + 128)
			a = sc((9*w + 63) >> 7)
			pl[i+2*step] = byte(sc(Q2-a) + 128)
			pl[i-3*step] = byte(sc(P2+a) + 128)
			continue
		}
		// Outer taps are used on macroblock edges and where the edge has high
		// edge variance; otherwise only the two centre pixels move.
		a := 3 * (Q0 - P0)
		if hev {
			a += sc(P1 - Q1)
		}
		a = sc(a)
		b := sc(a+3) >> 3
		a = sc(a+4) >> 3
		pl[i] = byte(sc(Q0-a) + 128)
		pl[i-step] = byte(sc(P0+b) + 128)
		if !mbEdge && !hev {
			a = (a + 1) >> 1
			pl[i+step] = byte(sc(Q1-a) + 128)
			pl[i-2*step] = byte(sc(P1+a) + 128)
		}
	}
}
