package vp8

import (
	"math"
	"math/bits"
)

// boolWriter is the boolean entropy encoder of RFC 6386 section 7.3.
type boolWriter struct {
	buf      []byte
	rng      uint32
	bottom   uint32
	bitCount int
}

func newBoolWriter() *boolWriter {
	return &boolWriter{rng: 255, bitCount: 24}
}

func (w *boolWriter) addOne() {
	i := len(w.buf) - 1
	for i >= 0 && w.buf[i] == 255 {
		w.buf[i] = 0
		i--
	}
	if i >= 0 {
		w.buf[i]++
	}
}

func (w *boolWriter) bit(prob uint8, v int) {
	split := 1 + (((w.rng - 1) * uint32(prob)) >> 8)
	if v != 0 {
		w.bottom += split
		w.rng -= split
	} else {
		w.rng = split
	}
	if w.rng >= 128 {
		return
	}
	// Normalise by the number of leading zeros at once when no byte is due
	// and no carry can come out (both hold nearly always); otherwise bit by
	// bit, as the reference encoder does.
	shift := bits.LeadingZeros8(uint8(w.rng))
	if w.bitCount > shift && w.bottom < 1<<(31-uint(shift)) {
		w.rng <<= uint(shift)
		w.bottom <<= uint(shift)
		w.bitCount -= shift
		return
	}
	w.normalizeSlow()
}

// normalizeSlow shifts the range up to at least 128 one bit at a time,
// emitting a byte whenever one is complete and propagating carries.
func (w *boolWriter) normalizeSlow() {
	for w.rng < 128 {
		w.rng <<= 1
		if w.bottom&(1<<31) != 0 {
			w.addOne()
		}
		w.bottom <<= 1
		w.bitCount--
		if w.bitCount == 0 {
			w.buf = append(w.buf, byte(w.bottom>>24))
			w.bottom &= 1<<24 - 1
			w.bitCount = 8
		}
	}
}

func (w *boolWriter) flag(v bool) {
	if v {
		w.bit(128, 1)
	} else {
		w.bit(128, 0)
	}
}

func (w *boolWriter) literal(v, n int) {
	for i := n - 1; i >= 0; i-- {
		w.bit(128, v>>uint(i)&1)
	}
}

// optSigned writes a flag and, for a nonzero value, magnitude and sign.
func (w *boolWriter) optSigned(v, n int) {
	if v == 0 {
		w.flag(false)
		return
	}
	w.flag(true)
	if v < 0 {
		w.literal(-v, n)
		w.flag(true)
	} else {
		w.literal(v, n)
		w.flag(false)
	}
}

// finish flushes the encoder and returns the partition.
func (w *boolWriter) finish() []byte {
	c := w.bitCount
	v := w.bottom
	if v&(1<<uint(32-c)) != 0 {
		w.addOne()
	}
	v <<= uint(c & 7)
	c >>= 3
	for c--; c >= 0; c-- {
		v <<= 8
	}
	for i := 0; i < 4; i++ {
		w.buf = append(w.buf, byte(v>>24))
		v <<= 8
	}
	return w.buf
}

// bitCostTab[p] is -log2(p/256) for a zero bit of probability p.
var bitCostTab = func() (t [257]float32) {
	for p := 1; p <= 256; p++ {
		t[p] = float32(-math.Log2(float64(p) / 256))
	}
	t[0] = t[1]
	return
}()

func bitCost(p uint8, bit int) float32 {
	if bit == 0 {
		return bitCostTab[p]
	}
	return bitCostTab[256-int(p)]
}

// treeStep is one decision on the path to a tree leaf.
type treeStep struct {
	prob int // index into the probability array
	bit  int
}

// treePath finds the decisions that reach leaf value in a tree stored as in
// boolReader.tree.
func treePath(t []int8, value int, node int, path []treeStep) ([]treeStep, bool) {
	for b := 0; b < 2; b++ {
		next := int(t[node+b])
		p := append(path, treeStep{node >> 1, b})
		if next <= 0 {
			if -next == value {
				return p, true
			}
			continue
		}
		if r, ok := treePath(t, value, next, p); ok {
			return r, true
		}
	}
	return nil, false
}

func treeCost(t []int8, probs []uint8, value int) float32 {
	var buf [8]treeStep
	path, _ := treePath(t, value, 0, buf[:0])
	var c float32
	for _, s := range path {
		c += bitCost(probs[s.prob], s.bit)
	}
	return c
}

// bModePaths holds the tree path of every subblock mode, so the mode search
// prices a mode without walking the tree.
var bModePaths = func() (p [10][]treeStep) {
	for m := range p {
		p[m], _ = treePath(bModeTree[:], m, 0, nil)
	}
	return
}()

// treePaths returns the path to every leaf value below n of a tree.
func treePaths(t []int8, n int) [][]treeStep {
	p := make([][]treeStep, n)
	for v := range p {
		p[v], _ = treePath(t, v, 0, nil)
	}
	return p
}

// Paths of the macroblock-header trees, so writing a mode is a table walk.
var (
	kfYModePaths = treePaths(kfYModeTree[:], 5)
	uvModePaths  = treePaths(uvModeTree[:], 4)
	segmentPaths = treePaths(segmentTree[:], 4)
)

// path writes the decisions of a precomputed tree path.
func (w *boolWriter) path(probs []uint8, p []treeStep) {
	for _, s := range p {
		w.bit(probs[s.prob], s.bit)
	}
}

// bModeCostTab is the cost in bits of coding subblock mode m after the above
// mode a and left mode l, at index (a*10+l)*10+m. The key-frame mode
// probabilities are fixed, so the table is built once.
var bModeCostTab = func() (t [1000]float32) {
	for a := 0; a < 10; a++ {
		for l := 0; l < 10; l++ {
			probs := kfBModeProbs[(a*10+l)*9:][:9]
			for m, path := range bModePaths {
				var c float32
				for _, s := range path {
					c += bitCost(probs[s.prob], s.bit)
				}
				t[(a*10+l)*10+m] = c
			}
		}
	}
	return
}()
