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

// The outline of a long zigzag grows with the number of input points, a few
// points each, whatever the platform: this is the work bound behind the
// render of a polygon with hundreds of thousands of segments.
func TestStrokeOutlineIsLinear(t *testing.T) {
	const n = 400000
	fl := Flat{Pts: make([]float64, 0, 2*n)}
	for i := 0; i < n; i++ {
		fl.Pts = append(fl.Pts, float64(1+i%2), float64(1+i%2)+float64(i%3))
	}
	fl.Figs = []Fig{{0, n, true}}
	out, err := Stroke(&fl, Style{Width: 1, MiterLimit: 4})
	if err != nil {
		t.Fatal(err)
	}
	if pts := len(out.Pts) / 2; pts > 8*n {
		t.Errorf("%d outline points from %d input points", pts, n)
	}
	if len(out.Verbs) > 8*n {
		t.Errorf("%d verbs from %d input points", len(out.Verbs), n)
	}
}
