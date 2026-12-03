package oneimage

import (
	"bytes"
	"errors"
	"image"
	"math"
	"math/rand"
	"runtime"
	"testing"
	"time"
)

// webpTestImage builds a picture with smooth areas, edges and some noise;
// with alpha it has opaque, transparent and partly transparent regions.
func webpTestImage(w, h int, alpha bool, seed int64) *Pixmap {
	rng := rand.New(rand.NewSource(seed))
	pm := NewPixmap(image.Rect(0, 0, w, h), NRGBA8)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := y*pm.Stride + 4*x
			pm.Pix8[o] = byte(128 + 100*math.Sin(float64(x)/9) + float64(rng.Intn(7)))
			pm.Pix8[o+1] = byte(128 + 100*math.Sin(float64(y)/7+float64(x)/23))
			pm.Pix8[o+2] = byte((x * y / 5) + rng.Intn(5))
			a := byte(255)
			if alpha {
				switch {
				case x < w/4:
					a = 0
				case x < w/2:
					a = byte(255 * y / max(h, 1))
				}
			}
			pm.Pix8[o+3] = a
		}
	}
	return pm
}

func webpPSNR(t *testing.T, a, b image.Image) (rgb, alpha float64) {
	t.Helper()
	qa, err := FromImage(a).Convert(NRGBA8)
	if err != nil {
		t.Fatal(err)
	}
	qb, err := FromImage(b).Convert(NRGBA8)
	if err != nil {
		t.Fatal(err)
	}
	if qa.Rect != qb.Rect {
		t.Fatalf("sizes differ: %v vs %v", qa.Rect, qb.Rect)
	}
	var se, sa float64
	n := 0
	for y := 0; y < qa.Rect.Dy(); y++ {
		for x := 0; x < qa.Rect.Dx(); x++ {
			oa, ob := y*qa.Stride+4*x, y*qb.Stride+4*x
			da := float64(qa.Pix8[oa+3]) - float64(qb.Pix8[ob+3])
			sa += da * da
			if qa.Pix8[oa+3] == 0 {
				continue
			}
			for k := 0; k < 3; k++ {
				d := float64(qa.Pix8[oa+k]) - float64(qb.Pix8[ob+k])
				se += d * d
				n++
			}
		}
	}
	psnr := func(s float64, n int) float64 {
		if s == 0 || n == 0 {
			return 99
		}
		return 10 * math.Log10(255*255/(s/float64(n)))
	}
	return psnr(se, n), psnr(sa, qa.Rect.Dx()*qa.Rect.Dy())
}

func encodeWebPBytes(t *testing.T, img image.Image, o *WebPOptions) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := EncodeWebP(&b, img, o); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWebPLosslessExact(t *testing.T) {
	for _, alpha := range []bool{false, true} {
		for _, sz := range [][2]int{{1, 1}, {7, 5}, {64, 33}, {130, 90}} {
			src := webpTestImage(sz[0], sz[1], alpha, 1)
			for effort := 0; effort <= 6; effort += 3 {
				e := effort
				if e == 0 {
					e = WebPOff
				}
				data := encodeWebPBytes(t, src, &WebPOptions{Lossless: true, Effort: e})
				got, err := DecodeBytes(data)
				if err != nil {
					t.Fatalf("alpha=%v %v effort %d: %v", alpha, sz, effort, err)
				}
				gp, _ := FromImage(got.Frames[0].Image).Convert(NRGBA8)
				if !bytes.Equal(gp.Pix8, src.Pix8) {
					t.Fatalf("alpha=%v %v effort %d: pixels differ", alpha, sz, effort)
				}
				if !bytes.Equal(data, encodeWebPBytes(t, src, &WebPOptions{Lossless: true, Effort: e})) {
					t.Fatalf("alpha=%v %v effort %d: output differs between runs", alpha, sz, effort)
				}
			}
		}
	}
}

func TestWebPLossy(t *testing.T) {
	for _, alpha := range []bool{false, true} {
		src := webpTestImage(75, 50, alpha, 2)
		for _, q := range []int{20, 75, 100} {
			data := encodeWebPBytes(t, src, &WebPOptions{Quality: q})
			got, err := DecodeBytes(data)
			if err != nil {
				t.Fatal(err)
			}
			rgb, a := webpPSNR(t, src, got.Frames[0].Image)
			if rgb < 22 {
				t.Errorf("alpha=%v q%d: RGB PSNR %.1f", alpha, q, rgb)
			}
			if a != 99 {
				t.Errorf("alpha=%v q%d: alpha is not exact (PSNR %.1f)", alpha, q, a)
			}
			info, err := IdentifyBytes(data)
			if err != nil || info.HasAlpha != alpha || info.Width != 75 {
				t.Errorf("identify: %+v %v", info, err)
			}
		}
	}
	// Higher quality never gives a larger error.
	src := webpTestImage(64, 64, false, 3)
	prev := 0.0
	for _, q := range []int{10, 40, 70, 95} {
		got, _ := DecodeBytes(encodeWebPBytes(t, src, &WebPOptions{Quality: q}))
		p, _ := webpPSNR(t, src, got.Frames[0].Image)
		if p < prev {
			t.Errorf("quality %d gave PSNR %.2f after %.2f", q, p, prev)
		}
		prev = p
	}
}

func TestWebPAnimation(t *testing.T) {
	var frames []Frame
	for i := 0; i < 4; i++ {
		pm := webpTestImage(40, 30, true, 5)
		for y := 4 * i; y < 4*i+6; y++ { // a small changing patch
			for x := 10 + 3*i; x < 18+3*i; x++ {
				copy(pm.Pix8[y*pm.Stride+4*x:], []byte{byte(40 * i), 200, 30, 255})
			}
		}
		frames = append(frames, Frame{Image: pm, Delay: time.Duration(50*(i+1)) * time.Millisecond})
	}
	for _, lossless := range []bool{true, false} {
		var b bytes.Buffer
		img := &Image{Frames: frames, LoopCount: 3}
		if err := (webpEncoder{}).Encode(&b, img, &WebPOptions{Lossless: lossless}, nil); err != nil {
			t.Fatal(err)
		}
		got, err := DecodeBytes(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Frames) != 4 || got.LoopCount != 3 {
			t.Fatalf("frames %d loops %d", len(got.Frames), got.LoopCount)
		}
		for i, f := range got.Frames {
			if f.Delay != frames[i].Delay {
				t.Errorf("frame %d delay %v", i, f.Delay)
			}
			rgb, a := webpPSNR(t, frames[i].Image, f.Image)
			if lossless && (rgb != 99 || a != 99) {
				t.Errorf("lossless frame %d differs", i)
			}
			if !lossless && (rgb < 25 || a != 99) {
				t.Errorf("lossy frame %d: PSNR %.1f alpha %.1f", i, rgb, a)
			}
		}
		if info := got.Details.(*WebPInfo); !info.Animated || info.Lossless != lossless {
			t.Errorf("details %+v", info)
		}
	}
}

func TestWebPMetadata(t *testing.T) {
	src := webpTestImage(20, 20, false, 6)
	img := &Image{Frames: []Frame{{Image: src}}, Metadata: Metadata{ICC: []byte("icc-profile!"), Exif: []byte("exif-data"), XMP: []byte("<xmp/>")}}
	for _, lossless := range []bool{true, false} {
		var b bytes.Buffer
		if err := (webpEncoder{}).Encode(&b, img, &WebPOptions{Lossless: lossless}, nil); err != nil {
			t.Fatal(err)
		}
		got, err := DecodeBytes(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Metadata.ICC, img.Metadata.ICC) || !bytes.Equal(got.Metadata.Exif, img.Metadata.Exif) || !bytes.Equal(got.Metadata.XMP, img.Metadata.XMP) {
			t.Errorf("lossless=%v: metadata changed: %+v", lossless, got.Metadata)
		}
		b.Reset()
		if err := (webpEncoder{}).Encode(&b, img, &WebPOptions{Lossless: lossless, StripMetadata: true}, nil); err != nil {
			t.Fatal(err)
		}
		got, _ = DecodeBytes(b.Bytes())
		if got.Metadata.ICC != nil || got.Metadata.Exif != nil || got.Metadata.XMP != nil {
			t.Errorf("lossless=%v: metadata not stripped", lossless)
		}
	}
}

func TestWebPExactTransparent(t *testing.T) {
	src := NewPixmap(image.Rect(0, 0, 8, 8), NRGBA8)
	for i := 0; i < 64; i++ {
		copy(src.Pix8[4*i:], []byte{byte(i * 3), 77, 200, 0})
	}
	src.Pix8[3] = 255
	for _, c := range []struct {
		exact WebPExact
		keeps bool
	}{{WebPExactDefault, true}, {WebPExactOn, true}, {WebPExactOff, false}} {
		got, err := DecodeBytes(encodeWebPBytes(t, src, &WebPOptions{Lossless: true, Exact: c.exact}))
		if err != nil {
			t.Fatal(err)
		}
		gp, _ := FromImage(got.Frames[0].Image).Convert(NRGBA8)
		if same := bytes.Equal(gp.Pix8, src.Pix8); same != c.keeps {
			t.Errorf("exact=%d: colour kept=%v, want %v", c.exact, same, c.keeps)
		}
	}
}

func TestWebPOptionErrors(t *testing.T) {
	src := webpTestImage(4, 4, false, 1)
	for _, o := range []*WebPOptions{{Quality: 101}, {Effort: 7}, {Segments: 5}, {FilterSharpness: 8}, {Exact: 9}} {
		if err := EncodeWebP(&bytes.Buffer{}, src, o); !errors.Is(err, ErrOperation) {
			t.Errorf("%+v: %v", *o, err)
		}
	}
}

// Every proper prefix of a valid file is a format error.
func TestWebPTruncations(t *testing.T) {
	for _, o := range []*WebPOptions{{Lossless: true}, {Quality: 60}} {
		src := webpTestImage(33, 21, true, 7)
		data := encodeWebPBytes(t, src, o)
		for n := 0; n < len(data); n++ {
			if _, err := DecodeBytes(data[:n]); err == nil {
				t.Fatalf("%+v: prefix of %d of %d bytes decoded", *o, n, len(data))
			} else if !errors.Is(err, ErrFormat) {
				t.Fatalf("prefix %d: %v is not a format error", n, err)
			}
		}
	}
}

func TestWebPHostileSizes(t *testing.T) {
	// A lossless stream whose prefix codes use no bits declares 16384 x 16384
	// pixels in a few bytes; it must stop at the budget without allocating
	// the image.
	// Five one-symbol prefix codes follow the header, so every pixel costs no bits.
	data := []byte("RIFF\x00\x00\x00\x00WEBPVP8L\x08\x00\x00\x00\x2f\xff\xff\xff\x0f\x88\x88\x08")
	data[4] = byte(len(data) - 8)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := DecodeBytes(data)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("a 16384 x 16384 image from a few bytes: %v", err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 400<<20 {
		t.Errorf("allocated %d MiB", alloc>>20)
	}
}

func TestWebPLimits(t *testing.T) {
	data := encodeWebPBytes(t, webpTestImage(50, 40, false, 1), &WebPOptions{Lossless: true})
	_, err := DecodeBytes(data, WithLimits(Limits{MaxPixels: 100}))
	var le *LimitError
	if !errors.As(err, &le) || !errors.Is(err, ErrLimit) {
		t.Errorf("pixel limit: %v", err)
	}
	_, err = IdentifyBytes(data, WithLimits(Limits{MaxDimension: 10}))
	if !errors.Is(err, ErrLimit) {
		t.Errorf("dimension limit on identify: %v", err)
	}
}

func FuzzWebPDecode(f *testing.F) {
	small := webpTestImage(17, 13, true, 1)
	var b bytes.Buffer
	for _, o := range []*WebPOptions{{Lossless: true}, {Quality: 50}, {Lossless: true, Effort: 6}} {
		b.Reset()
		EncodeWebP(&b, small, o)
		f.Add(append([]byte(nil), b.Bytes()...))
	}
	b.Reset()
	anim := &Image{Frames: []Frame{{Image: small, Delay: time.Second}, {Image: webpTestImage(17, 13, true, 2)}}}
	webpEncoder{}.Encode(&b, anim, &WebPOptions{Lossless: true}, nil)
	f.Add(append([]byte(nil), b.Bytes()...))
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := Limits{MaxPixels: 1 << 20, MaxFrames: 20, MaxTotalPixels: 1 << 22}
		img, err := DecodeBytes(data, WithLimits(lim))
		if err != nil {
			if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrLimit) && !errors.Is(err, ErrUnsupported) {
				t.Fatalf("error of no category: %v", err)
			}
			return
		}
		if len(img.Frames) == 0 || img.Width() <= 0 {
			t.Fatal("empty image")
		}
	})
}

func BenchmarkWebPDecodeLossy(b *testing.B) {
	data := benchWebP(b, &WebPOptions{Quality: 75})
	b.ReportAllocs()
	b.SetBytes(512 * 512 * 4)
	for b.Loop() {
		if _, err := DecodeBytes(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWebPDecodeLossless(b *testing.B) {
	data := benchWebP(b, &WebPOptions{Lossless: true})
	b.ReportAllocs()
	b.SetBytes(512 * 512 * 4)
	for b.Loop() {
		if _, err := DecodeBytes(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWebPEncodeLossy(b *testing.B) {
	benchEncode(b, &WebPOptions{Quality: 75})
}

func BenchmarkWebPEncodeLossless(b *testing.B) {
	benchEncode(b, &WebPOptions{Lossless: true})
}

func benchImage() *Pixmap { return webpTestImage(512, 512, false, 9) }

func benchWebP(b *testing.B, o *WebPOptions) []byte {
	var buf bytes.Buffer
	if err := EncodeWebP(&buf, benchImage(), o); err != nil {
		b.Fatal(err)
	}
	if _, err := DecodeBytes(buf.Bytes()); err != nil { // correctness before timing
		b.Fatal(err)
	}
	return buf.Bytes()
}

func benchEncode(b *testing.B, o *WebPOptions) {
	img := benchImage()
	b.ReportAllocs()
	b.SetBytes(512 * 512 * 4)
	for b.Loop() {
		if err := EncodeWebP(&bytes.Buffer{}, img, o); err != nil {
			b.Fatal(err)
		}
	}
}

// The loop filter and the colour conversion run on several goroutines for
// large frames; decoded pixels and encoded bytes may not depend on that.
func TestWebPLossyParallelMatchesSerial(t *testing.T) {
	img := webpTestImage(800, 600, false, 1)
	old := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(old)
	a, err := EncodeBytes(img, "webp", &WebPOptions{Quality: 70})
	if err != nil {
		t.Fatal(err)
	}
	da, err := DecodeBytes(a)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GOMAXPROCS(8)
	b, err := EncodeBytes(img, "webp", &WebPOptions{Quality: 70})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("encoded bytes depend on GOMAXPROCS")
	}
	db, err := DecodeBytes(a)
	if err != nil {
		t.Fatal(err)
	}
	pa, pb := da.Frames[0].Image.(*Pixmap), db.Frames[0].Image.(*Pixmap)
	if !bytes.Equal(pa.Pix8, pb.Pix8) {
		t.Fatal("decoded pixels depend on GOMAXPROCS")
	}
}
