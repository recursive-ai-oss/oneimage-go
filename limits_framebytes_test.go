package oneimage

import (
	"errors"
	"image"
	"image/color"
	"runtime"
	"testing"
)

// flatTestImage is a large image that compresses to almost nothing, so a
// frame-bytes failure cannot hide behind the expansion-ratio check.
func flatTestImage(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		c := color.NRGBA{uint8(y / 8), 40, 200, 255}
		for x := 0; x < w; x++ {
			o := y*m.Stride + 4*x
			m.Pix[o], m.Pix[o+1], m.Pix[o+2], m.Pix[o+3] = c.R, c.G, c.B, c.A
		}
	}
	return m
}

// Every whole-frame decode path checks MaxFrameBytes from the header, before
// it allocates the frame: the heap grows by far less than the frame would take.
func TestMaxFrameBytesBeforeAllocation(t *testing.T) {
	const side = 1200 // 5.7 MB as RGBA, 1.4 MB as gray
	flat := flatTestImage(side, side)
	gray := image.NewGray(image.Rect(0, 0, side, side))
	cases := []struct {
		name, format string
		img          image.Image
		opts         any
	}{
		{"png-rgba", "png", flat, nil},
		{"png-gray", "png", gray, nil},
		{"jpeg", "jpeg", flat, nil},
		{"jpeg-gray", "jpeg", gray, nil},
		{"jpeg-progressive", "jpeg", flat, &JPEGOptions{Progressive: true}},
		{"gif", "gif", flat, nil},
		{"bmp", "bmp", flat, nil},
		{"tiff", "tiff", flat, nil},
		{"tiff-lzw", "tiff", flat, &TIFFOptions{Compression: TIFFCompressionLZW}},
		{"webp-lossless", "webp", flat, &WebPOptions{Lossless: true}},
		{"webp-lossy", "webp", flat, nil},
	}
	lim := DefaultLimits()
	lim.MaxFrameBytes = 1 << 20
	for _, c := range cases {
		data, err := EncodeBytes(c.img, c.format, c.opts)
		if err != nil {
			t.Fatalf("%s: encode: %v", c.name, err)
		}
		// The limit is generous enough for the file to decode under the default.
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, err = DecodeBytes(data, WithLimits(lim))
		runtime.ReadMemStats(&after)
		var le *LimitError
		if !errors.As(err, &le) || le.Limit != "frame bytes" {
			t.Errorf("%s: err = %v, want a frame bytes LimitError", c.name, err)
			continue
		}
		// The lossless WebP decoder doubles its pixel buffer as data arrives, so up
		// to the limit it allocates about three times that in all; a full decode
		// of this frame would take over 11 MB.
		bound := uint64(1 << 20)
		switch c.name {
		case "webp-lossless":
			bound = 5 << 20
		case "webp-lossy":
			bound = 3 << 20 // its planes grow the same way
		}
		if grown := after.TotalAlloc - before.TotalAlloc; grown > bound {
			t.Errorf("%s: %d bytes allocated before the limit fired", c.name, grown)
		}
	}
}

func TestMaxFrameBytesICO(t *testing.T) {
	lim := DefaultLimits()
	lim.MaxFrameBytes = 1000
	data, err := EncodeBytes(flatTestImage(64, 64), "ico", nil)
	if err != nil {
		t.Fatal(err)
	}
	var le *LimitError
	if _, err := DecodeBytes(data, WithLimits(lim)); !errors.As(err, &le) || le.Limit != "frame bytes" {
		t.Errorf("ico: err = %v, want a frame bytes LimitError", err)
	}
}
