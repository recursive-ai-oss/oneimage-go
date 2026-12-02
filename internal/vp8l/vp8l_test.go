package vp8l

import (
	"math/rand"
	"testing"
)

func testImage(kind string, w, h int, seed int64) []uint32 {
	rng := rand.New(rand.NewSource(seed))
	pix := make([]uint32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var p uint32
			switch kind {
			case "noise":
				p = rng.Uint32()
			case "photo":
				r := uint32(x*3+y) & 0xff
				g := uint32(x+y*2+rng.Intn(5)) & 0xff
				b := uint32(x*y/4+rng.Intn(3)) & 0xff
				p = 0xff000000 | r<<16 | g<<8 | b
			case "alpha":
				a := uint32((x * 255) / w)
				p = a<<24 | uint32(x*7&0xff)<<16 | uint32(y*5&0xff)<<8 | uint32((x^y)&0xff)
			case "few":
				c := []uint32{0xff102030, 0x80ff0000, 0xff00ff00, 0, 0xffffffff}
				p = c[(x/3+y/5)%len(c)]
			case "palette16":
				p = 0xff000000 | uint32((x/2+y)%16)*0x101010
			case "flat":
				p = 0xff336699
			}
			pix[y*w+x] = p
		}
	}
	return pix
}

func TestRoundTrip(t *testing.T) {
	sizes := [][2]int{{1, 1}, {2, 3}, {17, 19}, {64, 33}, {129, 65}, {300, 1}, {1, 40}}
	for _, kind := range []string{"noise", "photo", "alpha", "few", "palette16", "flat"} {
		for _, sz := range sizes {
			pix := testImage(kind, sz[0], sz[1], 1)
			for effort := 0; effort <= 6; effort++ {
				enc := Encode(pix, sz[0], sz[1], Options{Effort: effort})
				h, got, err := Decode(enc, 1<<40, 0)
				if err != nil {
					t.Fatalf("%s %v effort %d: %v", kind, sz, effort, err)
				}
				if h.Width != sz[0] || h.Height != sz[1] {
					t.Fatalf("size mismatch")
				}
				for i := range pix {
					if got[i] != pix[i] {
						t.Fatalf("%s %v effort %d: pixel %d got %08x want %08x", kind, sz, effort, i, got[i], pix[i])
					}
				}
				if again := Encode(pix, sz[0], sz[1], Options{Effort: effort}); string(again) != string(enc) {
					t.Fatalf("%s %v effort %d: output not deterministic", kind, sz, effort)
				}
			}
		}
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(Encode(testImage("photo", 17, 19, 1), 17, 19, Options{Effort: 4}))
	f.Add(Encode(testImage("few", 20, 20, 1), 20, 20, Options{Effort: 2}))
	f.Add([]byte{0x2f, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		h, pix, err := Decode(data, 1<<20, 0)
		if err == nil && len(pix) != h.Width*h.Height {
			t.Fatalf("got %d pixels for %dx%d", len(pix), h.Width, h.Height)
		}
	})
}
