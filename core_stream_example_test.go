package oneimage_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"time"

	"recursiveai.org/go/oneimage"
)

func gradientPNG(w, h int) []byte {
	pm := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.RGB8)
	for y := 0; y < h; y++ {
		row := pm.Row8(y)
		for x := 0; x < w; x++ {
			row[3*x], row[3*x+1], row[3*x+2] = byte(x), byte(y), 128
		}
	}
	data, _ := oneimage.EncodeBytes(pm, "png", nil)
	return data
}

// Bands reads a picture a few rows at a time. For a PNG, a TIFF or a baseline
// JPEG only the band is in memory, however tall the image is; here the bands
// are inverted and written straight to a new PNG with a PNGWriter.
func ExampleSource_Bands() {
	src, _ := oneimage.Open(gradientPNG(32, 100), oneimage.WithAutoOrient(false))
	var out bytes.Buffer
	w, _ := oneimage.NewPNGWriter(&out, 32, 100, oneimage.RGB8, nil, oneimage.Metadata{})
	bands := 0
	for band, err := range src.Bands(0, image.Rectangle{}, 32) {
		if err != nil {
			fmt.Println(err)
			return
		}
		inv, _ := oneimage.Apply(oneimage.NewImage(band), oneimage.Invert())
		if err := w.WriteRows(inv.Frames[0].Image); err != nil {
			fmt.Println(err)
			return
		}
		bands++
	}
	w.Close()
	back, _ := oneimage.DecodeBytes(out.Bytes())
	r, g, b, _ := back.At(5, 7).RGBA()
	fmt.Println(bands, r>>8, g>>8, b>>8)
	// Output: 4 250 248 127
}

// Region reads one rectangle without decoding the rest into memory.
func ExampleSource_Region() {
	src, _ := oneimage.Open(gradientPNG(64, 64), oneimage.WithAutoOrient(false))
	part, _ := src.Region(0, image.Rect(10, 20, 14, 22))
	fmt.Println(part.Bounds(), part.At(0, 0))
	// Output: (0,0)-(4,2) {10 20 128 255}
}

func ExampleNewAnimation() {
	red := oneimage.NewPixmap(image.Rect(0, 0, 4, 4), oneimage.NRGBA8)
	red.FillColor(color.NRGBA{R: 255, A: 255})
	blue := oneimage.NewPixmap(image.Rect(0, 0, 4, 4), oneimage.NRGBA8)
	blue.FillColor(color.NRGBA{B: 255, A: 255})
	anim, _ := oneimage.NewAnimation(2,
		oneimage.Frame{Image: red, Delay: 100 * time.Millisecond},
		oneimage.Frame{Image: blue, Delay: 300 * time.Millisecond})
	data, _ := oneimage.EncodeBytes(anim, "gif", nil)
	back, _ := oneimage.DecodeBytes(data)
	fmt.Println(len(back.Frames), back.LoopCount, back.Duration())
	// Output: 2 2 400ms
}

func ExampleImage_Frame() {
	a := oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8)
	b := oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8)
	anim, _ := oneimage.NewAnimation(0, oneimage.Frame{Image: a, Delay: time.Second}, oneimage.Frame{Image: b, Delay: time.Second})
	second, _ := anim.Frame(1)
	small, _ := oneimage.Apply(second, oneimage.Resize(4, 4))
	edited, _ := anim.WithFrames(anim.Frames[0], oneimage.Frame{Image: oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8), Delay: 2 * time.Second})
	fmt.Println(small.Bounds().Size(), edited.Duration())
	// Output: (4,4) 3s
}

func ExampleApplyContext() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	img := oneimage.NewImage(oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8))
	_, err := oneimage.ApplyContext(ctx, img, oneimage.Invert())
	fmt.Println(err)
	// Output: context canceled
}

func ExampleThumbnailBytes() {
	th, _ := oneimage.ThumbnailBytes(gradientPNG(200, 100), 50, 50)
	fmt.Println(th.Bounds().Size())
	// Output: (50,25)
}

func ExampleWebSafePalette() {
	p := oneimage.WebSafePalette()
	fmt.Println(len(p), len(oneimage.WernerPalette()))
	// Output: 139 110
}

func ExampleResizePixmap() {
	src := oneimage.NewPixmap(image.Rect(0, 0, 100, 60), oneimage.RGB8)
	dst := oneimage.NewPixmap(image.Rect(0, 0, 10, 6), oneimage.RGB8)
	fmt.Println(oneimage.ResizePixmap(dst, src), dst.Bounds().Size())
	// Output: <nil> (10,6)
}

func ExampleSetParallelism() {
	oneimage.SetParallelism(2)
	fmt.Println(oneimage.Parallelism())
	oneimage.SetParallelism(0)
	// Output: 2
}

func ExampleMetadata_ReadExif() {
	_, err := oneimage.Metadata{}.ReadExif()
	fmt.Println(err)
	// Output: oneimage: exif: no Exif block
}

// NewPixmapFromBytes turns packed samples, such as a frame buffer, into a
// Pixmap; CopyRegion goes the other way.
func ExampleNewPixmapFromBytes() {
	raw := []byte{255, 0, 0, 255, 0, 255, 0, 255} // two RGBA pixels
	pm, _ := oneimage.NewPixmapFromBytes(2, 1, oneimage.NRGBA8, raw, 0)
	fmt.Println(pm.At(0, 0), pm.At(1, 0))
	// Output: {255 0 0 255} {0 255 0 255}
}

// JPEGWriter writes a JPEG as rows arrive, so a very tall picture never has to
// be in memory.
func ExampleJPEGWriter() {
	var out bytes.Buffer
	w, _ := oneimage.NewJPEGWriter(&out, 32, 200, oneimage.RGB8, &oneimage.JPEGOptions{Quality: 90}, oneimage.Metadata{})
	band := oneimage.NewPixmap(image.Rect(0, 0, 32, 50), oneimage.RGB8)
	band.FillColor(color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	for y := 0; y < 200; y += 50 {
		w.WriteRows(band)
	}
	fmt.Println(w.Close())
	img, _ := oneimage.DecodeBytes(out.Bytes())
	fmt.Println(img.Bounds().Size(), img.Format)
	// Output:
	// <nil>
	// (32,200) jpeg
}
