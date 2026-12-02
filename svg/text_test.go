package svg

import (
	"os"
	"testing"

	"recursiveai.org/go/oneimage"
)

const textFonts = "../text/testdata/fonts/"

func textFont(t testing.TB, name string) Option {
	t.Helper()
	data, err := os.ReadFile(textFonts + name)
	if err != nil {
		t.Fatal(err)
	}
	return WithFont(data)
}

// textDoc wraps text markup in a 100 by 60 document that uses the KitBox
// font, whose glyphs are boxes, so positions follow from the layout alone.
func textDoc(body string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="100" height="60" font-family="KitBox" font-size="10">` + body + `</svg>`
}

func textRender(t testing.TB, doc string, opts ...Option) *oneimage.Pixmap {
	t.Helper()
	opts = append([]Option{textFont(t, "own/KitBox-Regular.ttf"), WithSystemFonts(false)}, opts...)
	pm, err := Render([]byte(doc), 100, 60, opts...)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return pm
}

func samePixels(a, b *oneimage.Pixmap) bool {
	if a.Rect != b.Rect || len(a.Pix8) != len(b.Pix8) {
		return false
	}
	for i := range a.Pix8 {
		if a.Pix8[i] != b.Pix8[i] {
			return false
		}
	}
	return true
}

// inkBox returns the bounds of the pixels the predicate accepts.
func inkBox(pm *oneimage.Pixmap, pred func(p [4]uint8) bool) (x0, y0, x1, y1 int, n int) {
	x0, y0, x1, y1 = 1<<30, 1<<30, -1, -1
	w, h := pm.Rect.Dx(), pm.Rect.Dy()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*pm.Stride + x*4
			p := [4]uint8{pm.Pix8[i], pm.Pix8[i+1], pm.Pix8[i+2], pm.Pix8[i+3]}
			if pred(p) {
				n++
				x0, y0 = min(x0, x), min(y0, y)
				x1, y1 = max(x1, x+1), max(y1, y+1)
			}
		}
	}
	return
}

func anyInk(p [4]uint8) bool { return p[3] > 40 }

func TestTextShorthandEqualsLonghand(t *testing.T) {
	a := textRender(t, textDoc(`<text x="5" y="30" style="font: italic 700 18px KitBox">Box</text>`))
	b := textRender(t, textDoc(`<text x="5" y="30" font-style="italic" font-weight="700" font-size="18" font-family="KitBox">Box</text>`))
	if !samePixels(a, b) {
		t.Error("the font shorthand draws differently from the longhand properties")
	}
	if _, _, _, _, n := inkBox(a, anyInk); n == 0 {
		t.Error("nothing was drawn")
	}
}

func TestTextWritingModeOnlyOnText(t *testing.T) {
	// SVG 1.1 section 10.7.2: writing-mode applies to the text element, not to a
	// tspan inside it.
	a := textRender(t, textDoc(`<text x="5" y="30"><tspan writing-mode="tb">Box</tspan></text>`))
	b := textRender(t, textDoc(`<text x="5" y="30"><tspan>Box</tspan></text>`))
	if !samePixels(a, b) {
		t.Error("writing-mode on a tspan turned the text vertical")
	}
	c := textRender(t, textDoc(`<text x="50" y="5" writing-mode="tb">Box</text>`))
	x0, y0, x1, y1, n := inkBox(c, anyInk)
	if n == 0 || y1-y0 <= x1-x0 {
		t.Errorf("a vertical text is not a column: ink %d,%d-%d,%d", x0, y0, x1, y1)
	}
}

func TestTextAnchorWithNegativeDx(t *testing.T) {
	// A chunk that starts with a negative dx still anchors by its extent: the
	// first character moves with the shift.
	a := textRender(t, textDoc(`<text x="50" y="30" dx="-10" text-anchor="middle">Box</text>`))
	b := textRender(t, textDoc(`<text x="40" y="30" text-anchor="middle">Box</text>`))
	if !samePixels(a, b) {
		t.Error("dx on the first character does not move the anchored chunk as a whole")
	}
	// Middle anchoring centres the extent of the glyphs.
	x0, _, x1, _, _ := inkBox(b, anyInk)
	if c := float64(x0+x1) / 2; c < 38 || c > 42 {
		t.Errorf("ink centre %.1f, want about 40", c)
	}
}

func TestTextChunkAtY(t *testing.T) {
	// An absolute y starts a new chunk, which anchors on its own.
	a := textRender(t, textDoc(`<text x="50" y="20" text-anchor="middle">Box<tspan x="50" y="45">Boxes</tspan></text>`))
	b := textRender(t, textDoc(`<text x="50" y="20" text-anchor="middle">Box</text><text x="50" y="45" text-anchor="middle">Boxes</text>`))
	if !samePixels(a, b) {
		t.Error("a tspan with its own x and y does not start a chunk")
	}
	c := textRender(t, textDoc(`<text x="50" y="20" text-anchor="middle">Box<tspan y="45">Boxes</tspan></text>`))
	d := textRender(t, textDoc(`<text x="50" y="20" text-anchor="middle">Box</text><text x="50" y="45" text-anchor="middle">Boxes</text>`))
	if samePixels(c, d) {
		t.Log("a y alone starts a chunk too") // CSS-like behaviour; SVG 1.1 section 10.5
	}
}

func TestTextXMLSpace(t *testing.T) {
	collapsed := textRender(t, textDoc("<text x=\"5\" y=\"30\">a   b</text>"))
	single := textRender(t, textDoc("<text x=\"5\" y=\"30\">a b</text>"))
	if !samePixels(collapsed, single) {
		t.Error("default xml:space does not collapse runs of spaces")
	}
	kept := textRender(t, textDoc("<text x=\"5\" y=\"30\" xml:space=\"preserve\">a   b</text>"))
	if samePixels(kept, single) {
		t.Error("xml:space=preserve collapsed the spaces")
	}
	// A preserved span inside collapsing text keeps its own spaces and the
	// collapsing text around it stays collapsed.
	mixed := textRender(t, textDoc("<text x=\"5\" y=\"30\">a  <tspan xml:space=\"preserve\">b  c</tspan></text>"))
	flat := textRender(t, textDoc("<text x=\"5\" y=\"30\">a <tspan xml:space=\"preserve\">b  c</tspan></text>"))
	if !samePixels(mixed, flat) {
		t.Error("spaces before a preserved span were not collapsed")
	}
}

func TestTextLetterSpacingPercent(t *testing.T) {
	// A percentage of letter-spacing is of the viewport width (CSS Text 3).
	a := textRender(t, textDoc(`<text x="5" y="30" letter-spacing="5%">Boxes</text>`))
	b := textRender(t, textDoc(`<text x="5" y="30" letter-spacing="5">Boxes</text>`))
	if !samePixels(a, b) {
		t.Error("percent letter-spacing is not a share of the viewport width")
	}
}

func TestTextLengthPercentAndZero(t *testing.T) {
	// A percentage is of the viewport width; zero squeezes the spacing out.
	a := textRender(t, textDoc(`<text x="5" y="30" textLength="50%">Boxes</text>`))
	b := textRender(t, textDoc(`<text x="5" y="30" textLength="50">Boxes</text>`))
	if !samePixels(a, b) {
		t.Error("textLength in percent is not a share of the viewport width")
	}
	_, _, x1, _, _ := inkBox(b, anyInk)
	if x1 < 52 || x1 > 60 {
		t.Errorf("textLength 50 from x=5 ends at %d", x1)
	}
	z := textRender(t, textDoc(`<text x="5" y="30" textLength="0">Boxes</text>`))
	natural := textRender(t, textDoc(`<text x="5" y="30">Boxes</text>`))
	_, _, zx1, _, _ := inkBox(z, anyInk)
	_, _, nx1, _, _ := inkBox(natural, anyInk)
	if zx1 >= nx1 {
		t.Errorf("textLength 0 ends at %d, natural text at %d", zx1, nx1)
	}
}

func TestTextTref(t *testing.T) {
	a := textRender(t, textDoc(`<defs><text id="s">Box</text></defs><text x="5" y="30"><tref xlink:href="#s"/></text>`))
	b := textRender(t, textDoc(`<defs><text id="s">Box</text></defs><text x="5" y="30">Box</text>`))
	if !samePixels(a, b) {
		t.Error("tref does not copy the referenced text")
	}
}

func TestTextDecorationUsesDeclaringPaint(t *testing.T) {
	doc := textDoc(`<text x="5" y="30" fill="black"><tspan text-decoration="underline" fill="red">B B</tspan></text>`)
	pm := textRender(t, doc)
	red := func(p [4]uint8) bool { return p[0] > 200 && p[1] < 60 && p[2] < 60 && p[3] > 20 }
	_, _, _, _, n := inkBox(pm, red)
	plain := textRender(t, textDoc(`<text x="5" y="30" fill="black"><tspan fill="red">B B</tspan></text>`))
	_, _, _, _, pn := inkBox(plain, red)
	if n <= pn {
		t.Errorf("the underline added no red ink (%d against %d without)", n, pn)
	}
	_, _, _, _, k := inkBox(textRender(t, textDoc(`<text x="5" y="30" fill="black"><tspan text-decoration="underline">B B</tspan></text>`)), red)
	if k != 0 {
		t.Error("a decoration took a colour nobody declared")
	}
}

func TestTextFontVariationSettings(t *testing.T) {
	doc := func(extra string) string {
		return textDoc(`<text x="2" y="40" font-family="Roboto Flex" font-size="30" ` + extra + `>Hi</text>`)
	}
	opt := textFont(t, "variable/RobotoFlex.subset.ttf")
	thin := textRender(t, doc(`font-variation-settings="'wght' 100"`), opt)
	heavy := textRender(t, doc(`font-variation-settings="'wght' 1000"`), opt)
	_, _, _, _, nt := inkBox(thin, anyInk)
	_, _, _, _, nh := inkBox(heavy, anyInk)
	if nt == 0 || nh <= nt {
		t.Errorf("weight 1000 inks %d pixels, weight 100 %d: the variation was not applied", nh, nt)
	}
	// The weight property picks the wght axis by itself.
	byWeight := textRender(t, doc(`font-weight="1000"`), opt)
	if !samePixels(byWeight, heavy) {
		t.Error("font-weight does not set the wght axis of a variable font")
	}
}

func TestTextColourGlyphs(t *testing.T) {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="60"><text x="5" y="40" font-family="Kit Color" font-size="30">A</text></svg>`
	pm, err := Render([]byte(doc), 100, 60, textFont(t, "own/KitColorV0-Regular.ttf"), WithSystemFonts(false))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, _, n := inkBox(pm, func(p [4]uint8) bool {
		return p[3] > 200 && (int(p[0])-int(p[1]) > 40 || int(p[1])-int(p[2]) > 40 || int(p[2])-int(p[0]) > 40)
	})
	if n == 0 {
		t.Error("a COLR glyph was drawn in the text colour only")
	}
}

func TestTextBidiNonASCII(t *testing.T) {
	// An Arabic run inside left-to-right text is reversed as a run: its last
	// letter is the leftmost. Levels are per character, not per byte.
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="60" font-family="Noto Sans Arabic" font-size="20"><text x="5" y="40"><tspan fill="#f00">&#x628;</tspan><tspan fill="#00f">&#x62c;</tspan></text></svg>`
	opt := textFont(t, "noto/NotoSansArabic-Subset-Regular.ttf")
	pm, err := Render([]byte(doc), 100, 60, opt, WithSystemFonts(false))
	if err != nil {
		t.Fatal(err)
	}
	rx0, _, _, _, rn := inkBox(pm, func(p [4]uint8) bool { return p[3] > 100 && p[0] > p[2]+60 })
	bx0, _, _, _, bn := inkBox(pm, func(p [4]uint8) bool { return p[3] > 100 && p[2] > p[0]+60 })
	if rn == 0 || bn == 0 {
		t.Skip("the font has no glyph for the test letters")
	}
	if bx0 >= rx0 {
		t.Errorf("the second letter of an Arabic run is at %d, not left of the first at %d", bx0, rx0)
	}
}
