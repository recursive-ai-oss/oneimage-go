package bench

import (
	"bytes"
	"image"
	"testing"

	ooppsd "github.com/oov/psd"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/bench/corpus"
	"recursiveai.org/go/oneimage/layers"
	"recursiveai.org/go/oneimage/psd"
)

// psdFile writes a one-layer RGB document made from the corpus photo, so the
// merged image holds the photo. The file is written by oneimage and read by
// both libraries.
func psdFile(tb testing.TB, w, h int) ([]byte, *image.NRGBA) {
	tb.Helper()
	src := corpus.UI(w, h, 51)
	doc, err := layers.NewDocument(w, h, layers.DocumentOptions{})
	if err != nil {
		tb.Fatal(err)
	}
	l, err := doc.NewPixelLayerFromImage("photo", src, 0, 0)
	if err != nil {
		tb.Fatal(err)
	}
	if err := doc.Root().Add(l); err != nil {
		tb.Fatal(err)
	}
	data, err := psd.FromDocument(doc).Bytes()
	if err != nil {
		tb.Fatal(err)
	}
	return data, src
}

// BenchmarkPSDMerged reads the merged (flattened) image of a 3000 x 2000 RGB
// file. oov/psd decodes the merged image and the layers; the layer decode is
// skipped for it too.
func BenchmarkPSDMerged(b *testing.B) {
	const w, h = 3000, 2000
	data, src := psdFile(b, w, h)
	func() {
		p, _, err := ooppsd.Decode(bytes.NewReader(data), &ooppsd.DecodeOptions{SkipLayerImage: true})
		if err != nil {
			b.Fatal(err)
		}
		mustSame(b, "oov/psd merged", p.Picker, src, 0, 0)
	}()
	im, err := oneimage.DecodeBytes(data)
	if err != nil {
		b.Fatal(err)
	}
	mustSame(b, "oneimage merged", im.Frames[0].Image, src, 0, 0)
	b.Run("impl=oovpsd", func(b *testing.B) {
		b.SetBytes(w * h * 4)
		b.ReportAllocs()
		for b.Loop() {
			if _, _, err := ooppsd.Decode(bytes.NewReader(data), &ooppsd.DecodeOptions{SkipLayerImage: true}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.SetBytes(w * h * 4)
		b.ReportAllocs()
		for b.Loop() {
			if _, err := oneimage.DecodeBytes(data); err != nil {
				b.Fatal(err)
			}
		}
	})
}
