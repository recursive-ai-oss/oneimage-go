package svg

import "testing"

// CSS Text Decoration 3, section 3: a line-through is painted after the text,
// whole (fill and stroke), so it covers the stroke of the glyph it crosses.
func TestLineThroughCoversGlyphStroke(t *testing.T) {
	pm := textRender(t, `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="60" font-family="KitBox">`+
		`<text x="5" y="55" font-size="50" fill="red" stroke="blue" stroke-width="0.5" text-decoration="line-through">B</text></svg>`)
	// On the glyph's edge column the stroke tints the fill with blue; the bar,
	// painted over it, leaves pure red.
	isRed := func(p [4]uint8) bool { return p == [4]uint8{255, 0, 0, 255} }
	isBlue := func(p [4]uint8) bool { return p[2] >= 32 }
	found := false
	for x := 0; x < 60 && !found; x++ {
		for y := 7; y < 53; y++ {
			if isRed(px(t, pm, x, y)) && isBlue(px(t, pm, x, y-6)) && isBlue(px(t, pm, x, y+6)) {
				found = true
				break
			}
		}
	}
	if !found {
		t.Error("the line-through bar does not cover the glyph's stroke")
	}
}

// CSS Text Decoration 3, section 2: set on a container outside the text, the
// property decorates the text element, so the bar takes the text element's
// paint, not that of the container or of the span the characters sit in.
func TestDecorationOnContainerTakesTextPaint(t *testing.T) {
	pm := textRender(t, `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="60" font-family="KitBox">`+
		`<g fill="red" text-decoration="underline"><text x="5" y="40" font-size="30" fill="lime"><tspan fill="blue">B</tspan></text></g></svg>`)
	lime := func(p [4]uint8) bool { return p[1] > 200 && p[0] < 60 && p[2] < 60 && p[3] > 20 }
	red := func(p [4]uint8) bool { return p[0] > 200 && p[1] < 60 && p[2] < 60 && p[3] > 20 }
	if _, _, _, _, n := inkBox(pm, lime); n == 0 {
		t.Error("the underline did not take the text element's fill")
	}
	if _, _, _, _, n := inkBox(pm, red); n != 0 {
		t.Errorf("%d red pixels: the underline took the container's fill", n)
	}
}

// SVG 2, section 11.6: a marker is never drawn inside itself, but marker
// content that reaches its shape through a use element is drawn one level
// down, where it meets the markers already open and stops.
func TestMarkerNestedThroughUse(t *testing.T) {
	doc := func(inner string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 200 200"><defs>` +
			`<marker id="m1" markerWidth="6" markerHeight="6" refX="1" refY="3" orient="auto"><use xlink:href="#p" transform="matrix(-1 0 0 1 6 0)"/></marker>` +
			`<marker id="m2" markerWidth="6" markerHeight="6" refX="5" refY="3" orient="auto"><use xlink:href="#p"/></marker>` +
			`<path id="p" d="M 1 1 5 3 1 5" fill="none" stroke="blue" ` + inner + `/></defs>` +
			`<path d="M 10 10 L 190 190" fill="none" stroke="green" stroke-width="5" marker-start="url(#m1)" marker-end="url(#m2)"/></svg>`
	}
	blue := func(p [4]uint8) bool { return p[2] > 200 && p[0] < 60 && p[1] < 60 && p[3] > 20 }
	with, err := Render([]byte(doc(`marker-start="url(#m1)" marker-end="url(#m2)"`)), 200, 200)
	if err != nil {
		t.Fatal(err)
	}
	without, err := Render([]byte(doc(``)), 200, 200)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, _, nw := inkBox(with, blue)
	_, _, _, _, no := inkBox(without, blue)
	if nw <= no {
		t.Errorf("the nested level added no ink (%d against %d without markers on the content)", nw, no)
	}
}
