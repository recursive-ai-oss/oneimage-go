package oneimage

import (
	"image"
	"image/color"
	"testing"
)

// A stroke whose outline reaches a billion pixels beyond the pixmap is still
// drawn where it crosses it, and the exact union of its overlaps works on
// edges cut to the pixmap, not on the far ones.
func TestStrokeFarOutlineDrawsCrossing(t *testing.T) {
	var pb PathBuilder
	pb.MoveTo(-2e9, 3).LineTo(2e9, 3)
	path, err := pb.Path()
	if err != nil {
		t.Fatal(err)
	}
	p := NewPixmap(image.Rect(0, 0, 8, 8), NRGBA8)
	if err := p.StrokePath(SolidPen(color.NRGBA{255, 0, 0, 255}, 2), path); err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 8; y++ {
		want := y == 2 || y == 3
		for x := 0; x < 8; x++ {
			got := p.At(x, y).(color.NRGBA).A == 255
			if got != want {
				t.Fatalf("pixel (%d,%d) covered=%v, want %v", x, y, got, want)
			}
		}
	}
}
