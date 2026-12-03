package vp8l

import (
	"math/bits"
	"runtime"
	"sync"

	"recursiveai.org/go/oneimage/internal/par"
)

// Options controls the lossless encoder.
type Options struct {
	// Effort is 0 (fastest) to 6 (smallest output).
	Effort int
	// Workers caps the goroutines used; 0 means runtime.GOMAXPROCS. The output
	// does not depend on it.
	Workers int
}

// Encode writes a lossless bitstream (header included) for ARGB pixels, one
// uint32 per pixel with alpha in the top byte. It encodes with several
// configurations, as many as the effort allows, and returns the smallest.
// The result depends only on the pixels and the options.
func Encode(pix []uint32, w, h int, opt Options) []byte {
	body := EncodeStream(pix, w, h, opt)
	hasAlpha := false
	for _, p := range pix {
		if p>>24 != 255 {
			hasAlpha = true
			break
		}
	}
	hdr := make([]byte, 5, 5+len(body))
	hdr[0] = 0x2f
	b := uint32(w-1) | uint32(h-1)<<14
	if hasAlpha {
		b |= 1 << 28
	}
	hdr[1], hdr[2], hdr[3], hdr[4] = byte(b), byte(b>>8), byte(b>>16), byte(b>>24)
	return append(hdr, body...)
}

// EncodeStream is Encode without the five-byte header: the form an ALPH chunk
// holds.
func EncodeStream(pix []uint32, w, h int, opt Options) []byte {
	if opt.Effort < 0 {
		opt.Effort = 0
	}
	if opt.Effort > 6 {
		opt.Effort = 6
	}
	e := &encoder{w: w, h: h, orig: pix, effort: opt.Effort, workers: opt.Workers}
	cands := e.candidates()
	// Candidates that differ only in colour cache size share their transforms
	// and their backward references, so each such group is prepared once.
	type group struct {
		key config
		idx []int
	}
	var groups []group
	for i, c := range cands {
		k := c
		k.cacheBits = 0
		found := false
		for gi := range groups {
			if groups[gi].key == k {
				groups[gi].idx = append(groups[gi].idx, i)
				found = true
				break
			}
		}
		if !found {
			groups = append(groups, group{k, []int{i}})
		}
	}
	workers := opt.Workers
	if workers < 1 {
		workers = runtime.GOMAXPROCS(0)
	}
	if len(pix) < 1<<14 {
		workers = 1
	}
	e.inner = max(1, workers/len(groups))
	results := make([][]byte, len(cands))
	runGroup := func(g group) {
		var bw bitWriter
		px, pw := e.transform(&bw, g.key)
		ms := findMatches(px, pw, g.key.chain, g.key.lazy, e.inner)
		var wg sync.WaitGroup
		for _, ci := range g.idx {
			c := bitWriter{buf: append([]byte(nil), bw.buf...), val: bw.val, n: bw.n}
			write := func() {
				e.writeTokens(&c, px, pw, cands[ci].cacheBits, ms, true)
				results[ci] = c.flush()
			}
			if workers > 1 && len(g.idx) > 1 {
				wg.Add(1)
				go func() { defer wg.Done(); write() }()
			} else {
				write()
			}
		}
		wg.Wait()
	}
	if workers > 1 && len(groups) > 1 {
		var wg sync.WaitGroup
		for _, g := range groups {
			wg.Add(1)
			go func() { defer wg.Done(); runGroup(g) }()
		}
		wg.Wait()
	} else {
		for _, g := range groups {
			runGroup(g)
		}
	}
	var best []byte
	for _, out := range results {
		if best == nil || len(out) < len(best) {
			best = out
		}
	}
	return best
}

type encoder struct {
	w, h    int
	orig    []uint32
	effort  int
	workers int // goroutine cap of the whole encode
	inner   int // goroutines each candidate group may use

	palette []uint32 // set when the image has at most 256 colours
}

// config is one set of choices the encoder tries.
type config struct {
	palette   int // 0 none, 1 first-seen order, 2 sorted order
	predictor bool
	predBits  uint
	cross     bool
	cacheBits int
	chain     int
	lazy      bool
}

func (e *encoder) candidates() []config {
	f := e.effort
	chain := [...]int{4, 8, 16, 32, 64, 128, 256}[f]
	lazy := f >= 3
	var out []config
	e.findPalette()
	pb := uint(4)
	if e.w*e.h > 1<<18 {
		pb = 5
	}
	if e.palette != nil {
		for _, cb := range cacheChoices(f, true) {
			out = append(out, config{palette: 1, cacheBits: cb, chain: chain, lazy: lazy})
		}
		if f >= 3 {
			out = append(out, config{palette: 2, cacheBits: 0, chain: chain, lazy: lazy})
		}
		if f >= 5 {
			out = append(out, config{predictor: true, predBits: pb, cacheBits: 0, chain: chain, lazy: lazy})
		}
		return out
	}
	for _, cb := range cacheChoices(f, false) {
		out = append(out, config{predictor: true, predBits: pb, cross: f >= 2, cacheBits: cb, chain: chain, lazy: lazy})
	}
	if f >= 4 {
		out = append(out, config{predictor: true, predBits: pb ^ 1, cross: true, cacheBits: 0, chain: chain, lazy: lazy})
	}
	if f >= 5 {
		out = append(out, config{predictor: false, cacheBits: 0, chain: chain, lazy: lazy})
	}
	return out
}

func cacheChoices(effort int, pal bool) []int {
	switch {
	case effort == 0:
		return []int{0}
	case effort <= 2:
		if pal {
			return []int{0}
		}
		return []int{0, 8}
	case effort <= 4:
		return []int{0, 6, 10}
	}
	return []int{0, 4, 6, 8, 10}
}

// findPalette collects the distinct colours when there are at most 256.
func (e *encoder) findPalette() {
	seen := make(map[uint32]struct{}, 256)
	var list []uint32
	for _, p := range e.orig {
		if _, ok := seen[p]; !ok {
			if len(list) == 256 {
				return
			}
			seen[p] = struct{}{}
			list = append(list, p)
		}
	}
	e.palette = list
}

// transform writes the transforms of one configuration and returns the image
// the entropy coder then sees and its width.
func (e *encoder) transform(bw *bitWriter, c config) ([]uint32, int) {
	pix := e.orig
	w := e.w
	switch {
	case c.palette != 0:
		pal := append([]uint32(nil), e.palette...)
		if c.palette == 2 {
			sortPalette(pal)
		}
		pix, w = e.applyPalette(bw, pix, pal)
	default:
		bw.put(1, 1)
		bw.put(subtractGreenTransform, 2)
		pix = subtractGreen(pix)
		if c.predictor {
			pix = e.applyPredictor(bw, pix, c.predBits)
			if c.cross {
				pix = e.applyCross(bw, pix, c.predBits)
			}
		}
	}
	bw.put(0, 1) // no more transforms
	return pix, w
}

func sortPalette(p []uint32) {
	// Sorting by value tends to give small deltas between neighbours.
	for i := 1; i < len(p); i++ {
		for j := i; j > 0 && p[j] < p[j-1]; j-- {
			p[j], p[j-1] = p[j-1], p[j]
		}
	}
}

func subtractGreen(pix []uint32) []uint32 {
	out := make([]uint32, len(pix))
	for i, p := range pix {
		g := p >> 8 & 0xff
		r := (p>>16 - g) & 0xff
		b := (p - g) & 0xff
		out[i] = p&0xff00ff00 | r<<16 | b
	}
	return out
}

// sub is the per-channel difference a - b modulo 256.
func sub(a, b uint32) uint32 {
	lo := ((a & 0x00ff00ff) | 0x01000100) - (b & 0x00ff00ff)
	hi := (((a >> 8) & 0x00ff00ff) | 0x01000100) - ((b >> 8) & 0x00ff00ff)
	return lo&0x00ff00ff | (hi&0x00ff00ff)<<8
}

// applyPalette writes a colour indexing transform and returns the packed
// index image and its width.
func (e *encoder) applyPalette(bw *bitWriter, pix, pal []uint32) ([]uint32, int) {
	index := make(map[uint32]uint32, len(pal))
	for i, c := range pal {
		index[c] = uint32(i)
	}
	n := len(pal)
	var wb uint
	switch {
	case n <= 2:
		wb = 3
	case n <= 4:
		wb = 2
	case n <= 16:
		wb = 1
	}
	bw.put(1, 1)
	bw.put(colorIndexingTransform, 2)
	bw.put(uint32(n-1), 8)
	delta := make([]uint32, n)
	for i, c := range pal {
		if i == 0 {
			delta[i] = c
		} else {
			delta[i] = sub(c, pal[i-1])
		}
	}
	e.writeImage(bw, delta, n, 1, 0, 8, false, false)
	w := e.w
	pw := subSize(w, wb)
	out := make([]uint32, pw*e.h)
	bpp := uint(8) >> wb
	for y := 0; y < e.h; y++ {
		for x := 0; x < w; x++ {
			idx := index[pix[y*w+x]]
			o := y*pw + x>>wb
			out[o] |= idx << (8 + bpp*uint(x&(1<<wb-1)))
		}
	}
	for i := range out {
		out[i] |= 0xff000000
	}
	return out, pw
}

// applyPredictor chooses a predictor mode per tile, writes the transform and
// returns the residual image (section 4.1).
func (e *encoder) applyPredictor(bw *bitWriter, pix []uint32, tb uint) []uint32 {
	w, h := e.w, e.h
	tw, th := subSize(w, tb), subSize(h, tb)
	modes := make([]uint32, tw*th)
	res := make([]uint32, len(pix))
	// First row and column use fixed predictors regardless of the mode.
	res[0] = sub(pix[0], 0xff000000)
	for x := 1; x < w; x++ {
		res[x] = sub(pix[x], pix[x-1])
	}
	for y := 1; y < h; y++ {
		res[y*w] = sub(pix[y*w], pix[(y-1)*w])
	}
	tile := 1 << tb
	par.Rows(e.inner, th, int64(len(pix))*14, func(lo, hi int) {
		for ty := lo; ty < hi; ty++ {
			for tx := 0; tx < tw; tx++ {
				x0, y0 := tx*tile, ty*tile
				x1, y1 := min(x0+tile, w), min(y0+tile, h)
				if x0 == 0 {
					x0 = 1
				}
				if y0 == 0 {
					y0 = 1
				}
				best, bestCost := uint32(0), uint64(1<<62)
				nm := 14
				if e.effort == 0 {
					nm = 0
				}
				if nm == 0 {
					best = 11
				}
				for m := 0; m < nm; m++ {
					var cost uint64
					for y := y0; y < y1; y++ {
						for x := x0; x < x1; x++ {
							i := y*w + x
							p := predict(uint32(m), pix[i-1], pix[i-w], pix[i-w+1], pix[i-w-1])
							cost += residualCost(sub(pix[i], p))
						}
					}
					if cost < bestCost {
						best, bestCost = uint32(m), cost
					}
				}
				modes[ty*tw+tx] = best
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; x++ {
						i := y*w + x
						p := predict(best, pix[i-1], pix[i-w], pix[i-w+1], pix[i-w-1])
						res[i] = sub(pix[i], p)
					}
				}
			}
		}
	})
	bw.put(1, 1)
	bw.put(predictorTransform, 2)
	bw.put(uint32(tb-2), 3)
	img := make([]uint32, len(modes))
	for i, m := range modes {
		img[i] = 0xff000000 | m<<8
	}
	e.writeImage(bw, img, tw, th, 0, 8, false, false)
	return res
}

var costTab = func() (t [256]uint8) {
	for v := 0; v < 256; v++ {
		a := v
		if a > 127 {
			a = 256 - a
		}
		t[v] = uint8(bits.Len(uint(a))*2 + 1)
		if a == 0 {
			t[v] = 0
		}
	}
	return
}()

// residualCost estimates the bits a residual pixel takes.
func residualCost(r uint32) uint64 {
	return uint64(costTab[r>>24]) + uint64(costTab[r>>16&0xff]) + uint64(costTab[r>>8&0xff]) + uint64(costTab[r&0xff])
}

func deltaCT(t, c int8) int { return (int(t) * int(c)) >> 5 }

// applyCross chooses colour transform multipliers per tile, writes the
// transform and returns the transformed image (section 4.2).
func (e *encoder) applyCross(bw *bitWriter, pix []uint32, tb uint) []uint32 {
	w, h := e.w, e.h
	tw, th := subSize(w, tb), subSize(h, tb)
	elems := make([]uint32, tw*th)
	out := make([]uint32, len(pix))
	tile := 1 << tb
	par.Rows(e.inner, th, int64(len(pix))*48, func(lo, hi int) {
		for ty := lo; ty < hi; ty++ {
			for tx := 0; tx < tw; tx++ {
				x0, y0 := tx*tile, ty*tile
				x1, y1 := min(x0+tile, w), min(y0+tile, h)
				// cost of the red channel for a g2r value
				costR := func(g2r int8) uint64 {
					var c uint64
					for y := y0; y < y1; y++ {
						for x := x0; x < x1; x++ {
							p := pix[y*w+x]
							r := byte(int(p>>16&0xff) - deltaCT(g2r, int8(p>>8)))
							c += uint64(costTab[r])
						}
					}
					return c
				}
				costB := func(g2b, r2b int8) uint64 {
					var c uint64
					for y := y0; y < y1; y++ {
						for x := x0; x < x1; x++ {
							p := pix[y*w+x]
							b := byte(int(p&0xff) - deltaCT(g2b, int8(p>>8)) - deltaCT(r2b, int8(p>>16)))
							c += uint64(costTab[b])
						}
					}
					return c
				}
				g2r := search(func(v int8) uint64 { return costR(v) }, 0)
				g2b := search(func(v int8) uint64 { return costB(v, 0) }, 0)
				r2b := search(func(v int8) uint64 { return costB(g2b, v) }, 0)
				elems[ty*tw+tx] = 0xff000000 | uint32(uint8(r2b))<<16 | uint32(uint8(g2b))<<8 | uint32(uint8(g2r))
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; x++ {
						p := pix[y*w+x]
						g := int8(p >> 8)
						r := int(p >> 16 & 0xff)
						b := int(p & 0xff)
						nr := r - deltaCT(g2r, g)
						nb := b - deltaCT(g2b, g) - deltaCT(r2b, int8(r))
						out[y*w+x] = p&0xff00ff00 | uint32(nr&0xff)<<16 | uint32(nb&0xff)
					}
				}
			}
		}
	})
	bw.put(1, 1)
	bw.put(crossColorTransform, 2)
	bw.put(uint32(tb-2), 3)
	e.writeImage(bw, elems, tw, th, 0, 8, false, false)
	return out
}

// search finds a multiplier with a low cost: a coarse scan, then refinement.
func search(cost func(int8) uint64, start int8) int8 {
	best, bc := start, cost(start)
	for v := -128; v < 128; v += 16 {
		if c := cost(int8(v)); c < bc {
			best, bc = int8(v), c
		}
	}
	for step := 8; step >= 1; step >>= 1 {
		for _, d := range [2]int{-step, step} {
			v := int(best) + d
			if v < -128 || v > 127 {
				continue
			}
			if c := cost(int8(v)); c < bc {
				best, bc = int8(v), c
			}
		}
	}
	return best
}
