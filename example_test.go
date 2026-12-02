package oneimage_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"

	"recursiveai.org/go/oneimage"
)

func ExampleDecode() {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	src.SetNRGBA(1, 1, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	var buf bytes.Buffer
	if err := oneimage.EncodePNG(&buf, src, nil); err != nil {
		panic(err)
	}
	img, err := oneimage.Decode(&buf)
	if err != nil {
		panic(err)
	}
	fmt.Println(img.Format, img.Width(), img.Height(), len(img.Frames))
	fmt.Println(img.At(1, 1))
	// Output:
	// png 4 2 1
	// {200 100 50 255}
}

func ExampleIdentify() {
	data, _ := oneimage.EncodeBytes(image.NewGray(image.Rect(0, 0, 30, 20)), "png", nil)
	info, err := oneimage.IdentifyBytes(data)
	fmt.Println(info.Format, info.Width, info.Height, info.BitDepth, err)
	// Output: png 30 20 8 <nil>
}

func ExampleEncodePNG_indexed() {
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range src.Pix {
		src.Pix[i] = uint8(i * 5)
	}
	var buf bytes.Buffer
	err := oneimage.EncodePNG(&buf, src, &oneimage.PNGOptions{Color: oneimage.PNGColorIndexed, MaxColors: 4})
	info, _ := oneimage.IdentifyBytes(buf.Bytes())
	pi := info.Details.(*oneimage.PNGInfo)
	fmt.Println(err, pi.ColorType, pi.BitDepth)
	// Output: <nil> 3 2
}
