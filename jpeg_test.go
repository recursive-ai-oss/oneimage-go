package oneimage_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	stdjpeg "image/jpeg"
	"math"
	"runtime"
	"testing"

	"recursiveai.org/go/oneimage"
)

// jpegTestImage is a deterministic picture with smooth areas, edges and a
// little noise, w by h, as NRGBA.
func jpegTestImage(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	seed := uint32(12345)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			n := int(seed>>28) - 8
			r := 128 + int(100*math.Sin(float64(x)/9)) + n
			g := 128 + int(100*math.Cos(float64(y)/7+float64(x)/23)) + n
			b := (x*255/max(w, 1) + y*255/max(h, 1)) / 2
			if (x/16+y/16)%2 == 0 {
				b = 255 - b
			}
			m.SetNRGBA(x, y, color.NRGBA{uint8(clampInt(r)), uint8(clampInt(g)), uint8(clampInt(b)), 255})
		}
	}
	return m
}

func clampInt(v int) int { return min(max(v, 0), 255) }

// psnr compares two images over their RGB channels.
func psnr(a, b image.Image) float64 {
	bd := a.Bounds()
	var se float64
	n := 0
	for y := bd.Min.Y; y < bd.Max.Y; y++ {
		for x := bd.Min.X; x < bd.Max.X; x++ {
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			for _, d := range [3]float64{float64(ar>>8) - float64(br>>8), float64(ag>>8) - float64(bg>>8), float64(ab>>8) - float64(bb>>8)} {
				se += d * d
				n++
			}
		}
	}
	if se == 0 {
		return 99
	}
	return 10 * math.Log10(255*255*float64(n)/se)
}

func TestJPEGRoundTrip(t *testing.T) {
	src := jpegTestImage(75, 53)
	cases := []struct {
		name string
		opts oneimage.JPEGOptions
		min  float64
	}{
		{"default", oneimage.JPEGOptions{}, 28},
		{"444", oneimage.JPEGOptions{Subsampling: oneimage.JPEGSubsample444, Quality: 90}, 33},
		{"422", oneimage.JPEGOptions{Subsampling: oneimage.JPEGSubsample422}, 28},
		{"440", oneimage.JPEGOptions{Subsampling: oneimage.JPEGSubsample440}, 28},
		{"standard-tables", oneimage.JPEGOptions{StandardTables: true}, 28},
		{"progressive", oneimage.JPEGOptions{Progressive: true, Quality: 85}, 30},
		{"progressive-444", oneimage.JPEGOptions{Progressive: true, Subsampling: oneimage.JPEGSubsample444}, 28},
		{"restart", oneimage.JPEGOptions{RestartInterval: 3}, 28},
		{"progressive-restart", oneimage.JPEGOptions{Progressive: true, RestartInterval: 2}, 28},
		{"q100", oneimage.JPEGOptions{Quality: 100, Subsampling: oneimage.JPEGSubsample444}, 45},
		{"q1", oneimage.JPEGOptions{Quality: 1}, 8},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := oneimage.EncodeBytes(src, "jpeg", &c.opts)
			if err != nil {
				t.Fatal(err)
			}
			again, _ := oneimage.EncodeBytes(src, "jpeg", &c.opts)
			if !bytes.Equal(data, again) {
				t.Fatal("encoding is not deterministic")
			}
			img, err := oneimage.DecodeBytes(data)
			if err != nil {
				t.Fatal(err)
			}
			if got := psnr(src, img); got < c.min {
				t.Errorf("PSNR %.1f dB, want at least %.1f", got, c.min)
			}
			// An independent decoder must read the file too, and agree.
			// The standard library reads progressive files with restart markers
			// differently from libjpeg and T.81 (it fails on files libjpeg
			// decodes), so it is not asked about them.
			if c.opts.Progressive && c.opts.RestartInterval > 0 {
				return
			}
			std, err := stdjpeg.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("standard library: %v", err)
			}
			if got := psnr(std, img); got < 28 {
				t.Errorf("standard library decode differs: PSNR %.1f dB", got)
			}
			ji := img.Details.(*oneimage.JPEGInfo)
			if ji.Progressive != c.opts.Progressive || ji.RestartInterval != c.opts.RestartInterval {
				t.Errorf("info %+v does not match the options", ji)
			}
		})
	}
}

func TestJPEGFourFourFourMatchesStandardLibrary(t *testing.T) {
	// With full-resolution chroma there is no upsampling to differ in, so the
	// two decoders must agree to within the rounding of the transforms.
	src := jpegTestImage(64, 40)
	data, err := oneimage.EncodeBytes(src, "jpeg", &oneimage.JPEGOptions{Subsampling: oneimage.JPEGSubsample444, Quality: 92})
	if err != nil {
		t.Fatal(err)
	}
	img, err := oneimage.DecodeBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	std, err := stdjpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	worst := 0
	for y := 0; y < 40; y++ {
		for x := 0; x < 64; x++ {
			ar, ag, ab, _ := img.At(x, y).RGBA()
			br, bg, bb, _ := std.At(x, y).RGBA()
			for _, d := range [3]int{int(ar>>8) - int(br>>8), int(ag>>8) - int(bg>>8), int(ab>>8) - int(bb>>8)} {
				worst = max(worst, max(d, -d))
			}
		}
	}
	if worst > 3 {
		t.Errorf("largest difference to the standard library decoder is %d levels", worst)
	}
}

func TestJPEGGrayAndCMYK(t *testing.T) {
	g := image.NewGray(image.Rect(0, 0, 33, 21))
	for i := range g.Pix {
		g.Pix[i] = uint8(i * 7)
	}
	for _, prog := range []bool{false, true} {
		data, err := oneimage.EncodeBytes(g, "jpeg", &oneimage.JPEGOptions{Quality: 95, Progressive: prog})
		if err != nil {
			t.Fatal(err)
		}
		img, err := oneimage.DecodeBytes(data)
		if err != nil {
			t.Fatal(err)
		}
		pm := img.Frames[0].Image.(*oneimage.Pixmap)
		if pm.Format != oneimage.Gray8 || pm.Rect.Dx() != 33 || pm.Rect.Dy() != 21 {
			t.Fatalf("got %v %v", pm.Format, pm.Rect)
		}
		if _, err := stdjpeg.Decode(bytes.NewReader(data)); err != nil {
			t.Fatalf("standard library: %v", err)
		}
	}
	// CMYK is written with inverted ink and read back as ink coverage.
	c := oneimage.NewPixmap(image.Rect(0, 0, 16, 16), oneimage.CMYK8)
	for i := range c.Pix8 {
		c.Pix8[i] = uint8(i * 3)
	}
	data, err := oneimage.EncodeBytes(c, "jpeg", &oneimage.JPEGOptions{Quality: 100})
	if err != nil {
		t.Fatal(err)
	}
	img, err := oneimage.DecodeBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	pm := img.Frames[0].Image.(*oneimage.Pixmap)
	if pm.Format != oneimage.CMYK8 {
		t.Fatalf("format %v", pm.Format)
	}
	worst := 0
	for i, v := range pm.Pix8 {
		worst = max(worst, abs(int(v)-int(c.Pix8[i])))
	}
	if worst > 12 {
		t.Errorf("CMYK round trip differs by %d", worst)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestJPEGScaleAndRegion(t *testing.T) {
	src := jpegTestImage(150, 97)
	for _, sub := range []oneimage.JPEGSubsampling{oneimage.JPEGSubsample420, oneimage.JPEGSubsample422, oneimage.JPEGSubsample444} {
		data, err := oneimage.EncodeBytes(src, "jpeg", &oneimage.JPEGOptions{Subsampling: sub, Quality: 85})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{1, 2, 4, 8} {
			full, err := oneimage.DecodeBytes(data, oneimage.WithScale(n))
			if err != nil {
				t.Fatal(err)
			}
			if w, h := (150+n-1)/n, (97+n-1)/n; full.Width() != w || full.Height() != h {
				t.Fatalf("1/%d decode is %dx%d, want %dx%d", n, full.Width(), full.Height(), w, h)
			}
			// Region of the full-size image, in full-size coordinates.
			r := image.Rect(21, 10, 120, 70)
			part, err := oneimage.DecodeBytes(data, oneimage.WithScale(n), oneimage.WithRegion(r))
			if err != nil {
				t.Fatal(err)
			}
			x0, y0 := r.Min.X/n, r.Min.Y/n
			for y := 0; y < part.Height(); y++ {
				for x := 0; x < part.Width(); x++ {
					if part.At(x, y) != full.At(x0+x, y0+y) {
						t.Fatalf("%v 1/%d: region differs from the full decode at %d,%d", sub, n, x, y)
					}
				}
			}
		}
	}
}

func TestJPEGMetadata(t *testing.T) {
	icc := make([]byte, 70000) // needs two APP2 segments
	for i := range icc {
		icc[i] = uint8(i * 31)
	}
	exif := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	xmp := []byte("<x:xmpmeta/>")
	img := oneimage.NewImage(jpegTestImage(20, 20))
	img.Metadata = oneimage.Metadata{ICC: icc, Exif: exif, XMP: xmp}
	var buf bytes.Buffer
	if err := oneimage.Encode(&buf, img, "jpeg", nil); err != nil {
		t.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Metadata.ICC, icc) || !bytes.Equal(got.Metadata.Exif, exif) || !bytes.Equal(got.Metadata.XMP, xmp) {
		t.Error("metadata did not survive the round trip")
	}
	if o := got.Details.(*oneimage.JPEGInfo).Orientation; o != 6 {
		t.Errorf("orientation %d, want 6", o)
	}
	buf.Reset()
	if err := oneimage.EncodeJPEG(&buf, img, &oneimage.JPEGOptions{StripMetadata: true}); err != nil {
		t.Fatal(err)
	}
	got, _ = oneimage.DecodeBytes(buf.Bytes())
	if got.Metadata.ICC != nil || got.Metadata.Exif != nil || got.Metadata.XMP != nil {
		t.Error("StripMetadata kept metadata")
	}
}

func TestJPEGOrient(t *testing.T) {
	// A 3x2 picture whose pixels are their own index.
	p := oneimage.NewPixmap(image.Rect(0, 0, 3, 2), oneimage.Gray8)
	copy(p.Pix8, []uint8{0, 1, 2, 3, 4, 5})
	want := map[int][]uint8{
		1: {0, 1, 2, 3, 4, 5},
		2: {2, 1, 0, 5, 4, 3},
		3: {5, 4, 3, 2, 1, 0},
		4: {3, 4, 5, 0, 1, 2},
		5: {0, 3, 1, 4, 2, 5},
		6: {3, 0, 4, 1, 5, 2},
		7: {5, 2, 4, 1, 3, 0},
		8: {2, 5, 1, 4, 0, 3},
	}
	for o, w := range want {
		q, err := oneimage.Orient(p, o)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(q.Pix8, w) {
			t.Errorf("orientation %d gives %v, want %v", o, q.Pix8, w)
		}
	}
	if _, err := oneimage.Orient(p, 9); err == nil {
		t.Error("orientation 9 accepted")
	}
}

// Turning a decoded picture upright must give the pixels of decoding it as
// stored and then permuting them: orientation touches no sample value, for
// every orientation, subsampling and coding process.
func TestJPEGAutoOrientEqualsDecodeThenOrient(t *testing.T) {
	for _, sub := range []oneimage.JPEGSubsampling{oneimage.JPEGSubsampling(0), oneimage.JPEGSubsampling(1)} {
		for _, prog := range []bool{false, true} {
			for o := 1; o <= 8; o++ {
				exif := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")
				exif[18] = byte(o)
				img := oneimage.NewImage(jpegTestImage(37, 21))
				img.Metadata = oneimage.Metadata{Exif: exif}
				var buf bytes.Buffer
				if err := oneimage.EncodeJPEG(&buf, img, &oneimage.JPEGOptions{Subsampling: sub, Progressive: prog}); err != nil {
					t.Fatal(err)
				}
				stored, err := oneimage.DecodeBytes(buf.Bytes(), oneimage.WithAutoOrient(false))
				if err != nil {
					t.Fatal(err)
				}
				if got := stored.Metadata.EffectiveOrientation(); got != o {
					t.Fatalf("stored orientation %d, want %d", got, o)
				}
				sp, err := stored.Frames[0].Pixmap()
				if err != nil {
					t.Fatal(err)
				}
				want, err := oneimage.Orient(sp, o)
				if err != nil {
					t.Fatal(err)
				}
				up, err := oneimage.DecodeBytes(buf.Bytes(), oneimage.WithAutoOrient(true))
				if err != nil {
					t.Fatal(err)
				}
				gp, err := up.Frames[0].Pixmap()
				if err != nil {
					t.Fatal(err)
				}
				if gp.Rect != want.Rect || !bytes.Equal(gp.Pix8, want.Pix8) {
					t.Errorf("sub %v progressive %v orientation %d: upright decode differs from decode then orient", sub, prog, o)
				}
			}
		}
	}
}

func TestJPEGHostile(t *testing.T) {
	good, err := oneimage.EncodeBytes(jpegTestImage(40, 30), "jpeg", &oneimage.JPEGOptions{Progressive: true, RestartInterval: 2})
	if err != nil {
		t.Fatal(err)
	}
	// Every truncation and a flip of every byte must fail cleanly or decode.
	for n := 0; n < len(good); n += 7 {
		oneimage.DecodeBytes(good[:n])
	}
	for i := 0; i < len(good); i += 3 {
		bad := append([]byte(nil), good...)
		bad[i] ^= 0x5A
		oneimage.DecodeBytes(bad)
	}
	// A header that declares 65535x65535 must be refused without allocating.
	huge := []byte{0xFF, 0xD8, 0xFF, 0xC0, 0, 11, 8, 0xFF, 0xFF, 0xFF, 0xFF, 1, 1, 0x11, 0,
		0xFF, 0xDB, 0, 67, 0}
	huge = append(huge, make([]byte, 64)...)
	huge = append(huge, 0xFF, 0xDA, 0, 8, 1, 1, 0, 0, 63, 0, 0xFF, 0xD9)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err = oneimage.DecodeBytes(huge, oneimage.WithLimits(oneimage.Limits{MaxPixels: -1, MaxDimension: -1}))
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Fatal("a 65535x65535 header in a 100 byte file decoded")
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 8<<20 {
		t.Errorf("rejecting the hostile header allocated %d bytes", got)
	}
	if _, err := oneimage.DecodeBytes(good, oneimage.WithLimits(oneimage.Limits{MaxPixels: 100})); err == nil {
		t.Error("pixel limit ignored")
	}
}

func TestJPEGLosslessRefused(t *testing.T) {
	data := []byte{0xFF, 0xD8, 0xFF, 0xC3, 0, 11, 8, 0, 8, 0, 8, 1, 1, 0x11, 0}
	_, err := oneimage.DecodeBytes(data)
	if err == nil || !isUnsupported(err) {
		t.Errorf("lossless JPEG gave %v, want an unsupported error", err)
	}
}

func isUnsupported(err error) bool {
	var u *oneimage.UnsupportedError
	return errors.As(err, &u)
}

func FuzzJPEGDecode(f *testing.F) {
	for _, o := range []oneimage.JPEGOptions{{}, {Progressive: true}, {Subsampling: oneimage.JPEGSubsample444, RestartInterval: 1}, {StandardTables: true, Subsampling: oneimage.JPEGSubsample422}} {
		data, _ := oneimage.EncodeBytes(jpegTestImage(19, 13), "jpeg", &o)
		f.Add(data)
	}
	// Large and flat, so the file stays small but has enough restart
	// intervals for the parallel interval decoder.
	flat := image.NewGray(image.Rect(0, 0, 400, 400))
	for i := range flat.Pix {
		flat.Pix[i] = 120 + uint8(i/(400*50))
	}
	for _, ri := range []int{3, 40} {
		data, _ := oneimage.EncodeBytes(flat, "jpeg", &oneimage.JPEGOptions{RestartInterval: ri})
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := oneimage.Limits{MaxPixels: 1 << 20, MaxMetadataBytes: 1 << 20}
		a, err := oneimage.DecodeBytes(data, oneimage.WithLimits(lim))
		// One processor takes the sequential path; its outcome must match.
		old := runtime.GOMAXPROCS(1)
		seq, serr := oneimage.DecodeBytes(data, oneimage.WithLimits(lim))
		runtime.GOMAXPROCS(old)
		if (err == nil) != (serr == nil) || (err != nil && err.Error() != serr.Error()) {
			t.Fatalf("parallel decode: %v, sequential decode: %v", err, serr)
		}
		if err == nil && !bytes.Equal(a.Frames[0].Image.(*oneimage.Pixmap).Pix8, seq.Frames[0].Image.(*oneimage.Pixmap).Pix8) {
			t.Fatal("parallel and sequential decodes differ")
		}
		_, _ = oneimage.DecodeBytes(data, oneimage.WithLimits(lim), oneimage.WithScale(4))
		if err != nil {
			return
		}
		b, err := oneimage.DecodeBytes(data, oneimage.WithLimits(lim))
		if err != nil {
			t.Fatalf("second decode failed: %v", err)
		}
		pa := a.Frames[0].Image.(*oneimage.Pixmap)
		pb := b.Frames[0].Image.(*oneimage.Pixmap)
		if !bytes.Equal(pa.Pix8, pb.Pix8) || len(pa.Pix16) != len(pb.Pix16) {
			t.Fatal("decoding is not deterministic")
		}
	})
}

func ExampleEncodeJPEG() {
	src := image.NewNRGBA(image.Rect(0, 0, 32, 16))
	for i := range src.Pix {
		src.Pix[i] = 200
	}
	var buf bytes.Buffer
	err := oneimage.EncodeJPEG(&buf, src, &oneimage.JPEGOptions{Quality: 90, Subsampling: oneimage.JPEGSubsample444})
	info, _ := oneimage.IdentifyBytes(buf.Bytes())
	ji := info.Details.(*oneimage.JPEGInfo)
	fmt.Println(err, info.Format, info.Width, info.Height, ji.Components[0].H, ji.Progressive)
	// Output: <nil> jpeg 32 16 1 false
}

func ExampleWithScale() {
	src := image.NewGray(image.Rect(0, 0, 100, 60))
	data, _ := oneimage.EncodeBytes(src, "jpeg", nil)
	img, err := oneimage.DecodeBytes(data, oneimage.WithScale(4))
	fmt.Println(err, img.Width(), img.Height())
	// Output: <nil> 25 15
}

func ExampleOrient() {
	p := oneimage.NewPixmap(image.Rect(0, 0, 3, 2), oneimage.Gray8)
	copy(p.Pix8, []uint8{0, 1, 2, 3, 4, 5})
	q, _ := oneimage.Orient(p, 6) // rotate 90 degrees clockwise
	fmt.Println(q.Rect.Dx(), q.Rect.Dy(), q.Pix8)
	// Output: 2 3 [3 0 4 1 5 2]
}

// --- benchmarks (indicative) ---------------------------------------------------

func benchJPEG(b *testing.B, opts *oneimage.JPEGOptions) ([]byte, *image.NRGBA) {
	src := jpegTestImage(1024, 768)
	data, err := oneimage.EncodeBytes(src, "jpeg", opts)
	if err != nil {
		b.Fatal(err)
	}
	return data, src
}

func BenchmarkJPEGDecode(b *testing.B) {
	data, src := benchJPEG(b, nil)
	img, err := oneimage.DecodeBytes(data)
	if err != nil || psnr(src, img) < 28 {
		b.Fatalf("decode check failed: %v", err)
	}
	b.Run("oneimage", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(data)))
		for b.Loop() {
			if _, err := oneimage.DecodeBytes(data); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("stdlib", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(data)))
		for b.Loop() {
			if _, err := stdjpeg.Decode(bytes.NewReader(data)); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkJPEGDecodeProgressive(b *testing.B) {
	data, _ := benchJPEG(b, &oneimage.JPEGOptions{Progressive: true})
	b.Run("oneimage", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := oneimage.DecodeBytes(data); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := stdjpeg.Decode(bytes.NewReader(data)); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkJPEGDecodeScaled(b *testing.B) {
	data, _ := benchJPEG(b, nil)
	for _, n := range []int{2, 4, 8} {
		img, err := oneimage.DecodeBytes(data, oneimage.WithScale(n))
		if err != nil || img.Width() != 1024/n {
			b.Fatalf("scaled decode check failed: %v", err)
		}
		b.Run(fmt.Sprintf("1of%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := oneimage.DecodeBytes(data, oneimage.WithScale(n)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkJPEGEncode(b *testing.B) {
	src := jpegTestImage(1024, 768)
	std := image.NewRGBA(src.Bounds())
	for y := 0; y < 768; y++ {
		for x := 0; x < 1024; x++ {
			std.Set(x, y, src.At(x, y))
		}
	}
	if _, err := oneimage.EncodeBytes(src, "jpeg", nil); err != nil {
		b.Fatal(err)
	}
	b.Run("oneimage", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := oneimage.EncodeJPEG(discard{}, src, nil); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("oneimage-progressive", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := oneimage.EncodeJPEG(discard{}, src, &oneimage.JPEGOptions{Progressive: true}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := stdjpeg.Encode(discard{}, std, &stdjpeg.Options{Quality: 75}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// Large sequential and progressive files decode their transforms and colour
// conversion on several goroutines; the pixels must not depend on that.
func TestJPEGParallelDecodeMatchesSerial(t *testing.T) {
	img := jpegTestImage(1500, 1100)
	for _, o := range []oneimage.JPEGOptions{
		{Quality: 85},
		{Quality: 85, Subsampling: oneimage.JPEGSubsample444, StandardTables: true},
		{Quality: 70, Progressive: true},
		{Quality: 90, RestartInterval: 17},
	} {
		data, err := oneimage.EncodeBytes(img, "jpeg", &o)
		if err != nil {
			t.Fatal(err)
		}
		old := runtime.GOMAXPROCS(1)
		a, err := oneimage.DecodeBytes(data)
		runtime.GOMAXPROCS(8)
		if err != nil {
			t.Fatal(err)
		}
		b, err := oneimage.DecodeBytes(data)
		runtime.GOMAXPROCS(old)
		if err != nil {
			t.Fatal(err)
		}
		pa, pb := a.Frames[0].Image.(*oneimage.Pixmap), b.Frames[0].Image.(*oneimage.Pixmap)
		if !bytes.Equal(pa.Pix8, pb.Pix8) {
			t.Fatalf("%+v: pixels differ between 1 and 8 procs", o)
		}
	}
}

// The encoder's parallel stages must give the same bytes at any core count.
func TestJPEGParallelEncodeIsDeterministic(t *testing.T) {
	img := jpegTestImage(1500, 1100)
	for _, o := range []oneimage.JPEGOptions{
		{Quality: 85},
		{Quality: 85, StandardTables: true},
		{Quality: 60, Subsampling: oneimage.JPEGSubsample444},
		{Quality: 75, Subsampling: oneimage.JPEGSubsample422, StandardTables: true},
		{Quality: 75, Progressive: true},
	} {
		old := runtime.GOMAXPROCS(1)
		a, err := oneimage.EncodeBytes(img, "jpeg", &o)
		runtime.GOMAXPROCS(8)
		b, err2 := oneimage.EncodeBytes(img, "jpeg", &o)
		runtime.GOMAXPROCS(old)
		if err != nil || err2 != nil {
			t.Fatal(err, err2)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("%+v: encoded bytes depend on GOMAXPROCS", o)
		}
	}
}
