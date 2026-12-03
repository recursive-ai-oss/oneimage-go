package svg

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"runtime"
	"strconv"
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

// A render that splits into several bands counts its text characters and
// image bytes once, like a one-band render of the same document.
func TestBudgetsAreOnePerRenderAcrossBands(t *testing.T) {
	top := strings.Repeat("a", 60)
	img := `<image x="0" y="%d" width="10" height="10" href="data:image/png;base64,` + strings.Repeat("QUFB", 100) + `"/>`
	mk := func(w, h int) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" width="` + strconv.Itoa(w) + `" height="` + strconv.Itoa(h) + `" viewBox="0 0 100 200" font-size="10">` +
			`<text x="0" y="20">` + top + `</text><text x="0" y="190">` + top + `</text>` +
			fmt.Sprintf(img, 0) + fmt.Sprintf(img, 190) + `</svg>`
	}
	// Two bands: 4096 x 8192 is 32 Mpx and a band is at most 4 Mpx.
	for _, c := range []struct {
		name string
		lim  Limits
		fail bool
	}{
		{"text over", Limits{MaxTextCharacters: 100}, true},
		{"text fits", Limits{MaxTextCharacters: 120}, false},
		{"images over", Limits{MaxTotalImageBytes: 500}, true},
		{"images fit", Limits{MaxTotalImageBytes: 600}, false},
	} {
		small, err := Parse([]byte(mk(100, 200)), WithLimits(c.lim))
		if err != nil {
			t.Fatal(err)
		}
		_, errSmall := small.Render(100, 200)
		big, err := Parse([]byte(mk(100, 200)), WithLimits(c.lim))
		if err != nil {
			t.Fatal(err)
		}
		_, errBig := big.RenderRegion(4096, 8192, image.Rect(0, 0, 4096, 8192))
		if (errSmall != nil) != c.fail || (errBig != nil) != c.fail {
			t.Errorf("%s: one band: %v, several bands: %v; want failure %v", c.name, errSmall, errBig, c.fail)
		}
	}
	// The totals a render counts are the same however many bands it has.
	unlimited := Limits{MaxTextCharacters: 1 << 20}
	one, err := Parse([]byte(mk(100, 200)), WithLimits(unlimited))
	if err != nil {
		t.Fatal(err)
	}
	_, b1, err := one.renderRegion(context.Background(), 100, 200, image.Rect(0, 0, 100, 200), nil)
	if err != nil {
		t.Fatal(err)
	}
	many, _ := Parse([]byte(mk(100, 200)), WithLimits(unlimited))
	_, b2, err := many.renderRegion(context.Background(), 4096, 8192, image.Rect(0, 0, 4096, 8192), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b1.textChars.Load() != 120 || b2.textChars.Load() != 120 || b1.imageBytes.Load() != 600 || b2.imageBytes.Load() != 600 {
		t.Errorf("totals differ: one band %d chars %d bytes, several bands %d chars %d bytes; want 120 and 600",
			b1.textChars.Load(), b1.imageBytes.Load(), b2.textChars.Load(), b2.imageBytes.Load())
	}
}
