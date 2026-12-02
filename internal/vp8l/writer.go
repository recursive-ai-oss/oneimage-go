package vp8l

import "sort"

// bitWriter writes bits least-significant first.
type bitWriter struct {
	buf []byte
	val uint64
	n   uint
}

func (w *bitWriter) put(v uint32, n uint) {
	w.val |= uint64(v) << w.n
	w.n += n
	for w.n >= 8 {
		w.buf = append(w.buf, byte(w.val))
		w.val >>= 8
		w.n -= 8
	}
}

func (w *bitWriter) flush() []byte {
	if w.n > 0 {
		w.buf = append(w.buf, byte(w.val))
		w.val, w.n = 0, 0
	}
	return w.buf
}

// bitLen returns the number of bits written so far.
func (w *bitWriter) bitLen() int { return len(w.buf)*8 + int(w.n) }

// prefixCode is a canonical prefix code ready for writing.
type prefixCode struct {
	lens  []uint8
	codes []uint32 // bit-reversed, ready for put
	one   bool     // a single symbol: no bits per use
}

// codeLengths computes length-limited Huffman code lengths for a histogram.
// It returns lens with at most limit bits. A histogram with fewer than two
// used symbols gives all zeros.
func codeLengths(hist []uint32, limit int) []uint8 {
	lens := make([]uint8, len(hist))
	type node struct {
		count uint64
		sym   int
	}
	var syms []int
	for s, c := range hist {
		if c > 0 {
			syms = append(syms, s)
		}
	}
	if len(syms) < 2 {
		return lens
	}
	minCount := uint64(1)
	for {
		nodes := make([]node, len(syms))
		for i, s := range syms {
			c := uint64(hist[s])
			if c < minCount {
				c = minCount
			}
			nodes[i] = node{c, s}
		}
		sort.SliceStable(nodes, func(i, j int) bool {
			if nodes[i].count != nodes[j].count {
				return nodes[i].count < nodes[j].count
			}
			return nodes[i].sym < nodes[j].sym
		})
		// Two-queue Huffman construction over the sorted leaves.
		n := len(nodes)
		cnt := make([]uint64, 2*n-1)
		parent := make([]int32, 2*n-1)
		for i := range nodes {
			cnt[i] = nodes[i].count
		}
		li, ii, next := 0, n, n
		pick := func() int {
			if li < n && (ii >= next || cnt[li] <= cnt[ii]) {
				li++
				return li - 1
			}
			ii++
			return ii - 1
		}
		for next < 2*n-1 {
			a := pick()
			b := pick()
			cnt[next] = cnt[a] + cnt[b]
			parent[a], parent[b] = int32(next), int32(next)
			next++
		}
		depth := make([]uint8, 2*n-1)
		maxd := 0
		for i := 2*n - 3; i >= 0; i-- {
			depth[i] = depth[parent[i]] + 1
		}
		for i := 0; i < n; i++ {
			if int(depth[i]) > maxd {
				maxd = int(depth[i])
			}
		}
		if maxd <= limit {
			for i := 0; i < n; i++ {
				lens[nodes[i].sym] = depth[i]
			}
			return lens
		}
		minCount *= 2
	}
}

// makeCode assigns canonical codes to lens.
func makeCode(lens []uint8) prefixCode {
	pc := prefixCode{lens: lens, codes: make([]uint32, len(lens))}
	var count [maxCodeLen + 1]int
	used := 0
	for _, l := range lens {
		if l != 0 {
			count[l]++
			used++
		}
	}
	if used <= 1 {
		pc.one = true
		for i := range pc.lens {
			pc.lens[i] = 0
		}
		return pc
	}
	var next [maxCodeLen + 2]uint32
	code := uint32(0)
	for l := 1; l <= maxCodeLen; l++ {
		code = (code + uint32(count[l-1])) << 1
		next[l] = code
	}
	for s, l := range lens {
		if l != 0 {
			pc.codes[s] = reverseBits(next[l], uint(l))
			next[l]++
		}
	}
	return pc
}

// writeCode writes the description of a prefix code for histogram hist and
// returns the code. alphabet is len(hist).
func writeCode(bw *bitWriter, hist []uint32, limit int) prefixCode {
	lens := codeLengths(hist, limit)
	var used []int
	for s, c := range hist {
		if c > 0 {
			used = append(used, s)
		}
	}
	// Simple codes (section 3.7.2.1.1): one or two symbols below 256.
	if len(used) <= 2 && (len(used) == 0 || used[len(used)-1] < 256) {
		bw.put(1, 1)
		if len(used) == 2 {
			bw.put(1, 1)
		} else {
			bw.put(0, 1)
		}
		first := 0
		if len(used) > 0 {
			first = used[0]
		}
		if first < 2 {
			bw.put(0, 1)
			bw.put(uint32(first), 1)
		} else {
			bw.put(1, 1)
			bw.put(uint32(first), 8)
		}
		if len(used) == 2 {
			bw.put(uint32(used[1]), 8)
			lens[used[0]], lens[used[1]] = 1, 1
		}
		return makeCode(lens)
	}
	if len(used) == 1 {
		// One symbol that does not fit a simple code: a normal code whose
		// single used symbol costs no bits.
		lens[used[0]] = 1
	}
	bw.put(0, 1)
	// Trim trailing zeros and run-length code the lengths (section 3.7.2.1.2).
	last := 0
	for s, l := range lens {
		if l != 0 {
			last = s
		}
	}
	type tok struct{ sym, extra uint8 }
	var toks []tok
	prev := uint8(8)
	for i := 0; i <= last; {
		v := lens[i]
		r := 1
		for i+r <= last && lens[i+r] == v {
			r++
		}
		i += r
		if v == 0 {
			for r >= 3 {
				if r >= 11 {
					n := r
					if n > 138 {
						n = 138
					}
					toks = append(toks, tok{18, uint8(n - 11)})
					r -= n
				} else {
					toks = append(toks, tok{17, uint8(r - 3)})
					r = 0
				}
			}
			for ; r > 0; r-- {
				toks = append(toks, tok{0, 0})
			}
			continue
		}
		if v != prev {
			toks = append(toks, tok{v, 0})
			prev = v
			r--
		}
		for r >= 3 {
			n := r
			if n > 6 {
				n = 6
			}
			toks = append(toks, tok{16, uint8(n - 3)})
			r -= n
		}
		for ; r > 0; r-- {
			toks = append(toks, tok{v, 0})
		}
	}
	// Writing fewer tokens than the alphabet needs a max_symbol field.
	useMax := false
	numTok := len(toks)
	if last+1 < len(lens) {
		useMax = true
		if numTok < 2 {
			toks = append(toks, tok{0, 0})
			numTok = 2
		}
	}
	var clHist [19]uint32
	for _, t := range toks {
		clHist[t.sym]++
	}
	cl := codeLengths(clHist[:], 7)
	nused := 0
	for _, c := range clHist {
		if c > 0 {
			nused++
		}
	}
	if nused == 1 {
		for s, c := range clHist {
			if c > 0 {
				cl[s] = 1
			}
		}
	}
	clc := makeCode(append([]uint8(nil), cl...))
	nCL := 19
	for nCL > 4 && cl[codeLengthOrder[nCL-1]] == 0 {
		nCL--
	}
	bw.put(uint32(nCL-4), 4)
	for i := 0; i < nCL; i++ {
		bw.put(uint32(cl[codeLengthOrder[i]]), 3)
	}
	if useMax {
		bw.put(1, 1)
		v := uint32(numTok - 2)
		nb := uint(2)
		for nb < 16 && v >= 1<<nb {
			nb += 2
		}
		bw.put(uint32(nb-2)/2, 3)
		bw.put(v, nb)
	} else {
		bw.put(0, 1)
	}
	for _, t := range toks {
		if !clc.one {
			bw.put(clc.codes[t.sym], uint(clc.lens[t.sym]))
		}
		switch t.sym {
		case 16:
			bw.put(uint32(t.extra), 2)
		case 17:
			bw.put(uint32(t.extra), 3)
		case 18:
			bw.put(uint32(t.extra), 7)
		}
	}
	return makeCode(lens)
}
