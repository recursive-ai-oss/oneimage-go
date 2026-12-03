package stdreg_test

import (
	"bytes"
	"fmt"
	"image"

	"recursiveai.org/go/oneimage"
)

// With the blank import, the standard library reads WebP and TIFF.
func Example() {
	src := oneimage.NewPixmap(image.Rect(0, 0, 3, 2), oneimage.NRGBA8)
	data, _ := oneimage.EncodeBytes(src, "tiff", nil)
	img, name, err := image.Decode(bytes.NewReader(data))
	fmt.Println(name, img.Bounds(), err)
	// Output: tiff (0,0)-(3,2) <nil>
}
