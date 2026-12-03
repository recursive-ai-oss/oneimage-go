package raster

import "testing"

// Coverage outside the live blocks is zero, and a rasterizer that reuses its
// scratch after other shapes gives the same rows as a fresh one.
func TestLiveBlocksAndScratchReuse(t *testing.T) {
	seed := uint64(12345)
	rnd := func() float64 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return float64(seed>>33) / float64(1<<31)
	}
	const w, h, bh = 300, 120, 16
	var shared []float64
	for n := 0; n < 40; n++ {
		var pts []float64
		for i := 0; i < 3+n%6; i++ {
			pts = append(pts, rnd()*w*1.4-30, rnd()*h*1.2-10)
		}
		for _, rule := range []Rule{NonZero, EvenOdd} {
			fl := flatPoly(pts...)
			fresh, err := New(fl, w, h, bh, rule, true)
			if err != nil {
				t.Fatal(err)
			}
			reuse, err := New(fl, w, h, bh, rule, true)
			if err != nil {
				t.Fatal(err)
			}
			reuse.SetScratch(shared)
			if fresh.Empty() {
				continue
			}
			nw := fresh.X1 - fresh.X0
			a, b := make([]float32, bh*nw), make([]float32, bh*nw)
			first, end := fresh.Bands()
			for band := first; band < end; band++ {
				y0, y1 := fresh.Rows(band, a)
				reuse.Rows(band, b)
				for k := 0; k < y1-y0; k++ {
					live := fresh.Live(k)
					for x := 0; x < nw; x++ {
						if a[k*nw+x] != b[k*nw+x] {
							t.Fatalf("shape %d: reused scratch differs at row %d col %d", n, y0+k, x)
						}
						bit := (x >> BlockShift)
						if a[k*nw+x] != 0 && live[bit>>6]>>(bit&63)&1 == 0 {
							t.Fatalf("shape %d: coverage %v at row %d col %d outside the live blocks", n, a[k*nw+x], y0+k, x)
						}
					}
				}
			}
			shared = reuse.Scratch()
		}
	}
}
