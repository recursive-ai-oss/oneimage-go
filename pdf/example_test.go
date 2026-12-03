package pdf_test

import (
	"bytes"
	"context"
	"fmt"
	"image/color"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/pdf"
)

// A one-page document: a 16 by 8 point page with a red square at the left.
const examplePDF = "%PDF-1.4\n" +
	"1 0 obj\n<< /Length 30 >>\nstream\n1 0 0 rg 0 0 8 8 re f 0 0 1 rg 8 0 4 4 re f\nendstream\nendobj\n" +
	"2 0 obj\n<< /Type /Page /Parent 3 0 R /MediaBox [0 0 16 8] /Contents 1 0 R >>\nendobj\n" +
	"3 0 obj\n<< /Type /Pages /Kids [2 0 R] /Count 1 >>\nendobj\n" +
	"4 0 obj\n<< /Type /Catalog /Pages 3 0 R >>\nendobj\n" +
	"trailer\n<< /Size 5 /Root 4 0 R >>\n%%EOF\n"

// RenderPage is the one-liner: page 0 at 144 dpi, twice the size of the page
// in points.
func ExampleRenderPage() {
	pm, err := pdf.RenderPage(bytes.NewReader([]byte(examplePDF)), 0, 144)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(pm.Rect.Dx(), pm.Rect.Dy(), pm.Pix8[4*(8*pm.Stride/4+4):][:4])
	// Output: 32 16 [255 0 0 255]
}

// Render draws every page; the options set the resolution, the box and the
// colour the page is drawn on. A transparent background gives the content alone.
func ExampleRender() {
	img, err := pdf.Render([]byte(examplePDF), pdf.WithDPI(72), pdf.WithBackground(color.NRGBA{}))
	if err != nil {
		fmt.Println(err)
		return
	}
	pm, _ := img.Frames[0].Pixmap()
	fmt.Println(len(img.Frames), pm.Rect.Dx(), pm.Rect.Dy())
	fmt.Println(pm.Pix8[0:4], pm.Pix8[4*15:4*15+4])
	// Output:
	// 1 16 8
	// [255 0 0 255] [0 0 0 0]
}

// Importing the package registers the format, so a PDF is read like any image.
func ExampleFormat() {
	info, err := oneimage.IdentifyBytes([]byte(examplePDF))
	fmt.Println(info.Format, info.Width, info.Height, info.NumFrames, err)
	// Output: pdf 33 17 1 <nil>
}

// Open a document once to look at its pages before drawing them.
func ExampleDocument_PageSize() {
	d, err := pdf.Open([]byte(examplePDF), pdf.WithDPI(72))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer d.Close()
	w, h, _ := d.PageSize(0)
	fmt.Println(d.NumPages(), w, h)
	// Output: 1 16 8
}

// Frames yields the selected pages one at a time.
func ExampleDocument_Frames() {
	d, _ := pdf.Open([]byte(examplePDF), pdf.WithDPI(36))
	defer d.Close()
	for pm, err := range d.Frames(context.Background()) {
		fmt.Println(pm.Rect.Dx(), pm.Rect.Dy(), err)
	}
	// Output: 8 4 <nil>
}

// Limits stop a hostile file from costing more than the caller allows.
func ExampleLimits() {
	_, err := pdf.Render([]byte(examplePDF), pdf.WithLimits(pdf.Limits{MaxFileBytes: 64}))
	fmt.Println(err)
	// Output: oneimage: pdf: file size in bytes 332 exceeds the limit of 64
}
