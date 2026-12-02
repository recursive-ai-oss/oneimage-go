package oneimage

import (
	"math"
	"testing"
)

func vecNear(a, b Vec2) bool { return math.Abs(a.X-b.X) < 1e-9 && math.Abs(a.Y-b.Y) < 1e-9 }

func TestMatrix3x2Chaining(t *testing.T) {
	// Steps read in order: scale, then translate.
	m := IdentityMatrix.Scale(2, 3).Translate(5, 7)
	if got := m.Apply(Vec2{1, 1}); !vecNear(got, Vec2{7, 10}) {
		t.Fatalf("scale then translate: %v", got)
	}
	// A clockwise quarter turn on a y-down screen sends (1,0) to (0,1).
	if got := RotationMatrix(90).Apply(Vec2{1, 0}); !vecNear(got, Vec2{0, 1}) {
		t.Fatalf("rotation: %v", got)
	}
	// Around keeps the fixed point.
	r := RotationMatrix(33).Around(10, 20)
	if got := r.Apply(Vec2{10, 20}); !vecNear(got, Vec2{10, 20}) {
		t.Fatalf("around: %v", got)
	}
	s := ScaleMatrix(4, 4).Around(3, 3)
	if got := s.Apply(Vec2{3, 3}); !vecNear(got, Vec2{3, 3}) {
		t.Fatalf("scale around: %v", got)
	}
	inv, ok := m.Invert()
	if !ok || !vecNear(inv.Apply(m.Apply(Vec2{4, 9})), Vec2{4, 9}) {
		t.Fatalf("invert: %v %v", inv, ok)
	}
}

func TestMatrixAffineRoundTrip(t *testing.T) {
	m := Matrix3x2{1.5, 0.25, -0.5, 2, 7, -3}
	back, ok := m.Matrix().Affine()
	if !ok || back != m {
		t.Fatalf("round trip: %v %v", back, ok)
	}
	// The 3x3 form agrees with the 3x2 form on a point.
	x, y, _ := m.Matrix().Point(2, 5)
	if want := m.Apply(Vec2{2, 5}); !vecNear(Vec2{x, y}, want) {
		t.Fatalf("3x3 point %v,%v want %v", x, y, want)
	}
	if _, ok := (Matrix{1, 0, 0, 0, 1, 0, 0.1, 0, 1}).Affine(); ok {
		t.Fatal("a projective matrix reported as affine")
	}
}
