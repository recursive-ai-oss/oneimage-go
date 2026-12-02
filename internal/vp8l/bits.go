// Package vp8l implements the WebP lossless bitstream (RFC 9649 section 3):
// a decoder and an encoder over ARGB pixels.
package vp8l

import (
	"errors"
	"fmt"
)

// ErrInvalid is wrapped by every error that reports a damaged bitstream.
var ErrInvalid = errors.New("invalid VP8L bitstream")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// bitReader reads bits least-significant first (RFC 9649 section 3.2). Reading
// past the end yields zero bits and is reported by eos, so callers can check
// once per symbol instead of once per read.
type bitReader struct {
	buf   []byte
	pos   int
	val   uint64
	nbits uint // valid bits in val
	pad   uint // zero bits appended beyond the end of buf and still counted in nbits
}

func newBitReader(b []byte) *bitReader {
	r := &bitReader{buf: b}
	r.fill()
	return r
}

// fill tops val up to at least 57 bits.
func (r *bitReader) fill() {
	for r.nbits <= 56 {
		var b byte
		if r.pos < len(r.buf) {
			b = r.buf[r.pos]
			r.pos++
		} else {
			r.pad += 8
		}
		r.val |= uint64(b) << r.nbits
		r.nbits += 8
	}
}

// eos reports whether bits beyond the end of the data have been consumed.
func (r *bitReader) eos() bool { return r.pad > r.nbits }

// bits reads n (0..32) bits.
func (r *bitReader) bits(n uint) uint32 {
	if r.nbits < n {
		r.fill()
	}
	v := uint32(r.val & (1<<n - 1))
	r.val >>= n
	r.nbits -= n
	return v
}

func (r *bitReader) bit() bool { return r.bits(1) != 0 }
