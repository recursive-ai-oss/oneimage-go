package oneimage

import (
	"image"
	"image/color"
	"testing"
)

// FuzzOps feeds arbitrary parameters to the operations: none may panic, and
// anything allowed must stay inside the limits.
func FuzzOps(f *testing.F) {
	f.Add(10, 7, 3, 2, 1.5, 0.2, uint8(1), uint8(3), uint8(2))
	f.Add(-1, 1<<30, 0, 0, 1e300, -1e-300, uint8(9), uint8(14), uint8(0))
	f.Add(1<<62, 1<<62, -1<<62, 5, 0.0, 0.0, uint8(0), uint8(0), uint8(7))
	src := NewImage(opTestPixmap(9, 6, NRGBA8, 13))
	lim := WithOpLimits(Limits{MaxDimension: 512, MaxPixels: 1 << 18, MaxFrames: 4, MaxTotalPixels: 1 << 20})
	f.Fuzz(func(t *testing.T, a, b, c, d int, x, y float64, filter, fit, edge uint8) {
		opts := []OpOption{lim, WithFilter(Filter(filter % 16)), WithFit(Fit(fit % 8)), WithEdge(Edge(edge % 5)), WithBackground(color.NRGBA{1, 2, 3, 4}),
			WithAnchor(Anchor(edge % 11)), WithUpscale(a%2 == 0)}
		ops := []Op{
			Resize(a, b, opts...), ThumbnailOp(c, d, opts...), ResizeInto(a, b, c, d, a, b, opts...),
			Crop(image.Rect(a, b, c, d)), Pad(a, b, c, d, opts...), Rotate(x, opts...), Affine(Matrix3x2{x, y, y, x, float64(a), float64(b)}, opts...),
			Perspective(Matrix{x, y, float64(a), y, x, float64(b), y, x, 1}, opts...), PerspectiveCorners([4]Vec2{{x, y}, {float64(a), y}, {float64(a), float64(b)}, {x, float64(b)}}, opts...),
			Trim(a, opts...), EntropyCrop(x), Reorient(a), Flip(Axis(edge % 3)),
		}
		for _, op := range ops {
			out, err := op.Apply(src)
			if err == nil && (out.Width() > 512*4 || out.Height() > 512*4) {
				t.Fatalf("%s: result %dx%d beyond the limits", FormatOp(op), out.Width(), out.Height())
			}
		}
	})
}
