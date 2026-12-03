package icc

import "testing"

// The CMYK kernel must equal the general grid path bit for bit: it is the
// same arithmetic with the lookups moved out of the pixel loop.
func TestRow8CMYKKernelMatchesGeneric(t *testing.T) {
	p, err := Parse(GenericCMYKBytes(), 0)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := NewTransform(p, Builtin("srgb"), RelativeColorimetric, true)
	if err != nil {
		t.Fatal(err)
	}
	g := tr.getGrid()
	if g.nin != 4 || g.nout != 3 {
		t.Fatalf("grid is %d to %d", g.nin, g.nout)
	}
	const n = 20000
	src := make([]uint8, n*4)
	x := uint32(1)
	for i := range src {
		x = x*1664525 + 1013904223
		src[i] = uint8(x >> 24)
		if i%97 == 0 { // exercise the edges of the cube
			src[i] = []uint8{0, 255}[x>>8&1]
		}
	}
	got := make([]uint8, n*3)
	g.row8x4to3(got, 3, src, 4, n)
	var in, out [4]float32
	for i := 0; i < n; i++ {
		for c := 0; c < 4; c++ {
			in[c] = float32(src[i*4+c]) * (1.0 / 255)
		}
		g.eval(&in, &out)
		for c := 0; c < 3; c++ {
			if w := uint8(float32(out[c]*255) + 0.5); got[i*3+c] != w {
				t.Fatalf("pixel %d channel %d: kernel %d, generic %d", i, c, got[i*3+c], w)
			}
		}
	}
}
