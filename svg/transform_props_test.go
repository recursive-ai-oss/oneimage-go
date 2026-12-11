package svg

import "testing"

func TestIndividualTransformPropertiesUseViewBox(t *testing.T) {
	// Percentages in translate and the percentage origins resolve against the
	// nearest viewport (CSS Transforms 1 section 6, transform-box: view-box).
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200"><style>
rect { transform-box: view-box }
#a { transform-origin: 25% 25%; scale: 2 }
#b { translate: 50% }
#c { translate: 0 50% }
#d { transform-origin: 50% 50%; rotate: 180deg }
</style><rect width="200" height="200" fill="red"/>
<rect id="a" x="25" y="25" width="50" height="50" fill="green"/>
<rect id="b" width="100" height="100" fill="green"/>
<rect id="c" width="100" height="100" fill="green"/>
<rect id="d" width="100" height="100" fill="green"/></svg>`
	pm := renderOK(t, doc, 200, 200)
	for _, p := range [][2]int{{5, 5}, {95, 95}, {105, 5}, {195, 95}, {5, 105}, {95, 195}, {105, 105}, {195, 195}} {
		wantPixel(t, pm, p[0], p[1], geoGreen, "quadrant covered by a moved square")
	}
}

func TestIndividualTransformOrderAndInvalidValues(t *testing.T) {
	// The matrix is translate, rotate, scale, transform, so transform acts on
	// the shape first and the translation last: the square moves to y 30,
	// doubles about the origin to x 0-20, y 60-80, then shifts 50 right.
	doc := geoDoc(100, 100, `<rect width="10" height="10" fill="green" style="translate:50px 0; scale:2; transform:translate(0,30)"/>`)
	pm := renderOK(t, doc, 100, 100)
	wantPixel(t, pm, 55, 65, geoGreen, "scaled square, shifted by both translations")
	wantPixel(t, pm, 75, 65, geoNone, "beyond the 20 px square")
	wantPixel(t, pm, 55, 35, geoNone, "above it")
	wantPixel(t, pm, 5, 5, geoNone, "original place")
	// An invalid value is ignored and the element stays put.
	pm = renderOK(t, geoDoc(100, 100, `<rect width="10" height="10" fill="green" style="translate:wide; rotate:1; scale:x"/>`), 100, 100)
	wantPixel(t, pm, 5, 5, geoGreen, "invalid values leave the element in place")
	// The rotate attribute of text stays a text attribute and does not move the shape.
	pm = renderOK(t, geoDoc(100, 100, `<rect width="10" height="10" fill="green" rotate="45" translate="50px"/>`), 100, 100)
	wantPixel(t, pm, 5, 5, geoGreen, "attributes of these names are not presentation attributes")
}
