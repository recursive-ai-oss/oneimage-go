package oneimage

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"iter"
	"strings"
	"sync/atomic"
	"testing"
)

// testRegistry builds a registry for a test and panics when a format is bad.
func testRegistry(formats ...Format) *Registry {
	r, err := NewRegistry(formats...)
	if err != nil {
		panic(err)
	}
	return r
}

func TestNewRegistryReportsBadFormats(t *testing.T) {
	png, _ := LookupFormat("png")
	sniff := func([]byte) bool { return false }
	r, err := NewRegistry(png, Format{Name: "", Sniff: sniff}, Format{Name: "png", Sniff: sniff}, Format{Name: "nosniff"})
	if r != nil || !errors.Is(err, ErrOperation) {
		t.Fatalf("got %v, %v", r, err)
	}
	if u, ok := err.(interface{ Unwrap() []error }); !ok || len(u.Unwrap()) != 3 {
		t.Errorf("want 3 joined failures, got %v", err)
	}
	if r, err := NewRegistry(png); err != nil || r == nil {
		t.Errorf("a good registry: %v %v", r, err)
	}
}

func TestCheckMethodsResolveTheReceiver(t *testing.T) {
	var zero Limits
	if err := zero.CheckFrame("x", 100, 100); err != nil {
		t.Errorf("zero limits mean the defaults: %v", err)
	}
	if err := zero.CheckFrame("x", 1<<30, 1); !errors.Is(err, ErrLimit) {
		t.Errorf("zero limits still bound the dimension: %v", err)
	}
	if err := zero.CheckFrames("x", []image.Point{{X: 10, Y: 10}}); err != nil {
		t.Errorf("CheckFrames: %v", err)
	}
	if err := zero.CheckTotal("x", 2, 10, 10); err != nil {
		t.Errorf("CheckTotal: %v", err)
	}
	if err := zero.CheckFrameBytes("x", 10, 10, 4); err != nil {
		t.Errorf("CheckFrameBytes: %v", err)
	}
	if err := zero.CheckMetadataBytes("x", 10); err != nil {
		t.Errorf("CheckMetadataBytes: %v", err)
	}
	if err := (Limits{MaxMetadataBytes: 5}).CheckMetadataBytes("x", 10); !errors.Is(err, ErrLimit) {
		t.Errorf("explicit limit: %v", err)
	}
}

func TestFormatNewOptionsMatchesNilOptions(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 9, 7), NRGBA8)
	for i := range pm.Pix8 {
		pm.Pix8[i] = byte(i * 5)
	}
	n := 0
	for _, f := range Formats() {
		if f.Encoder == nil || f.NewOptions == nil {
			continue
		}
		n++
		a, err := EncodeBytes(pm, f.Name, nil)
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		o := f.NewOptions()
		if o == nil {
			t.Fatalf("%s: NewOptions returned nil", f.Name)
		}
		b, err := EncodeBytes(pm, f.Name, o)
		if err != nil {
			t.Fatalf("%s with zero options: %v", f.Name, err)
		}
		if string(a) != string(b) {
			t.Errorf("%s: zero options and nil options give different bytes", f.Name)
		}
	}
	if n < 7 {
		t.Errorf("only %d built-in encoders offer NewOptions", n)
	}
}

// raDecoder is a plug-in decoder that reads through an io.ReaderAt and counts
// what it asks for.
type raDecoder struct {
	bytesDecodes int
	raDecodes    int
	readBytes    int
}

func (d *raDecoder) Capabilities() Capabilities { return 0 }
func (d *raDecoder) Identify(data []byte, lim Limits) (Info, error) {
	return Info{Width: 2, Height: 2, NumFrames: 1}, nil
}
func (d *raDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	d.bytesDecodes++
	return NewImage(NewPixmap(image.Rect(0, 0, 2, 2), NRGBA8)), nil
}
func (d *raDecoder) IdentifyReaderAt(r io.ReaderAt, size int64, lim Limits) (Info, error) {
	return Info{Width: 2, Height: 2, NumFrames: 1}, nil
}
func (d *raDecoder) DecodeReaderAt(r io.ReaderAt, size int64, req *DecodeRequest) (*Image, error) {
	d.raDecodes++
	var b [4]byte
	n, _ := r.ReadAt(b[:], 4)
	d.readBytes += n
	return NewImage(NewPixmap(image.Rect(0, 0, 2, 2), NRGBA8)), nil
}

func TestReaderAtDecoderIsUsedWithoutBuffering(t *testing.T) {
	dec := &raDecoder{}
	reg := testRegistry(Format{Name: "rat", Sniff: func(h []byte) bool { return bytes.HasPrefix(h, []byte("RAT1")) }, Decoder: dec})
	file := append([]byte("RAT1"), make([]byte, 1000)...)
	s, err := OpenReaderAt(bytes.NewReader(file), int64(len(file)), WithRegistry(reg))
	if err != nil {
		t.Fatal(err)
	}
	if s.NumFrames() != 1 {
		t.Fatalf("frames %d", s.NumFrames())
	}
	if _, err := s.Frame(0); err != nil {
		t.Fatal(err)
	}
	if dec.raDecodes != 1 || dec.bytesDecodes != 0 || dec.readBytes != 4 {
		t.Errorf("ReaderAt decodes %d, byte decodes %d, bytes read %d", dec.raDecodes, dec.bytesDecodes, dec.readBytes)
	}
	// A byte source still reaches the plain Decode.
	s2, err := Open(file, WithRegistry(reg))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Frame(0); err != nil || dec.bytesDecodes != 1 {
		t.Errorf("Open: %v, byte decodes %d", err, dec.bytesDecodes)
	}
	// A too-large file is refused before the decoder runs.
	if _, err := OpenReaderAt(bytes.NewReader(file), int64(len(file)), WithRegistry(reg), WithLimits(Limits{MaxInputBytes: 100})); !errors.Is(err, ErrLimit) {
		t.Errorf("input limit: %v", err)
	}
}

func TestDitherSurface(t *testing.T) {
	if _, err := ParseDither("ordered"); err == nil {
		t.Error(`"ordered" is not a dither any more`)
	}
	if Dither(16).Valid() {
		t.Error("DitherOrdered3x3 is the last dither")
	}
	// The dither of a dither op is its argument; WithDither does not reach it.
	pm := NewPixmap(image.Rect(0, 0, 16, 16), NRGBA8)
	for i := range pm.Pix8 {
		pm.Pix8[i] = byte(i * 3)
		if i%4 == 3 {
			pm.Pix8[i] = 255
		}
	}
	a, err := BinaryDither(DitherBayer4x4).Apply(NewImage(pm))
	if err != nil {
		t.Fatal(err)
	}
	b, err := BinaryDither(DitherBayer4x4, WithDither(DitherNone)).Apply(NewImage(pm))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(FromImage(a.Frames[0].Image).Pix8, FromImage(b.Frames[0].Image).Pix8) {
		t.Error("WithDither changed a BinaryDither")
	}
}

func TestThumbnailOpCarriesThePrivacyRule(t *testing.T) {
	data := pngWithOrientation(t, 40, 20, 6)
	img, err := DecodeBytes(data, WithAutoOrient(false))
	if err != nil {
		t.Fatal(err)
	}
	img.Metadata.XMP = []byte("<x/>")
	img.Metadata.ICC = []byte("icc")
	out, err := Apply(img, ThumbnailOp(10, 10))
	if err != nil {
		t.Fatal(err)
	}
	if out.Width() != 5 || out.Height() != 10 {
		t.Errorf("size %dx%d: want upright 5x10", out.Width(), out.Height())
	}
	if len(out.Metadata.Exif) != 0 || len(out.Metadata.XMP) != 0 || string(out.Metadata.ICC) != "icc" || out.Metadata.Orientation != 1 {
		t.Errorf("metadata not stripped as a thumbnail: %+v", out.Metadata)
	}
	if len(img.Metadata.Exif) == 0 || len(img.Metadata.XMP) == 0 {
		t.Error("the input was changed")
	}
	kept, err := Apply(img, ThumbnailOp(10, 10, WithKeepMetadata(true)))
	if err != nil || len(kept.Metadata.Exif) == 0 || len(kept.Metadata.XMP) == 0 {
		t.Errorf("WithKeepMetadata: %v %+v", err, kept.Metadata)
	}
	// The three entry points agree.
	a, err := ThumbnailImage(img, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ThumbnailBytes(data, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if a.Width() != out.Width() || b.Width() != out.Width() || len(a.Metadata.Exif) != 0 || len(b.Metadata.Exif) != 0 {
		t.Error("Thumbnail, ThumbnailImage and ThumbnailOp differ")
	}
	// An image that is already the right size still loses its blobs.
	small := NewImage(NewPixmap(image.Rect(0, 0, 4, 4), NRGBA8))
	small.Metadata.XMP = []byte("<x/>")
	same, err := Apply(small, ThumbnailOp(10, 10))
	if err != nil || len(same.Metadata.XMP) != 0 || len(small.Metadata.XMP) == 0 {
		t.Errorf("identity thumbnail: %v %+v", err, same.Metadata)
	}
}

func TestFormatLookupAcceptsExtensions(t *testing.T) {
	for in, want := range map[string]string{"jpg": "jpeg", "JPG": "jpeg", "tif": "tiff", ".png": "png", "jpeg": "jpeg", "photo.webp": "webp"} {
		if f, ok := LookupFormat(in); !ok || f.Name != want {
			t.Errorf("LookupFormat(%q) = %q, %v", in, f.Name, ok)
		}
	}
	if _, ok := LookupFormat("nosuch"); ok {
		t.Error("an unknown name was found")
	}
	pm := NewPixmap(image.Rect(0, 0, 3, 3), NRGBA8)
	a, err := EncodeBytes(pm, "jpg", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := EncodeBytes(pm, "jpeg", nil)
	if !bytes.Equal(a, b) {
		t.Error("jpg and jpeg encode differently")
	}
}

func TestConvert(t *testing.T) {
	src := pngWithOrientation(t, 40, 20, 6)
	var out bytes.Buffer
	if err := Convert(&out, "jpg", bytes.NewReader(src), ThumbnailOp(10, 10)); err != nil {
		t.Fatal(err)
	}
	got, err := DecodeBytes(out.Bytes())
	if err != nil || got.Format != "jpeg" || got.Width() != 5 || got.Height() != 10 {
		t.Fatalf("%v %v", got, err)
	}
	if len(got.Metadata.Exif) != 0 {
		t.Error("a thumbnail op strips the Exif block")
	}
	// Without a thumbnail op the blocks are carried over.
	out.Reset()
	if err := Convert(&out, "png", bytes.NewReader(src), Resize(10, 0)); err != nil {
		t.Fatal(err)
	}
	got, err = DecodeBytes(out.Bytes())
	if err != nil || len(got.Metadata.Exif) == 0 || got.Width() != 10 || got.Height() != 20 {
		t.Fatalf("resize: %v %+v", err, got.Metadata)
	}
	if err := Convert(&out, "nosuch", bytes.NewReader(src)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("unknown format: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ConvertContext(ctx, &out, "png", bytes.NewReader(src)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestFramePixmapAndStrideBytes(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 5, 3), NRGBA16)
	if got := pm.StrideBytes(); got != 5*4*2 {
		t.Errorf("16-bit StrideBytes %d", got)
	}
	if got := NewPixmap(image.Rect(0, 0, 5, 3), RGB8).StrideBytes(); got != 15 {
		t.Errorf("8-bit StrideBytes %d", got)
	}
	f := Frame{Image: pm}
	if got, err := f.Pixmap(); err != nil || got != pm {
		t.Errorf("a Pixmap frame is returned as is: %v %v", got, err)
	}
	pal := image.NewPaletted(image.Rect(0, 0, 2, 2), []color.Color{color.NRGBA{R: 1, G: 2, B: 3, A: 255}, color.NRGBA{A: 0}})
	got, err := Frame{Image: pal}.Pixmap()
	if err != nil || got == nil || got.Rect.Dx() != 2 {
		t.Errorf("paletted frame: %v %v", got, err)
	}
	if _, err := (Frame{}).Pixmap(); !errors.Is(err, ErrOperation) {
		t.Errorf("empty frame: %v", err)
	}
}

func TestZeroPixmapIsSafe(t *testing.T) {
	var p Pixmap
	_ = p.Bounds()
	_ = p.ColorModel()
	_ = p.At(0, 0)
	_ = p.StrideBytes()
	if !p.Opaque() {
		_ = 0
	}
	if NewImage(nil) != nil {
		t.Error("NewImage(nil) must be nil")
	}
}

func TestFormatErrorOffset(t *testing.T) {
	data, err := EncodeBytes(NewPixmap(image.Rect(0, 0, 4, 4), NRGBA8), "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	bad := append([]byte(nil), data...)
	bad[8+25+8] ^= 0xff // the first byte of the first chunk after IHDR
	_, err = DecodeBytes(bad)
	var fe *FormatError
	if !errors.As(err, &fe) || !errors.Is(err, ErrFormat) {
		t.Fatalf("got %v", err)
	}
	if fe.Offset != 8+25 {
		t.Errorf("offset %d, want %d (%v)", fe.Offset, 8+25, err)
	}
}

func TestDescribeListsIgnoredOptions(t *testing.T) {
	img := NewImage(NewPixmap(image.Rect(0, 0, 20, 20), NRGBA8))
	lines, err := Describe(img, Resize(10, 10, WithDither(DitherNone), WithFit(FitStretch)), GaussianBlur(1, WithFit(FitCover), WithFit(FitCover)))
	if err != nil {
		t.Fatal(err)
	}
	// Outermost (last) operation first.
	if len(lines) != 3 || strings.Contains(lines[2], "ignored") {
		t.Fatalf("lines %q", lines)
	}
	if !strings.HasSuffix(lines[0], "[ignored: WithFit]") {
		t.Errorf("gaussian_blur ignores WithFit: %q", lines[0])
	}
	if !strings.HasSuffix(lines[1], "[ignored: WithDither]") {
		t.Errorf("resize ignores WithDither: %q", lines[1])
	}
}

// bytesSeeker is an in-memory io.WriteSeeker for the TIFF writer.
type bytesSeeker struct {
	buf []byte
	pos int64
}

func (b *bytesSeeker) Write(p []byte) (int, error) {
	if end := int(b.pos) + len(p); end > len(b.buf) {
		b.buf = append(b.buf, make([]byte, end-len(b.buf))...)
	}
	copy(b.buf[b.pos:], p)
	b.pos += int64(len(p))
	return len(p), nil
}

func (b *bytesSeeker) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		b.pos = off
	case io.SeekEnd:
		b.pos = int64(len(b.buf)) + off
	default:
		b.pos += off
	}
	return b.pos, nil
}

// The four streaming writers share one shape: a pixel format at construction,
// WriteBands leaves the file open, and Close can be called again.
func TestStreamingWritersShareOneShape(t *testing.T) {
	src := NewPixmap(image.Rect(0, 0, 16, 12), NRGBA8)
	for i := range src.Pix8 {
		src.Pix8[i] = byte(i * 7)
	}
	bands := func(yield func(*Pixmap, error) bool) {
		if yield(src, nil) {
			return
		}
	}
	var pngBuf, jpgBuf bytes.Buffer
	bmpBuf, tiffBuf := &bytesSeeker{}, &bytesSeeker{}
	pw, err := NewPNGWriter(&pngBuf, 16, 12, NRGBA8, nil, Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	jw, err := NewJPEGWriter(&jpgBuf, 16, 12, RGB8, nil, Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	bw, err := NewBMPWriter(bmpBuf, 16, 12, NRGBA8, nil, Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	tw, err := NewTIFFWriter(tiffBuf, 16, 12, NRGBA8, nil, Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	for name, w := range map[string]interface {
		WriteBands(iter.Seq2[*Pixmap, error]) error
		Close() error
	}{"png": pw, "jpeg": jw, "bmp": bw, "tiff": tw} {
		if err := w.WriteBands(bands); err != nil {
			t.Fatalf("%s WriteBands: %v", name, err)
		}
	}
	// WriteBands did not close: the PNG has no IEND yet, the JPEG no EOI.
	if bytes.HasSuffix(pngBuf.Bytes(), []byte("IEND\xaeB`\x82")) {
		t.Error("PNG WriteBands closed the writer")
	}
	if n := jpgBuf.Len(); n > 2 && jpgBuf.Bytes()[n-2] == 0xFF && jpgBuf.Bytes()[n-1] == 0xD9 {
		t.Error("JPEG WriteBands closed the writer")
	}
	for name, w := range map[string]interface{ Close() error }{"png": pw, "jpeg": jw, "bmp": bw, "tiff": tw} {
		if err := w.Close(); err != nil {
			t.Fatalf("%s Close: %v", name, err)
		}
		if err := w.Close(); err != nil {
			t.Errorf("%s second Close: %v", name, err)
		}
	}
	for name, data := range map[string][]byte{"png": pngBuf.Bytes(), "jpeg": jpgBuf.Bytes(), "bmp": bmpBuf.buf, "tiff": tiffBuf.buf} {
		img, err := DecodeBytes(data)
		if err != nil || img.Width() != 16 || img.Height() != 12 {
			t.Errorf("%s decodes as %v, %v", name, img, err)
		}
	}
	// 0 bits per pixel: 32 for a format with alpha, 24 without.
	for f, want := range map[PixelFormat]int{NRGBA8: 32, RGB8: 24} {
		b := &bytesSeeker{}
		w, _ := NewBMPWriter(b, 2, 2, f, nil, Metadata{})
		if err := w.WriteBands(func(yield func(*Pixmap, error) bool) { yield(NewPixmap(image.Rect(0, 0, 2, 2), f), nil) }); err != nil {
			t.Fatal(err)
		}
		w.Close()
		if got := int(b.buf[28]); got != want {
			t.Errorf("%v: %d bits per pixel, want %d", f, got, want)
		}
	}
	// Closing early reports the same error each time.
	var b bytes.Buffer
	w, _ := NewBMPWriter(&b, 2, 2, RGB8, &BMPOptions{TopDown: true}, Metadata{})
	e1, e2 := w.Close(), w.Close()
	if !errors.Is(e1, ErrOperation) || e1 != e2 {
		t.Errorf("early Close: %v then %v", e1, e2)
	}
}

// errAfterCtx is a context that reports cancellation from its n-th Err call
// on, so a test can cancel in the middle of a kernel.
type errAfterCtx struct {
	context.Context
	done  chan struct{}
	left  atomic.Int64
	calls atomic.Int64
}

func newErrAfter(n int64) *errAfterCtx {
	c := &errAfterCtx{Context: context.Background(), done: make(chan struct{})}
	c.left.Store(n)
	return c
}
func (c *errAfterCtx) Done() <-chan struct{} { return c.done }
func (c *errAfterCtx) Err() error {
	c.calls.Add(1)
	if c.left.Add(-1) < 0 {
		return context.Canceled
	}
	return nil
}

// Long kernels look at the context between blocks of rows, so a call cancelled
// part-way stops early with the context's error, and a context that never
// cancels changes nothing about the result.
func TestKernelsStopBetweenRowBlocks(t *testing.T) {
	const w, h = 300, 3200
	src := NewPixmap(image.Rect(0, 0, w, h), NRGBA8)
	for i := range src.Pix8 {
		src.Pix8[i] = byte(i*131 + i>>9)
	}
	img := NewImage(src)
	over := NewPixmap(image.Rect(0, 0, w, h), NRGBA8)
	for i := range over.Pix8 {
		over.Pix8[i] = byte(i * 7)
	}
	ops := map[string]Op{
		"gaussian_blur": GaussianBlur(2, WithParallelism(1)),
		"box_blur":      BoxBlur(3, WithParallelism(1)),
		"sharpen":       Sharpen(1, 1, 0, WithParallelism(1)),
		"median":        Median(1, WithParallelism(1)),
		"composite":     Composite(NewImage(over), 0, 0, WithParallelism(1)),
		"levels":        Levels(0.1, 0.9, 1.1, 0, 1, WithParallelism(1)),
		"rotate":        Rotate(10, WithParallelism(1)),
		"sobel":         Sobel(1, WithParallelism(1)),
		"vignette":      Vignette(color.NRGBA{A: 255}, 0.5, 0.5, WithParallelism(1)),
	}
	for name, op := range ops {
		want, err := Apply(img, op)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ctx := newErrAfter(1 << 40)
		got, err := ApplyContext(ctx, img, op)
		if err != nil {
			t.Fatalf("%s with a live context: %v", name, err)
		}
		if !bytes.Equal(FromImage(got.Frames[0].Image).Pix8, FromImage(want.Frames[0].Image).Pix8) {
			t.Errorf("%s: a cancellable context changed the pixels", name)
		}
		full := ctx.calls.Load()
		if full < 8 {
			t.Errorf("%s: the context was looked at only %d times; the kernel does not check between row blocks", name, full)
		}
		cut := newErrAfter(4)
		if _, err := ApplyContext(cut, img, op); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: cancelled part-way gave %v", name, err)
		}
		if n := cut.calls.Load(); n > full*3/4 {
			t.Errorf("%s: %d context checks after the cancellation point, of %d in a full run", name, n, full)
		}
	}
	// Colour conversion.
	pm := NewPixmap(image.Rect(0, 0, w, h), RGB8)
	for i := range pm.Pix8 {
		pm.Pix8[i] = byte(i * 3)
	}
	cut := newErrAfter(2)
	if _, err := NewImage(pm).ConvertColorContext(cut, SRGB(), DisplayP3(), WithParallelism(1)); !errors.Is(err, context.Canceled) {
		t.Errorf("ConvertColorContext cancelled part-way: %v", err)
	}
	if r, err := NewImage(pm).ConvertColorContext(newErrAfter(1<<40), SRGB(), DisplayP3()); err != nil || r.Width() != w {
		t.Errorf("ConvertColorContext live: %v", err)
	}
}
