package quant

import (
	"bytes"
	"math/rand"
	"testing"
)

func photo(w, h int) []uint8 {
	rng := rand.New(rand.NewSource(1))
	p := make([]uint8, 4*w*h)
	for i := 0; i < w*h; i++ {
		p[4*i] = uint8(i%w*255/w) + uint8(rng.Intn(6))
		p[4*i+1] = uint8(i/w*255/h) + uint8(rng.Intn(6))
		p[4*i+2] = uint8(128 + rng.Intn(40))
		p[4*i+3] = 255
	}
	return p
}

func TestReducersBoundAndDeterminism(t *testing.T) {
	pix := photo(80, 60)
	for _, n := range []int{2, 5, 16, 100, 256} {
		for name, f := range map[string]func(int, ...[]uint8) []RGB{"wu": Wu, "octree": Octree} {
			a := f(n, pix)
			if len(a) == 0 || len(a) > n {
				t.Fatalf("%s(%d) gave %d colours", name, n, len(a))
			}
			b := f(n, pix)
			if len(a) != len(b) {
				t.Fatalf("%s(%d) is not deterministic", name, n)
			}
			for i := range a {
				if a[i] != b[i] {
					t.Fatalf("%s(%d) is not deterministic", name, n)
				}
			}
		}
	}
	// Transparent pixels never vote.
	clear := make([]uint8, 4*10)
	if Wu(8, clear) != nil || Octree(8, clear) != nil {
		t.Fatal("a fully transparent image has no colours")
	}
}

func TestFixedPalettes(t *testing.T) {
	if n := len(CSS()); n != 139 {
		t.Fatalf("CSS has %d colours", n)
	}
	if n := len(Werner()); n != 110 {
		t.Fatalf("Werner has %d colours", n)
	}
}

func TestDitheringMapsEveryPixelInPalette(t *testing.T) {
	w, h := 33, 21
	pix := photo(w, h)
	pix[3] = 0 // one transparent pixel
	pal := Wu(8, pix)
	m := NewMapper(pal)
	kernels := []*Kernel{&FloydSteinberg, &Atkinson, &Burkes, &JarvisJudiceNinke, &Stucki, &Sierra3, &Sierra2, &SierraLite, &StevensonArce}
	for _, k := range kernels {
		out := make([]uint8, w*h)
		Diffuse(out, pix, 4*w, w, h, m, k, 250)
		if out[0] != 250 {
			t.Fatal("transparent pixel not marked")
		}
		for _, v := range out[1:] {
			if int(v) >= len(pal) {
				t.Fatalf("index %d outside the palette", v)
			}
		}
		again := make([]uint8, w*h)
		Diffuse(again, pix, 4*w, w, h, NewMapper(pal), k, 250)
		if !bytes.Equal(out, again) {
			t.Fatal("not deterministic")
		}
	}
	for _, n := range []int{2, 4, 8, 16} {
		out := make([]uint8, w*h)
		Ordered(out, pix, 4*w, w, h, m, Bayer(n), n, Spread(pal), 250)
	}
}

func TestBayer(t *testing.T) {
	for _, n := range []int{2, 4, 8, 16} {
		b := Bayer(n)
		seen := make([]bool, n*n)
		for _, v := range b {
			seen[v] = true
		}
		for i, s := range seen {
			if !s {
				t.Fatalf("Bayer(%d) misses %d", n, i)
			}
		}
	}
}

func FuzzReducers(f *testing.F) {
	f.Add(photo(8, 8), 7)
	f.Fuzz(func(t *testing.T, pix []uint8, n int) {
		n = 1 + (n&0xff)%256
		for _, c := range [][]RGB{Wu(n, pix), Octree(n, pix)} {
			if len(c) > n {
				t.Fatalf("%d colours for %d", len(c), n)
			}
		}
	})
}
