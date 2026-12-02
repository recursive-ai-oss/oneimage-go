package oneimage_test

import (
	"fmt"
	"image"
	"image/color"

	"recursiveai.org/go/oneimage"
)

func toneExampleImage() *oneimage.Image {
	p := oneimage.NewPixmap(image.Rect(0, 0, 4, 4), oneimage.NRGBA8)
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			p.Set(x, y, color.NRGBA{R: uint8(60 * x), G: uint8(60 * y), B: 100, A: 255})
		}
	}
	return oneimage.NewImage(p)
}

// Consecutive curve operations fuse into one table pass.
func ExampleBrightnessContrast() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.BrightnessContrast(0.1, 0), oneimage.Invert())
	fmt.Println(out.At(0, 0))
	// Output: {229 229 129 255}
}

func ExampleGamma() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Gamma(2))
	fmt.Println(out.At(2, 0))
	// Output: {175 0 160 255}
}

func ExampleLevels() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Levels(0, 0.5, 1, 0, 1, oneimage.WithChannel(oneimage.ChannelRed)))
	fmt.Println(out.At(3, 0))
	// Output: {255 0 100 255}
}

func ExampleCurves() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Curves([]oneimage.PointF{{X: 0, Y: 0}, {X: 1, Y: 0.5}}))
	fmt.Println(out.At(1, 0))
	// Output: {30 0 50 255}
}

func ExampleThreshold() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Threshold(0.3))
	fmt.Println(out.At(0, 0), out.At(3, 3))
	// Output: {0 0 0 255} {255 255 255 255}
}

func ExampleGrayscale() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Grayscale(oneimage.WithLinear(false), oneimage.WithGrayFormat(true)))
	fmt.Println(out.ColorModel() == oneimage.NewImage(oneimage.NewPixmap(image.Rect(0, 0, 1, 1), oneimage.GrayAlpha8)).ColorModel(), out.At(0, 0))
	// Output: true {7 7 7 255}
}

func ExampleSepia() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Sepia(1))
	fmt.Println(out.At(0, 0))
	// Output: {19 17 13 255}
}

func ExampleColorMatrix_Then() {
	m := oneimage.ColorMatrixSepia(1).Then(oneimage.ColorMatrixOpacity(0.5))
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.ApplyColorMatrix(m))
	fmt.Println(m.IsIdentity(), out.At(0, 0))
	// Output: false {19 17 13 128}
}

func ExampleSplitChannels() {
	parts, _ := oneimage.SplitChannels(toneExampleImage())
	back, _ := oneimage.CombineChannels(parts...)
	fmt.Println(len(parts), back.At(3, 3))
	// Output: 4 {180 180 100 255}
}

func ExampleDitherToPalette() {
	bw := []color.Color{color.NRGBA{A: 255}, color.NRGBA{255, 255, 255, 255}}
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.DitherToPalette(bw, oneimage.DitherNone))
	fmt.Println(out.At(3, 3))
	// Output: {255 255 255 255}
}

func ExampleQuantize() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Quantize(4))
	h, _ := out.Histogram(256)
	fmt.Println(out.Width(), h.PixelCount)
	// Output: 4 16
}

func ExampleGaussianBlur() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.GaussianBlur(1, oneimage.WithLinear(false)))
	fmt.Println(out.Width(), out.Height())
	// Output: 4 4
}

func ExampleMedian() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Median(1))
	fmt.Println(out.At(0, 0))
	// Output: {0 0 100 255}
}

func ExampleComposite() {
	ov := oneimage.NewPixmap(image.Rect(0, 0, 2, 2), oneimage.NRGBA8)
	for i := range ov.Pix8 {
		ov.Pix8[i] = 255
	}
	out, _ := oneimage.Apply(toneExampleImage(),
		oneimage.Composite(oneimage.NewImage(ov), 1, 1, oneimage.WithBlend(oneimage.BlendMultiply), oneimage.WithOpacity(0.5)))
	fmt.Println(out.At(1, 1), out.At(0, 0))
	// Output: {60 60 100 255} {0 0 100 255}
}

func ExampleFill() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Fill(color.NRGBA{R: 200, A: 255}, oneimage.WithOpacity(0.5)))
	fmt.Println(out.At(0, 0))
	// Output: {100 0 50 255}
}

func ExampleApplyMask() {
	m := oneimage.NewPixmap(image.Rect(0, 0, 2, 4), oneimage.GrayAlpha8)
	for y := 0; y < 4; y++ {
		for x := 0; x < 2; x++ {
			m.Set(x, y, color.NRGBA{255, 255, 255, 255})
		}
	}
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.ApplyMask(oneimage.NewImage(m), 0, 0))
	fmt.Println(out.At(0, 0), out.At(3, 0))
	// Output: {0 0 100 255} {180 0 100 0}
}

func ExampleBlendRow() {
	dst := []float32{1, 0, 0, 1}
	src := []float32{0, 0, 1, 0.5}
	oneimage.BlendRow(dst, src, oneimage.BlendNormal, oneimage.CompSrcOver, 1)
	fmt.Println(dst)
	// Output: [0.5 0 0.5 1]
}

func ExampleImage_Statistics() {
	s, _ := toneExampleImage().Statistics()
	fmt.Println(s.PixelCount, s.FullScale, s.Channels[2].Mean)
	// Output: 16 255 100
}

func ExampleHistogramEqualization() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.HistogramEqualization(), oneimage.AutoLevel())
	fmt.Println(out.Width())
	// Output: 4
}

func ExamplePixelate() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Pixelate(2))
	fmt.Println(out.At(0, 0) == out.At(1, 1))
	// Output: true
}

func ExampleVignette() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.Vignette(color.NRGBA{A: 255}, 0, 0))
	fmt.Println(out.At(2, 2))
	// Output: {120 120 100 255}
}

func ExampleDetectEdges() {
	out, _ := oneimage.Apply(toneExampleImage(), oneimage.DetectEdges(oneimage.EdgeSobel, true))
	fmt.Println(out.Width())
	// Output: 4
}
