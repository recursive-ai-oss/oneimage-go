package vp8

// Frame assembly: loop filter choice, probability statistics and the two
// partitions (RFC 6386 sections 9 and 19).

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

// tokSink counts the decisions of the token stream for the probability
// statistics and records them, so the partition can be written once the final
// probabilities are known without walking the levels again.
//
// A record is idx<<1|bit for a decision coded with probs[idx] (idx below
// 1056), or tokFixed|prob<<1|bit for one with a fixed probability.
type tokSink struct {
	stats *[1056][2]uint32
	rec   []uint16
}

const tokFixed = 0x8000

func (s *tokSink) bit(idx int, p uint8, v int) {
	if idx >= 0 {
		s.stats[idx][v]++
		s.rec = append(s.rec, uint16(idx<<1|v))
	} else {
		s.rec = append(s.rec, tokFixed|uint16(p)<<1|uint16(v))
	}
}

// writeTokens codes recorded decisions with the final probabilities.
func writeTokens(w *boolWriter, probs *[1056]uint8, rec []uint16) {
	for _, t := range rec {
		if t&tokFixed == 0 {
			w.bit(probs[t>>1], int(t&1))
		} else {
			w.bit(uint8(t>>1), int(t&1))
		}
	}
}

// emitBlock writes the tokens of one block (section 13) and reports whether
// it holds any level at or after first.
func emitBlock(s *tokSink, probs *[1056]uint8, lv *[16]int16, btype, first int, ctx uint8) uint8 {
	last := -1
	for i := 15; i >= first; i-- {
		if lv[i] != 0 {
			last = i
			break
		}
	}
	i := first
	for i < 16 {
		base := ((btype*8+int(coefBnd[i]))*3 + int(ctx)) * 11
		if i > last {
			s.bit(base, probs[base], 0)
			break
		}
		s.bit(base, probs[base], 1)
		for lv[i] == 0 {
			s.bit(base+1, probs[base+1], 0)
			i++
			base = ((btype*8 + int(coefBnd[i])) * 3) * 11
		}
		s.bit(base+1, probs[base+1], 1)
		v := int(lv[i])
		neg := v < 0
		if neg {
			v = -v
		}
		nctx := uint8(2)
		if v == 1 {
			s.bit(base+2, probs[base+2], 0)
			nctx = 1
		} else {
			s.bit(base+2, probs[base+2], 1)
			if v <= 4 {
				s.bit(base+3, probs[base+3], 0)
				if v == 2 {
					s.bit(base+4, probs[base+4], 0)
				} else {
					s.bit(base+4, probs[base+4], 1)
					s.bit(base+5, probs[base+5], v-3)
				}
			} else if v <= 10 {
				s.bit(base+3, probs[base+3], 1)
				s.bit(base+6, probs[base+6], 0)
				if v <= 6 {
					s.bit(base+7, probs[base+7], 0)
					s.bit(-1, 159, v-5)
				} else {
					s.bit(base+7, probs[base+7], 1)
					s.bit(-1, 165, (v-7)>>1)
					s.bit(-1, 145, (v-7)&1)
				}
			} else {
				s.bit(base+3, probs[base+3], 1)
				s.bit(base+6, probs[base+6], 1)
				cat := 2
				switch {
				case v >= catBase[5]:
					cat = 5
				case v >= catBase[4]:
					cat = 4
				case v >= catBase[3]:
					cat = 3
				}
				b1, b0 := (cat-2)>>1, (cat-2)&1
				s.bit(base+8, probs[base+8], b1)
				s.bit(base+9+b1, probs[base+9+b1], b0)
				extra := v - catBase[cat]
				n := len(catProbs[cat])
				for k, pr := range catProbs[cat] {
					s.bit(-1, pr, extra>>uint(n-1-k)&1)
				}
			}
		}
		if neg {
			s.bit(-1, 128, 1)
		} else {
			s.bit(-1, 128, 0)
		}
		i++
		ctx = nctx
		if i < 16 {
			continue
		}
	}
	if last >= first {
		return 1
	}
	return 0
}

// emitTokens walks every macroblock in order, writing or counting tokens.
// emitMBTokens records and counts the tokens of one macroblock. an and ln hold
// the "has levels" flags of the blocks above and to the left, and are updated
// for the macroblocks that follow.
func emitMBTokens(s *tokSink, probs *[1056]uint8, mb *encMB, an, ln *[9]uint8, useSkip bool) {
	hasY2 := mb.ymode != bPred
	if useSkip && mb.empty {
		for k := 0; k < 8; k++ {
			an[k], ln[k] = 0, 0
		}
		if hasY2 {
			an[8], ln[8] = 0, 0
		}
		return
	}
	first, btype := 0, 3
	if hasY2 {
		v := emitBlock(s, probs, &mb.lv[24], 1, 0, an[8]+ln[8])
		an[8], ln[8] = v, v
		first, btype = 1, 0
	}
	for j := 0; j < 16; j++ {
		bx, by := j&3, j>>2
		v := emitBlock(s, probs, &mb.lv[j], btype, first, an[bx]+ln[by])
		an[bx], ln[by] = v, v
	}
	for pl := 0; pl < 2; pl++ {
		for j := 0; j < 4; j++ {
			ai, li := 4+pl*2+j&1, 4+pl*2+j>>1
			v := emitBlock(s, probs, &mb.lv[16+pl*4+j], 2, 0, an[ai]+ln[li])
			an[ai], ln[li] = v, v
		}
	}
}

// chooseFilter picks the loop filter level that gives the best PSNR on the
// reconstruction, unless the options fix it.
func (e *encoder) chooseFilter() (int, bool) {
	if e.opt.FilterStrength >= 0 && e.opt.FilterStrength != autoFilter {
		return e.opt.FilterStrength * 63 / 100, false
	}
	// Every level is judged on its own copy of the frame, so the levels of
	// a round are measured side by side; the winner is then picked in the
	// same order a sequential search would use.
	//
	// Big frames are judged on every step-th macroblock row only: a row's
	// filtering reads and writes at most four pixel rows above it, so rows
	// that far apart are independent, and the sample ranks the levels as the
	// whole frame does for a fraction of the work.
	step := e.filterStep()
	// Each level of a round works in its own slot's planes, which the next
	// round reuses. Only the sampled strips are copied (the filter reads up
	// to four pixel rows above a macroblock row), so the stale rest is never
	// read.
	type slotPlanes struct{ y, u, v []byte }
	slots := make([]slotPlanes, 8)
	sse := func(slot, level int) float64 {
		filters := make([]mbFilter, len(e.mbs))
		for i := range e.mbs {
			mb := &e.mbs[i]
			filters[i] = makeFilter(level, e.opt.Sharpness, mb.ymode == bPred || mb.nonzero)
		}
		sp := &slots[slot]
		if sp.y == nil {
			sp.y, sp.u, sp.v = make([]byte, len(e.f.Y)), make([]byte, len(e.f.U)), make([]byte, len(e.f.V))
		}
		f := *e.f
		f.Y, f.U, f.V = sp.y, sp.u, sp.v
		copyStrips := func(dst, src []byte, stride, mbRows int) {
			for my := 0; my*mbRows*stride < len(src); my++ {
				if step == 1 || sampledRow(my, step) {
					lo, hi := max(0, my*mbRows-4)*stride, min(len(src), (my+1)*mbRows*stride)
					copy(dst[lo:hi], src[lo:hi])
				}
			}
		}
		copyStrips(f.Y, e.f.Y, f.YStride, 16)
		copyStrips(f.U, e.f.U, f.UVStride, 8)
		copyStrips(f.V, e.f.V, f.UVStride, 8)
		if level > 0 {
			if step == 1 {
				applyLoopFilter(e.opt.Workers, &f, e.mbw, e.mbh, filters, false)
			} else {
				applyLoopFilterRows(&f, e.mbw, e.mbh, filters, step)
			}
		}
		return e.errorOf(&f, step)
	}
	round := func(levels []int) []float64 {
		if step > 1 {
			return e.sampledErrors(levels, step)
		}
		out := make([]float64, len(levels))
		if e.opt.Workers == 1 {
			for i, l := range levels {
				out[i] = sse(i, l)
			}
			return out
		}
		var wg sync.WaitGroup
		for i, l := range levels {
			wg.Add(1)
			go func() { defer wg.Done(); out[i] = sse(i, l) }()
		}
		wg.Wait()
		return out
	}
	// The best level tracks the quantizer (about two fifths of its index on
	// photographs), so the first round looks around that guess, with level 0
	// as the safe answer for content the filter only hurts.
	levels := e.firstLevels()
	errs := round(levels)
	best, bestErr := 0, errs[0]
	for i := 1; i < len(levels); i++ {
		if errs[i] < bestErr {
			best, bestErr = levels[i], errs[i]
		}
	}
	if best > 0 {
		c := best
		var near []int
		for _, d := range []int{-3, 3, -1, 1} {
			if l := c + d; l >= 1 && l <= 63 {
				near = append(near, l)
			}
		}
		for i, v := range round(near) {
			if v < bestErr {
				best, bestErr = near[i], v
			}
		}
	}
	return best, false
}

// filterStep is the spacing of the macroblock rows the filter search judges
// (1: every row).
func (e *encoder) filterStep() int { return max(1, min(16, e.mbh/6)) }

// firstLevels are the levels of the first round of the search: level 0, and
// around the guess for the best one, which tracks the quantizer (about two
// fifths of its index on photographs).
func (e *encoder) firstLevels() []int {
	guess := e.q0 * 2 / 5
	levels := []int{0}
	for _, l := range []int{guess - 5, guess, guess + 5, guess + 12} {
		if l = min(max(l, 1), 63); l > levels[len(levels)-1] {
			levels = append(levels, l)
		}
	}
	return levels
}

// stripEval measures the loop filter's effect on one sampled macroblock row.
// The row is filtered on a small copy of itself and the four pixel rows above
// it (all the filter reads), so nothing is allocated in proportion to the
// frame. The strip is laid out as macroblock row 1 of a two-row frame, so the
// filter's own indexing finds the rows above at 12..15 (luma) and 4..7
// (chroma).
type stripEval struct {
	lf  Frame
	flt []mbFilter
}

// eval returns the squared error against the source, over the rows from three
// above the macroblock row to its end (the rows errorOf takes), after the
// filter at level has run over macroblock row my of the encoder's frame.
// The sum is an integer, so sums over rows do not depend on their order.
func (se *stripEval) eval(e *encoder, level, my int) int64 {
	ys, cs := e.f.YStride, e.f.UVStride
	lf := &se.lf
	if lf.Y == nil {
		*lf = Frame{Width: e.w, Height: e.h, YStride: ys, UVStride: cs,
			Y: make([]byte, 32*ys), U: make([]byte, 16*cs), V: make([]byte, 16*cs)}
		se.flt = make([]mbFilter, 2*e.mbw)
	}
	copy(lf.Y[12*ys:], e.f.Y[(my*16-4)*ys:(my+1)*16*ys])
	copy(lf.U[4*cs:], e.f.U[(my*8-4)*cs:(my+1)*8*cs])
	copy(lf.V[4*cs:], e.f.V[(my*8-4)*cs:(my+1)*8*cs])
	if level > 0 {
		for mx := 0; mx < e.mbw; mx++ {
			mb := &e.mbs[my*e.mbw+mx]
			se.flt[e.mbw+mx] = makeFilter(level, e.opt.Sharpness, mb.ymode == bPred || mb.nonzero)
		}
		for mx := 0; mx < e.mbw; mx++ {
			filterMB(lf, e.mbw, mx, 1, se.flt, false)
		}
	}
	var s int64
	sq := func(a, b []byte, w, h, as, bs, mbRows int) {
		y0, y1 := my*mbRows-3, min(h, (my+1)*mbRows)
		for y := y0; y < y1; y++ {
			la := (y - my*mbRows + mbRows) * as
			ra := a[la : la+w]
			rb := b[y*bs : y*bs+w]
			rb = rb[:len(ra)]
			var rs int
			for x := range ra {
				d := int(ra[x]) - int(rb[x])
				rs += d * d
			}
			s += int64(rs)
		}
	}
	cw, ch := (e.w+1)>>1, (e.h+1)>>1
	sq(lf.Y, e.src.Y, e.w, e.h, ys, e.src.YStride, 16)
	sq(lf.U, e.src.U, cw, ch, cs, e.src.UVStride, 8)
	sq(lf.V, e.src.V, cw, ch, cs, e.src.UVStride, 8)
	return s
}

// sampledErrors measures, for every level, the squared error of the filtered
// reconstruction over the sampled macroblock rows (see sampledRow). Every
// (level, row) pair is independent work, shared out between goroutines.
func (e *encoder) sampledErrors(levels []int, step int) []float64 {
	var rows []int
	for my := 0; my < e.mbh; my++ {
		if sampledRow(my, step) {
			rows = append(rows, my)
		}
	}
	total := make([]atomic.Int64, len(levels))
	tasks := len(levels) * len(rows)
	var ctr atomic.Int64
	run := func() {
		var se stripEval
		for t := int(ctr.Add(1) - 1); t < tasks; t = int(ctr.Add(1) - 1) {
			li := t / len(rows)
			total[li].Add(se.eval(e, levels[li], rows[t%len(rows)]))
		}
	}
	nw := e.opt.Workers
	if nw < 1 {
		nw = runtime.GOMAXPROCS(0)
	}
	if nw = min(nw, tasks); nw <= 1 {
		run()
	} else {
		var wg sync.WaitGroup
		for i := 0; i < nw; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); run() }()
		}
		wg.Wait()
	}
	out := make([]float64, len(levels))
	for i := range out {
		out[i] = float64(total[i].Load())
	}
	return out
}

// autoFilter is the FilterStrength value that asks for the PSNR search.
const autoFilter = -1

// errorOf is the squared error of f against the source: over the whole frame
// when step is 1, otherwise over the sampled macroblock rows (see
// sampledRow) and the three pixel rows above each that the filter can reach.
func (e *encoder) errorOf(f *Frame, step int) float64 {
	var s float64
	sq := func(a, b []byte, w, h, as, bs, mbRows int) {
		for my := 0; my*mbRows < h; my++ {
			if !sampledRow(my, step) {
				continue
			}
			y0, y1 := max(0, my*mbRows-3), min(h, (my+1)*mbRows)
			for y := y0; y < y1; y++ {
				ra := a[y*as : y*as+w]
				rb := b[y*bs : y*bs+w]
				var rs int
				for x := range ra {
					d := int(ra[x]) - int(rb[x])
					rs += d * d
				}
				s += float64(rs)
			}
		}
	}
	sq(f.Y, e.src.Y, e.w, e.h, f.YStride, e.src.YStride, 16)
	cw, ch := (e.w+1)>>1, (e.h+1)>>1
	sq(f.U, e.src.U, cw, ch, f.UVStride, e.src.UVStride, 8)
	sq(f.V, e.src.V, cw, ch, f.UVStride, e.src.UVStride, 8)
	return s
}

func clampProb(v int) uint8 {
	if v < 1 {
		return 1
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// write produces the frame bytes for the chosen filter level.
func (e *encoder) write(level int, simple bool) ([]byte, error) {
	// Which macroblocks can be skipped.
	skipped := 0
	for i := range e.mbs {
		if e.mbs[i].empty {
			skipped++
		}
	}
	useSkip := skipped > 0
	skipProb := uint8(0)
	if useSkip {
		skipProb = clampProb((len(e.mbs) - skipped) * 256 / len(e.mbs))
	}
	// Token probabilities: count, then update where it pays.
	probs := defaultCoeffProbs
	stats := e.tokStats
	var upd [1056]bool
	for i := range probs {
		c0, c1 := float64(stats[i][0]), float64(stats[i][1])
		if c0+c1 == 0 {
			continue
		}
		np := clampProb(int(math.Round(256 * c0 / (c0 + c1))))
		op := probs[i]
		old := c0*float64(bitCost(op, 0)) + c1*float64(bitCost(op, 1))
		cur := c0*float64(bitCost(np, 0)) + c1*float64(bitCost(np, 1))
		flagGain := float64(bitCost(coeffUpdateProbs[i], 0) - bitCost(coeffUpdateProbs[i], 1) - 8)
		if old-cur+flagGain > 0 && np != op {
			upd[i] = true
			probs[i] = np
		}
	}
	// The token partition needs only the probabilities, so it is written
	// beside the first partition (header and modes).
	var tokens []byte
	var tokDone chan struct{}
	writeTokens := func() {
		tw := newBoolWriter()
		for _, row := range e.tokRows {
			writeTokens(tw, &probs, row)
		}
		tokens = tw.finish()
	}
	if e.opt.Workers != 1 {
		tokDone = make(chan struct{})
		go func() { defer close(tokDone); writeTokens() }()
	}
	// First partition: header and modes.
	bw := newBoolWriter()
	bw.literal(0, 2)
	if e.nseg > 1 {
		bw.flag(true)  // segmentation on
		bw.flag(true)  // update the map
		bw.flag(true)  // update the quantizer and filter data
		bw.flag(false) // deltas from the frame values
		for s := 0; s < 4; s++ {
			d := 0
			if s < e.nseg {
				d = e.qs[s].index - e.q0
			}
			bw.optSigned(d, 7)
		}
		for s := 0; s < 4; s++ {
			bw.optSigned(0, 6)
		}
		for _, p := range e.segProbs() {
			bw.flag(p != 255)
			if p != 255 {
				bw.literal(int(p), 8)
			}
		}
	} else {
		bw.flag(false) // no segments
	}
	bw.flag(simple)
	bw.literal(level, 6)
	bw.literal(e.opt.Sharpness, 3)
	bw.flag(false) // no filter deltas
	bw.literal(0, 2)
	bw.literal(e.q0, 7)
	for i, d := range [5]int{0, 0, 0, uvDCDelta, 0} {
		_ = i
		bw.optSigned(d, 4)
	}
	bw.flag(false)
	for i := range probs {
		if upd[i] {
			bw.bit(coeffUpdateProbs[i], 1)
			bw.literal(int(probs[i]), 8)
		} else {
			bw.bit(coeffUpdateProbs[i], 0)
		}
	}
	bw.flag(useSkip)
	if useSkip {
		bw.literal(int(skipProb), 8)
	}
	e.writeModes(bw, useSkip, skipProb)
	first := bw.finish()
	if tokDone != nil {
		<-tokDone
	} else {
		writeTokens()
	}
	if len(first) >= 1<<19 {
		return nil, ErrTooLarge
	}
	out := make([]byte, 0, 10+len(first)+len(tokens))
	tag := uint32(0) | 0<<1 | 1<<4 | uint32(len(first))<<5
	out = append(out, byte(tag), byte(tag>>8), byte(tag>>16), 0x9d, 0x01, 0x2a,
		byte(e.w), byte(e.w>>8), byte(e.h), byte(e.h>>8))
	out = append(out, first...)
	out = append(out, tokens...)
	return out, nil
}

// writeModes writes the per-macroblock headers (section 19.3).
func (e *encoder) writeModes(bw *boolWriter, useSkip bool, skipProb uint8) {
	sp := e.segProbs()
	above := make([][4]uint8, e.mbw)
	for i := range above {
		above[i] = [4]uint8{bDC, bDC, bDC, bDC}
	}
	for my := 0; my < e.mbh; my++ {
		left := [4]uint8{bDC, bDC, bDC, bDC}
		for mx := 0; mx < e.mbw; mx++ {
			mb := &e.mbs[my*e.mbw+mx]
			if e.nseg > 1 {
				bw.path(sp[:], segmentPaths[e.seg[my*e.mbw+mx]])
			}
			if useSkip {
				v := 0
				if mb.empty {
					v = 1
				}
				bw.bit(skipProb, v)
			}
			bw.path(kfYModeProbs[:], kfYModePaths[mb.ymode])
			if mb.ymode == bPred {
				for j := 0; j < 16; j++ {
					var a, l uint8
					if j < 4 {
						a = above[mx][j]
					} else {
						a = mb.bmodes[j-4]
					}
					if j&3 == 0 {
						l = left[j>>2]
					} else {
						l = mb.bmodes[j-1]
					}
					bw.path(kfBModeProbs[(int(a)*10+int(l))*9:][:9], bModePaths[mb.bmodes[j]])
				}
				copy(above[mx][:], mb.bmodes[12:16])
				left = [4]uint8{mb.bmodes[3], mb.bmodes[7], mb.bmodes[11], mb.bmodes[15]}
			} else {
				m := impliedBMode[mb.ymode]
				above[mx] = [4]uint8{m, m, m, m}
				left = [4]uint8{m, m, m, m}
			}
			bw.path(kfUVProbs[:], uvModePaths[mb.uvmode])
		}
	}
}

// segProbs returns the probabilities of the segment tree's three branches.
func (e *encoder) segProbs() [3]uint8 {
	var c [4]int
	for _, s := range e.seg {
		c[s]++
	}
	p := func(a, b int) uint8 {
		if a+b == 0 {
			return 255
		}
		return clampProb(a * 256 / (a + b))
	}
	return [3]uint8{p(c[0]+c[1], c[2]+c[3]), p(c[0], c[1]), p(c[2], c[3])}
}
