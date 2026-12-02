package layers

import (
	"fmt"
	"io"
	"math"
	"sync"

	"recursiveai.org/go/oneimage"
)

// SpillFile is the storage a spilling document parks sealed layer pixels in:
// a file or any random-access store the caller provides (the library never
// opens files itself). It must tolerate writes anywhere below
// [SpillOptions.MaxFileBytes].
type SpillFile interface {
	io.ReaderAt
	io.WriterAt
}

// SpillOptions lets a document keep only part of its sealed layer pixels in
// memory.
//
// A layer's pixels are sealed by [PixelLayer.Flush] (and by a snapshot, which
// shares them): sealed pixels are written once to File and may be dropped
// from memory, least recently used first, whenever more than BudgetBytes of
// sealed pixels are resident; they are read back, whole, when next needed.
// Pixels that can still be written are never moved. Rendered pixels are the
// same with or without spilling.
type SpillOptions struct {
	// BudgetBytes is the memory sealed pixels may use (default 256 MiB).
	BudgetBytes int64
	// MaxFileBytes bounds what is written to File (default 64 GiB); going
	// over fails the render with a [LimitError].
	MaxFileBytes int64
	// File is where evicted pixels go. If nil, evicted pixels are kept in
	// memory in a compact form instead, which bounds nothing but keeps the
	// code path identical.
	File SpillFile
}

type spillEntry struct {
	off     int64
	n       int64
	written bool
	loaded  bool
	use     uint64
}

type layerSpill struct {
	mu       sync.Mutex
	opts     SpillOptions
	file     SpillFile
	mem      map[*spillEntry][]byte // File == nil
	size     int64
	resident int64
	tick     uint64
	sealed   []*pixStore
	err      error
}

func newLayerSpill(o *SpillOptions) *layerSpill {
	c := *o
	if c.BudgetBytes <= 0 {
		c.BudgetBytes = 256 << 20
	}
	if c.MaxFileBytes <= 0 {
		c.MaxFileBytes = 64 << 30
	}
	s := &layerSpill{opts: c, file: c.File}
	if s.file == nil {
		s.mem = map[*spillEntry][]byte{}
	}
	return s
}

func layerPixBytes(pm *oneimage.Pixmap) int64 {
	return int64(len(pm.Pix8) + 2*len(pm.Pix16) + 4*len(pm.PixF))
}

// seal marks a store as immutable and a candidate for eviction.
func (s *layerSpill) seal(p *pixStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.spill != nil {
		return
	}
	p.shared.Store(true)
	p.spill = &spillEntry{loaded: true, n: layerPixBytes(p.pm)}
	s.resident += p.spill.n
	s.sealed = append(s.sealed, p)
	s.evictLocked(p)
}

// pageIn makes the store's pixels resident and returns a view of them: a
// copy of the pixmap header whose slices stay valid even if the store is
// evicted again meanwhile.
func (s *layerSpill) pageIn(p *pixStore) *oneimage.Pixmap {
	if s == nil || p.spill == nil {
		return p.pm
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := p.spill
	s.tick++
	e.use = s.tick
	if e.loaded {
		v := *p.pm
		return &v
	}
	buf := make([]byte, e.n)
	if s.file != nil {
		if _, err := s.file.ReadAt(buf, e.off); err != nil && err != io.EOF {
			s.err = err
		}
	} else {
		copy(buf, s.mem[e])
	}
	spillDecode(p.pm, buf)
	e.loaded = true
	s.resident += e.n
	v := *p.pm
	s.evictLocked(p)
	return &v
}

// evictLocked drops least recently used sealed pixels until the budget holds;
// keep is never dropped.
func (s *layerSpill) evictLocked(keep *pixStore) {
	for s.resident > s.opts.BudgetBytes {
		var victim *pixStore
		for _, p := range s.sealed {
			if p != keep && p.spill.loaded && (victim == nil || p.spill.use < victim.spill.use) {
				victim = p
			}
		}
		if victim == nil {
			return
		}
		e := victim.spill
		if !e.written {
			buf := spillEncode(victim.pm)
			if s.file != nil {
				if s.size+e.n > s.opts.MaxFileBytes {
					s.err = &oneimage.LimitError{Limit: "spill file bytes", Max: s.opts.MaxFileBytes}
					return
				}
				if _, err := s.file.WriteAt(buf, s.size); err != nil {
					s.err = err
					return
				}
				e.off = s.size
				s.size += e.n
			} else {
				s.mem[e] = buf
			}
			e.written = true
		}
		spillDrop(victim.pm)
		e.loaded = false
		s.resident -= e.n
	}
}

// SpillError returns the first storage error a spilling document met (a
// failed write or read of the spill file), or nil.
func (d *Document) SpillError() error {
	if d.spill == nil {
		return nil
	}
	d.spill.mu.Lock()
	defer d.spill.mu.Unlock()
	return d.spill.err
}

func spillEncode(pm *oneimage.Pixmap) []byte {
	switch {
	case pm.Pix8 != nil:
		return append([]byte(nil), pm.Pix8...)
	case pm.Pix16 != nil:
		b := make([]byte, 2*len(pm.Pix16))
		for i, v := range pm.Pix16 {
			b[2*i], b[2*i+1] = byte(v), byte(v>>8)
		}
		return b
	}
	b := make([]byte, 0, 4*len(pm.PixF))
	for _, v := range pm.PixF {
		u := math.Float32bits(v)
		b = append(b, byte(u), byte(u>>8), byte(u>>16), byte(u>>24))
	}
	return b
}

func spillDecode(pm *oneimage.Pixmap, b []byte) {
	switch {
	case pm.Pix8 != nil || (pm.Format.Sample == oneimage.Uint8):
		pm.Pix8 = b
	case pm.Format.Sample == oneimage.Uint16:
		pm.Pix16 = make([]uint16, len(b)/2)
		for i := range pm.Pix16 {
			pm.Pix16[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
	default:
		pm.PixF = make([]float32, len(b)/4)
		for i := range pm.PixF {
			pm.PixF[i] = math.Float32frombits(uint32(b[4*i]) | uint32(b[4*i+1])<<8 | uint32(b[4*i+2])<<16 | uint32(b[4*i+3])<<24)
		}
	}
}

func spillDrop(pm *oneimage.Pixmap) {
	pm.Pix8, pm.Pix16, pm.PixF = nil, nil, nil
}

var _ = fmt.Sprint
