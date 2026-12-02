package geom

import "testing"

// A figure that crosses the box with far-away corners is cut to the box: no
// point stays outside and the count stays within a small multiple of the input.
func TestClipToBoundsFarFigures(t *testing.T) {
	var fl Flat
	n := 0
	add := func(x, y float64) { fl.Pts = append(fl.Pts, x, y); n++ }
	for i := 0; i < 1000; i++ {
		add(-2e9, float64(i))
		add(2e9, float64(i)+0.5)
	}
	fl.Figs = []Fig{{0, n, true}}
	out := fl.ClipTo(-1, -1, 9, 9)
	if len(out.Figs) != 1 {
		t.Fatalf("%d figures", len(out.Figs))
	}
	if got := len(out.Pts) / 2; got > 4*n {
		t.Errorf("%d points from %d", got, n)
	}
	for i := 0; i < len(out.Pts); i += 2 {
		if x, y := out.Pts[i], out.Pts[i+1]; x < -1 || x > 9 || y < -1 || y > 9 {
			t.Fatalf("point (%v, %v) outside the box", x, y)
		}
	}
}

func TestClipToKeepsInsideAndDropsOutside(t *testing.T) {
	fl := Flat{
		Pts:  []float64{1, 1, 4, 1, 4, 4, 100, 100, 200, 100, 200, 200},
		Figs: []Fig{{0, 3, true}, {3, 6, true}},
	}
	out := fl.ClipTo(0, 0, 10, 10)
	if len(out.Figs) != 1 || len(out.Pts) != 6 {
		t.Fatalf("got %d figures, %d coordinates", len(out.Figs), len(out.Pts))
	}
}
