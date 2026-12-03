package bench

import (
	"bytes"
	"fmt"
	"image"
	"strings"
	"testing"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"

	"recursiveai.org/go/oneimage/svg"
)

// svgDocs are documents in the subset oksvg renders: paths, basic shapes,
// gradients, strokes with caps and joins, opacity and group transforms.
func svgDocs() []struct{ name, doc string } {
	icon := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" width="64" height="64">` +
		`<path d="M32 4 C 14 4 4 16 4 32 s 10 28 28 28 28-12 28-28 S 50 4 32 4z" fill="#1a73e8"/>` +
		`<path d="M20 33 l9 9 15-18" fill="none" stroke="#fff" stroke-width="5" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	var sb strings.Builder
	sb.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 600" width="800" height="600">`)
	sb.WriteString(`<defs><linearGradient id="g1" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#ff8800"/><stop offset="1" stop-color="#2244cc"/></linearGradient>` +
		`<radialGradient id="g2" cx="0.5" cy="0.5" r="0.5"><stop offset="0" stop-color="#ffffff" stop-opacity="0.9"/><stop offset="1" stop-color="#118833" stop-opacity="0.6"/></radialGradient></defs>`)
	sb.WriteString(`<rect width="800" height="600" fill="url(#g1)"/>`)
	for i := 0; i < 240; i++ {
		x, y := 30+(i*53)%740, 30+(i*97)%540
		switch i % 4 {
		case 0:
			fmt.Fprintf(&sb, `<circle cx="%d" cy="%d" r="%d" fill="url(#g2)" stroke="#222" stroke-width="2"/>`, x, y, 14+i%20)
		case 1:
			fmt.Fprintf(&sb, `<rect x="%d" y="%d" width="%d" height="%d" rx="6" fill="#%02x%02x%02x" fill-opacity="0.7"/>`, x, y, 20+i%30, 16+i%25, i*7%256, i*13%256, i*29%256)
		case 2:
			fmt.Fprintf(&sb, `<path d="M%d %d C %d %d %d %d %d %d S %d %d %d %d" fill="none" stroke="#%02x%02x%02x" stroke-width="%d" stroke-linecap="round" stroke-linejoin="round"/>`,
				x, y, x+30, y-40, x+60, y+40, x+90, y, x+120, y+50, x+150, y, i*11%256, i*5%256, i*17%256, 2+i%5)
		default:
			fmt.Fprintf(&sb, `<polygon points="%d,%d %d,%d %d,%d %d,%d %d,%d" fill="#%02x%02x%02x" stroke="#000" stroke-width="1" stroke-linejoin="miter"/>`,
				x, y, x+25, y+8, x+40, y+30, x+10, y+40, x-10, y+15, i*3%256, i*19%256, i*23%256)
		}
	}
	sb.WriteString(`</svg>`)
	return []struct{ name, doc string }{{"icon", icon}, {"scene", sb.String()}}
}

func oksvgRender(doc string, w, h int) (*image.RGBA, error) {
	icon, err := oksvg.ReadIconStream(strings.NewReader(doc))
	if err != nil {
		return nil, err
	}
	icon.SetTarget(0, 0, float64(w), float64(h))
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	scanner := rasterx.NewScannerGV(w, h, rgba, rgba.Bounds())
	icon.Draw(rasterx.NewDasher(w, h, scanner), 1)
	return rgba, nil
}

// BenchmarkSVGRender times parse plus rasterisation of the same document at
// the same size against oksvg with rasterx. The outputs are compared before
// timing; antialiasing and gradient details differ, so the bound is on the
// mean difference.
func BenchmarkSVGRender(b *testing.B) {
	for _, d := range svgDocs() {
		w, h := 64, 64
		if d.name == "scene" {
			w, h = 800, 600
		}
		data := []byte(d.doc)
		theirs, err := oksvgRender(d.doc, w, h)
		if err != nil {
			b.Fatal(err)
		}
		ours, err := svg.Render(data, w, h)
		if err != nil {
			b.Fatal(err)
		}
		mustSame(b, "svg "+d.name, ours, theirs, 255, 8)
		b.Run("case="+d.name+"/impl=oksvg", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := oksvgRender(d.doc, w, h); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("case="+d.name+"/impl=oneimage", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := svg.Render(data, w, h); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

var _ = bytes.NewReader
