package boolean

import (
	"math"
	"slices"
	"testing"

	"recursiveai.org/go/oneimage/internal/geom"
)

func qflat(contours ...[]float64) *geom.Flat {
	var fl geom.Flat
	for _, c := range contours {
		start := len(fl.Pts) / 2
		fl.Pts = append(fl.Pts, c...)
		fl.Figs = append(fl.Figs, geom.Fig{Start: start, End: len(fl.Pts) / 2, Closed: true})
	}
	return &fl
}

func qsquare(x, y, s float64, ccw bool) []float64 {
	c := []float64{x, y, x + s, y, x + s, y + s, x, y + s}
	if !ccw {
		c = []float64{x, y, x, y + s, x + s, y + s, x + s, y}
	}
	return c
}

func qareas(fl geom.Flat) []float64 {
	var out []float64
	for _, f := range fl.Figs {
		p := fl.Points(f)
		a := 0.0
		for i := 0; i+1 < len(p); i += 2 {
			j := (i + 2) % len(p)
			a += p[i]*p[j+1] - p[j]*p[i+1]
		}
		out = append(out, math.Round(a*1000)/1000)
	}
	slices.Sort(out)
	return out
}

// Whenever the quick path answers, it gives the same polygons as the sweep: the
// same signed areas, so the same region, wound the same way.
func TestResolveQuickAgreesWithResolve(t *testing.T) {
	seed := uint64(99)
	rnd := func(n int) float64 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return float64(int(seed>>33) % n)
	}
	answered := 0
	for n := 0; n < 600; n++ {
		var cs [][]float64
		for k := 0; k < 1+n%4; k++ {
			s := 4 + rnd(40)
			cs = append(cs, qsquare(rnd(60), rnd(60), s, rnd(2) == 0))
			if rnd(3) == 0 { // a ring: another square inside, either way round
				in := 1 + rnd(int(s)/2)
				cs = append(cs, qsquare(cs[len(cs)-1][0]+in, cs[len(cs)-1][1]+in, s-2*in, rnd(2) == 0))
			}
		}
		fl := qflat(cs...)
		quick, ok := ResolveQuick(fl)
		if !ok {
			continue
		}
		answered++
		slow, err := Resolve(fl, NonZero)
		if err != nil {
			t.Fatal(err)
		}
		a, b := qareas(quick), qareas(slow)
		if !slices.Equal(a, b) {
			t.Fatalf("case %d: quick %v, resolve %v (input %v)", n, a, b, cs)
		}
	}
	if answered < 100 {
		t.Fatalf("the quick path answered only %d of 600 cases", answered)
	}
}

func TestResolveQuickDeclinesTouching(t *testing.T) {
	for name, fl := range map[string]*geom.Flat{
		"overlap":     qflat(qsquare(0, 0, 10, true), qsquare(5, 5, 10, true)),
		"touch":       qflat(qsquare(0, 0, 10, true), qsquare(10, 0, 10, true)),
		"bowtie":      qflat([]float64{0, 0, 10, 10, 10, 0, 0, 10}),
		"spike":       qflat([]float64{0, 0, 10, 0, 10, 10, 5, 10, 5, 20, 5, 10, 0, 10}),
		"degenerate":  qflat([]float64{0, 0, 5, 5, 10, 10}),
		"crossedRing": qflat(qsquare(0, 0, 10, true), qsquare(-5, 3, 30, false)[:8]),
	} {
		if name == "crossedRing" {
			// a square that crosses the first one's edges
			fl = qflat(qsquare(0, 0, 10, true), qsquare(5, -5, 4, true), qsquare(8, 8, 6, true))
		}
		if _, ok := ResolveQuick(fl); ok {
			t.Errorf("%s: the quick path answered for contours that meet", name)
		}
	}
}
