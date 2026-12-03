package vp8l

import (
	"math/bits"

	"recursiveai.org/go/oneimage/internal/par"
)

const (
	maxMatch   = 4096
	windowSize = 1<<20 - 128
	hashBits   = 16
)

type token struct {
	kind uint8 // 0 literal, 1 colour cache index, 2 backward reference
	a    uint32
	d    uint32 // distance code (references only)
}

// planeCodes maps a neighbour offset (yi, xi+8) to its distance code
// (RFC 9649 section 3.6.2.2.1); zero means none.
var planeCodes = func() (t [8][17]uint8) {
	for i := len(distanceMap) - 1; i >= 0; i-- {
		xi, yi := int(distanceMap[i][0]), int(distanceMap[i][1])
		t[yi][xi+8] = uint8(i + 1)
	}
	return
}()

// distCode returns the distance code for a pixel distance d on an image w
// pixels wide.
func distCode(d, w int) int {
	best := d + len(distanceMap)
	yi := d / w
	xi := d - yi*w
	if yi < 8 && xi <= 8 {
		if c := int(planeCodes[yi][xi+8]); c != 0 && c < best {
			best = c
		}
	}
	if yi+1 < 8 && xi-w >= -7 {
		if c := int(planeCodes[yi+1][xi-w+8]); c != 0 && c < best {
			best = c
		}
	}
	return best
}

func prefixEncode(v int) (prefix int, nbits uint, extra uint32) {
	if v <= 4 {
		return v - 1, 0, 0
	}
	d := v - 1
	hb := bits.Len(uint(d)) - 1
	second := (d >> (hb - 1)) & 1
	nb := uint(hb - 1)
	return 2*hb + second, nb, uint32(d & (1<<nb - 1))
}

func hashPixels(a, b uint32) uint32 {
	return (a*0x9e3779b1 ^ b*0x85ebca77) >> (32 - hashBits)
}

// match is one backward reference: length pixels at pos copied from dist
// pixels back.
type match struct{ pos, length, dist int32 }

// findMatches searches for backward references. The search looks only at the
// pixels, so the result serves every colour cache size.
func findMatches(pix []uint32, w, chain int, lazy bool, workers int) []match {
	if len(pix) <= matchBand {
		return findBand(pix, w, chain, lazy, 0)
	}
	// Long images are searched in fixed bands that do not see each other, so
	// the bands can run side by side and the result depends only on the size.
	nb := (len(pix) + matchBand - 1) / matchBand
	parts := make([][]match, nb)
	par.Rows(workers, nb, int64(len(pix))*64, func(lo, hi int) {
		for b := lo; b < hi; b++ {
			start := b * matchBand
			parts[b] = findBand(pix[start:min(start+matchBand, len(pix))], w, chain, lazy, int32(start))
		}
	})
	var out []match
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// matchBand is the number of pixels one independent match search covers.
const matchBand = 1 << 18

// findBand is the search over one band; positions are reported plus base.
func findBand(pix []uint32, w, chain int, lazy bool, base int32) []match {
	n := len(pix)
	var out []match
	ring := 1
	for ring < n && ring < 1<<20 {
		ring <<= 1
	}
	mask := ring - 1
	head := make([]int32, 1<<hashBits)
	for i := range head {
		head[i] = -1
	}
	prev := make([]int32, ring)
	maxDist := windowSize
	if maxDist > n {
		maxDist = n
	}
	insert := func(i int) {
		if i+1 < n {
			h := hashPixels(pix[i], pix[i+1])
			prev[i&mask] = head[h]
			head[h] = int32(i)
		}
	}
	find := func(i int) (int, int) {
		maxLen := n - i
		if maxLen > maxMatch {
			maxLen = maxMatch
		}
		if maxLen < 3 {
			return 0, 0
		}
		bestLen, bestDist, bestCode := 0, 0, 0
		try := func(d int) {
			if d < 1 || d > i || d > maxDist {
				return
			}
			l := 0
			for l < maxLen && pix[i+l] == pix[i+l-d] {
				l++
			}
			if l < 3 {
				return
			}
			c := distCode(d, w)
			if l > bestLen || (l == bestLen && c < bestCode) {
				bestLen, bestDist, bestCode = l, d, c
			}
		}
		try(1)
		try(w)
		if i+1 < n {
			h := hashPixels(pix[i], pix[i+1])
			cand := head[h]
			for steps := 0; steps < chain && cand >= 0 && i-int(cand) <= maxDist; steps++ {
				try(i - int(cand))
				nx := prev[int(cand)&mask]
				if nx >= cand {
					break
				}
				cand = nx
			}
		}
		if bestLen == 0 {
			return 0, 0
		}
		// Accept only when the reference is likely cheaper than literals.
		extra := bits.Len(uint(bestCode-1)) - 2
		if extra < 0 {
			extra = 0
		}
		if bestLen*6 <= 8+extra {
			return 0, 0
		}
		return bestLen, bestDist
	}
	for i := 0; i < n; {
		l, d := find(i)
		if l > 0 && lazy && l < 32 && i+1 < n {
			insert(i)
			l2, _ := find(i + 1)
			if l2 > l+1 {
				i++
				continue
			}
			// i was inserted already; the loop below must not insert it twice.
			out = append(out, match{base + int32(i), int32(l), int32(d)})
			for k := 1; k < l; k++ {
				insert(i + k)
			}
			i += l
			continue
		}
		if l > 0 {
			out = append(out, match{base + int32(i), int32(l), int32(d)})
			for k := 0; k < l; k++ {
				insert(i + k)
			}
			i += l
			continue
		}
		insert(i)
		i++
	}
	return out
}

// tokensFor turns pixels and their matches into tokens for one colour cache
// size: pixels outside matches are literals or cache hits.
func tokensFor(pix []uint32, w, cacheBits int, ms []match) []token {
	n := len(pix)
	toks := make([]token, 0, n/2+16)
	var cache []uint32
	shift := uint(32 - cacheBits)
	if cacheBits > 0 {
		cache = make([]uint32, 1<<cacheBits)
	}
	k := 0
	for i := 0; i < n; {
		if k < len(ms) && int(ms[k].pos) == i {
			l := int(ms[k].length)
			toks = append(toks, token{kind: 2, a: uint32(l), d: uint32(distCode(int(ms[k].dist), w))})
			if cacheBits > 0 {
				for _, p := range pix[i : i+l] {
					cache[(p*0x1e35a7bd)>>shift] = p
				}
			}
			i += l
			k++
			continue
		}
		p := pix[i]
		i++
		if cacheBits > 0 {
			idx := (p * 0x1e35a7bd) >> shift
			if cache[idx] == p {
				toks = append(toks, token{kind: 1, a: idx})
				continue
			}
			cache[idx] = p
		}
		toks = append(toks, token{kind: 0, a: p})
	}
	return toks
}

// writeImage entropy-codes an image (sub-images and the main image share the
// layout of section 3.7): colour cache, [meta prefix flag], prefix codes, data.
func (e *encoder) writeImage(bw *bitWriter, pix []uint32, w, h, cacheBits, chain int, lazy, main bool) {
	ms := findMatches(pix, w, chain, lazy, 1)
	e.writeTokens(bw, pix, w, cacheBits, ms, main)
}

// writeTokens is writeImage with the matches already found.
func (e *encoder) writeTokens(bw *bitWriter, pix []uint32, w, cacheBits int, ms []match, main bool) {
	toks := tokensFor(pix, w, cacheBits, ms)
	greenSize := numLiteralCodes + numLengthCodes
	if cacheBits > 0 {
		greenSize += 1 << cacheBits
	}
	hg := make([]uint32, greenSize)
	hr := make([]uint32, 256)
	hb := make([]uint32, 256)
	ha := make([]uint32, 256)
	hd := make([]uint32, numDistanceCodes)
	for _, t := range toks {
		switch t.kind {
		case 0:
			hg[t.a>>8&0xff]++
			hr[t.a>>16&0xff]++
			hb[t.a&0xff]++
			ha[t.a>>24]++
		case 1:
			hg[numLiteralCodes+numLengthCodes+int(t.a)]++
		default:
			lp, _, _ := prefixEncode(int(t.a))
			hg[numLiteralCodes+lp]++
			dp, _, _ := prefixEncode(int(t.d))
			hd[dp]++
		}
	}
	if cacheBits > 0 {
		bw.put(1, 1)
		bw.put(uint32(cacheBits), 4)
	} else {
		bw.put(0, 1)
	}
	if main {
		bw.put(0, 1) // no meta prefix image
	}
	cg := writeCode(bw, hg, maxCodeLen)
	cr := writeCode(bw, hr, maxCodeLen)
	cb := writeCode(bw, hb, maxCodeLen)
	ca := writeCode(bw, ha, maxCodeLen)
	cd := writeCode(bw, hd, maxCodeLen)
	put := func(c *prefixCode, s int) {
		if !c.one {
			bw.put(c.codes[s], uint(c.lens[s]))
		}
	}
	for _, t := range toks {
		switch t.kind {
		case 0:
			put(&cg, int(t.a>>8&0xff))
			put(&cr, int(t.a>>16&0xff))
			put(&cb, int(t.a&0xff))
			put(&ca, int(t.a>>24))
		case 1:
			put(&cg, numLiteralCodes+numLengthCodes+int(t.a))
		default:
			lp, ln, lx := prefixEncode(int(t.a))
			put(&cg, numLiteralCodes+lp)
			bw.put(lx, ln)
			dp, dn, dx := prefixEncode(int(t.d))
			put(&cd, dp)
			bw.put(dx, dn)
		}
	}
}
