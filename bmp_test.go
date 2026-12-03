package oneimage_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"io"
	"testing"

	"recursiveai.org/go/oneimage"
)

func noisy(w, h int, alpha bool, seed int64) *image.NRGBA {
	return noisyNRGBA(w, h, seed, alpha)
}

func equalRGBA(t *testing.T, a, b image.Image) {
	t.Helper()
	if !bytes.Equal(normalised(t, a), normalised(t, b)) {
		t.Fatal("pixels differ")
	}
}

func TestBMPRoundTrip(t *testing.T) {
	for _, alpha := range []bool{false, true} {
		for _, size := range [][2]int{{1, 1}, {3, 5}, {17, 4}, {64, 33}} {
			var src image.Image = noisy(size[0], size[1], alpha, 7)
			if !alpha {
				// A pixel format without alpha is written at 24 bits.
				rgb, err := oneimage.FromImage(src).Convert(oneimage.RGB8)
				if err != nil {
					t.Fatal(err)
				}
				src = rgb
			}
			var buf bytes.Buffer
			if err := oneimage.EncodeBMP(&buf, src, nil); err != nil {
				t.Fatal(err)
			}
			got, err := oneimage.DecodeBytes(buf.Bytes())
			if err != nil {
				t.Fatalf("%v alpha=%v: %v", size, alpha, err)
			}
			equalRGBA(t, src, got)
			bi := got.Details.(*oneimage.BMPInfo)
			if alpha && bi.BitsPerPixel != 32 || !alpha && bi.BitsPerPixel != 24 {
				t.Fatalf("alpha=%v written at %d bits", alpha, bi.BitsPerPixel)
			}
			var again bytes.Buffer
			oneimage.EncodeBMP(&again, src, nil)
			if !bytes.Equal(buf.Bytes(), again.Bytes()) {
				t.Fatal("not deterministic")
			}
		}
	}
}

func TestBMPEmbeddedProfile(t *testing.T) {
	img := oneimage.NewImage(noisy(5, 5, false, 1))
	img.Metadata.ICC = bytes.Repeat([]byte{1, 2, 3, 4}, 100)
	var buf bytes.Buffer
	if err := oneimage.EncodeBMP(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Metadata.ICC, img.Metadata.ICC) {
		t.Fatal("profile lost")
	}
	equalRGBA(t, img, got)
}

func TestBMPIndexed(t *testing.T) {
	// A 4-bit file with a 3-entry table: index 5 is past the table, so black.
	b := []byte("BM")
	b = append(b, make([]byte, 12)...)
	hdr := make([]byte, 40)
	hdr[0], hdr[4], hdr[8], hdr[12], hdr[14] = 40, 4, 1, 1, 4
	hdr[32] = 3
	b = append(b, hdr...)
	b = append(b, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 0) // red, green, blue (BGRA)
	b[10] = byte(len(b))
	b = append(b, 0x01, 0x25, 0, 0) // indices 0 1 2 5
	img, err := oneimage.DecodeBytes(b, oneimage.WithKeepIndexed())
	if err != nil {
		t.Fatal(err)
	}
	p, ok := img.Frames[0].Image.(*image.Paletted)
	if !ok || p.Pix[0] != 0 || p.Pix[3] != 5 {
		t.Fatalf("%T %v", img.Frames[0].Image, p)
	}
	if got := color.NRGBAModel.Convert(p.At(3, 0)); got != (color.NRGBA{0, 0, 0, 255}) {
		t.Fatalf("index past the table: %v", got)
	}
	plain, _ := oneimage.DecodeBytes(b)
	if c := color.NRGBAModel.Convert(plain.At(1, 0)); c != (color.NRGBA{0, 255, 0, 255}) {
		t.Fatalf("green entry: %v", c)
	}
}

func TestBMPLimits(t *testing.T) {
	// A header declaring 60000x60000 pixels in a 54-byte file.
	b := []byte("BM")
	b = append(b, make([]byte, 12)...)
	hdr := make([]byte, 40)
	hdr[0], hdr[12], hdr[14] = 40, 1, 24
	put := func(o, v int) { hdr[o], hdr[o+1], hdr[o+2], hdr[o+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24) }
	put(4, 60000)
	put(8, 60000)
	b = append(b, hdr...)
	b[10] = 54
	if _, err := oneimage.DecodeBytes(b); !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("huge declaration: %v", err)
	}
	// Within the limits the data must be there.
	put(4, 1000)
	put(8, 1000)
	copy(b[14:], hdr)
	if _, err := oneimage.DecodeBytes(b); !errors.Is(err, oneimage.ErrFormat) {
		t.Fatalf("missing pixel data: %v", err)
	}
	// RLE cannot fill what its data cannot paint.
	put(4, 10000)
	put(8, 10000)
	put(16, 1) // RLE8
	hdr[14] = 8
	b = append(b[:14], hdr...)
	b = append(b, make([]byte, 1024+1024)...)
	b[10] = 54
	if _, err := oneimage.DecodeBytes(b); !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("RLE bomb: %v", err)
	}
}

func TestICORoundTrip(t *testing.T) {
	img := &oneimage.Image{}
	for _, s := range []int{16, 32, 48, 256} {
		img.Frames = append(img.Frames, oneimage.Frame{Image: noisy(s, s, true, int64(s))})
	}
	for _, thr := range []int{0, 1, 33, 257} {
		var buf bytes.Buffer
		if err := oneimage.EncodeICO(&buf, img, &oneimage.ICOOptions{PNGThreshold: thr}); err != nil {
			t.Fatal(err)
		}
		got, err := oneimage.DecodeBytes(buf.Bytes())
		if err != nil {
			t.Fatalf("threshold %d: %v", thr, err)
		}
		if len(got.Frames) != 4 {
			t.Fatalf("%d frames", len(got.Frames))
		}
		info := got.Details.(*oneimage.ICOInfo)
		eff := thr
		if eff == 0 {
			eff = 256
		}
		for i, f := range img.Frames {
			if wantPNG := f.Image.Bounds().Dx() >= eff; info.Entries[i].PNG != wantPNG {
				t.Fatalf("threshold %d entry %d: PNG=%v", thr, i, info.Entries[i].PNG)
			}
			// Fully transparent pixels lose their colour, so compare normalised.
			equalRGBA(t, f.Image, got.Frames[i].Image)
		}
	}
}

func TestICOCursorAndMask(t *testing.T) {
	// A 2x2 cursor with a 24-bit bitmap and an AND mask hiding the top right pixel.
	dib := make([]byte, 40)
	dib[0], dib[4], dib[8], dib[12], dib[14] = 40, 2, 4, 1, 24
	rows := []byte{ // bottom-up, BGR, rows padded to 4
		1, 2, 3, 4, 5, 6, 0, 0,
		7, 8, 9, 10, 11, 12, 0, 0,
	}
	mask := []byte{0, 0, 0, 0, 0x40, 0, 0, 0} // bottom row clear; top row: second pixel set
	dib = append(append(dib, rows...), mask...)
	file := []byte{0, 0, 2, 0, 1, 0, 2, 2, 0, 0, 1, 0, 1, 0}
	file = append(file, byte(len(dib)), 0, 0, 0, 22, 0, 0, 0)
	file = append(file, dib...)
	img, err := oneimage.DecodeBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	info := img.Details.(*oneimage.ICOInfo)
	if !info.Cursor || info.Entries[0].HotspotX != 1 || info.Entries[0].HotspotY != 1 {
		t.Fatalf("%+v", info)
	}
	if c := color.NRGBAModel.Convert(img.At(1, 0)).(color.NRGBA); c.A != 0 {
		t.Fatalf("masked pixel is %v", c)
	}
	if c := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA); c != (color.NRGBA{9, 8, 7, 255}) {
		t.Fatalf("top left %v", c)
	}
}

func TestICOEncodeLimits(t *testing.T) {
	err := oneimage.EncodeICO(&bytes.Buffer{}, image.NewNRGBA(image.Rect(0, 0, 257, 4)), nil)
	if !errors.Is(err, oneimage.ErrOperation) {
		t.Fatalf("oversize entry: %v", err)
	}
}

func fuzzSeeds(f *testing.F) {
	var buf bytes.Buffer
	oneimage.EncodeBMP(&buf, noisy(9, 7, true, 1), nil)
	f.Add(buf.Bytes())
	buf.Reset()
	oneimage.EncodeBMP(&buf, noisy(9, 7, false, 2), nil)
	f.Add(buf.Bytes())
	buf.Reset()
	img := &oneimage.Image{Frames: []oneimage.Frame{{Image: noisy(8, 8, true, 3)}, {Image: noisy(20, 20, true, 4)}}}
	oneimage.EncodeICO(&buf, img, &oneimage.ICOOptions{PNGThreshold: 20})
	f.Add(buf.Bytes())
}

func fuzzDecode(format string) func(*testing.T, []byte) {
	lim := oneimage.Limits{MaxPixels: 1 << 20, MaxTotalPixels: 1 << 22, MaxFrames: 64}
	return func(t *testing.T, data []byte) {
		img, err := oneimage.DecodeBytes(data, oneimage.WithLimits(lim), oneimage.WithFormat(format))
		if err != nil {
			if !errors.Is(err, oneimage.ErrFormat) && !errors.Is(err, oneimage.ErrLimit) && !errors.Is(err, oneimage.ErrUnsupported) {
				t.Fatalf("error outside the categories: %v", err)
			}
			return
		}
		again, err := oneimage.DecodeBytes(data, oneimage.WithLimits(lim), oneimage.WithFormat(format))
		if err != nil || len(again.Frames) != len(img.Frames) {
			t.Fatal("decoding is not deterministic")
		}
		for i, f := range img.Frames {
			if f.Image.Bounds().Empty() {
				t.Fatal("empty frame")
			}
			if !bytes.Equal(normalised(t, f.Image), normalised(t, again.Frames[i].Image)) {
				t.Fatal("decoding is not deterministic")
			}
		}
	}
}

func FuzzDecodeBMP(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(fuzzDecode("bmp"))
}

func FuzzDecodeICO(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(fuzzDecode("ico"))
}

func BenchmarkBMP(b *testing.B) {
	src := noisy(512, 512, false, 1)
	var buf bytes.Buffer
	oneimage.EncodeBMP(&buf, src, nil)
	data := buf.Bytes()
	b.Run("decode", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		for b.Loop() {
			if _, err := oneimage.DecodeBytes(data); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("encode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			oneimage.EncodeBMP(&bytes.Buffer{}, src, nil)
		}
	})
}

// BitsPerPixel 0 follows the pixel format, not the pixels: an NRGBA image
// whose pixels are all opaque is still written at 32 bits, as the streaming
// writer writes it.
func TestBMPDepthFollowsFormat(t *testing.T) {
	src := noisy(5, 4, false, 3)
	var whole bytes.Buffer
	if err := oneimage.EncodeBMP(&whole, src, nil); err != nil {
		t.Fatal(err)
	}
	if got := int(whole.Bytes()[28]); got != 32 {
		t.Fatalf("opaque NRGBA written at %d bits, want 32", got)
	}
	streamed := &seekBuf{}
	bw, err := oneimage.NewBMPWriter(streamed, 5, 4, oneimage.NRGBA8, nil, oneimage.Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	// Bands come top to bottom; the writer seeks to each one's place.
	for y := 0; y < 4; y += 2 {
		if err := bw.WriteRows(src.SubImage(image.Rect(0, y, 5, y+2))); err != nil {
			t.Fatal(err)
		}
	}
	if err := bw.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(whole.Bytes(), streamed.b) {
		t.Fatal("one *BMPOptions{} gives different bytes from EncodeBMP and the writer")
	}
}

// seekBuf is an in-memory io.WriteSeeker.
type seekBuf struct {
	b   []byte
	pos int
}

func (s *seekBuf) Write(p []byte) (int, error) {
	if end := s.pos + len(p); end > len(s.b) {
		s.b = append(s.b, make([]byte, end-len(s.b))...)
	}
	copy(s.b[s.pos:], p)
	s.pos += len(p)
	return len(p), nil
}

func (s *seekBuf) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		s.pos = int(off)
	case io.SeekCurrent:
		s.pos += int(off)
	case io.SeekEnd:
		s.pos = len(s.b) + int(off)
	}
	return int64(s.pos), nil
}
