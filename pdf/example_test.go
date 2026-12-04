package pdf_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/pdf"
)

// A one-page document: a 16 by 8 point page with a red square at the left and
// a small blue one beside it.
const examplePDF = "%PDF-1.4\n" +
	"1 0 obj\n<< /Length 30 >>\nstream\n1 0 0 rg 0 0 8 8 re f 0 0 1 rg 8 0 4 4 re f\nendstream\nendobj\n" +
	"2 0 obj\n<< /Type /Page /Parent 3 0 R /MediaBox [0 0 16 8] /Contents 1 0 R >>\nendobj\n" +
	"3 0 obj\n<< /Type /Pages /Kids [2 0 R] /Count 1 >>\nendobj\n" +
	"4 0 obj\n<< /Type /Catalog /Pages 3 0 R >>\nendobj\n" +
	"trailer\n<< /Size 5 /Root 4 0 R >>\n%%EOF\n"

// pagesPDF builds a document with one page per colour: page i is 8*(i+1)
// points wide and 8 high and filled with the colour operator colours[i]. A
// file without a cross-reference table is read by repair, which is all these
// examples need.
func pagesPDF(colours ...string) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	var kids []string
	for i, c := range colours {
		content := fmt.Sprintf("%s 0 0 %d 8 re f", c, 8*(i+1))
		fmt.Fprintf(&b, "%d 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", 10+2*i, len(content), content)
		fmt.Fprintf(&b, "%d 0 obj\n<< /Type /Page /Parent 3 0 R /MediaBox [0 0 %d 8] /Contents %d 0 R >>\nendobj\n", 11+2*i, 8*(i+1), 10+2*i)
		kids = append(kids, fmt.Sprintf("%d 0 R", 11+2*i))
	}
	fmt.Fprintf(&b, "3 0 obj\n<< /Type /Pages /Kids [%s] /Count %d >>\nendobj\n", strings.Join(kids, " "), len(colours))
	b.WriteString("4 0 obj\n<< /Type /Catalog /Pages 3 0 R >>\nendobj\ntrailer\n<< /Size 40 /Root 4 0 R >>\n%%EOF\n")
	return []byte(b.String())
}

// Render opens a file and draws every page; the options set the resolution,
// the box and the colour the page is drawn on. A transparent background gives
// the content alone.
func ExampleRender() {
	img, err := pdf.Render(strings.NewReader(examplePDF), pdf.WithDPI(72), pdf.WithBackground(color.NRGBA{}))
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

// RenderContext stops when its context is done.
func ExampleRenderContext() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := pdf.RenderContext(ctx, strings.NewReader(examplePDF))
	fmt.Println(err)
	// Output: context canceled
}

// RenderPage is the one-liner: page 0 at 144 dpi, twice the size of the page
// in points.
func ExampleRenderPage() {
	pm, err := pdf.RenderPage(strings.NewReader(examplePDF), 0, pdf.WithDPI(144))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(pm.Rect.Dx(), pm.Rect.Dy(), pm.Pix8[4*(8*pm.Stride/4+4):][:4])
	// Output: 32 16 [255 0 0 255]
}

// Open a document once to draw several pages from it, or to look at them
// before drawing.
func ExampleOpen() {
	d, err := pdf.Open([]byte(examplePDF), pdf.WithDPI(72))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer d.Close()
	fmt.Println(d.NumPages(), d.NumFrames())
	// Output: 1 1
}

// OpenReaderAt reads a file where it is, through an io.ReaderAt such as an
// *os.File, without copying it into memory.
func ExampleOpenReaderAt() {
	data := []byte(examplePDF)
	d, err := pdf.OpenReaderAt(bytes.NewReader(data), int64(len(data)), pdf.WithDPI(72))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer d.Close()
	pm, _ := d.RenderPage(0)
	fmt.Println(pm.Rect.Dx(), pm.Rect.Dy())
	// Output: 16 8
}

// Identify reads the page sizes without drawing.
func ExampleIdentify() {
	info, err := pdf.Identify(bytes.NewReader(pagesPDF("1 0 0 rg", "0 1 0 rg")), pdf.WithDPI(72))
	fmt.Println(info.Format, info.NumFrames, info.FrameInfo[0].Width, info.FrameInfo[1].Width, err)
	// Output: pdf 2 8 16 <nil>
}

// IsPDF looks for the header in the first kilobyte.
func ExampleIsPDF() {
	fmt.Println(pdf.IsPDF([]byte("%PDF-1.7\n")), pdf.IsPDF([]byte("GIF89a")))
	// Output: true false
}

// Importing the package registers the format, so a PDF is read like any image.
func ExampleFormat() {
	info, err := oneimage.IdentifyBytes([]byte(examplePDF))
	fmt.Println(info.Format, info.Width, info.Height, info.NumFrames, err)
	// Output: pdf 33 17 1 <nil>
}

// PageSize takes a file index, whatever the page selection is.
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

// Frames yields the selected pages one at a time, each drawn when asked for.
func ExampleDocument_Frames() {
	d, _ := pdf.Open([]byte(examplePDF), pdf.WithDPI(36))
	defer d.Close()
	for pm, err := range d.Frames() {
		fmt.Println(pm.Rect.Dx(), pm.Rect.Dy(), err)
	}
	// Output: 8 4 <nil>
}

// FramesContext is Frames that stops when its context is done.
func ExampleDocument_FramesContext() {
	d, _ := pdf.Open([]byte(examplePDF))
	defer d.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, err := range d.FramesContext(ctx) {
		fmt.Println(err)
	}
	// Output: context canceled
}

// Render draws the selected pages as the frames of one image; several pages
// are drawn at once and the frames stay in page order.
func ExampleDocument_Render() {
	d, _ := pdf.Open(pagesPDF("1 0 0 rg", "0 1 0 rg", "0 0 1 rg"), pdf.WithDPI(72), oneimage.WithParallelism(3))
	defer d.Close()
	img, err := d.Render()
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, f := range img.Frames {
		fmt.Println(f.Image.Bounds().Dx(), f.Image.Bounds().Dy())
	}
	// Output:
	// 8 8
	// 16 8
	// 24 8
}

// RenderPage draws one page of an open document.
func ExampleDocument_RenderPage() {
	d, _ := pdf.Open(pagesPDF("1 0 0 rg", "0 1 0 rg"), pdf.WithDPI(72))
	defer d.Close()
	pm, _ := d.RenderPage(1)
	fmt.Println(pm.Rect.Dx(), pm.Pix8[0:4])
	_, err := d.RenderPage(5)
	fmt.Println(err)
	// Output:
	// 16 [0 255 0 255]
	// oneimage: invalid request: page index 5 of a document with 2 pages
}

// RenderRegion draws a tile of a page: the same pixels as that part of the
// whole render, at the cost of the tile.
func ExampleDocument_RenderRegion() {
	d, _ := pdf.Open([]byte(examplePDF), pdf.WithDPI(72))
	defer d.Close()
	tile, err := d.RenderRegion(0, image.Rect(6, 2, 10, 6))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(tile.Rect, tile.Pix8[0:4], tile.Pix8[4*3:4*3+4])
	// Output: (0,0)-(4,4) [255 0 0 255] [255 255 255 255]
}

// Limits stop a hostile file from costing more than the caller allows.
func ExampleLimits() {
	_, err := pdf.Render(strings.NewReader(examplePDF), pdf.WithRenderLimits(pdf.Limits{MaxFileBytes: 64}))
	fmt.Println(err)
	// Output: oneimage: pdf: file size in bytes 332 exceeds the limit of 64
}

// WithPages selects the frames: here the second page only.
func ExampleWithPages() {
	img, err := pdf.Render(bytes.NewReader(pagesPDF("1 0 0 rg", "0 1 0 rg", "0 0 1 rg")), pdf.WithDPI(72), pdf.WithPages(1, 1))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(img.Frames), img.Width(), img.Height())
	// Output: 1 16 8
}

// WithRenderSize draws a page at an exact pixel size; one zero side keeps the
// aspect ratio.
func ExampleWithRenderSize() {
	pm, _ := pdf.RenderPage(strings.NewReader(examplePDF), 0, pdf.WithRenderSize(64, 0))
	fmt.Println(pm.Rect.Dx(), pm.Rect.Dy())
	// Output: 64 32
}

// WithBox picks the page box that is drawn.
func ExampleWithBox() {
	const doc = "%PDF-1.4\n" +
		"1 0 obj\n<< /Length 20 >>\nstream\n1 0 0 rg 0 0 16 16 re f\nendstream\nendobj\n" +
		"2 0 obj\n<< /Type /Page /Parent 3 0 R /MediaBox [0 0 16 16] /CropBox [4 4 12 12] /Contents 1 0 R >>\nendobj\n" +
		"3 0 obj\n<< /Type /Pages /Kids [2 0 R] /Count 1 >>\nendobj\n" +
		"4 0 obj\n<< /Type /Catalog /Pages 3 0 R >>\nendobj\ntrailer\n<< /Size 5 /Root 4 0 R >>\n%%EOF\n"
	for _, b := range []pdf.Box{pdf.CropBox, pdf.MediaBox} {
		pm, _ := pdf.RenderPage(strings.NewReader(doc), 0, pdf.WithDPI(72), pdf.WithBox(b))
		fmt.Println(b, pm.Rect.Dx(), pm.Rect.Dy())
	}
	// Output:
	// crop-box 8 8
	// media-box 16 16
}

// WithBackground sets the colour the page is drawn on.
func ExampleWithBackground() {
	const blank = "%PDF-1.4\n2 0 obj\n<< /Type /Page /Parent 3 0 R /MediaBox [0 0 4 4] >>\nendobj\n" +
		"3 0 obj\n<< /Type /Pages /Kids [2 0 R] /Count 1 >>\nendobj\n4 0 obj\n<< /Type /Catalog /Pages 3 0 R >>\nendobj\ntrailer\n<< /Size 5 /Root 4 0 R >>\n%%EOF\n"
	pm, _ := pdf.RenderPage(strings.NewReader(blank), 0, pdf.WithDPI(72), pdf.WithBackground(color.NRGBA{R: 10, G: 20, B: 30, A: 255}))
	fmt.Println(pm.Pix8[0:4])
	// Output: [10 20 30 255]
}

// WithFontProvider(nil) switches the substitute fonts off: text in a font the
// file does not embed keeps its place but draws nothing.
func ExampleWithFontProvider() {
	const doc = "%PDF-1.4\n" +
		"1 0 obj\n<< /Length 40 >>\nstream\nBT /F1 12 Tf 1 2 Td (Hi) Tj ET\nendstream\nendobj\n" +
		"2 0 obj\n<< /Type /Page /Parent 3 0 R /MediaBox [0 0 24 16] /Contents 1 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> >>\nendobj\n" +
		"3 0 obj\n<< /Type /Pages /Kids [2 0 R] /Count 1 >>\nendobj\n" +
		"4 0 obj\n<< /Type /Catalog /Pages 3 0 R >>\nendobj\ntrailer\n<< /Size 5 /Root 4 0 R >>\n%%EOF\n"
	ink := func(opts ...pdf.Option) int {
		pm, _ := pdf.RenderPage(strings.NewReader(doc), 0, append([]pdf.Option{pdf.WithDPI(72)}, opts...)...)
		n := 0
		for i := 0; i < len(pm.Pix8); i += 4 {
			if pm.Pix8[i] != 255 {
				n++
			}
		}
		return n
	}
	fmt.Println(ink() > 0, ink(pdf.WithFontProvider(nil)) == 0)
	// Output: true true
}

// Names of the enumerations round-trip through text.
func ExampleParseBox() {
	b, err := pdf.ParseBox("Trim-Box")
	fmt.Println(b, err)
	_, err = pdf.ParseBox("outer-box")
	fmt.Println(err)
	// Output:
	// trim-box <nil>
	// oneimage: invalid request: unknown box "outer-box"
}

// ParseAnnotations reads what Annotations.String writes.
func ExampleParseAnnotations() {
	a, err := pdf.ParseAnnotations("print")
	fmt.Println(a == pdf.AnnotationsPrint, err)
	// Output: true <nil>
}

// WithDPI sets the resolution: a page of 16 by 8 points is 32 by 16 pixels at
// 144 dpi.
func ExampleWithDPI() {
	img, _ := pdf.Render(strings.NewReader(examplePDF), pdf.WithDPI(144))
	fmt.Println(img.Width(), img.Height())
	// Output: 32 16
}

// squarePDF has a square annotation with no appearance stream: a red outline
// the reader can generate.
const squarePDF = "%PDF-1.4\n" +
	"1 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 16 16] /Annots [4 0 R] >>\nendobj\n" +
	"2 0 obj\n<< /Type /Pages /Kids [1 0 R] /Count 1 >>\nendobj\n" +
	"3 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
	"4 0 obj\n<< /Type /Annot /Subtype /Square /Rect [2 2 14 14] /C [1 0 0] /F 4 >>\nendobj\n" +
	"trailer\n<< /Size 5 /Root 3 0 R >>\n%%EOF\n"

// inkCount counts the pixels of the first page that are not opaque white.
func inkCount(doc string, opts ...pdf.Option) int {
	pm, err := pdf.RenderPage(strings.NewReader(doc), 0, append([]pdf.Option{pdf.WithDPI(72)}, opts...)...)
	if err != nil {
		return -1
	}
	n := 0
	for i := 0; i < len(pm.Pix8); i += 4 {
		if pm.Pix8[i] != 255 || pm.Pix8[i+1] != 255 || pm.Pix8[i+2] != 255 {
			n++
		}
	}
	return n
}

// WithAnnotations chooses which annotations are drawn: the page content alone
// has none.
func ExampleWithAnnotations() {
	fmt.Println(inkCount(squarePDF) > 0, inkCount(squarePDF, pdf.WithAnnotations(pdf.AnnotationsNone)))
	// Output: true 0
}

// WithGeneratedAppearances(false) draws annotations only as the file stores
// them: a square without an appearance stream shows nothing.
func ExampleWithGeneratedAppearances() {
	fmt.Println(inkCount(squarePDF) > 0, inkCount(squarePDF, pdf.WithGeneratedAppearances(false)))
	// Output: true 0
}

// WithDocumentLimits bounds what the reader may parse and run; a limit the
// file passes is an error matching oneimage.ErrLimit.
func ExampleWithDocumentLimits() {
	_, err := pdf.Render(strings.NewReader(examplePDF), pdf.WithDocumentLimits(pdf.DocumentLimits{MaxOperators: 1}))
	fmt.Println(errors.Is(err, oneimage.ErrLimit))
	// Output: true
}

// OpenReader reads the file from any io.Reader.
func ExampleOpenReader() {
	d, err := pdf.OpenReader(strings.NewReader(examplePDF), pdf.WithDPI(72))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer d.Close()
	w, h, _ := d.PageSize(0)
	fmt.Println(w, h)
	// Output: 16 8
}

// WithRenderLimits sets what one page may cost to draw.
func ExampleWithRenderLimits() {
	_, err := pdf.Render(strings.NewReader(examplePDF), pdf.WithRenderLimits(pdf.Limits{MaxFileBytes: 64}))
	fmt.Println(errors.Is(err, oneimage.ErrLimit))
	// Output: true
}

// DefaultLimits lists what a page may cost by default.
func ExampleDefaultLimits() {
	l := pdf.DefaultLimits()
	fmt.Println(l.MaxNesting, l.MaxClipDepth)
	// Output: 24 4096
}

// UnrestrictedLimits turns every render limit off, for files that are trusted.
func ExampleUnrestrictedLimits() {
	l := pdf.UnrestrictedLimits()
	fmt.Println(l.MaxNesting < 0, l.MaxFileBytes < 0)
	// Output: true true
}
