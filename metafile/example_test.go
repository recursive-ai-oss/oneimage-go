package metafile

import (
	"fmt"

	"recursiveai.org/go/oneimage"
)

// Render a metafile at a chosen size: the picture is stretched over it.
func ExampleDocument_Render() {
	doc, err := Parse(testEMF(400, 300))
	if err != nil {
		fmt.Println(err)
		return
	}
	pm, err := doc.Render(WithRenderSize(64, 48), WithAntialiasing(false))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(pm.Rect.Dx(), pm.Rect.Dy(), pm.At(32, 24))
	// Output: 64 48 {255 0 0 255}
}

// Walk the drawing commands without rendering.
func ExampleDocument_All() {
	doc, err := Parse(testEMF(400, 300))
	if err != nil {
		fmt.Println(err)
		return
	}
	for c := range doc.All() {
		switch c := c.(type) {
		case FillPath:
			fmt.Printf("fill %s %v\n", c.Paint.PaintType(), c.Path.Bounds())
		}
	}
	// Output: fill solid {0 0 401 301}
}

// Metafiles decode through the ordinary image API once this package is
// imported; the natural size follows the header's frame and reference device.
func ExampleEMFFormat() {
	img, err := oneimage.DecodeBytes(testEMF(3200, 2400))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(img.Format, img.Width(), img.Height())
	// Output: emf 1024 768
}

// A path builder with a bound on its points.
func ExampleNewOutlineBuilder() {
	p, err := NewOutlineBuilder().MoveTo(pt(0, 0)).LineTo(pt(10, 0)).LineTo(pt(10, 5)).Close().Build()
	fmt.Println(p.SVG(), err)
	// Output: M 0 0 L 10 0 L 10 5 Z <nil>
}
