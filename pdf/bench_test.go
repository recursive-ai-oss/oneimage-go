package pdf

import (
	"fmt"
	"strings"
	"testing"
)

// pageWithShapes is a letter-size page of rectangles, strokes and a clip.
func pageWithShapes() []byte {
	var sb strings.Builder
	for i := 0; i < 600; i++ {
		x, y := float64(i%30)*20, float64(i/30)*38
		fmt.Fprintf(&sb, "%.2f %.2f %.2f rg %.1f %.1f 14 30 re f ", float64(i%7)/7, float64(i%5)/5, float64(i%3)/3, x, y)
		fmt.Fprintf(&sb, "0 0 0 RG 0.5 w %.1f %.1f 14 30 re S ", x, y)
	}
	sb.WriteString("q 100 100 400 500 re W n 0 0 1 rg 50 50 500 650 re f Q")
	return onePage("[0 0 612 792]", sb.String(), "")
}

// BenchmarkRenderPage draws one page of 600 shapes at 150 dpi.
func BenchmarkRenderPage(b *testing.B) {
	doc := pageWithShapes()
	if _, err := renderBytes(doc); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := renderBytes(doc); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRenderImage draws a large image page: reduction and sampling.
func BenchmarkRenderImage(b *testing.B) {
	var db docBuilder
	const n = 1024
	pix := make([]byte, 3*n*n)
	for i := range pix {
		pix[i] = byte(i * 7)
	}
	im := db.stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8", n, n), pix)
	db.page("[0 0 612 792]", "500 0 0 600 50 100 cm /Im Do", fmt.Sprintf("/XObject << /Im %d 0 R >>", im), "")
	doc := db.bytes()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := renderBytes(doc); err != nil {
			b.Fatal(err)
		}
	}
}
