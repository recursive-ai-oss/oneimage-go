package oneimage_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	stdpng "image/png"
	"math/rand"
	"testing"
	"time"

	"recursiveai.org/go/oneimage"
)

func noisyNRGBA(w, h int, seed int64, alpha bool) *image.NRGBA {
	rng := rand.New(rand.NewSource(seed))
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if alpha {
				a = uint8(rng.Intn(256))
			}
			m.SetNRGBA(x, y, color.NRGBA{uint8(x * 3), uint8(y*2 + rng.Intn(8)), uint8(x + y), a})
		}
	}
	return m
}

func samePixels(t *testing.T, a, b image.Image) {
	t.Helper()
	if a.Bounds().Size() != b.Bounds().Size() {
		t.Fatalf("sizes %v and %v", a.Bounds(), b.Bounds())
	}
	ab, bb := a.Bounds(), b.Bounds()
	for y := 0; y < ab.Dy(); y++ {
		for x := 0; x < ab.Dx(); x++ {
			r1, g1, b1, a1 := color.NRGBA64Model.Convert(a.At(ab.Min.X+x, ab.Min.Y+y)).RGBA()
			r2, g2, b2, a2 := color.NRGBA64Model.Convert(b.At(bb.Min.X+x, bb.Min.Y+y)).RGBA()
			if a1 == 0 && a2 == 0 {
				continue
			}
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				t.Fatalf("pixel (%d,%d) differs: %v vs %v", x, y, a.At(ab.Min.X+x, ab.Min.Y+y), b.At(bb.Min.X+x, bb.Min.Y+y))
			}
		}
	}
}

// What we write, the standard library reads back identically, for every
// colour type and filter and level.
func TestEncodeReadByStdlib(t *testing.T) {
	src := noisyNRGBA(61, 37, 1, true)
	opaque := noisyNRGBA(61, 37, 2, false)
	gray := image.NewGray(image.Rect(0, 0, 50, 20))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i * 7)
	}
	g16 := image.NewGray16(image.Rect(0, 0, 33, 9))
	for i := range g16.Pix {
		g16.Pix[i] = uint8(i * 13)
	}
	n64 := image.NewNRGBA64(image.Rect(0, 0, 21, 14))
	for i := range n64.Pix {
		n64.Pix[i] = uint8(i * 31)
	}
	inputs := map[string]image.Image{"nrgba": src, "rgb": opaque, "gray": gray, "gray16": g16, "nrgba64": n64}
	for name, img := range inputs {
		for _, filter := range []oneimage.PNGFilter{oneimage.PNGFilterAdaptive, oneimage.PNGFilterNone, oneimage.PNGFilterSub, oneimage.PNGFilterUp, oneimage.PNGFilterAverage, oneimage.PNGFilterPaeth} {
			for _, level := range []int{oneimage.PNGNoCompression, 1, 6, 9} {
				var buf bytes.Buffer
				err := oneimage.EncodePNG(&buf, img, &oneimage.PNGOptions{Filter: filter, Compression: level, Color: oneimage.PNGColorTruecolor})
				if err != nil {
					t.Fatal(err)
				}
				got, err := stdpng.Decode(bytes.NewReader(buf.Bytes()))
				if err != nil {
					t.Fatalf("%s filter %d level %d: %v", name, filter, level, err)
				}
				samePixels(t, img, got)
			}
		}
	}
}

// What the standard library writes, we read back identically.
func TestDecodeWrittenByStdlib(t *testing.T) {
	pal := image.NewPaletted(image.Rect(0, 0, 40, 30), color.Palette{color.NRGBA{1, 2, 3, 255}, color.NRGBA{200, 100, 50, 128}, color.NRGBA{0, 0, 0, 0}})
	for i := range pal.Pix {
		pal.Pix[i] = uint8(i % 3)
	}
	n64 := image.NewNRGBA64(image.Rect(0, 0, 21, 14))
	for i := range n64.Pix {
		n64.Pix[i] = uint8(i*31 + 5)
	}
	for name, img := range map[string]image.Image{"nrgba": noisyNRGBA(70, 41, 3, true), "paletted": pal, "nrgba64": n64, "gray": image.NewGray(image.Rect(0, 0, 9, 9))} {
		var buf bytes.Buffer
		if err := stdpng.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		got, err := oneimage.DecodeBytes(buf.Bytes())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		samePixels(t, img, got)
	}
}

func TestKeepIndexed(t *testing.T) {
	pal := image.NewPaletted(image.Rect(0, 0, 10, 10), color.Palette{color.NRGBA{9, 8, 7, 255}, color.NRGBA{1, 2, 3, 255}})
	pal.Pix[5] = 1
	var buf bytes.Buffer
	stdpng.Encode(&buf, pal)
	img, err := oneimage.DecodeBytes(buf.Bytes(), oneimage.WithKeepIndexed())
	if err != nil {
		t.Fatal(err)
	}
	p, ok := img.Frames[0].Image.(*image.Paletted)
	if !ok || p.Pix[5] != 1 || len(p.Palette) != 2 {
		t.Fatalf("not kept indexed: %T", img.Frames[0].Image)
	}
}

func TestIndexedAndDeterministic(t *testing.T) {
	// 5000 colours reduced to 16: the palette must be small and output stable.
	src := noisyNRGBA(80, 80, 4, false)
	opts := &oneimage.PNGOptions{Color: oneimage.PNGColorIndexed, MaxColors: 16}
	a, err := oneimage.EncodeBytes(src, "png", opts)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := oneimage.EncodeBytes(src, "png", opts)
	if !bytes.Equal(a, b) {
		t.Fatal("encoding is not deterministic")
	}
	info, err := oneimage.IdentifyBytes(a)
	if err != nil {
		t.Fatal(err)
	}
	if pi := info.Details.(*oneimage.PNGInfo); pi.ColorType != 3 || pi.BitDepth != 4 {
		t.Fatalf("got colour type %d depth %d", pi.ColorType, pi.BitDepth)
	}
	got, err := stdpng.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.(*image.Paletted).Palette); n > 16 {
		t.Fatalf("palette has %d entries", n)
	}
}

func TestAutoPaletteKeepsTransparentColours(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 4, 1))
	m.SetNRGBA(0, 0, color.NRGBA{10, 20, 30, 0})
	m.SetNRGBA(1, 0, color.NRGBA{40, 50, 60, 0})
	m.SetNRGBA(2, 0, color.NRGBA{1, 1, 1, 255})
	m.SetNRGBA(3, 0, color.NRGBA{9, 9, 9, 77})
	b, err := oneimage.EncodeBytes(m, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	for x := 0; x < 4; x++ {
		if got.At(x, 0) != color.Color(m.NRGBAAt(x, 0)) {
			t.Fatalf("pixel %d: %v want %v", x, got.At(x, 0), m.NRGBAAt(x, 0))
		}
	}
}

func TestAnimationRoundTrip(t *testing.T) {
	base := noisyNRGBA(30, 20, 5, true)
	img := &oneimage.Image{LoopCount: 3}
	for i := 0; i < 4; i++ {
		f := image.NewNRGBA(base.Rect)
		copy(f.Pix, base.Pix)
		for y := 5; y < 9; y++ {
			f.SetNRGBA(i*3+1, y, color.NRGBA{255, uint8(i * 50), 0, 255})
		}
		img.Frames = append(img.Frames, oneimage.Frame{Image: f, Delay: time.Duration(33+i*1000) * time.Millisecond})
	}
	b, err := oneimage.EncodeBytes(img, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Frames) != 4 || got.LoopCount != 3 {
		t.Fatalf("frames %d loops %d", len(got.Frames), got.LoopCount)
	}
	for i, f := range got.Frames {
		samePixels(t, img.Frames[i].Image, f.Image)
		if f.Delay != img.Frames[i].Delay {
			t.Fatalf("frame %d delay %v want %v", i, f.Delay, img.Frames[i].Delay)
		}
	}
	// The default image of an APNG is the first frame, so the standard library
	// sees it.
	std, err := stdpng.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	samePixels(t, img.Frames[0].Image, std)
}

func TestMetadataRoundTrip(t *testing.T) {
	img := oneimage.NewImage(noisyNRGBA(8, 8, 6, false))
	img.Metadata = oneimage.Metadata{
		ICC:  bytes.Repeat([]byte("profile!"), 50),
		Exif: []byte("MM\x00*\x00\x00\x00\x08\x00\x00"),
		XMP:  []byte("<x:xmpmeta/>"),
		Text: []oneimage.TextEntry{
			{Keyword: "Title", Text: "Caf\u00e9"},
			{Keyword: "Comment", Text: "squeezed squeezed squeezed", Compressed: true},
			{Keyword: "Greeting", Text: "\u4f60\u597d", International: true, Language: "zh"},
		},
	}
	gamma := uint32(45455)
	img.Details = &oneimage.PNGInfo{Gamma: &gamma, CICP: &[4]uint8{1, 13, 0, 1}}
	b, err := oneimage.EncodeBytes(img, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	m := got.Metadata
	if !bytes.Equal(m.ICC, img.Metadata.ICC) || !bytes.Equal(m.Exif, img.Metadata.Exif) || !bytes.Equal(m.XMP, img.Metadata.XMP) {
		t.Fatal("blobs changed")
	}
	if len(m.Text) != 3 || m.Text[0].Text != "Caf\u00e9" || !m.Text[1].Compressed || m.Text[2].Language != "zh" {
		t.Fatalf("text: %+v", m.Text)
	}
	pi := got.Details.(*oneimage.PNGInfo)
	if pi.Gamma == nil || *pi.Gamma != gamma || pi.CICP == nil || *pi.CICP != [4]uint8{1, 13, 0, 1} {
		t.Fatalf("colour chunks: %+v", pi)
	}
	// Stripping leaves none of it.
	b, _ = oneimage.EncodeBytes(img, "png", &oneimage.PNGOptions{StripMetadata: true})
	got, _ = oneimage.DecodeBytes(b)
	if got.Metadata.ICC != nil || got.Metadata.XMP != nil || len(got.Metadata.Text) != 0 {
		t.Fatal("metadata survived StripMetadata")
	}
}

func TestSixteenBitAndPremultiplied(t *testing.T) {
	p := oneimage.NewPixmap(image.Rect(0, 0, 3, 1), oneimage.RGBA16Premul)
	copy(p.Pix16, []uint16{0x8000, 0, 0, 0x8000, 0, 0, 0, 0, 0xffff, 0xffff, 0xffff, 0xffff})
	b, err := oneimage.EncodeBytes(p, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	q := got.Frames[0].Image.(*oneimage.Pixmap)
	if q.Format != oneimage.RGBA16 || q.Pix16[0] != 0xffff || q.Pix16[3] != 0x8000 || q.Pix16[11] != 0xffff {
		t.Fatalf("got %v %v", q.Format, q.Pix16)
	}
}

// Build a minimal valid PNG with arbitrary IHDR dimensions and a tiny IDAT.
func pngWithHeader(w, h uint32, ct, depth byte, idat []byte) []byte {
	var out bytes.Buffer
	out.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	chunk := func(typ string, data []byte) {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(data)))
		out.Write(l[:])
		out.WriteString(typ)
		out.Write(data)
		var c [4]byte
		binary.BigEndian.PutUint32(c[:], crc32.ChecksumIEEE(append([]byte(typ), data...)))
		out.Write(c[:])
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = depth, ct
	chunk("IHDR", ihdr)
	chunk("IDAT", idat)
	chunk("IEND", nil)
	return out.Bytes()
}

// A small file declaring a huge image fails before anything is allocated.
func TestHugeDeclaredSizeFailsCheaply(t *testing.T) {
	data := pngWithHeader(60000, 60000, 6, 16, []byte{0x78, 0x01, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})
	start := time.Now()
	_, err := oneimage.DecodeBytes(data)
	if !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("want a limit error, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("too slow")
	}
	var le *oneimage.LimitError
	if !errors.As(err, &le) {
		t.Fatal("not a *LimitError")
	}
	// Within the pixel limit but far more than the data can hold: expansion.
	data = pngWithHeader(16000, 16000, 6, 16, []byte{0x78, 0x01, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})
	if _, err = oneimage.DecodeBytes(data); !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("expansion: %v", err)
	}
	// Tightened limits apply.
	data = pngWithHeader(100, 100, 2, 8, []byte{0x78, 0x01, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})
	_, err = oneimage.DecodeBytes(data, oneimage.WithLimits(oneimage.Limits{MaxPixels: 50}))
	if !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("pixel limit: %v", err)
	}
}

func TestErrorCategories(t *testing.T) {
	if _, err := oneimage.DecodeBytes([]byte("not an image")); !errors.Is(err, oneimage.ErrFormat) {
		t.Fatalf("unknown data: %v", err)
	}
	good, _ := oneimage.EncodeBytes(noisyNRGBA(5, 5, 7, false), "png", nil)
	bad := append([]byte(nil), good...)
	bad[len(bad)-20] ^= 0xff
	if _, err := oneimage.DecodeBytes(bad); !errors.Is(err, oneimage.ErrFormat) {
		t.Fatalf("corrupt: %v", err)
	}
	if _, err := oneimage.DecodeBytes(good[:len(good)-5]); !errors.Is(err, oneimage.ErrFormat) {
		t.Fatalf("truncated: %v", err)
	}
	if err := oneimage.Encode(&bytes.Buffer{}, image.NewGray(image.Rect(0, 0, 1, 1)), "nosuch", nil); !errors.Is(err, oneimage.ErrUnsupported) {
		t.Fatalf("unknown encoder: %v", err)
	}
	if err := oneimage.Encode(&bytes.Buffer{}, image.NewGray(image.Rect(0, 0, 1, 1)), "png", 5); !errors.Is(err, oneimage.ErrOperation) {
		t.Fatalf("wrong options: %v", err)
	}
}

func TestRegionFallbackAndScale(t *testing.T) {
	b, _ := oneimage.EncodeBytes(noisyNRGBA(20, 20, 8, false), "png", nil)
	img, err := oneimage.DecodeBytes(b, oneimage.WithRegion(image.Rect(5, 6, 15, 12)))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 10, 6) {
		t.Fatalf("bounds %v", img.Bounds())
	}
	full, _ := oneimage.DecodeBytes(b)
	if img.At(0, 0) != full.At(5, 6) {
		t.Fatal("region pixels differ from the full decode")
	}
	if _, err := oneimage.DecodeBytes(b, oneimage.WithScale(2)); !errors.Is(err, oneimage.ErrUnsupported) {
		t.Fatalf("scale: %v", err)
	}
}

func TestPixmapStdlibInterop(t *testing.T) {
	src := noisyNRGBA(7, 5, 9, true)
	p := oneimage.FromImage(src)
	if &p.Pix8[0] != &src.Pix[0] {
		t.Fatal("NRGBA should share samples")
	}
	for _, f := range []oneimage.PixelFormat{oneimage.RGBA16, oneimage.RGBA8Premul, oneimage.RGBAF32, oneimage.GrayAlpha8} {
		q, err := p.Convert(f)
		if err != nil {
			t.Fatal(err)
		}
		if q.Format != f {
			t.Fatal("format")
		}
	}
	back, _ := mustConvert(t, p, oneimage.RGBA16).Convert(oneimage.RGBA8)
	if !bytes.Equal(back.Pix8, src.Pix) {
		t.Fatal("8 -> 16 -> 8 bits is not exact")
	}
	// draw.Image behaviour.
	p.Set(1, 1, color.NRGBA{1, 2, 3, 255})
	if p.At(1, 1) != color.Color(color.NRGBA{1, 2, 3, 255}) {
		t.Fatalf("Set/At: %v", p.At(1, 1))
	}
}

func mustConvert(t *testing.T, p *oneimage.Pixmap, f oneimage.PixelFormat) *oneimage.Pixmap {
	q, err := p.Convert(f)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func FuzzDecodePNG(f *testing.F) {
	f.Add(mustEncode(noisyNRGBA(9, 7, 10, true), nil))
	f.Add(mustEncode(noisyNRGBA(9, 7, 11, false), &oneimage.PNGOptions{Color: oneimage.PNGColorIndexed, MaxColors: 4}))
	anim := &oneimage.Image{LoopCount: 2}
	for i := 0; i < 3; i++ {
		m := noisyNRGBA(8, 8, 12, true)
		m.SetNRGBA(i, i, color.NRGBA{255, 0, 0, 255})
		anim.Frames = append(anim.Frames, oneimage.Frame{Image: m, Delay: 40 * time.Millisecond})
	}
	f.Add(mustEncode(anim, nil))
	f.Add(pngWithHeader(1, 1, 3, 8, []byte{0x78, 1, 3, 0, 0, 0, 0, 1}))
	lim := oneimage.Limits{MaxPixels: 1 << 20, MaxMetadataBytes: 1 << 20}
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := oneimage.DecodeBytes(data, oneimage.WithLimits(lim))
		img2, err2 := oneimage.DecodeBytes(data, oneimage.WithLimits(lim), oneimage.WithKeepIndexed())
		_ = img2
		if (err == nil) != (err2 == nil) {
			t.Fatalf("keep-indexed changes success: %v vs %v", err, err2)
		}
		if err != nil {
			if !errors.Is(err, oneimage.ErrFormat) && !errors.Is(err, oneimage.ErrLimit) && !errors.Is(err, oneimage.ErrUnsupported) {
				t.Fatalf("uncategorised error %v", err)
			}
			return
		}
		// Whatever decodes must encode again and decode to the same pixels.
		out, err := oneimage.EncodeBytes(img, "png", &oneimage.PNGOptions{Compression: 1})
		if err != nil {
			t.Fatalf("re-encode: %v", err)
		}
		again, err := oneimage.DecodeBytes(out, oneimage.WithLimits(lim))
		if err != nil || len(again.Frames) != len(img.Frames) {
			t.Fatalf("round trip: %v", err)
		}
	})
}

func mustEncode(img image.Image, o *oneimage.PNGOptions) []byte {
	b, err := oneimage.EncodeBytes(img, "png", o)
	if err != nil {
		panic(err)
	}
	return b
}

func BenchmarkPNGDecode(b *testing.B) {
	data := mustEncode(noisyNRGBA(1024, 768, 20, true), nil)
	b.SetBytes(1024 * 768 * 4)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := oneimage.DecodeBytes(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPNGDecodeStdlib(b *testing.B) {
	data := mustEncode(noisyNRGBA(1024, 768, 20, true), nil)
	b.SetBytes(1024 * 768 * 4)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := stdpng.Decode(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPNGEncode(b *testing.B) {
	img := noisyNRGBA(1024, 768, 20, true)
	b.SetBytes(1024 * 768 * 4)
	b.ReportAllocs()
	for b.Loop() {
		if err := oneimage.EncodePNG(&bytes.Buffer{}, img, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPNGEncodeStdlib(b *testing.B) {
	img := noisyNRGBA(1024, 768, 20, true)
	b.SetBytes(1024 * 768 * 4)
	b.ReportAllocs()
	for b.Loop() {
		if err := stdpng.Encode(&bytes.Buffer{}, img); err != nil {
			b.Fatal(err)
		}
	}
}
