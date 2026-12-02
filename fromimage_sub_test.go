package oneimage

import (
	"bytes"
	"image"
	"image/color"
	"strings"
	"testing"
)

// subImager is what every standard-library concrete image type offers.
type subImager interface {
	image.Image
	SubImage(image.Rectangle) image.Image
}

func subTestImages() map[string]subImager {
	r := image.Rect(0, 0, 23, 17)
	pal := color.Palette{color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 128}, color.NRGBA{0, 0, 255, 255}, color.NRGBA{9, 9, 9, 0}}
	m := map[string]subImager{
		"Gray":     image.NewGray(r),
		"Gray16":   image.NewGray16(r),
		"NRGBA":    image.NewNRGBA(r),
		"NRGBA64":  image.NewNRGBA64(r),
		"RGBA":     image.NewRGBA(r),
		"RGBA64":   image.NewRGBA64(r),
		"CMYK":     image.NewCMYK(r),
		"Alpha":    image.NewAlpha(r),
		"Paletted": image.NewPaletted(r, pal),
		"YCbCr420": image.NewYCbCr(r, image.YCbCrSubsampleRatio420),
		"YCbCr422": image.NewYCbCr(r, image.YCbCrSubsampleRatio422),
		"YCbCr444": image.NewYCbCr(r, image.YCbCrSubsampleRatio444),
	}
	// Distinct content everywhere: write through the raw buffers.
	seed := uint32(1)
	next := func() uint8 { seed = seed*1664525 + 1013904223; return uint8(seed >> 24) }
	fill := func(b []uint8) {
		for i := range b {
			b[i] = next()
		}
	}
	for name, im := range m {
		switch v := im.(type) {
		case *image.Gray:
			fill(v.Pix)
		case *image.Gray16:
			fill(v.Pix)
		case *image.NRGBA:
			fill(v.Pix)
		case *image.NRGBA64:
			fill(v.Pix)
		case *image.RGBA:
			for i := 0; i < len(v.Pix); i += 4 { // keep premultiplied values valid
				a := uint16(next())
				v.Pix[i], v.Pix[i+1], v.Pix[i+2], v.Pix[i+3] = uint8(uint16(next())*a/255), uint8(uint16(next())*a/255), uint8(uint16(next())*a/255), uint8(a)
			}
		case *image.RGBA64:
			for i := 0; i < len(v.Pix); i += 8 {
				a := uint16(next())<<8 | uint16(next())
				for c := 0; c < 3; c++ {
					x := uint16(next())<<8 | uint16(next())
					x = uint16(uint32(x) * uint32(a) / 65535)
					v.Pix[i+2*c], v.Pix[i+2*c+1] = uint8(x>>8), uint8(x)
				}
				v.Pix[i+6], v.Pix[i+7] = uint8(a>>8), uint8(a)
			}
		case *image.CMYK:
			fill(v.Pix)
		case *image.Alpha:
			fill(v.Pix)
		case *image.Paletted:
			for i := range v.Pix {
				v.Pix[i] = next() % 4
			}
		case *image.YCbCr:
			fill(v.Y)
			fill(v.Cb)
			fill(v.Cr)
		}
		_ = name
	}
	return m
}

// A sub-image shares its parent's buffer: Pix[0] is the pixel at Rect.Min and
// rows are Stride apart. FromImage must see exactly the same pixels the
// standard library's accessors report, at every window position.
func TestFromImageSubImage(t *testing.T) {
	wins := []image.Rectangle{image.Rect(0, 0, 23, 17), image.Rect(5, 3, 20, 14), image.Rect(1, 1, 2, 2), image.Rect(22, 16, 23, 17), image.Rect(7, 0, 9, 17), image.Rect(0, 9, 23, 10)}
	for name, im := range subTestImages() {
		for _, w := range wins {
			sub := im.SubImage(w).(subImager)
			// Nested window: the sub-image of a sub-image.
			inner := w.Inset(0)
			if w.Dx() > 2 && w.Dy() > 2 {
				inner = w.Inset(1)
			}
			for _, s := range []subImager{sub, sub.SubImage(inner).(subImager)} {
				pm := FromImage(s)
				if pm.Rect != s.Bounds() {
					t.Fatalf("%s %v: rect %v, want %v", name, w, pm.Rect, s.Bounds())
				}
				b := s.Bounds()
				for y := b.Min.Y; y < b.Max.Y; y++ {
					for x := b.Min.X; x < b.Max.X; x++ {
						wr, wg, wb, wa := s.At(x, y).RGBA()
						gr, gg, gb, ga := pm.At(x, y).RGBA()
						if name == "Alpha" || name == "Paletted" || name == "CMYK" || strings.HasPrefix(name, "YCbCr") {
							// Converted types: compare through the standard 16-bit conversion, allow 1/257 rounding.
							if absDiff16(wr, gr) > 257 || absDiff16(wg, gg) > 257 || absDiff16(wb, gb) > 257 || absDiff16(wa, ga) > 257 {
								t.Fatalf("%s %v (%d,%d): got %v want %v", name, w, x, y, pm.At(x, y), s.At(x, y))
							}
							continue
						}
						if absDiff16(wr, gr) > 1 || absDiff16(wg, gg) > 1 || absDiff16(wb, gb) > 1 || absDiff16(wa, ga) > 1 {
							t.Fatalf("%s %v (%d,%d): got %v want %v", name, w, x, y, pm.At(x, y), s.At(x, y))
						}
					}
				}
			}
		}
	}
}

func absDiff16(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

// An encoder fed a sub-image writes the window, not the parent's top left.
func TestEncodeSubImage(t *testing.T) {
	for name, im := range subTestImages() {
		if name == "Alpha" || name == "CMYK" {
			continue
		}
		w := image.Rect(5, 3, 20, 14)
		sub := im.SubImage(w)
		// Copy the window into a fresh zero-based image of the same type.
		var a, b bytes.Buffer
		if err := EncodePNG(&a, sub, nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cp := image.NewNRGBA64(image.Rect(0, 0, w.Dx(), w.Dy()))
		for y := 0; y < w.Dy(); y++ {
			for x := 0; x < w.Dx(); x++ {
				cp.Set(x, y, sub.At(w.Min.X+x, w.Min.Y+y))
			}
		}
		dec, err := DecodeBytes(a.Bytes())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if dec.Bounds().Dx() != w.Dx() || dec.Bounds().Dy() != w.Dy() {
			t.Fatalf("%s: decoded size %v", name, dec.Bounds())
		}
		for y := 0; y < w.Dy(); y++ {
			for x := 0; x < w.Dx(); x++ {
				r1, g1, b1, a1 := dec.At(dec.Bounds().Min.X+x, dec.Bounds().Min.Y+y).RGBA()
				r2, g2, b2, a2 := cp.At(x, y).RGBA()
				if absDiff16(r1, r2) > 257 || absDiff16(g1, g2) > 257 || absDiff16(b1, b2) > 257 || absDiff16(a1, a2) > 257 {
					t.Fatalf("%s (%d,%d): encoded %v, window has %v", name, x, y, dec.At(x, y), cp.At(x, y))
				}
			}
		}
		_ = b
	}
}
