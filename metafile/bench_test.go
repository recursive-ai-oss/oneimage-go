package metafile

import "testing"

func BenchmarkParseEMF(b *testing.B) {
	data := testEMF(400, 300)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderEMF(b *testing.B) {
	doc, err := Parse(testEMF(400, 300))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := doc.Render(WithRenderSize(512, 384)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseWMFEmbedded(b *testing.B) {
	data := testWMFEmbedding(testEMF(400, 300), 8192)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
