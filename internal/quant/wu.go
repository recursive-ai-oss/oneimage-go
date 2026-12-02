package quant

// RGB is one opaque palette colour.
type RGB [3]uint8

// OpaqueAlpha is the smallest alpha the colour reducers and the GIF encoder
// treat as a visible pixel; anything below it is transparent. GIF has no
// partial transparency, so the encoder has to pick a side.
const OpaqueAlpha = 128

// Wu chooses at most maxColors colours for the opaque pixels of the RGBA
// buffers with Xiaolin Wu's variance-minimising box cut over a 5-bit-per-channel
// colour histogram (Graphics Gems II, "Efficient Statistical Computations for
// Optimal Color Quantization"). The result is deterministic; colours come out in
// box order. Fewer colours than asked for are returned when the image has
// fewer distinct histogram cells.
func Wu(maxColors int, images ...[]uint8) []RGB {
	if maxColors < 1 {
		return nil
	}
	if maxColors > 256 {
		maxColors = 256
	}
	const side = 33
	const size = side * side * side
	var wt, mr, mg, mb [size]int64
	var m2 [size]float64
	idx := func(r, g, b int) int { return (r*side+g)*side + b }
	seen := false
	for _, pix := range images {
		for i := 0; i+3 < len(pix); i += 4 {
			if pix[i+3] < OpaqueAlpha {
				continue
			}
			r, g, b := int(pix[i]), int(pix[i+1]), int(pix[i+2])
			k := idx(r>>3+1, g>>3+1, b>>3+1)
			wt[k]++
			mr[k] += int64(r)
			mg[k] += int64(g)
			mb[k] += int64(b)
			m2[k] += float64(r*r + g*g + b*b)
			seen = true
		}
	}
	if !seen {
		return nil
	}
	// Cumulative moments over the 3-D prefix boxes.
	var area, areaR, areaG, areaB [side]int64
	var area2 [side]float64
	for r := 1; r < side; r++ {
		for i := range area {
			area[i], areaR[i], areaG[i], areaB[i], area2[i] = 0, 0, 0, 0, 0
		}
		for g := 1; g < side; g++ {
			var line, lineR, lineG, lineB int64
			var line2 float64
			for b := 1; b < side; b++ {
				k := idx(r, g, b)
				line += wt[k]
				lineR += mr[k]
				lineG += mg[k]
				lineB += mb[k]
				line2 += m2[k]
				area[b] += line
				areaR[b] += lineR
				areaG[b] += lineG
				areaB[b] += lineB
				area2[b] += line2
				p := idx(r-1, g, b)
				wt[k] = wt[p] + area[b]
				mr[k] = mr[p] + areaR[b]
				mg[k] = mg[p] + areaG[b]
				mb[k] = mb[p] + areaB[b]
				m2[k] = m2[p] + area2[b]
			}
		}
	}
	type box struct{ r0, r1, g0, g1, b0, b1 int } // (r0, r1] and so on
	vol := func(a *[size]int64, c box) int64 {
		return a[idx(c.r1, c.g1, c.b1)] - a[idx(c.r1, c.g1, c.b0)] - a[idx(c.r1, c.g0, c.b1)] + a[idx(c.r1, c.g0, c.b0)] -
			a[idx(c.r0, c.g1, c.b1)] + a[idx(c.r0, c.g1, c.b0)] + a[idx(c.r0, c.g0, c.b1)] - a[idx(c.r0, c.g0, c.b0)]
	}
	vol2 := func(c box) float64 {
		return m2[idx(c.r1, c.g1, c.b1)] - m2[idx(c.r1, c.g1, c.b0)] - m2[idx(c.r1, c.g0, c.b1)] + m2[idx(c.r1, c.g0, c.b0)] -
			m2[idx(c.r0, c.g1, c.b1)] + m2[idx(c.r0, c.g1, c.b0)] + m2[idx(c.r0, c.g0, c.b1)] - m2[idx(c.r0, c.g0, c.b0)]
	}
	variance := func(c box) float64 {
		w := vol(&wt, c)
		if w == 0 {
			return 0
		}
		r, g, b := float64(vol(&mr, c)), float64(vol(&mg, c)), float64(vol(&mb, c))
		return vol2(c) - (r*r+g*g+b*b)/float64(w)
	}
	// Moments of the part of c below `cut` along `dir`, and above it.
	split := func(c box, dir int) (best float64, cut int) {
		lo, hi := 0, 0
		switch dir {
		case 0:
			lo, hi = c.r0, c.r1
		case 1:
			lo, hi = c.g0, c.g1
		default:
			lo, hi = c.b0, c.b1
		}
		wholeR, wholeG, wholeB, wholeW := vol(&mr, c), vol(&mg, c), vol(&mb, c), vol(&wt, c)
		best, cut = -1, -1
		for i := lo + 1; i < hi; i++ {
			h := c
			switch dir {
			case 0:
				h.r1 = i
			case 1:
				h.g1 = i
			default:
				h.b1 = i
			}
			w := vol(&wt, h)
			if w == 0 || w == wholeW {
				continue
			}
			r, g, b := float64(vol(&mr, h)), float64(vol(&mg, h)), float64(vol(&mb, h))
			t := (r*r + g*g + b*b) / float64(w)
			w2 := wholeW - w
			r, g, b = float64(wholeR)-r, float64(wholeG)-g, float64(wholeB)-b
			t += (r*r + g*g + b*b) / float64(w2)
			if t > best {
				best, cut = t, i
			}
		}
		return
	}
	boxes := []box{{0, 32, 0, 32, 0, 32}}
	vars := []float64{variance(boxes[0])}
	for len(boxes) < maxColors {
		// Split the box with the greatest variance (first on ties).
		bi := -1
		for i, v := range vars {
			if v > 0 && (bi < 0 || v > vars[bi]) {
				bi = i
			}
		}
		if bi < 0 {
			break
		}
		c := boxes[bi]
		var bestDir, bestCut = -1, -1
		bestVal := -1.0
		for d := 0; d < 3; d++ {
			if v, cut := split(c, d); cut >= 0 && v > bestVal {
				bestVal, bestDir, bestCut = v, d, cut
			}
		}
		if bestDir < 0 {
			vars[bi] = 0 // a single histogram cell: cannot be cut
			continue
		}
		lo, hi := c, c
		switch bestDir {
		case 0:
			lo.r1, hi.r0 = bestCut, bestCut
		case 1:
			lo.g1, hi.g0 = bestCut, bestCut
		default:
			lo.b1, hi.b0 = bestCut, bestCut
		}
		boxes[bi], vars[bi] = lo, variance(lo)
		boxes = append(boxes, hi)
		vars = append(vars, variance(hi))
	}
	var out []RGB
	for _, c := range boxes {
		w := vol(&wt, c)
		if w == 0 {
			continue
		}
		out = append(out, RGB{
			uint8((vol(&mr, c) + w/2) / w),
			uint8((vol(&mg, c) + w/2) / w),
			uint8((vol(&mb, c) + w/2) / w),
		})
	}
	return out
}
