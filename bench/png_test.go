package bench

import (
	"bytes"
	"image/png"
	"testing"

	"recursiveai.org/go/oneimage"
)

func BenchmarkPNGDecode(b *testing.B) {
	for _, s := range pngSources() {
		data := stdPNG(s.img)
		got, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			b.Fatal(err)
		}
		mustSame(b, s.name, oneDecode(b, data), got, 0, 0)
		bounds := s.img.Bounds()
		b.Run("img="+s.name+"/impl=stdlib", func(b *testing.B) {
			b.SetBytes(int64(bounds.Dx() * bounds.Dy() * 4))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := png.Decode(bytes.NewReader(data)); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("img="+s.name+"/impl=oneimage", func(b *testing.B) {
			b.SetBytes(int64(bounds.Dx() * bounds.Dy() * 4))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := oneimage.DecodeBytes(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkPNGEncode(b *testing.B) {
	for _, s := range pngSources() {
		out := oneEncode(b, s.img, "png", nil)
		back, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			b.Fatalf("%s: stdlib cannot read our file: %v", s.name, err)
		}
		mustSame(b, s.name, s.img, back, 0, 0)
		ref := stdPNG(s.img)
		bounds := s.img.Bounds()
		b.Run("img="+s.name+"/impl=stdlib", func(b *testing.B) {
			b.SetBytes(int64(bounds.Dx() * bounds.Dy() * 4))
			b.ReportAllocs()
			var buf bytes.Buffer
			for b.Loop() {
				buf.Reset()
				if err := png.Encode(&buf, s.img); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(ref)), "bytes")
		})
		b.Run("img="+s.name+"/impl=oneimage", func(b *testing.B) {
			b.SetBytes(int64(bounds.Dx() * bounds.Dy() * 4))
			b.ReportAllocs()
			var buf bytes.Buffer
			for b.Loop() {
				buf.Reset()
				if err := oneimage.EncodePNG(&buf, s.img, nil); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(out)), "bytes")
		})
	}
}
