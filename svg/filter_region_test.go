package svg

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

// A filter on an element whose box is thousands of times the output must cost
// what the output costs: the filter region is cut to the canvas plus the reach
// of the primitives (Filter Effects 1 section 6).
func TestFilterOnHugeElementCostFollowsOutput(t *testing.T) {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="8" height="8"><defs><filter id="f"><feGaussianBlur stdDeviation="1"/><feOffset dx="2"/></filter><marker id="m"></marker></defs><path d="M1 1C4 0 6 6 7 7A2 2 0 111 7000" filter="url(#f)" marker-end="url(l)"/><use xlink:href="#m"/></svg>`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Render([]byte(doc), 8, 8); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 8<<20 {
		t.Fatalf("rendering 8x8 allocated %d bytes", got)
	}
}

// Cutting the region must not change visible pixels: a rectangle far larger
// than the canvas looks the same as one that ends beyond the filter's reach.
func TestFilterRegionCutKeepsPixels(t *testing.T) {
	mk := func(w string) []byte {
		return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><defs><filter id="f" x="-1" y="-1" width="3" height="3"><feGaussianBlur stdDeviation="2"/><feOffset dx="3" dy="-2"/></filter></defs><rect x="6" y="5" width="` + w + `" height="` + w + `" fill="#c00" filter="url(#f)"/></svg>`)
	}
	big, err := Render(mk("40000"), 24, 24)
	if err != nil {
		t.Fatal(err)
	}
	small, err := Render(mk("100"), 24, 24)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(big.Pix8, small.Pix8) {
		t.Fatal("pixels differ")
	}
}

// Rendering again gives the same answer: the budgets of text characters and
// image bytes belong to one render, not to the document.
func TestRenderTwiceCountsBudgetsAfresh(t *testing.T) {
	body := strings.Repeat("6", 1500)
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" font-size="10"><text x="5" y="30">` + body + `</text></svg>`
	d, err := Parse([]byte(doc), WithLimits(Limits{MaxTextCharacters: 2000}))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := d.Render(64, 64); err != nil {
			t.Fatalf("render %d: %v", i, err)
		}
	}
	// The same document with more characters than the limit still fails, every time.
	d, _ = Parse([]byte(strings.Replace(doc, body, body+body, 1)), WithLimits(Limits{MaxTextCharacters: 2000}))
	for i := 0; i < 2; i++ {
		if _, err := d.Render(64, 64); err == nil {
			t.Fatalf("render %d: no limit error", i)
		}
	}
}
