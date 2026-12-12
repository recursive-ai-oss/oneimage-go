package oneimage

import (
	"bytes"
	"image"
	"image/color"
	"runtime"
	"testing"

	"recursiveai.org/go/oneimage/internal/raster"
)

// Filling small shapes in a loop allocates nothing once the state kept between
// fills has been made: a renderer that fills thousands of glyphs and icons a
// frame must not hand the collector work for each.
func TestFillPathSmallShapesAllocateNothing(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector empties pools and allocates for itself")
	}
	pm := NewPixmap(image.Rect(0, 0, 128, 128), NRGBA8)
	circle, _ := CirclePath(40, 40, 12)
	tri, err := PolygonPath([]Vec2{{10, 10}, {60, 20}, {30, 70}})
	if err != nil {
		t.Fatal(err)
	}
	solid := SolidBrush(color.NRGBA{200, 30, 30, 255})
	grad, _ := LinearGradientBrush(Vec2{0, 0}, Vec2{100, 100}, []Stop{{0, color.NRGBA{255, 0, 0, 255}}, {1, color.NRGBA{0, 0, 255, 255}}})
	mt := Matrix3x2{1.5, 0.2, -0.2, 1.5, 4, 3}
	cases := map[string]func(){
		"solid":         func() { pm.FillPath(solid, circle) },
		"even-odd":      func() { pm.FillPath(solid, tri, WithFillRule(FillEvenOdd)) },
		"transform":     func() { pm.FillPath(solid, circle, WithTransform(mt), WithoutAntialiasing()) },
		"opacity-blend": func() { pm.FillPath(solid, tri, WithDrawOpacity(0.5), WithDrawBlend(BlendMultiply)) },
		"gradient":      func() { pm.FillPath(grad, circle) },
	}
	for name, f := range cases {
		f() // warm the kept state
		if n := testing.AllocsPerRun(50, f); n != 0 {
			t.Errorf("%s: %v allocations per fill, want 0", name, n)
		}
	}
}

// The kept state must not leak one fill into the next: a sequence of shapes of
// different sizes, rules and transforms gives the pixels a state made fresh
// for every fill gives.
func TestFillPathKeptStateEqualsFreshState(t *testing.T) {
	big, _ := CirclePath(100, 100, 90)
	small, _ := CirclePath(30, 30, 7)
	star, _ := PolygonPath([]Vec2{{100, 10}, {130, 190}, {20, 70}, {180, 70}, {70, 190}})
	type step struct {
		path Path
		opts []DrawOption
	}
	steps := []step{
		{small, nil}, {big, nil}, {small, nil}, {star, []DrawOption{WithFillRule(FillEvenOdd)}},
		{small, []DrawOption{WithTransform(Matrix3x2{1, 0, 0, 1, 50, 60})}},
		{star, nil}, {big, []DrawOption{WithoutAntialiasing()}}, {small, nil},
	}
	brush := SolidBrush(color.NRGBA{20, 120, 60, 180})
	kept := NewPixmap(image.Rect(0, 0, 200, 200), NRGBA8)
	fresh := NewPixmap(image.Rect(0, 0, 200, 200), NRGBA8)
	for i, s := range steps {
		if err := kept.FillPath(brush, s.path, s.opts...); err != nil {
			t.Fatal(err)
		}
		o, err := newDrawOpts(s.opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := fresh.fillPath(brush, s.path.g, &o, raster.Rule(o.rule)); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(kept.Pix8, fresh.Pix8) {
			t.Fatalf("step %d: pixels differ from a fresh fill", i)
		}
	}
}

// A shape big enough to be painted by several goroutines allocates nothing
// either, once the workers and the state kept between fills exist.
func TestFillPathLargeShapesAllocateNothing(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector empties pools and allocates for itself")
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	pm := NewPixmap(image.Rect(0, 0, 1024, 1024), NRGBA8)
	circle, _ := CirclePath(512, 512, 400)
	solid := SolidBrush(color.NRGBA{200, 30, 30, 200})
	f := func() { pm.FillPath(solid, circle) }
	f()
	if n := testing.AllocsPerRun(20, f); n != 0 {
		t.Errorf("%v allocations per large fill, want 0", n)
	}
}
