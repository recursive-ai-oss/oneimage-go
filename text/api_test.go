package text_test

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/text"
)

// Every error of the package belongs to the root's taxonomy.
func TestErrorsMatchRootCategories(t *testing.T) {
	c := text.NewFontCollection()
	_, err := c.Add([]byte("not a font"))
	if !errors.Is(err, text.ErrFormat) || !errors.Is(err, oneimage.ErrFormat) {
		t.Errorf("junk font: %v", err)
	}
	_, err = c.Family("nope")
	if !errors.Is(err, text.ErrNotFound) || !errors.Is(err, oneimage.ErrOperation) {
		t.Errorf("missing family: %v", err)
	}
	fam := loadFont("own/KitBox-Regular.ttf")
	f, _ := fam.Font(12, text.StyleRegular)
	o := &text.Options{Font: f, Runs: make([]text.Run, text.MaxRuns+1)}
	_, err = text.Measure("x", o)
	if !errors.Is(err, text.ErrLimit) || !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("too many runs: %v", err)
	}
	for _, e := range []error{text.ErrFormat, text.ErrLimit, text.ErrNotFound} {
		if !strings.HasPrefix(e.Error(), "text: ") {
			t.Errorf("%q", e)
		}
	}
}

func TestParseFontAndDrawString(t *testing.T) {
	data, err := os.ReadFile("testdata/fonts/own/KitBox-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	f, err := text.ParseFont(data, 20)
	if err != nil || f.Size() != 20 {
		t.Fatalf("ParseFont: %v", err)
	}
	if _, err := text.ParseFont([]byte("junk"), 20); !errors.Is(err, oneimage.ErrFormat) {
		t.Fatalf("junk: %v", err)
	}
	if _, err := text.ParseFont(data, 0); err == nil {
		t.Fatal("size 0 was accepted")
	}
	a := oneimage.NewPixmap(image.Rect(0, 0, 40, 30), oneimage.NRGBA8)
	b := oneimage.NewPixmap(image.Rect(0, 0, 40, 30), oneimage.NRGBA8)
	if err := text.DrawString(a, "Ab", f, 3, 4, color.Black); err != nil {
		t.Fatal(err)
	}
	// DrawString is Draw with default options and a solid brush.
	err = text.Draw(b, "Ab", &text.Options{Font: f, Origin: oneimage.Vec2{X: 3, Y: 4}}, oneimage.SolidBrush(color.NRGBA{A: 255}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(a.Pix8) != string(b.Pix8) {
		t.Fatal("DrawString differs from Draw")
	}
	ink := false
	for i := 3; i < len(a.Pix8); i += 4 {
		ink = ink || a.Pix8[i] != 0
	}
	if !ink {
		t.Fatal("nothing drawn")
	}
	img := oneimage.NewImage(oneimage.NewPixmap(image.Rect(0, 0, 40, 30), oneimage.NRGBA8))
	out, err := text.DrawStringImage(img, "Ab", f, 3, 4, color.Black)
	if err != nil || out == img {
		t.Fatalf("DrawStringImage: %v", err)
	}
}

func TestStyleAndAlignmentNames(t *testing.T) {
	if text.StyleBoldItalic.String() != "bold-italic" || text.LineCenter.String() != "center" {
		t.Fatal("names changed")
	}
	var a text.Alignment
	if err := a.UnmarshalText([]byte("END")); err != nil || a != text.LineEnd {
		t.Fatalf("%v %v", a, err)
	}
}

// Draw a line of text with one font file.
func ExampleDrawString() {
	data, err := os.ReadFile("testdata/fonts/own/KitBox-Regular.ttf")
	if err != nil {
		fmt.Println(err)
		return
	}
	f, err := text.ParseFont(data, 16)
	if err != nil {
		fmt.Println(err)
		return
	}
	dst := oneimage.NewPixmap(image.Rect(0, 0, 64, 24), oneimage.NRGBA8)
	if err := text.DrawString(dst, "Hi", f, 2, 2, color.NRGBA{R: 200, A: 255}); err != nil {
		fmt.Println(err)
		return
	}
	n := 0
	for i := 3; i < len(dst.Pix8); i += 4 {
		if dst.Pix8[i] != 0 {
			n++
		}
	}
	fmt.Println(n > 0)
	// Output: true
}

// A call without a font fails with a message about the font, in the
// ErrOperation category, whichever entry point the caller used.
func TestMissingFontError(t *testing.T) {
	dst := oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8)
	for name, err := range map[string]error{
		"DrawString": text.DrawString(dst, "a", nil, 0, 0, color.Black),
		"Draw":       text.Draw(dst, "a", nil, nil, nil),
		"Measure":    func() error { _, e := text.Measure("a", &text.Options{}); return e }(),
	} {
		if !errors.Is(err, oneimage.ErrOperation) || strings.Contains(err.Error(), "Options") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
