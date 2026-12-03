package jpx

// Tier-1 decoding (T.800 Annex D): the bit-plane coding passes of one
// code-block.

// Neighbour state bits kept per sample.
const (
	fN, fS, fW, fE     = 1 << 0, 1 << 1, 1 << 2, 1 << 3
	fNW, fNE, fSW, fSE = 1 << 4, 1 << 5, 1 << 6, 1 << 7
	fNeg               = 8 // sign bits of N, S, W, E at 8..11
	fSig               = 1 << 12
	fVisit             = 1 << 13
	fRefined           = 1 << 14
	fOwnNeg            = 1 << 15
	fNeighbours        = 0xFF
)

// Code-block style bits (Table A.19).
const (
	styleBypass   = 1 << 0
	styleReset    = 1 << 1
	styleTermAll  = 1 << 2
	styleCausal   = 1 << 3
	stylePredTerm = 1 << 4
	styleSegSym   = 1 << 5
)

var (
	zcLUT   [3][256]uint8 // zero coding context by band class (LL/LH, HL, HH)
	signLUT [256]uint8    // sign context (low 5 bits) and xor bit (bit 5)
)

func init() {
	for f := 0; f < 256; f++ {
		h := f>>2&1 + f>>3&1
		v := f&1 + f>>1&1
		d := f>>4&1 + f>>5&1 + f>>6&1 + f>>7&1
		zcLUT[0][f] = zcLL(h, v, d)
		zcLUT[1][f] = zcLL(v, h, d)
		zcLUT[2][f] = zcHH(h+v, d)
	}
	// Index: bits 0..3 = significance of N, S, W, E; bits 4..7 = their signs.
	for i := 0; i < 256; i++ {
		contrib := func(sigBit, negBit int) int {
			if i>>sigBit&1 == 0 {
				return 0
			}
			if i>>negBit&1 != 0 {
				return -1
			}
			return 1
		}
		v := clampSign(contrib(0, 4) + contrib(1, 5))
		h := clampSign(contrib(2, 6) + contrib(3, 7))
		var ctx, x int
		switch {
		case h == 1 && v == 1:
			ctx = 13
		case h == 1 && v == 0:
			ctx = 12
		case h == 1 && v == -1:
			ctx = 11
		case h == 0 && v == 1:
			ctx = 10
		case h == 0 && v == 0:
			ctx = 9
		case h == 0 && v == -1:
			ctx, x = 10, 1
		case h == -1 && v == 1:
			ctx, x = 11, 1
		case h == -1 && v == 0:
			ctx, x = 12, 1
		default:
			ctx, x = 13, 1
		}
		signLUT[i] = uint8(ctx-ctxSC0) | uint8(x)<<5
	}
}

func clampSign(v int) int {
	if v > 1 {
		return 1
	}
	if v < -1 {
		return -1
	}
	return v
}

// zcLL is Table D.1 for the LL and LH bands (h is the horizontal count).
func zcLL(h, v, d int) uint8 {
	switch {
	case h == 2:
		return 8
	case h == 1 && v >= 1:
		return 7
	case h == 1 && d >= 1:
		return 6
	case h == 1:
		return 5
	case v == 2:
		return 4
	case v == 1:
		return 3
	case d >= 2:
		return 2
	case d == 1:
		return 1
	}
	return 0
}

func zcHH(hv, d int) uint8 {
	switch {
	case d >= 3:
		return 8
	case d == 2 && hv >= 1:
		return 7
	case d == 2:
		return 6
	case d == 1 && hv >= 2:
		return 5
	case d == 1 && hv == 1:
		return 4
	case d == 1:
		return 3
	case hv >= 2:
		return 2
	case hv == 1:
		return 1
	}
	return 0
}

// t1 decodes code-blocks; it owns the scratch buffers so one value serves
// many blocks.
type t1 struct {
	mq     mqDecoder
	raw    rawReader
	flags  []uint16
	data   []int32 // magnitude in half units; the sign is in flags (fOwnNeg)
	w, h   int
	stride int
	class  int // zero coding table: 0 LL/LH, 1 HL, 2 HH
	causal bool
	// work counts the units of effort spent since the block began: one per
	// coded symbol or raw bit, plus one per four samples scanned by a pass.
	work int64
}

func (t *t1) setup(w, h int, class int, style int) {
	t.w, t.h, t.stride = w, h, w+2
	t.class = class
	t.work = 0
	t.causal = style&styleCausal != 0
	n := (w + 2) * (h + 2)
	if cap(t.flags) < n {
		t.flags = make([]uint16, n)
	} else {
		t.flags = t.flags[:n]
		for i := range t.flags {
			t.flags[i] = 0
		}
	}
	if cap(t.data) < w*h {
		t.data = make([]int32, w*h)
	} else {
		t.data = t.data[:w*h]
		for i := range t.data {
			t.data[i] = 0
		}
	}
}

// setSignificant marks sample (x, y) significant and tells its neighbours.
func (t *t1) setSignificant(x, y int, neg bool) {
	s := t.stride
	i := (y+1)*s + x + 1
	f := t.flags
	f[i] |= fSig
	if neg {
		f[i] |= fOwnNeg
	}
	var sn, ss, sw, se uint16
	if neg {
		sn, ss, sw, se = 1<<(fNeg+0), 1<<(fNeg+1), 1<<(fNeg+2), 1<<(fNeg+3)
	}
	// A sample's north neighbour sees it to its south, and so on.
	if !(t.causal && y&3 == 0) {
		f[i-s] |= fS | ss
		f[i-s-1] |= fSE
		f[i-s+1] |= fSW
	}
	f[i+s] |= fN | sn
	f[i+s-1] |= fNE
	f[i+s+1] |= fNW
	f[i-1] |= fE | se
	f[i+1] |= fW | sw
}

func (t *t1) signContext(f uint16) (int, int) {
	idx := f&0xF | (f>>fNeg&0xF)<<4
	v := signLUT[idx]
	return ctxSC0 + int(v&31), int(v >> 5)
}

func (t *t1) decodeSign(x, y int, raw bool) bool {
	if raw {
		return t.raw.bit() == 1
	}
	f := t.flags[(y+1)*t.stride+x+1]
	ctx, xor := t.signContext(f)
	return t.mq.decode(ctx)^xor == 1
}

// sigPass is the significance propagation pass at bit-plane bp.
func (t *t1) sigPass(bp uint, raw bool) {
	zc := &zcLUT[t.class]
	for y0 := 0; y0 < t.h; y0 += 4 {
		for x := 0; x < t.w; x++ {
			for y := y0; y < y0+4 && y < t.h; y++ {
				i := (y+1)*t.stride + x + 1
				f := t.flags[i]
				if f&fSig != 0 || f&fNeighbours == 0 {
					continue
				}
				t.work++
				var bit int
				if raw {
					bit = t.raw.bit()
				} else {
					bit = t.mq.decode(int(zc[f&fNeighbours]))
				}
				t.flags[i] |= fVisit
				if bit == 1 {
					neg := t.decodeSign(x, y, raw)
					t.data[y*t.w+x] = int32(3) << bp
					t.setSignificant(x, y, neg)
				}
			}
		}
	}
}

// refPass is the magnitude refinement pass.
func (t *t1) refPass(bp uint, raw bool) {
	for y0 := 0; y0 < t.h; y0 += 4 {
		for x := 0; x < t.w; x++ {
			for y := y0; y < y0+4 && y < t.h; y++ {
				i := (y+1)*t.stride + x + 1
				f := t.flags[i]
				if f&(fSig|fVisit) != fSig {
					continue
				}
				t.work++
				var bit int
				if raw {
					bit = t.raw.bit()
				} else {
					ctx := ctxMR0
					if f&fRefined != 0 {
						ctx = ctxMR0 + 2
					} else if f&fNeighbours != 0 {
						ctx = ctxMR0 + 1
					}
					bit = t.mq.decode(ctx)
				}
				t.flags[i] |= fRefined
				if bit == 1 {
					t.data[y*t.w+x] += 1 << bp
				} else {
					t.data[y*t.w+x] -= 1 << bp
				}
			}
		}
	}
}

// cleanPass is the cleanup pass.
func (t *t1) cleanPass(bp uint, segSym bool) {
	zc := &zcLUT[t.class]
	for y0 := 0; y0 < t.h; y0 += 4 {
		for x := 0; x < t.w; x++ {
			y := y0
			if y0+4 <= t.h {
				i := (y0+1)*t.stride + x + 1
				s := t.stride
				const busy = fSig | fVisit | fNeighbours
				if t.flags[i]&busy == 0 && t.flags[i+s]&busy == 0 && t.flags[i+2*s]&busy == 0 && t.flags[i+3*s]&busy == 0 {
					t.work++
					if t.mq.decode(ctxRL) == 0 {
						continue
					}
					r := t.mq.decode(ctxUNI)<<1 | t.mq.decode(ctxUNI)
					y = y0 + r
					neg := t.decodeSign(x, y, false)
					t.data[y*t.w+x] = int32(3) << bp
					t.setSignificant(x, y, neg)
					y++
				}
			}
			for ; y < y0+4 && y < t.h; y++ {
				i := (y+1)*t.stride + x + 1
				f := t.flags[i]
				if f&(fSig|fVisit) != 0 {
					continue
				}
				t.work++
				if t.mq.decode(int(zc[f&fNeighbours])) == 1 {
					neg := t.decodeSign(x, y, false)
					t.data[y*t.w+x] = int32(3) << bp
					t.setSignificant(x, y, neg)
				}
			}
		}
	}
	for i := range t.flags {
		t.flags[i] &^= fVisit
	}
	if segSym {
		for k := 0; k < 4; k++ {
			t.mq.decode(ctxUNI)
		}
	}
}

// segment is a run of coding passes sharing one terminated codeword.
type segment struct {
	passes int
	data   []byte
}

// decodeBlock decodes the passes in segs of a block whose first coded
// bit-plane is bp0 (the highest bit-plane index, counting from 0 at the
// least significant). It returns false when the data ask for a bit-plane
// below zero.
func (t *t1) decodeBlock(segs []segment, bp0 int, style int) bool {
	pass := 0 // index of the next pass: 0 is the first cleanup

	scan := int64(t.w*t.h+3) / 4
	t.mq.resetContexts()
	for _, sg := range segs {
		raw := false
		if style&styleBypass != 0 && pass >= 10 && (pass+2)%3 != 2 {
			raw = true
		}
		if raw {
			t.raw.init(sg.data)
		} else {
			t.mq.init(sg.data)
		}
		for k := 0; k < sg.passes; k++ {
			typ := (pass + 2) % 3 // 0 significance, 1 refinement, 2 cleanup
			bpi := bp0 - (pass+2)/3
			if bpi < 0 {
				return false
			}
			bp := uint(bpi)
			t.work += scan
			switch typ {
			case 0:
				t.sigPass(bp, raw)
			case 1:
				t.refPass(bp, raw)
			default:
				t.cleanPass(bp, style&styleSegSym != 0)
			}
			if style&styleReset != 0 {
				t.mq.resetContexts()
			}
			pass++
		}
	}
	return true
}
