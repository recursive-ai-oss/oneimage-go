package oneimage

import (
	"errors"
	"math"
	"testing"
)

func FuzzParsePath(f *testing.F) {
	for _, s := range []string{"", "M0 0", "M10 10 H30 V20 Z", "M0 0 C1 1 2 2 3 3 S5 5 6 6 Q1 1 2 2 T4 4",
		"M0 0 A5 5 0 1 1 10 0", "m1-2.5e1.5-3z", "M 1e999 0 L 0 0", "M0 0 L1", "M0,0L1,1,2,2"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		p, err := ParsePath(s)
		if err != nil {
			var fe *FormatError
			var le *LimitError
			if !errors.As(err, &fe) && !errors.As(err, &le) {
				t.Fatalf("error of an unexpected kind: %v", err)
			}
			return
		}
		// What we write we can read back to the same path.
		again, err := ParsePath(p.SVG())
		if err != nil {
			t.Fatalf("own output %q does not parse: %v", p.SVG(), err)
		}
		if again.SVG() != p.SVG() {
			t.Fatalf("round trip changed %q into %q", p.SVG(), again.SVG())
		}
		if _, err := p.Flatten(0.5); err != nil && !errors.Is(err, ErrLimit) {
			t.Fatalf("flatten: %v", err)
		}
	})
}

// Results sit on a 1/256 pixel grid, so areas agree to a few hundredths.

// fuzzPolygon turns bytes into a polygon on a coarse grid (so edges meet and
// overlap often).
func fuzzPolygon(data []byte) (Path, bool) {
	var pts []Vec2
	for i := 0; i+1 < len(data) && len(pts) < 24; i += 2 {
		pts = append(pts, Vec2{float64(data[i]%32) * 0.75, float64(data[i+1]%32) * 0.75})
	}
	if len(pts) < 3 {
		return Path{}, false
	}
	p, err := PolygonPath(pts)
	return p, err == nil
}

func fuzzArea(p Path) float64 {
	lines, err := p.Flatten(DefaultFlatnessTolerance)
	if err != nil {
		return 0
	}
	sum := 0.0
	for _, l := range lines {
		for i := range l.Points {
			a, b := l.Points[i], l.Points[(i+1)%len(l.Points)]
			sum += a.X*b.Y - b.X*a.Y
		}
	}
	return math.Abs(sum) / 2
}

func FuzzBoolean(f *testing.F) {
	f.Add([]byte{0, 0, 20, 0, 20, 20, 0, 20}, []byte{10, 10, 30, 10, 30, 30, 10, 30})
	f.Add([]byte{0, 0, 31, 0, 0, 31, 31, 31}, []byte{0, 16, 31, 16, 16, 0})
	f.Add([]byte{1, 1, 5, 9, 9, 1, 1, 7, 9, 7}, []byte{1, 1, 5, 9, 9, 1})
	f.Fuzz(func(t *testing.T, da, db []byte) {
		a, ok := fuzzPolygon(da)
		b, ok2 := fuzzPolygon(db)
		if !ok || !ok2 {
			return
		}
		for _, rule := range []FillRule{FillNonZero, FillEvenOdd} {
			ra, err := a.Resolve(rule)
			if err != nil {
				t.Fatal(err)
			}
			rb, err := b.Resolve(rule)
			if err != nil {
				t.Fatal(err)
			}
			res := map[BooleanOp]Path{}
			for _, op := range []BooleanOp{BoolUnion, BoolIntersection, BoolDifference, BoolXor} {
				r, err := a.Boolean(op, b, WithRule(rule), WithClipRule(rule))
				if err != nil {
					t.Fatalf("%v: %v", op, err)
				}
				r2, _ := a.Boolean(op, b, WithRule(rule), WithClipRule(rule))
				if r.SVG() != r2.SVG() {
					t.Fatalf("%v is not deterministic", op)
				}
				res[op] = r
			}
			// inclusion-exclusion on the resolved areas
			aa, ab := fuzzArea(ra), fuzzArea(rb)
			u, in := fuzzArea(res[BoolUnion]), fuzzArea(res[BoolIntersection])
			if math.Abs(u+in-aa-ab) > 0.3 {
				t.Fatalf("union %.4f + intersection %.4f != %.4f + %.4f", u, in, aa, ab)
			}
			if d := fuzzArea(res[BoolDifference]); math.Abs(d-(aa-in)) > 0.3 {
				t.Fatalf("difference %.4f != %.4f - %.4f", d, aa, in)
			}
			if x := fuzzArea(res[BoolXor]); math.Abs(x-(u-in)) > 0.3 {
				t.Fatalf("xor %.4f != %.4f - %.4f", x, u, in)
			}
		}
	})
}
