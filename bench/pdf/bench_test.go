package pdfbench

import (
	"bytes"
	"fmt"
	"os"
	"testing"

	"github.com/richardwilkes/pdfview"

	"recursiveai.org/go/oneimage/pdf"
)

const dpi = 150

type page struct {
	name string
	data []byte
	// meanBound and farBound limit the difference between the two renderers:
	// the mean absolute channel error over the page on white, and the share of
	// pixels with any channel off by more than 64. Antialiasing, glyph
	// rasterisation and gradient stepping differ between engines; a missing
	// shape, glyph or image does not fit inside the bounds.
	meanBound, farBound float64
	// inkMin is the least share of non-white pixels a correct drawing has, so
	// two blank pages never pass as agreeing.
	inkMin float64
}

func pages(tb testing.TB) []page {
	tb.Helper()
	font, err := os.ReadFile("../../text/testdata/fonts/noto/NotoSans-Subset-Regular.ttf")
	if err != nil {
		tb.Fatal(err)
	}
	text, err := Text(font)
	if err != nil {
		tb.Fatal(err)
	}
	img, err := Image()
	if err != nil {
		tb.Fatal(err)
	}
	return []page{
		{"vector", Vector(), 4, 0.04, 0.5},
		{"text", text, 3, 0.03, 0.03},
		{"image", img, 3, 0.02, 0.2},
	}
}

// ours renders page 1 at 150 dpi on white and returns RGBA bytes.
func ours(data []byte) (w, h int, pix []byte, err error) {
	pm, err := pdf.RenderPage(bytes.NewReader(data), 0, pdf.WithDPI(dpi))
	if err != nil {
		return 0, 0, nil, err
	}
	return pm.Rect.Dx(), pm.Rect.Dy(), pm.Pix8, nil
}

// theirs renders the same page with pdfview, whose background is transparent;
// it is returned straight-alpha NRGBA and flattened on white by the caller.
func theirs(data []byte) (w, h int, pix []byte, err error) {
	doc, err := pdfview.New(data, 0)
	if err != nil {
		return 0, 0, nil, err
	}
	defer doc.Release()
	doc.SetStemDarkening(false) // plain area coverage, as ours
	p, err := doc.RenderPage(0, dpi, 0, "")
	if err != nil {
		return 0, 0, nil, err
	}
	return p.Image.Rect.Dx(), p.Image.Rect.Dy(), p.Image.Pix, nil
}

// onWhite flattens straight-alpha RGBA on white.
func onWhite(pix []byte) []byte {
	out := make([]byte, len(pix))
	for i := 0; i+3 < len(pix); i += 4 {
		a := int(pix[i+3])
		for c := 0; c < 3; c++ {
			out[i+c] = byte((int(pix[i+c])*a + 255*(255-a) + 127) / 255)
		}
		out[i+3] = 255
	}
	return out
}

// inkShare is the share of pixels that are not white.
func inkShare(pix []byte) float64 {
	n := 0
	for i := 0; i+3 < len(pix); i += 4 {
		if pix[i] != 255 || pix[i+1] != 255 || pix[i+2] != 255 {
			n++
		}
	}
	return float64(n) / float64(len(pix)/4)
}

// compare returns the mean absolute channel error and the share of pixels
// with a channel off by more than 64.
func compare(a, b []byte) (mean, far float64) {
	var sum, n, bad int
	for i := 0; i+3 < len(a); i += 4 {
		worst := 0
		for c := 0; c < 3; c++ {
			d := int(a[i+c]) - int(b[i+c])
			if d < 0 {
				d = -d
			}
			sum += d
			worst = max(worst, d)
		}
		if worst > 64 {
			bad++
		}
		n++
	}
	return float64(sum) / float64(3*n), float64(bad) / float64(n)
}

// TestPagesAgree is the correctness check the timing rows rely on: both
// engines draw the same page size and the pages stay within the bounds.
func TestPagesAgree(t *testing.T) {
	for _, p := range pages(t) {
		w1, h1, a, err := ours(p.data)
		if err != nil {
			t.Fatalf("%s: oneimage: %v", p.name, err)
		}
		w2, h2, b, err := theirs(p.data)
		if err != nil {
			t.Fatalf("%s: pdfview: %v", p.name, err)
		}
		if w1 != w2 || h1 != h2 {
			t.Fatalf("%s: sizes differ: %dx%d against %dx%d", p.name, w1, h1, w2, h2)
		}
		for name, pix := range map[string][]byte{"oneimage": onWhite(a), "pdfview": onWhite(b)} {
			if ink := inkShare(pix); ink < p.inkMin {
				t.Fatalf("%s: %s drew only %.4f non-white pixels (want at least %.2f)", p.name, name, ink, p.inkMin)
			}
		}
		mean, far := compare(onWhite(a), onWhite(b))
		t.Logf("%s: %dx%d mean error %.3f, %.4f of pixels far", p.name, w1, h1, mean, far)
		if mean > p.meanBound || far > p.farBound {
			t.Errorf("%s: mean error %.3f (bound %.3f), far share %.4f (bound %.4f)", p.name, mean, p.meanBound, far, p.farBound)
		}
	}
}

// BenchmarkPDFRender times bytes to pixels for page 1 at 150 dpi, parse
// included, against pdfview. The pages agree first (TestPagesAgree runs
// beforehand in the same process).
func BenchmarkPDFRender(b *testing.B) {
	for _, p := range pages(b) {
		if _, _, _, err := ours(p.data); err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprintf("page=%s/impl=oneimage", p.name), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, _, _, err := ours(p.data); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("page=%s/impl=pdfview", p.name), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, _, _, err := theirs(p.data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
