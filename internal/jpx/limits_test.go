package jpx

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// craft describes a codestream header to build by hand; the tile data is
// empty, which is all a limit check needs.
type craft struct {
	x1, y1, x0, y0 uint32
	tw, th         uint32
	comps          int
	levels         int
	xcb, ycb       int  // exponent minus two
	precinct       byte // 0 for the maximal precincts, else the PPx|PPy<<4 byte of every resolution
	layers         int
}

func (c craft) bytes() []byte {
	var b []byte
	u16 := func(v int) { b = binary.BigEndian.AppendUint16(b, uint16(v)) }
	u32 := func(v uint32) { b = binary.BigEndian.AppendUint32(b, v) }
	b = append(b, 0xFF, 0x4F, 0xFF, 0x51)
	u16(38 + 3*c.comps)
	u16(0)
	u32(c.x1)
	u32(c.y1)
	u32(c.x0)
	u32(c.y0)
	u32(c.tw)
	u32(c.th)
	u32(0)
	u32(0)
	u16(c.comps)
	for i := 0; i < c.comps; i++ {
		b = append(b, 7, 1, 1)
	}
	// COD
	n := 12
	scod := byte(0)
	if c.precinct != 0 {
		n += c.levels + 1
		scod = 1
	}
	b = append(b, 0xFF, 0x52)
	u16(n)
	b = append(b, scod, 0)
	u16(max(c.layers, 1))
	b = append(b, 0, byte(c.levels), byte(c.xcb), byte(c.ycb), 0, 1)
	if c.precinct != 0 {
		for i := 0; i <= c.levels; i++ {
			b = append(b, c.precinct)
		}
	}
	// QCD, no quantisation: one exponent byte per sub-band.
	nb := 3*c.levels + 1
	b = append(b, 0xFF, 0x5C)
	u16(3 + nb)
	b = append(b, 2<<5)
	for i := 0; i < nb; i++ {
		b = append(b, 8<<3)
	}
	// One tile-part with no packets.
	b = append(b, 0xFF, 0x90)
	u16(10)
	u16(0)
	u32(14 + 2)
	b = append(b, 0, 1, 0xFF, 0x93)
	b = append(b, 0xFF, 0xD9)
	return b
}

func allocBytes(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// Streams that ask for more than the limits allow fail with ErrLimit before
// anything proportional to the request is allocated.
func TestLimitsFailBeforeAllocating(t *testing.T) {
	base := craft{x1: 64, y1: 64, tw: 64, th: 64, comps: 1, levels: 1, xcb: 4, ycb: 4}
	tests := []struct {
		name string
		c    craft
		lim  *Limits
	}{
		{"pixels", craft{x1: 1 << 20, y1: 1 << 20, tw: 1 << 20, th: 1 << 20, comps: 1, levels: 1, xcb: 4, ycb: 4}, nil},
		{"dimension", craft{x1: 70000, y1: 2, tw: 70000, th: 2, comps: 1, levels: 1, xcb: 4, ycb: 4}, nil},
		{"components", craft{x1: 8, y1: 8, tw: 8, th: 8, comps: 40, levels: 1, xcb: 4, ycb: 4}, &Limits{MaxComponents: 16}},
		{"tiles", craft{x1: 4096, y1: 4096, tw: 1, th: 1, comps: 1, levels: 0, xcb: 4, ycb: 4}, nil},
		{"tiles-custom", craft{x1: 64, y1: 64, tw: 8, th: 8, comps: 1, levels: 1, xcb: 4, ycb: 4}, &Limits{MaxTiles: 10}},
		{"pixels-custom", base, &Limits{MaxPixels: 1000}},
		// Precincts of 2x2 samples: millions of them in one tile.
		{"precincts", craft{x1: 8192, y1: 8192, tw: 8192, th: 8192, comps: 1, levels: 1, xcb: 4, ycb: 4, precinct: 0x11}, nil},
		// Code-blocks of 4x4 over a large tile.
		{"code-blocks", craft{x1: 16384, y1: 16384, tw: 16384, th: 16384, comps: 1, levels: 0, xcb: 0, ycb: 0}, &Limits{MaxBlocksPerTile: 1 << 16}},
		// Fewer blocks than the configured bound, but far more than 81 bytes can fill.
		{"code-blocks-for-input", craft{x1: 5000, y1: 5000, tw: 5000, th: 5000, comps: 1, levels: 0, xcb: 0, ycb: 0}, nil},
		// A big image from a few bytes: the expansion ratio.
		{"expansion", craft{x1: 16000, y1: 16000, tw: 16000, th: 16000, comps: 3, levels: 5, xcb: 4, ycb: 4}, nil},
		{"working-memory", craft{x1: 8000, y1: 8000, tw: 8000, th: 8000, comps: 1, levels: 5, xcb: 4, ycb: 4}, &Limits{MaxWorkingBytes: 1 << 20, MaxExpansion: 1 << 40}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.c.bytes()
			var err error
			n := allocBytes(func() { _, err = Decode(data, &Options{Limits: tc.lim}) })
			if !errors.Is(err, ErrLimit) {
				t.Fatalf("got %v, want ErrLimit", err)
			}
			if n > 64<<20 {
				t.Errorf("allocated %d MiB before failing", n>>20)
			}
			_, err = Identify(data, tc.lim)
			if tc.name != "expansion" && tc.name != "code-blocks-for-input" && tc.name != "working-memory" && tc.name != "precincts" && tc.name != "code-blocks" && !errors.Is(err, ErrLimit) {
				t.Errorf("Identify got %v, want ErrLimit", err)
			}
		})
	}
}

// A header with more components than the old default of 256 is accepted: the
// standard allows 16384.
func TestManyComponentsHeader(t *testing.T) {
	c := craft{x1: 8, y1: 8, tw: 8, th: 8, comps: 300, levels: 1, xcb: 4, ycb: 4}
	info, err := Identify(c.bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.Components != 300 {
		t.Fatalf("got %d components", info.Components)
	}
}

// Markers FF30 to FF3F are reserved and carry no length (A.1.1); a decoder
// skips them in main and tile-part headers.
func TestReservedMarkersAreSkipped(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "gen", "tiles-32.j2k"))
	if err != nil {
		t.Skip("no corpus")
	}
	want, err := Decode(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Insert after SIZ (SOC is 2 bytes, then marker, length, segment).
	sizEnd := 2 + 2 + int(binary.BigEndian.Uint16(data[4:]))
	mod := append(append(append([]byte{}, data[:sizEnd]...), 0xFF, 0x30, 0xFF, 0x3F), data[sizEnd:]...)
	// And after the first SOT segment, before SOD, inside the tile-part header.
	for i := 0; i+1 < len(mod); i++ {
		if mod[i] == 0xFF && mod[i+1] == 0x90 {
			psot := binary.BigEndian.Uint32(mod[i+6:])
			binary.BigEndian.PutUint32(mod[i+6:], psot+2)
			// Psot of the first tile-part grows by the inserted marker.
			end := i + 12
			mod = append(mod[:end], append([]byte{0xFF, 0x31}, mod[end:]...)...)
			break
		}
	}
	got, err := Decode(mod, &Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Channels) != len(want.Channels) {
		t.Fatal("channel count differs")
	}
	for c := range want.Channels {
		for i, v := range want.Channels[c].Pix {
			if got.Channels[c].Pix[i] != v {
				t.Fatalf("channel %d differs at %d", c, i)
			}
		}
	}
}
