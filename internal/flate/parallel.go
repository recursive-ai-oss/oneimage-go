package flate

import (
	"encoding/binary"
	"io"
	"runtime"
	"sync"
)

// ChunkSize is how many input bytes a [Parallel] writer compresses as one
// unit. It is a constant, not a function of the machine, so output never
// depends on the number of cores.
const ChunkSize = 256 << 10

// Parallel compresses a zlib or raw DEFLATE stream on several goroutines.
//
// The input is cut into chunks of [ChunkSize] bytes. Each chunk is compressed
// on its own, with the last 32 KiB of the chunk before it available as match
// history, and ends in an empty stored block so that its output is byte
// aligned and can be joined to the next. The output is therefore a function
// of the input and the level only: the same bytes come out whatever
// GOMAXPROCS is. It is a little larger than a single-threaded [Writer] stream
// for the same data (a few bytes per chunk plus matches that start in the
// previous chunk's last block).
type Parallel struct {
	dst   io.Writer
	level int
	zlib  bool
	err   error

	started bool
	closed  bool
	cur     []byte
	prev    *pjob
	queue   []*pjob
	sem     chan struct{}
	adler   uint32 // checksum of everything already collected
	haveAd  bool
}

type pjob struct {
	data   []byte
	ready  chan struct{} // closed once data is set
	result chan pres
}

type pres struct {
	out   []byte
	adler uint32
	n     int
}

// NewParallel returns a writer of zlib (zlib true) or raw DEFLATE data at the
// given level (1 to 9; other values use [DefaultCompression]). At most workers
// chunks compress at a time (0 means runtime.GOMAXPROCS); the output does not
// depend on it.
func NewParallel(dst io.Writer, level int, zlib bool, workers int) *Parallel {
	if level < 1 || level > 9 {
		level = DefaultCompression
	}
	n := workers
	if n < 1 {
		n = runtime.GOMAXPROCS(0)
	}
	return &Parallel{dst: dst, level: level, zlib: zlib, sem: make(chan struct{}, n)}
}

var chunkWriters = sync.Pool{New: func() any { return &Writer{} }}

type sliceSink struct{ b []byte }

func (s *sliceSink) Write(p []byte) (int, error) { s.b = append(s.b, p...); return len(p), nil }

// compressChunk compresses data, matching against hist, into complete blocks.
// Unless final, the output ends on a byte boundary.
func (w *Writer) compressChunk(sink *sliceSink, level int, hist, data []byte, final bool) {
	sink.b = sink.b[:0]
	w.dst = sink
	w.level, w.lp, w.zlib = level, levels[level], false
	w.err, w.wrote, w.closed = nil, true, false
	w.toks = w.toks[:0]
	w.pending, w.prevLen, w.litRun = false, 0, 0
	w.acc, w.nacc = 0, 0
	w.out = w.out[:0]
	w.clearFreq()
	total := len(hist) + len(data)
	if cap(w.buf) < total {
		w.buf = make([]byte, total, total+total/4)
	}
	w.buf = w.buf[:total]
	copy(w.buf, hist)
	copy(w.buf[len(hist):], data)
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
	w.n, w.pos = total, len(hist)
	w.blockStart, w.blockEnd = len(hist), len(hist)
	for p := 0; p+minMatch <= len(hist); p++ {
		w.insert(p)
	}
	w.compress(true)
	w.flushBlock(final)
	if !final {
		// An empty stored block (RFC 1951 3.2.4) pads to a byte boundary.
		w.writeBits(0, 3)
		w.alignByte()
		w.out = append(w.out, 0, 0, 0xff, 0xff)
	} else {
		w.alignByte()
	}
	w.flushOut()
}

// Submit queues one chunk of the stream. gen runs on a worker goroutine and
// returns the chunk's bytes, which stay unchanged until Close returns; chunks
// are compressed in submission order and final marks the last one. Submit is
// how a caller does its own per-chunk work (for PNG, filtering rows) in
// parallel with the compression of earlier chunks.
func (p *Parallel) Submit(gen func() []byte, final bool) {
	if p.err != nil || p.closed {
		return
	}
	if !p.started {
		p.started = true
		if p.zlib {
			p.write(zlibHeader(p.level))
		}
	}
	j := &pjob{ready: make(chan struct{}), result: make(chan pres, 1)}
	prev := p.prev
	p.prev = j
	p.queue = append(p.queue, j)
	p.sem <- struct{}{}
	go func() {
		defer func() { <-p.sem }()
		data := gen()
		j.data = data
		close(j.ready)
		var hist []byte
		if prev != nil {
			<-prev.ready
			hist = prev.data
			if len(hist) > windowSize {
				hist = hist[len(hist)-windowSize:]
			}
		}
		w := chunkWriters.Get().(*Writer)
		sink := &sliceSink{}
		w.compressChunk(sink, p.level, hist, data, final)
		out := append([]byte(nil), sink.b...)
		w.dst = nil
		chunkWriters.Put(w)
		r := pres{out: out, n: len(data)}
		if p.zlib {
			r.adler = adlerOf(data)
		}
		j.result <- r
	}()
	if final {
		p.closed = true
	}
	// Keep the queue bounded: collect finished chunks in order.
	for len(p.queue) > cap(p.sem)+1 {
		p.collect()
	}
}

func (p *Parallel) collect() {
	j := p.queue[0]
	p.queue = p.queue[1:]
	r := <-j.result
	if p.err != nil {
		return
	}
	p.write(r.out)
	if p.zlib {
		if !p.haveAd {
			p.adler, p.haveAd = r.adler, true
		} else {
			p.adler = adlerCombine(p.adler, r.adler, r.n)
		}
	}
}

func (p *Parallel) write(b []byte) {
	if p.err == nil {
		_, p.err = p.dst.Write(b)
	}
}

// Write buffers p and submits full chunks.
func (p *Parallel) Write(b []byte) (int, error) {
	if p.err != nil {
		return 0, p.err
	}
	if p.closed {
		return 0, io.ErrClosedPipe
	}
	n := len(b)
	for len(b) > 0 {
		if p.cur == nil {
			p.cur = make([]byte, 0, ChunkSize)
		}
		c := copy(p.cur[len(p.cur):cap(p.cur)], b)
		p.cur = p.cur[:len(p.cur)+c]
		b = b[c:]
		if len(p.cur) == ChunkSize && len(b) > 0 {
			data := p.cur
			p.cur = nil
			p.Submit(func() []byte { return data }, false)
		}
	}
	return n, p.err
}

// Close finishes the stream. It does not close the destination.
func (p *Parallel) Close() error {
	if !p.closed {
		data := p.cur
		p.cur = nil
		p.Submit(func() []byte { return data }, true)
	}
	for len(p.queue) > 0 {
		p.collect()
	}
	if p.zlib && p.err == nil && p.started {
		var t [4]byte
		binary.BigEndian.PutUint32(t[:], p.adler)
		p.write(t[:])
		p.zlib = false
	}
	return p.err
}

func zlibHeader(level int) []byte {
	var flevel uint16
	switch {
	case level < 2:
		flevel = 0
	case level < 6:
		flevel = 1
	case level == 6:
		flevel = 2
	default:
		flevel = 3
	}
	h := uint16(0x78)<<8 | flevel<<6
	h += 31 - h%31
	return []byte{byte(h >> 8), byte(h)}
}

const adlerMod = 65521

func adlerOf(b []byte) uint32 {
	s1, s2 := uint32(1), uint32(0)
	for len(b) > 0 {
		n := min(len(b), 5552) // the most bytes that cannot overflow 32 bits
		for _, c := range b[:n] {
			s1 += uint32(c)
			s2 += s1
		}
		s1 %= adlerMod
		s2 %= adlerMod
		b = b[n:]
	}
	return s2<<16 | s1
}

// adlerCombine returns the Adler-32 of A followed by B given the checksums of
// each and the length of B. Starting B's sums from 1 instead of A's s1 shifts
// its running sum by s1(A)-1 on every byte.
func adlerCombine(a, b uint32, lenB int) uint32 {
	s1a, s2a := a&0xffff, a>>16
	s1b, s2b := b&0xffff, b>>16
	rem := uint64(lenB % adlerMod)
	s1 := (s1a + s1b + adlerMod - 1) % adlerMod
	s2 := (uint64(s2a) + uint64(s2b) + rem*uint64(s1a+adlerMod-1)) % adlerMod
	return uint32(s2)<<16 | s1
}
