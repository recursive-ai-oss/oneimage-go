package oneimage_test

import (
	"image"
	"testing"

	"recursiveai.org/go/oneimage"
)

func colorBenchPixmap(f oneimage.PixelFormat, w, h int) *oneimage.Pixmap {
	p := oneimage.NewPixmap(image.Rect(0, 0, w, h), f)
	x := uint32(12345)
	for i := range p.Pix8 {
		x = x*1664525 + 1013904223
		p.Pix8[i] = uint8(x >> 24)
	}
	return p
}

func BenchmarkConvertSRGBToP3(b *testing.B) {
	src := colorBenchPixmap(oneimage.RGB8, 1024, 1024)
	t, err := oneimage.NewColorTransform(oneimage.SRGB(), oneimage.DisplayP3())
	if err != nil {
		b.Fatal(err)
	}
	q, _ := t.Convert(src)
	if q.Rect != src.Rect {
		b.Fatal("size")
	}
	b.SetBytes(int64(len(src.Pix8)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := t.Convert(src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkConvertCMYKToSRGB(b *testing.B) {
	src := colorBenchPixmap(oneimage.CMYK8, 1024, 1024)
	t, err := oneimage.NewColorTransform(oneimage.GenericCMYK(), oneimage.SRGB())
	if err != nil {
		b.Fatal(err)
	}
	q, _ := t.Convert(colorBenchPixmap(oneimage.CMYK8, 4, 1))
	if q.Format != oneimage.RGB8 {
		b.Fatal(q.Format)
	}
	b.SetBytes(int64(len(src.Pix8)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := t.Convert(src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNewColorTransformCached(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := oneimage.NewColorTransform(oneimage.GenericCMYK(), oneimage.SRGB()); err != nil {
			b.Fatal(err)
		}
	}
}
