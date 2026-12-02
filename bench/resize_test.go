package bench

import (
	"testing"

	"github.com/disintegration/imaging"

	"recursiveai.org/go/oneimage"
)

func BenchmarkResize(b *testing.B) {
	src := photoJPEGSource(6000, 4000)
	// imaging resamples encoded values, so linear light is off here to
	// compare like with like.
	op := oneimage.Resize(400, 0, oneimage.WithFilter(oneimage.FilterLanczos3), oneimage.WithLinear(false))
	in := oneimage.NewImage(src)
	got, err := op.Apply(in)
	if err != nil {
		b.Fatal(err)
	}
	ref := imaging.Resize(src, 400, 0, imaging.Lanczos)
	mustSame(b, "resize", got.Frames[0].Image, ref, 12, 1.0)
	b.Run("impl=imaging", func(b *testing.B) {
		b.SetBytes(6000 * 4000 * 4)
		b.ReportAllocs()
		for b.Loop() {
			imaging.Resize(src, 400, 0, imaging.Lanczos)
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.SetBytes(6000 * 4000 * 4)
		b.ReportAllocs()
		for b.Loop() {
			if _, err := op.Apply(in); err != nil {
				b.Fatal(err)
			}
		}
	})
}
