package svg

import (
	"bytes"
	"context"
	"errors"
	"image"
	stdcolor "image/color"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/text"
)

const apiDoc = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="20" height="20" fill="#00f"/></svg>`

func TestRenderOneZeroSideFollowsAspect(t *testing.T) {
	d, err := Parse([]byte(apiDoc))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ w, h, ew, eh int }{{100, 0, 100, 50}, {0, 10, 20, 10}, {0, 0, 40, 20}, {7, 0, 7, 4}} {
		pm, err := d.Render(c.w, c.h)
		if err != nil {
			t.Fatalf("%dx%d: %v", c.w, c.h, err)
		}
		if b := pm.Bounds(); b.Dx() != c.ew || b.Dy() != c.eh {
			t.Errorf("Render(%d,%d) = %v, want %dx%d", c.w, c.h, b, c.ew, c.eh)
		}
	}
	if _, err := d.Render(-1, 10); !errors.Is(err, oneimage.ErrOperation) {
		t.Errorf("negative side: %v, want ErrOperation (one rule for every renderer)", err)
	}
	// The region render sizes the same way.
	pm, err := d.RenderRegion(100, 0, image.Rect(0, 0, 100, 50))
	if err != nil || pm.Bounds().Dy() != 50 {
		t.Errorf("RenderRegion: %v", err)
	}
	pm, err = RenderContext(context.Background(), []byte(apiDoc), 0, 40)
	if err != nil || pm.Bounds().Dx() != 80 {
		t.Errorf("RenderContext: %v", err)
	}
}

func TestRead(t *testing.T) {
	d, err := Read(strings.NewReader(apiDoc))
	if err != nil {
		t.Fatal(err)
	}
	if w, h := d.PixelSize(); w != 40 || h != 20 {
		t.Fatalf("size %dx%d", w, h)
	}
	_, err = Read(strings.NewReader(apiDoc), WithLimits(Limits{MaxDocumentBytes: 20}))
	if !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("over the bound: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadContext(ctx, strings.NewReader(apiDoc)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestErrorsWrapOnce(t *testing.T) {
	_, err := Parse([]byte(`<html/>`))
	if !errors.Is(err, ErrNotSVG) || !errors.Is(err, oneimage.ErrFormat) {
		t.Fatalf("%v", err)
	}
	if n := strings.Count(err.Error(), "svg:"); n != 1 {
		t.Fatalf("the message names svg %d times: %q", n, err)
	}
}

func TestIdentifyReturnsInfo(t *testing.T) {
	info, err := Identify([]byte(apiDoc))
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != "svg" || info.Width != 40 || info.Height != 20 || !info.HasAlpha {
		t.Fatalf("%+v", info)
	}
}

func TestLimitsZeroDefaultNegativeOff(t *testing.T) {
	def := DefaultLimits()
	if got := (Limits{}).resolved(); got != def {
		t.Fatalf("zero is not the default: %+v", got)
	}
	// A negative bound is off: a document one element over a tiny bound loads.
	doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"><g><g><rect width="1" height="1"/></g></g></svg>`)
	if _, err := Parse(doc, WithLimits(Limits{MaxElements: 2})); !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("a bound of 2 elements: %v", err)
	}
	if _, err := Parse(doc, WithLimits(Limits{MaxElements: -1})); err != nil {
		t.Fatalf("a bound switched off: %v", err)
	}
	u := UnrestrictedLimits().resolved()
	for i, f := range u.fields() {
		if *f <= 0 || *f < *def.fields()[i] {
			t.Fatalf("field %d is %d after Unrestricted", i, *f)
		}
	}
}

func TestWithBackground(t *testing.T) {
	d, err := Parse([]byte(apiDoc), WithBackground(stdcolor.NRGBA{R: 255, A: 255}))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := d.Render(40, 20)
	if got := a.Pix8[4*39 : 4*39+4]; !bytes.Equal(got, []byte{255, 0, 0, 255}) {
		t.Fatalf("parse-time background: %v", got)
	}
	b, _ := d.Render(40, 20, WithBackground(stdcolor.NRGBA{G: 255, A: 255}))
	if got := b.Pix8[4*39 : 4*39+4]; !bytes.Equal(got, []byte{0, 255, 0, 255}) {
		t.Fatalf("per-call background: %v", got)
	}
	if got := b.Pix8[0:4]; !bytes.Equal(got, []byte{0, 0, 255, 255}) {
		t.Fatalf("drawn pixel: %v", got)
	}
	// Half-transparent background under half-transparent paint stays straight.
	h, _ := Render([]byte(apiDoc), 40, 20, WithBackground(stdcolor.NRGBA{R: 255, A: 128}))
	if h.Pix8[4*39+3] != 128 {
		t.Fatalf("alpha %d", h.Pix8[4*39+3])
	}
}

// The document copies the families of a collection when it is parsed, so
// changing the collection afterwards neither races nor changes the render.
func TestWithFontsSnapshotsCollection(t *testing.T) {
	coll := text.NewFontCollection()
	if _, err := coll.Add(textFontBytes(t, "own/KitBox-Regular.ttf")); err != nil {
		t.Fatal(err)
	}
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20" font-family="KitBox" font-size="14"><text x="2" y="16">A</text></svg>`
	d, err := Parse([]byte(doc), WithFonts(coll))
	if err != nil {
		t.Fatal(err)
	}
	// Adding a second face after Parse must not reach the document.
	if _, err := coll.Add(textFontBytes(t, "own/KitColorV0-Regular.ttf")); err != nil {
		t.Fatal(err)
	}
	fs := d.cfg.fontSet()
	if len(fs.first) != 1 {
		t.Fatalf("the document sees %d faces, want the 1 present at Parse", len(fs.first))
	}
}

func textFontBytes(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(textFonts + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The registered format applies the same zero-side rule as Render.
func TestDecodeRenderSizeZeroSide(t *testing.T) {
	for _, c := range []struct{ w, h, ew, eh int }{{100, 0, 100, 50}, {0, 10, 20, 10}, {0, 0, 40, 20}, {8, 6, 8, 6}} {
		img, err := oneimage.DecodeBytes([]byte(apiDoc), oneimage.WithRenderSize(c.w, c.h))
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b.Dx() != c.ew || b.Dy() != c.eh {
			t.Errorf("WithRenderSize(%d, %d) = %dx%d, want %dx%d", c.w, c.h, b.Dx(), b.Dy(), c.ew, c.eh)
		}
	}
	if _, err := oneimage.DecodeBytes([]byte(apiDoc), oneimage.WithRenderSize(-1, 5)); !errors.Is(err, oneimage.ErrOperation) {
		t.Errorf("negative side: %v, want ErrOperation", err)
	}
	if _, err := Render([]byte(apiDoc), -1, 5); !errors.Is(err, oneimage.ErrOperation) {
		t.Errorf("Render negative side: %v, want ErrOperation", err)
	}
}
