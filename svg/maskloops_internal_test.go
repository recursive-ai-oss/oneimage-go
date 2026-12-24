package svg

import (
	"fmt"
	"testing"
)

// The mask links are followed once a render, not once an application. A chain
// longer than is followed counts as one that leads back.
func TestMaskLinksFollowedOnce(t *testing.T) {
	doc := `<svg xmlns="http://www.w3.org/2000/svg">`
	for i := 0; i < 70; i++ {
		doc += fmt.Sprintf(`<mask id="m%d" mask="url(#m%d)"/>`, i, i+1)
	}
	d, err := Parse([]byte(doc + `</svg>`))
	if err != nil {
		t.Fatal(err)
	}
	r := newRenderer(d, nil)
	a := d.ids["m0"]
	if !r.maskLinkLoops(a) {
		t.Fatal("a long chain was followed")
	}
	d.ids["m1"].attrs = nil
	if !r.maskLinkLoops(a) {
		t.Error("links followed again")
	}
}
