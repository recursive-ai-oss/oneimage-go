package bench

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"testing"

	"recursiveai.org/go/oneimage"
)

type jpegSize struct {
	name string
	w, h int
}

var jpegSizes = []jpegSize{{"3mp", 2048, 1536}, {"24mp", 6000, 4000}}

func BenchmarkJPEGDecode(b *testing.B) {
	for _, sz := range jpegSizes {
		src := photoJPEGSource(sz.w, sz.h)
		for _, sub := range []struct {
			name string
			data []byte
		}{
			{"420", memo("jpg420"+sz.name, func() []byte { return std420(src, 90) })},
			{"420ri", memo("jpg420ri"+sz.name, func() []byte {
				// One restart interval per MCU row, as cameras and some encoders write.
				return oneEncode(b, src, "jpeg", &oneimage.JPEGOptions{Quality: 90, RestartInterval: (sz.w + 15) / 16})
			})},
			{"444", memo("jpg444"+sz.name, func() []byte {
				return oneEncode(b, src, "jpeg", &oneimage.JPEGOptions{Quality: 90, Subsampling: oneimage.JPEGSubsample444, StandardTables: true})
			})},
		} {
			ref, err := jpeg.Decode(bytes.NewReader(sub.data))
			if err != nil {
				b.Fatal(err)
			}
			// The standard library uses a different IDCT and no chroma
			// smoothing, so the check is a mean-error bound against it.
			mustSame(b, sz.name+sub.name, oneDecode(b, sub.data), ref, 40, 2)
			pre := fmt.Sprintf("img=%s-%s/", sz.name, sub.name)
			mp := int64(sz.w * sz.h * 4)
			b.Run(pre+"impl=stdlib", func(b *testing.B) {
				b.SetBytes(mp)
				b.ReportAllocs()
				for b.Loop() {
					if _, err := jpeg.Decode(bytes.NewReader(sub.data)); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run(pre+"impl=stdlib+rgba", func(b *testing.B) {
				b.SetBytes(mp)
				b.ReportAllocs()
				for b.Loop() {
					im, err := jpeg.Decode(bytes.NewReader(sub.data))
					if err != nil {
						b.Fatal(err)
					}
					toRGBA(im)
				}
			})
			b.Run(pre+"impl=oneimage", func(b *testing.B) {
				b.SetBytes(mp)
				b.ReportAllocs()
				for b.Loop() {
					if _, err := oneimage.DecodeBytes(sub.data); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkJPEGEncode(b *testing.B) {
	for _, sz := range jpegSizes {
		src := photoJPEGSource(sz.w, sz.h)
		for _, sub := range []struct {
			name string
			o    oneimage.JPEGOptions
		}{
			{"420", oneimage.JPEGOptions{Quality: 75, StandardTables: true}},
			{"420-opt", oneimage.JPEGOptions{Quality: 75}},
			{"444", oneimage.JPEGOptions{Quality: 75, Subsampling: oneimage.JPEGSubsample444, StandardTables: true}},
		} {
			out := oneEncode(b, src, "jpeg", &sub.o)
			back, err := jpeg.Decode(bytes.NewReader(out))
			if err != nil {
				b.Fatalf("stdlib cannot read our file: %v", err)
			}
			mustSame(b, sz.name+sub.name, src, back, 80, 4)
			mp := int64(sz.w * sz.h * 4)
			pre := fmt.Sprintf("img=%s-%s/", sz.name, sub.name)
			if sub.name != "420-opt" {
				var ref []byte
				b.Run(pre+"impl=stdlib", func(b *testing.B) {
					if sub.name == "444" { // the standard library writes 4:2:0 for RGB; feed it 4:4:4 YCbCr
						b.Skip("stdlib has no 4:4:4 chroma mode for RGB input")
					}
					b.SetBytes(mp)
					b.ReportAllocs()
					var buf bytes.Buffer
					for b.Loop() {
						buf.Reset()
						if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 75}); err != nil {
							b.Fatal(err)
						}
					}
					ref = buf.Bytes()
					b.ReportMetric(float64(len(ref)), "bytes")
				})
			}
			b.Run(pre+"impl=oneimage", func(b *testing.B) {
				b.SetBytes(mp)
				b.ReportAllocs()
				var buf bytes.Buffer
				for b.Loop() {
					buf.Reset()
					if err := oneimage.EncodeJPEG(&buf, src, &sub.o); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(buf.Len()), "bytes")
			})
		}
	}
}

var _ = image.Rect
