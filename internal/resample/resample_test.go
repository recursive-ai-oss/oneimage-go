package resample

import (
	"math"
	"testing"
)

func TestTablesSumToOneAndStayInside(t *testing.T) {
	filters := []Filter{Box, Bilinear, CatmullRom, Mitchell, Lanczos2, Lanczos3, Lanczos5, Lanczos8, Hermite, Robidoux, RobidouxSharp, Spline, Welch}
	for _, f := range filters {
		for _, sz := range [][2]int{{40, 23}, {23, 40}, {7, 7}, {1000, 3}, {3, 1000}, {1, 5}, {5, 1}} {
			tb := New(sz[0], sz[1], f)
			for o := range tb.Start {
				st, cnt := int(tb.Start[o]), int(tb.Count[o])
				if st < 0 || st+cnt > sz[0] || cnt < 1 {
					t.Fatalf("filter %d %v: row %d reads %d..%d of %d", f, sz, o, st, st+cnt, sz[0])
				}
				var sum float64
				for _, w := range tb.W[tb.Off[o] : int(tb.Off[o])+cnt] {
					sum += float64(w)
				}
				if math.Abs(sum-1) > 1e-5 {
					t.Fatalf("filter %d %v: row %d sums to %g", f, sz, o, sum)
				}
			}
		}
	}
}

func TestNearestPicksTheCellOfTheCentre(t *testing.T) {
	tb := New(10, 4, Nearest) // centres at 1.25, 3.75, 6.25, 8.75
	want := []int32{1, 3, 6, 8}
	for o, w := range want {
		if tb.Start[o] != w {
			t.Errorf("output %d reads %d, want %d", o, tb.Start[o], w)
		}
	}
}

func TestBoxAveragesExactly(t *testing.T) {
	tb := New(6, 2, Box)
	for o := 0; o < 2; o++ {
		var got float64
		for k := 0; k < int(tb.Count[o]); k++ {
			if int(tb.Start[o])+k >= 3*o && int(tb.Start[o])+k < 3*o+3 {
				got += float64(tb.W[int(tb.Off[o])+k])
			}
		}
		if math.Abs(got-1) > 1e-6 {
			t.Errorf("output %d takes %g of its own three samples", o, got)
		}
	}
}
