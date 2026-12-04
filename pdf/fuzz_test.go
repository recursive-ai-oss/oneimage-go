package pdf

import (
	"errors"
	"image"
	"testing"

	"recursiveai.org/go/onepdf"

	"recursiveai.org/go/oneimage"
)

// fuzzOptions keeps one fuzz iteration small and fast.
func fuzzOptions() []Option {
	return []Option{
		WithDPI(24),
		oneimage.WithLimits(oneimage.Limits{MaxPixels: 1 << 18, MaxDimension: 1 << 12, MaxFrames: 4, MaxTotalPixels: 1 << 20, MaxFrameBytes: 1 << 20}),
		WithRenderLimits(Limits{MaxFileBytes: 1 << 20, MaxImagePixels: 1 << 18, MaxClipDepth: 64, MaxNesting: 8, MaxDecodedImagePixels: 1 << 20}),
		WithDocumentLimits(onepdf.Limits{MaxOperators: 1 << 14, MaxDecodedStream: 1 << 20, MaxObjects: 1 << 14, MaxImagePixels: 1 << 18, MaxFunctionOps: 1 << 12}),
	}
}

// FuzzRender draws arbitrary bytes as a PDF: no panic, no hang, and an error
// only of the library's own kinds.
func FuzzRender(f *testing.F) {
	f.Add(onePage("[0 0 16 16]", "1 0 0 rg 0 0 8 8 re f 0 0 1 RG 2 w [3 1] 0 d 1 1 m 15 15 l S", ""))
	f.Add(onePage("[0 0 16 16]", "q 0 0 8 16 re W* n 0 1 0 rg 0 0 16 16 re f Q 0 0 0 1 k 4 4 8 8 re f", ""))
	f.Add(rgbImageDoc("/Interpolate true", "11 3 -2 13 2 1"))
	f.Add(rgbImageDoc("", "0.001 0 0 0.001 0 0"))
	f.Add(onePage("[0 0 1e9 1e9]", "1e30 0 0 1e30 0 0 cm 0 0 1 1 re f", ""))
	f.Add(onePage("[0 0 16 16]", "q 0.5 0.5 14 14 re W n q 2 2 12 12 re W n 1 0 0 rg 0 0 16 16 re f Q 0 0 1 rg 0 0 16 16 re f Q", ""))
	f.Add(encryptedDoc())
	f.Add([]byte("%PDF-1.4\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := renderBytes(data, fuzzOptions()...)
		if err != nil {
			var le *oneimage.LimitError
			var fe *oneimage.FormatError
			var ue *oneimage.UnsupportedError
			if errors.As(err, &le) || errors.As(err, &fe) || errors.As(err, &ue) {
				return
			}
			t.Fatalf("unexpected error type %T: %v", err, err)
		}
		// The same bytes give the same pixels.
		img2, err := renderBytes(data, fuzzOptions()...)
		if err != nil || len(img.Frames) != len(img2.Frames) {
			t.Fatalf("second render: %v", err)
		}
		for i := range img.Frames {
			a, _ := img.Frames[i].Pixmap()
			b, _ := img2.Frames[i].Pixmap()
			if string(a.Pix8) != string(b.Pix8) {
				t.Fatalf("frame %d differs between two renders", i)
			}
		}
		// A region of the first page is its crop of the page, to within a level.
		first, _ := img.Frames[0].Pixmap()
		r := image.Rect(first.Rect.Dx()/4, first.Rect.Dy()/4, first.Rect.Dx()/4+first.Rect.Dx()/2+1, first.Rect.Dy()/4+first.Rect.Dy()/2+1).Intersect(first.Rect)
		if d, err := Open(data, fuzzOptions()...); err == nil {
			defer d.Close()
			if reg, err := d.RenderRegion(0, r); err == nil && !r.Empty() {
				if _, worst := diffSamples(cropOf(first, r), cropOf(reg, reg.Rect)); worst > 1 && d.NumFrames() > 0 {
					t.Fatalf("region %v differs from the crop by %d levels", r, worst)
				}
			}
		}
	})
}
