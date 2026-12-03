package oneimage

import (
	"bytes"
	"image"
	"io"
	"math/rand"
	"runtime"
	"testing"

	"recursiveai.org/go/oneimage/internal/flate"
)

func streamTestPixmap(w, h int, f PixelFormat, seed int64) *Pixmap {
	pm := NewPixmap(image.Rect(0, 0, w, h), f)
	rng := rand.New(rand.NewSource(seed))
	for i := range pm.Pix8 {
		pm.Pix8[i] = byte(rng.Intn(256))
	}
	for i := range pm.Pix16 {
		pm.Pix16[i] = uint16(rng.Intn(65536))
	}
	return pm
}

func pixmapsEqual(t *testing.T, got, want *Pixmap) {
	t.Helper()
	if got.Rect.Dx() != want.Rect.Dx() || got.Rect.Dy() != want.Rect.Dy() || got.Format != want.Format {
		t.Fatalf("got %v %v, want %v %v", got.Rect, got.Format, want.Rect, want.Format)
	}
	for y := 0; y < want.Rect.Dy(); y++ {
		if want.Pix8 != nil {
			if !bytes.Equal(got.Row8(got.Rect.Min.Y+y), want.Row8(want.Rect.Min.Y+y)) {
				t.Fatalf("row %d differs", y)
			}
		} else {
			a, b := got.Row16(got.Rect.Min.Y+y), want.Row16(want.Rect.Min.Y+y)
			for i := range a {
				if a[i] != b[i] {
					t.Fatalf("row %d differs at %d", y, i)
				}
			}
		}
	}
}

func TestSourceBandsEqualRegion(t *testing.T) {
	formats := []PixelFormat{Gray8, RGB8, NRGBA8, Gray16, RGB16, NRGBA16}
	for _, f := range formats {
		src := streamTestPixmap(37, 53, f, 1)
		data, err := EncodeBytes(src, "png", &PNGOptions{Color: PNGColorTruecolor})
		if err != nil {
			t.Fatal(err)
		}
		s, err := Open(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []image.Rectangle{{}, image.Rect(5, 7, 30, 41), image.Rect(0, 52, 37, 53), image.Rect(36, 0, 37, 53)} {
			whole := r
			if whole.Empty() {
				whole = image.Rect(0, 0, 37, 53)
			}
			want := src.SubImage(whole).(*Pixmap).Clone()
			want.Rect = want.Rect.Sub(want.Rect.Min)
			got := NewPixmap(image.Rect(0, 0, whole.Dx(), whole.Dy()), f)
			next := 0
			for b, err := range s.Bands(0, r, 8) {
				if err != nil {
					t.Fatal(err)
				}
				if b.Rect.Min.Y != next || b.Rect.Min.X != 0 || b.Rect.Dy() > 8 {
					t.Fatalf("%v: band at %v, expected row %d", f, b.Rect, next)
				}
				if err := got.CopyFromImage(b, 0, b.Rect.Min.Y); err != nil {
					t.Fatal(err)
				}
				next = b.Rect.Max.Y
			}
			if next != whole.Dy() {
				t.Fatalf("%v %v: bands covered %d of %d rows", f, r, next, whole.Dy())
			}
			pixmapsEqual(t, got, want)
			// The same rectangle through Decode with a region and through Region.
			m, err := s.Region(0, whole)
			if err != nil {
				t.Fatal(err)
			}
			pixmapsEqual(t, m, want)
			img, err := DecodeBytes(data, WithRegion(whole))
			if err != nil {
				t.Fatal(err)
			}
			pixmapsEqual(t, FromImage(img.Frames[0].Image), want)
		}
	}
}

func TestSourceBandsFallbackFormats(t *testing.T) {
	// GIF has no row decoder: bands are cut from the decoded frame.
	src := streamTestPixmap(20, 30, NRGBA8, 2)
	data, err := EncodeBytes(src, "bmp", nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	whole, err := s.Region(0, image.Rect(3, 4, 15, 29))
	if err != nil {
		t.Fatal(err)
	}
	got := NewPixmap(whole.Rect, whole.Format)
	for b, err := range s.Bands(0, image.Rect(3, 4, 15, 29), 7) {
		if err != nil {
			t.Fatal(err)
		}
		if err := got.CopyFromImage(b, 0, b.Rect.Min.Y); err != nil {
			t.Fatal(err)
		}
	}
	pixmapsEqual(t, got, whole)
}

func TestSourceBandsInterlacedAndStop(t *testing.T) {
	// An Adam7 PNG cannot stream: the fallback still delivers every row.
	src := streamTestPixmap(16, 16, RGB8, 3)
	data := pngInterlacedForTest(t, src)
	s, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	got := NewPixmap(src.Rect, RGB8)
	for b, err := range s.Bands(0, image.Rectangle{}, 5) {
		if err != nil {
			t.Fatal(err)
		}
		if err := got.CopyFromImage(b, 0, b.Rect.Min.Y); err != nil {
			t.Fatal(err)
		}
	}
	pixmapsEqual(t, got, src)
	// Breaking out of the loop stops the decode.
	n := 0
	for range s.Bands(0, image.Rectangle{}, 5) {
		n++
		break
	}
	if n != 1 {
		t.Fatal("break did not stop")
	}
	r, err := s.Region(0, image.Rect(2, 3, 9, 11))
	if err != nil {
		t.Fatal(err)
	}
	want := src.SubImage(image.Rect(2, 3, 9, 11)).(*Pixmap).Clone()
	want.Rect = want.Rect.Sub(want.Rect.Min)
	pixmapsEqual(t, r, want)
}

// pngInterlacedForTest writes an Adam7 RGB8 PNG of src.
func pngInterlacedForTest(t *testing.T, src *Pixmap) []byte {
	t.Helper()
	var raw bytes.Buffer
	w, h := src.Rect.Dx(), src.Rect.Dy()
	for _, p := range adam7 {
		x0, y0, dx, dy := p[0], p[1], p[2], p[3]
		for y := y0; y < h; y += dy {
			raw.WriteByte(0)
			for x := x0; x < w; x += dx {
				raw.Write(src.Pix8[y*src.Stride+3*x : y*src.Stride+3*x+3])
			}
		}
	}
	var z bytes.Buffer
	zw := flate.NewZlibWriter(&z, flate.DefaultCompression)
	zw.Write(raw.Bytes())
	zw.Close()
	var out bytes.Buffer
	out.Write(pngSignature)
	cw := &pngChunkWriter{w: &out}
	ihdr := []byte{0, 0, 0, byte(w), 0, 0, 0, byte(h), 8, 2, 0, 0, 1}
	cw.chunk("IHDR", ihdr)
	cw.chunk("IDAT", z.Bytes())
	cw.chunk("IEND")
	return out.Bytes()
}

func TestSourceBandsErrors(t *testing.T) {
	data, _ := EncodeBytes(streamTestPixmap(8, 8, RGB8, 4), "png", nil)
	s, _ := Open(data)
	for _, c := range []struct {
		i int
		r image.Rectangle
	}{{1, image.Rectangle{}}, {-1, image.Rectangle{}}, {0, image.Rect(0, 0, 9, 8)}} {
		for _, err := range s.Bands(c.i, c.r, 4) {
			if err == nil {
				t.Fatalf("%d %v: no error", c.i, c.r)
			}
			break
		}
	}
	// A damaged stream reports the error through the iterator.
	bad := append([]byte(nil), data...)
	for i := len(bad) / 2; i < len(bad)-20; i++ {
		bad[i] ^= 0x5a
	}
	if sb, err := Open(bad); err == nil {
		var got error
		for _, err := range sb.Bands(0, image.Rectangle{}, 2) {
			if err != nil {
				got = err
				break
			}
		}
		if got == nil {
			t.Fatal("damaged PNG streamed without error")
		}
	}
}

func TestPNGWriterMatchesEncode(t *testing.T) {
	for _, f := range []PixelFormat{Gray8, RGB8, NRGBA8, Gray16, RGB16, NRGBA16, {Gray, Uint8, AlphaStraight}} {
		src := streamTestPixmap(41, 29, f, 5)
		for _, o := range []PNGOptions{{Color: PNGColorTruecolor}, {Color: PNGColorTruecolor, Filter: PNGFilterPaeth, Compression: 3}, {Color: PNGColorTruecolor, Compression: PNGNoCompression}} {
			want, err := EncodeBytes(src, "png", &o)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			w, err := NewPNGWriter(&buf, 41, 29, f, &o, Metadata{})
			if err != nil {
				t.Fatal(err)
			}
			for y := 0; y < 29; y += 6 {
				if err := w.WriteRows(src.SubImage(image.Rect(0, y, 41, min(y+6, 29)))); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf.Bytes(), want) {
				t.Fatalf("%v %+v: %d bytes, Encode wrote %d", f, o, buf.Len(), len(want))
			}
		}
	}
}

func TestPNGWriterErrors(t *testing.T) {
	var buf bytes.Buffer
	if _, err := NewPNGWriter(&buf, 4, 4, RGB8, &PNGOptions{Color: PNGColorIndexed}, Metadata{}); err == nil {
		t.Fatal("indexed accepted")
	}
	if _, err := NewPNGWriter(&buf, 4, 4, CMYK8, nil, Metadata{}); err == nil {
		t.Fatal("CMYK accepted")
	}
	w, _ := NewPNGWriter(&buf, 4, 2, RGB8, nil, Metadata{})
	if err := w.WriteRows(NewPixmap(image.Rect(0, 0, 5, 1), RGB8)); err == nil {
		t.Fatal("wrong width accepted")
	}
	if err := w.WriteRows(NewPixmap(image.Rect(0, 0, 4, 3), RGB8)); err == nil {
		t.Fatal("too many rows accepted")
	}
	if err := w.Close(); err == nil {
		t.Fatal("short image closed without error")
	}
}

// liveHeap returns the bytes of live heap after a collection.
func liveHeap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// streamPNG writes a w x h RGBA PNG of banded colour through PNGWriter, so the
// test never holds the image.
func streamPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	pw, err := NewPNGWriter(&buf, w, h, NRGBA8, &PNGOptions{Color: PNGColorTruecolor, Filter: PNGFilterNone, Compression: 1}, Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	band := NewPixmap(image.Rect(0, 0, w, 64), NRGBA8)
	for y := 0; y < h; y += 64 {
		n := min(64, h-y)
		for r := 0; r < n; r++ {
			row := band.Row8(r)
			for x := 0; x < w; x++ {
				row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = byte((x/16+(y+r)/16)%251), byte(y+r), byte(x), 255
			}
		}
		if err := pw.WriteRows(band.SubImage(image.Rect(0, 0, w, n))); err != nil {
			t.Fatal(err)
		}
	}
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testTallBands(t *testing.T, w, h int, bound uint64) {
	data := streamPNG(t, w, h)
	base := liveHeap()
	s, err := Open(data, WithAutoOrient(false))
	if err != nil {
		t.Fatal(err)
	}
	// Crop + invert of a region.
	r := image.Rect(w/3, h/2, w/3+300, h/2+400)
	reg, err := s.Region(0, r)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := Apply(NewImage(reg), Invert())
	if err != nil {
		t.Fatal(err)
	}
	x, y := 17, 123
	c := inv.Frames[0].Image.At(x, y)
	o := reg.At(x, y)
	cr, _, _, _ := c.RGBA()
	or, _, _, _ := o.RGBA()
	if cr>>8 != 255-or>>8 {
		t.Fatalf("invert: %d vs %d", cr>>8, or>>8)
	}
	if got := liveHeap() - base; got > bound {
		t.Fatalf("region read left %d bytes live, bound %d", got, bound)
	}
	// Whole image, band by band: invert each band and write it out. The live
	// heap, sampled at every band, never follows the image size.
	var maxLive uint64
	rows := 0
	pw, err := NewPNGWriter(io.Discard, w, h, NRGBA8, &PNGOptions{Color: PNGColorTruecolor, Filter: PNGFilterNone, Compression: 1}, Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	for b, err := range s.Bands(0, image.Rectangle{}, 128) {
		if err != nil {
			t.Fatal(err)
		}
		out, err := Apply(NewImage(b), Invert())
		if err != nil {
			t.Fatal(err)
		}
		if err := pw.WriteRows(out.Frames[0].Image); err != nil {
			t.Fatal(err)
		}
		rows += b.Rect.Dy()
		if rows%(128*40) == 0 || rows == 128 {
			maxLive = max(maxLive, liveHeap()-base)
		}
	}
	if rows != h {
		t.Fatalf("%d of %d rows", rows, h)
	}
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	if maxLive > bound {
		t.Fatalf("band pass held %d bytes live, bound %d", maxLive, bound)
	}
}

func TestTallPNGBands(t *testing.T) {
	testTallBands(t, 2000, 6000, 24<<20) // 48 MB of pixels
}

func TestHugePNGBands(t *testing.T) {
	if testing.Short() {
		t.Skip("960 MB of pixels")
	}
	testTallBands(t, 8000, 30000, 40<<20)
}

func BenchmarkPNGBands(b *testing.B) {
	data := streamPNG(&testing.T{}, 1000, 2000)
	s, err := Open(data, WithAutoOrient(false))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, err := range s.Bands(0, image.Rectangle{}, 64) {
			if err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestTIFFBands(t *testing.T) {
	for _, f := range []PixelFormat{Gray8, RGB8, NRGBA16} {
		src := streamTestPixmap(33, 70, f, 9)
		for _, o := range []*TIFFOptions{nil, {RowsPerStrip: 16}} {
			data, err := EncodeBytes(src, "tiff", o)
			if err != nil {
				t.Fatal(err)
			}
			s, err := Open(data)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []image.Rectangle{{}, image.Rect(4, 9, 30, 61)} {
				whole := r
				if whole.Empty() {
					whole = image.Rect(0, 0, 33, 70)
				}
				want, err := s.Region(0, whole)
				if err != nil {
					t.Fatal(err)
				}
				got := NewPixmap(want.Rect, want.Format)
				next := 0
				for b, err := range s.Bands(0, r, 5) {
					if err != nil {
						t.Fatal(err)
					}
					if b.Rect.Min.Y != next || b.Rect.Dy() > 5 {
						t.Fatalf("band %v, want row %d", b.Rect, next)
					}
					next = b.Rect.Max.Y
					if err := got.CopyFromImage(b, 0, b.Rect.Min.Y); err != nil {
						t.Fatal(err)
					}
				}
				if next != whole.Dy() {
					t.Fatalf("covered %d of %d", next, whole.Dy())
				}
				pixmapsEqual(t, got, want)
			}
		}
	}
}

func TestJPEGBandsEqualDecode(t *testing.T) {
	subs := []JPEGSubsampling{JPEGSubsample420, JPEGSubsample422, JPEGSubsample444, JPEGSubsample440}
	cases := []struct {
		f    PixelFormat
		w, h int
	}{{RGB8, 61, 143}, {RGB8, 16, 16}, {RGB8, 130, 7}, {Gray8, 45, 99}, {CMYK8, 33, 75}}
	for _, c := range cases {
		src := streamTestPixmap(c.w, c.h, c.f, 11)
		// A smoother picture than noise, so the chroma varies slowly.
		for y := 0; y < c.h; y++ {
			row := src.Row8(y)
			for x := range row {
				row[x] = byte((x*3 + y*5 + int(row[x])/16) % 256)
			}
		}
		for si, sub := range subs {
			if c.f != RGB8 && si > 0 {
				break
			}
			for _, ri := range []int{0, 3} {
				data, err := EncodeBytes(src, "jpeg", &JPEGOptions{Quality: 85, Subsampling: sub, RestartInterval: ri})
				if err != nil {
					t.Fatal(err)
				}
				if ok, err := (jpegDecoder{}).DecodeRows(data, &DecodeRequest{}, 0, 5, func(*Pixmap) error { return nil }); !ok || err != nil {
					t.Fatalf("%v %v: not streamed (%v, %v)", c.f, sub, ok, err)
				}
				full, err := DecodeBytes(data)
				if err != nil {
					t.Fatal(err)
				}
				want := FromImage(full.Frames[0].Image)
				s, err := Open(data, WithAutoOrient(false))
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range []image.Rectangle{{}, image.Rect(min(5, c.w/4), min(9, c.h/3), c.w-3, c.h-2), image.Rect(1, c.h*2/3, c.w, c.h)} {
					whole := r
					if whole.Empty() {
						whole = image.Rect(0, 0, c.w, c.h)
					}
					exp := want.SubImage(whole).(*Pixmap).Clone()
					exp.Rect = exp.Rect.Sub(exp.Rect.Min)
					got := NewPixmap(exp.Rect, exp.Format)
					next := 0
					for b, err := range s.Bands(0, r, 5) {
						if err != nil {
							t.Fatalf("%v %v ri=%d: %v", c.f, sub, ri, err)
						}
						if b.Rect.Min.Y != next || b.Rect.Dy() > 5 || b.Rect.Dy() == 0 {
							t.Fatalf("band %v, want row %d", b.Rect, next)
						}
						next = b.Rect.Max.Y
						if err := got.CopyFromImage(b, 0, b.Rect.Min.Y); err != nil {
							t.Fatal(err)
						}
					}
					if next != whole.Dy() {
						t.Fatalf("%v %v ri=%d: covered %d of %d", c.f, sub, ri, next, whole.Dy())
					}
					pixmapsEqual(t, got, exp)
				}
			}
		}
	}
}

func TestJPEGBandsFallbacks(t *testing.T) {
	src := streamTestPixmap(40, 40, RGB8, 12)
	for _, o := range []*JPEGOptions{{Progressive: true}} {
		data, _ := EncodeBytes(src, "jpeg", o)
		s, err := Open(data, WithAutoOrient(false))
		if err != nil {
			t.Fatal(err)
		}
		rows := 0
		for b, err := range s.Bands(0, image.Rectangle{}, 16) {
			if err != nil {
				t.Fatal(err)
			}
			rows += b.Rect.Dy()
		}
		if rows != 40 {
			t.Fatalf("%d rows", rows)
		}
	}
}

func TestTallJPEGBands(t *testing.T) {
	if testing.Short() {
		t.Skip("tall JPEG")
	}
	w, h := 3000, 9000
	var buf bytes.Buffer
	// Written band by band through the PNG path would need a JPEG writer; build
	// the file from a repeated strip instead: a JPEG of a tall image whose
	// rows repeat compresses to a few hundred kilobytes.
	strip := streamTestPixmap(w, 64, RGB8, 13)
	tall := NewPixmap(image.Rect(0, 0, w, h), RGB8)
	for y := 0; y < h; y += 64 {
		copy(tall.Pix8[y*tall.Stride:], strip.Pix8[:min(64, h-y)*strip.Stride])
	}
	if err := EncodeJPEG(&buf, tall, &JPEGOptions{Quality: 60}); err != nil {
		t.Fatal(err)
	}
	tall = nil
	s, err := Open(buf.Bytes(), WithAutoOrient(false))
	if err != nil {
		t.Fatal(err)
	}
	base := liveHeap()
	rows, maxLive := 0, uint64(0)
	for b, err := range s.Bands(0, image.Rectangle{}, 64) {
		if err != nil {
			t.Fatal(err)
		}
		rows += b.Rect.Dy()
		if rows%2048 == 0 {
			maxLive = max(maxLive, liveHeap()-base)
		}
	}
	if rows != h {
		t.Fatalf("%d of %d rows", rows, h)
	}
	if maxLive > 8<<20 {
		t.Fatalf("JPEG band pass held %d bytes live (the frame is %d)", maxLive, w*h*3)
	}
}

func BenchmarkJPEGBands(b *testing.B) {
	data, err := EncodeBytes(streamTestPixmap(1000, 1000, RGB8, 41), "jpeg", nil)
	if err != nil {
		b.Fatal(err)
	}
	s, err := Open(data, WithAutoOrient(false))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, err := range s.Bands(0, image.Rectangle{}, 64) {
			if err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkJPEGDecodeWhole(b *testing.B) {
	data, err := EncodeBytes(streamTestPixmap(1000, 1000, RGB8, 41), "jpeg", nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := DecodeBytes(data); err != nil {
			b.Fatal(err)
		}
	}
}

func TestJPEGWriterMatchesRestartEncode(t *testing.T) {
	cases := []struct {
		model ColorModel
		f     PixelFormat
		sub   JPEGSubsampling
		w, h  int
	}{
		{RGB, RGB8, JPEGSubsample420, 50, 200}, {RGB, RGB8, JPEGSubsample444, 33, 70}, {RGB, RGB8, JPEGSubsample422, 70, 130},
		{RGB, RGB8, JPEGSubsample440, 21, 129}, {Gray, Gray8, 0, 40, 150}, {CMYK, CMYK8, 0, 17, 90}, {RGB, RGB8, JPEGSubsample420, 9, 10},
	}
	for _, c := range cases {
		src := streamTestPixmap(c.w, c.h, c.f, 51)
		for y := 0; y < c.h; y++ {
			row := src.Row8(y)
			for x := range row {
				row[x] = byte((x*3 + y*5 + int(row[x])/16) % 256)
			}
		}
		o := &JPEGOptions{Quality: 80, Subsampling: c.sub}
		var buf bytes.Buffer
		w, err := NewJPEGWriter(&buf, c.w, c.h, c.f, o, Metadata{})
		if err != nil {
			t.Fatal(err)
		}
		for y := 0; y < c.h; y += 37 {
			if err := w.WriteRows(src.SubImage(image.Rect(0, y, c.w, min(y+37, c.h)))); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := DecodeBytes(buf.Bytes())
		if err != nil {
			t.Fatalf("%v %v: %v", c.model, c.sub, err)
		}
		mcuH := 8
		if c.model == RGB && (c.sub == JPEGSubsample420 || c.sub == JPEGSubsample440) {
			mcuH = 16
		}
		mcuW := 8
		if c.model == RGB && (c.sub == JPEGSubsample420 || c.sub == JPEGSubsample422) {
			mcuW = 16
		}
		ri := (c.w + mcuW - 1) / mcuW * (64 / mcuH)
		whole, err := EncodeBytes(src, "jpeg", &JPEGOptions{Quality: 80, Subsampling: c.sub, StandardTables: true, RestartInterval: ri})
		if err != nil {
			t.Fatal(err)
		}
		want, err := DecodeBytes(whole)
		if err != nil {
			t.Fatal(err)
		}
		if got.Frames[0].Image.Bounds() != want.Frames[0].Image.Bounds() {
			t.Fatalf("%v: size %v vs %v", c.model, got.Bounds(), want.Bounds())
		}
		t.Logf("%v %v %dx%d", c.model, c.sub, c.w, c.h)
		pixmapsEqual(t, FromImage(got), FromImage(want))
	}
	var buf bytes.Buffer
	if _, err := NewJPEGWriter(&buf, 8, 8, RGB8, &JPEGOptions{Progressive: true}, Metadata{}); err == nil {
		t.Fatal("progressive accepted")
	}
	w, _ := NewJPEGWriter(&buf, 8, 8, RGB8, nil, Metadata{})
	if err := w.WriteRows(NewPixmap(image.Rect(0, 0, 9, 1), RGB8)); err == nil {
		t.Fatal("wrong width accepted")
	}
	if err := w.Close(); err == nil {
		t.Fatal("short image closed without error")
	}
}

func TestJPEGWriterTallImage(t *testing.T) {
	if testing.Short() {
		t.Skip("tall JPEG")
	}
	w, h := 2000, 12000
	var buf bytes.Buffer
	jw, err := NewJPEGWriter(&buf, w, h, RGB8, &JPEGOptions{Quality: 70}, Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	band := streamTestPixmap(w, 100, RGB8, 52)
	base := liveHeap()
	var maxLive uint64
	for y := 0; y < h; y += 100 {
		if err := jw.WriteRows(band); err != nil {
			t.Fatal(err)
		}
		if y%3000 == 0 {
			maxLive = max(maxLive, liveHeap()-base)
		}
	}
	if err := jw.Close(); err != nil {
		t.Fatal(err)
	}
	if maxLive > 40<<20 {
		t.Fatalf("writer held %d bytes live while writing a %d MB picture", maxLive, w*h*3>>20)
	}
	// The result reads back through the streaming decoder, band by band.
	s, err := Open(buf.Bytes(), WithAutoOrient(false))
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for b, err := range s.Bands(0, image.Rectangle{}, 256) {
		if err != nil {
			t.Fatal(err)
		}
		rows += b.Rect.Dy()
	}
	if rows != h {
		t.Fatalf("%d of %d rows", rows, h)
	}
}

func TestJPEGWriterMetadataWithMarkerBytes(t *testing.T) {
	// An Exif block that contains the bytes of a scan marker must not confuse
	// the splice.
	exif := append([]byte("II*\x00\x08\x00\x00\x00\x00\x00\x00\x00"), 0xFF, 0xDA, 0xFF, 0xD9, 0xFF, 0xC0)
	src := streamTestPixmap(40, 150, RGB8, 61)
	var buf bytes.Buffer
	w, err := NewJPEGWriter(&buf, 40, 150, RGB8, nil, Metadata{Exif: exif})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteBands(func(yield func(*Pixmap, error) bool) { yield(src, nil) }); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	img, err := DecodeBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(img.Metadata.Exif, exif) || img.Height() != 150 {
		t.Fatalf("metadata or size lost: %d bytes of Exif, height %d", len(img.Metadata.Exif), img.Height())
	}
}
