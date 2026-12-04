package svg

import (
	"testing"
)

func parityRender(t *testing.T, doc string, w, h int) (alpha func(x, y int) uint8) {
	t.Helper()
	pm, err := Render([]byte(doc), w, h)
	if err != nil {
		t.Fatal(err)
	}
	return func(x, y int) uint8 { return pm.Pix8[y*pm.Stride+x*4+3] }
}

// A subregion given as fractions under primitiveUnits=objectBoundingBox on a
// primitive other than feFlood, feOffset and feImage scales the filter
// region: width 0.5 on the region 4..196 ends at 98, not at 4 + 0.5 * 160.
func TestFilterSubregionFractionScalesRegion(t *testing.T) {
	a := parityRender(t, `<svg viewBox="0 0 200 200" xmlns="http://www.w3.org/2000/svg">
<filter id="f" primitiveUnits="objectBoundingBox"><feGaussianBlur stdDeviation="0.01" width="0.5" height="0.5"/></filter>
<rect x="20" y="20" width="160" height="160" fill="green" filter="url(#f)"/></svg>`, 200, 200)
	if a(90, 50) < 250 {
		t.Errorf("x=90 is inside the subregion and the box: alpha %d", a(90, 50))
	}
	if a(95, 50) < 250 {
		t.Errorf("x=95 is inside the subregion (4..98): alpha %d", a(95, 50))
	}
	if a(102, 50) != 0 {
		t.Errorf("x=102 is past the subregion: alpha %d", a(102, 50))
	}
	if a(50, 102) != 0 {
		t.Errorf("y=102 is past the subregion: alpha %d", a(50, 102))
	}
}

// A pattern tile repeats with its size rounded up to whole pixels as the
// period: a 19.2 unit tile at one pixel per unit repeats every 20 pixels.
func TestPatternPeriodIsWholePixels(t *testing.T) {
	a := parityRender(t, `<svg viewBox="0 0 200 40" xmlns="http://www.w3.org/2000/svg">
<pattern id="p" patternUnits="userSpaceOnUse" width="19.2" height="19.2"><rect width="8" height="8" fill="black"/></pattern>
<rect width="200" height="40" fill="url(#p)"/></svg>`, 200, 40)
	for y := 0; y < 8; y++ {
		for x := 0; x < 100; x++ {
			if a(x, y) != a(x+60, y) {
				t.Fatalf("pixel (%d,%d) is %d but three periods on it is %d", x, y, a(x, y), a(x+60, y))
			}
		}
	}
}

const (
	arabic = "\u0627\u0644\u0628"
	hebrew = "\u05d0\u05d1\u05d2"
)

func inkWidth(t *testing.T, doc string) int {
	t.Helper()
	x0, _, x1, _, n := inkBox(textRender(t, doc), anyInk)
	if n == 0 {
		t.Fatal("nothing was drawn")
	}
	return x1 - x0
}

// Letters of a cursive script take no letter-spacing (CSS Text 3, 4.2).
func TestTextLetterSpacingSkipsCursiveLetters(t *testing.T) {
	plain := inkWidth(t, textDoc(`<text x="5" y="30">`+arabic+`</text>`))
	spaced := inkWidth(t, textDoc(`<text x="5" y="30" letter-spacing="4">`+arabic+`</text>`))
	if plain != spaced {
		t.Errorf("letter-spacing moved Arabic letters apart: ink %d px, spaced %d px", plain, spaced)
	}
	latin := inkWidth(t, textDoc(`<text x="5" y="30" letter-spacing="4">abc</text>`))
	if latin <= inkWidth(t, textDoc(`<text x="5" y="30">abc</text>`)) {
		t.Error("letter-spacing no longer applies to Latin letters")
	}
}

// dx moves a character and every later one in logical order, also in a
// right-to-left run, where the later characters lie to the left.
func TestTextDxIsCumulativeInLogicalOrder(t *testing.T) {
	plain := inkWidth(t, textDoc(`<text x="5" y="30">`+hebrew+`</text>`))
	moved := inkWidth(t, textDoc(`<text x="5" y="30" dx="0 10 0">`+hebrew+`</text>`))
	if d := moved - (plain - 10); d < -1 || d > 1 {
		t.Errorf("dx on the second letter of a right-to-left word: ink %d px, want %d", moved, plain-10)
	}
}

// lengthAdjust=spacingAndGlyphs in a column stretches the glyphs along it:
// one letter fills the textLength down the column and keeps its width.
func TestTextLengthAdjustStretchesColumnGlyphs(t *testing.T) {
	doc := textDoc(`<text x="50" y="5" writing-mode="tb" textLength="40" lengthAdjust="spacingAndGlyphs">A</text>`)
	x0, y0, x1, y1, n := inkBox(textRender(t, doc), anyInk)
	if n == 0 {
		t.Fatal("nothing was drawn")
	}
	if h := y1 - y0; h < 30 {
		t.Errorf("the letter is %d px tall, want it stretched to about 40", h)
	}
	if w := x1 - x0; w > 12 {
		t.Errorf("the letter is %d px wide: it was stretched across the column", w)
	}
}
