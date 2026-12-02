package psd_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
	"recursiveai.org/go/oneimage/psd"
)

// Build a two-layer document, write it as a Photoshop file and read it back
// with its layers.
func ExampleFile_Save() {
	doc, _ := layers.NewDocument(6, 4, layers.DocumentOptions{})
	bg, _ := doc.NewPixelLayerFromImage("background", solid(6, 4, color.NRGBA{R: 255, G: 255, B: 255, A: 255}), 0, 0)
	ink, _ := doc.NewPixelLayerFromImage("ink", solid(2, 2, color.NRGBA{B: 255, A: 255}), 1, 1)
	ink.SetOpacity(128.0 / 255)
	doc.Root().Add(bg)
	doc.Root().Add(ink)

	data, err := psd.FromDocument(doc).Bytes()
	if err != nil {
		fmt.Println(err)
		return
	}
	f, err := psd.Parse(data)
	if err != nil {
		fmt.Println(err)
		return
	}
	f.Document().Walk(func(l layers.Layer, depth int) bool {
		fmt.Printf("%s %.2f %v\n", l.Name(), l.Opacity(), l.Bounds())
		return true
	})
	// Output:
	// background 1.00 (0,0)-(6,4)
	// ink 0.50 (1,1)-(3,3)
}

// Load reads the layers of a Photoshop file; Document renders them.
func ExampleParse() {
	doc, _ := layers.NewDocument(3, 2, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("l", solid(3, 2, color.NRGBA{R: 10, G: 20, B: 30, A: 255}), 0, 0)
	doc.Root().Add(l)
	data, _ := psd.FromDocument(doc).Bytes()

	f, err := psd.Parse(data)
	if err != nil {
		fmt.Println(err)
		return
	}
	img, _ := f.Document().Render()
	fmt.Println(f.ColorMode(), f.SourceBitDepth(), img.Bounds().Size(), img.At(1, 1))
	// Output: rgb 8 (3,2) {10 20 30 255}
}

// A layer mask, its density and a drop shadow survive a round trip.
func ExampleFile_Document() {
	doc, _ := layers.NewDocument(8, 8, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("badge", solid(4, 4, color.NRGBA{R: 200, A: 255}), 2, 2)
	m, _ := layers.NewLayerMask(image.Rect(2, 2, 6, 6), true)
	m.SetDensity(128.0 / 255)
	l.SetMask(m)
	shadow := layers.NewDropShadow()
	shadow.Size = 3
	l.SetStyle(&layers.LayerStyle{Effects: []layers.LayerEffect{shadow}})
	doc.Root().Add(l)

	data, _ := psd.FromDocument(doc).Bytes()
	f, _ := psd.Parse(data)
	got, _ := f.Document().FindLayer("badge")
	fmt.Printf("%.2f %d %s\n", got.Mask().Density(), len(got.Style().Effects), got.Style().Effects[0].EffectKind())
	// Output: 0.50 1 drop-shadow
}

// Importing the package registers the format, so the happy path reads the
// merged image of a Photoshop file.
func Example_decode() {
	doc, _ := layers.NewDocument(3, 2, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("l", solid(3, 2, color.NRGBA{R: 10, G: 20, B: 30, A: 255}), 0, 0)
	doc.Root().Add(l)
	data, _ := psd.FromDocument(doc).Bytes()

	img, err := oneimage.Decode(bytes.NewReader(data))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(img.Format, img.Frames[0].Image.Bounds().Size())
	// Output: psd (3,2)
}

// A cancelled context stops a load before any layer is built.
func ExampleParseContext() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := psd.ParseContext(ctx, []byte("8BPS"))
	fmt.Println(err)
	// Output: context canceled
}
