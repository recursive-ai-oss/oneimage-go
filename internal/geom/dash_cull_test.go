package geom

import (
	"math"
	"reflect"
	"testing"
)

// contoursNear returns the contours of p (as point lists) whose bounds meet
// the box.
func contoursNear(p Path, box [4]float64) [][]float64 {
	var out [][]float64
	var cur []float64
	pi := 0
	flush := func() {
		if len(cur) == 0 {
			return
		}
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for i := 0; i < len(cur); i += 2 {
			x0, x1 = math.Min(x0, cur[i]), math.Max(x1, cur[i])
			y0, y1 = math.Min(y0, cur[i+1]), math.Max(y1, cur[i+1])
		}
		if x1 >= box[0] && x0 <= box[2] && y1 >= box[1] && y0 <= box[3] {
			out = append(out, cur)
		}
		cur = nil
	}
	for _, v := range p.Verbs {
		switch v {
		case MoveTo:
			flush()
			cur = append(cur, p.Pts[pi], p.Pts[pi+1])
			pi += 2
		case LineTo:
			cur = append(cur, p.Pts[pi], p.Pts[pi+1])
			pi += 2
		case QuadTo:
			pi += 4
		case CubicTo:
			cur = append(cur, p.Pts[pi+4], p.Pts[pi+5])
			pi += 6
		}
	}
	flush()
	return out
}

// Culling dashes changes nothing inside the box, on a path with bends.
func TestDashCullKeepsTheInside(t *testing.T) {
	fl := Flat{Pts: []float64{0, 5, 700, 5, 1400, 300, 2000, 40}, Figs: []Fig{{0, 4, false}}}
	box := [4]float64{900, 0, 1000, 400}
	st := Style{Width: 2, MiterLimit: 4, Cap: CapRound, Dash: []float64{3, 2.5, 1, 4}, DashOffset: 1.5}
	full, err := Stroke(&fl, st)
	if err != nil {
		t.Fatal(err)
	}
	st.Cull = &box
	cut, err := Stroke(&fl, st)
	if err != nil {
		t.Fatal(err)
	}
	if len(cut.Verbs) >= len(full.Verbs)/4 {
		t.Errorf("culled outline has %d verbs against %d", len(cut.Verbs), len(full.Verbs))
	}
	near := box
	a, b := contoursNear(full, near), contoursNear(cut, near)
	if len(a) == 0 || !reflect.DeepEqual(a, b) {
		t.Errorf("dashes near the box differ: %d with culling, %d without", len(b), len(a))
	}
}

// A line far longer than the dash limit allows is stroked when only a short
// stretch of it is wanted.
func TestDashCullAllowsVeryLongLines(t *testing.T) {
	fl := Flat{Pts: []float64{0, 5, 1e9, 5}, Figs: []Fig{{0, 2, false}}}
	st := Style{Width: 1, MiterLimit: 4, Dash: []float64{3, 3}}
	if _, err := Stroke(&fl, st); err == nil {
		t.Fatal("the uncut line should exceed the dash limit")
	}
	box := [4]float64{-1, -1, 41, 11}
	st.Cull = &box
	out, err := Stroke(&fl, st)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(out.Verbs); n == 0 || n > 400 {
		t.Errorf("%d verbs for a 40 px window", n)
	}
}
