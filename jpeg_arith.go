package oneimage

// QM arithmetic decoding for JPEG (T.81 Annex D and F.2.4, G.1.3). The
// decoder is the one of D.2 with the statistical models of F.1.4.4.

// jpegArith is the arithmetic decoder of one entropy-coded segment.
type jpegArith struct {
	data   []byte
	pos    int
	c      uint32 // Cx in the high 16 bits, C-low below
	a      uint32
	ct     int
	ended  bool // a marker or the end of the data was reached
	fake   int  // zero bytes supplied after the end
	dcStat [4][64]uint8
	acStat [4][256]uint8
}

// start initialises the decoder at pos (D.2.7) and clears the statistics.
func (d *jpegArith) start(data []byte, pos int) {
	*d = jpegArith{data: data, pos: pos}
	d.byteIn()
	d.c <<= 8
	d.byteIn()
	d.c <<= 8
	d.a = 0x10000
	d.ct = 0
}

// restart re-initialises after a restart marker, keeping the data.
func (d *jpegArith) restart(pos int) { d.start(d.data, pos) }

// byteIn is the Byte_in procedure (Figure D.20): stuffed zeros are dropped, a
// marker ends the data and supplies zeros.
func (d *jpegArith) byteIn() {
	d.ct = 8
	if d.ended {
		d.fake++
		return
	}
	if d.pos >= len(d.data) {
		d.ended = true
		d.fake++
		return
	}
	b := d.data[d.pos]
	if b != 0xFF {
		d.c += uint32(b) << 8
		d.pos++
		return
	}
	p := d.pos + 1
	for p < len(d.data) && d.data[p] == 0xFF {
		p++
	}
	if p < len(d.data) && d.data[p] == 0 {
		d.c += 0xFF00
		d.pos = p + 1
		return
	}
	d.ended = true
	d.fake++
	if p < len(d.data) {
		d.pos = p - 1
	} else {
		d.pos = p
	}
}

// decode returns the next binary decision for the context st (Figure D.16).
func (d *jpegArith) decode(st *uint8) int {
	s := *st
	idx := s & 0x7f
	mps := s >> 7
	e := &jpegQe[idx]
	qe := uint32(e.qe)
	d.a -= qe
	var dec uint8
	if d.c>>16 < d.a {
		if d.a >= 0x8000 {
			return int(mps)
		}
		// Conditional exchange on the MPS path (Figure D.18).
		if d.a < qe {
			dec = 1 - mps
			if e.switchMP != 0 {
				mps = 1 - mps
			}
			idx = e.nlps
		} else {
			dec = mps
			idx = e.nmps
		}
	} else {
		d.c -= d.a << 16
		// Conditional exchange on the LPS path (Figure D.17).
		if d.a < qe {
			dec = mps
			idx = e.nmps
		} else {
			dec = 1 - mps
			if e.switchMP != 0 {
				mps = 1 - mps
			}
			idx = e.nlps
		}
		d.a = qe
	}
	*st = mps<<7 | idx
	// Renormalisation (Figure D.19).
	for {
		if d.ct == 0 {
			d.byteIn()
		}
		d.a <<= 1
		d.c <<= 1
		d.ct--
		if d.a >= 0x8000 {
			break
		}
	}
	return int(dec)
}

// fixed decodes a decision with the fixed estimate Qe = 0x5A1D, MPS = 0 that
// signs and refinement bits use.
func (d *jpegArith) fixed() int {
	var st uint8
	return d.decode(&st)
}

// overrun reports that more bytes were consumed than the segment holds.
// The decoder reads two bytes ahead, so a few zero bytes are normal.
func (d *jpegArith) overrun() bool { return d.fake > 8 }

// decodeMagnitude decodes the magnitude category and bits of a non-zero value
// after its sign (Figures F.23 and F.24). first is the context of the
// "Sz < 1" decision, x1 the one of "Sz < 2" and xs the base of the X2.. run;
// the bits use the context 14 above the last X context reached.
func (d *jpegArith) magnitude(first, x1 *uint8, xs []uint8) (int, bool) {
	m := d.decode(first)
	if m == 0 {
		return 0, true
	}
	st := 0
	if d.decode(x1) == 0 {
		return 1, true
	}
	m = 2
	for d.decode(&xs[st]) != 0 {
		m <<= 1
		st++
		if m == 0x8000 {
			return 0, false
		}
	}
	v := m
	bit := &xs[st+14]
	for m >>= 1; m != 0; m >>= 1 {
		if d.decode(bit) != 0 {
			v |= m
		}
	}
	return v, true
}

// dcDiff decodes one DC difference (F.2.4.1) with the statistics st, the
// conditioning bounds l and u, and the classification ctx of the previous
// difference of the component, which it updates.
func (d *jpegArith) dcDiff(st *[64]uint8, ctx *int, l, u uint8) (int, bool) {
	s0 := *ctx
	if d.decode(&st[s0]) == 0 {
		*ctx = 0
		return 0, true
	}
	neg := d.decode(&st[s0+1])
	sz, ok := d.magnitude(&st[s0+2+neg], &st[20], st[21:])
	if !ok {
		return 0, false
	}
	v := sz + 1
	if neg != 0 {
		v = -v
	}
	a := v
	if a < 0 {
		a = -a
	}
	switch {
	case a <= (1<<l)>>1:
		*ctx = 0
	case a <= 1<<u:
		*ctx = 4
	default:
		*ctx = 12
	}
	if v < 0 && *ctx != 0 {
		*ctx += 4
	}
	return v, true
}

// acValue decodes the sign and magnitude of a non-zero AC value at zig-zag
// position k (F.2.4.3), where st holds the 3*(k-1)-based contexts and kx is
// the conditioning threshold.
func (d *jpegArith) acValue(st *[256]uint8, k, kx int) (int, bool) {
	base := 3 * (k - 1)
	neg := d.fixed()
	xs := 189
	if k > kx {
		xs = 217
	}
	sz, ok := d.magnitude(&st[base+2], &st[base+2], st[xs:])
	if !ok {
		return 0, false
	}
	v := sz + 1
	if neg != 0 {
		v = -v
	}
	return v, true
}
