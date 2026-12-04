package raster

import (
	"math"
	"testing"

	"recursiveai.org/go/oneimage/internal/geom"
)

func flatPoly(pts ...float64) *geom.Flat {
	return &geom.Flat{Pts: pts, Figs: []geom.Fig{{Start: 0, End: len(pts) / 2, Closed: true}}}
}

func area(t *testing.T, fl *geom.Flat, w, h, bh int, rule Rule, aa bool) float64 {
	t.Helper()
	r, err := New(fl, w, h, bh, rule, aa)
	if err != nil {
		t.Fatal(err)
	}
	if r.Empty() {
		return 0
	}
	nw := r.X1 - r.X0
	buf := make([]float32, bh*nw)
	sum := 0.0
	first, end := r.Bands()
	for b := first; b < end; b++ {
		y0, y1 := r.Rows(b, buf)
		for _, v := range buf[:(y1-y0)*nw] {
			sum += float64(v)
		}
	}
	return sum
}

// Edges that run upwards through several bands used to be cut from the wrong
// end, which dropped or smeared coverage between band boundaries.
func TestBandsAgreeWithOneBand(t *testing.T) {
	shapes := map[string]*geom.Flat{
		"clockwise":     flatPoly(4, 3, 50, 9, 12, 55, 6, 40),
		"anticlockwise": flatPoly(4, 3, 6, 40, 12, 55, 50, 9),
		"thin diagonal": flatPoly(2, 2, 60, 60, 58, 62, 0, 4),
	}
	for name, fl := range shapes {
		want := area(t, fl, 64, 64, 64, NonZero, true)
		for _, bh := range []int{1, 3, 8, 16} {
			if got := area(t, fl, 64, 64, bh, NonZero, true); math.Abs(got-want) > 1e-3 {
				t.Errorf("%s: band height %d gives area %.4f, one band %.4f", name, bh, got, want)
			}
		}
	}
}

func TestRectangleArea(t *testing.T) {
	if got := area(t, flatPoly(1.5, 2, 9.5, 2, 9.5, 12.25, 1.5, 12.25), 16, 16, 4, NonZero, true); math.Abs(got-8*10.25) > 1e-3 {
		t.Errorf("area %.4f, want %.4f", got, 8*10.25)
	}
}

func TestEvenOddHole(t *testing.T) {
	fl := &geom.Flat{
		Pts:  []float64{0, 0, 10, 0, 10, 10, 0, 10, 2, 2, 8, 2, 8, 8, 2, 8},
		Figs: []geom.Fig{{Start: 0, End: 4, Closed: true}, {Start: 4, End: 8, Closed: true}},
	}
	if got := area(t, fl, 10, 10, 3, EvenOdd, true); math.Abs(got-64) > 1e-3 {
		t.Errorf("even-odd area %.4f, want 64", got)
	}
	if got := area(t, fl, 10, 10, 3, NonZero, true); math.Abs(got-100) > 1e-3 {
		t.Errorf("non-zero area %.4f, want 100", got)
	}
}

// The block holding the two columns after the output can start past the end
// of the row (a width of 31 or 63 with 32-wide blocks); every width must work
// and give the exact area.
func TestEveryWidthRasterises(t *testing.T) {
	for w := 1; w <= 70; w++ {
		for _, rule := range []Rule{NonZero, EvenOdd} {
			fl := flatPoly(0, 1, float64(w), 1, float64(w), 4, 0, 4)
			if got, want := area(t, fl, w+2, 6, 2, rule, true), 3*float64(w); math.Abs(got-want) > 1e-3 {
				t.Errorf("width %d rule %d: area %.4f, want %.4f", w, rule, got, want)
			}
		}
	}
}

// An edge that runs left across the whole canvas crosses the right border
// before the left one. Cutting at the left border first left a piece that
// spanned the canvas with the wrong slope, and the coverage of rows below the
// first depended on how tall the canvas was.
func TestLeftwardEdgeAcrossCanvas(t *testing.T) {
	fl := flatPoly(0.16796875, 0.52734375, 3, 1.52734375, 3, 2.58984375, -0.16796875, 1.47265625)
	rows := func(h int) []float32 {
		r, err := New(fl, 2, h, 256, NonZero, true)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]float32, 256*2)
		y0, y1 := r.Rows(0, buf)
		if y0 != 0 || y1 != h {
			t.Fatalf("rows %d..%d of %d", y0, y1, h)
		}
		return buf[:2*h]
	}
	// Exact areas of the four-sided strip in each pixel, by supersampling.
	want := []float32{0.3107, 0.0453, 0.7082, 0.9381, 0, 0.0798}
	for _, h := range []int{2, 3} {
		got := rows(h)
		for i := 0; i < 2*h; i++ {
			if math.Abs(float64(got[i]-want[i])) > 0.002 {
				t.Errorf("height %d pixel %d: coverage %.4f, want %.4f", h, i, got[i], want[i])
			}
		}
	}
}
