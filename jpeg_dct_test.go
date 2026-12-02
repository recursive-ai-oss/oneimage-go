package oneimage

import (
	"math"
	"testing"
)

// refIDCT is the definition of the 8x8 inverse DCT (T.81 A.3.3) in floating
// point, with the level shift of 128 applied and no rounding.
func refIDCT(coef *[64]int16, q *[64]int32) (out [64]float64) {
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			s := 0.0
			for v := 0; v < 8; v++ {
				for u := 0; u < 8; u++ {
					cu, cv := 1.0, 1.0
					if u == 0 {
						cu = 1 / math.Sqrt2
					}
					if v == 0 {
						cv = 1 / math.Sqrt2
					}
					s += cu * cv * float64(int32(coef[v*8+u])*q[v*8+u]) *
						math.Cos(float64(2*x+1)*float64(u)*math.Pi/16) * math.Cos(float64(2*y+1)*float64(v)*math.Pi/16)
				}
			}
			out[y*8+x] = s/4 + 128
		}
	}
	return
}

func TestJPEGIDCTAgainstDefinition(t *testing.T) {
	seed := uint32(7)
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>8) % n
	}
	var q [64]int32
	for i := range q {
		q[i] = int32(1 + next(30))
	}
	for iter := 0; iter < 400; iter++ {
		var c [64]int16
		c[0] = int16(next(300) - 150)
		for k := 0; k < next(20); k++ {
			c[next(64)] = int16(next(40) - 20)
		}
		ref := refIDCT(&c, &q)
		var got [64]uint8
		jpegIDCT(&c, &q, got[:], 8, 8)
		for i := range got {
			want := math.Min(math.Max(math.Round(ref[i]), 0), 255)
			if math.Abs(float64(got[i])-want) > 1 {
				t.Fatalf("block %d sample %d: got %d, definition gives %.2f", iter, i, got[i], ref[i])
			}
		}
		// Reduced transforms give the mean of the samples they replace.
		for _, n := range []int{2, 4} {
			var red [16]uint8
			jpegIDCTReduced(&c, &q, red[:], n, n, 8)
			g := 8 / n
			for y := 0; y < n; y++ {
				for x := 0; x < n; x++ {
					sum := 0.0
					for j := 0; j < g; j++ {
						for i := 0; i < g; i++ {
							sum += ref[(y*g+j)*8+x*g+i]
						}
					}
					want := math.Min(math.Max(sum/float64(g*g), 0), 255)
					if math.Abs(float64(red[y*n+x])-want) > 2 {
						t.Fatalf("1/%d block %d (%d,%d): got %d, mean is %.2f", 8/n, iter, x, y, red[y*n+x], want)
					}
				}
			}
		}
	}
}

func TestJPEGFDCTInvertsIDCT(t *testing.T) {
	var blk [64]int32
	for i := range blk {
		blk[i] = int32((i*37)%200) - 100
	}
	orig := blk
	jpegFDCT(&blk)
	var c [64]int16
	var q [64]int32
	for i := range c {
		c[i] = int16((blk[i] + 4) >> 3)
		q[i] = 1
	}
	var out [64]uint8
	jpegIDCT(&c, &q, out[:], 8, 8)
	for i := range out {
		if d := int32(out[i]) - (orig[i] + 128); d > 2 || d < -2 {
			t.Fatalf("sample %d: %d after the round trip, want %d", i, out[i], orig[i]+128)
		}
	}
}

func TestJPEGArithmeticTableShape(t *testing.T) {
	// Table D.3 has 113 states; every transition stays inside it, and an
	// LPS never leads to a smaller estimate than the state it left, except
	// in the first state of each family.
	for i, e := range jpegQe {
		if int(e.nlps) >= len(jpegQe) || int(e.nmps) >= len(jpegQe) {
			t.Fatalf("state %d leaves the table", i)
		}
		if e.nmps != uint8(i) && e.switchMP == 0 && jpegQe[e.nmps].qe > e.qe {
			t.Errorf("state %d: an MPS raises the estimate", i)
		}
	}
}
