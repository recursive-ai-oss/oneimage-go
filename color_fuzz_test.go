package oneimage_test

import (
	"image"
	"testing"

	"recursiveai.org/go/oneimage"
)

// FuzzParseProfile checks that no byte string makes the profile reader or the
// conversions built on it panic or hang, and that parsing is deterministic.
func FuzzParseProfile(f *testing.F) {
	f.Add(oneimage.SRGBCompact().Bytes())
	f.Add(oneimage.GrayProfile().Bytes())
	f.Add(oneimage.LabD50().Bytes())
	f.Add(oneimage.GenericCMYK().Bytes()[:4096])
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := oneimage.ParseProfile(data)
		q, err2 := oneimage.ParseProfile(data)
		if (err == nil) != (err2 == nil) {
			t.Fatal("parse is not deterministic")
		}
		if err != nil {
			return
		}
		_ = q
		src := oneimage.NewPixmap(rect(2, 1), pixelFormatFor(p.Model()))
		for i := range src.Pix8 {
			src.Pix8[i] = uint8(i * 37)
		}
		if src.Format.Model == oneimage.Lab {
			return
		}
		dst := oneimage.SRGB()
		if r, err := src.ConvertColor(p, dst); err == nil {
			_ = r.Pix8
		}
		if r, err := src.ConvertColor(dst, p); err == nil {
			_ = r
		}
	})
}

func pixelFormatFor(m oneimage.ColorModel) oneimage.PixelFormat {
	switch m {
	case oneimage.Gray:
		return oneimage.Gray8
	case oneimage.CMYK:
		return oneimage.CMYK8
	}
	return oneimage.RGB8
}

func rect(w, h int) image.Rectangle { return image.Rect(0, 0, w, h) }
