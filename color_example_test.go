package oneimage_test

import (
	"fmt"
	"image"

	"recursiveai.org/go/oneimage"
)

func ExamplePixmap_ConvertColor() {
	// Convert sRGB pixels to Display P3: the same colours, new numbers.
	p := oneimage.NewPixmap(image.Rect(0, 0, 2, 1), oneimage.RGB8)
	copy(p.Pix8, []uint8{255, 0, 0, 128, 128, 128})
	q, err := p.ConvertColor(oneimage.SRGB(), oneimage.DisplayP3())
	fmt.Println(err, q.Format, q.Pix8)
	// Output: <nil> rgb/uint8 [234 51 35 128 128 128]
}

func ExampleParseProfile() {
	p, err := oneimage.ParseProfile(oneimage.DisplayP3().Bytes())
	fmt.Println(err, p.Model(), p.Description(), p.MajorVersion(), p.IsLinear())
	_, err = oneimage.ParseProfile([]byte("not a profile"))
	fmt.Println(err != nil)
	// Output:
	// <nil> rgb Display P3 4 false
	// true
}

func ExampleWithIntent() {
	// Absolute colorimetric keeps a printing paper's white as it is measured:
	// the paper of the generic CMYK profile is not pure white.
	p := oneimage.NewPixmap(image.Rect(0, 0, 1, 1), oneimage.CMYK8) // all inks zero: bare paper
	rel, _ := p.ConvertColor(nil, oneimage.SRGB())
	abs, _ := p.ConvertColor(nil, oneimage.SRGB(), oneimage.WithIntent(oneimage.AbsoluteColorimetric))
	fmt.Println(rel.Pix8, abs.Pix8[2] < rel.Pix8[2])
	// Output: [255 255 255] true
}

func ExampleImage_ConvertColor() {
	// The result embeds the destination profile.
	img := oneimage.NewImage(oneimage.NewPixmap(image.Rect(0, 0, 1, 1), oneimage.RGB8))
	out, err := img.AssignProfile(oneimage.DisplayP3()).ConvertColor(nil, oneimage.SRGB())
	p, embedded := out.Profile()
	fmt.Println(err, embedded, p.Description())
	// Output: <nil> true sRGB
}

func ExamplePixelFormat_BytesPerPixel() {
	fmt.Println(oneimage.CMYK16.BytesPerPixel(), oneimage.NRGBAF16.ColorChannels(), oneimage.LabF32.Channels())
	// Output: 8 3 3
}
