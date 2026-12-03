package jpx

import (
	"encoding/binary"
	"errors"
	"testing"
)

// Streams below are written by hand: a few kilobytes that ask for far more
// work than they carry data for. Each must fail with ErrLimit, after work
// bounded by the stream's length rather than by what it declares.

// workBits writes packet header bits with the bit stuffing of B.10.1: a byte
// after 0xFF carries seven bits.
type workBits struct {
	b    []byte
	cur  byte
	n    int
	last byte
}

func (w *workBits) put(v, n int) {
	for i := n - 1; i >= 0; i-- {
		lim := 8
		if w.last == 0xFF {
			lim = 7
		}
		w.cur = w.cur<<1 | byte(v>>uint(i)&1)
		w.n++
		if w.n == lim {
			w.b = append(w.b, w.cur)
			w.last = w.cur
			w.cur, w.n = 0, 0
		}
	}
}

func (w *workBits) flush() []byte {
	for w.n != 0 {
		w.put(0, 1)
	}
	if w.last == 0xFF {
		w.b = append(w.b, 0)
	}
	return w.b
}

// workPacket is one packet that includes every block of a gw x gh grid with
// np passes and ln bytes of pseudo-random data each. Every tag-tree node
// reads a single 1 bit the first time a block below it is visited, so the
// header is written by tracking which nodes were visited.
func workPacket(gw, gh, np, ln int) (hdr, body []byte) {
	w := &workBits{}
	w.put(1, 1)
	var levels [][2]int
	for cw, ch := gw, gh; ; cw, ch = (cw+1)/2, (ch+1)/2 {
		levels = append(levels, [2]int{cw, ch})
		if cw == 1 && ch == 1 {
			break
		}
	}
	seen := [2]map[[3]int]bool{{}, {}}
	visit := func(tree, x, y int) {
		for l := len(levels) - 1; l >= 0; l-- {
			k := [3]int{l, x >> uint(l), y >> uint(l)}
			if !seen[tree][k] {
				seen[tree][k] = true
				w.put(1, 1)
			}
		}
	}
	rs := uint32(12345)
	for y := 0; y < gh; y++ {
		for x := 0; x < gw; x++ {
			visit(0, x, y) // inclusion
			visit(1, x, y) // zero bit-planes
			switch {
			case np == 1:
				w.put(0, 1)
			case np == 2:
				w.put(2, 2)
			case np <= 5:
				w.put(3, 2)
				w.put(np-3, 2)
			case np <= 36:
				w.put(15, 4)
				w.put(np-6, 5)
			default:
				w.put(15, 4)
				w.put(31, 5)
				w.put(np-37, 7)
			}
			w.put(0, 1) // the length indicator stays at 3
			bits := 3
			for v := np; v > 1; v >>= 1 {
				bits++
			}
			w.put(ln, bits)
			for i := 0; i < ln; i++ {
				rs = rs*1664525 + 1013904223
				body = append(body, byte(rs>>24))
			}
		}
	}
	return w.flush(), body
}

// workStream describes a codestream with one component, 5-3 wavelet and
// no quantisation; the tile-parts it holds carry the given data.
type workStream struct {
	w, h, tw, th uint32
	levels       int
	cb           int // code-block exponent
	exp          int // quantisation exponent: sets the bit-planes
	layers       int
	prog         byte
	precinct     byte
	parts        [][]byte // data of tile-part i, which belongs to tile i
}

func (c workStream) bytes() []byte {
	var b []byte
	u16 := func(v int) { b = binary.BigEndian.AppendUint16(b, uint16(v)) }
	u32 := func(v uint32) { b = binary.BigEndian.AppendUint32(b, v) }
	b = append(b, 0xFF, 0x4F, 0xFF, 0x51)
	u16(41)
	u16(0)
	for _, v := range []uint32{c.w, c.h, 0, 0, c.tw, c.th, 0, 0} {
		u32(v)
	}
	u16(1)
	b = append(b, 7, 1, 1)
	n, scod := 12, byte(0)
	if c.precinct != 0 {
		n += c.levels + 1
		scod = 1
	}
	b = append(b, 0xFF, 0x52)
	u16(n)
	b = append(b, scod, c.prog)
	u16(max(c.layers, 1))
	b = append(b, 0, byte(c.levels), byte(c.cb-2), byte(c.cb-2), 0, 1)
	if c.precinct != 0 {
		for i := 0; i <= c.levels; i++ {
			b = append(b, c.precinct)
		}
	}
	nb := 3*c.levels + 1
	b = append(b, 0xFF, 0x5C)
	u16(3 + nb)
	b = append(b, 2<<5)
	for i := 0; i < nb; i++ {
		b = append(b, byte(c.exp<<3))
	}
	for i, p := range c.parts {
		b = append(b, 0xFF, 0x90)
		u16(10)
		u16(i)
		u32(uint32(14 + len(p)))
		b = append(b, 0, 1, 0xFF, 0x93)
		b = append(b, p...)
	}
	return append(b, 0xFF, 0xD9)
}

var workLimits = Limits{MaxPixels: 1 << 22, MaxWorkingBytes: 64 << 20, MaxPackets: 1 << 20, MaxTiles: 4096}

// decodeWork decodes data and reports the error, the bytes allocated, and
// what is left of the three work allowances.
func decodeWork(t *testing.T, data []byte) (cs *codestream, alloc uint64, err error) {
	t.Helper()
	lim := workLimits.withDefaults()
	_, cs, perr := openStream(data, lim, false)
	if perr != nil {
		t.Fatal(perr)
	}
	alloc = allocBytes(func() { _, _, _, err = cs.decodeComponents(nil, 0, Rect{}) })
	return
}

// Coding passes over data that is a few bytes per block: millions of samples
// times dozens of passes would fit the old fixed allowance of 2^27 visits.
func TestWorkPassesOverShortData(t *testing.T) {
	for _, c := range []struct{ cb, np, ln int }{{6, 32, 2}, {6, 32, 8}, {5, 32, 4}} {
		pk, body := workPacket(2048>>uint(c.cb), 2048>>uint(c.cb), c.np, c.ln)
		data := workStream{w: 2048, h: 2048, tw: 2048, th: 2048, cb: c.cb, exp: 28,
			parts: [][]byte{append(pk, body...)}}.bytes()
		cs, _, err := decodeWork(t, data)
		if !errors.Is(err, ErrLimit) {
			t.Fatalf("%+v: got %v, want ErrLimit", c, err)
		}
		// The allowance may be overdrawn by the blocks that were running
		// when it ran out, a few hundred thousand units each at most.
		if over := -cs.workLeft.Load(); over > 1<<21 {
			t.Errorf("%+v: overdrew the pass allowance by %d units", c, over)
		}
	}
}

// Every packet of a long run of layers has a header that starts with a 1 bit
// and then reads one tag-tree bit, yet walks every code-block of a precinct
// of 65536: the walk must be charged, or 3000 bytes cost 2*10^8 steps.
func TestWorkPacketHeadersOverManyBlocks(t *testing.T) {
	const layers = 3000
	part := make([]byte, layers)
	for i := range part {
		part[i] = 0x80
	}
	data := workStream{w: 1024, h: 1024, tw: 1024, th: 1024, cb: 2, exp: 8, layers: layers,
		parts: [][]byte{part}}.bytes()
	cs, _, err := decodeWork(t, data)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v, want ErrLimit", err)
	}
	if over := -cs.walkLeft; over > 1<<17 {
		t.Errorf("overdrew the header allowance by %d units", over)
	}
	if spent := walkBase + walkPerByte*int64(len(data)) - cs.walkLeft; spent > 2*(walkBase+walkPerByte*int64(len(data))) {
		t.Errorf("spent %d units on %d bytes", spent, len(data))
	}
}

// Many small tiles with tiny precincts: the structure of each tile fits the
// per-tile bound, but their sum is far more than the data could fill.
func TestWorkTileStructures(t *testing.T) {
	parts := make([][]byte, 1024)
	for i := range parts {
		parts[i] = []byte{0}
	}
	data := workStream{w: 2048, h: 2048, tw: 64, th: 64, levels: 5, cb: 4, exp: 8, precinct: 0x11,
		parts: parts}.bytes()
	cs, alloc, err := decodeWork(t, data)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v, want ErrLimit", err)
	}
	if cs.structLeft < 0 {
		t.Errorf("laid out %d structures beyond the allowance", -cs.structLeft)
	}
	if alloc > 64<<20 {
		t.Errorf("allocated %d MiB", alloc>>20)
	}
}

// A component without any coded block is all zero, so its inverse wavelet
// transform and the component transform are skipped; the output is the level
// shift alone.
func TestWorkEmptyTileSkipsTransforms(t *testing.T) {
	data := workStream{w: 512, h: 512, tw: 512, th: 512, levels: 5, cb: 6, exp: 8,
		parts: [][]byte{{0}}}.bytes()
	img, err := Decode(data, &Options{Limits: &workLimits})
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range img.Channels[0].Pix {
		if v != 128 {
			t.Fatalf("sample %d is %d, want 128", i, v)
		}
	}
}
