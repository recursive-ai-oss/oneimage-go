package oneimage

import (
	"image"
	"image/color"
	"testing"
)

// A dashed line twelve million pixels long is drawn where it crosses the pixmap:
// dashes outside it are not generated, so the dash limit does not apply to
// them.
func TestStrokeLongDashedLine(t *testing.T) {
	var pb PathBuilder
	pb.MoveTo(-6e6, 4).LineTo(6e6, 4)
	path, err := pb.Path()
	if err != nil {
		t.Fatal(err)
	}
	pen := SolidPen(color.NRGBA{255, 0, 0, 255}, 2)
	pen.dash = []float64{3, 3}
	p := NewPixmap(image.Rect(0, 0, 24, 8), NRGBA8)
	if err := p.StrokePath(pen, path); err != nil {
		t.Fatal(err)
	}
	// The pattern starts at x=-6e6, a multiple of 6: dashes cover [0,3), [6,9) ...
	for x := 0; x < 24; x++ {
		want := x%6 < 3
		got := p.At(x, 4).(color.NRGBA).A == 255
		if got != want {
			t.Fatalf("pixel %d: covered=%v, want %v", x, got, want)
		}
	}
}
