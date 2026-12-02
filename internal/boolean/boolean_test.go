package boolean

import (
	"math"
	"math/rand"
	"testing"

	"recursiveai.org/go/oneimage/internal/geom"
)

func flatPoly(pts ...[2]float64) *geom.Flat {
	fl := &geom.Flat{}
	for _, p := range pts {
		fl.Pts = append(fl.Pts, p[0], p[1])
	}
	fl.Figs = []geom.Fig{{Start: 0, End: len(pts), Closed: true}}
	return fl
}

func addFig(fl *geom.Flat, pts ...[2]float64) {
	s := len(fl.Pts) / 2
	for _, p := range pts {
		fl.Pts = append(fl.Pts, p[0], p[1])
	}
	fl.Figs = append(fl.Figs, geom.Fig{Start: s, End: s + len(pts), Closed: true})
}

func winding(fl *geom.Flat, x, y float64) int {
	w := 0
	for _, f := range fl.Figs {
		p := fl.Points(f)
		n := len(p) / 2
		for i := 0; i < n; i++ {
			x0, y0 := p[2*i], p[2*i+1]
			x1, y1 := p[2*((i+1)%n)], p[2*((i+1)%n)+1]
			if (y0 <= y) != (y1 <= y) {
				t := (y - y0) / (y1 - y0)
				if x0+t*(x1-x0) > x {
					if y1 > y0 {
						w++
					} else {
						w--
					}
				}
			}
		}
	}
	return w
}

func distEdge(fl *geom.Flat, x, y float64) float64 {
	best := math.Inf(1)
	for _, f := range fl.Figs {
		p := fl.Points(f)
		n := len(p) / 2
		for i := 0; i < n; i++ {
			x0, y0 := p[2*i], p[2*i+1]
			x1, y1 := p[2*((i+1)%n)], p[2*((i+1)%n)+1]
			dx, dy := x1-x0, y1-y0
			l := dx*dx + dy*dy
			t := 0.0
			if l > 0 {
				t = math.Max(0, math.Min(1, ((x-x0)*dx+(y-y0)*dy)/l))
			}
			best = math.Min(best, math.Hypot(x-(x0+t*dx), y-(y0+t*dy)))
		}
	}
	return best
}

func in(w int, r Rule) bool {
	if r == EvenOdd {
		return w&1 != 0
	}
	return w != 0
}

func want(op Op, a *geom.Flat, ra Rule, b *geom.Flat, rb Rule, x, y float64) bool {
	ia := in(winding(a, x, y), ra)
	ib := false
	if b != nil {
		ib = in(winding(b, x, y), rb)
	}
	switch op {
	case Union:
		return ia || ib
	case Intersect:
		return ia && ib
	case Subtract:
		return ia && !ib
	}
	return ia != ib
}

func checkOp(t *testing.T, name string, op Op, a *geom.Flat, ra Rule, b *geom.Flat, rb Rule, size float64) {
	t.Helper()
	res, err := Do(op, a, ra, b, rb)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	bad := 0
	for y := 0.013; y < size; y += size / 97 {
		for x := 0.007; x < size; x += size / 89 {
			d := distEdge(a, x, y)
			if b != nil {
				d = math.Min(d, distEdge(b, x, y))
			}
			if d < 0.02 {
				continue
			}
			got := winding(&res, x, y)&1 != 0
			gotNZ := winding(&res, x, y) != 0
			if got != gotNZ {
				t.Errorf("%s: result region differs between rules at %v,%v (w=%d)", name, x, y, winding(&res, x, y))
				return
			}
			if got != want(op, a, ra, b, rb, x, y) {
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d sample points on the wrong side", name, bad)
	}
}

func randPoly(r *rand.Rand, n int, size float64, grid bool) *geom.Flat {
	var pts [][2]float64
	for i := 0; i < n; i++ {
		x, y := r.Float64()*size, r.Float64()*size
		if grid {
			x, y = math.Round(x), math.Round(y)
		}
		pts = append(pts, [2]float64{x, y})
	}
	return flatPoly(pts...)
}

func TestRandomPolygons(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	ops := []Op{Union, Intersect, Subtract, Xor}
	for i := 0; i < 300; i++ {
		grid := i%2 == 0
		a := randPoly(r, 3+r.Intn(8), 20, grid)
		b := randPoly(r, 3+r.Intn(8), 20, grid)
		ra, rb := Rule(r.Intn(2)), Rule(r.Intn(2))
		for _, op := range ops {
			checkOp(t, "random", op, a, ra, b, rb, 20)
		}
	}
}

func TestSquares(t *testing.T) {
	a := flatPoly([2]float64{4, 4}, [2]float64{18, 4}, [2]float64{18, 18}, [2]float64{4, 18})
	b := flatPoly([2]float64{11, 9}, [2]float64{25, 9}, [2]float64{25, 23}, [2]float64{11, 23})
	res, err := Do(Intersect, a, NonZero, b, NonZero)
	if err != nil || len(res.Figs) != 1 || len(res.Pts) != 8 {
		t.Fatalf("intersection: %v %+v", err, res)
	}
	u, _ := Do(Union, a, NonZero, b, NonZero)
	if len(u.Figs) != 1 || len(u.Pts)/2 != 8 {
		t.Fatalf("union has %d figures, %d points", len(u.Figs), len(u.Pts)/2)
	}
	// shared edge: two rectangles that only touch
	c := flatPoly([2]float64{0, 0}, [2]float64{5, 0}, [2]float64{5, 5}, [2]float64{0, 5})
	d := flatPoly([2]float64{5, 0}, [2]float64{10, 0}, [2]float64{10, 5}, [2]float64{5, 5})
	m, _ := Do(Union, c, NonZero, d, NonZero)
	if len(m.Figs) != 1 || len(m.Pts)/2 != 4 {
		t.Fatalf("touching rectangles merge into %d figures / %d points", len(m.Figs), len(m.Pts)/2)
	}
	e, _ := Do(Intersect, c, NonZero, d, NonZero)
	if len(e.Figs) != 0 {
		t.Fatalf("touching rectangles intersect in %d figures", len(e.Figs))
	}
}

func TestPinch(t *testing.T) {
	// two squares touching at one corner stay two figures
	c := flatPoly([2]float64{0, 0}, [2]float64{5, 0}, [2]float64{5, 5}, [2]float64{0, 5})
	d := flatPoly([2]float64{5, 5}, [2]float64{10, 5}, [2]float64{10, 10}, [2]float64{5, 10})
	m, err := Do(Union, c, NonZero, d, NonZero)
	if err != nil || len(m.Figs) != 2 {
		t.Fatalf("pinched squares: %v, %d figures", err, len(m.Figs))
	}
}

func TestResolveBowTie(t *testing.T) {
	a := flatPoly([2]float64{0, 0}, [2]float64{10, 10}, [2]float64{10, 0}, [2]float64{0, 10})
	res, err := Resolve(a, EvenOdd)
	if err != nil || len(res.Figs) != 2 {
		t.Fatalf("bow tie: %v, %d figures", err, len(res.Figs))
	}
}

func TestHoles(t *testing.T) {
	a := flatPoly([2]float64{0, 0}, [2]float64{20, 0}, [2]float64{20, 20}, [2]float64{0, 20})
	addFig(a, [2]float64{5, 5}, [2]float64{5, 15}, [2]float64{15, 15}, [2]float64{15, 5}) // opposite winding: a hole
	b := flatPoly([2]float64{10, -5}, [2]float64{12, -5}, [2]float64{12, 25}, [2]float64{10, 25})
	for _, op := range []Op{Union, Intersect, Subtract, Xor} {
		checkOp(t, "holes", op, a, NonZero, b, NonZero, 25)
	}
}

func TestLimits(t *testing.T) {
	a := flatPoly([2]float64{0, 0}, [2]float64{1e9, 0}, [2]float64{1e9, 5})
	if _, err := Do(Union, a, NonZero, nil, NonZero); err == nil {
		t.Fatal("a coordinate beyond the grid range must be refused")
	}
}

func BenchmarkUnion200Circles(b *testing.B) {
	r := rand.New(rand.NewSource(3))
	var flats []*geom.Flat
	for i := 0; i < 200; i++ {
		cx, cy := r.Float64()*1800+100, r.Float64()*1800+100
		var pts [][2]float64
		for k := 0; k < 48; k++ {
			a := float64(k) * 2 * math.Pi / 48
			pts = append(pts, [2]float64{cx + 60*math.Cos(a), cy + 60*math.Sin(a)})
		}
		flats = append(flats, flatPoly(pts...))
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := UnionAll(flats, nil); err != nil {
			b.Fatal(err)
		}
	}
}
