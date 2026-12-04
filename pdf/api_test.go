package pdf

import (
	"bytes"
	"context"
	"encoding"
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"

	"recursiveai.org/go/oneimage"
)

// cropOf returns rect of pm as its own pixel slice, row by row.
func cropOf(pm *oneimage.Pixmap, r image.Rectangle) []byte {
	var out []byte
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := pm.Pix8[y*pm.Stride:]
		out = append(out, row[4*r.Min.X:4*r.Max.X]...)
	}
	return out
}

// diffSamples counts the samples of a and b that differ and the largest difference.
func diffSamples(a, b []byte) (n, worst int) {
	for i := range a {
		if a[i] != b[i] {
			n++
			worst = max(worst, int(a[i])-int(b[i]), int(b[i])-int(a[i]))
		}
	}
	return n, worst
}

// The pixels of a region equal that part of the whole render, for pages with
// shapes, transparency, text and images, at the natural size and stretched.
func TestRegionEqualsCropOfWholeRender(t *testing.T) {
	pages := map[string][]byte{
		"shapes":  batchPage(),
		"text":    onePage("[0 0 120 60]", "BT /F1 18 Tf 5 20 Td (Region) Tj ET 0 0 1 rg 10 5 80 6 re f", "/Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >>"),
		"image":   rgbImageDoc("/Interpolate true", "11 3 -2 13 2 1"),
		"clipped": onePage("[0 0 64 64]", "q 0.5 0.5 40 40 re W n 1 0 0 rg 0 0 64 64 re f Q 0 0 1 rg 30 30 30 30 re f", ""),
	}
	for name, data := range pages {
		for i, opts := range [][]Option{{WithDPI(72)}, {WithDPI(101)}, {WithRenderSize(97, 0)}} {
			d, err := Open(data, opts...)
			if err != nil {
				t.Fatal(err)
			}
			whole, err := d.RenderPage(0)
			if err != nil {
				t.Fatal(err)
			}
			b := whole.Rect
			for _, r := range []image.Rectangle{
				image.Rect(0, 0, 1, 1),
				image.Rect(b.Dx()-3, b.Dy()-2, b.Dx(), b.Dy()),
				image.Rect(7, 5, 7+b.Dx()/3, 5+b.Dy()/2),
				image.Rect(b.Dx()/2, 0, b.Dx(), b.Dy()),
				b,
			} {
				reg, err := d.RenderRegion(0, r)
				if err != nil {
					t.Fatalf("%s %v: %v", name, r, err)
				}
				if reg.Rect != image.Rect(0, 0, r.Dx(), r.Dy()) {
					t.Fatalf("%s %v: region bounds %v", name, r, reg.Rect)
				}
				want, got := cropOf(whole, r), cropOf(reg, reg.Rect)
				bad, worst := diffSamples(want, got)
				// Moving the page by whole pixels reorders the last bits of the
				// arithmetic, so a coverage that is exactly on a rounding tie (the
				// shapes page is full of them) may land a level apart: at most one
				// level, in a tiny share of the samples. Every other page is equal.
				tol := 0
				if name == "shapes" {
					tol = 1
				}
				if worst > tol || bad*500 > len(want) {
					t.Errorf("%s %v at %d: region differs from the crop in %d of %d samples (worst %d)", name, r, i, bad, len(want), worst)
				}
			}
			d.Close()
		}
	}
}

// A region outside the page, or empty, is an invalid request; a tile of a page
// that is too big to draw whole still draws, since only the tile is held.
func TestRegionBounds(t *testing.T) {
	d, err := Open(onePage("[0 0 16 8]", "1 0 0 rg 0 0 8 8 re f", ""), WithDPI(72))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, r := range []image.Rectangle{{}, image.Rect(0, 0, 17, 8), image.Rect(-1, 0, 4, 4), image.Rect(3, 3, 3, 9)} {
		if _, err := d.RenderRegion(0, r); !errors.Is(err, oneimage.ErrOperation) {
			t.Errorf("region %v: err = %v, want ErrOperation", r, err)
		}
	}
	big, err := Open(onePage("[0 0 20000 20000]", "1 0 0 rg 19990 19990 10 10 re f", ""), WithDPI(72), oneimage.WithLimits(oneimage.Limits{MaxPixels: 1 << 20}))
	if err != nil {
		t.Fatal(err)
	}
	defer big.Close()
	if _, err := big.RenderPage(0); !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("the whole page: err = %v, want ErrLimit", err)
	}
	// The page is flipped: the square is at the top right of the raster.
	tile, err := big.RenderRegion(0, image.Rect(19990, 0, 20000, 10))
	if err != nil {
		t.Fatal(err)
	}
	if got := tile.Pix8[0:4]; !bytes.Equal(got, []byte{255, 0, 0, 255}) {
		t.Errorf("tile pixel = %v, want red", got)
	}
}

// A decode that asks for a region reaches the decoder's own region path
// (CapRegion), and its frames are those regions.
func TestDecodeRegionThroughTheRegistry(t *testing.T) {
	data := batchPage()
	whole, err := oneimage.DecodeBytes(data, oneimage.WithFormat("pdf"), oneimage.WithRenderSize(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	r := image.Rect(10, 20, 90, 70)
	reg, err := oneimage.DecodeBytes(data, oneimage.WithRegion(r))
	if err != nil {
		t.Fatal(err)
	}
	wp, _ := whole.Frames[0].Pixmap()
	rp, _ := reg.Frames[0].Pixmap()
	if bad, worst := diffSamples(cropOf(wp, r), cropOf(rp, rp.Rect)); worst > 1 || bad > 100 {
		t.Errorf("the decoded region differs from the crop of the decoded page in %d samples (worst %d)", bad, worst)
	}
	if rp.Rect.Dx() != r.Dx() || rp.Rect.Dy() != r.Dy() {
		t.Errorf("region frame is %v", rp.Rect)
	}
}

// The options of this package pass through the root's calls, and the common
// options work in this package: one value, one meaning.
func TestOptionsAreSharedWithTheRoot(t *testing.T) {
	data := onePage("[0 0 16 8]", "1 0 0 rg 0 0 8 8 re f", "")
	img, err := oneimage.DecodeBytes(data, WithDPI(36))
	if err != nil {
		t.Fatal(err)
	}
	if img.Width() != 8 || img.Height() != 4 {
		t.Errorf("Decode with pdf.WithDPI(36) gave %dx%d, want 8x4", img.Width(), img.Height())
	}
	// A root limit applies to the pages produced.
	if _, err := renderBytes(data, WithDPI(72), oneimage.WithLimits(oneimage.Limits{MaxPixels: 10})); !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("oneimage.WithLimits: err = %v, want ErrLimit", err)
	}
	var _ oneimage.DecodeOption = WithDPI(1)
	var _ Option = oneimage.WithParallelism(2)
}

// The call parallelism bounds the painting goroutines and the pages drawn at
// once, and changes no pixel.
func TestParallelismWiredAndDeterministic(t *testing.T) {
	var b docBuilder
	for i := 0; i < 6; i++ {
		content, res := batchContent()
		b.page("[0 0 200 200]", content, res, "")
	}
	data := b.bytes()
	var ref *oneimage.Image
	for _, n := range []int{1, 2, 5, 16} {
		d, err := Open(data, WithDPI(72), oneimage.WithParallelism(n))
		if err != nil {
			t.Fatal(err)
		}
		if d.cfg.parallel != n {
			t.Fatalf("parallelism %d resolved to %d", n, d.cfg.parallel)
		}
		img, err := d.Render()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(img.Frames) != 6 {
			t.Fatalf("%d frames", len(img.Frames))
		}
		if ref == nil {
			ref = img
			continue
		}
		for i := range img.Frames {
			a, _ := ref.Frames[i].Pixmap()
			c, _ := img.Frames[i].Pixmap()
			if !bytes.Equal(a.Pix8, c.Pix8) {
				t.Errorf("parallelism %d draws page %d differently", n, i)
			}
		}
	}
	// The painting goroutines of one page follow the setting.
	dev := newPageDevice(&config{parallel: 3}, nil, nil)
	if dev.workerCount() != 3 {
		t.Errorf("workerCount = %d, want 3", dev.workerCount())
	}
	dev.cfg.parallel = 100
	if dev.workerCount() != batchMaxWorkers {
		t.Errorf("workerCount = %d, want the cap %d", dev.workerCount(), batchMaxWorkers)
	}
}

// Render reports the first failing page in page order, the same for every
// parallelism.
func TestRenderErrorIsFirstPageInOrder(t *testing.T) {
	var b docBuilder
	b.page("[0 0 8 8]", "1 0 0 rg 0 0 4 4 re f", "", "")
	b.page("[0 0 80000 8]", "0 0 1 rg 0 0 4 4 re f", "", "")
	b.page("[0 0 8 8]", "0 1 0 rg 0 0 4 4 re f", "", "")
	for _, n := range []int{1, 4} {
		_, err := renderBytes(b.bytes(), WithDPI(72), oneimage.WithParallelism(n))
		var le *oneimage.LimitError
		if !errors.As(err, &le) {
			t.Fatalf("parallelism %d: err = %v, want a limit error", n, err)
		}
	}
}

// A closed document refuses further calls with an invalid-request error.
func TestUseAfterClose(t *testing.T) {
	d, err := Open(onePage("[0 0 8 8]", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	calls := map[string]func() error{
		"PageSize":     func() error { _, _, err := d.PageSize(0); return err },
		"RenderPage":   func() error { _, err := d.RenderPage(0); return err },
		"RenderRegion": func() error { _, err := d.RenderRegion(0, image.Rect(0, 0, 1, 1)); return err },
		"Render":       func() error { _, err := d.Render(); return err },
	}
	for name, f := range calls {
		if err := f(); !errors.Is(err, oneimage.ErrOperation) {
			t.Errorf("%s after Close: err = %v, want ErrOperation", name, err)
		}
	}
	for _, err := range d.Frames() {
		if !errors.Is(err, oneimage.ErrOperation) {
			t.Errorf("Frames after Close: err = %v", err)
		}
	}
	if d.NumPages() != 0 || d.NumFrames() != 0 {
		t.Error("a closed document has pages")
	}
}

// A page index outside the file is an invalid request from every method.
func TestPageIndexOutOfRange(t *testing.T) {
	d, err := Open(onePage("[0 0 8 8]", "", ""), WithPages(0, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, i := range []int{-1, 1, 99} {
		if _, _, err := d.PageSize(i); !errors.Is(err, oneimage.ErrOperation) {
			t.Errorf("PageSize(%d): %v", i, err)
		}
		if _, err := d.RenderPage(i); !errors.Is(err, oneimage.ErrOperation) {
			t.Errorf("RenderPage(%d): %v", i, err)
		}
	}
	if n := d.NumFrames(); n != 1 {
		t.Errorf("NumFrames = %d", n)
	}
}

// A document read through an io.ReaderAt gives the pixels of one read from a
// slice, and the file limit is checked against the size alone.
func TestOpenReaderAt(t *testing.T) {
	data := batchPage()
	d, err := OpenReaderAt(bytes.NewReader(data), int64(len(data)), WithDPI(72))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	got, err := d.RenderPage(0)
	if err != nil {
		t.Fatal(err)
	}
	want := render1(t, data)
	if !bytes.Equal(got.Pix8, want.Pix8) {
		t.Error("OpenReaderAt draws a different page")
	}
	if _, err := OpenReaderAt(bytes.NewReader(data), int64(len(data)), WithRenderLimits(Limits{MaxFileBytes: 10})); !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("size over the limit: %v", err)
	}
	if _, err := OpenReaderAt(nil, 5); !errors.Is(err, oneimage.ErrOperation) {
		t.Errorf("nil reader: %v", err)
	}
}

// OpenContext and the other context forms refuse a done context.
func TestOpenContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data := onePage("[0 0 8 8]", "", "")
	if _, err := OpenContext(ctx, data); !errors.Is(err, context.Canceled) {
		t.Errorf("OpenContext: %v", err)
	}
	if _, err := OpenReaderContext(ctx, bytes.NewReader(data)); !errors.Is(err, context.Canceled) {
		t.Errorf("OpenReaderContext: %v", err)
	}
	if _, err := IdentifyContext(ctx, bytes.NewReader(data)); !errors.Is(err, context.Canceled) {
		t.Errorf("IdentifyContext: %v", err)
	}
	if _, err := RenderPageContext(ctx, bytes.NewReader(data), 0); !errors.Is(err, context.Canceled) {
		t.Errorf("RenderPageContext: %v", err)
	}
}

// The reader's limit and unsupported errors keep the cause in the chain, with
// a fixed name for the limit; a password error also matches the format
// category.
func TestMappedErrorsKeepTheCause(t *testing.T) {
	cause := errors.Join(onepdf.ErrLimit, errors.New("too many things"))
	err := mapErr(cause)
	var le *oneimage.LimitError
	if !errors.As(err, &le) || le.Limit != "document limit" || !errors.Is(err, onepdf.ErrLimit) || !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("limit: %v (%+v)", err, le)
	}
	if !strings.Contains(err.Error(), "too many things") || strings.Contains(err.Error(), "limit of 0") {
		t.Errorf("limit message %q", err)
	}
	err = mapErr(errors.Join(onepdf.ErrUnsupported, errors.New("a thing")))
	var ue *oneimage.UnsupportedError
	if !errors.As(err, &ue) || !errors.Is(err, onepdf.ErrUnsupported) || !errors.Is(err, oneimage.ErrUnsupported) || !strings.Contains(err.Error(), "a thing") {
		t.Errorf("unsupported: %v", err)
	}
	err = mapErr(onepdf.ErrPassword)
	if !errors.Is(err, ErrPassword) || !errors.Is(err, oneimage.ErrFormat) {
		t.Errorf("password: %v", err)
	}
}

// Box and Annotations are text-marshalling enumerations; unknown values print
// as Name(n) and fail to marshal.
func TestEnumText(t *testing.T) {
	var _ encoding.TextMarshaler = Box(0)
	var _ encoding.TextUnmarshaler = new(Annotations)
	for b := CropBox; b <= ArtBox; b++ {
		text, err := b.MarshalText()
		if err != nil {
			t.Fatal(err)
		}
		var back Box
		if err := back.UnmarshalText([]byte(strings.ToUpper(string(text)))); err != nil || back != b {
			t.Errorf("%v: round trip gave %v, %v", b, back, err)
		}
	}
	for a := AnnotationsView; a <= AnnotationsNone; a++ {
		text, _ := a.MarshalText()
		var back Annotations
		if err := back.UnmarshalText(text); err != nil || back != a {
			t.Errorf("%v: round trip gave %v, %v", a, back, err)
		}
	}
	if s := Box(9).String(); s != "Box(9)" {
		t.Errorf("Box(9).String() = %q", s)
	}
	if _, err := Box(9).MarshalText(); !errors.Is(err, oneimage.ErrOperation) {
		t.Errorf("Box(9).MarshalText: %v", err)
	}
	if _, err := Annotations(7).MarshalText(); !errors.Is(err, oneimage.ErrOperation) {
		t.Errorf("Annotations(7).MarshalText: %v", err)
	}
	if _, err := ParseBox("nope"); !errors.Is(err, oneimage.ErrOperation) || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("ParseBox error %v", err)
	}
	if _, err := ParseAnnotations("nope"); !errors.Is(err, oneimage.ErrOperation) || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("ParseAnnotations error %v", err)
	}
}

// Any colour works as a background, converted once to straight alpha.
func TestBackgroundTakesAnyColour(t *testing.T) {
	data := onePage("[0 0 4 4]", "", "")
	// color.RGBA is premultiplied: (64, 32, 0) at alpha 128 is straight (127.5, 63.75, 0).
	pm := render1(t, data, WithBackground(color.RGBA{R: 64, G: 32, B: 0, A: 128}))
	if got := pm.Pix8[0:4]; got[3] != 128 || got[0] != 127 && got[0] != 128 {
		t.Errorf("pixel = %v, want straight (128, 64, 0, 128)", got)
	}
}
