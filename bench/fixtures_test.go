package bench

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"sync"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/bench/corpus"
)

// once caches a fixture by key so the generators run once per process.
var (
	cacheMu sync.Mutex
	cache   = map[string]any{}
)

func memo[T any](key string, mk func() T) T {
	cacheMu.Lock()
	v, ok := cache[key]
	cacheMu.Unlock()
	if ok {
		return v.(T)
	}
	t := mk() // outside the lock: generators may use memo themselves
	cacheMu.Lock()
	cache[key] = t
	cacheMu.Unlock()
	return t
}

type named struct {
	name string
	img  image.Image
}

func pngSources() []named {
	return memo("pngsrc", func() []named {
		return []named{
			{"photo", corpus.Photo(2048, 1536, 1)},
			{"ui", corpus.UI(1920, 1080, 2)},
			{"alpha", corpus.Alpha(1024, 768, 3)},
			{"deep", corpus.Deep(1024, 768, 4)},
			{"palette", corpus.Paletted(1024, 768, 5)},
			{"gray", corpus.Gray(2048, 1536, 6)},
		}
	})
}

func stdPNG(img image.Image) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func photoJPEGSource(w, h int) *image.RGBA {
	return memo(fmt.Sprintf("jpgsrc%dx%d", w, h), func() *image.RGBA { return corpus.Photo(w, h, 11) })
}

// pixels returns the image as 16-bit non-premultiplied-agnostic RGBA values,
// row by row, so any two image types compare by what they show.
func rowRGBA64(img image.Image, y int, dst []color.RGBA64) {
	b := img.Bounds()
	for x := 0; x < b.Dx(); x++ {
		r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
		dst[x] = color.RGBA64{uint16(r), uint16(g), uint16(bl), uint16(a)}
	}
}

// diff compares two images value by value and returns the largest and the
// mean absolute channel difference in 8-bit levels, or an error when sizes
// differ. Compare at 16 bits for lossless rows by asking for max == 0.
func diff(a, b image.Image) (maxD, mean float64, err error) {
	ba, bb := a.Bounds(), b.Bounds()
	if ba.Dx() != bb.Dx() || ba.Dy() != bb.Dy() {
		return 0, 0, fmt.Errorf("size %v vs %v", ba, bb)
	}
	ra, rb := make([]color.RGBA64, ba.Dx()), make([]color.RGBA64, ba.Dx())
	var sum float64
	for y := 0; y < ba.Dy(); y++ {
		rowRGBA64(a, y, ra)
		rowRGBA64(b, y, rb)
		for x := range ra {
			for _, p := range [4][2]uint16{{ra[x].R, rb[x].R}, {ra[x].G, rb[x].G}, {ra[x].B, rb[x].B}, {ra[x].A, rb[x].A}} {
				d := math.Abs(float64(p[0])-float64(p[1])) / 257
				sum += d
				maxD = math.Max(maxD, d)
			}
		}
	}
	return maxD, sum / float64(ba.Dx()*ba.Dy()*4), nil
}

func mustSame(tb testing.TB, what string, a, b image.Image, maxTol, meanTol float64) {
	tb.Helper()
	m, mean, err := diff(a, b)
	if err != nil {
		tb.Fatalf("%s: %v", what, err)
	}
	if m > maxTol || mean > meanTol {
		tb.Fatalf("%s: max %.2f mean %.4f exceed tolerance (%.2f, %.4f)", what, m, mean, maxTol, meanTol)
	}
}

func oneDecode(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	im, err := oneimage.DecodeBytes(data)
	if err != nil {
		tb.Fatal(err)
	}
	return im.Frames[0].Image
}

func toRGBA(img image.Image) *image.RGBA {
	r := image.NewRGBA(img.Bounds())
	draw.Draw(r, r.Rect, img, img.Bounds().Min, draw.Src)
	return r
}

func std420(img image.Image, q int) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: q}); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func oneEncode(tb testing.TB, img image.Image, format string, opts any) []byte {
	tb.Helper()
	data, err := oneimage.EncodeBytes(img, format, opts)
	if err != nil {
		tb.Fatal(err)
	}
	return data
}
