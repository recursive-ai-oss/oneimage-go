package metafile

import (
	"errors"
	"image/color"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/text"
)

// Every error of the package belongs to the root's taxonomy.
func TestErrorsMatchRootCategories(t *testing.T) {
	if _, err := Parse([]byte("not a metafile at all")); !errors.Is(err, oneimage.ErrFormat) {
		t.Errorf("junk: %v", err)
	}
	emf := testEMF(10, 10)
	_, err := Parse(emf, WithLimits(Limits{MaxFileBytes: 8}))
	var le *oneimage.LimitError
	if !errors.Is(err, oneimage.ErrLimit) || !errors.As(err, &le) {
		t.Errorf("file bytes: %v", err)
	}
	_, err = Read(&slowReader{n: 1 << 12}, WithLimits(Limits{MaxFileBytes: 100}))
	if !errors.Is(err, oneimage.ErrLimit) && !errors.Is(err, oneimage.ErrFormat) {
		t.Errorf("read: %v", err)
	}
}

type slowReader struct{ n int }

func (r *slowReader) Read(p []byte) (int, error) {
	if r.n <= 0 {
		return 0, errors.New("eof")
	}
	k := min(len(p), r.n)
	r.n -= k
	return k, nil
}

func TestLimitsNegativeIsOff(t *testing.T) {
	if got := (Limits{}).resolved(); got != DefaultLimits() {
		t.Fatalf("zero is not the default: %+v", got)
	}
	u := UnrestrictedLimits().resolved()
	d := DefaultLimits()
	if u.MaxFileBytes <= d.MaxFileBytes || u.MaxWork <= d.MaxWork || u.MaxBitmapPixels <= d.MaxBitmapPixels {
		t.Fatalf("%+v", u)
	}
	// A bound of 8 bytes refuses the file; switched off it reads.
	emf := testEMF(10, 10)
	if _, err := Parse(emf, WithLimits(Limits{MaxFileBytes: 8})); err == nil {
		t.Fatal("limit not applied")
	}
	if _, err := Parse(emf, WithLimits(Limits{MaxFileBytes: -1})); err != nil {
		t.Fatalf("limit not off: %v", err)
	}
}

// One Option type serves reading and rendering, and a format takes both.
func TestFormatTakesReadAndRenderOptions(t *testing.T) {
	emf := testEMF(10, 10)
	f := EMFFormat(WithLimits(Limits{MaxFileBytes: 8}), WithAntialiasing(false))
	if _, err := f.Decoder.Decode(emf, &oneimage.DecodeRequest{}); !errors.Is(err, oneimage.ErrLimit) {
		t.Fatalf("format limits ignored: %v", err)
	}
	f = EMFFormat(WithBackground(color.NRGBA{R: 255, A: 255}), WithRenderSize(4, 4))
	img, err := f.Decoder.Decode(emf, &oneimage.DecodeRequest{})
	if err != nil || img.Bounds().Dx() != 4 {
		t.Fatalf("%v", err)
	}
}

func TestFontOptionsCompose(t *testing.T) {
	doc, err := Parse(testEMF(10, 10))
	if err != nil {
		t.Fatal(err)
	}
	coll := text.NewFontCollection()
	m := map[string][]string{"Arial": {"Sans"}}
	if _, err := doc.Render(WithFonts(coll), WithFontSubstitutions(m), WithDefaultFamily("Sans")); err != nil {
		t.Fatal(err)
	}
	m["Arial"][0] = "changed" // the option copied the map
	var s optionSet
	WithFontSubstitutions(map[string][]string{"A": {"B"}})(&s)
	if s.fonts.Substitutions["A"][0] != "B" {
		t.Fatal("substitutions")
	}
}

func TestOutlineBuilderDefaultsItsLimit(t *testing.T) {
	b := NewOutlineBuilder()
	b.MoveTo(Point{}).LineTo(Point{X: 1})
	if b.Err() != nil {
		t.Fatal(b.Err())
	}
	small := NewOutlineBuilder(WithMaxPoints(2))
	small.MoveTo(Point{}).LineTo(Point{X: 1}).LineTo(Point{X: 2})
	if !errors.Is(small.Err(), oneimage.ErrLimit) {
		t.Fatalf("%v", small.Err())
	}
	p, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Path(); err != nil {
		t.Fatal(err)
	}
}

func TestFillRuleIsTheRootType(t *testing.T) {
	var r oneimage.FillRule = EvenOdd
	if r != oneimage.FillEvenOdd || NonZero != oneimage.FillNonZero {
		t.Fatal("fill rules differ from the root's")
	}
}
