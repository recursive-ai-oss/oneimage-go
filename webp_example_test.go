package oneimage_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"

	"recursiveai.org/go/oneimage"
)

func ExampleEncodeWebP() {
	// A picture with a flat background and a block of detail.
	src := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			c := color.NRGBA{R: 200, G: 220, B: 255, A: 255}
			if x >= 8 && x < 24 && y >= 8 && y < 24 {
				c = color.NRGBA{R: uint8(x * 8), G: uint8(y * 8), B: 40, A: 255}
			}
			src.SetNRGBA(x, y, c)
		}
	}

	// Lossless output reads back exactly.
	var buf bytes.Buffer
	if err := oneimage.EncodeWebP(&buf, src, &oneimage.WebPOptions{Lossless: true}); err != nil {
		fmt.Println(err)
		return
	}
	img, err := oneimage.Decode(&buf)
	if err != nil {
		fmt.Println(err)
		return
	}
	info := img.Details.(*oneimage.WebPInfo)
	fmt.Println(img.Format, img.Width(), img.Height(), "lossless:", info.Lossless)
	fmt.Println(img.At(3, 3) == src.At(3, 3), img.At(12, 20) == src.At(12, 20))

	// Lossy output is much smaller and close to the source.
	buf.Reset()
	if err := oneimage.EncodeWebP(&buf, src, &oneimage.WebPOptions{Quality: 80}); err != nil {
		fmt.Println(err)
		return
	}
	img, _ = oneimage.Decode(&buf)
	fmt.Println("lossless:", img.Details.(*oneimage.WebPInfo).Lossless)
	// Output:
	// webp 32 32 lossless: true
	// true true
	// lossless: false
}

func ExampleWebPOptions() {
	src := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	var small, large bytes.Buffer
	// Quality runs from 1 to 100; the zero value means 75 and oneimage.WebPOff
	// stands for an explicit 0.
	oneimage.EncodeWebP(&small, src, &oneimage.WebPOptions{Quality: oneimage.WebPOff})
	oneimage.EncodeWebP(&large, src, &oneimage.WebPOptions{Quality: 100})
	fmt.Println(small.Len() <= large.Len())
	// Output: true
}
