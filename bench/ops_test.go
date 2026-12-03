package bench

import (
	"image"
	"testing"

	"github.com/disintegration/imaging"

	"recursiveai.org/go/oneimage"
)

// BenchmarkOps compares single operations on a 4 MP image with imaging, the
// fastest pure-Go op library. oneimage works in linear light by default;
// linear light is off here so both sides work on encoded values.
func BenchmarkOps(b *testing.B) {
	src := photoJPEGSource(2048, 2048)
	in := oneimage.NewImage(src)
	cases := []struct {
		name      string
		ref       func() image.Image
		op        oneimage.Op
		max, mean float64
	}{
		{"blur4", func() image.Image { return imaging.Blur(src, 4) }, oneimage.GaussianBlur(4, oneimage.WithLinear(false)), 8, 0.5},
		{"rotate90", func() image.Image { return imaging.Rotate270(src) }, oneimage.Rotate(90), 0, 0},
		{"fliph", func() image.Image { return imaging.FlipH(src) }, oneimage.Flip(oneimage.FlipHorizontal), 0, 0},
		{"invert", func() image.Image { return imaging.Invert(src) }, oneimage.Invert(), 1, 0.01},
	}
	for _, c := range cases {
		got, err := c.op.Apply(in)
		if err != nil {
			b.Fatalf("%s: %v", c.name, err)
		}
		mustSame(b, c.name, got.Frames[0].Image, c.ref(), c.max, c.mean)
		b.Run("case="+c.name+"/impl=imaging", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				c.ref()
			}
		})
		b.Run("case="+c.name+"/impl=oneimage", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.op.Apply(in); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
