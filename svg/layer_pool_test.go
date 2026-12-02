package svg

import (
	"image"
	"testing"
)

// A buffer given back is zero again, and the next layer reuses it.
func TestLayerPoolGivesBackZeroedBuffers(t *testing.T) {
	r := &renderer{}
	a := r.getLayer(image.Rect(0, 0, 40, 30))
	row := a.span(7, 5, 20)
	for i := range row {
		row[i] = 1
	}
	row = a.span(25, 0, 40)
	for i := range row {
		row[i] = 0.5
	}
	first := &a.pix[0]
	r.putLayer(a)
	b := r.getLayer(image.Rect(10, 10, 50, 40))
	if &b.pix[0] != first {
		t.Errorf("the buffer was not reused")
	}
	for i, v := range b.pix {
		if v != 0 {
			t.Fatalf("sample %d of a reused layer is %v", i, v)
		}
	}
	if !b.dirty.Empty() {
		t.Errorf("a fresh layer starts with dirty bounds %v", b.dirty)
	}
}

// Compositing only reads where the source was drawn, with the same result as
// reading all of it.
func TestCompositeLayerStaysInsideDirtyBounds(t *testing.T) {
	r := &renderer{}
	dst := newLayer(image.Rect(0, 0, 16, 16))
	for i := range dst.pix {
		dst.pix[i] = 0.25
	}
	want := newLayer(dst.r)
	copy(want.pix, dst.pix)
	src := r.getLayer(dst.r)
	whole := newLayer(dst.r)
	for y := 4; y < 9; y++ {
		for _, l := range []*layer{src, whole} {
			s := l.span(y, 3, 12)
			for i := range s {
				s[i] = 0.5
			}
		}
	}
	compositeLayerComp(dst, src, 0.8, 1, 0)
	compositeLayerComp(want, whole, 0.8, 1, 0)
	for i := range dst.pix {
		if dst.pix[i] != want.pix[i] {
			t.Fatalf("sample %d differs: %v and %v", i, dst.pix[i], want.pix[i])
		}
	}
}
