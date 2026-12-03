package vp8

// Forward transforms and quantization.

// fdct is the forward DCT of a 4x4 residual (row-major in, coefficients
// row-major out), scaled to match the inverse of section 14.4.
func fdct(in *[16]int, out *[16]int) {
	var t [16]int
	for i := 0; i < 4; i++ {
		a1 := (in[4*i] + in[4*i+3]) * 8
		b1 := (in[4*i+1] + in[4*i+2]) * 8
		c1 := (in[4*i+1] - in[4*i+2]) * 8
		d1 := (in[4*i] - in[4*i+3]) * 8
		t[4*i] = a1 + b1
		t[4*i+2] = a1 - b1
		t[4*i+1] = (c1*2217 + d1*5352 + 14500) >> 12
		t[4*i+3] = (d1*2217 - c1*5352 + 7500) >> 12
	}
	for i := 0; i < 4; i++ {
		a1 := t[i] + t[12+i]
		b1 := t[4+i] + t[8+i]
		c1 := t[4+i] - t[8+i]
		d1 := t[i] - t[12+i]
		out[i] = (a1 + b1 + 7) >> 4
		out[8+i] = (a1 - b1 + 7) >> 4
		out[4+i] = (c1*2217+d1*5352+12000)>>16 + b2i(d1 != 0)
		out[12+i] = (d1*2217 - c1*5352 + 51000) >> 16
	}
}

// fdctResidual is fdct of src minus pred (both 4x4 blocks inside larger
// planes), without forming the residual block first.
func fdctResidual(src []byte, sstride int, pred []byte, pstride int, out *[16]int) {
	var t [16]int
	for i := 0; i < 4; i++ {
		s := src[i*sstride : i*sstride+4 : i*sstride+4]
		p := pred[i*pstride : i*pstride+4 : i*pstride+4]
		d0, d1, d2, d3 := int(s[0])-int(p[0]), int(s[1])-int(p[1]), int(s[2])-int(p[2]), int(s[3])-int(p[3])
		a1 := (d0 + d3) * 8
		b1 := (d1 + d2) * 8
		c1 := (d1 - d2) * 8
		e1 := (d0 - d3) * 8
		t[4*i] = a1 + b1
		t[4*i+2] = a1 - b1
		t[4*i+1] = (c1*2217 + e1*5352 + 14500) >> 12
		t[4*i+3] = (e1*2217 - c1*5352 + 7500) >> 12
	}
	for i := 0; i < 4; i++ {
		a1 := t[i] + t[12+i]
		b1 := t[4+i] + t[8+i]
		c1 := t[4+i] - t[8+i]
		d1 := t[i] - t[12+i]
		out[i] = (a1 + b1 + 7) >> 4
		out[8+i] = (a1 - b1 + 7) >> 4
		out[4+i] = (c1*2217+d1*5352+12000)>>16 + b2i(d1 != 0)
		out[12+i] = (d1*2217 - c1*5352 + 51000) >> 16
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// fwht is the forward Walsh-Hadamard transform of the sixteen luma DC values,
// the inverse of iwht up to rounding.
func fwht(in *[16]int, out *[16]int) {
	var t [16]int
	for i := 0; i < 4; i++ {
		a, b, c, d := in[4*i], in[4*i+1], in[4*i+2], in[4*i+3]
		t[4*i] = a + b + c + d
		t[4*i+1] = a + b - c - d
		t[4*i+2] = a - b - c + d
		t[4*i+3] = a - b + c - d
	}
	for i := 0; i < 4; i++ {
		a, b, c, d := t[i], t[4+i], t[8+i], t[12+i]
		out[i] = half(a + b + c + d)
		out[4+i] = half(a + b - c - d)
		out[8+i] = half(a - b - c + d)
		out[12+i] = half(a - b + c - d)
	}
}

// half divides by two, rounding half away from zero.
func half(v int) int {
	if v < 0 {
		return -((-v + 1) >> 1)
	}
	return (v + 1) >> 1
}

// levelBits estimates the bits of a coefficient level.
var levelBits = func() (t [2200]float32) {
	for v := 1; v < len(t); v++ {
		n := 0
		for x := v; x > 1; x >>= 1 {
			n++
		}
		t[v] = 3 + 2*float32(n)
	}
	return
}()

func lvBits(v int) float32 {
	if v < 0 {
		v = -v
	}
	if v >= len(levelBits) {
		v = len(levelBits) - 1
	}
	return levelBits[v]
}

// quantize quantizes coef (row-major) into levels in token order from
// position first, fills deq with the dequantized coefficients (row-major)
// and returns the position after the last nonzero level (first when none)
// together with an estimate of the bits the block takes.
func quantize(coef *[16]int, first int, q [2]int32, lv *[16]int16, deq *[16]int16) (end int, bits float32) {
	end = first
	// l = floor(|c|/step + bias) in 17-bit fixed point: one division per
	// step rather than one per coefficient.
	var run float32 // bits of the levels so far; bits keeps the value at the last nonzero level
	i := first
	if i == 0 {
		step := int(q[0])
		mag, l := quantLevel(coef[0], (1<<17+step/2)/step, 65536) // biasDC in 17-bit fixed point
		run += zeroOrLevelBits[mag]
		if mag != 0 {
			end, bits = 1, run
		}
		lv[0], deq[0] = int16(l), int16(l*step)
		i = 1
	}
	stepAC := int(q[1])
	invAC := (1<<17 + stepAC/2) / stepAC
	for ; i < 16; i++ {
		r := zigzag[i] & 15
		mag, l := quantLevel(coef[r], invAC, 55050) // biasAC in 17-bit fixed point
		run += zeroOrLevelBits[mag]
		if mag != 0 {
			end, bits = i+1, run
		}
		lv[i], deq[r] = int16(l), int16(l*stepAC)
	}
	return end, bits + 0.5
}

// zeroOrLevelBits is levelBits with a zero level costing one bit.
var zeroOrLevelBits = func() (t [2200]float32) {
	t = levelBits
	t[0] = 1
	return
}()

// quantLevel quantizes c: it returns the magnitude of the level (at most
// 2047) and the level with c's sign, without branching on the sign.
func quantLevel(c, inv, rnd int) (mag, signed int) {
	m := c >> 63 // all ones when c is negative
	mag = min((((c^m)-m)*inv+rnd)>>17, 2047)
	return mag, (mag ^ m) - m
}

// blockBits estimates the bits of levels lv[first:end].
func blockBits(lv *[16]int16, first, end int) float32 {
	var bits float32 = 0.5
	for i := first; i < end; i++ {
		if lv[i] == 0 {
			bits++
		} else {
			bits += lvBits(int(lv[i]))
		}
	}
	return bits
}

// recon4 adds the inverse transform of deq to a copy of the 4x4 prediction.
func recon4(pred []byte, po, ps int, deq *[16]int16, end int, out *[16]byte) {
	for r := 0; r < 4; r++ {
		copy(out[r*4:r*4+4], pred[po+r*ps:po+r*ps+4])
	}
	if end > 1 {
		idctAdd(out[:], 0, 4, deq)
	} else if deq[0] != 0 {
		dc := (int(deq[0]) + 4) >> 3
		for i := range out {
			out[i] = clip255(int(out[i]) + dc)
		}
	}
}

// refineDC tries the DC level one step either side of the quantized one and
// keeps the cheapest by distortion plus rate. best holds the reconstruction of
// the quantized levels, bestSSD its squared error; it returns the new end and
// leaves the reconstruction of the kept levels in best, with its squared error.
func refineDC(lv, deq *[16]int16, end int, dc int, dcq int32, lambda float32, pred []byte, po, ps int, src []byte, ss int, best *[16]byte, bestSSD int) (int, int) {
	var rec [16]byte
	bestLv := lv[0]
	bestEnd := end
	bestJ := float32(bestSSD) + lambda*blockBits(lv, 0, end)
	orig := lv[0]
	// Only the neighbour on the side of the unquantized value is tried: the
	// other one is the farther of the two from it.
	dirs := [2]int16{-1, 1}
	if diff := dc - int(orig)*int(dcq); diff > 0 {
		dirs = [2]int16{1, 1}
	} else if diff < 0 {
		dirs = [2]int16{-1, -1}
	}
	for k, d := range dirs {
		if k == 1 && dirs[0] == dirs[1] {
			break
		}
		l := orig + d
		if l > 2047 || l < -2047 {
			continue
		}
		lv[0] = l
		deq[0] = int16(int32(l) * dcq)
		e := 0
		for i := 15; i >= 0; i-- {
			if lv[i] != 0 {
				e = i + 1
				break
			}
		}
		recon4(pred, po, ps, deq, e, &rec)
		sd := ssd4(src, ss, rec[:], 4)
		j := float32(sd) + lambda*blockBits(lv, 0, e)
		if j < bestJ {
			bestJ, bestLv, bestEnd, bestSSD, *best = j, l, e, sd, rec
		}
	}
	lv[0] = bestLv
	deq[0] = int16(int32(bestLv) * dcq)
	return bestEnd, bestSSD
}

// ssd4 is the squared error between a source block and a reconstructed one.
func ssd4(src []byte, sstride int, rec []byte, rstride int) int {
	s := 0
	for r := 0; r < 4; r++ {
		a := src[r*sstride : r*sstride+4 : r*sstride+4]
		b := rec[r*rstride : r*rstride+4 : r*rstride+4]
		d0, d1, d2, d3 := int(a[0])-int(b[0]), int(a[1])-int(b[1]), int(a[2])-int(b[2]), int(a[3])-int(b[3])
		s += d0*d0 + d1*d1 + d2*d2 + d3*d3
	}
	return s
}

// srcBlock returns the source pixels of a macroblock plane region.
func (e *encoder) srcY(mx, my int) ([]byte, int) {
	return e.src.Y[my*16*e.src.YStride+mx*16:], e.src.YStride
}

func (e *encoder) srcUV(plane []byte, mx, my int) ([]byte, int) {
	return plane[my*8*e.src.UVStride+mx*8:], e.src.UVStride
}

type candidate struct {
	score float32
	lv    [25][16]int16
	ends  [25]uint8
	mode  uint8
	bm    [16]uint8
}

// encodeMB chooses the prediction modes and quantized levels of one
// macroblock and reconstructs it into the frame.
func (e *encoder) encodeMB(mx, my int) {
	mb := &e.mbs[my*e.mbw+mx]
	e.fillBorders(mx, my)
	eff := e.opt.Effort
	// Luma: whole-macroblock modes, then (at higher effort) subblock modes.
	best := e.tryI16(mx, my, mb)
	if eff >= 2 {
		c4 := e.tryI4(mx, my, mb, best.score)
		if c4.score < best.score {
			best = c4
		}
	}
	mb.ymode = best.mode
	mb.bmodes = best.bm
	for j := 0; j < 16; j++ {
		mb.lv[j] = best.lv[j]
	}
	mb.lv[24] = best.lv[24]
	uv := e.tryUV(mx, my, mb)
	mb.uvmode = uv.mode
	for j := 16; j < 24; j++ {
		mb.lv[j] = uv.lv[j]
	}
	ends := best.ends
	for j := 16; j < 24; j++ {
		ends[j] = uv.ends[j]
	}
	// Context for the neighbours' subblock modes.
	if mb.ymode == bPred {
		copy(e.aboveModes[mx][:], mb.bmodes[12:16])
		e.leftModes = [4]uint8{mb.bmodes[3], mb.bmodes[7], mb.bmodes[11], mb.bmodes[15]}
	} else {
		m := impliedBMode[mb.ymode]
		e.aboveModes[mx] = [4]uint8{m, m, m, m}
		e.leftModes = [4]uint8{m, m, m, m}
	}
	e.reconFromLevels(mb, &ends, mx, my)
}

// reconFromLevels dequantizes the chosen levels and reconstructs the
// macroblock exactly as a decoder will.
func (e *encoder) reconFromLevels(mb *encMB, ends *[25]uint8, mx, my int) {
	e.clearBlocks()
	q := e.q
	hasY2 := mb.ymode != bPred
	first := 0
	if hasY2 {
		first = 1
		for i := 0; i < 16; i++ {
			e.blk[24][zigzag[i]] = int16(int32(mb.lv[24][i]) * q.y2[b2idx(i)])
		}
		iwht(&e.blk[24], &e.blk)
	}
	for j := 0; j < 16; j++ {
		for i := first; i < 16; i++ {
			e.blk[j][zigzag[i]] = int16(int32(mb.lv[j][i]) * q.y1[b2idx(i)])
		}
		e.ends[j] = ends[j]
	}
	for j := 16; j < 24; j++ {
		for i := 0; i < 16; i++ {
			e.blk[j][zigzag[i]] = int16(int32(mb.lv[j][i]) * q.uv[b2idx(i)])
		}
		e.ends[j] = ends[j]
	}
	mb.empty = true
	for j := 0; j < 25; j++ {
		start := 0
		if j < 16 && hasY2 {
			start = 1
		}
		if j == 24 && !hasY2 {
			continue
		}
		for i := start; i < 16; i++ {
			if mb.lv[j][i] != 0 {
				mb.empty = false
			}
		}
	}
	mbi := mbInfo{ymode: mb.ymode, uvmode: mb.uvmode, bmodes: mb.bmodes}
	mb.nonzero = false
	for i := 0; i < 24; i++ {
		if e.ends[i] > 1 || e.blk[i][0] != 0 {
			mb.nonzero = true
			break
		}
	}
	// A macroblock without coefficients can be coded as skipped.
	e.reconstruct(&mbi, mx, my)
}

func b2idx(i int) int {
	if i == 0 {
		return 0
	}
	return 1
}

// tryI16 evaluates the four whole-macroblock luma modes.
func (e *encoder) tryI16(mx, my int, mb *encMB) candidate {
	src, ss := e.srcY(mx, my)
	var best candidate
	best.score = 1e30
	modes := []int{dcPred, tmPred, vPred, hPred}
	if e.opt.Effort == 0 {
		modes = modes[:2]
	}
	q := e.q
	if e.opt.Effort >= 2 && e.opt.Effort < 5 {
		// Rank the modes by the Hadamard cost of their residual and give the
		// best i16Trials the full trial.
		cost := rankI16(e.yw[:], src, ss, mx > 0, my > 0)
		for i := 1; i < 4; i++ { // insertion sort, stable on ties
			for k := i; k > 0 && cost[k-1] > cost[k]; k-- {
				cost[k-1], cost[k] = cost[k], cost[k-1]
				modes[k-1], modes[k] = modes[k], modes[k-1]
			}
		}
		modes = modes[:i16Trials]
	}
	for _, m := range modes {
		predictBlock(e.yw[:], ybps, 16, m, mx > 0, my > 0)
		var c candidate
		c.mode = uint8(m)
		var coefs [16][16]int
		var dcs, y2 [16]int
		for j := 0; j < 16; j++ {
			o := (j>>2*4+1)*ybps + (j&3)*4 + 1
			fdctResidual(src[(j>>2)*4*ss+(j&3)*4:], ss, e.yw[o:], ybps, &coefs[j])
			dcs[j] = coefs[j][0]
		}
		fwht(&dcs, &y2)
		var deq24 [16]int16
		_, bits := quantize(&y2, 0, q.y2, &c.lv[24], &deq24)
		var tmp [16 * 16]byte
		for r := 0; r < 16; r++ {
			copy(tmp[r*16:], e.yw[(r+1)*ybps+1:(r+1)*ybps+17])
		}
		var blk [25][16]int16
		blk[24] = deq24
		iwht(&blk[24], &blk)
		ssd := 0
		for j := 0; j < 16; j++ {
			var deq [16]int16
			end, b := quantize(&coefs[j], 1, q.y1, &c.lv[j], &deq)
			deq[0] = blk[j][0]
			bits += b
			c.ends[j] = uint8(end)
			o := (j>>2)*4*16 + (j&3)*4
			if end > 1 {
				idctAdd(tmp[:], o, 16, &deq)
			} else if deq[0] != 0 {
				dc := (int(deq[0]) + 4) >> 3
				for r := 0; r < 4; r++ {
					for cc := 0; cc < 4; cc++ {
						tmp[o+r*16+cc] = clip255(int(tmp[o+r*16+cc]) + dc)
					}
				}
			}
			ssd += ssd4(src[(j>>2)*4*ss+(j&3)*4:], ss, tmp[o:], 16)
		}
		c.score = float32(ssd) + q.lambda*(bits+treeCost(kfYModeTree[:], kfYModeProbs[:], m))
		if c.score < best.score {
			best = c
		}
	}
	return best
}

// tryI4 evaluates subblock prediction (and gives up as soon as its score
// reaches bound, the score of the candidate to beat): each of the 16 blocks takes its best
// of ten modes given the reconstruction of the blocks before it.
func (e *encoder) tryI4(mx, my int, mb *encMB, bound float32) candidate {
	src, ss := e.srcY(mx, my)
	q := e.q
	var c candidate
	c.mode = bPred
	yw := e.yw[:]
	for by := 1; by < 4; by++ {
		copy(yw[by*4*ybps+17:by*4*ybps+21], yw[17:21])
	}
	nmodes := 10
	order := [10]uint8{bDC, bTM, bVE, bHE, bLD, bRD, bVR, bVL, bHD, bHU}
	if e.opt.Effort < 3 {
		nmodes = 4
	}
	total := float32(0)
	for j := 0; j < 16; j++ {
		o := (j>>2*4+1)*ybps + (j&3)*4 + 1
		bx, by := j&3, j>>2
		var a, l uint8
		if by == 0 {
			a = e.aboveModes[mx][bx]
		} else {
			a = c.bm[j-4]
		}
		if bx == 0 {
			l = e.leftModes[by]
		} else {
			l = c.bm[j-1]
		}
		costs := bModeCostTab[(int(a)*10+int(l))*10:][:10]
		sp := src[by*4*ss+bx*4:]
		bestScore := float32(1e30)
		var bestRec [16]byte
		var bestLv [16]int16
		var bestEnd int
		var bestMode uint8
		// Rank the modes by how well their bare prediction matches the
		// source plus the cost of naming the mode, and run the full
		// transform-and-quantize trial only on the best few.
		trials := order[:nmodes]
		var picked [i4Trials]uint8
		// Predictions made while ranking are kept for the trials.
		var preds [10][16]byte
		var have [10]bool
		if e.opt.Effort < 5 && nmodes > i4Trials {
			var sc [i4Trials]float32
			np := 0
			hs := newSatdSource(sp, ss, yw, o, ybps)
			for mi := 0; mi < nmodes; mi++ {
				m := order[mi]
				var sd int
				if direct, ok := hs.cost(m); ok {
					sd = direct
				} else {
					predict4Block(m, yw, o, ybps, &preds[m])
					have[m] = true
					sd = satd4(sp, ss, preds[m][:], 4)
				}
				v := q.lambda * (float32(sd)*satdK/float32(q.y1[1]) + costs[m])
				k := np
				if np < i4Trials {
					np++
				} else if v >= sc[i4Trials-1] {
					continue
				} else {
					k = i4Trials - 1
				}
				for ; k > 0 && sc[k-1] > v; k-- {
					sc[k], picked[k] = sc[k-1], picked[k-1]
				}
				sc[k], picked[k] = v, m
			}
			// Modes far behind the best by this measure are not tried.
			n := 1
			for n < np && sc[n] <= sc[0]*i4Reach {
				n++
			}
			trials = picked[:n]
		}
		for _, m := range trials {
			if !have[m] {
				predict4Block(m, yw, o, ybps, &preds[m])
			}
			pred := preds[m][:]
			var co [16]int
			fdctResidual(sp, ss, pred, 4, &co)
			var lv, deq [16]int16
			end, bits := quantize(&co, 0, q.y1, &lv, &deq)
			var rec [16]byte
			recon4(pred, 0, 4, &deq, end, &rec)
			ssd := ssd4(sp, ss, rec[:], 4)
			// Only a trial that already beats the best so far is refined: the
			// refinement gains a few percent at most.
			if e.opt.Effort >= 4 && float32(ssd)+q.lambda*(bits+costs[m]) < bestScore {
				end, ssd = refineDC(&lv, &deq, end, co[0], q.y1[0], q.lambda, pred, 0, 4, sp, ss, &rec, ssd)
				bits = blockBits(&lv, 0, end)
			}
			score := float32(ssd) + q.lambda*(bits+costs[m])
			if score < bestScore {
				bestScore, bestRec, bestLv, bestEnd, bestMode = score, rec, lv, end, m
			}
		}
		total += bestScore
		if total >= bound {
			// Scores only grow, so this candidate can no longer win.
			c.score = 1e30
			return c
		}
		c.bm[j] = bestMode
		c.lv[j] = bestLv
		c.ends[j] = uint8(bestEnd)
		for r := 0; r < 4; r++ {
			copy(yw[o+r*ybps:o+r*ybps+4], bestRec[r*4:r*4+4])
		}
	}
	c.score = total
	return c
}

// i16Trials is how many whole-macroblock modes get the full trial below effort 5.
const i16Trials = 1

// i4Reach is how far behind the best ranked subblock mode another may be, as a
// ratio of their rank scores, and still get a trial.
const i4Reach = 2.0

// i4Trials is how many subblock modes get the full trial below effort 5.
const i4Trials = 3

// uvTrials is how many chroma modes get the full trial below effort 5.
const uvTrials = 2

// tryUV picks the chroma mode shared by both planes.
func (e *encoder) tryUV(mx, my int, mb *encMB) candidate {
	q := e.q
	var best candidate
	best.score = 1e30
	modes := [4]int{dcPred, tmPred, vPred, hPred}
	nm := 4
	if e.opt.Effort >= 2 && e.opt.Effort < 5 {
		// Rank the modes by the error of the bare prediction, which tracks
		// the coded error closely for chroma, and run the full trial on the
		// best uvTrials of them.
		var sse [4]int
		for i, m := range modes {
			predictBlock(e.uw[:], cbps, 8, m, mx > 0, my > 0)
			predictBlock(e.vw[:], cbps, 8, m, mx > 0, my > 0)
			for pl := 0; pl < 2; pl++ {
				wb, plane := e.uw[:], e.src.U
				if pl == 1 {
					wb, plane = e.vw[:], e.src.V
				}
				src, ss := e.srcUV(plane, mx, my)
				for r := 0; r < 8; r++ {
					a := src[r*ss : r*ss+8 : r*ss+8]
					b := wb[(r+1)*cbps+1 : (r+1)*cbps+9 : (r+1)*cbps+9]
					for c := range a {
						d := int(a[c]) - int(b[c])
						sse[i] += d * d
					}
				}
			}
		}
		for i := 1; i < 4; i++ { // insertion sort, stable on ties
			for k := i; k > 0 && sse[k-1] > sse[k]; k-- {
				sse[k-1], sse[k] = sse[k], sse[k-1]
				modes[k-1], modes[k] = modes[k], modes[k-1]
			}
		}
		nm = uvTrials
	}
trials:
	for _, m := range modes[:nm] {
		predictBlock(e.uw[:], cbps, 8, m, mx > 0, my > 0)
		predictBlock(e.vw[:], cbps, 8, m, mx > 0, my > 0)
		var c candidate
		c.mode = uint8(m)
		ssd := 0
		bits := float32(0)
		for pl := 0; pl < 2; pl++ {
			wb := e.uw[:]
			plane := e.src.U
			if pl == 1 {
				wb, plane = e.vw[:], e.src.V
			}
			src, ss := e.srcUV(plane, mx, my)
			var tmp [64]byte
			for r := 0; r < 8; r++ {
				copy(tmp[r*8:], wb[(r+1)*cbps+1:(r+1)*cbps+9])
			}
			for j := 0; j < 4; j++ {
				o := (j>>1*4+1)*cbps + (j&1)*4 + 1
				t := (j>>1)*4*8 + (j&1)*4
				sp := src[(j>>1)*4*ss+(j&1)*4:]
				var co [16]int
				fdctResidual(sp, ss, wb[o:], cbps, &co)
				var deq [16]int16
				k := 16 + pl*4 + j
				end, b := quantize(&co, 0, q.uv, &c.lv[k], &deq)
				var rec [16]byte
				recon4(tmp[:], t, 8, &deq, end, &rec)
				sd := ssd4(sp, ss, rec[:], 4)
				if e.opt.Effort >= 3 {
					end, sd = refineDC(&c.lv[k], &deq, end, co[0], q.uv[0], q.lambda, tmp[:], t, 8, sp, ss, &rec, sd)
					b = blockBits(&c.lv[k], 0, end)
				}
				ssd += sd
				c.ends[k] = uint8(end)
				bits += b
				if float32(ssd)+q.lambda*bits >= best.score {
					continue trials // the score only grows from here, so this mode cannot win
				}
			}
		}
		c.score = float32(ssd) + q.lambda*(bits+treeCost(uvModeTree[:], kfUVProbs[:], m))
		if c.score < best.score {
			best = c
		}
	}
	return best
}

// satd4 is the sum of the absolute 4x4 Hadamard coefficients of src minus
// pred: a cheap stand-in for the bits the block's residual will take.
func satd4(src []byte, sstride int, pred []byte, pstride int) int {
	var t [16]int
	for i := 0; i < 4; i++ {
		sr := src[i*sstride : i*sstride+4 : i*sstride+4]
		pr := pred[i*pstride : i*pstride+4 : i*pstride+4]
		a, b := int(sr[0])-int(pr[0]), int(sr[1])-int(pr[1])
		c, e := int(sr[2])-int(pr[2]), int(sr[3])-int(pr[3])
		t[4*i], t[4*i+1], t[4*i+2], t[4*i+3] = a+b+c+e, a+b-c-e, a-b-c+e, a-b+c-e
	}
	s := 0
	for i := 0; i < 4; i++ {
		a, b, c, e := t[i], t[4+i], t[8+i], t[12+i]
		s += iabs(a+b+c+e) + iabs(a+b-c-e) + iabs(a-b-c+e) + iabs(a-b+c-e)
	}
	return s
}

const satdK = 0.5

// satdTransform is the 4x4 Hadamard transform satd4 applies to a residual,
// of four values.
func satdTransform(x0, x1, x2, x3 int) [4]int {
	ab, ae, cb, ce := x0+x1, x0-x1, x2+x3, x2-x3
	return [4]int{ab + cb, ab - cb, ae - ce, ae + ce}
}

// satdSource holds the transform of a source block once, so that the rank
// score of the modes whose prediction is constant, or constant along rows or
// columns, follows from the few transform coefficients the prediction
// touches (the transform is linear). The scores are those satd4 gives.
type satdSource struct {
	h     [16]int // h[u*4+k]: vertical frequency u, horizontal k
	total int
	a     [5]int // above row incl. the above-right pixel
	l     [4]int
	p     int
}

func newSatdSource(src []byte, ss int, yw []byte, o, ystride int) (h satdSource) {
	h.h, h.total = satdBlock(src, ss)
	for i := range h.a {
		h.a[i] = int(yw[o-ystride+i])
	}
	for i := range h.l {
		h.l[i] = int(yw[o+i*ystride-1])
	}
	h.p = int(yw[o-ystride-1])
	return
}

// cost returns the rank score of subblock mode m when it can be had without
// predicting the block.
func (h *satdSource) cost(m uint8) (int, bool) {
	a, l, p := &h.a, &h.l, h.p
	switch m {
	case bDC:
		v := (a[0] + a[1] + a[2] + a[3] + l[0] + l[1] + l[2] + l[3] + 4) >> 3
		return h.total - iabs(h.h[0]) + iabs(h.h[0]-16*v), true
	case bVE:
		row := satdTransform(avg3i(p, a[0], a[1]), avg3i(a[0], a[1], a[2]), avg3i(a[1], a[2], a[3]), avg3i(a[2], a[3], a[4]))
		s := h.total
		for k := 0; k < 4; k++ {
			s += iabs(h.h[k]-4*row[k]) - iabs(h.h[k])
		}
		return s, true
	case bHE:
		col := satdTransform(avg3i(p, l[0], l[1]), avg3i(l[0], l[1], l[2]), avg3i(l[1], l[2], l[3]), avg3i(l[2], l[3], l[3]))
		s := h.total
		for u := 0; u < 4; u++ {
			s += iabs(h.h[4*u]-4*col[u]) - iabs(h.h[4*u])
		}
		return s, true
	}
	return 0, false
}

// avg3i is the three-tap average of the subblock predictors, on ints.
func avg3i(x, y, z int) int { return (x + 2*y + z + 2) >> 2 }

// satdBlock is the 4x4 Hadamard transform of the pixels of src (h[u*4+k]:
// vertical frequency u, horizontal k) and the sum of its absolute values.
func satdBlock(src []byte, ss int) (h [16]int, total int) {
	var t [4][4]int
	for i := 0; i < 4; i++ {
		r := src[i*ss : i*ss+4 : i*ss+4]
		t[i] = satdTransform(int(r[0]), int(r[1]), int(r[2]), int(r[3]))
	}
	for k := 0; k < 4; k++ {
		c := satdTransform(t[0][k], t[1][k], t[2][k], t[3][k])
		for u := 0; u < 4; u++ {
			h[u*4+k] = c[u]
			total += iabs(c[u])
		}
	}
	return
}

// rankI16 scores the four whole-macroblock luma modes (in the order DC, TM,
// vertical, horizontal) by the summed satd4 of their sixteen subblock
// residuals. yw is the work block whose border holds the neighbours. The
// DC, vertical and horizontal predictions are constant, constant down the
// columns and constant along the rows, so their scores follow from the
// transform of the source blocks, as for the subblock modes; only TM is
// predicted and measured.
func rankI16(yw, src []byte, ss int, haveLeft, haveTop bool) (cost [4]int) {
	predictBlock(yw, ybps, 16, dcPred, haveLeft, haveTop)
	dc := int(yw[ybps+1])
	for j := 0; j < 16; j++ {
		h, total := satdBlock(src[(j>>2)*4*ss+(j&3)*4:], ss)
		// Above-row pixels over this block's columns, left-column pixels
		// along its rows.
		a := yw[1+(j&3)*4:]
		row := satdTransform(int(a[0]), int(a[1]), int(a[2]), int(a[3]))
		l := (j>>2*4 + 1) * ybps
		col := satdTransform(int(yw[l]), int(yw[l+ybps]), int(yw[l+2*ybps]), int(yw[l+3*ybps]))
		cost[0] += total - iabs(h[0]) + iabs(h[0]-16*dc)
		cost[2] += total
		cost[3] += total
		for k := 0; k < 4; k++ {
			cost[2] += iabs(h[k]-4*row[k]) - iabs(h[k])
			cost[3] += iabs(h[4*k]-4*col[k]) - iabs(h[4*k])
		}
	}
	predictBlock(yw, ybps, 16, tmPred, haveLeft, haveTop)
	for j := 0; j < 16; j++ {
		o := (j>>2*4+1)*ybps + (j&3)*4 + 1
		cost[1] += satd4(src[(j>>2)*4*ss+(j&3)*4:], ss, yw[o:], ybps)
	}
	return
}
