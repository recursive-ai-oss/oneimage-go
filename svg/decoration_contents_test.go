package svg

import (
	"fmt"
	"testing"
)

func inkPixels(t *testing.T, doc string) int {
	t.Helper()
	pm := textRender(t, doc)
	_, _, _, _, n := inkBox(pm, func(p [4]uint8) bool { return p[3] != 0 })
	return n
}

// A box that makes no box passes no decoration on: what a display: contents
// element declares reaches nobody, and the decoration of the text element
// still covers the characters inside it (CSS Text Decoration 3, section 2).
func TestDisplayContentsTspanDeclaresNoDecoration(t *testing.T) {
	with := textRender(t, textDoc(`<text x="10" y="30" style="text-decoration:overline"><tspan style="text-decoration:underline;display:contents"><tspan>AB</tspan> C</tspan></text>`))
	without := textRender(t, textDoc(`<text x="10" y="30" style="text-decoration:overline"><tspan>AB</tspan> C</text>`))
	if !samePixels(with, without) {
		t.Error("a display: contents tspan changed how the text is decorated")
	}
}

func TestDisplayContentsUseDeclaresNoDecoration(t *testing.T) {
	with := textRender(t, textDoc(`<defs><text id="t" x="10" y="30">AB</text></defs><use style="display:contents" text-decoration="underline" xlink:href="#t"/>`))
	without := textRender(t, textDoc(`<text x="10" y="30">AB</text>`))
	if !samePixels(with, without) {
		t.Error("a display: contents use passed its decoration on")
	}
}

// An element whose geometry disables rendering has no filter output (SVG 2
// section 11.2).
func TestFilterOnEmptyGeometryDrawsNothing(t *testing.T) {
	n := inkPixels(t, textDoc(`<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="100" height="60"><feFlood flood-color="red"/></filter>`+
		`<rect x="10" y="10" width="0" height="0" filter="url(#f)"/><circle cx="40" cy="40" r="0" filter="url(#f)"/>`+
		`<ellipse cx="50" cy="50" rx="0" ry="20" filter="url(#f)"/><path d="" filter="url(#f)"/><polygon points="" filter="url(#f)"/>`))
	if n != 0 {
		t.Errorf("%d pixels drawn", n)
	}
}

// The SVG 1.1 writing modes are aliases of the CSS values and do not touch
// the direction (CSS Writing Modes 4, section 3.1).
func TestLegacyWritingModesAreAliases(t *testing.T) {
	for _, c := range [][2]string{{"tb", "vertical-rl"}, {"tb-rl", "vertical-rl"}, {"lr", "horizontal-tb"}, {"lr-tb", "horizontal-tb"}, {"rl", "horizontal-tb"}, {"rl-tb", "horizontal-tb"}} {
		for _, dir := range []string{"ltr", "rtl"} {
			doc := `<text x="50" y="10" style="direction:` + dir + `;writing-mode:%s">A B</text>`
			a := textRender(t, textDoc(fmt.Sprintf(doc, c[0])))
			b := textRender(t, textDoc(fmt.Sprintf(doc, c[1])))
			if !samePixels(a, b) {
				t.Errorf("writing-mode:%s (%s) differs from %s", c[0], dir, c[1])
			}
		}
	}
}

// A transform with a trailing comma in its arguments is read as without it.
func TestTransformArgumentsTolerateTrailingComma(t *testing.T) {
	a := textRender(t, textDoc(`<rect width="20" height="8" fill="green" transform="translate(40,0) rotate(90,)"/>`))
	b := textRender(t, textDoc(`<rect width="20" height="8" fill="green" transform="translate(40,0) rotate(90)"/>`))
	if !samePixels(a, b) {
		t.Error("rotate(90,) differs from rotate(90)")
	}
	if _, _, _, _, n := inkBox(b, func(p [4]uint8) bool { return p[3] != 0 }); n == 0 {
		t.Error("the rotated rectangle is off the canvas")
	}
}
