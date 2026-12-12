package geom

import (
	"math"
	"testing"
)

func hasPoint(p Path, x, y float64) bool {
	for i := 0; i+1 < len(p.Pts); i += 2 {
		if math.Abs(p.Pts[i]-x) < 1e-9 && math.Abs(p.Pts[i+1]-y) < 1e-9 {
			return true
		}
	}
	return false
}

func strokeOf(t *testing.T, build func(b *Builder), st Style) Path {
	t.Helper()
	var b Builder
	build(&b)
	p, err := b.Path()
	if err != nil {
		t.Fatal(err)
	}
	fl, err := p.Flatten(0.1, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Stroke(&fl, st)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A curve that ends heading straight down meets a line heading right: the
// join turns by exactly 90 degrees whatever the flattened chord before the
// vertex looked like (SVG 2 section 13.5).
func cornerAfterCurve(b *Builder) {
	b.MoveTo(0, 0)
	b.CubicTo(50, 0, 100, 50, 100, 100)
	b.LineTo(200, 100)
}

func TestMiterJoinUsesCurveEndTangent(t *testing.T) {
	out := strokeOf(t, cornerAfterCurve, Style{Width: 10, MiterLimit: 4})
	if !hasPoint(out, 95, 105) {
		t.Fatalf("miter tip (95,105) missing from %v", out.Pts)
	}
}

func TestBevelJoinUsesCurveEndTangent(t *testing.T) {
	out := strokeOf(t, cornerAfterCurve, Style{Width: 10, Join: JoinBevel, MiterLimit: 4})
	if !hasPoint(out, 95, 100) || !hasPoint(out, 100, 105) {
		t.Fatalf("bevel ends missing from %v", out.Pts)
	}
}

func TestRoundJoinUsesCurveEndTangent(t *testing.T) {
	out := strokeOf(t, cornerAfterCurve, Style{Width: 10, Join: JoinRound, MiterLimit: 4})
	if !hasPoint(out, 95, 100) || !hasPoint(out, 100, 105) {
		t.Fatalf("round join ends missing from %v", out.Pts)
	}
}

func TestMiterLimitReadsCurveEndTangent(t *testing.T) {
	// The exact turn is 90 degrees (miter ratio 1.414), the chord's only 45:
	// a limit of 1.2 must bevel, and the tip must not appear.
	out := strokeOf(t, cornerAfterCurve, Style{Width: 10, MiterLimit: 1.2})
	if hasPoint(out, 95, 105) || !hasPoint(out, 95, 100) {
		t.Fatalf("expected a bevel: %v", out.Pts)
	}
}

func TestClosedFigureJoinsUseCurveTangents(t *testing.T) {
	out := strokeOf(t, func(b *Builder) {
		b.MoveTo(0, 0)
		b.CubicTo(50, 0, 100, 50, 100, 100)
		b.LineTo(0, 100)
		b.Close()
	}, Style{Width: 10, MiterLimit: 4})
	for _, c := range [][2]float64{{105, 105}, {-5, -5}} {
		if !hasPoint(out, c[0], c[1]) {
			t.Errorf("miter tip %v missing", c)
		}
	}
}

func TestDashedStrokeKeepsCurveTangents(t *testing.T) {
	out := strokeOf(t, cornerAfterCurve, Style{Width: 10, MiterLimit: 4, Dash: []float64{1000, 1}})
	if !hasPoint(out, 95, 105) {
		t.Fatalf("miter tip (95,105) missing from dashed stroke")
	}
}

func TestCurveEndTangentSkipsCoincidentControls(t *testing.T) {
	// The last control point sits on the end point: the tangent is the
	// direction from the one before it.
	out := strokeOf(t, func(b *Builder) {
		b.MoveTo(0, 0)
		b.CubicTo(50, 0, 100, 100, 100, 100)
		b.LineTo(200, 100)
	}, Style{Width: 10, MiterLimit: 10})
	d := v2{50, 100}.norm()
	left := v2{100, 100}.add(normal(d).mul(5))
	if !hasPoint(out, left.x, left.y) {
		t.Fatalf("offset point %v missing from %v", left, out.Pts)
	}
}

// A curve whose control points lie within the tolerance of its chord is a
// line drawn as a curve: its caps stand square to the chord, not to the
// leaning control points.
func TestNearlyStraightCurveKeepsChordCaps(t *testing.T) {
	out := strokeOf(t, func(b *Builder) {
		b.MoveTo(20, 160)
		b.CubicTo(20.1, 160, 160, 20, 160.1, 20)
	}, Style{Width: 20, MiterLimit: 4})
	if hasPoint(out, 20, 150) || hasPoint(out, 20, 170) {
		t.Fatalf("cap followed the control point: %v", out.Pts)
	}
}

// Curves that meet smoothly keep joining along their chords, so the offset
// edges of neighbouring chords stay continuous.
func TestSmoothCurveJunctionKeepsChordJoins(t *testing.T) {
	pts := []v2{{0, 0}, {10, 1}, {20, 0}}
	tin := []v2{{}, {1, 0}, {}}
	tout := []v2{{}, {1, 0}, {}}
	d0, d1 := joinDirs(pts, tin, tout, 1)
	if d0 != pts[1].sub(pts[0]).norm() || d1 != pts[2].sub(pts[1]).norm() {
		t.Fatalf("smooth junction used the tangents: %v %v", d0, d1)
	}
}
