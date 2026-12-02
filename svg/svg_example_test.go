package svg_test

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"recursiveai.org/go/oneimage/svg"
)

// Render a document at a chosen size. The drawing is rasterised at that size,
// so a small thumbnail costs no more than its pixels.
func ExampleRender() {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
  <rect width="10" height="10" fill="#fff"/>
  <circle cx="5" cy="5" r="4" fill="#e22"/>
</svg>`
	pm, err := svg.Render([]byte(doc), 20, 20)
	if err != nil {
		fmt.Println(err)
		return
	}
	i := (10*pm.Stride + 10*4)
	fmt.Println(pm.Rect.Dx(), pm.Rect.Dy(), pm.Pix8[i:i+4])
	// Output: 20 20 [238 34 34 255]
}

// Parse once, then render the same document at several sizes or only a region
// of one; the region's pixels equal that part of the whole render.
func ExampleDocument_RenderRegion() {
	d, err := svg.Parse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="50">
  <rect width="50" height="50" fill="#00f"/>
</svg>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	w, h := d.PixelSize()
	part, err := d.RenderRegion(w*4, h*4, image.Rect(150, 0, 250, 50))
	if err != nil {
		fmt.Println(err)
		return
	}
	// The blue square covers the left half of the region.
	fmt.Println(w, h, part.Pix8[0:4], part.Pix8[4*99:4*99+4])
	// Output: 100 50 [0 0 255 255] [0 0 0 0]
}

// Identify reads only the root element, so asking for the size of a large
// document costs almost nothing.
func ExampleIdentify() {
	info, err := svg.Identify([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="3cm" height="1in"/>`))
	fmt.Println(info.Width, info.Height, err)
	// Output: 114 96 <nil>
}

// One zero side follows the aspect ratio; WithBackground fills what the
// document leaves transparent.
func ExampleRender_oneSide() {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="20" height="20" fill="blue"/></svg>`
	pm, err := svg.Render([]byte(doc), 100, 0, svg.WithBackground(color.White))
	if err != nil {
		fmt.Println(err)
		return
	}
	b := pm.Bounds()
	fmt.Println(b.Dx(), b.Dy(), pm.Pix8[0:4], pm.Pix8[4*99:4*99+4])
	// Output: 100 50 [0 0 255 255] [255 255 255 255]
}

// Read takes any reader; the document is bounded by Limits.MaxDocumentBytes.
func ExampleRead() {
	d, err := svg.Read(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="6"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	w, h := d.PixelSize()
	fmt.Println(w, h)
	// Output: 8 6
}
