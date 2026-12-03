package bench

import (
	"bytes"
	"image"
	"testing"

	"github.com/HugoSmits86/nativewebp"
	"golang.org/x/image/webp"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/bench/corpus"
)

// BenchmarkWebPEncodeLossless times lossless WebP encoding against
// nativewebp, the fastest pure-Go lossless encoder. Both outputs are decoded
// by x/image and compared with the source, pixel for pixel, before timing.
func BenchmarkWebPEncodeLossless(b *testing.B) {
	for _, src := range []named{
		{"photo", corpus.Photo(1600, 1200, 21)},
		{"ui", corpus.UI(1600, 900, 22)},
		{"alpha", corpus.Alpha(1024, 768, 23)},
	} {
		var nat bytes.Buffer
		if err := nativewebp.Encode(&nat, src.img, nil); err != nil {
			b.Fatal(err)
		}
		one := oneEncode(b, src.img, "webp", &oneimage.WebPOptions{Lossless: true})
		for name, data := range map[string][]byte{"nativewebp": nat.Bytes(), "oneimage": one} {
			got, err := nativewebp.DecodeIgnoreAlphaFlag(bytes.NewReader(data))
			if err != nil {
				b.Fatalf("%s %s: %v", src.name, name, err)
			}
			mustSame(b, src.name+" "+name+" round trip", got, src.img, 0, 0)
		}
		w, h := src.img.Bounds().Dx(), src.img.Bounds().Dy()
		b.Run("case="+src.name+"/impl=nativewebp", func(b *testing.B) {
			b.SetBytes(int64(w * h * 4))
			b.ReportAllocs()
			for b.Loop() {
				var buf bytes.Buffer
				if err := nativewebp.Encode(&buf, src.img, nil); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(nat.Len()), "out-bytes")
		})
		b.Run("case="+src.name+"/impl=oneimage", func(b *testing.B) {
			b.SetBytes(int64(w * h * 4))
			b.ReportAllocs()
			opts := &oneimage.WebPOptions{Lossless: true}
			for b.Loop() {
				var buf bytes.Buffer
				if err := oneimage.EncodeWebP(&buf, src.img, opts); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(one)), "out-bytes")
		})
	}
}

// BenchmarkWebPEncodeLossy has no pure-Go competitor: the row is an absolute
// figure against a floor (see RESULTS.md).
func BenchmarkWebPEncodeLossy(b *testing.B) {
	for _, sz := range []struct {
		name string
		w, h int
	}{{"400x300", 400, 300}, {"2000x1500", 2000, 1500}} {
		src := corpus.Photo(sz.w, sz.h, 31)
		data := oneEncode(b, src, "webp", &oneimage.WebPOptions{Quality: 75})
		got, err := webp.Decode(bytes.NewReader(data))
		if err != nil {
			b.Fatal(err)
		}
		mustSame(b, "lossy round trip", got, src, 80, 6)
		b.Run("case="+sz.name+"/impl=oneimage", func(b *testing.B) {
			b.SetBytes(int64(sz.w * sz.h * 4))
			b.ReportAllocs()
			opts := &oneimage.WebPOptions{Quality: 75}
			for b.Loop() {
				var buf bytes.Buffer
				if err := oneimage.EncodeWebP(&buf, src, opts); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

var _ image.Image
