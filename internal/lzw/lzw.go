// Package lzw implements the variable-width LZW coding that GIF uses
// (GIF89a appendix F), in a form TIFF's variants can reuse: codes are packed
// least-significant-bit first or most-significant-bit first, and the code
// width grows either when the table fills (GIF) or one code earlier (TIFF's
// "early change").
//
// The decoder writes into a caller-supplied buffer of the size the image needs,
// so its output can never exceed what the caller has allowed for.
package lzw

import "errors"

// Order is the bit packing of codes within bytes.
type Order uint8

const (
	// LSB packs codes starting at the least significant bit of each byte (GIF).
	LSB Order = iota
	// MSB packs codes starting at the most significant bit (TIFF).
	MSB
)

// Config selects the variant of the coding.
type Config struct {
	// LitWidth is the number of bits of a literal: 2 to 8 for GIF, 8 for TIFF.
	// The clear code is 1<<LitWidth and the end code the one after it.
	LitWidth int
	// Order is the bit packing; the zero value is GIF's.
	Order Order
	// EarlyChange makes the code width grow one code before the table is full,
	// as TIFF's LZW does.
	EarlyChange bool
}

// Errors reported by the decoder.
var (
	// ErrCode: a code refers to a table entry that does not exist.
	ErrCode = errors.New("lzw: code refers to an entry that does not exist")
	// ErrShort: the input ended (or the end code came) before the output was full.
	ErrShort = errors.New("lzw: data ends before the output is full")
	// ErrConfig: the literal width is outside 2 to 8.
	ErrConfig = errors.New("lzw: literal width must be 2 to 8")
)

const (
	maxWidth = 12
	tabSize  = 1 << maxWidth
)

// Decoder holds the string table so that decoding many images reuses it. The
// zero value is ready to use; a Decoder is not safe for concurrent use.
type Decoder struct {
	prefix  [tabSize]uint16
	suffix  [tabSize]byte
	first   [tabSize]byte
	length  [tabSize]uint16
	scratch [tabSize]byte
}

// Decode decodes src into dst and returns the number of bytes written. It stops
// when dst is full or at the end code. It returns ErrShort when src ends, or the
// end code arrives, before dst is full (n then says how much was decoded) and
// ErrCode for a code that names a missing entry. Input left over after dst is
// full, and a missing end code, are not errors.
func (d *Decoder) Decode(dst, src []byte, cfg Config) (n int, err error) {
	lw := cfg.LitWidth
	if lw < 2 || lw > 8 {
		return 0, ErrConfig
	}
	clear := 1 << lw
	eoi := clear + 1
	early := 0
	if cfg.EarlyChange {
		early = 1
	}
	for i := 0; i < clear; i++ {
		d.suffix[i] = byte(i)
		d.first[i] = byte(i)
		d.length[i] = 1
	}
	width := lw + 1
	next := clear + 2
	prev := -1
	var acc uint64
	var nbits int
	pos := 0
	msb := cfg.Order == MSB
	for n < len(dst) {
		// Refill: keep at least width bits available.
		for nbits < width && pos < len(src) {
			if msb {
				acc = acc<<8 | uint64(src[pos])
			} else {
				acc |= uint64(src[pos]) << uint(nbits)
			}
			pos++
			nbits += 8
		}
		if nbits < width {
			return n, ErrShort
		}
		var code int
		if msb {
			code = int(acc>>uint(nbits-width)) & (1<<uint(width) - 1)
		} else {
			code = int(acc) & (1<<uint(width) - 1)
			acc >>= uint(width)
		}
		nbits -= width
		if msb {
			acc &= 1<<uint(nbits) - 1
		}
		switch {
		case code == clear:
			width = lw + 1
			next = clear + 2
			prev = -1
			continue
		case code == eoi:
			return n, ErrShort
		}
		if prev < 0 {
			// The first code after a clear must be a literal.
			if code >= clear {
				return n, ErrCode
			}
			dst[n] = byte(code)
			n++
			prev = code
			continue
		}
		if code > next || (code == next && next >= tabSize) {
			return n, ErrCode
		}
		if next < tabSize {
			var f byte
			if code < next {
				f = d.first[code]
			} else {
				f = d.first[prev]
			}
			d.prefix[next] = uint16(prev)
			d.suffix[next] = f
			d.first[next] = d.first[prev]
			d.length[next] = d.length[prev] + 1
			next++
			if next+early >= 1<<uint(width) && width < maxWidth {
				width++
			}
		}
		l := int(d.length[code])
		if n+l <= len(dst) {
			i := n + l - 1
			c := code
			for ; i >= n; i-- {
				dst[i] = d.suffix[c]
				c = int(d.prefix[c])
			}
			n += l
		} else {
			// Only the head of the string fits.
			i := l - 1
			c := code
			for ; i >= 0; i-- {
				d.scratch[i] = d.suffix[c]
				c = int(d.prefix[c])
			}
			n += copy(dst[n:], d.scratch[:l])
		}
		prev = code
	}
	return n, nil
}
