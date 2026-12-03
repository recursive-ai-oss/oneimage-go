package stdreg_test

import (
	"bytes"
	"image"
	"testing"

	"recursiveai.org/go/oneimage"
	_ "recursiveai.org/go/oneimage/stdreg"
)

func TestStandardDecodeReadsEveryFormat(t *testing.T) {
	src := oneimage.NewPixmap(image.Rect(0, 0, 7, 5), oneimage.NRGBA8)
	for i := range src.Pix8 {
		src.Pix8[i] = byte(i*13 + 5)
	}
	for _, format := range []string{"png", "bmp", "webp", "tiff", "gif", "ico", "jpeg"} {
		data, err := oneimage.EncodeBytes(src, format, nil)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		cfg, name, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || name != format || cfg.Width != 7 || cfg.Height != 5 {
			t.Errorf("%s DecodeConfig: %v %q %+v", format, err, name, cfg)
		}
		img, name, err := image.Decode(bytes.NewReader(data))
		if err != nil || name != format {
			t.Errorf("%s Decode: %v %q", format, err, name)
			continue
		}
		if b := img.Bounds(); b.Dx() != 7 || b.Dy() != 5 {
			t.Errorf("%s: bounds %v", format, b)
		}
	}
}

func TestLosslessFormatsRoundTripExactly(t *testing.T) {
	src := oneimage.NewPixmap(image.Rect(0, 0, 6, 4), oneimage.NRGBA8)
	for i := range src.Pix8 {
		src.Pix8[i] = byte(i*29 + 3)
	}
	for _, format := range []string{"png", "bmp", "tiff", "webp"} {
		data, err := oneimage.EncodeBytes(src, format, &oneimage.WebPOptions{Lossless: true})
		if err != nil {
			data, err = oneimage.EncodeBytes(src, format, nil)
		}
		if err != nil {
			t.Fatal(format, err)
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(format, err)
		}
		for y := 0; y < 4; y++ {
			for x := 0; x < 6; x++ {
				r1, g1, b1, a1 := src.At(x, y).RGBA()
				r2, g2, b2, a2 := img.At(x, y).RGBA()
				if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
					t.Fatalf("%s: pixel %d,%d differs", format, x, y)
				}
			}
		}
	}
}
