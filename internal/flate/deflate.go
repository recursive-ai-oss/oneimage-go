package flate

import (
	"cmp"
	"encoding/binary"
	"hash"
	"hash/adler32"
	"io"
	"math/bits"
	"slices"
)

// Compression levels, as in zlib: 0 stores, 1 is fastest, 9 searches hardest.
const (
	NoCompression      = 0
	BestSpeed          = 1
	DefaultCompression = 6
	BestCompression    = 9
)

const (
	hashBits    = 16
	wbufSize    = 16 * windowSize
	minMatch    = 4
	maxDist     = windowSize - maxMatch - 4
	maxTokens   = 1 << 15
	minLookNeed = maxMatch + minMatch + 1
	skipAfter   = 256 // greedy levels start skipping after this many literals in a row
	maxSkip     = 32
)

type levelParams struct {
	chain  int  // longest hash chain walked per position
	nice   int  // stop searching when a match is this long
	lazy   int  // lazy matching: skip the search at the next byte past this length (0: greedy)
	good   int  // quarter the chain once a match is this long
	maxIns int  // greedy: longest match whose inner positions are still hashed
	greedy bool // emit the first acceptable match
}

var levels = [10]levelParams{
	{},
	{chain: 4, nice: 16, good: 8, maxIns: 4, greedy: true},
	{chain: 8, nice: 24, good: 8, maxIns: 8, greedy: true},
	{chain: 24, nice: 48, good: 16, maxIns: 16, greedy: true},
	{chain: 16, nice: 32, good: 8, lazy: 8},
	{chain: 32, nice: 48, good: 16, lazy: 16},
	{chain: 128, nice: 96, good: 16, lazy: 24},
	{chain: 256, nice: 128, good: 32, lazy: 48},
	{chain: 1024, nice: 258, good: 32, lazy: 128},
	{chain: 4096, nice: 258, good: 32, lazy: 258},
}

// Tables derived from the RFC's code definitions.
var (
	lenCode [256]uint8 // length-3 -> length symbol index (0..28)
)

func init() {
	for c := 0; c < 29; c++ {
		lo := int(lenBase[c])
		hi := lo + 1<<lenExtra[c]
		for l := lo; l < hi && l <= 258; l++ {
			lenCode[l-3] = uint8(c)
		}
	}
	// Length 258 has its own code (28); the code before it also covers 258's
	// slot by arithmetic, so pin it.
	lenCode[258-3] = 28
}

func distSym(d int) (sym, extraBits, extra int) {
	v := d - 1
	if v < 4 {
		return v, 0, 0
	}
	n := bits.Len(uint(v)) - 1
	sym = 2*n + (v>>(n-1))&1
	extraBits = n - 1
	extra = v & (1<<extraBits - 1)
	return
}

// Writer compresses to a raw DEFLATE or zlib stream. The output depends only on
// the input bytes and the level.
type Writer struct {
	dst    io.Writer
	level  int
	lp     levelParams
	zlib   bool
	adler  hash.Hash32
	err    error
	wrote  bool
	closed bool

	buf        []byte
	n          int // valid bytes in buf
	pos        int // next position to process
	blockEnd   int // end of the bytes covered by tokens
	blockStart int
	head       *[1 << hashBits]int32
	prev       *[windowSize]int32
	toks       []uint32

	pending bool // byte at pos-1 awaits the lazy decision
	litRun  int  // greedy levels: bytes in a row that started no match
	prevLen int
	prevDst int

	// bit output
	acc  uint64
	nacc uint
	out  []byte

	litFreq  [286]uint32
	distFreq [30]uint32
	litLens  [286]uint8
	distLens [30]uint8
	litCode  [286]uint16
	distCode [30]uint16
	clFreq   [19]uint32
	clLens   [19]uint8
	clCode   [19]uint16
}

// NewWriter returns a raw DEFLATE writer at the given level (0 to 9; other
// values use DefaultCompression).
func NewWriter(dst io.Writer, level int) *Writer {
	w := &Writer{}
	w.Reset(dst, level, false)
	return w
}

// NewZlibWriter returns a zlib writer (RFC 1950) at the given level.
func NewZlibWriter(dst io.Writer, level int) *Writer {
	w := &Writer{}
	w.Reset(dst, level, true)
	return w
}

// Reset starts a new stream on dst, reusing the writer's memory.
func (w *Writer) Reset(dst io.Writer, level int, zlib bool) {
	if level < 0 || level > 9 {
		level = DefaultCompression
	}
	w.dst = dst
	w.level = level
	w.lp = levels[level]
	w.zlib = zlib
	w.err = nil
	w.wrote = false
	w.closed = false
	w.n, w.pos, w.blockEnd, w.blockStart = 0, 0, 0, 0
	w.toks = w.toks[:0]
	w.pending = false
	w.prevLen = 0
	w.litRun = 0
	w.acc, w.nacc = 0, 0
	w.out = w.out[:0]
	w.clearFreq()
	if zlib {
		if w.adler == nil {
			w.adler = adler32.New()
		} else {
			w.adler.Reset()
		}
	}
	if level > 0 {
		if len(w.buf) != wbufSize {
			w.buf = make([]byte, wbufSize)
		}
		if w.head == nil {
			w.head = new([1 << hashBits]int32)
			w.prev = new([windowSize]int32)
		}
		for i := range w.head[:] {
			w.head[i] = -1
		}
		for i := range w.prev[:] {
			w.prev[i] = -1
		}
	} else if len(w.buf) < 65535 {
		w.buf = make([]byte, 65535)
	}
}

func (w *Writer) clearFreq() {
	clear(w.litFreq[:])
	clear(w.distFreq[:])
}

func (w *Writer) writeBits(v uint32, n uint) {
	w.acc |= uint64(v) << w.nacc
	w.nacc += n
	if w.nacc >= 32 {
		w.out = binary.LittleEndian.AppendUint32(w.out, uint32(w.acc))
		w.acc >>= 32
		w.nacc -= 32
		if len(w.out) >= 1<<16 {
			w.flushOut()
		}
	}
}

func (w *Writer) alignByte() {
	if r := w.nacc & 7; r != 0 {
		w.writeBits(0, 8-r)
	}
	for w.nacc >= 8 {
		w.out = append(w.out, byte(w.acc))
		w.acc >>= 8
		w.nacc -= 8
	}
}

func (w *Writer) flushOut() {
	if len(w.out) > 0 && w.err == nil {
		_, w.err = w.dst.Write(w.out)
	}
	w.out = w.out[:0]
}

func (w *Writer) writeHeader() {
	if w.wrote {
		return
	}
	w.wrote = true
	if w.zlib {
		// RFC 1950 2.2: CM=8, 32 KiB window, FLEVEL hints the effort used.
		var flevel uint16
		switch {
		case w.level < 2:
			flevel = 0
		case w.level < 6:
			flevel = 1
		case w.level == 6:
			flevel = 2
		default:
			flevel = 3
		}
		h := uint16(0x78)<<8 | flevel<<6
		h += 31 - h%31
		w.out = append(w.out, byte(h>>8), byte(h))
	}
}

// Write compresses p.
func (w *Writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	w.writeHeader()
	if w.zlib {
		w.adler.Write(p)
	}
	total := len(p)
	if w.level == 0 {
		for len(p) > 0 {
			c := copy(w.buf[w.n:], p)
			w.n += c
			p = p[c:]
			if w.n == len(w.buf) {
				w.storedBlock(w.buf[:w.n], false)
				w.n = 0
			}
		}
		return total, w.err
	}
	for len(p) > 0 {
		if w.n == len(w.buf) {
			w.slide()
		}
		c := copy(w.buf[w.n:], p)
		w.n += c
		p = p[c:]
		w.compress(false)
	}
	return total, w.err
}

// Close finishes the stream. It does not close the destination.
func (w *Writer) Close() error {
	if w.closed {
		return w.err
	}
	w.closed = true
	w.writeHeader()
	if w.level == 0 {
		w.storedBlock(w.buf[:w.n], true)
		w.n = 0
	} else {
		w.compress(true)
		w.flushBlock(true)
	}
	w.alignByte()
	if w.zlib {
		w.out = binary.BigEndian.AppendUint32(w.out, w.adler.Sum32())
	}
	w.flushOut()
	return w.err
}

// storedBlock writes data as stored blocks (RFC 1951 3.2.4); final marks the
// end of the stream. An empty final call still writes the closing block.
func (w *Writer) storedBlock(data []byte, final bool) {
	for first := true; first || len(data) > 0; first = false {
		n := min(len(data), 65535)
		last := final && n == len(data)
		if last {
			w.writeBits(1, 3)
		} else {
			w.writeBits(0, 3)
		}
		// Header bits end in the middle of a byte; LEN starts on a boundary.
		w.alignByte()
		w.out = binary.LittleEndian.AppendUint16(w.out, uint16(n))
		w.out = binary.LittleEndian.AppendUint16(w.out, ^uint16(n))
		w.out = append(w.out, data[:n]...)
		data = data[n:]
		if len(w.out) >= 1<<16 {
			w.flushOut()
		}
	}
}

// slide discards old history to make room, keeping one window before pos.
func (w *Writer) slide() {
	if len(w.toks) > 0 {
		w.flushBlock(false)
	}
	shift := w.pos - windowSize
	if shift <= 0 {
		return
	}
	copy(w.buf, w.buf[shift:w.n])
	w.n -= shift
	w.pos -= shift
	w.blockEnd -= shift
	w.blockStart -= shift
	s := int32(shift)
	for i, v := range w.head[:] {
		if v >= s {
			w.head[i] = v - s
		} else {
			w.head[i] = -1
		}
	}
	for i, v := range w.prev[:] {
		if v >= s {
			w.prev[i] = v - s
		} else {
			w.prev[i] = -1
		}
	}
}

func hash4(b []byte) uint32 {
	return binary.LittleEndian.Uint32(b) * 0x9E3779B1 >> (32 - hashBits)
}

func (w *Writer) insert(pos int) int32 {
	h := hash4(w.buf[pos:])
	old := w.head[h]
	w.prev[pos&(windowSize-1)] = old
	w.head[h] = int32(pos)
	return old
}

// matchLen returns the length of the common prefix of buf[a:] and buf[b:],
// at most max.
func matchLen(buf []byte, a, b, max int) int {
	n := 0
	for n+8 <= max {
		x := binary.LittleEndian.Uint64(buf[a+n:]) ^ binary.LittleEndian.Uint64(buf[b+n:])
		if x != 0 {
			return n + bits.TrailingZeros64(x)>>3
		}
		n += 8
	}
	for n < max && buf[a+n] == buf[b+n] {
		n++
	}
	return n
}

// longest walks the hash chain from cand and returns the best match at pos that
// beats prevLen, or length 0.
func (w *Writer) longest(pos int, cand int32, prevLen int) (int, int) {
	buf := w.buf
	maxLen := min(maxMatch, w.n-pos)
	if maxLen < minMatch {
		return 0, 0
	}
	best, bestDist := max(prevLen, minMatch-1), 0
	chain := w.lp.chain
	if prevLen >= w.lp.good {
		chain >>= 2
	}
	nice := min(w.lp.nice, maxLen)
	prev := w.prev
	first := binary.LittleEndian.Uint32(buf[pos:])
	for ; chain > 0 && cand >= 0; chain-- {
		c := int(cand)
		d := pos - c
		if d > maxDist || d <= 0 {
			break
		}
		// The byte past the current best rejects most candidates; the first
		// four bytes then reject hash collisions before any length scan.
		if best < maxLen && buf[c+best] == buf[pos+best] && binary.LittleEndian.Uint32(buf[c:]) == first {
			if l := minMatch + matchLen(buf, c+minMatch, pos+minMatch, maxLen-minMatch); l > best {
				best, bestDist = l, d
				if l >= nice {
					break
				}
			}
		}
		next := prev[c&(windowSize-1)]
		if next >= cand {
			break
		}
		cand = next
	}
	if bestDist == 0 {
		return 0, 0
	}
	return best, bestDist
}

func (w *Writer) emitLit(b byte) {
	w.toks = append(w.toks, uint32(b))
	w.litFreq[b]++
	w.blockEnd++
}

func (w *Writer) emitMatch(length, dist int) {
	w.toks = append(w.toks, 1<<31|uint32(length-3)<<16|uint32(dist-1))
	w.litFreq[257+int(lenCode[length-3])]++
	s, _, _ := distSym(dist)
	w.distFreq[s]++
	w.blockEnd += length
}

// compress runs the matcher over buffered input. Unless final, it stops while
// less than a full match lookahead remains.
func (w *Writer) compress(final bool) {
	lp := &w.lp
	for w.pos < w.n {
		if !final && w.n-w.pos < minLookNeed {
			break
		}
		if len(w.toks) >= maxTokens {
			w.flushBlock(false)
		}
		pos := w.pos
		var curLen, curDist int
		hashable := pos+minMatch <= w.n
		var cand int32 = -1
		if hashable {
			cand = w.insert(pos)
		}
		if lp.greedy {
			if cand >= 0 {
				curLen, curDist = w.longest(pos, cand, 0)
			}
			if curLen >= minMatch {
				w.emitMatch(curLen, curDist)
				end := pos + curLen
				if curLen <= lp.maxIns {
					for p := pos + 1; p < end && p+minMatch <= w.n; p++ {
						w.insert(p)
					}
				} else if p := end - 1; p+minMatch <= w.n {
					// Long runs repeat at distance 1, so keep the last position findable.
					w.insert(p)
				}
				w.pos = end
				w.litRun = 0
			} else {
				// After a long run of bytes that start no match, look only at
				// every few bytes, as fast compressors do: incompressible data
				// then costs little and compressible data resets the run.
				w.litRun++
				step := 1
				if w.litRun > skipAfter {
					step = min(1+(w.litRun-skipAfter)>>5, maxSkip)
				}
				end := min(pos+step, w.n)
				for p := pos; p < end; p++ {
					w.emitLit(w.buf[p])
				}
				w.pos = end
			}
			continue
		}
		if cand >= 0 && w.prevLen < lp.lazy {
			curLen, curDist = w.longest(pos, cand, w.prevLen)
		}
		if w.prevLen >= minMatch && curLen <= w.prevLen {
			w.emitMatch(w.prevLen, w.prevDst)
			end := pos - 1 + w.prevLen
			for p := pos + 1; p < end && p+minMatch <= w.n; p++ {
				w.insert(p)
			}
			w.pos = end
			w.pending = false
			w.prevLen = 0
			continue
		}
		if w.pending {
			w.emitLit(w.buf[pos-1])
		}
		w.pending = true
		w.prevLen, w.prevDst = curLen, curDist
		w.pos++
	}
	if final && w.pending {
		w.emitLit(w.buf[w.pos-1])
		w.pending = false
		w.prevLen = 0
	}
}

// flushBlock writes the buffered tokens as the cheapest of a stored, fixed or
// dynamic block.
func (w *Writer) flushBlock(final bool) {
	if len(w.toks) == 0 && !final {
		return
	}
	w.litFreq[endOfBlock]++
	rawLen := w.blockEnd - w.blockStart

	// Code lengths for the dynamic block.
	buildLengths(w.litFreq[:], 15, w.litLens[:])
	buildLengths(w.distFreq[:], 15, w.distLens[:])
	nlit := 286
	for nlit > 257 && w.litLens[nlit-1] == 0 {
		nlit--
	}
	ndist := 30
	for ndist > 1 && w.distLens[ndist-1] == 0 {
		ndist--
	}
	// Run-length coded lengths (RFC 1951 3.2.7).
	var rle [286 + 30]uint8
	var rleExtra [286 + 30]uint8
	nrle := 0
	var seq [286 + 30]uint8
	copy(seq[:], w.litLens[:nlit])
	copy(seq[nlit:], w.distLens[:ndist])
	total := nlit + ndist
	clear(w.clFreq[:])
	for i := 0; i < total; {
		v := seq[i]
		run := 1
		for i+run < total && seq[i+run] == v {
			run++
		}
		i += run
		if v == 0 {
			for run >= 11 {
				c := min(run, 138)
				rle[nrle], rleExtra[nrle] = 18, uint8(c-11)
				w.clFreq[18]++
				nrle++
				run -= c
			}
			if run >= 3 {
				rle[nrle], rleExtra[nrle] = 17, uint8(run-3)
				w.clFreq[17]++
				nrle++
				run = 0
			}
		} else {
			rle[nrle] = v
			w.clFreq[v]++
			nrle++
			run--
			for run >= 3 {
				c := min(run, 6)
				rle[nrle], rleExtra[nrle] = 16, uint8(c-3)
				w.clFreq[16]++
				nrle++
				run -= c
			}
		}
		for ; run > 0; run-- {
			rle[nrle] = v
			w.clFreq[v]++
			nrle++
		}
	}
	buildLengths(w.clFreq[:], 7, w.clLens[:])
	ncl := 19
	for ncl > 4 && w.clLens[clOrder[ncl-1]] == 0 {
		ncl--
	}

	// Costs in bits.
	dyn := 3 + 14 + 3*ncl
	for i := 0; i < 19; i++ {
		dyn += int(w.clFreq[i]) * int(w.clLens[i])
	}
	dyn += int(w.clFreq[16])*2 + int(w.clFreq[17])*3 + int(w.clFreq[18])*7
	fixed := 3
	for i, f := range w.litFreq {
		if f == 0 {
			continue
		}
		fl := 8
		switch {
		case i >= 280:
			fl = 8
		case i >= 256:
			fl = 7
		case i >= 144:
			fl = 9
		}
		dyn += int(f) * int(w.litLens[i])
		fixed += int(f) * fl
		if i >= 265 && i < 285 {
			e := int(lenExtra[i-257])
			dyn += int(f) * e
			fixed += int(f) * e
		}
	}
	for i, f := range w.distFreq {
		if f == 0 {
			continue
		}
		e := int(distExtra[i])
		dyn += int(f) * (int(w.distLens[i]) + e)
		fixed += int(f) * (5 + e)
	}
	stored := 1 << 30
	if rawLen >= 0 && w.blockStart >= 0 {
		blocks := (rawLen + 65534) / 65535
		if blocks == 0 {
			blocks = 1
		}
		stored = 8*(rawLen+5*blocks) + 7
	}
	switch {
	case stored <= dyn && stored <= fixed:
		w.storedBlock(w.buf[w.blockStart:w.blockEnd], final)
	case fixed <= dyn:
		w.writeBits(b2u(final)|1<<1, 3)
		w.writeTokens(fixedLitLens(), nil, true)
	default:
		w.writeBits(b2u(final)|2<<1, 3)
		w.writeBits(uint32(nlit-257)|uint32(ndist-1)<<5|uint32(ncl-4)<<10, 14)
		for i := 0; i < ncl; i++ {
			w.writeBits(uint32(w.clLens[clOrder[i]]), 3)
		}
		assignCodes(w.clLens[:], w.clCode[:])
		for i := 0; i < nrle; i++ {
			s := rle[i]
			w.writeBits(uint32(w.clCode[s]), uint(w.clLens[s]))
			switch s {
			case 16:
				w.writeBits(uint32(rleExtra[i]), 2)
			case 17:
				w.writeBits(uint32(rleExtra[i]), 3)
			case 18:
				w.writeBits(uint32(rleExtra[i]), 7)
			}
		}
		assignCodes(w.litLens[:], w.litCode[:])
		assignCodes(w.distLens[:], w.distCode[:])
		w.writeTokens(nil, nil, false)
	}
	w.toks = w.toks[:0]
	w.clearFreq()
	w.blockStart = w.blockEnd
}

func b2u(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

// The fixed code is defined over 288 symbols (RFC 1951 3.2.6); the last two
// never occur but take part in the canonical numbering.
var fixedLens [288]uint8
var fixedCodes [288]uint16
var fixedDistCodes [30]uint16

func fixedLitLens() []uint8 { return fixedLens[:] }

func init() {
	for i := range fixedLens {
		switch {
		case i < 144:
			fixedLens[i] = 8
		case i < 256:
			fixedLens[i] = 9
		case i < 280:
			fixedLens[i] = 7
		default:
			fixedLens[i] = 8
		}
	}
	assignCodes(fixedLens[:], fixedCodes[:])
	for i := range fixedDistCodes {
		fixedDistCodes[i] = uint16(reverseBits(uint32(i), 5))
	}
}

// writeTokens emits the buffered tokens and the end-of-block code with either
// the fixed codes or the writer's dynamic ones.
func (w *Writer) writeTokens(_ []uint8, _ []uint8, fixed bool) {
	litLens, litCode := w.litLens[:], w.litCode[:]
	distLens, distCode := w.distLens[:], w.distCode[:]
	if fixed {
		litLens, litCode = fixedLens[:], fixedCodes[:]
	}
	for _, t := range w.toks {
		if t&(1<<31) == 0 {
			w.writeBits(uint32(litCode[t]), uint(litLens[t]))
			continue
		}
		length := int(t>>16&0x7fff) + 3
		dist := int(t&0xffff) + 1
		lc := int(lenCode[length-3])
		sym := 257 + lc
		w.writeBits(uint32(litCode[sym]), uint(litLens[sym]))
		if e := uint(lenExtra[lc]); e > 0 {
			w.writeBits(uint32(length-int(lenBase[lc])), e)
		}
		ds, eb, ev := distSym(dist)
		if fixed {
			w.writeBits(uint32(fixedDistCodes[ds]), 5)
		} else {
			w.writeBits(uint32(distCode[ds]), uint(distLens[ds]))
		}
		if eb > 0 {
			w.writeBits(uint32(ev), uint(eb))
		}
	}
	w.writeBits(uint32(litCode[endOfBlock]), uint(litLens[endOfBlock]))
}

// assignCodes gives canonical codes (RFC 1951 3.2.2), bit-reversed for the
// least-significant-first bit order.
func assignCodes(lens []uint8, codes []uint16) {
	var count [maxCodeLen + 2]int
	for _, l := range lens {
		count[l]++
	}
	count[0] = 0
	var next [maxCodeLen + 2]int
	code := 0
	for l := 1; l <= maxCodeLen; l++ {
		code = (code + count[l-1]) << 1
		next[l] = code
	}
	for i, l := range lens {
		if l == 0 {
			codes[i] = 0
			continue
		}
		codes[i] = uint16(reverseBits(uint32(next[l]), uint(l)))
		next[l]++
	}
}

// buildLengths computes length-limited Huffman code lengths for freq. At least
// two symbols always get a code so the result is a complete prefix code. It
// works in fixed-size arrays, so it never allocates.
func buildLengths(freq []uint32, limit int, lens []uint8) {
	clear(lens)
	type sf struct {
		sym  int
		freq uint32
	}
	var symBuf [286]sf
	syms := symBuf[:0]
	for s, f := range freq {
		if f > 0 {
			syms = append(syms, sf{s, f})
		}
	}
	switch len(syms) {
	case 0:
		return
	case 1:
		lens[syms[0].sym] = 1
		other := 0
		if syms[0].sym == 0 {
			other = 1
		}
		lens[other] = 1
		return
	}
	slices.SortFunc(syms, func(a, b sf) int {
		if a.freq != b.freq {
			return cmp.Compare(a.freq, b.freq)
		}
		return cmp.Compare(a.sym, b.sym)
	})
	n := len(syms)
	// Two-queue Huffman construction: leaves sorted by weight, merged nodes
	// appended in non-decreasing weight order.
	var weightBuf [2 * 286]uint64
	var parentBuf, depthBuf [2 * 286]int16
	weight, parent, depth := weightBuf[:2*n-1], parentBuf[:2*n-1], depthBuf[:2*n-1]
	for i, s := range syms {
		weight[i] = uint64(s.freq)
	}
	li, ni, next := 0, n, n
	pick := func() int {
		if li < n && (ni >= next || weight[li] <= weight[ni]) {
			li++
			return li - 1
		}
		ni++
		return ni - 1
	}
	for next < 2*n-1 {
		a := pick()
		b := pick()
		weight[next] = weight[a] + weight[b]
		parent[a], parent[b] = int16(next), int16(next)
		next++
	}
	for i := 2*n - 3; i >= 0; i-- {
		depth[i] = depth[parent[i]] + 1
	}
	var count [maxCodeLen + 2]int
	for i := 0; i < n; i++ {
		d := int(depth[i])
		if d > limit {
			d = limit
		}
		count[d]++
	}
	// Clamping can over-subscribe the code (Kraft sum above 1). Lengthen the
	// deepest codes that still can grow until the sum fits, then use up any
	// slack by shortening codes so the code is complete.
	full := 1 << limit
	kraft := 0
	for l := 1; l <= limit; l++ {
		kraft += count[l] << (limit - l)
	}
	for kraft > full {
		l := limit - 1
		for l > 0 && count[l] == 0 {
			l--
		}
		count[l]--
		count[l+1]++
		kraft -= 1 << (limit - l - 1)
	}
	for kraft < full {
		moved := false
		for l := limit; l > 1; l-- {
			if count[l] > 0 && kraft+(1<<(limit-l)) <= full {
				count[l]--
				count[l-1]++
				kraft += 1 << (limit - l)
				moved = true
				break
			}
		}
		if !moved {
			break
		}
	}
	// Most frequent symbols get the shortest lengths; ties by symbol value.
	slices.SortFunc(syms, func(a, b sf) int {
		if a.freq != b.freq {
			return cmp.Compare(b.freq, a.freq)
		}
		return cmp.Compare(a.sym, b.sym)
	})
	l := 1
	left := count[1]
	for _, s := range syms {
		for left == 0 {
			l++
			left = count[l]
		}
		lens[s.sym] = uint8(l)
		left--
	}
}
