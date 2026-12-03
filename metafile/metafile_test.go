package metafile

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"testing"

	"recursiveai.org/go/oneimage"
)

func countFills(doc *Document) (fills int) {
	for _, c := range doc.Commands() {
		if _, ok := c.(FillPath); ok {
			fills++
		}
	}
	return fills
}

// [MS-WMF] 2.3.6.25: an embedded EMF is split over consecutive escape
// records, each with its own piece; the pieces concatenate to the whole file.
func TestEmbeddedEMFReassembly(t *testing.T) {
	emf := testEMF(40, 30)
	for _, chunk := range []int{16, 100, 8192, len(emf)} {
		wmf := testWMFEmbedding(emf, chunk)
		doc, err := Parse(wmf)
		if err != nil {
			t.Fatalf("chunk %d: %v", chunk, err)
		}
		if doc.Info().Kind != KindWMF {
			t.Errorf("chunk %d: kind %v, want the WMF it came in", chunk, doc.Info().Kind)
		}
		// The WMF carries no drawing records of its own, so a fill can only
		// come from the embedded EMF.
		if countFills(doc) == 0 {
			t.Errorf("chunk %d: the embedded EMF was not played", chunk)
		}
		if len(doc.Diagnostics()) != 0 {
			t.Errorf("chunk %d: unexpected diagnostics %v", chunk, doc.Diagnostics())
		}
	}
}

func TestEmbeddedEMFNotPreferred(t *testing.T) {
	wmf := testWMFEmbedding(testEMF(40, 30), 64)
	doc, err := Parse(wmf, WithEmbeddedEMF(false))
	if err != nil {
		t.Fatal(err)
	}
	if countFills(doc) != 0 {
		t.Error("the embedded EMF was played although it was not asked for")
	}
}

func TestEmbeddedEMFLimitFallsBack(t *testing.T) {
	l := DefaultLimits()
	l.MaxEmbeddedEMFBytes = 10
	doc, err := Parse(testWMFEmbedding(testEMF(40, 30), 64), WithLimits(l))
	if err != nil {
		t.Fatal(err)
	}
	if countFills(doc) != 0 || len(doc.Diagnostics()) == 0 {
		t.Errorf("an over-limit embedded EMF must be left out with a diagnostic, got %d fills, %d diagnostics", countFills(doc), len(doc.Diagnostics()))
	}
}

func TestEmbeddedEMFIncompleteFallsBack(t *testing.T) {
	wmf := testWMFEmbedding(testEMF(40, 30), 64)
	// Drop the last chunk record: the pieces no longer add up to the size.
	cut := bytes.LastIndex(wmf, []byte{0x26, 0x06, 0x0f, 0x00})
	wmf = append(wmf[:cut-4:cut-4], 3, 0, 0, 0, 0, 0)
	doc, err := Parse(wmf)
	if err != nil {
		t.Fatal(err)
	}
	if countFills(doc) != 0 || len(doc.Diagnostics()) == 0 {
		t.Errorf("an incomplete embedded EMF must be left out with a diagnostic")
	}
}

// [MS-WMF] 2.3.6.1: RemainingBytes of a chunk must equal the EMF bytes still to
// come; when it does not, the sequence is not trusted and the WMF records play.
func TestEmbeddedEMFRemainingMismatchFallsBack(t *testing.T) {
	wmf := testWMFEmbedding(testEMF(40, 30), 64)
	// Placeable header (22) and WMF header (18), then RemainingBytes at 36 of the first record.
	binary.LittleEndian.PutUint32(wmf[22+18+36:], 1)
	doc, err := Parse(wmf)
	if err != nil {
		t.Fatal(err)
	}
	if countFills(doc) != 0 || len(doc.Diagnostics()) == 0 {
		t.Errorf("inconsistent RemainingBytes must leave the embedded EMF out with a diagnostic, got %d fills, %d diagnostics", countFills(doc), len(doc.Diagnostics()))
	}
}

func TestRenderEMF(t *testing.T) {
	doc, err := Parse(testEMF(40, 30))
	if err != nil {
		t.Fatal(err)
	}
	pm, err := doc.Render(WithRenderSize(20, 15), WithAntialiasing(false))
	if err != nil {
		t.Fatal(err)
	}
	if pm.Rect.Dx() != 20 || pm.Rect.Dy() != 15 {
		t.Fatalf("size %v", pm.Rect)
	}
	if got := pm.At(10, 7); got != (color.NRGBA{255, 0, 0, 255}) {
		t.Errorf("centre pixel %v, want opaque red", got)
	}
}

func TestRenderSizeLimit(t *testing.T) {
	doc, _ := Parse(testEMF(40, 30))
	_, err := doc.Render(WithRenderSize(1<<20, 1<<20))
	var le *oneimage.LimitError
	if !errors.As(err, &le) {
		t.Fatalf("got %v, want a limit error", err)
	}
}

// Without a face, text draws nothing; the opaque rectangle of an ETO_OPAQUE
// string is a fill of its own and still paints ([MS-EMF] 2.3.5.8).
func TestTextWithoutFaceKeepsOpaqueRectangle(t *testing.T) {
	r := &renderer{pm: oneimage.NewPixmap(image.Rect(0, 0, 20, 20), oneimage.NRGBA8), cfg: &renderConfig{}, fonts: newFontResolver(fontSettings{})}
	r.base = Matrix{1, 0, 0, 1, 0, 0}
	r.cur = r.base
	bg := color.NRGBA{0, 255, 0, 255}
	r.drawText(DrawText{Text: "A", Origin: pt(2, 10), Font: FontSpec{FaceName: "Nothing", Height: -10}, Background: &bg, OpaqueColor: bg})
	if r.pm.At(5, 7).(color.NRGBA).A != 0 {
		t.Error("a background cell was painted without a face")
	}
	box := Rect{4, 4, 12, 12}
	r.drawText(DrawText{Text: "A", Origin: pt(2, 10), Font: FontSpec{FaceName: "Nothing", Height: -10}, OpaqueRectangle: &box, OpaqueColor: color.NRGBA{255, 0, 0, 255}})
	if got := r.pm.At(8, 8); got != (color.NRGBA{255, 0, 0, 255}) {
		t.Errorf("opaque rectangle pixel %v, want red", got)
	}
	if r.pm.At(2, 2).(color.NRGBA).A != 0 {
		t.Error("painted outside the opaque rectangle")
	}
}

// GDI+ hatch styles: the pixels follow what GDI+ draws.
func TestStyleHatchCoverage(t *testing.T) {
	// Percent50 is a one-pixel checker on the device grid.
	c := styleHatchCoverage(12)
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			want := uint8(0)
			if (x+y)%2 == 0 {
				want = 255
			}
			if c[y][x] != want {
				t.Fatalf("percent50 (%d,%d) = %d", x, y, c[y][x])
			}
		}
	}
	// LargeCheckerBoard has 4 pixel squares starting with the foreground.
	c = styleHatchCoverage(50)
	if c[0][0] != 255 || c[0][4] != 0 || c[4][0] != 0 || c[4][4] != 255 {
		t.Errorf("large checker board corners %d %d %d %d", c[0][0], c[0][4], c[4][0], c[4][4])
	}
	// DiagonalCross: both diagonals are smoothed, the centre strongest.
	c = styleHatchCoverage(5)
	if c[0][0] < 200 || c[0][7] < 200 || c[0][1] == 0 || c[0][3] != 0 {
		t.Errorf("diagonal cross row 0: %v", c[0])
	}
	img := styleHatchImage(12, color.NRGBA{255, 0, 0, 255}, color.NRGBA{255, 255, 0, 255})
	if got := img.NRGBAAt(0, 0); got != (color.NRGBA{255, 0, 0, 255}) {
		t.Errorf("tile pixel %v", got)
	}
	if got := img.NRGBAAt(1, 0); got != (color.NRGBA{255, 255, 0, 255}) {
		t.Errorf("tile pixel %v", got)
	}
}

func TestPathBuilderLimit(t *testing.T) {
	b := newOutlineBuilder(3)
	b.MoveTo(pt(0, 0)).LineTo(pt(1, 0)).LineTo(pt(1, 1)).LineTo(pt(0, 1))
	if _, err := b.Build(); err == nil {
		t.Fatal("a fourth point must exceed the bound")
	}
	var le *oneimage.LimitError
	if !errors.As(b.Err(), &le) {
		t.Fatalf("got %v", b.Err())
	}
}

func TestFileBytesLimit(t *testing.T) {
	l := DefaultLimits()
	l.MaxFileBytes = 50
	_, err := Parse(testEMF(10, 10), WithLimits(l))
	var le *oneimage.LimitError
	if !errors.As(err, &le) {
		t.Fatalf("got %v, want a limit error", err)
	}
}

func TestRegisteredFormats(t *testing.T) {
	data := testEMF(16, 8)
	// The frame is 1.6 by 0.8 mm on a 1024 pixel, 320 mm wide device: 5 by 3 pixels.
	img, err := oneimage.DecodeBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if img.Format != "emf" || img.Width() != 5 || img.Height() != 3 {
		t.Errorf("got %s %dx%d", img.Format, img.Width(), img.Height())
	}
	img, err = oneimage.DecodeBytes(testWMFEmbedding(data, 64))
	if err != nil || img.Format != "wmf" {
		t.Errorf("wmf: %v %v", img, err)
	}
}

// A coordinate far outside the picture must not reach the drawing engine's
// exact geometry, where resolving a stroke across 2e9 pixels took seconds
// (testdata/fuzz/FuzzWMF holds the file that found it).
func TestFarOffShapesDrawNothing(t *testing.T) {
	r := &renderer{pm: oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8), cfg: &renderConfig{}}
	r.cur = Matrix{1, 0, 0, 1, 0, 0}
	near := newOutlineBuilder(0).MoveTo(pt(0, 0)).LineTo(pt(100, 0))
	far := newOutlineBuilder(0).MoveTo(pt(0, 0)).LineTo(pt(2e9, 48))
	pn, _ := near.Build()
	pf, _ := far.Build()
	if r.farOff(pn, 1) {
		t.Error("a path near the picture was skipped")
	}
	if !r.farOff(pf, 1) {
		t.Error("a path 2e9 pixels away was drawn")
	}
	if !r.farOff(pn, 1e9) {
		t.Error("a pen a billion pixels wide was used")
	}
}
