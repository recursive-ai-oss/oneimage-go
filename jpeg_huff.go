package oneimage

// Entropy-coded segment reading for the JPEG decoder: the bit reader with
// marker detection (T.81 B.1.1.5 byte stuffing), Huffman table construction
// (Annex C) and the Huffman decoding of sequential and progressive blocks
// (F.2.2 and G.2).

// jpegBits reads the bits of an entropy-coded segment. Bits sit right-aligned
// in acc; n counts them. A byte 0xFF is followed by 0x00 in the data (a
// literal 0xFF) or by a marker code, which ends the segment: from then on the
// reader supplies zero bits and counts them in fake, so the decoder can tell
// that a scan used more bits than the file holds.
type jpegBits struct {
	data   []byte
	pos    int
	acc    uint64
	n      int
	fake   int
	marker byte // marker code that ended the segment, 0 before it is met
}

func (r *jpegBits) fill() {
	for r.n <= 56 {
		if r.marker != 0 {
			r.acc <<= 8
			r.n += 8
			r.fake += 8
			continue
		}
		if r.pos >= len(r.data) {
			r.marker = 0xD9 // the end of the file acts like EOI
			continue
		}
		b := r.data[r.pos]
		if b != 0xFF {
			r.acc = r.acc<<8 | uint64(b)
			r.n += 8
			r.pos++
			continue
		}
		// 0xFF: skip fill bytes, then a stuffed zero or a marker.
		p := r.pos + 1
		for p < len(r.data) && r.data[p] == 0xFF {
			p++
		}
		if p >= len(r.data) {
			r.pos = p
			r.marker = 0xD9
			continue
		}
		if r.data[p] == 0 {
			r.acc = r.acc<<8 | 0xFF
			r.n += 8
			r.pos = p + 1
			continue
		}
		r.marker = r.data[p]
		r.pos = p - 1 // at the 0xFF of the marker
	}
}

// bits returns the next k bits (0 <= k <= 16).
func (r *jpegBits) bits(k int) int {
	if k == 0 {
		return 0
	}
	if r.n < k {
		r.fill()
	}
	r.n -= k
	return int(r.acc>>uint(r.n)) & (1<<uint(k) - 1)
}

func (r *jpegBits) bit() int {
	if r.n < 1 {
		r.fill()
	}
	r.n--
	return int(r.acc>>uint(r.n)) & 1
}

// overrun reports that bits beyond the end of the entropy-coded segment were
// consumed.
func (r *jpegBits) overrun() bool { return r.n < r.fake }

// reset discards buffered bits, as at the start of a scan and after a
// restart marker.
func (r *jpegBits) reset() {
	r.acc, r.n, r.fake = 0, 0, 0
}

// restartMarker aligns to the byte boundary and consumes the restart marker
// RSTm; it reports false when the data does not hold exactly that marker.
func (r *jpegBits) restartMarker(m int) bool {
	if r.n-r.fake >= 8 {
		return false // whole unread bytes before the marker
	}
	r.reset()
	if r.marker == 0 {
		p := r.pos
		if p >= len(r.data) || r.data[p] != 0xFF {
			return false
		}
		for p < len(r.data) && r.data[p] == 0xFF {
			p++
		}
		if p >= len(r.data) {
			return false
		}
		r.marker = r.data[p]
		r.pos = p - 1
	}
	if r.marker != byte(0xD0+m) {
		return false
	}
	r.pos += 2
	r.marker = 0
	return true
}

// jpegHuff is a Huffman decoding table.
type jpegHuff struct {
	look    [512]uint16 // 9-bit lookahead: length<<8 | symbol, 0 for longer codes
	maxcode [18]int32   // largest code of each length, -1 when none
	valoff  [17]int32   // index of the first symbol of each length minus its first code
	vals    [256]uint8
	nvals   int
	ok      bool
}

// build constructs the table from the DHT counts and symbols (Annex C). It
// reports false for an over-subscribed code.
func (h *jpegHuff) build(counts *[16]uint8, syms []uint8) bool {
	*h = jpegHuff{}
	code := int32(0)
	k := int32(0)
	for l := 1; l <= 16; l++ {
		n := int32(counts[l-1])
		h.valoff[l] = k - code
		if n == 0 {
			h.maxcode[l] = -1
		} else {
			if code+n > 1<<uint(l) {
				return false
			}
			for i := int32(0); i < n; i++ {
				c := code + i
				if l <= 9 {
					// Fill every lookahead slot whose prefix is this code.
					base := int(c) << uint(9-l)
					e := uint16(l)<<8 | uint16(syms[k+i])
					for j := 0; j < 1<<uint(9-l); j++ {
						h.look[base+j] = e
					}
				}
			}
			h.maxcode[l] = code + n - 1
			k += n
		}
		code = (code + n) << 1
	}
	h.maxcode[17] = 1 << 30
	copy(h.vals[:], syms)
	h.nvals = int(k)
	h.ok = true
	return true
}

// decode reads one symbol; ok is false for a bit pattern that is no code.
func (r *jpegBits) decode(h *jpegHuff) (int, bool) {
	if r.n < 16 {
		r.fill()
	}
	e := h.look[(r.acc>>uint(r.n-9))&511]
	if e != 0 {
		r.n -= int(e >> 8)
		return int(e & 255), true
	}
	var code int32
	l := 9
	for {
		l++
		if l > 16 {
			return 0, false
		}
		code = int32(r.acc>>uint(r.n-l)) & (1<<uint(l) - 1)
		if h.maxcode[l] >= 0 && code <= h.maxcode[l] {
			break
		}
	}
	r.n -= l
	idx := code + h.valoff[l]
	if idx < 0 || idx >= 256 {
		return 0, false
	}
	return int(h.vals[idx]), true
}

// extend turns the s-bit value v into a signed number (T.81 F.2.2.1).
func jpegExtend(v, s int) int {
	if s == 0 {
		return 0
	}
	if v < 1<<uint(s-1) {
		return v - 1<<uint(s) + 1
	}
	return v
}
