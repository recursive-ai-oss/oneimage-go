// Package flate is oneimage's own DEFLATE (RFC 1951) and zlib (RFC 1950)
// implementation. Decoding is streaming and bounded: the caller sets an output
// cap and an expansion-ratio cap, and the reader stops with ErrLimit when
// either is exceeded. Encoding is deterministic: the same bytes and level give
// the same output.
package flate

import "errors"

// Errors returned by the reader.
var (
	// ErrCorrupt reports a stream that breaks RFC 1951 or RFC 1950.
	ErrCorrupt = errors.New("flate: corrupt stream")
	// ErrChecksum reports a zlib trailer that does not match the data.
	ErrChecksum = errors.New("flate: checksum mismatch")
	// ErrLimit reports that the output grew past the caller's byte cap or
	// expansion-ratio cap.
	ErrLimit = errors.New("flate: output limit exceeded")
)

const (
	maxCodeLen   = 15
	numLitLen    = 288
	numDist      = 32
	endOfBlock   = 256
	litTableBits = 10
	dstTableBits = 8
	clTableBits  = 7
)

// RFC 1951 3.2.5: base values and extra bits of length and distance codes.
var lenBase = [29]uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31,
	35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
var lenExtra = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2,
	3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
var distBase = [30]uint16{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193,
	257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577}
var distExtra = [30]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6,
	7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}

// RFC 1951 3.2.7: order in which code-length code lengths are stored.
var clOrder = [19]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}

// Table entries: symbol<<16 | flags<<8 | length. A link entry (flagLink) points
// at a second-level table: offset<<16 | flagLink | subBits.
const (
	flagLink = 0x100
)

// huffTable is a two-level lookup table for a canonical prefix code whose bits
// arrive least-significant first.
type huffTable struct {
	tab      []uint32
	pbits    uint
	subBits  uint
	nonEmpty bool
}

func reverseBits(v uint32, n uint) uint32 {
	var r uint32
	for i := uint(0); i < n; i++ {
		r = r<<1 | v&1
		v >>= 1
	}
	return r
}

// build constructs the table from code lengths. Over-subscribed codes are
// rejected; incomplete codes are accepted only when they hold one symbol of
// one bit, as RFC 1951 3.2.7 allows for a single distance code.
func (h *huffTable) build(lengths []uint8, pbits uint) error {
	var count [maxCodeLen + 1]int
	maxLen := 0
	nsym := 0
	for _, l := range lengths {
		if l != 0 {
			count[l]++
			nsym++
			if int(l) > maxLen {
				maxLen = int(l)
			}
		}
	}
	h.nonEmpty = nsym > 0
	if nsym == 0 {
		// An empty code is legal for distances when the block holds only
		// literals; decoding any symbol from it is an error.
		h.tab = append(h.tab[:0], 0)
		h.pbits = 0
		h.subBits = 0
		return nil
	}
	left := 1
	for l := 1; l <= maxCodeLen; l++ {
		left <<= 1
		left -= count[l]
		if left < 0 {
			return ErrCorrupt
		}
	}
	if left > 0 && (nsym > 1 || maxLen != 1) {
		return ErrCorrupt
	}
	if uint(maxLen) < pbits {
		pbits = uint(maxLen)
	}
	h.pbits = pbits
	h.subBits = uint(maxLen) - pbits
	// RFC 1951 3.2.2: first code of each length.
	count[0] = 0
	var first [maxCodeLen + 2]uint32
	code := uint32(0)
	for l := 1; l <= maxCodeLen; l++ {
		code = (code + uint32(count[l-1])) << 1
		first[l] = code
	}
	size := 1 << pbits
	if cap(h.tab) < size {
		h.tab = make([]uint32, size, size+size/2)
	} else {
		h.tab = h.tab[:size]
		clear(h.tab)
	}
	subSize := 1 << h.subBits
	for sym, l8 := range lengths {
		l := uint(l8)
		if l == 0 {
			continue
		}
		c := first[l]
		first[l]++
		rc := reverseBits(c, l)
		if l <= pbits {
			e := uint32(sym)<<16 | uint32(l)
			for i := rc; i < uint32(size); i += 1 << l {
				h.tab[i] = e
			}
			continue
		}
		idx := rc & uint32(size-1)
		link := h.tab[idx]
		if link == 0 {
			off := len(h.tab)
			h.tab = append(h.tab, make([]uint32, subSize)...)
			link = uint32(off)<<16 | flagLink | uint32(h.subBits)
			h.tab[idx] = link
		}
		off := int(link >> 16)
		e := uint32(sym)<<16 | uint32(l)
		hi := rc >> pbits
		for i := hi; i < uint32(subSize); i += 1 << (l - pbits) {
			h.tab[off+int(i)] = e
		}
	}
	return nil
}

var fixedLit, fixedDist huffTable

func init() {
	var l [numLitLen]uint8
	for i := range l {
		switch {
		case i < 144:
			l[i] = 8
		case i < 256:
			l[i] = 9
		case i < 280:
			l[i] = 7
		default:
			l[i] = 8
		}
	}
	if err := fixedLit.build(l[:], litTableBits); err != nil {
		panic(err)
	}
	var d [numDist]uint8
	for i := range d {
		d[i] = 5
	}
	if err := fixedDist.build(d[:], dstTableBits); err != nil {
		panic(err)
	}
}
