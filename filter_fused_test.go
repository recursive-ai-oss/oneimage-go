package oneimage

import (
	"bytes"
	"context"
	"image"
	"math/rand"
	"testing"
)

// The fused blur must give the bytes of load, filtSeparable and pack.
func TestFiltFusedEqualsStaged(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for _, f := range []PixelFormat{NRGBA8, RGBA8, Gray8, RGB8} {
		for _, sz := range [][2]int{{1, 1}, {3, 40}, {61, 37}, {200, 9}} {
			p := NewPixmap(image.Rect(0, 0, sz[0], sz[1]), f)
			rng.Read(p.Pix8)
			if f == RGBA8 {
				for i := 0; i < len(p.Pix8); i += 4 { // premultiplied: colour never above alpha
					a := p.Pix8[i+3]
					p.Pix8[i], p.Pix8[i+1], p.Pix8[i+2] = min(p.Pix8[i], a), min(p.Pix8[i+1], a), min(p.Pix8[i+2], a)
				}
			}
			for _, ks := range [][2][]float64{{filtGaussKernel(2), filtGaussKernel(3)}, {filtGaussKernel(1), nil}, {nil, filtGaussKernel(2.5)}, {filtGaussKernel(0.6), filtGaussKernel(0.6)}} {
				for _, e := range []Edge{EdgeClamp, EdgeMirror, EdgeConstant} {
					for _, lin := range []bool{false, true} {
						pl, back, err := filtLoad(context.Background(), 1, p, lin)
						if err != nil {
							t.Fatal(err)
						}
						st, err := filtSeparable(context.Background(), 1, pl, ks[0], ks[1], e)
						if err != nil {
							t.Fatal(err)
						}
						want, err := back(st)
						if err != nil {
							t.Fatal(err)
						}
						for _, par := range []int{1, 3} {
							got, err := filtFused(context.Background(), par, p, lin, ks[0], ks[1], e)
							if err != nil {
								t.Fatal(err)
							}
							if !bytes.Equal(got.Pix8, want.Pix8) {
								t.Fatalf("%v %v kernels %d/%d edge %v linear %v par %d: fused differs from staged", f, sz, len(ks[0]), len(ks[1]), e, lin, par)
							}
						}
					}
				}
			}
		}
	}
}
