package text_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/oneimage/text"
)

func ExampleFont_Axes() {
	fam := loadFont("variable/RobotoFlex.subset.ttf")
	font, _ := fam.Font(16, text.StyleRegular)
	for _, a := range font.Axes()[:3] {
		fmt.Printf("%s %g..%g (default %g)\n", a.Tag, a.Min, a.Max, a.Default)
	}
	// A font without an fvar table has no axes.
	plain, _ := loadFont("own/KitBox-Regular.ttf").Font(16, text.StyleRegular)
	fmt.Println(len(plain.Axes()))
	// Output:
	// opsz 8..144 (default 14)
	// wght 100..1000 (default 400)
	// GRAD -200..150 (default 0)
	// 0
}

func ExampleFont_WithVariations() {
	fam := loadFont("variable/RobotoFlex.subset.ttf")
	font, _ := fam.Font(32, text.StyleRegular)
	thin, err := font.WithVariations(text.Variation{Tag: "wght", Value: 100})
	if err != nil {
		log.Fatal(err)
	}
	black, _ := font.WithVariations(text.Variation{Tag: "wght", Value: 1000})
	a, _ := text.Measure("Hamburg", &text.Options{Font: thin})
	b, _ := text.Measure("Hamburg", &text.Options{Font: black})
	fmt.Println(a.Advance.Width < b.Advance.Width)
	// Output:
	// true
}

func ExampleFont_Table() {
	fam := loadFont("own/KitBox-Regular.ttf")
	font, _ := fam.Font(16, text.StyleRegular)
	fmt.Println(len(font.Table("head")), len(font.Table("nope")))
	// Output:
	// 54 0
}

func ExampleCluster_GlyphIDs() {
	fam := loadFont("noto/NotoSansDevanagari-Subset-Regular.ttf")
	font, _ := fam.Font(40, text.StyleRegular)
	clusters, _ := text.ShapeRun("\u0915\u094d\u0937", font, false, text.ShapeOptions{})
	// Three characters form one conjunct drawn with fewer glyphs than characters.
	fmt.Println(len(clusters), len(clusters[0].GlyphIDs()) < 3)
	// Output:
	// 1 true
}

func ExampleCluster_UprightOrigin() {
	fam := loadFont("own/KitVertical-Regular.ttf")
	font, _ := fam.Font(20, text.StyleRegular)
	clusters, _ := text.ShapeRun("A", font, false, text.ShapeOptions{Vertical: true})
	x, y := clusters[0].UprightOrigin()
	fmt.Printf("%.2f %.2f\n", x, y)
	// Output:
	// -6.00 17.60
}
