package oneimage_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"time"

	"recursiveai.org/go/oneimage"
)

func ExampleEncodeGIF() {
	// Two frames of a red square moving over a transparent screen.
	img := &oneimage.Image{LoopCount: 0}
	for i := 0; i < 2; i++ {
		m := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		for y := 2; y < 5; y++ {
			for x := 1 + 2*i; x < 4+2*i; x++ {
				m.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
			}
		}
		img.Frames = append(img.Frames, oneimage.Frame{Image: m, Delay: 100 * time.Millisecond})
	}
	var buf bytes.Buffer
	if err := oneimage.EncodeGIF(&buf, img, &oneimage.GIFOptions{FrameDifferencing: true}); err != nil {
		panic(err)
	}
	got, err := oneimage.DecodeBytes(buf.Bytes())
	if err != nil {
		panic(err)
	}
	fmt.Println(got.Format, got.Width(), got.Height(), len(got.Frames), got.Frames[1].Delay, got.LoopCount)
	// Output: gif 8 8 2 100ms 0
}

func ExampleGIFOptions() {
	// 1000 colours squeezed into 16 with an ordered dither and Wu's quantizer.
	m := image.NewNRGBA(image.Rect(0, 0, 40, 25))
	for y := 0; y < 25; y++ {
		for x := 0; x < 40; x++ {
			m.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 6), G: uint8(y * 10), B: uint8(x + y), A: 255})
		}
	}
	var buf bytes.Buffer
	opts := &oneimage.GIFOptions{MaxColors: 16, Dither: oneimage.DitherBayer4x4, Quantizer: oneimage.QuantizerWu}
	if err := oneimage.EncodeGIF(&buf, m, opts); err != nil {
		panic(err)
	}
	info, _ := oneimage.IdentifyBytes(buf.Bytes())
	fmt.Println(info.Width, info.Height, info.NumFrames, opts.Dither)
	// Output: 40 25 1 bayer4x4
}

func ExampleEncodeBMP() {
	m := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	m.SetNRGBA(1, 1, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	var buf bytes.Buffer
	if err := oneimage.EncodeBMP(&buf, m, &oneimage.BMPOptions{BitsPerPixel: 24}); err != nil {
		panic(err)
	}
	got, err := oneimage.DecodeBytes(buf.Bytes())
	if err != nil {
		panic(err)
	}
	fmt.Println(got.Format, got.Width(), got.Height(), got.Details.(*oneimage.BMPInfo).BitsPerPixel, got.At(1, 1))
	// Output: bmp 3 2 24 {10 20 30 255}
}

func ExampleEncodeICO() {
	img := &oneimage.Image{}
	for _, s := range []int{16, 32} {
		img.Frames = append(img.Frames, oneimage.Frame{Image: image.NewNRGBA(image.Rect(0, 0, s, s))})
	}
	var buf bytes.Buffer
	if err := oneimage.EncodeICO(&buf, img, nil); err != nil {
		panic(err)
	}
	got, err := oneimage.DecodeBytes(buf.Bytes())
	if err != nil {
		panic(err)
	}
	for _, f := range got.Frames {
		fmt.Println(f.Image.Bounds().Dx(), f.Image.Bounds().Dy())
	}
	// Output:
	// 16 16
	// 32 32
}
