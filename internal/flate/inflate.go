package flate

import (
	"encoding/binary"
	"hash"
	"hash/adler32"
	"io"
	"math/bits"
)

const (
	windowSize = 1 << 15
	bufSize    = 1 << 17
	maxMatch   = 258
	inBufSize  = 1 << 15
	// ratioSlack lets tiny streams expand past the ratio cap by a fixed amount,
	// so a ratio cap never rejects a few hundred bytes of output.
	ratioSlack = 1 << 16
)

type state uint8

const (
	stHeader state = iota
	stStored
	stHuff
	stTrailer
	stDone
)

// Reader decompresses a raw DEFLATE stream or a zlib stream. It keeps a 32 KiB
// window and delivers output in bounded steps, so memory does not grow with the
// output.
type Reader struct {
	src     io.Reader
	in      []byte
	inPos   int
	inEnd   int
	inBase  int64 // bytes of input consumed before in[0]
	srcErr  error
	bits    uint64
	nbits   uint
	buf     []byte
	wend    int
	rpos    int
	st      state
	final   bool
	left    int // bytes left in a stored block
	lit     huffTable
	dist    huffTable
	curLit  *huffTable
	curDist *huffTable
	hashed  int
	cl      huffTable
	lens    [numLitLen + numDist]uint8
	err     error
	zlib    bool
	adler   hash.Hash32
	started bool

	totalOut int64
	maxOut   int64
	maxRatio float64

	// TrailerMissing is set when a zlib stream ended without its 4-byte
	// Adler-32 trailer (or with a partial one). The data read was complete.
	trailerMissing bool
}

// NewReader returns a Reader for a raw DEFLATE stream.
func NewReader(src io.Reader) *Reader {
	r := &Reader{}
	r.Reset(src, false)
	return r
}

// NewZlibReader returns a Reader for a zlib stream (RFC 1950): it checks the
// header and, at the end of the data, the Adler-32 trailer.
func NewZlibReader(src io.Reader) *Reader {
	r := &Reader{}
	r.Reset(src, true)
	return r
}

// Reset prepares r to read a new stream from src, reusing its buffers.
func (r *Reader) Reset(src io.Reader, zlib bool) {
	if r.in == nil {
		r.in = make([]byte, inBufSize)
		r.buf = make([]byte, bufSize)
	}
	r.src = src
	r.inPos, r.inEnd, r.inBase = 0, 0, 0
	r.srcErr = nil
	r.bits, r.nbits = 0, 0
	r.wend, r.rpos = 0, 0
	r.st = stHeader
	r.final = false
	r.left = 0
	r.err = nil
	r.zlib = zlib
	r.started = false
	r.totalOut = 0
	r.hashed = 0
	r.trailerMissing = false
	if zlib {
		if r.adler == nil {
			r.adler = adler32.New()
		} else {
			r.adler.Reset()
		}
	}
}

// SetLimits caps the total output at maxOut bytes (0 for no cap) and the
// expansion at maxRatio output bytes per input byte (0 for no cap, plus a fixed
// allowance for tiny streams). Exceeding either makes Read return ErrLimit.
func (r *Reader) SetLimits(maxOut int64, maxRatio float64) {
	r.maxOut = maxOut
	r.maxRatio = maxRatio
}

// Consumed returns the number of input bytes the reader has taken, not
// counting bits still buffered.
func (r *Reader) consumed() int64 {
	return r.inBase + int64(r.inPos) - int64(r.nbits/8)
}

// Consumed reports the compressed bytes read so far.
func (r *Reader) Consumed() int64 { return r.consumed() }

// Total reports the bytes of output produced so far.
func (r *Reader) Total() int64 { return r.totalOut }

// TrailerMissing reports, after io.EOF, whether a zlib stream lacked its
// Adler-32 trailer.
func (r *Reader) TrailerMissing() bool { return r.trailerMissing }

func (r *Reader) refillInput() bool {
	if r.srcErr != nil {
		return false
	}
	r.inBase += int64(r.inEnd)
	r.inPos, r.inEnd = 0, 0
	for tries := 0; tries < 100; tries++ {
		n, err := r.src.Read(r.in)
		if n > 0 {
			r.inEnd = n
			if err != nil {
				r.srcErr = err
			}
			return true
		}
		if err != nil {
			r.srcErr = err
			return false
		}
	}
	r.srcErr = io.ErrNoProgress
	return false
}

// fill tops the bit buffer up to at least 56 bits when input remains.
func (r *Reader) fill() {
	for r.nbits <= 56 {
		if r.inEnd-r.inPos >= 8 {
			v := binary.LittleEndian.Uint64(r.in[r.inPos:])
			r.bits |= v << r.nbits
			k := (63 - r.nbits) >> 3
			r.inPos += int(k)
			r.nbits += k << 3
			return
		}
		if r.inPos < r.inEnd {
			r.bits |= uint64(r.in[r.inPos]) << r.nbits
			r.inPos++
			r.nbits += 8
			continue
		}
		if !r.refillInput() {
			return
		}
	}
}

// need makes sure n (<=32) bits are buffered.
func (r *Reader) need(n uint) bool {
	if r.nbits < n {
		r.fill()
		if r.nbits < n {
			return false
		}
	}
	return true
}

func (r *Reader) readBits(n uint) (uint32, bool) {
	if !r.need(n) {
		return 0, false
	}
	v := uint32(r.bits & (1<<n - 1))
	r.bits >>= n
	r.nbits -= n
	return v, true
}

// fail records err and returns it.
func (r *Reader) fail(err error) error {
	if r.err == nil {
		r.err = err
	}
	return r.err
}

func (r *Reader) eofErr() error {
	if r.srcErr != nil && r.srcErr != io.EOF {
		return r.srcErr
	}
	return io.ErrUnexpectedEOF
}

// Read implements io.Reader.
func (r *Reader) Read(p []byte) (int, error) {
	for {
		if r.rpos < r.wend {
			n := copy(p, r.buf[r.rpos:r.wend])
			r.rpos += n
			return n, nil
		}
		if r.err != nil {
			return 0, r.err
		}
		if len(p) == 0 {
			return 0, nil
		}
		r.step()
	}
}

// step decodes until the buffer is nearly full, the stream ends or an error
// occurs.
func (r *Reader) step() {
	limit := len(r.buf) - maxMatch
	if r.wend >= limit {
		copy(r.buf, r.buf[r.wend-windowSize:r.wend])
		r.wend = windowSize
		r.rpos = windowSize
		r.hashed = windowSize
	}
	start := r.wend
	var err error
	if !r.started {
		r.started = true
		if r.zlib {
			err = r.readZlibHeader()
		}
	}
loop:
	for err == nil && r.wend < limit {
		switch r.st {
		case stHeader:
			if r.final {
				r.st = stTrailer
				continue
			}
			err = r.readBlockHeader()
		case stStored:
			err = r.storedStep()
		case stHuff:
			err = r.huffStep()
		case stTrailer:
			r.flushHash()
			err = r.finish()
			if err == nil {
				err = io.EOF
			}
			break loop
		default:
			err = io.EOF
			break loop
		}
	}
	n := r.wend - start
	if n > 0 {
		r.totalOut += int64(n)
		r.flushHash()
		if r.maxOut > 0 && r.totalOut > r.maxOut {
			err = ErrLimit
		} else if r.maxRatio > 0 {
			if float64(r.totalOut) > r.maxRatio*float64(r.consumed()+1)+ratioSlack {
				err = ErrLimit
			}
		}
	}
	if err != nil {
		if err == ErrLimit {
			// Deliver nothing past the cap.
			r.rpos = r.wend
		}
		r.fail(err)
	}
}

func (r *Reader) readZlibHeader() error {
	v, ok := r.readBits(16)
	if !ok {
		return r.eofErr()
	}
	cmf, flg := v&0xff, v>>8
	// RFC 1950 2.2: CM=8, CINFO<=7, FCHECK makes the pair a multiple of 31,
	// FDICT must be clear because no dictionary is available.
	if cmf&0x0f != 8 || cmf>>4 > 7 || (cmf<<8|flg)%31 != 0 || flg&0x20 != 0 {
		return ErrCorrupt
	}
	return nil
}

func (r *Reader) readBlockHeader() error {
	v, ok := r.readBits(3)
	if !ok {
		return r.eofErr()
	}
	r.final = v&1 == 1
	switch v >> 1 {
	case 0:
		// Stored: skip to a byte boundary, then LEN and NLEN (3.2.4).
		r.bits >>= r.nbits & 7
		r.nbits -= r.nbits & 7
		h, ok := r.readBits(32)
		if !ok {
			return r.eofErr()
		}
		if h&0xffff != (^h>>16)&0xffff {
			return ErrCorrupt
		}
		r.left = int(h & 0xffff)
		r.st = stStored
	case 1:
		r.curLit = &fixedLit
		r.curDist = &fixedDist
		r.st = stHuff
	case 2:
		if err := r.readDynamic(); err != nil {
			return err
		}
		r.st = stHuff
	default:
		return ErrCorrupt
	}
	return nil
}

func (r *Reader) readDynamic() error {
	v, ok := r.readBits(14)
	if !ok {
		return r.eofErr()
	}
	nlit := int(v&31) + 257
	ndist := int(v>>5&31) + 1
	ncl := int(v>>10&15) + 4
	if nlit > 286 || ndist > 30 {
		return ErrCorrupt
	}
	var cll [19]uint8
	for i := 0; i < ncl; i++ {
		b, ok := r.readBits(3)
		if !ok {
			return r.eofErr()
		}
		cll[clOrder[i]] = uint8(b)
	}
	if err := r.cl.build(cll[:], clTableBits); err != nil {
		return err
	}
	lens := r.lens[:nlit+ndist]
	for i := 0; i < len(lens); {
		if !r.need(7 + 7) {
			// Near the end of input fewer bits may remain; decode what is there.
			if r.nbits == 0 {
				return r.eofErr()
			}
		}
		e := r.cl.tab[r.bits&(1<<r.cl.pbits-1)]
		n := uint(e & 0xff)
		if n == 0 || n > r.nbits {
			if n > r.nbits && n != 0 {
				return r.eofErr()
			}
			return ErrCorrupt
		}
		r.bits >>= n
		r.nbits -= n
		sym := e >> 16
		if sym < 16 {
			lens[i] = uint8(sym)
			i++
			continue
		}
		var rep int
		var val uint8
		switch sym {
		case 16:
			if i == 0 {
				return ErrCorrupt
			}
			b, ok := r.readBits(2)
			if !ok {
				return r.eofErr()
			}
			rep = 3 + int(b)
			val = lens[i-1]
		case 17:
			b, ok := r.readBits(3)
			if !ok {
				return r.eofErr()
			}
			rep = 3 + int(b)
		default:
			b, ok := r.readBits(7)
			if !ok {
				return r.eofErr()
			}
			rep = 11 + int(b)
		}
		if i+rep > len(lens) {
			return ErrCorrupt
		}
		for ; rep > 0; rep-- {
			lens[i] = val
			i++
		}
	}
	if lens[endOfBlock] == 0 {
		return ErrCorrupt
	}
	if err := r.lit.build(lens[:nlit], litTableBits); err != nil {
		return err
	}
	if err := r.dist.build(lens[nlit:], dstTableBits); err != nil {
		return err
	}
	r.curLit = &r.lit
	r.curDist = &r.dist
	return nil
}

func (r *Reader) storedStep() error {
	for r.left > 0 {
		room := len(r.buf) - r.wend
		if room == 0 {
			return nil
		}
		n := min(r.left, room)
		got := 0
		// Whole bytes still in the bit buffer come first.
		for got < n && r.nbits >= 8 {
			r.buf[r.wend+got] = byte(r.bits)
			r.bits >>= 8
			r.nbits -= 8
			got++
		}
		for got < n {
			if r.inPos >= r.inEnd && !r.refillInput() {
				r.wend += got
				r.left -= got
				return r.eofErr()
			}
			c := copy(r.buf[r.wend+got:r.wend+n], r.in[r.inPos:r.inEnd])
			r.inPos += c
			got += c
			r.bits = 0 // stale look-ahead bits describe bytes just copied
		}
		r.wend += n
		r.left -= n
		if r.wend >= len(r.buf)-maxMatch {
			break
		}
	}
	if r.left == 0 {
		r.st = stHeader
	}
	return nil
}

// huffStep decodes literals and matches until the block ends or the buffer is
// nearly full.
func (r *Reader) huffStep() error {
	buf := r.buf
	w := r.wend
	limit := len(buf) - maxMatch
	litTab, distTab := r.curLit.tab, r.curDist.tab
	lpb, dpb := r.curLit.pbits, r.curDist.pbits
	lmask := uint64(1)<<lpb - 1
	dmask := uint64(1)<<dpb - 1
	for w < limit {
		if r.nbits < 48 {
			r.fill()
		}
		bits, nb := r.bits, r.nbits
		e := litTab[bits&lmask]
		if e&flagLink != 0 {
			e = litTab[int(e>>16)+int(bits>>lpb)&(1<<(e&0xff)-1)]
		}
		n := uint(e & 0xff)
		if n == 0 || n > nb {
			r.wend = w
			if n > nb && n != 0 {
				return r.eofErr()
			}
			return ErrCorrupt
		}
		bits >>= n
		nb -= n
		sym := int(e >> 16)
		if sym < 256 {
			buf[w] = byte(sym)
			w++
			r.bits, r.nbits = bits, nb
			continue
		}
		if sym == endOfBlock {
			r.bits, r.nbits = bits, nb
			r.wend = w
			r.st = stHeader
			return nil
		}
		sym -= 257
		if sym >= 29 {
			r.wend = w
			return ErrCorrupt
		}
		length := int(lenBase[sym])
		if x := uint(lenExtra[sym]); x > 0 {
			if x > nb {
				r.wend = w
				return r.eofErr()
			}
			length += int(bits & (1<<x - 1))
			bits >>= x
			nb -= x
		}
		d := distTab[bits&dmask]
		if d&flagLink != 0 {
			d = distTab[int(d>>16)+int(bits>>dpb)&(1<<(d&0xff)-1)]
		}
		n = uint(d & 0xff)
		if n == 0 || n > nb {
			r.wend = w
			if n > nb && n != 0 {
				return r.eofErr()
			}
			return ErrCorrupt
		}
		bits >>= n
		nb -= n
		ds := int(d >> 16)
		if ds >= 30 {
			r.wend = w
			return ErrCorrupt
		}
		dist := int(distBase[ds])
		if x := uint(distExtra[ds]); x > 0 {
			if x > nb {
				r.wend = w
				return r.eofErr()
			}
			dist += int(bits & (1<<x - 1))
			bits >>= x
			nb -= x
		}
		r.bits, r.nbits = bits, nb
		if dist > w {
			r.wend = w
			return ErrCorrupt
		}
		if dist >= length {
			copy(buf[w:w+length], buf[w-dist:])
		} else {
			// Overlapping copy repeats the last dist bytes (RFC 1951 3.2.3).
			src := w - dist
			for i := 0; i < length; i++ {
				buf[w+i] = buf[src+i]
			}
		}
		w += length
	}
	r.wend = w
	return nil
}

// finish handles the end of the final block: raw streams stop, zlib streams
// read the Adler-32 trailer.
func (r *Reader) finish() error {
	r.st = stDone
	// Drop to a byte boundary.
	r.bits >>= r.nbits & 7
	r.nbits -= r.nbits & 7
	if !r.zlib {
		return nil
	}
	v, ok := r.readBits(32)
	if !ok {
		r.trailerMissing = true
		return nil
	}
	// RFC 1950 2.2: the trailer is Adler-32 of the data, most significant byte
	// first; the bit reader delivers it byte-swapped.
	if bits.ReverseBytes32(v) != r.adler.Sum32() {
		return ErrChecksum
	}
	return nil
}

// flushHash feeds the output produced since the last call to the checksum.
func (r *Reader) flushHash() {
	if r.zlib && r.wend > r.hashed {
		r.adler.Write(r.buf[r.hashed:r.wend])
	}
	r.hashed = r.wend
}
