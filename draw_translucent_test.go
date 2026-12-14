package oneimage

import (
	"image"
	"image/color"
	"testing"
)

// Translucent colours stacked over an opaque page round to bytes at every
// layer, as premultiplied 8-bit compositing does: half-transparent yellow
// under half-transparent purple, orange, blue or fuchsia gives the bytes
// that browsers paint for overlapping box shadows.
func TestTranslucentLayersRoundPerLayer(t *testing.T) {
	cases := []struct {
		top  color.NRGBA
		want [4]uint8
	}{
		{color.NRGBA{128, 0, 128, 128}, [4]uint8{0xBF, 0x7F, 0x7F, 255}},
		{color.NRGBA{0, 0, 255, 128}, [4]uint8{0x7F, 0x7F, 0xBF, 255}},
		{color.NRGBA{255, 0, 255, 128}, [4]uint8{0xFF, 0x7F, 0xBF, 255}},
		{color.NRGBA{255, 165, 0, 128}, [4]uint8{0xFF, 0xD2, 0x3F, 255}},
	}
	for _, tc := range cases {
		pm := NewPixmap(image.Rect(0, 0, 4, 4), NRGBA8)
		p, err := RectPath(0, 0, 4, 4)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []color.NRGBA{{255, 255, 255, 255}, {255, 255, 0, 128}, tc.top} {
			if err := pm.FillPath(SolidBrush(c), p); err != nil {
				t.Fatal(err)
			}
		}
		var got [4]uint8
		copy(got[:], pm.Pix8[:4])
		if got != tc.want {
			t.Errorf("%v over yellow over white: got %v, want %v", tc.top, got, tc.want)
		}
	}
}
