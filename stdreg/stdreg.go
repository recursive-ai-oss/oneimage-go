// Package stdreg registers oneimage's decoders with the standard library's
// image package. A blank import is all it takes:
//
//	import _ "recursiveai.org/go/oneimage/stdreg"
//
// after which image.Decode and image.DecodeConfig read PNG, JPEG, GIF, WebP,
// BMP, ICO and TIFF with oneimage's own decoders, so existing code gains the
// formats the standard library lacks (WebP, TIFF, BMP, ICO) without change.
//
// The standard library's contract is one picture per call, so animated files
// give their first frame, and pixels come as stored: the Exif orientation is
// not applied (use oneimage.Decode for upright pixels). The result is a
// concrete oneimage type that implements image.Image.
//
// image.Decode uses the first registered decoder whose signature matches, so
// when image/png, image/jpeg or image/gif are imported too, the one imported
// (initialised) first decodes those formats. Import this package before them
// to prefer oneimage's decoders.
package stdreg

import (
	"image"
	"image/color"
	"io"

	"recursiveai.org/go/oneimage"
)

func init() {
	// The magic strings use "?" for any byte, as image.RegisterFormat reads them.
	for _, f := range []struct{ name, magic string }{
		{"png", "\x89PNG\r\n\x1a\n"},
		{"jpeg", "\xff\xd8"},
		{"gif", "GIF8?a"},
		{"webp", "RIFF????WEBP"},
		{"bmp", "BM"},
		{"ico", "\x00\x00\x01\x00"},
		{"tiff", "II*\x00"},
		{"tiff", "MM\x00*"},
		{"tiff", "II+\x00"},
		{"tiff", "MM\x00+"},
	} {
		image.RegisterFormat(f.name, f.magic, decode, decodeConfig)
	}
}

// decode reads the first frame of the image in r, pixels as stored.
func decode(r io.Reader) (image.Image, error) {
	img, err := oneimage.Decode(r, oneimage.WithAutoOrient(false), oneimage.WithFrameLimit(1))
	if err != nil {
		return nil, err
	}
	return img.Frames[0].Pixmap()
}

// decodeConfig reports the size of the image in r without decoding pixels. The
// colour model is oneimage's decoded form: NRGBA (NRGBA64 for 16-bit files).
func decodeConfig(r io.Reader) (image.Config, error) {
	info, err := oneimage.Identify(r)
	if err != nil {
		return image.Config{}, err
	}
	var m color.Model = color.NRGBAModel
	if info.BitDepth == 16 {
		m = color.NRGBA64Model
	}
	return image.Config{ColorModel: m, Width: info.Width, Height: info.Height}, nil
}
