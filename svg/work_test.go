package svg_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/svg"
)

// What is painted adds up over every copy, layer, mask, filter and tile, and
// over the bands of a large render.
func TestPaintedPixelsLimit(t *testing.T) {
	// Without the floor the multiple alone decides.
	defer svg.SetFreePaint(0)()
	full := `<rect width="100%" height="100%"/>`
	for _, c := range []struct {
		name, defs, copied string
	}{
		{"use", `<rect id="r" width="100%" height="100%"/>`, `<use href="#r"/>`},
		{"layers", ``, `<g opacity=".5">` + full + `</g>`},
		{"masks", `<mask id="m">` + full + `</mask>`, `<g mask="url(#m)"><rect width="1" height="1"/></g>`},
		{"clips", `<clipPath id="c"><circle r="9"/></clipPath>`, `<g clip-path="url(#c)"><rect width="1" height="1"/></g>`},
		{"filters", `<filter id="f" x="0" y="0" width="1" height="1"><feOffset/></filter>`, `<rect width="100%" height="100%" filter="url(#f)"/>`},
		{"markers", `<marker id="k" markerWidth="2000" markerHeight="2000">` + full + `</marker>`, `<path d="M0 0h1h1" fill="none" marker-mid="url(#k)"/>`},
	} {
		// Above four million pixels the render is cut into bands.
		sizes := []int{500}
		if c.name == "use" {
			sizes = append(sizes, 2100)
		}
		for _, size := range sizes {
			for _, copies := range []int{3, 500} {
				doc := `<svg xmlns="http://www.w3.org/2000/svg" width="1000" height="1000"><defs>` + c.defs + `</defs>` +
					strings.Repeat(c.copied, copies) + `</svg>`
				d, err := svg.Parse([]byte(doc), svg.WithLimits(svg.Limits{MaxPaintPasses: 200}))
				if err != nil {
					t.Fatal(err)
				}
				_, err = d.Render(size, size)
				if got := errors.Is(err, oneimage.ErrLimit); got != (copies == 500) || (!got && err != nil) {
					t.Errorf("%s, %d copies at %d pixels: %v", c.name, copies, size, err)
				}
			}
		}
	}
}

// A context that is done stops a render inside a shape's copies.
func TestCancelStopsCopies(t *testing.T) {
	d, err := svg.Parse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1000" height="1000"><defs><rect id="r" width="100%" height="100%"/></defs>` +
		strings.Repeat(`<use href="#r"/>`, 100000) + `</svg>`))
	if err != nil {
		t.Fatal(err)
	}
	ctx := &countedContext{Context: context.Background()}
	ctx.left.Store(50)
	_, err = d.RenderContext(ctx, 0, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

// countedContext is done after it has been asked a number of times. The bands
// of a render ask it side by side.
type countedContext struct {
	context.Context
	left atomic.Int64
}

func (c *countedContext) Err() error {
	if c.left.Add(-1) < 0 {
		return context.Canceled
	}
	return nil
}

// Every picture may paint 1<<29 pixels, however small it is.
func TestSmallPicturesMayPaintMuch(t *testing.T) {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100">` + strings.Repeat(`<rect width="100" height="100"/>`, 3000) + `</svg>`
	d, err := svg.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	// 3,000 passes over the picture, far fewer than 1<<29 pixels.
	if _, err := d.Render(0, 0); err != nil {
		t.Fatal(err)
	}
}

// Uses of groups of uses double with every level, and a paint server on them
// has them all measured before any is drawn.
func TestMeasuringUsesIsBounded(t *testing.T) {
	defs := `<linearGradient id="g"><stop/><stop offset="1"/></linearGradient><rect id="a16" width="9" height="9"/>`
	for i := 0; i < 16; i++ {
		defs += fmt.Sprintf(`<g id="a%d"><use href="#a%d"/><use href="#a%d"/></g>`, i, i+1, i+1)
	}
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><defs>` + defs + `</defs><use href="#a0" fill="url(#g)"/></svg>`
	d, err := svg.Parse([]byte(doc), svg.WithLimits(svg.Limits{MaxInstances: 1000}))
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err = d.Render(0, 0)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("got %v", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 50<<20 {
		t.Errorf("allocated %d MB", n>>20)
	}
}

// Ignored children of a filter or pattern are passed over at every reference,
// so they count as content read again.
func TestIgnoredChildrenCount(t *testing.T) {
	for _, el := range []string{"filter", "pattern"} {
		attr := map[string]string{"filter": "filter", "pattern": "fill"}[el]
		doc := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:a="urn:a" width="9" height="9"><` + el + ` id="p" width="1" height="1">` +
			strings.Repeat(`<a:b/>`, 1000) + `</` + el + `>` + strings.Repeat(`<rect width="9" height="9" `+attr+`="url(#p)"/>`, 500) + `</svg>`
		d, err := svg.Parse([]byte(doc), svg.WithLimits(svg.Limits{MaxInstancedContent: 200_000}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = d.Render(0, 0); !errors.Is(err, oneimage.ErrLimit) {
			t.Errorf("%s: got %v", el, err)
		}
	}
}

// A buffer or filter primitive costs something however small it is.
func TestSmallBuffersCount(t *testing.T) {
	defer svg.SetFreePaint(0)()
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="1" height="1">` +
		strings.Repeat(`<feOffset/>`, 64) + `</filter>` + strings.Repeat(`<rect width="1" height="1" filter="url(#f)"/>`, 200) + `</svg>`
	d, err := svg.Parse([]byte(doc), svg.WithLimits(svg.Limits{MaxPaintPasses: 200}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.Render(0, 0); !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("got %v", err)
	}
}
