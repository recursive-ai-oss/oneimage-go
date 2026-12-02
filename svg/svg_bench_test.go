package svg

import (
	"strings"
	"testing"
)

const benchIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24">
<path d="M12 2 C 6 2 2 6 2 12 s 4 10 10 10 10-4 10-10 S 18 2 12 2z M12 6 a6 6 0 1 0 .01 0z" fill="#1a73e8" fill-rule="evenodd"/>
<path d="M8 12.5 l3 3 5-6" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`

func benchBlend() string {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256" width="256" height="256"><rect width="256" height="256" fill="#fff"/>`)
	modes := []string{"multiply", "screen", "overlay", "darken", "lighten", "color-dodge", "difference", "exclusion"}
	for i := range 24 {
		b.WriteString(`<circle cx="`)
		b.WriteString(strings.Repeat("1", 1+i%3))
		b.WriteString(`0" cy="` + strings.Repeat("9", 1+i%2) + `0" r="60" fill="hsl(` + strings.Repeat("7", 1+i%3) + `, 80%, 50%)" opacity=".8" style="mix-blend-mode:` + modes[i%len(modes)] + `"/>`)
	}
	b.WriteString(`</svg>`)
	return b.String()
}

const benchBlur = `<svg xmlns="http://www.w3.org/2000/svg" width="256" height="256"><filter id="b" x="-20%" y="-20%" width="140%" height="140%"><feGaussianBlur stdDeviation="8"/></filter>
<circle cx="128" cy="128" r="70" fill="#d33" filter="url(#b)"/></svg>`

func benchRender(b *testing.B, doc string, w, h int) {
	d, err := Parse([]byte(doc))
	if err != nil {
		b.Fatal(err)
	}
	pm, err := d.Render(w, h) // correctness first: something was drawn
	if err != nil {
		b.Fatal(err)
	}
	drawn := false
	for i := 3; i < len(pm.Pix8); i += 4 {
		if pm.Pix8[i] != 0 {
			drawn = true
			break
		}
	}
	if !drawn {
		b.Fatal("the document rendered empty")
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := d.Render(w, h); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderIcon(b *testing.B)       { benchRender(b, benchIcon, 48, 48) }
func BenchmarkRenderBlendHeavy(b *testing.B) { benchRender(b, benchBlend(), 256, 256) }
func BenchmarkRenderBlurSigma8(b *testing.B) { benchRender(b, benchBlur, 256, 256) }

func BenchmarkParseAndRenderIcon(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Render([]byte(benchIcon), 48, 48); err != nil {
			b.Fatal(err)
		}
	}
}
