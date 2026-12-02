package layers_test

import (
	"fmt"
	"image"
	"image/color"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
)

// solidImage returns a w by h image of one colour.
func solidImage(w, h int, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return m
}

func ExampleDocument() {
	doc, _ := layers.NewDocument(8, 8, layers.DocumentOptions{})
	bg, _ := doc.NewPixelLayerFromImage("background", solidImage(8, 8, color.NRGBA{R: 255, G: 255, B: 255, A: 255}), 0, 0)
	red, _ := doc.NewPixelLayerFromImage("red", solidImage(4, 4, color.NRGBA{R: 255, A: 255}), 2, 2)
	red.SetOpacity(0.5)
	doc.Root().Add(bg)
	doc.Root().Add(red)

	img, _ := doc.Render()
	fmt.Println(img.At(0, 0))
	fmt.Println(img.At(3, 3))
	// Output:
	// {255 255 255 255}
	// {255 128 128 255}
}

func ExampleLayerMask() {
	doc, _ := layers.NewDocument(4, 1, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("l", solidImage(4, 1, color.NRGBA{B: 255, A: 255}), 0, 0)
	mask, _ := layers.NewLayerMask(image.Rect(0, 0, 4, 1), true)
	mask.Edit(func(p *oneimage.Pixmap) error {
		p.Pix8[0], p.Pix8[1], p.Pix8[2], p.Pix8[3] = 0, 85, 170, 255
		return nil
	})
	l.SetMask(mask)
	doc.Root().Add(l)

	img, _ := doc.Render()
	for x := 0; x < 4; x++ {
		fmt.Print(img.At(x, 0).(color.NRGBA).A, " ")
	}
	fmt.Println()
	// Output: 0 85 170 255
}

func ExampleLayer_SetClipToBelow() {
	doc, _ := layers.NewDocument(4, 1, layers.DocumentOptions{})
	base, _ := doc.NewPixelLayerFromImage("base", solidImage(2, 1, color.NRGBA{G: 255, A: 255}), 0, 0)
	paint, _ := doc.NewPixelLayerFromImage("paint", solidImage(4, 1, color.NRGBA{R: 255, A: 255}), 0, 0)
	paint.SetClipToBelow(true) // drawn only where base has coverage
	doc.Root().Add(base)
	doc.Root().Add(paint)

	img, _ := doc.Render()
	fmt.Println(img.At(1, 0), img.At(2, 0))
	// Output: {255 0 0 255} {0 0 0 0}
}

func ExampleDocument_NewAdjustmentLayer() {
	doc, _ := layers.NewDocument(2, 1, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("l", solidImage(2, 1, color.NRGBA{R: 10, G: 100, B: 250, A: 255}), 0, 0)
	adj, _ := doc.NewAdjustmentLayer("invert", oneimage.Invert())
	doc.Root().Add(l)
	doc.Root().Add(adj) // acts on everything below it

	img, _ := doc.Render()
	fmt.Println(img.At(0, 0))
	// Output: {245 155 5 255}
}

func ExampleLayerStyle() {
	doc, _ := layers.NewDocument(16, 16, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("box", solidImage(6, 6, color.NRGBA{R: 255, A: 255}), 5, 5)
	shadow := layers.NewDropShadow()
	shadow.Angle, shadow.Distance, shadow.Size = 135, 3, 0
	shadow.Opacity, shadow.Blend = 1, oneimage.BlendNormal
	l.SetStyle(&layers.LayerStyle{Effects: []layers.LayerEffect{shadow}})
	doc.Root().Add(l)

	img, _ := doc.Render()
	fmt.Println(img.At(12, 12).(color.NRGBA).A, img.At(0, 0).(color.NRGBA).A)
	// Output: 255 0
}

func ExampleDocument_Snapshot() {
	doc, _ := layers.NewDocument(2, 1, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("l", solidImage(2, 1, color.NRGBA{R: 200, A: 255}), 0, 0)
	doc.Root().Add(l)
	snap := doc.Snapshot() // frozen: later edits do not change it

	l.SetVisible(false)
	before, _ := snap.Render()
	after, _ := doc.Render()
	fmt.Println(before.At(0, 0), after.At(0, 0))
	// Output: {200 0 0 255} {0 0 0 0}
}
