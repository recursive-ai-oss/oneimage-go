package icc

import (
	"math"
	"testing"
)

func TestCurveInverse(t *testing.T) {
	curves := map[string]*Curve{
		"srgb":  ParaCurve(SRGBCurve.Type, SRGBCurve.Params...),
		"gamma": GammaCurve(2.2),
		"type4": ParaCurve(4, 2.4, 0.94786, 0.05214, 0.07739, 0.05, -0.01, -0.00993),
		"table": TableCurve([]float64{0, 0.1, 0.4, 0.9, 1}),
	}
	for name, c := range curves {
		tab := NewInvTable(c)
		for i := 0; i <= 1000; i++ {
			y := float64(i) / 1000
			x := c.Inverse(y)
			if lo, hi := c.Eval(0), c.Eval(1); y > lo+1e-9 && y < hi && math.Abs(c.Eval(x)-y) > 1e-9 {
				t.Fatalf("%s: Eval(Inverse(%g)) = %g", name, y, c.Eval(x))
			}
			if d := math.Abs(tab.Eval(y) - x); d > 5e-4 {
				t.Fatalf("%s: table inverse off by %g at %g", name, d, y)
			}
		}
	}
}

func TestParseRefusesDamage(t *testing.T) {
	good := BuiltinBytes("srgb")
	if _, err := Parse(good, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(good); i += 7 {
		bad := append([]byte(nil), good...)
		bad[i] ^= 0xff
		Parse(bad, 0) // must not panic
	}
	for n := 0; n < len(good); n += 5 {
		if _, err := Parse(good[:n], 0); err == nil {
			t.Fatalf("%d bytes of %d parsed", n, len(good))
		}
	}
}

func TestBuiltinRoundTrip(t *testing.T) {
	s, p := Builtin("srgb"), Builtin("display-p3")
	to, _ := NewTransform(s, p, RelativeColorimetric, true)
	from, _ := NewTransform(p, s, RelativeColorimetric, true)
	for _, c := range [][3]float64{{0.2, 0.5, 0.9}, {0.1, 0.1, 0.1}, {0.9, 0.8, 0.1}} {
		in := [4]float64{c[0], c[1], c[2]}
		var mid, out [4]float64
		to.Eval(&in, &mid, true)
		from.Eval(&mid, &out, true)
		for i := 0; i < 3; i++ {
			if math.Abs(out[i]-c[i]) > 1e-9 {
				t.Fatalf("%v -> %v -> %v", c, mid, out)
			}
		}
	}
}
