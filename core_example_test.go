package oneimage_test

import (
	"fmt"
	"image"

	"recursiveai.org/go/oneimage"
)

func ExampleOpen() {
	img := oneimage.NewPixmap(image.Rect(0, 0, 40, 30), oneimage.NRGBA8)
	data, _ := oneimage.EncodeBytes(img, "png", nil)

	// Open reads the header only; pixels are decoded when first asked for.
	src, err := oneimage.Open(data)
	if err != nil {
		fmt.Println(err)
		return
	}
	info := src.Info()
	fmt.Println(info.Format, info.Width, info.Height, src.NumFrames())

	// A region is the same rectangle of the whole frame.
	part, _ := src.Region(0, image.Rect(10, 5, 14, 8))
	fmt.Println(part.Bounds())
	// Output:
	// png 40 30 1
	// (0,0)-(4,3)
}

func ExampleParseExif() {
	// A little-endian block with one entry: Orientation (tag 0x0112) = 6.
	exif := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00")
	f, err := oneimage.ParseExif(exif)
	fmt.Println(f.Orientation, err)
	// Output: 6 <nil>
}

func ExampleExifForOutput() {
	exif := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00")
	// The pixels have been turned upright: the block must say so.
	out, _ := oneimage.ExifForOutput(exif, 18, 24, 1)
	f, _ := oneimage.ParseExif(out)
	fmt.Println(f.Orientation)
	// Output: 1
}

func ExampleRegistry() {
	png, _ := oneimage.LookupFormat("png")
	all := oneimage.Format{Name: "any", Sniff: func([]byte) bool { return true }}
	// The first format whose signature matches wins.
	reg, err := oneimage.NewRegistry(png, all)
	if err != nil {
		fmt.Println(err)
		return
	}
	data, _ := oneimage.EncodeBytes(oneimage.NewPixmap(image.Rect(0, 0, 1, 1), oneimage.NRGBA8), "png", nil)
	f, _ := reg.Detect(data)
	g, _ := reg.Detect([]byte("something else"))
	fmt.Println(f.Name, g.Name)
	// Output: png any
}

func ExampleMetadata_Stripped() {
	m := oneimage.Metadata{ICC: []byte("profile"), XMP: []byte("<x/>"), Orientation: 6}
	s := m.Stripped(true)
	fmt.Println(len(s.ICC), len(s.XMP), s.Orientation)
	// Output: 7 0 6
}

func ExampleBestFormat() {
	// An encoder that takes gray, RGB and RGBA is given a gray frame as gray.
	f, _ := oneimage.BestFormat(oneimage.Gray8, []oneimage.PixelFormat{oneimage.RGB8, oneimage.Gray8, oneimage.NRGBA8})
	fmt.Println(f == oneimage.Gray8)
	// Output: true
}
