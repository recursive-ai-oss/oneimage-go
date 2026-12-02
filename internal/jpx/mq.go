package jpx

// The MQ arithmetic decoder of T.800 Annex C, the same coder JBIG2 uses.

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

// Context labels of the coding passes (Table D.7 gives their initial states).
const (
	ctxZC0   = 0  // zero coding contexts 0 to 8
	ctxSC0   = 9  // sign coding contexts 9 to 13
	ctxMR0   = 14 // magnitude refinement contexts 14 to 16
	ctxRL    = 17 // run-length
	ctxUNI   = 18 // uniform
	numCtxts = 19
)

type mqDecoder struct {
	data []byte
	bp   int
	c, a uint32
	ct   int
	cx   [numCtxts]uint8
}

func (d *mqDecoder) resetContexts() {
	for i := range d.cx {
		d.cx[i] = 0
	}
	d.cx[ctxZC0] = 4 << 1
	d.cx[ctxRL] = 3 << 1
	d.cx[ctxUNI] = 46 << 1
}

// init starts decoding a codeword segment.
func (d *mqDecoder) init(data []byte) {
	d.data = data
	d.bp = 0
	d.c = uint32(d.at(0)) << 16
	d.byteIn()
	d.c <<= 7
	d.ct -= 7
	d.a = 0x8000
}

func (d *mqDecoder) at(i int) byte {
	if i < len(d.data) {
		return d.data[i]
	}
	return 0xFF
}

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

func (d *mqDecoder) decode(label int) int {
	cx := &d.cx[label]
	st := &mqTable[*cx>>1]
	mps := int(*cx & 1)
	d.a -= st.qe
	var bit int
	if d.c>>16 < st.qe {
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

// rawReader reads the raw (bypass) bits of a lazy-coding segment: bytes
// after an 0xFF carry only seven bits (D.6).
type rawReader struct {
	data []byte
	pos  int
	cur  byte
	n    int // bits left in cur
	prev byte
}

func (r *rawReader) init(data []byte) {
	*r = rawReader{data: data}
}

func (r *rawReader) bit() int {
	if r.n == 0 {
		var b byte = 0xFF
		if r.pos < len(r.data) {
			b = r.data[r.pos]
		}
		r.pos++
		if r.prev == 0xFF {
			r.n = 7
		} else {
			r.n = 8
		}
		r.cur = b
		r.prev = b
	}
	r.n--
	return int(r.cur>>uint(r.n)) & 1
}
