package oneimage_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"

	"recursiveai.org/go/oneimage"
)

func opExampleImage(w, h int) *oneimage.Image {
	p := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.NRGBA8)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p.Set(x, y, color.NRGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 128, A: 255})
		}
	}
	return oneimage.NewImage(p)
}

// Operations are values that apply to every frame of an image; Apply runs a
// chain of them.
func ExampleApply() {
	img := opExampleImage(64, 48)
	out, err := oneimage.Apply(img,
		oneimage.Resize(32, 32),  // contain: 32x24
		oneimage.Rotate(90),      // exact quarter turn: 24x32
		oneimage.Pad(4, 4, 4, 4), // transparent border
		oneimage.Crop(image.Rect(0, 0, 20, 20)))
	if err != nil {
		panic(err)
	}
	fmt.Println(out.Width(), out.Height())
	// Output: 20 20
}

// Resize fits an image into a box; the fit decides what happens to the
// aspect ratio.
func ExampleResize() {
	img := opExampleImage(64, 48)
	for _, fit := range []oneimage.Fit{oneimage.FitContain, oneimage.FitCover, oneimage.FitStretch, oneimage.FitPad} {
		out, err := img.Apply(oneimage.Resize(60, 33, oneimage.WithFit(fit)))
		if err != nil {
			panic(err)
		}
		fmt.Println(fit, out.Width(), out.Height())
	}
	// Output:
	// contain 44 33
	// cover 60 33
	// stretch 60 33
	// pad 60 33
}

// A width or a height alone keeps the aspect ratio.
func ExampleResizeSize() {
	w, h, _ := oneimage.ResizeSize(64, 48, 25, 0, oneimage.FitContain, true)
	fmt.Println(w, h)
	// Output: 25 19
}

// Rotate turns clockwise; angles that are not a multiple of 90 resample and,
// by default, grow the canvas to hold the whole result.
func ExampleRotate() {
	img := opExampleImage(40, 30)
	exact, _ := img.Apply(oneimage.Rotate(270))
	free, _ := img.Apply(oneimage.Rotate(15, oneimage.WithBackground(color.NRGBA{255, 255, 255, 255})))
	fixed, _ := img.Apply(oneimage.Rotate(15, oneimage.WithExpand(false)))
	fmt.Println(exact.Width(), exact.Height())
	fmt.Println(free.Width(), free.Height())
	fmt.Println(fixed.Width(), fixed.Height())
	// Output:
	// 30 40
	// 47 40
	// 40 30
}

// Perspective maps the image's corners onto a quadrilateral.
func ExamplePerspectiveCorners() {
	img := opExampleImage(40, 30)
	out, err := img.Apply(oneimage.PerspectiveCorners([4]oneimage.PointF{{X: 8, Y: 2}, {X: 44, Y: 10}, {X: 38, Y: 36}, {X: 0, Y: 28}}))
	if err != nil {
		panic(err)
	}
	fmt.Println(out.Width(), out.Height())
	// Output: 44 34
}

// A MatrixBuilder composes steps that depend on the image size, such as a
// rotation about its centre.
func ExampleMatrixBuilder() {
	b := (&oneimage.MatrixBuilder{}).AppendRotationDegrees(25).AppendTranslation(5, 0)
	m, _ := b.Matrix(40, 30)
	x, y, _ := m.Point(20, 15) // the centre only moves by the translation
	fmt.Printf("%.1f %.1f\n", x, y)
	// Output: 25.0 15.0
}

// Describe lists the operation graph, last operation first.
func ExampleDescribe() {
	img := opExampleImage(40, 30)
	lines, _ := oneimage.Describe(img, oneimage.Crop(image.Rect(0, 0, 20, 20)), oneimage.Flip(oneimage.FlipVertical))
	for _, l := range lines {
		fmt.Println(l)
	}
	// Output:
	// flip(axis=vertical) -> 20x20
	//   crop(x=0, y=0, width=20, height=20) -> 20x20
	//     decode(format=none, frames=1) -> 40x30
}

// Thumbnail decodes, turns the image upright, scales it into the box without
// enlarging, and keeps only the colour profile of the metadata.
func ExampleThumbnail() {
	var buf bytes.Buffer
	if err := oneimage.EncodePNG(&buf, opExampleImage(400, 300), nil); err != nil {
		panic(err)
	}
	th, err := oneimage.Thumbnail(&buf, 100, 100)
	if err != nil {
		panic(err)
	}
	fmt.Println(th.Width(), th.Height())
	// Output: 100 75
}
