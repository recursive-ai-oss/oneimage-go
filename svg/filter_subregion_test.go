package svg

import "testing"

// Under primitiveUnits=objectBoundingBox a specified x, y, width and height
// are fractions of the element's bounding box (Filter Effects 1, "Filter
// primitive subregion"), whatever the primitive. A circle of radius 80 has a
// 160 unit box, so x=y=25% and width=height=50% select the 80x80 square at
// 60..140 of its cell, not a square scaled from the 10%-grown filter region.
func TestFilterSubregionIsBoxFractions(t *testing.T) {
	const sub = `x="25%" y="25%" width="50%" height="50%"`
	doc := `<svg viewBox="0 0 600 200" xmlns="http://www.w3.org/2000/svg">
<filter id="flood" primitiveUnits="objectBoundingBox"><feFlood flood-color="green" ` + sub + `/></filter>
<filter id="blend" primitiveUnits="objectBoundingBox"><feFlood flood-color="green" result="a"/><feBlend in="a" in2="SourceGraphic" ` + sub + `/></filter>
<filter id="merge" primitiveUnits="objectBoundingBox"><feFlood flood-color="green" result="a"/><feMerge ` + sub + `><feMergeNode in="a"/></feMerge></filter>
<circle cx="100" cy="100" r="80" filter="url(#flood)"/>
<circle cx="300" cy="100" r="80" filter="url(#blend)"/>
<circle cx="500" cy="100" r="80" filter="url(#merge)"/>
</svg>`
	a := parityRender(t, doc, 600, 200)
	for i, name := range []string{"feFlood", "feBlend", "feMerge"} {
		x0 := 200 * i
		for _, p := range []struct {
			x, y int
			in   bool
		}{
			{57, 100, false}, {63, 100, true}, {137, 100, true}, {143, 100, false},
			{100, 57, false}, {100, 63, true}, {100, 137, true}, {100, 143, false},
		} {
			got := a(x0+p.x, p.y)
			if (p.in && got != 255) || (!p.in && got != 0) {
				t.Errorf("%s: pixel (%d,%d) alpha %d, want inside=%v", name, p.x, p.y, got, p.in)
			}
		}
	}
}
