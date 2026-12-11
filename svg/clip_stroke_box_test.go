package svg

import "testing"

func TestClipPathStrokeBoxOfGroupWithTransformedChild(t *testing.T) {
	// The group's stroke box is the union of its children's stroke boxes in
	// the group's own coordinates: x 50 to 150 and y 50 to 150 after the
	// child's translation, so circle(50%) is a circle of radius 50 at (100, 100).
	doc := geoDoc(200, 200, `<g clip-path="circle(50%) stroke-box"><rect x="0" y="60" width="80" height="80" fill="blue" stroke="blue" stroke-width="20" transform="translate(60,0)"/></g>`)
	pm := renderOK(t, doc, 200, 200)
	wantPixel(t, pm, 100, 100, geoBlue, "centre")
	wantPixel(t, pm, 100, 55, geoBlue, "just inside the top of the circle")
	wantPixel(t, pm, 55, 100, geoBlue, "just inside the left of the circle")
	wantPixel(t, pm, 60, 60, geoNone, "corner of the stroke box, outside the circle")
	wantPixel(t, pm, 145, 145, geoNone, "corner of the stroke box, outside the circle")
}
