package jbig2

// The arithmetic (MQ) decoder of T.88 Annex E, with the integer decoding
// procedures of Annex A built on it.

// mqState is one row of Table E.1: the probability estimate, the next state
// after a more or less probable symbol, and whether the sense of the more
// probable symbol flips on a less probable one.
type mqState struct {
	qe         uint32
	nmps, nlps uint8
	flip       bool
}

var mqTable = [47]mqState{
	{0x5601, 1, 1, true}, {0x3401, 2, 6, false}, {0x1801, 3, 9, false},
	{0x0AC1, 4, 12, false}, {0x0521, 5, 29, false}, {0x0221, 38, 33, false},
	{0x5601, 7, 6, true}, {0x5401, 8, 14, false}, {0x4801, 9, 14, false},
	{0x3801, 10, 14, false}, {0x3001, 11, 17, false}, {0x2401, 12, 18, false},
	{0x1C01, 13, 20, false}, {0x1601, 29, 21, false}, {0x5601, 15, 14, true},
	{0x5401, 16, 14, false}, {0x5101, 17, 15, false}, {0x4801, 18, 16, false},
	{0x3801, 19, 17, false}, {0x3401, 20, 18, false}, {0x3001, 21, 19, false},
	{0x2801, 22, 19, false}, {0x2401, 23, 20, false}, {0x2201, 24, 21, false},
	{0x1C01, 25, 22, false}, {0x1801, 26, 23, false}, {0x1601, 27, 24, false},
	{0x1401, 28, 25, false}, {0x1201, 29, 26, false}, {0x1101, 30, 27, false},
	{0x0AC1, 31, 28, false}, {0x09C1, 32, 29, false}, {0x08A1, 33, 30, false},
	{0x0521, 34, 31, false}, {0x0441, 35, 32, false}, {0x02A1, 36, 33, false},
	{0x0221, 37, 34, false}, {0x0141, 38, 35, false}, {0x0111, 39, 36, false},
	{0x0085, 40, 37, false}, {0x0049, 41, 38, false}, {0x0025, 42, 39, false},
	{0x0015, 43, 40, false}, {0x0009, 44, 41, false}, {0x0005, 45, 42, false},
	{0x0001, 45, 43, false}, {0x5601, 46, 46, false},
}

// mqDecoder reads one arithmetic-coded segment. A context is one byte: the
// state index in the upper bits and the more probable symbol in bit 0.
type mqDecoder struct {
	data []byte
	bp   int
	c, a uint32
	ct   int
}

func newMQ(data []byte) *mqDecoder {
	d := &mqDecoder{data: data}
	d.c = uint32(d.at(0)) << 16
	d.byteIn()
	d.c <<= 7
	d.ct -= 7
	d.a = 0x8000
	return d
}

// at returns byte i, or 0xFF past the end: the coder then sees an endless
// marker and feeds 1 bits, as the standard prescribes at the end of data.
func (d *mqDecoder) at(i int) byte {
	if i < len(d.data) {
		return d.data[i]
	}
	return 0xFF
}

// byteIn is BYTEIN of E.3.4.
func (d *mqDecoder) byteIn() {
	if d.at(d.bp) == 0xFF {
		b1 := d.at(d.bp + 1)
		if b1 > 0x8F {
			d.c += 0xFF00
			d.ct = 8
		} else {
			d.bp++
			d.c += uint32(b1) << 9
			d.ct = 7
		}
		return
	}
	d.bp++
	d.c += uint32(d.at(d.bp)) << 8
	d.ct = 8
}

// decode returns the next decision for context cx (DECODE of E.3.2: the less
// probable sub-interval is the lower one, so the code register is compared
// with Qe).
func (d *mqDecoder) decode(cx *uint8) int {
	st := &mqTable[*cx>>1]
	mps := int(*cx & 1)
	d.a -= st.qe
	var bit int
	if d.c>>16 < st.qe {
		// LPS_EXCHANGE
		if d.a < st.qe {
			bit = mps
			*cx = st.nmps<<1 | uint8(mps)
		} else {
			bit = 1 - mps
			if st.flip {
				mps = 1 - mps
			}
			*cx = st.nlps<<1 | uint8(mps)
		}
		d.a = st.qe
	} else {
		d.c -= st.qe << 16
		if d.a&0x8000 != 0 {
			return mps
		}
		// MPS_EXCHANGE
		if d.a < st.qe {
			bit = 1 - mps
			if st.flip {
				mps = 1 - mps
			}
			*cx = st.nlps<<1 | uint8(mps)
		} else {
			bit = mps
			*cx = st.nmps<<1 | uint8(mps)
		}
	}
	// RENORMD
	for {
		if d.ct == 0 {
			d.byteIn()
		}
		d.a <<= 1
		d.c <<= 1
		d.ct--
		if d.a&0x8000 != 0 {
			break
		}
	}
	return bit
}

// decodeInt is the integer decoding procedure of A.2. oob reports the
// out-of-band value.
func (d *mqDecoder) decodeInt(cx []uint8) (v int64, oob bool) {
	prev := 1
	bit := func() int {
		b := d.decode(&cx[prev])
		if prev < 256 {
			prev = prev<<1 | b
		} else {
			prev = (prev<<1|b)&511 | 256
		}
		return b
	}
	s := bit()
	var n int
	var off int64
	switch {
	case bit() == 0:
		n, off = 2, 0
	case bit() == 0:
		n, off = 4, 4
	case bit() == 0:
		n, off = 6, 20
	case bit() == 0:
		n, off = 8, 84
	case bit() == 0:
		n, off = 12, 340
	default:
		n, off = 32, 4436
	}
	for i := 0; i < n; i++ {
		v = v<<1 | int64(bit())
	}
	v += off
	if s == 0 {
		return v, false
	}
	if v > 0 {
		return -v, false
	}
	return 0, true
}

// decodeIAID is the symbol ID decoding procedure of A.3; cx holds
// 1<<(codeLen+1) contexts.
func (d *mqDecoder) decodeIAID(cx []uint8, codeLen int) int {
	prev := 1
	for i := 0; i < codeLen; i++ {
		prev = prev<<1 | d.decode(&cx[prev])
	}
	return prev - 1<<codeLen
}
