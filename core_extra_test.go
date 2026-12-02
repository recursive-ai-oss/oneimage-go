package oneimage

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"testing"
	"time"
)

func TestAnimationEditing(t *testing.T) {
	mk := func(c color.NRGBA) *Pixmap {
		p := NewPixmap(image.Rect(0, 0, 8, 6), NRGBA8)
		_ = p.FillColor(c)
		return p
	}
	anim, err := NewAnimation(3,
		Frame{Image: mk(color.NRGBA{255, 0, 0, 255}), Delay: 100 * time.Millisecond},
		Frame{Image: mk(color.NRGBA{0, 255, 0, 255}), Delay: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !anim.Animated() || anim.Duration() != 300*time.Millisecond || anim.LoopCount != 3 {
		t.Fatalf("animation facts: %v %v %v", anim.Animated(), anim.Duration(), anim.LoopCount)
	}
	// Edit one frame and put it back.
	f1, err := anim.Frame(1)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := Apply(f1, Invert())
	if err != nil {
		t.Fatal(err)
	}
	edited, err := anim.WithFrames(anim.Frames[0], Frame{Image: inv.Frames[0].Image, Delay: anim.Frames[1].Delay})
	if err != nil {
		t.Fatal(err)
	}
	r, _, _, _ := edited.Frames[1].Image.At(0, 0).RGBA()
	if r != 0xffff {
		t.Fatalf("inverted green frame has red %#x", r)
	}
	if anim.Frames[1].Image.(*Pixmap).Row8(0)[0] != 0 {
		t.Fatal("editing a frame changed the original")
	}
	withDelays, err := edited.WithDelays(10*time.Millisecond, 20*time.Millisecond)
	if err != nil || withDelays.Duration() != 30*time.Millisecond {
		t.Fatalf("WithDelays: %v %v", withDelays, err)
	}
	// Round trip through every format that stores animations.
	for _, format := range []string{"gif", "png", "webp"} {
		data, err := EncodeBytes(withDelays, format, nil)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		back, err := DecodeBytes(data)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if len(back.Frames) != 2 || back.LoopCount != 3 {
			t.Fatalf("%s: %d frames, loop %d", format, len(back.Frames), back.LoopCount)
		}
		if d := back.Frames[1].Delay; d < 15*time.Millisecond || d > 25*time.Millisecond {
			t.Fatalf("%s: delay %v", format, d)
		}
	}
	// Errors.
	if _, err := NewAnimation(0); !errors.Is(err, ErrOperation) {
		t.Fatalf("no frames: %v", err)
	}
	if _, err := NewAnimation(0, Frame{Image: mk(color.NRGBA{})}, Frame{Image: NewPixmap(image.Rect(0, 0, 3, 3), NRGBA8)}); !errors.Is(err, ErrOperation) {
		t.Fatalf("size mismatch: %v", err)
	}
	if _, err := anim.Frame(2); !errors.Is(err, ErrOperation) {
		t.Fatalf("frame out of range: %v", err)
	}
	if _, err := anim.WithDelays(time.Second); !errors.Is(err, ErrOperation) {
		t.Fatalf("delay count: %v", err)
	}
	if _, err := anim.WithLoopCount(-1); !errors.Is(err, ErrOperation) {
		t.Fatalf("loop count: %v", err)
	}
}

func TestContextCancellation(t *testing.T) {
	src := streamTestPixmap(64, 64, NRGBA8, 21)
	data, err := EncodeBytes(src, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Decode(bytes.NewReader(data), WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Decode: %v", err)
	}
	if _, err := Open(data, WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open: %v", err)
	}
	if err := Encode(io.Discard, src, "png", nil, WithEncodeContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Encode: %v", err)
	}
	if _, err := ApplyContext(ctx, NewImage(src), Invert()); !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyContext: %v", err)
	}
	if _, err := Thumbnail(bytes.NewReader(data), 16, 16, WithOpContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Thumbnail: %v", err)
	}
	// Cancelled while streaming bands.
	big := streamPNG(t, 200, 900)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	s, err := Open(big, WithContext(ctx2), WithAutoOrient(false))
	if err != nil {
		t.Fatal(err)
	}
	bands := 0
	var got error
	for _, err := range s.Bands(0, image.Rectangle{}, 50) {
		if err != nil {
			got = err
			break
		}
		if bands++; bands == 3 {
			cancel2()
		}
	}
	if !errors.Is(got, context.Canceled) || bands != 3 {
		t.Fatalf("bands: %d, %v", bands, got)
	}
	// A live context changes nothing.
	live := context.Background()
	a, err := ApplyContext(live, NewImage(src), Invert(), Grayscale())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Apply(NewImage(src), Invert(), Grayscale())
	pixmapsEqual(t, FromImage(a), FromImage(b))
}

func TestThumbnailVariants(t *testing.T) {
	src := streamTestPixmap(120, 80, RGB8, 22)
	data, _ := EncodeBytes(src, "png", nil)
	want, err := Thumbnail(bytes.NewReader(data), 30, 30)
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func() (*Image, error){
		"bytes":  func() (*Image, error) { return ThumbnailBytes(data, 30, 30) },
		"image":  func() (*Image, error) { return ThumbnailImage(src, 30, 30) },
		"source": func() (*Image, error) { s, _ := Open(data); return ThumbnailSource(s, 30, 30) },
	} {
		got, err := f()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		pixmapsEqual(t, FromImage(got), FromImage(want))
	}
	if _, err := ThumbnailImage(nil, 10, 10); err == nil {
		t.Fatal("nil image accepted")
	}
}

func TestFixedPalettes(t *testing.T) {
	ws, wn := WebSafePalette(), WernerPalette()
	if len(ws) != 139 || len(wn) != 110 {
		t.Fatalf("palette sizes %d, %d", len(ws), len(wn))
	}
	for _, c := range append(ws, wn...) {
		if c.A != 255 {
			t.Fatal("transparent palette entry")
		}
	}
	// Mapping onto the palette stays inside it.
	src := streamTestPixmap(16, 16, RGB8, 23)
	out, err := Apply(NewImage(src), DitherToPalette(colorsOf(wn), DitherNone))
	if err != nil {
		t.Fatal(err)
	}
	in := map[color.NRGBA]bool{}
	for _, c := range wn {
		in[c] = true
	}
	p := FromImage(out.Frames[0].Image)
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := color.NRGBAModel.Convert(p.At(x, y)).(color.NRGBA)
			c.A = 255
			if !in[c] {
				t.Fatalf("%v is not a Werner colour", c)
			}
		}
	}
}

func colorsOf(p []color.NRGBA) []color.Color {
	out := make([]color.Color, len(p))
	for i, c := range p {
		out[i] = c
	}
	return out
}

func TestParallelismSameResult(t *testing.T) {
	src := streamTestPixmap(300, 200, NRGBA8, 24)
	defer SetParallelism(0)
	SetParallelism(1)
	if Parallelism() != 1 {
		t.Fatal("limit not applied")
	}
	a, err := Apply(NewImage(src), Resize(97, 61), GaussianBlur(2))
	if err != nil {
		t.Fatal(err)
	}
	SetParallelism(0)
	b, err := Apply(NewImage(src), Resize(97, 61), GaussianBlur(2))
	if err != nil {
		t.Fatal(err)
	}
	pixmapsEqual(t, FromImage(a), FromImage(b))
}

func TestResizePixmap(t *testing.T) {
	src := streamTestPixmap(100, 60, RGB8, 25)
	dst := NewPixmap(image.Rect(0, 0, 40, 24), RGB8)
	if err := ResizePixmap(dst, src); err != nil {
		t.Fatal(err)
	}
	want, _ := Apply(NewImage(src), Resize(40, 24, WithFit(FitStretch)))
	pixmapsEqual(t, dst, FromImage(want))
	if err := ResizePixmap(NewPixmap(image.Rectangle{}, RGB8), src); err == nil {
		t.Fatal("empty destination accepted")
	}
}

func TestMetadataConveniences(t *testing.T) {
	if _, err := (Metadata{}).ReadExif(); err == nil {
		t.Fatal("empty Exif parsed")
	}
	if _, ok := (Metadata{}).ColorProfile(); ok {
		t.Fatal("profile from nothing")
	}
	icc := SRGB().Bytes()
	p, ok := (Metadata{ICC: icc}).ColorProfile()
	if !ok || p.Model() != RGB {
		t.Fatalf("ICC profile: %v %v", p, ok)
	}
}

func TestSourceReaderAtReload(t *testing.T) {
	src := streamTestPixmap(40, 30, RGB8, 26)
	data, _ := EncodeBytes(src, "png", nil)
	changed := false
	s, err := OpenReaderAt(bytes.NewReader(data), int64(len(data)), WithSourceCheck(func() error {
		if changed {
			return errors.New("file changed")
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Region(0, image.Rect(2, 2, 20, 20))
	if err != nil {
		t.Fatal(err)
	}
	s.Release()
	if s.data != nil {
		t.Fatal("Release kept the compressed bytes of a ReaderAt source")
	}
	b, err := s.Region(0, image.Rect(2, 2, 20, 20))
	if err != nil {
		t.Fatal(err)
	}
	pixmapsEqual(t, b, a)
	s.Release()
	changed = true
	var sce *SourceChangedError
	if _, err := s.Frame(0); !errors.As(err, &sce) {
		t.Fatalf("changed source: %v", err)
	}
}

func TestPixmapBytesRoundTrip(t *testing.T) {
	for _, f := range []PixelFormat{Gray8, NRGBA8, RGB16, NRGBAF32} {
		src := NewPixmap(image.Rect(0, 0, 7, 5), f)
		switch {
		case src.Pix8 != nil:
			for i := range src.Pix8 {
				src.Pix8[i] = byte(i * 7)
			}
		case src.Pix16 != nil:
			for i := range src.Pix16 {
				src.Pix16[i] = uint16(i * 911)
			}
		default:
			for i := range src.PixF {
				src.PixF[i] = float32(i) / 7
			}
		}
		stride := src.PackedRowBytes(7) + 3
		buf := make([]byte, stride*5)
		if err := src.CopyRegion(buf, stride, src.Rect); err != nil {
			t.Fatal(err)
		}
		back, err := NewPixmapFromBytes(7, 5, f, buf, stride)
		if err != nil {
			t.Fatal(err)
		}
		tight := make([]byte, src.PackedRowBytes(7)*5)
		_ = src.CopyRegion(tight, src.PackedRowBytes(7), src.Rect)
		back2, err := NewPixmapFromBytes(7, 5, f, tight, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range []*Pixmap{back, back2} {
			if !bytes.Equal(packedBytesForTest(b), packedBytesForTest(src)) {
				t.Fatalf("%v: pixels differ after a round trip", f)
			}
		}
	}
	if _, err := NewPixmapFromBytes(7, 5, NRGBA8, make([]byte, 10), 0); !errors.Is(err, ErrOperation) {
		t.Fatalf("short data: %v", err)
	}
	if _, err := NewPixmapFromBytes(0, 5, NRGBA8, nil, 0); !errors.Is(err, ErrOperation) {
		t.Fatalf("empty size: %v", err)
	}
	if _, err := NewPixmapFromBytes(60000, 60000, NRGBA8, nil, 0); err == nil {
		t.Fatal("huge size accepted")
	}
}

func packedBytesForTest(p *Pixmap) []byte {
	buf := make([]byte, p.PackedRowBytes(p.Rect.Dx())*p.Rect.Dy())
	_ = p.CopyRegion(buf, p.PackedRowBytes(p.Rect.Dx()), p.Rect)
	return buf
}
