package oneimage

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math/rand"
	"runtime"
	"testing"
)

// The 8-bit alpha-mode conversion goes through tables; it must give the bytes
// of the general 16-bit path for every alpha and colour value.
func TestConvertU8AlphaModeMatchesGeneralPath(t *testing.T) {
	for _, pair := range [][2]PixelFormat{{RGBA8Premul, RGBA8}, {RGBA8, RGBA8Premul}, {(PixelFormat{Gray, Uint8, AlphaPremultiplied}), GrayAlpha8}, {GrayAlpha8, (PixelFormat{Gray, Uint8, AlphaPremultiplied})}} {
		src, dst := pair[0], pair[1]
		nc := src.Channels()
		p := NewPixmap(image.Rect(0, 0, 256, 256), src)
		for a := 0; a < 256; a++ {
			for c := 0; c < 256; c++ {
				o := (a*256 + c) * nc
				for k := 0; k < nc-1; k++ {
					p.Pix8[o+k] = uint8(c)
				}
				p.Pix8[o+nc-1] = uint8(a)
			}
		}
		fast, err := p.Convert(dst)
		if err != nil {
			t.Fatal(err)
		}
		slow := NewPixmap(p.Rect, dst)
		convertViaU16(p, slow)
		if !bytes.Equal(fast.Pix8, slow.Pix8) {
			t.Fatalf("%v to %v: table conversion differs from the general path", src, dst)
		}
	}
}

// Box averaging has unrolled forms for three and four channels; they must
// give the bits of the general loop.
func TestResizeBoxRowUnrolledMatchesGeneral(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for _, nc := range []int{3, 4} {
		for _, n := range []int{7, 64, 101} {
			src := make([]float32, n*nc)
			for i := range src {
				src[i] = rng.Float32()
			}
			for _, f := range []int{2, 3, 7} {
				m := (n + f - 1) / f
				got, want := make([]float32, m*nc), make([]float32, m*nc)
				resizeBoxRow(got, src, f, nc)
				for o := 0; o < m; o++ {
					lo, hi := o*f, min(o*f+f, n)
					inv := 1 / float32(hi-lo)
					for c := 0; c < nc; c++ {
						var a float32
						for i := lo; i < hi; i++ {
							a += src[i*nc+c]
						}
						want[o*nc+c] = a * inv
					}
				}
				for i := range got {
					if got[i] != want[i] {
						t.Fatalf("nc=%d n=%d f=%d: sample %d differs", nc, n, f, i)
					}
				}
			}
		}
	}
}

// A premultiplied image with no transparent pixel resizes as if straight.
func TestResizePremultipliedOpaqueMatchesStraight(t *testing.T) {
	rng := rand.New(rand.NewSource(8))
	rgba := image.NewRGBA(image.Rect(0, 0, 300, 200))
	nrgba := image.NewNRGBA(rgba.Rect)
	for y := 0; y < 200; y++ {
		for x := 0; x < 300; x++ {
			c := color.NRGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255}
			rgba.Set(x, y, c)
			nrgba.Set(x, y, c)
		}
	}
	a, err := Resize(77, 0).Apply(NewImage(rgba))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Resize(77, 0).Apply(NewImage(nrgba))
	if err != nil {
		t.Fatal(err)
	}
	if d, _, err := imageDiff(a.Frames[0].Image, b.Frames[0].Image); err != nil || d != 0 {
		t.Fatalf("opaque premultiplied and straight inputs differ (max %v, err %v)", d, err)
	}
}

func imageDiff(a, b image.Image) (maxD float64, n int, err error) {
	if a.Bounds() != b.Bounds() {
		return 0, 0, errors.New("bounds differ")
	}
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ar, ag, ab, aa := a.At(x, y).RGBA()
			br, bg, bb, ba := b.At(x, y).RGBA()
			for _, d := range []int{int(ar) - int(br), int(ag) - int(bg), int(ab) - int(bb), int(aa) - int(ba)} {
				if d < 0 {
					d = -d
				}
				if float64(d) > maxD {
					maxD = float64(d)
				}
			}
		}
	}
	return maxD, n, nil
}

// Large PNGs inflate and unfilter on separate goroutines, and encode in
// bands: the pixels read back exactly, a cut-off file is still an error, and
// the encoded bytes do not depend on the number of processors.
func TestPNGPipelineAndBands(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	m := image.NewNRGBA(image.Rect(0, 0, 700, 900))
	for y := 0; y < 900; y++ {
		for x := 0; x < 700; x++ {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x/3 + rng.Intn(4)), uint8(y / 4), uint8(x ^ y), uint8(200 + rng.Intn(56))})
		}
	}
	old := runtime.GOMAXPROCS(1)
	a, err := EncodeBytes(m, "png", nil)
	runtime.GOMAXPROCS(8)
	b, err2 := EncodeBytes(m, "png", nil)
	runtime.GOMAXPROCS(old)
	if err != nil || err2 != nil {
		t.Fatal(err, err2)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("PNG bytes depend on GOMAXPROCS")
	}
	got, err := DecodeBytes(a)
	if err != nil {
		t.Fatal(err)
	}
	if d, _, err := imageDiff(got.Frames[0].Image, m); err != nil || d != 0 {
		t.Fatalf("round trip differs (max %v, err %v)", d, err)
	}
	for _, cut := range []int{len(a) / 2, len(a) - 20} {
		if _, err := DecodeBytes(a[:cut]); err == nil {
			t.Fatalf("PNG cut at %d decoded without error", cut)
		}
	}
}

// BMP rows are written in bands, bottom up; band edges must not show.
func TestBMPBandsRoundTrip(t *testing.T) {
	for _, h := range []int{1, 2, 255, 700} {
		m := image.NewNRGBA(image.Rect(0, 0, 301, h))
		for y := 0; y < h; y++ {
			for x := 0; x < 301; x++ {
				m.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), uint8(x + y), 255})
			}
		}
		data, err := EncodeBytes(m, "bmp", nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeBytes(data)
		if err != nil {
			t.Fatal(err)
		}
		if d, _, err := imageDiff(got.Frames[0].Image, m); err != nil || d != 0 {
			t.Fatalf("height %d: round trip differs (max %v, err %v)", h, d, err)
		}
	}
}

// Strips compress side by side; the file may not depend on the processors.
func TestTIFFStripsDeterministic(t *testing.T) {
	rng := rand.New(rand.NewSource(6))
	m := image.NewNRGBA(image.Rect(0, 0, 400, 600))
	for i := range m.Pix {
		m.Pix[i] = uint8(rng.Intn(5)*40 + i/3000)
	}
	for _, c := range []TIFFCompression{TIFFCompressionLZW, TIFFCompressionDeflate, TIFFCompressionPackBits} {
		old := runtime.GOMAXPROCS(1)
		a, err := EncodeBytes(m, "tiff", &TIFFOptions{Compression: c, Predictor: true})
		runtime.GOMAXPROCS(8)
		b, err2 := EncodeBytes(m, "tiff", &TIFFOptions{Compression: c, Predictor: true})
		runtime.GOMAXPROCS(old)
		if err != nil || err2 != nil || !bytes.Equal(a, b) {
			t.Fatalf("%v: bytes depend on GOMAXPROCS (%v, %v)", c, err, err2)
		}
		got, err := DecodeBytes(a)
		if err != nil {
			t.Fatal(err)
		}
		if d, _, err := imageDiff(got.Frames[0].Image, m); err != nil || d != 0 {
			t.Fatalf("%v: round trip differs (max %v, err %v)", c, d, err)
		}
	}
}
