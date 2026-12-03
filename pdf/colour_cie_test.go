package pdf

import (
	"fmt"
	"testing"
)

// The expected values come from the formulas of ISO 32000-2 8.6.5.2 to 8.6.5.4
// worked out outside the library: XYZ relative to the space's white, Bradford
// adaptation to D50, the sRGB matrix and curve.

const (
	cieD65  = "[0.9505 1 1.089]"
	cieSRGB = "/Matrix [0.4124 0.2126 0.0193 0.3576 0.7152 0.1192 0.1805 0.0722 0.9505]"
)

// cieFill fills the page with the colour in the space and gives the centre pixel.
func cieFill(t *testing.T, space, colour string) [4]uint8 {
	t.Helper()
	doc := onePage("[0 0 8 8]", fmt.Sprintf("/CS cs %s sc 0 0 8 8 re f", colour), fmt.Sprintf("/ColorSpace << /CS %s >>", space))
	return px(render1(t, doc), 4, 4)
}

func cieNear(a, b [4]uint8, tol int) bool {
	for i := range a {
		if d := int(a[i]) - int(b[i]); d > tol || d < -tol {
			return false
		}
	}
	return true
}

func TestCalGrayIsConvertedThroughXYZ(t *testing.T) {
	// Gamma 1: half the white's luminance is sRGB 188, not 128.
	got := cieFill(t, "[/CalGray << /WhitePoint "+cieD65+" /Gamma 1 >>]", "0.5")
	if !cieNear(got, [4]uint8{188, 188, 188, 255}, 2) {
		t.Errorf("got %v", got)
	}
}

func TestCalRGBIsConvertedThroughXYZ(t *testing.T) {
	space := "[/CalRGB << /WhitePoint " + cieD65 + " /Gamma [1 1 1] " + cieSRGB + " >>]"
	if got := cieFill(t, space, "0.5 0.5 0.5"); !cieNear(got, [4]uint8{188, 188, 188, 255}, 2) {
		t.Errorf("grey: got %v", got)
	}
	if got := cieFill(t, space, "0.2 0.6 0.9"); !cieNear(got, [4]uint8{124, 203, 243, 255}, 2) {
		t.Errorf("colour: got %v", got)
	}
}

func TestLabWhitePointIsAdaptedToD50(t *testing.T) {
	got := cieFill(t, "[/Lab << /WhitePoint "+cieD65+" >>]", "30 40 -70")
	if !cieNear(got, [4]uint8{28, 53, 183, 255}, 2) {
		t.Errorf("D65: got %v", got)
	}
	got = cieFill(t, "[/Lab << /WhitePoint [0.9642 1 0.8249] >>]", "30 40 -70")
	if !cieNear(got, [4]uint8{68, 47, 183, 255}, 2) {
		t.Errorf("D50: got %v", got)
	}
}

func TestLabRangeClampsAB(t *testing.T) {
	space := "[/Lab << /WhitePoint " + cieD65 + " /Range [-50 50 -50 50] >>]"
	want := [4]uint8{238, 102, 58, 255}
	if got := cieFill(t, space, "60 120 120"); !cieNear(got, want, 2) {
		t.Errorf("clamped: got %v, want %v", got, want)
	}
}

// cieImage draws a 1 by 1 image of three samples in the space.
func cieImage(t *testing.T, space string, samples []byte) [4]uint8 {
	t.Helper()
	var db docBuilder
	im := db.stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace %s /BitsPerComponent 8", space), samples)
	db.page("[0 0 8 8]", "8 0 0 8 0 0 cm /Im Do", fmt.Sprintf("/XObject << /Im %d 0 R >>", im), "")
	return px(render1(t, db.bytes()), 4, 4)
}

func TestCIEImageSamples(t *testing.T) {
	// Lab samples map onto L 0..100 and the range: (153, 255, 0) is (60, 50, -50).
	labSpace := "[/Lab << /WhitePoint " + cieD65 + " /Range [-50 50 -50 50] >>]"
	if got := cieImage(t, labSpace, []byte{153, 255, 0}); !cieNear(got, [4]uint8{186, 113, 233, 255}, 2) {
		t.Errorf("Lab: got %v", got)
	}
	calRGB := "[/CalRGB << /WhitePoint " + cieD65 + " /Gamma [1 1 1] " + cieSRGB + " >>]"
	// 0.2, 0.6, 0.9 as 8-bit samples.
	if got := cieImage(t, calRGB, []byte{51, 153, 230}); !cieNear(got, [4]uint8{124, 203, 243, 255}, 2) {
		t.Errorf("CalRGB: got %v", got)
	}
	calGray := "[/CalGray << /WhitePoint " + cieD65 + " /Gamma 1 >>]"
	var db docBuilder
	im := db.stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace "+calGray+" /BitsPerComponent 8", []byte{128})
	db.page("[0 0 8 8]", "8 0 0 8 0 0 cm /Im Do", fmt.Sprintf("/XObject << /Im %d 0 R >>", im), "")
	if got := px(render1(t, db.bytes()), 4, 4); !cieNear(got, [4]uint8{188, 188, 188, 255}, 2) {
		t.Errorf("CalGray: got %v", got)
	}
}

// A file that leaves the parameters out gets the defaults of the standard:
// the neutral D50 white, so a Lab mid-grey is the sRGB grey 119.
func TestLabDefaults(t *testing.T) {
	if got := cieFill(t, "[/Lab << /WhitePoint [0.9642 1 0.8249] >>]", "50 0 0"); !cieNear(got, [4]uint8{119, 119, 119, 255}, 2) {
		t.Errorf("got %v", got)
	}
}
