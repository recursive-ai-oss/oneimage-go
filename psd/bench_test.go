package psd_test

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
	"recursiveai.org/go/oneimage/psd"
)

// noisyImage fills a w by h image with a deterministic pattern that does not
// compress to nothing.
func noisyImage(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	s := uint32(1)
	for i := 0; i < len(m.Pix); i += 4 {
		s = s*1664525 + 1013904223
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = uint8(s>>24), uint8(s>>16)&0xf0|uint8(i>>10), uint8(i>>6), 255
	}
	return m
}

// BenchmarkDecodeMerged reads the merged image of a 4000 x 3000 RGB file
// (about 36 MB of samples, run-length coded).
func BenchmarkDecodeMerged(b *testing.B) {
	doc, _ := layers.NewDocument(4000, 3000, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("l", noisyImage(4000, 3000), 0, 0)
	doc.Root().Add(l)
	data, err := psd.FromDocument(doc).Bytes()
	if err != nil {
		b.Fatal(err)
	}
	img, err := oneimage.Decode(bytes.NewReader(data))
	if err != nil || img.Frames[0].Image.Bounds().Dx() != 4000 {
		b.Fatalf("check read failed: %v", err)
	}
	b.SetBytes(4000 * 3000 * 3)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := oneimage.Decode(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkLoadAndRenderLayers reads a ten-layer 1000 x 1000 document and
// renders it.
func BenchmarkLoadAndRenderLayers(b *testing.B) {
	doc, _ := layers.NewDocument(1000, 1000, layers.DocumentOptions{})
	for i := 0; i < 10; i++ {
		l, _ := doc.NewPixelLayerFromImage("layer", solid(900, 900, color.NRGBA{R: uint8(20 * i), G: 90, B: 200, A: 160}), i*10, i*10)
		doc.Root().Add(l)
	}
	data, err := psd.FromDocument(doc).Bytes()
	if err != nil {
		b.Fatal(err)
	}
	f, err := psd.Parse(data)
	if err != nil {
		b.Fatal(err)
	}
	want, err := f.Document().RenderRegion(f.Document().Bounds())
	if err != nil || want.Rect.Dx() != 1000 {
		b.Fatalf("check render failed: %v", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		f, err := psd.Parse(data)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := f.Document().RenderRegion(f.Document().Bounds()); err != nil {
			b.Fatal(err)
		}
	}
}
