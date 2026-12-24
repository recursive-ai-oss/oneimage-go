package svg_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage/svg"
)

func renderAllocation(t *testing.T, body string) uint64 {
	t.Helper()
	d, err := svg.Parse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1000" height="1000">` + body + `</svg>`))
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := d.Render(0, 0); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// What many shapes share is made once, and a clip to a small viewport needs a
// small buffer.
func TestRepeatedPaintWorkIsShared(t *testing.T) {
	var rects, viewports strings.Builder
	for i := range 200 {
		fmt.Fprintf(&rects, `<rect x="%d" width="5" height="5" fill="url(#g)"/>`, i*5)
		fmt.Fprintf(&viewports, `<svg x="%d" width="5" height="5"><rect width="9" height="9"/></svg>`, i*5)
	}
	gradient := `<linearGradient id="g">` + strings.Repeat(`<stop offset=".5"/>`, 200) + `</linearGradient>`
	pattern := `<pattern id="p" width="2000" height="2000" patternUnits="userSpaceOnUse"><rect width="9" height="9"/></pattern>` +
		strings.Repeat(`<rect width="9" height="9" fill="url(#p)"/>`, 10)
	for _, c := range []struct {
		name, body string
		max        uint64
	}{
		{"gradient stops", gradient + rects.String(), 100 << 20},
		{"viewport clips", viewports.String(), 100 << 20},
		// One tile of 2000x2000 is 64 MB.
		{"pattern tile", pattern, 200 << 20},
	} {
		if n := renderAllocation(t, c.body); n > c.max {
			t.Errorf("%s: %d bytes allocated, want at most %d", c.name, n, c.max)
		}
	}
}
