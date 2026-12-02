package vp8l

import "math/bits"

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

// tokenize finds backward references and colour cache hits.
func tokenize(pix []uint32, w, cacheBits, chain int, lazy bool) []token {
	n := len(pix)
	toks := make([]token, 0, n/2+16)
	var cache []uint32
	shift := uint(32 - cacheBits)
	if cacheBits > 0 {
		cache = make([]uint32, 1<<cacheBits)
	}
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
	emitLiteral := func(i int) {
		p := pix[i]
		if cacheBits > 0 {
			idx := (p * 0x1e35a7bd) >> shift
			if cache[idx] == p {
				toks = append(toks, token{kind: 1, a: idx})
				return
			}
			cache[idx] = p
		}
		toks = append(toks, token{kind: 0, a: p})
	}
	for i := 0; i < n; {
		l, d := find(i)
		if l > 0 && lazy && l < 32 && i+1 < n {
			insert(i)
			l2, _ := find(i + 1)
			if l2 > l+1 {
				emitLiteral(i)
				i++
				continue
			}
			// i was inserted already; the loop below must not insert it twice.
			toks = append(toks, token{kind: 2, a: uint32(l), d: uint32(distCode(d, w))})
			for k := 1; k < l; k++ {
				insert(i + k)
			}
			if cacheBits > 0 {
				for k := 0; k < l; k++ {
					p := pix[i+k]
					cache[(p*0x1e35a7bd)>>shift] = p
				}
			}
			i += l
			continue
		}
		if l > 0 {
			toks = append(toks, token{kind: 2, a: uint32(l), d: uint32(distCode(d, w))})
			for k := 0; k < l; k++ {
				insert(i + k)
			}
			if cacheBits > 0 {
				for k := 0; k < l; k++ {
					p := pix[i+k]
					cache[(p*0x1e35a7bd)>>shift] = p
				}
			}
			i += l
			continue
		}
		insert(i)
		emitLiteral(i)
		i++
	}
	return toks
}

// writeImage entropy-codes an image (sub-images and the main image share the
// layout of section 3.7): colour cache, [meta prefix flag], prefix codes, data.
func (e *encoder) writeImage(bw *bitWriter, pix []uint32, w, h, cacheBits, chain int, lazy, main bool) {
	toks := tokenize(pix, w, cacheBits, chain, lazy)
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
