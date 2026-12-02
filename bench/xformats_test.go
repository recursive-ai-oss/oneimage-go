package bench

import (
	"bytes"
	"image"
	"testing"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	"golang.org/x/image/webp"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/bench/corpus"
)

func BenchmarkBMPDecode(b *testing.B) {
	src := corpus.Photo(2048, 1536, 21)
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, src); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	ref, err := bmp.Decode(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	mustSame(b, "bmp", oneDecode(b, data), ref, 0, 0)
	b.Run("impl=x/image", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		for b.Loop() {
			if _, err := bmp.Decode(bytes.NewReader(data)); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		for b.Loop() {
			if _, err := oneimage.DecodeBytes(data); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkBMPEncode(b *testing.B) {
	src := corpus.Photo(2048, 1536, 21)
	out := oneEncode(b, src, "bmp", nil)
	back, err := bmp.Decode(bytes.NewReader(out))
	if err != nil {
		b.Fatal(err)
	}
	mustSame(b, "bmp encode", src, back, 0, 0)
	b.Run("impl=x/image", func(b *testing.B) {
		b.SetBytes(int64(len(out)))
		b.ReportAllocs()
		var buf bytes.Buffer
		for b.Loop() {
			buf.Reset()
			if err := bmp.Encode(&buf, src); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.SetBytes(int64(len(out)))
		b.ReportAllocs()
		var buf bytes.Buffer
		for b.Loop() {
			buf.Reset()
			if err := oneimage.EncodeBMP(&buf, src, nil); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkTIFFDecode(b *testing.B) {
	src := corpus.Photo(2048, 1536, 31)
	for _, c := range []struct {
		name string
		o    oneimage.TIFFOptions
	}{
		{"none", oneimage.TIFFOptions{}},
		{"lzw", oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionLZW, Predictor: true}},
		{"deflate", oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionDeflate, Predictor: true}},
		{"packbits", oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionPackBits}},
	} {
		data := oneEncode(b, src, "tiff", &c.o)
		ref, err := tiff.Decode(bytes.NewReader(data))
		if err != nil {
			b.Fatalf("%s: %v", c.name, err)
		}
		mustSame(b, c.name, oneDecode(b, data), ref, 0, 0)
		b.Run("comp="+c.name+"/impl=x/image", func(b *testing.B) {
			b.SetBytes(2048 * 1536 * 4)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := tiff.Decode(bytes.NewReader(data)); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("comp="+c.name+"/impl=oneimage", func(b *testing.B) {
			b.SetBytes(2048 * 1536 * 4)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := oneimage.DecodeBytes(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTIFFEncode(b *testing.B) {
	src := corpus.Photo(2048, 1536, 31)
	for _, c := range []struct {
		name string
		o    oneimage.TIFFOptions
		x    tiff.CompressionType
	}{
		{"none", oneimage.TIFFOptions{}, tiff.Uncompressed},
		{"deflate", oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionDeflate, Predictor: true}, tiff.Deflate},
		{"lzw", oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionLZW, Predictor: true}, -1},
	} {
		out := oneEncode(b, src, "tiff", &c.o)
		back, err := tiff.Decode(bytes.NewReader(out))
		if err != nil {
			b.Fatal(err)
		}
		mustSame(b, c.name, src, back, 0, 0)
		if c.x >= 0 {
			b.Run("comp="+c.name+"/impl=x/image", func(b *testing.B) {
				b.SetBytes(2048 * 1536 * 4)
				b.ReportAllocs()
				var buf bytes.Buffer
				for b.Loop() {
					buf.Reset()
					if err := tiff.Encode(&buf, src, &tiff.Options{Compression: c.x, Predictor: c.x == tiff.Deflate}); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(buf.Len()), "bytes")
			})
		}
		b.Run("comp="+c.name+"/impl=oneimage", func(b *testing.B) {
			b.SetBytes(2048 * 1536 * 4)
			b.ReportAllocs()
			var buf bytes.Buffer
			for b.Loop() {
				buf.Reset()
				if err := oneimage.EncodeTIFF(&buf, src, &c.o); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(buf.Len()), "bytes")
		})
	}
}

func BenchmarkWebPDecode(b *testing.B) {
	src := corpus.Photo(2048, 1536, 41)
	ui := corpus.UI(1920, 1080, 42)
	for _, c := range []struct {
		name string
		img  image.Image
		o    oneimage.WebPOptions
		tol  [2]float64
	}{
		{"lossless-photo", src, oneimage.WebPOptions{Lossless: true}, [2]float64{0, 0}},
		{"lossless-ui", ui, oneimage.WebPOptions{Lossless: true}, [2]float64{0, 0}},
		{"lossy-photo", src, oneimage.WebPOptions{Quality: 75}, [2]float64{60, 3}},
	} {
		o := c.o
		data := oneEncode(b, c.img, "webp", &o)
		ref, err := webp.Decode(bytes.NewReader(data))
		if err != nil {
			b.Fatalf("%s: %v", c.name, err)
		}
		mustSame(b, c.name, oneDecode(b, data), ref, c.tol[0], c.tol[1])
		b.Run("img="+c.name+"/impl=x/image", func(b *testing.B) {
			b.SetBytes(int64(ref.Bounds().Dx() * ref.Bounds().Dy() * 4))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := webp.Decode(bytes.NewReader(data)); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("img="+c.name+"/impl=oneimage", func(b *testing.B) {
			b.SetBytes(int64(ref.Bounds().Dx() * ref.Bounds().Dy() * 4))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := oneimage.DecodeBytes(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
