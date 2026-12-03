package oneimage_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	stdgif "image/gif"
	"math/rand"
	"testing"
	"time"

	"recursiveai.org/go/oneimage"
)

// gifFrames builds an animation of small noisy shapes on a transparent screen:
// colours repeat (few palette entries) and pixels switch between opaque and
// transparent from frame to frame.
func gifFrames(n, w, h int, colours int, seed int64) *oneimage.Image {
	rng := rand.New(rand.NewSource(seed))
	pal := make([]color.NRGBA, colours)
	for i := range pal {
		pal[i] = color.NRGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255}
	}
	img := &oneimage.Image{LoopCount: 3}
	for f := 0; f < n; f++ {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if rng.Intn(4) == 0 || (x+f)%7 == 0 {
					continue // transparent
				}
				m.SetNRGBA(x, y, pal[rng.Intn(colours)])
			}
		}
		img.Frames = append(img.Frames, oneimage.Frame{Image: m, Delay: time.Duration(20*(f+1)) * time.Millisecond})
	}
	return img
}

func normalised(t *testing.T, img image.Image) []uint8 {
	t.Helper()
	p := oneimage.FromImage(img)
	q, err := p.Convert(oneimage.NRGBA8)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]uint8, 0, 4*q.Rect.Dx()*q.Rect.Dy())
	for y := q.Rect.Min.Y; y < q.Rect.Max.Y; y++ {
		out = append(out, q.Row8(y)...)
	}
	// The colour of a fully transparent pixel is not preserved.
	for i := 0; i < len(out); i += 4 {
		if out[i+3] == 0 {
			out[i], out[i+1], out[i+2] = 0, 0, 0
		}
	}
	return out
}

func TestGIFRoundTripAnimation(t *testing.T) {
	src := gifFrames(6, 23, 17, 40, 1)
	for _, diff := range []bool{false, true} {
		var buf bytes.Buffer
		if err := oneimage.EncodeGIF(&buf, src, &oneimage.GIFOptions{FrameDifferencing: diff}); err != nil {
			t.Fatal(err)
		}
		got, err := oneimage.DecodeBytes(buf.Bytes())
		if err != nil {
			t.Fatalf("diff=%v: %v", diff, err)
		}
		if len(got.Frames) != len(src.Frames) || got.LoopCount != 3 {
			t.Fatalf("diff=%v: %d frames, loop %d", diff, len(got.Frames), got.LoopCount)
		}
		for i := range src.Frames {
			if !bytes.Equal(normalised(t, src.Frames[i].Image), normalised(t, got.Frames[i].Image)) {
				t.Fatalf("diff=%v: frame %d differs", diff, i)
			}
			if got.Frames[i].Delay != src.Frames[i].Delay {
				t.Fatalf("diff=%v: frame %d delay %v", diff, i, got.Frames[i].Delay)
			}
		}
		// The same input gives the same bytes.
		var again bytes.Buffer
		oneimage.EncodeGIF(&again, src, &oneimage.GIFOptions{FrameDifferencing: diff})
		if !bytes.Equal(buf.Bytes(), again.Bytes()) {
			t.Fatal("encoder output is not deterministic")
		}
	}
}

func TestGIFStdlibReadsOurs(t *testing.T) {
	src := gifFrames(3, 31, 9, 20, 2)
	var buf bytes.Buffer
	if err := oneimage.EncodeGIF(&buf, src, &oneimage.GIFOptions{FrameDifferencing: true}); err != nil {
		t.Fatal(err)
	}
	all, err := stdgif.DecodeAll(&buf)
	if err != nil {
		t.Fatalf("the standard library rejects our file: %v", err)
	}
	if len(all.Image) != 3 || all.LoopCount != 2 { // stdlib counts repeats after the first play
		t.Fatalf("frames %d, loop count %d", len(all.Image), all.LoopCount)
	}
	if all.Delay[2] != 6 {
		t.Fatalf("delay %d", all.Delay[2])
	}
}

func TestGIFReadsStdlib(t *testing.T) {
	pal := color.Palette{color.NRGBA{0, 0, 0, 0}, color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}, color.NRGBA{0, 0, 255, 255}}
	m := image.NewPaletted(image.Rect(0, 0, 40, 30), pal)
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7 % 4)
	}
	var buf bytes.Buffer
	if err := stdgif.Encode(&buf, m, &stdgif.Options{NumColors: 4}); err != nil {
		t.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := stdgif.Decode(bytes.NewReader(buf.Bytes()))
	if !bytes.Equal(normalised(t, ref), normalised(t, got)) {
		t.Fatal("pixels differ from the standard library's decode")
	}
}

func TestGIFReduction(t *testing.T) {
	// 4096 distinct colours reduced to 32: every pixel within a plausible
	// distance, and no more than 32 palette entries used.
	m := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x * 4), uint8(y * 4), uint8((x + y) * 2), 255})
		}
	}
	for _, q := range []oneimage.Quantizer{oneimage.QuantizerWu, oneimage.QuantizerOctree} {
		for _, d := range []oneimage.Dither{oneimage.DitherNone, oneimage.DitherDefault, oneimage.DitherBayer4x4} {
			var buf bytes.Buffer
			if err := oneimage.EncodeGIF(&buf, m, &oneimage.GIFOptions{MaxColors: 32, Quantizer: q, Dither: d}); err != nil {
				t.Fatal(err)
			}
			got, err := oneimage.DecodeBytes(buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			seen := map[color.NRGBA]bool{}
			var sum float64
			a, b := normalised(t, m), normalised(t, got)
			for i := 0; i < len(a); i += 4 {
				seen[color.NRGBA{b[i], b[i+1], b[i+2], b[i+3]}] = true
				for c := 0; c < 3; c++ {
					d := float64(a[i+c]) - float64(b[i+c])
					if d < 0 {
						d = -d
					}
					sum += d
				}
			}
			if len(seen) > 32 {
				t.Fatalf("%v/%v: %d colours", q, d, len(seen))
			}
			if mean := sum / float64(len(a)/4*3); mean > 16 {
				t.Fatalf("%v/%v: mean error %.1f", q, d, mean)
			}
		}
	}
}

func TestGIFFixedPalettes(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 37)
	}
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
	}
	for _, q := range []oneimage.Quantizer{oneimage.QuantizerWebSafe, oneimage.QuantizerWerner} {
		var buf bytes.Buffer
		if err := oneimage.EncodeGIF(&buf, m, &oneimage.GIFOptions{Quantizer: q}); err != nil {
			t.Fatal(err)
		}
		if _, err := stdgif.Decode(&buf); err != nil {
			t.Fatal(err)
		}
	}
	err := oneimage.EncodeGIF(&bytes.Buffer{}, m, &oneimage.GIFOptions{Quantizer: oneimage.QuantizerWebSafe, MaxColors: 64})
	if !errors.Is(err, oneimage.ErrOperation) {
		t.Fatalf("a fixed palette larger than MaxColors: %v", err)
	}
}

func TestGIFMetadataRoundTrip(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img := oneimage.NewImage(m)
	img.Metadata.XMP = []byte("<x:xmpmeta>hello, \x00\x01\xff bytes</x:xmpmeta>")
	img.Metadata.ICC = bytes.Repeat([]byte{7, 8, 9}, 200)
	var buf bytes.Buffer
	if err := oneimage.EncodeGIF(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Metadata.XMP, img.Metadata.XMP) || !bytes.Equal(got.Metadata.ICC, img.Metadata.ICC) {
		t.Fatalf("metadata lost: xmp %q icc %d bytes", got.Metadata.XMP, len(got.Metadata.ICC))
	}
	if _, err := stdgif.Decode(bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatalf("the standard library cannot skip our extensions: %v", err)
	}
	buf.Reset()
	oneimage.EncodeGIF(&buf, img, &oneimage.GIFOptions{StripMetadata: true})
	got, _ = oneimage.DecodeBytes(buf.Bytes())
	if got.Metadata.XMP != nil || got.Metadata.ICC != nil {
		t.Fatal("StripMetadata kept metadata")
	}
}

// A frame much bigger than its data can fill must not allocate for itself:
// within what LZW could expand to it is a limit error, beyond that damage.
func TestGIFExpansionGuard(t *testing.T) {
	hdr := func(w, h, dataLen int) []byte {
		b := []byte("GIF89a")
		b = append(b, 100, 0, 100, 0, 0x80, 0, 0, 0, 0, 0, 255, 255, 255)
		b = append(b, 0x2C, 0, 0, 0, 0, byte(w), byte(w>>8), byte(h), byte(h>>8), 0, 2)
		for dataLen > 0 {
			n := min(dataLen, 255)
			b = append(b, byte(n))
			b = append(b, make([]byte, n)...)
			dataLen -= n
		}
		return append(b, 0, 0x3B)
	}
	_, err := oneimage.DecodeBytes(hdr(4000, 4000, 5000))
	if !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("expansion: %v", err)
	}
	_, err = oneimage.DecodeBytes(hdr(30000, 30000, 100))
	if !errors.Is(err, oneimage.ErrFormat) {
		t.Fatalf("impossible expansion: %v", err)
	}
	var buf bytes.Buffer
	oneimage.EncodeGIF(&buf, gifFrames(5, 4, 4, 3, 1), nil)
	_, err = oneimage.DecodeBytes(buf.Bytes(), oneimage.WithLimits(oneimage.Limits{MaxFrames: 4}))
	if !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("frame limit: %v", err)
	}
}

func TestGIFIdentify(t *testing.T) {
	var buf bytes.Buffer
	oneimage.EncodeGIF(&buf, gifFrames(4, 10, 7, 5, 3), nil)
	info, err := oneimage.IdentifyBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	gi := info.Details.(*oneimage.GIFInfo)
	if info.Format != "gif" || info.Width != 10 || info.Height != 7 || info.NumFrames != 4 || info.LoopCount != 3 || gi.Version != "89a" || len(gi.Frames) != 4 {
		t.Fatalf("%+v %+v", info, gi)
	}
}

func FuzzDecodeGIF(f *testing.F) {
	var buf bytes.Buffer
	oneimage.EncodeGIF(&buf, gifFrames(3, 12, 9, 6, 4), &oneimage.GIFOptions{FrameDifferencing: true})
	f.Add(buf.Bytes())
	buf.Reset()
	oneimage.EncodeGIF(&buf, gifFrames(1, 5, 5, 200, 5), nil)
	f.Add(buf.Bytes())
	lim := oneimage.Limits{MaxPixels: 1 << 20, MaxTotalPixels: 1 << 22, MaxFrames: 64}
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := oneimage.DecodeBytes(data, oneimage.WithLimits(lim), oneimage.WithFormat("gif"))
		if err != nil {
			if !errors.Is(err, oneimage.ErrFormat) && !errors.Is(err, oneimage.ErrLimit) && !errors.Is(err, oneimage.ErrUnsupported) {
				t.Fatalf("error outside the categories: %v", err)
			}
			return
		}
		again, err := oneimage.DecodeBytes(data, oneimage.WithLimits(lim), oneimage.WithFormat("gif"))
		if err != nil || len(again.Frames) != len(img.Frames) {
			t.Fatal("decoding is not deterministic")
		}
		for i := range img.Frames {
			if !bytes.Equal(img.Frames[i].Image.(*oneimage.Pixmap).Pix8, again.Frames[i].Image.(*oneimage.Pixmap).Pix8) {
				t.Fatal("decoding is not deterministic")
			}
		}
	})
}

func benchGIF(w, h int) []byte {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(1))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8((x/8+y/8)*16) + uint8(rng.Intn(3))
			m.SetNRGBA(x, y, color.NRGBA{v, v / 2, 255 - v, 255})
		}
	}
	var buf bytes.Buffer
	oneimage.EncodeGIF(&buf, m, nil)
	return buf.Bytes()
}

func BenchmarkGIFDecode(b *testing.B) {
	data := benchGIF(512, 512)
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
			if _, err := stdgif.DecodeAll(bytes.NewReader(data)); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGIFEncode(b *testing.B) {
	m := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for y := 0; y < 512; y++ {
		for x := 0; x < 512; x++ {
			v := uint8((x/8 + y/8) * 16)
			m.SetNRGBA(x, y, color.NRGBA{v, v / 2, 255 - v, 255})
		}
	}
	b.Run("oneimage-exact", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			oneimage.EncodeGIF(&bytes.Buffer{}, m, nil)
		}
	})
	b.Run("oneimage-reduced-32", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			oneimage.EncodeGIF(&bytes.Buffer{}, m, &oneimage.GIFOptions{MaxColors: 32})
		}
	})
	b.Run("stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			stdgif.Encode(&bytes.Buffer{}, m, nil)
		}
	})
}
