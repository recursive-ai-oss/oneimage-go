package text_test

import (
	"fmt"
	"image"
	"image/color"
	"log"
	"os"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/text"
)

// loadFont reads a font of the package's test data into a collection and
// returns its family. A program would read the file of its own font.
func loadFont(name string) *text.FontFamily {
	data, err := os.ReadFile("testdata/fonts/" + name)
	if err != nil {
		log.Fatal(err)
	}
	fam, err := text.NewFontCollection().Add(data)
	if err != nil {
		log.Fatal(err)
	}
	return fam
}

func ExampleMeasure() {
	fam := loadFont("own/KitBox-Regular.ttf")
	font, err := fam.Font(20, text.StyleRegular)
	if err != nil {
		log.Fatal(err)
	}
	m, err := text.Measure("Hello, world", &text.Options{Font: font})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("advance %.1f x %.1f, %d line\n", m.Advance.Width, m.Advance.Height, m.LineCount)
	// Output:
	// advance 216.0 x 20.0, 1 line
}

func ExampleMeasure_wrapping() {
	fam := loadFont("own/KitBox-Regular.ttf")
	font, _ := fam.Font(20, text.StyleRegular)
	o := &text.Options{Font: font, WrappingLength: 90}
	m, err := text.Measure("one two three four", o)
	if err != nil {
		log.Fatal(err)
	}
	for _, l := range m.Lines {
		fmt.Printf("%q\n", "one two three four"[l.Start:l.Start+l.Length])
	}
	// Output:
	// "one "
	// "two "
	// "three "
	// "four"
}

func ExampleDraw() {
	fam := loadFont("own/KitBox-Regular.ttf")
	font, _ := fam.Font(40, text.StyleRegular)
	img := oneimage.NewPixmap(image.Rect(0, 0, 120, 60), oneimage.NRGBA8)
	if err := img.ClearColor(color.NRGBA{255, 255, 255, 255}); err != nil {
		log.Fatal(err)
	}
	err := text.Draw(img, "AB", &text.Options{Font: font, Origin: oneimage.Vec2{X: 10, Y: 10}},
		oneimage.SolidBrush(color.NRGBA{0, 0, 128, 255}), nil)
	if err != nil {
		log.Fatal(err)
	}
	r, g, b, _ := img.At(30, 28).RGBA()
	fmt.Println(r>>8, g>>8, b>>8)
	// Output:
	// 0 0 128
}

func ExampleOptions_fallback() {
	c := text.NewFontCollection()
	for _, name := range []string{"own/KitBox-Regular.ttf", "own/KitFallback-Regular.ttf"} {
		data, err := os.ReadFile("testdata/fonts/" + name)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := c.Add(data); err != nil {
			log.Fatal(err)
		}
	}
	fams := c.Families()
	main, other := fams[0], fams[1]
	font, _ := main.Font(20, text.StyleRegular)
	fb, _ := other.Font(20, text.StyleRegular)
	var r rune
	for c := rune(0x21); c < 0x3000 && r == 0; c++ {
		if fb.HasGlyph(c) && !font.HasGlyph(c) {
			r = c
		}
	}
	plain, _ := text.Measure(string(r), &text.Options{Font: font})
	with, _ := text.Measure(string(r), &text.Options{Font: font, Fallback: []*text.FontFamily{other}})
	fmt.Println(plain.Advance.Width != with.Advance.Width)
	// Output:
	// true
}

func ExampleShapeRun() {
	fam := loadFont("noto/NotoSansDevanagari-Subset-Regular.ttf")
	font, _ := fam.Font(40, text.StyleRegular)
	// A conjunct is one cluster: letters that cannot be placed apart.
	clusters, err := text.ShapeRun("\u0915\u094d\u0937\u0928", font, false, text.ShapeOptions{})
	if err != nil {
		log.Fatal(err)
	}
	for _, c := range clusters {
		fmt.Println(c.Start, c.Length)
	}
	// Output:
	// 0 9
	// 9 3
}

func ExampleOutline() {
	fam := loadFont("own/KitBox-Regular.ttf")
	font, _ := fam.Font(20, text.StyleRegular)
	line := oneimage.PathBuilder{}
	line.MoveTo(0, 100)
	line.LineTo(200, 100)
	path, _ := line.Path()
	// The text follows the path; an underline bends with it.
	o, err := text.Outline("AAA", &text.Options{Font: font, Path: &path,
		Runs: []text.Run{{Start: 0, End: 3, Decorations: text.Underline}}})
	if err != nil {
		log.Fatal(err)
	}
	b, _ := o.Bounds()
	fmt.Printf("%.0f..%.0f x %.0f..%.0f\n", b.Min.X, b.Max.X, b.Min.Y, b.Max.Y)
	// Output:
	// 0..60 x 102..118
}

func ExampleFont_ColorPaletteCount() {
	fam := loadFont("own/KitColorV0-Regular.ttf")
	font, _ := fam.Font(100, text.StyleRegular)
	fmt.Println(font.ColorPaletteCount(), font.HasColorGlyph('A'), font.HasColorGlyph(' '))
	// Output:
	// 2 true false
}
