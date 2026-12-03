package bench

import (
	"testing"

	"recursiveai.org/go/oneimage/bench/corpus"
	"recursiveai.org/go/oneimage/metafile"
)

// BenchmarkMetafileRender parses and renders a 6000-record EMF at 1000 x 750.
// No pure-Go engine renders metafiles; this is a floor row.
func BenchmarkMetafileRender(b *testing.B) {
	data := corpus.EMFDrawing(2000)
	doc, err := metafile.Parse(data)
	if err != nil {
		b.Fatal(err)
	}
	pm, err := doc.Render(metafile.WithRenderSize(1000, 750))
	if err != nil {
		b.Fatal(err)
	}
	drawn := 0
	for i := 3; i < len(pm.Pix8); i += 4 {
		if pm.Pix8[i] != 0 {
			drawn++
		}
	}
	if drawn < 100000 {
		b.Fatalf("only %d pixels drawn", drawn)
	}
	b.ReportAllocs()
	for b.Loop() {
		d, err := metafile.Parse(data)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := d.Render(metafile.WithRenderSize(1000, 750)); err != nil {
			b.Fatal(err)
		}
	}
}
