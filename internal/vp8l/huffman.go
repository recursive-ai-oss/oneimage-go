package vp8l

// Prefix codes (RFC 9649 section 3.7.2.1) are canonical Huffman codes read
// least-significant bit first, so a code is looked up by its bit-reversed
// value. Each code is a two-level table: rootBits indexed directly, longer
// codes through a sub-table.

const (
	rootBits   = 8
	maxCodeLen = 15
	subFlag    = 1 << 31
)

// huffCode is a decoding table. Entries are len<<16 | symbol; a root entry
// with subFlag set instead holds the sub-table's index bits in bits 16..23
// and its offset in the low 16 bits (sub-table entries store len-rootBits).
type huffCode struct {
	t []uint32
}

func reverseBits(v uint32, n uint) uint32 {
	var r uint32
	for i := uint(0); i < n; i++ {
		r = r<<1 | v&1
		v >>= 1
	}
	return r
}

// buildCode builds the decoding table for the given code lengths. A single
// used symbol costs no bits; an all-zero or over/under-subscribed set of
// lengths is invalid.
func buildCode(lens []uint8) (huffCode, error) {
	var count [maxCodeLen + 1]int
	used, last := 0, 0
	for s, l := range lens {
		if l != 0 {
			count[l]++
			used++
			last = s
		}
	}
	if used == 0 {
		return huffCode{}, invalid("prefix code without symbols")
	}
	t := make([]uint32, 1<<rootBits)
	if used == 1 {
		for i := range t {
			t[i] = uint32(last)
		}
		return huffCode{t}, nil
	}
	left := 1
	for l := 1; l <= maxCodeLen; l++ {
		left = left<<1 - count[l]
		if left < 0 {
			return huffCode{}, invalid("over-subscribed prefix code")
		}
	}
	if left != 0 {
		return huffCode{}, invalid("incomplete prefix code")
	}
	var next [maxCodeLen + 2]uint32
	code := uint32(0)
	for l := 1; l <= maxCodeLen; l++ {
		code = (code + uint32(count[l-1])) << 1
		if l == 1 {
			code = 0
		}
		next[l] = code
	}
	// Canonical codes: shorter first, then by symbol (section 3.7.2.1.2).
	codes := make([]uint32, len(lens))
	for s, l := range lens {
		if l != 0 {
			codes[s] = reverseBits(next[l], uint(l))
			next[l]++
		}
	}
	// Longest code under each root prefix decides the sub-table size.
	var subMax [1 << rootBits]uint8
	for s, l := range lens {
		if l > rootBits {
			p := codes[s] & (1<<rootBits - 1)
			if l > subMax[p] {
				subMax[p] = l
			}
		}
	}
	for p, m := range subMax {
		if m == 0 {
			continue
		}
		nb := uint32(m - rootBits)
		t[p] = subFlag | nb<<16 | uint32(len(t))
		t = append(t, make([]uint32, 1<<nb)...)
	}
	for s, l := range lens {
		switch {
		case l == 0:
		case l <= rootBits:
			e := uint32(l)<<16 | uint32(s)
			for i := codes[s]; i < 1<<rootBits; i += 1 << l {
				t[i] = e
			}
		default:
			p := codes[s] & (1<<rootBits - 1)
			root := t[p]
			nb := (root >> 16) & 0xff
			off := root & 0xffff
			e := uint32(l-rootBits)<<16 | uint32(s)
			for i := codes[s] >> rootBits; i < 1<<nb; i += 1 << (l - rootBits) {
				t[off+i] = e
			}
		}
	}
	return huffCode{t}, nil
}

// read decodes one symbol.
func (c *huffCode) read(r *bitReader) int {
	if r.nbits < 32 {
		r.fill()
	}
	e := c.t[r.val&(1<<rootBits-1)]
	if e&subFlag != 0 {
		nb := (e >> 16) & 0xff
		e = c.t[(e&0xffff)+uint32(r.val>>rootBits)&(1<<nb-1)]
		n := rootBits + uint(e>>16)
		r.val >>= n
		r.nbits -= n
		return int(e & 0xffff)
	}
	n := uint(e >> 16)
	r.val >>= n
	r.nbits -= n
	return int(e & 0xffff)
}
