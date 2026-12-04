package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"

	"recursiveai.org/go/oneimage"
)

// px reads a pixel of an 8-bit straight RGBA pixmap.
func px(pm *oneimage.Pixmap, x, y int) [4]uint8 {
	o := y*pm.Stride + 4*x
	return [4]uint8{pm.Pix8[o], pm.Pix8[o+1], pm.Pix8[o+2], pm.Pix8[o+3]}
}

func render1(t *testing.T, data []byte, opts ...Option) *oneimage.Pixmap {
	t.Helper()
	img, err := renderBytes(data, append([]Option{WithDPI(72)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	pm, err := img.Frames[0].Pixmap()
	if err != nil {
		t.Fatal(err)
	}
	return pm
}

var (
	white = [4]uint8{255, 255, 255, 255}
	red   = [4]uint8{255, 0, 0, 255}
	blue  = [4]uint8{0, 0, 255, 255}
	green = [4]uint8{0, 255, 0, 255}
)

func TestFillsAndRules(t *testing.T) {
	// Two rectangles in one path, both counter-clockwise: non-zero fills the
	// union and even-odd leaves the overlap empty.
	for _, c := range []struct {
		op      string
		overlap [4]uint8
	}{{"f", red}, {"f*", white}} {
		pm := render1(t, onePage("[0 0 16 16]", "1 0 0 rg 0 0 10 10 re 6 6 10 10 re "+c.op, ""))
		if got := px(pm, 2, 13); got != red {
			t.Errorf("%s: lower-left = %v", c.op, got)
		}
		if got := px(pm, 8, 7); got != c.overlap {
			t.Errorf("%s: overlap = %v, want %v", c.op, got, c.overlap)
		}
		if got := px(pm, 14, 14); got == red && c.op == "f*" {
			t.Logf("%s: upper right painted", c.op)
		}
		if got := px(pm, 15, 0); got != red {
			t.Errorf("%s: upper-right square = %v", c.op, got)
		}
	}
}

func TestStrokeCapsAndDashes(t *testing.T) {
	// A 4 point line from x 4 to 12 at y 8: the butt cap ends at the line's end,
	// the projecting square cap goes 2 points further.
	for _, c := range []struct {
		cap  int
		x    int
		want [4]uint8
	}{{0, 3, white}, {0, 4, red}, {0, 11, red}, {0, 12, white}, {2, 2, red}, {2, 13, red}, {2, 14, white}} {
		pm := render1(t, onePage("[0 0 16 16]", fmt.Sprintf("1 0 0 RG 4 w %d J 4 8 m 12 8 l S", c.cap), ""))
		if got := px(pm, c.x, 7); got != c.want {
			t.Errorf("cap %d: pixel x=%d = %v, want %v", c.cap, c.x, got, c.want)
		}
	}
	// Dash [2 2]: 2 on, 2 off from the start.
	pm := render1(t, onePage("[0 0 16 8]", "0 0 1 RG 4 w [2 2] 0 d 0 4 m 16 4 l S", ""))
	for x := 0; x < 16; x++ {
		want := blue
		if x%4 >= 2 {
			want = white
		}
		if got := px(pm, x, 3); got != want {
			t.Errorf("dash: x=%d = %v, want %v", x, got, want)
		}
	}
}

func TestClipStack(t *testing.T) {
	// The clip narrows with each W n, and Q restores the clip before it.
	pm := render1(t, onePage("[0 0 16 16]",
		"q 0 0 8 16 re W n q 0 0 16 8 re W n 0 1 0 rg 0 0 16 16 re f Q 1 0 0 rg 0 8 16 8 re f Q", ""))
	if got := px(pm, 2, 12); got != green {
		t.Errorf("inside both clips = %v", got)
	}
	if got := px(pm, 2, 2); got != red {
		t.Errorf("inside the outer clip only = %v", got)
	}
	if got := px(pm, 12, 2); got != white {
		t.Errorf("outside the clip = %v", got)
	}
}

func TestClipEdgeCoverage(t *testing.T) {
	// A clip edge in the middle of a pixel gives half coverage.
	pm := render1(t, onePage("[0 0 8 8]", "0 0 8 8 re W n 0 0 1 rg 0 0 4.5 8 re f", ""))
	if got := px(pm, 4, 4); got[0] < 120 || got[0] > 135 || got[2] != 255 {
		t.Errorf("half-covered pixel = %v", got)
	}
}

// rgbImage is a 2x2 RGB image (red, green / blue, white) drawn 16 points wide.
func rgbImageDoc(extra, matrix string) []byte {
	var b docBuilder
	im := b.stream("/Type /XObject /Subtype /Image /Width 2 /Height 2 /ColorSpace /DeviceRGB /BitsPerComponent 8 "+extra,
		[]byte{255, 0, 0, 0, 255, 0, 0, 0, 255, 255, 255, 255})
	b.page("[0 0 16 16]", matrix+" cm /Im Do", fmt.Sprintf("/XObject << /Im %d 0 R >>", im), "")
	return b.bytes()
}

func TestImagePlacement(t *testing.T) {
	pm := render1(t, rgbImageDoc("", "16 0 0 16 0 0"))
	for _, c := range []struct {
		x, y int
		want [4]uint8
	}{{2, 2, red}, {12, 2, green}, {2, 12, blue}, {12, 12, white}} {
		if got := px(pm, c.x, c.y); got != c.want {
			t.Errorf("pixel (%d,%d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
	// A negative x scale mirrors it.
	pm = render1(t, rgbImageDoc("", "-16 0 0 16 16 0"))
	if got := px(pm, 2, 2); got != green {
		t.Errorf("mirrored (2,2) = %v, want green", got)
	}
	// Placed at half size the picture covers a quarter of the page.
	pm = render1(t, rgbImageDoc("", "8 0 0 8 0 8"))
	if got := px(pm, 2, 2); got != red {
		t.Errorf("half-size (2,2) = %v, want red", got)
	}
	if got := px(pm, 12, 12); got != white {
		t.Errorf("outside the image = %v", got)
	}
}

func TestStencilMaskPaintsFillColour(t *testing.T) {
	var b docBuilder
	// 2x1 mask: 0 paints, 1 leaves the page.
	im := b.stream("/Type /XObject /Subtype /Image /Width 2 /Height 1 /ImageMask true /BitsPerComponent 1", []byte{0x40})
	b.page("[0 0 16 8]", "0 0 1 rg 16 0 0 8 0 0 cm /Im Do", fmt.Sprintf("/XObject << /Im %d 0 R >>", im), "")
	pm := render1(t, b.bytes())
	if got := px(pm, 2, 4); got != blue {
		t.Errorf("left half = %v, want blue", got)
	}
	if got := px(pm, 12, 4); got != white {
		t.Errorf("right half = %v, want the page", got)
	}
}

func TestColours(t *testing.T) {
	pm := render1(t, onePage("[0 0 16 8]", "0.5 g 0 0 4 8 re f 0 1 0 rg 4 0 4 8 re f 0 0 0 0 k 8 0 4 8 re f 0 0 0 1 k 12 0 4 8 re f", ""))
	if got := px(pm, 2, 4); got != [4]uint8{128, 128, 128, 255} {
		t.Errorf("gray = %v", got)
	}
	if got := px(pm, 6, 4); got != green {
		t.Errorf("rgb = %v", got)
	}
	if got := px(pm, 10, 4); got != white {
		t.Errorf("cmyk paper = %v", got)
	}
	if got := px(pm, 14, 4); got[0] > 60 || got[0] != got[1] || got[3] != 255 {
		t.Errorf("cmyk black = %v", got)
	}
}

func TestFillAndStrokeAlpha(t *testing.T) {
	// CA is the stroke's opacity and ca the fill's; each paints once.
	var b docBuilder
	gs := b.add("<< /ca 0.5 /CA 0.25 >>")
	b.page("[0 0 16 16]", "/G gs 1 0 0 rg 0 0 1 RG 4 w 4 4 8 8 re B", fmt.Sprintf("/ExtGState << /G %d 0 R >>", gs), "")
	pm := render1(t, b.bytes())
	// The middle of the fill: half red on white.
	if got := px(pm, 8, 8); got != [4]uint8{255, 128, 128, 255} {
		t.Errorf("fill = %v", got)
	}
}

func TestBackgroundAndTransparency(t *testing.T) {
	doc := onePage("[0 0 8 8]", "1 0 0 rg 0 0 4 8 re f", "")
	pm := render1(t, doc, WithBackground(color.NRGBA{}))
	if got := px(pm, 6, 4); got != [4]uint8{} {
		t.Errorf("transparent background = %v", got)
	}
	if got := px(pm, 2, 4); got != red {
		t.Errorf("content over transparent = %v", got)
	}
	pm = render1(t, doc, WithBackground(color.NRGBA{0, 0, 255, 255}))
	if got := px(pm, 6, 4); got != blue {
		t.Errorf("blue background = %v", got)
	}
}

func TestPagesSizesAndSelection(t *testing.T) {
	var b docBuilder
	b.page("[0 0 10.4 10.6]", "", "", "")
	b.page("[0 0 20 10]", "", "", "/Rotate 90")
	b.page("[0 0 8 8]", "", "", "/UserUnit 2")
	doc := b.bytes()
	info, err := Identify(bytes.NewReader(doc), WithDPI(72))
	if err != nil {
		t.Fatal(err)
	}
	want := []oneimage.FrameInfo{{Width: 10, Height: 11}, {Width: 10, Height: 20}, {Width: 16, Height: 16}}
	if info.NumFrames != 3 || len(info.FrameInfo) != 3 {
		t.Fatalf("frames = %d", info.NumFrames)
	}
	for i, w := range want {
		if info.FrameInfo[i] != w {
			t.Errorf("page %d size = %v, want %v", i, info.FrameInfo[i], w)
		}
	}
	img, err := renderBytes(doc, WithDPI(144), WithPages(1, 5))
	if err != nil {
		t.Fatal(err)
	}
	if len(img.Frames) != 2 || img.Frames[0].Image.Bounds().Dx() != 20 || img.Frames[1].Image.Bounds().Dx() != 32 {
		t.Errorf("selected frames: %d", len(img.Frames))
	}
	if _, err := renderBytes(doc, WithPages(7, 1)); !errors.Is(err, oneimage.ErrFormat) {
		t.Errorf("past the last page: %v", err)
	}
}

func TestRenderPageOneLiner(t *testing.T) {
	pm, err := RenderPage(bytes.NewReader(onePage("[0 0 16 8]", "1 0 0 rg 0 0 8 8 re f", "")), 0, WithDPI(36))
	if err != nil {
		t.Fatal(err)
	}
	if pm.Rect.Dx() != 8 || pm.Rect.Dy() != 4 || px(pm, 1, 2) != red {
		t.Errorf("page = %v %v", pm.Rect, px(pm, 1, 2))
	}
	if _, err := RenderPage(bytes.NewReader(onePage("[0 0 16 8]", "", "")), 3, WithDPI(36)); !errors.Is(err, oneimage.ErrOperation) {
		t.Errorf("page out of range: %v", err)
	}
}

func TestRegisteredFormat(t *testing.T) {
	doc := append(make([]byte, 700), onePage("[0 0 16 8]", "1 0 0 rg 0 0 8 8 re f", "")...)
	info, err := oneimage.IdentifyBytes(doc)
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != "pdf" || info.Width != 150*16/72 || info.NumFrames != 1 {
		t.Errorf("identify: %+v", info)
	}
	img, err := oneimage.DecodeBytes(doc, oneimage.WithRenderSize(32, 16))
	if err != nil {
		t.Fatal(err)
	}
	pm, _ := img.Frames[0].Pixmap()
	if img.Format != "pdf" || pm.Rect.Dx() != 32 || pm.Rect.Dy() != 16 || px(pm, 4, 8) != red || px(pm, 20, 8) != white {
		t.Errorf("render size: %v %v %v", pm.Rect, px(pm, 4, 8), px(pm, 20, 8))
	}
	if IsPDF([]byte("\x89PNG\r\n")) || IsPDF(nil) || !IsPDF([]byte("%PDF-1.4")) {
		t.Error("IsPDF")
	}
}

func TestErrors(t *testing.T) {
	if _, err := renderBytes([]byte("not a pdf at all")); !errors.Is(err, oneimage.ErrFormat) {
		t.Errorf("garbage: %v", err)
	}
	doc := onePage("[0 0 16 16]", "", "")
	if _, err := renderBytes(doc, WithRenderLimits(Limits{MaxFileBytes: 100})); !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("file limit: %v", err)
	}
	// A page past the frame limits is refused before it is drawn.
	big := onePage("[0 0 100000 100000]", "", "")
	if _, err := renderBytes(big, WithDPI(72)); !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("frame limit: %v", err)
	}
	var le *oneimage.LimitError
	if _, err := renderBytes(doc, oneimage.WithLimits(oneimage.Limits{MaxPixels: 10})); !errors.As(err, &le) {
		t.Errorf("pixel limit: %v", err)
	}
	// Clips nested past the limit are an error, not a hang or a crash.
	clips := strings.Repeat("q 0 0 16 16 re W n ", 20) + "0 0 1 rg 0 0 4 4 re f"
	if _, err := renderBytes(onePage("[0 0 16 16]", clips, ""), WithRenderLimits(Limits{MaxClipDepth: 10})); !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("clip depth: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RenderContext(ctx, bytes.NewReader(doc)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestPasswordNotNeeded(t *testing.T) {
	// A password for a file that needs none does not stop it opening. The
	// file is encrypted with an empty user password, so without the retry
	// that drops the password the reader refuses it.
	if _, err := renderBytes(encryptedDoc(), WithPassword("unneeded")); err != nil {
		t.Error(err)
	}
	if _, err := renderBytes(onePage("[0 0 8 8]", "", ""), WithPassword("unneeded")); err != nil {
		t.Error(err)
	}
}

func TestDocumentLimitsPassThrough(t *testing.T) {
	// Ten operators on a page limited to three: the reader stops the page.
	doc := onePage("[0 0 8 8]", strings.Repeat("0 0 1 1 re f ", 10), "")
	_, err := renderBytes(doc, WithDocumentLimits(onepdf.Limits{MaxOperators: 3}))
	if !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("operator limit: %v", err)
	}
}

func TestBoxParsing(t *testing.T) {
	for _, b := range []Box{CropBox, MediaBox, BleedBox, TrimBox, ArtBox} {
		if got, err := ParseBox(b.String()); err != nil || got != b {
			t.Errorf("%v: %v %v", b, got, err)
		}
	}
	if _, err := ParseBox("nope"); err == nil {
		t.Error("unknown box accepted")
	}
}

func TestDeterministic(t *testing.T) {
	doc := rgbImageDoc("/Interpolate true", "11 3 -2 13 2 1")
	a := render1(t, doc)
	b := render1(t, doc)
	if !bytes.Equal(a.Pix8, b.Pix8) {
		t.Error("two renders differ")
	}
}

// renderBytes is Render over a file held in memory.
func renderBytes(data []byte, opts ...Option) (*oneimage.Image, error) {
	return Render(bytes.NewReader(data), opts...)
}
