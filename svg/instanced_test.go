package svg_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/svg"
)

// A long attribute, or a long run of skipped elements, is read again for
// every reference that leads to it; the sum of what is read again is bounded.
func TestInstancedContentIsBounded(t *testing.T) {
	long := strings.Repeat("1 ", 5_000)
	many := func(s string) string { return strings.Repeat(s, 1000) }
	for name, body := range map[string]string{
		"use":      `<defs><path id="p" d="M0 0h1" stroke-dasharray="` + long + `"/></defs>` + many(`<use href="#p"/>`),
		"desc":     `<defs><g id="p">` + strings.Repeat(`<desc/>`, 1000) + `</g></defs>` + many(`<use href="#p"/>`),
		"hidden":   `<defs><g id="p" display="none">` + strings.Repeat(`<desc/>`, 1000) + `</g></defs>` + many(`<use href="#p"/>`),
		"gradient": `<linearGradient id="g" data-x="x" gradientTransform="` + long + `"><stop/><stop offset="1"/></linearGradient>` + many(`<rect width="1" height="1" fill="url(#g)"/>`),
		"clip":     `<clipPath id="c"><rect width="1" height="1" class="` + long + `"/></clipPath>` + many(`<rect width="1" height="1" clip-path="url(#c)"/>`),
		"mask":     `<mask id="m"><rect width="1" height="1" fill="white" class="` + long + `"/></mask>` + many(`<rect width="1" height="1" mask="url(#m)"/>`),
		"marker":   `<marker id="m"><rect width="1" height="1" class="` + long + `"/></marker>` + many(`<path d="M0 0h1" marker-end="url(#m)"/>`),
		"filter":   `<filter id="f"><feFlood class="` + long + `"/></filter>` + many(`<rect width="1" height="1" filter="url(#f)"/>`),
	} {
		doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8">` + body + `</svg>`)
		d, err := svg.Parse(doc, svg.WithLimits(svg.Limits{MaxInstancedContent: 1 << 20}))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var le *oneimage.LimitError
		if _, err := d.Render(0, 0); !errors.As(err, &le) || le.Limit != "instanced content" {
			t.Errorf("%s: got %v, want the instanced content limit", name, err)
		}
		if d, err = svg.Parse(doc, svg.WithLimits(svg.Limits{MaxInstancedContent: -1})); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := d.Render(0, 0); err != nil {
			t.Errorf("%s without the limit: %v", name, err)
		}
	}
}

// A stroke that runs over itself is still drawn, without resolving it.
func TestStrokeOverItselfRenders(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="700"><path fill="none" stroke="black" d="M0 0`)
	for i := range 1000 {
		b.WriteString("L")
		b.WriteString(strconv.Itoa(i*7919%1200) + " " + strconv.Itoa(i*104729%700))
	}
	b.WriteString(`"/></svg>`)
	d, err := svg.Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Render(0, 0)
	if err != nil || p.Pix8[3+4*(350*p.Rect.Dx()+600)] == 0 {
		t.Fatalf("render: %v", err)
	}
}
