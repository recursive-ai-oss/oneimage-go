package layers

import (
	"image"
	"image/color"
	"math"
	"testing"

	"recursiveai.org/go/oneimage"
)

func TestDocumentAllWalksInTreeOrder(t *testing.T) {
	d, err := NewDocument(4, 4, DocumentOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := d.NewSolidFillLayer("a", color.NRGBA{A: 255})
	g := d.NewGroup("g", true)
	b, _ := d.NewSolidFillLayer("b", color.NRGBA{A: 255})
	c, _ := d.NewSolidFillLayer("c", color.NRGBA{A: 255})
	d.Root().Add(a)
	d.Root().Add(g)
	g.Add(b)
	d.Root().Add(c)
	var names []string
	var depths []int
	for l, depth := range d.All() {
		names = append(names, l.Name())
		depths = append(depths, depth)
	}
	if got := join(names); got != "a g b c" {
		t.Errorf("order %q", got)
	}
	if depths[2] != 2 || depths[0] != 1 {
		t.Errorf("depths %v", depths)
	}
	n := 0
	for range d.All() {
		n++
		break
	}
	if n != 1 {
		t.Error("break did not stop the iterator")
	}
	if l, ok := d.FindLayer("b"); !ok || l.Name() != "b" {
		t.Error("FindLayer")
	}
	if f := d.PixelFormat(); !f.Valid() {
		t.Errorf("PixelFormat %v", f)
	}
}

func join(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += " "
		}
		out += v
	}
	return out
}

func TestSettersClampInsteadOfFailing(t *testing.T) {
	d, _ := NewDocument(4, 4, DocumentOptions{})
	l, _ := d.NewSolidFillLayer("l", color.NRGBA{A: 255})
	l.SetFillOpacity(7)
	if l.FillOpacity() != 1 {
		t.Errorf("fill opacity %v", l.FillOpacity())
	}
	l.SetFillOpacity(math.NaN())
	l.SetFillOpacity(-1)
	if l.FillOpacity() != 0 {
		t.Errorf("fill opacity %v", l.FillOpacity())
	}
	m, err := NewLayerMask(image.Rect(0, 0, 2, 2), true)
	if err != nil {
		t.Fatal(err)
	}
	m.SetDensity(2)
	m.SetFeather(5000)
	if m.Density() != 1 || m.Feather() != 1000 {
		t.Errorf("density %v feather %v", m.Density(), m.Feather())
	}
	m.SetDensity(math.NaN())
	m.SetFeather(-4)
	if m.Density() != 1 || m.Feather() != 0 {
		t.Errorf("density %v feather %v", m.Density(), m.Feather())
	}
	_ = oneimage.BlendNormal
}
