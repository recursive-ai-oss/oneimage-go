package bench

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"

	"github.com/disintegration/imaging"
	xdraw "golang.org/x/image/draw"

	"recursiveai.org/go/oneimage"
)

// BenchmarkThumbnail times the whole path from JPEG bytes to a 400 pixel wide
// thumbnail: decode, resize, and keep the result as an image. The competitors
// decode with the standard library and resize with imaging (Lanczos) or
// x/image/draw (bilinear, the cheapest resampler it offers).
func BenchmarkThumbnail(b *testing.B) {
	for _, sz := range []jpegSize{{"3mp", 2048, 1536}, {"24mp", 6000, 4000}} {
		data := memo("thumbjpg"+sz.name, func() []byte { return std420(photoJPEGSource(sz.w, sz.h), 90) })
		w := 400
		h := (sz.h*w + sz.w/2) / sz.w
		ref, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			b.Fatal(err)
		}
		want := imaging.Resize(ref, w, 0, imaging.Lanczos)
		got, err := oneimage.ThumbnailBytes(data, w, h)
		if err != nil {
			b.Fatal(err)
		}
		if got.Bounds().Dx() != w || got.Bounds().Dy() != want.Bounds().Dy() {
			b.Fatalf("size %v vs %v", got.Bounds(), want.Bounds())
		}
		// Shrink-on-load and linear-light resampling differ from imaging's
		// encoded-space Lanczos on the full decode; the bound is on the mean.
		mustSame(b, "thumbnail", got, want, 60, 3.0)
		b.Run("case="+sz.name+"/impl=imaging", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				im, err := jpeg.Decode(bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				imaging.Resize(im, w, 0, imaging.Lanczos)
			}
		})
		b.Run("case="+sz.name+"/impl=xdraw-bilinear", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				im, err := jpeg.Decode(bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				dst := image.NewRGBA(image.Rect(0, 0, w, h))
				xdraw.BiLinear.Scale(dst, dst.Bounds(), im, im.Bounds(), xdraw.Src, nil)
			}
		})
		b.Run("case="+sz.name+"/impl=oneimage", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := oneimage.ThumbnailBytes(data, w, h); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
