package bench

import (
	"image"
	"image/color"
	"testing"

	"github.com/mandykoh/prism/displayp3"
	"github.com/mandykoh/prism/srgb"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/bench/corpus"
)

// prismSRGBToP3 converts every pixel through linear light and CIE XYZ, the
// way prism's public colour types do it.
func prismSRGBToP3(src *image.NRGBA) *image.NRGBA {
	dst := image.NewNRGBA(src.Rect)
	for i := 0; i < len(src.Pix); i += 4 {
		c, a := srgb.ColorFromNRGBA(toNRGBAPix(src.Pix[i:]))
		p3 := displayp3.ColorFromXYZ(c.ToXYZ())
		o := p3.ToNRGBA(a)
		dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = o.R, o.G, o.B, o.A
	}
	return dst
}

// BenchmarkICCConvert converts a 1024 x 1024 sRGB image to Display P3. prism
// has built-in colour spaces but no ICC profile reader, so this is the one
// conversion both can do. The CMYK-to-sRGB conversion through a LUT profile
// has no pure-Go competitor and is a floor row (BenchmarkICCCMYK).
func BenchmarkICCConvert(b *testing.B) {
	src := corpus.UI(1024, 1024, 41)
	tr, err := oneimage.NewColorTransform(oneimage.SRGB(), oneimage.DisplayP3())
	if err != nil {
		b.Fatal(err)
	}
	in := oneimage.FromImage(src)
	got, err := tr.Convert(in)
	if err != nil {
		b.Fatal(err)
	}
	mustSame(b, "srgb to p3", got, prismSRGBToP3(src), 4, 0.6)
	b.Run("impl=prism", func(b *testing.B) {
		b.SetBytes(int64(len(src.Pix)))
		b.ReportAllocs()
		for b.Loop() {
			prismSRGBToP3(src)
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.SetBytes(int64(len(src.Pix)))
		b.ReportAllocs()
		for b.Loop() {
			if _, err := tr.Convert(in); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkICCCMYK converts a 4 MP CMYK image to sRGB through the generic CMYK
// profile's LUT. No pure-Go engine does this; see the floor in RESULTS.md.
func BenchmarkICCCMYK(b *testing.B) {
	const w, h = 2048, 2048
	src := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.CMYK8)
	for i := range src.Pix8 {
		src.Pix8[i] = uint8(i*7 + i>>9)
	}
	tr, err := oneimage.NewColorTransform(oneimage.GenericCMYK(), oneimage.SRGB())
	if err != nil {
		b.Fatal(err)
	}
	out, err := tr.Convert(src)
	if err != nil || out.Rect != src.Rect {
		b.Fatal("convert check failed", err)
	}
	b.SetBytes(int64(len(src.Pix8)))
	b.ReportAllocs()
	b.ReportMetric(float64(w*h)/1e6, "MP")
	for b.Loop() {
		if _, err := tr.Convert(src); err != nil {
			b.Fatal(err)
		}
	}
}

func toNRGBAPix(p []uint8) color.NRGBA { return color.NRGBA{R: p[0], G: p[1], B: p[2], A: p[3]} }
