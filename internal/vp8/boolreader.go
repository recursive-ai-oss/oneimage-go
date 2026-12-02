// Package vp8 implements the VP8 key-frame codec used by lossy WebP
// (RFC 6386): a decoder to planar YUV 4:2:0 and an encoder from it.
package vp8

import (
	"errors"
	"fmt"
	mbits "math/bits"
)

// ErrInvalid is wrapped by every error that reports a damaged bitstream.
var ErrInvalid = errors.New("invalid VP8 bitstream")

// ErrOverLimit is returned when a frame's planes would pass the byte limit given
// to [Decode]; it is not a damaged stream.
var ErrOverLimit = errors.New("VP8 frame larger than the byte limit")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// boolReader is the boolean entropy decoder of RFC 6386 section 7. value
// holds bits+8 significant bits; the top eight are compared with the split.
// Bytes are loaded only when needed, and eof is set when the decoder needs a
// byte beyond the end of its partition, which marks a truncated stream.
type boolReader struct {
	buf   []byte
	pos   int
	value uint64
	rng   uint32 // range - 1
	bits  int
	eof   bool
}

func newBoolReader(b []byte) boolReader {
	r := boolReader{buf: b, rng: 254, bits: -8}
	r.load()
	return r
}

func (b *boolReader) load() {
	if b.pos+7 <= len(b.buf) {
		p := b.buf[b.pos : b.pos+7]
		v := uint64(p[0])<<48 | uint64(p[1])<<40 | uint64(p[2])<<32 | uint64(p[3])<<24 | uint64(p[4])<<16 | uint64(p[5])<<8 | uint64(p[6])
		b.value = b.value<<56 | v
		b.bits += 56
		b.pos += 7
		return
	}
	if b.pos < len(b.buf) {
		b.value = b.value<<8 | uint64(b.buf[b.pos])
		b.pos++
		b.bits += 8
	} else if !b.eof {
		b.value <<= 8
		b.bits += 8
		b.eof = true
	} else {
		b.bits = 0
	}
}

// bit decodes one boolean whose probability of being zero is prob/256.
func (b *boolReader) bit(prob uint8) int {
	if b.bits < 0 {
		b.load()
	}
	pos := uint(b.bits)
	split := (b.rng * uint32(prob)) >> 8
	var bit int
	var r uint32
	if uint32(b.value>>pos) > split {
		r = b.rng - split
		b.value -= uint64(split+1) << pos
		bit = 1
	} else {
		r = split + 1
	}
	shift := uint(7 ^ (mbits.Len32(r) - 1))
	b.bits -= int(shift)
	b.rng = r<<shift - 1
	return bit
}

func (b *boolReader) flag() bool { return b.bit(128) != 0 }

// literal reads an n-bit unsigned value, most significant bit first.
func (b *boolReader) literal(n int) int {
	v := 0
	for ; n > 0; n-- {
		v = v<<1 | b.bit(128)
	}
	return v
}

// signed reads an n-bit magnitude followed by a sign bit.
func (b *boolReader) signed(n int) int {
	v := b.literal(n)
	if b.flag() {
		return -v
	}
	return v
}

// optSigned reads a flag, then (if set) a signed value; absent means zero.
func (b *boolReader) optSigned(n int) int {
	if b.flag() {
		return b.signed(n)
	}
	return 0
}

// tree reads a value coded with a tree whose leaves are stored negated
// (section 8.1); the root is index 0, so a leaf of zero is never ambiguous.
func (b *boolReader) tree(t []int8, probs []uint8) int {
	i := 0
	for {
		i = int(t[i+b.bit(probs[i>>1])])
		if i <= 0 {
			return -i
		}
	}
}
