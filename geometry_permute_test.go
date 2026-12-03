package oneimage

import (
	"image"
	"testing"
)

// Every Exif orientation, on sizes that are odd, thinner than a block and
// wider than one, must move each 4-byte pixel to where the orientation says.
func TestPermuteMovesEveryPixel(t *testing.T) {
	for _, sz := range [][2]int{{1, 1}, {2, 3}, {5, 7}, {17, 33}, {64, 65}, {131, 70}} {
		w, h := sz[0], sz[1]
		p := NewPixmap(image.Rect(0, 0, w, h), NRGBA8)
		for i := range p.Pix8 {
			p.Pix8[i] = uint8(i*31 + i>>8)
		}
		for o := 1; o <= 8; o++ {
			q := geomPermute(p, o)
			ow, oh := q.Rect.Dx(), q.Rect.Dy()
			ew, eh := w, h
			if o >= 5 {
				ew, eh = h, w
			}
			if ow != ew || oh != eh {
				t.Fatalf("%dx%d orientation %d: size %dx%d", w, h, o, ow, oh)
			}
			for y := 0; y < oh; y++ {
				for x := 0; x < ow; x++ {
					// Source pixel of output (x, y) by the Exif definitions.
					var sx, sy int
					switch o {
					case 1:
						sx, sy = x, y
					case 2:
						sx, sy = w-1-x, y
					case 3:
						sx, sy = w-1-x, h-1-y
					case 4:
						sx, sy = x, h-1-y
					case 5:
						sx, sy = y, x
					case 6:
						sx, sy = y, h-1-x
					case 7:
						sx, sy = w-1-y, h-1-x
					case 8:
						sx, sy = w-1-y, x
					}
					for c := 0; c < 4; c++ {
						if got, want := q.Pix8[y*q.Stride+x*4+c], p.Pix8[sy*p.Stride+sx*4+c]; got != want {
							t.Fatalf("%dx%d orientation %d: output (%d,%d) channel %d is %d, want %d", w, h, o, x, y, c, got, want)
						}
					}
				}
			}
		}
	}
}
