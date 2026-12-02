package text

import (
	"os"
	"recursiveai.org/go/onefont"
	"testing"
	"unicode/utf8"
)

func fuzzSeedFonts(f *testing.F) {
	for _, p := range []string{
		"testdata/fonts/noto/NotoSans-Hinted-Subset.ttf",
		"testdata/fonts/own/KitColorV0-Regular.ttf",
		"testdata/fonts/own/KitColorV1-Regular.ttf",
		"testdata/fonts/own/KitVertical-Regular.ttf",
	} {
		if b, err := os.ReadFile(p); err == nil {
			f.Add(b)
		}
	}
}

// FuzzFont feeds arbitrary bytes as a font and lays text out with it: no
// panic, and the same bytes give the same measure twice.
func FuzzFont(f *testing.F) {
	fuzzSeedFonts(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		c := NewFontCollection()
		fams, err := c.AddCollection(data)
		if err != nil {
			return
		}
		font, err := fams[0].Font(14, StyleRegular)
		if err != nil {
			return
		}
		o := &Options{Font: font, WrappingLength: 100, Hinting: HintingStandard}
		a, err1 := Measure("Hxg \u0928\u092e fi\n\u05d0\u05d1", o)
		b, err2 := Measure("Hxg \u0928\u092e fi\n\u05d0\u05d1", o)
		if (err1 == nil) != (err2 == nil) || (err1 == nil && a.Advance != b.Advance) {
			t.Fatal("measuring is not deterministic")
		}
		Outline("Hxg", o)
	})
}

// FuzzHint runs the font programs of arbitrary fonts at several sizes.
func FuzzHint(f *testing.F) {
	fuzzSeedFonts(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		fams, err := NewFontCollection().AddCollection(data)
		if err != nil {
			return
		}
		fc := fams[0].pick(StyleRegular)
		n := min(fc.f.NumGlyphs(), 40)
		for _, px := range []float64{9, 13.5, 40} {
			for g := 0; g < n; g++ {
				s1, ok1 := fc.hintedOutline(uint16ToGlyph(g), px)
				s2, ok2 := fc.hintedOutline(uint16ToGlyph(g), px)
				if ok1 != ok2 || len(s1) != len(s2) {
					t.Fatal("hinting is not deterministic")
				}
			}
		}
	})
}

// FuzzColr parses arbitrary COLR and CPAL tables and compiles every glyph's
// paint graph.
func FuzzColr(f *testing.F) {
	for _, p := range []string{"testdata/fonts/own/KitColorV1-Regular.ttf", "testdata/fonts/colrv1/ColrV1-TestGlyphs.ttf", "testdata/fonts/own/KitColorV0-Regular.ttf"} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		fams, err := NewFontCollection().AddCollection(b)
		if err != nil {
			continue
		}
		fc := fams[0].pick(StyleRegular)
		f.Add(fc.f.Table(tagCOLR), fc.f.Table(tagCPAL))
	}
	f.Fuzz(func(t *testing.T, colr, cpal []byte) {
		tab := parseColr(colr, cpal)
		if tab == nil {
			return
		}
		for g := 0; g < 300; g++ {
			id := uint16ToGlyph(g)
			tab.has(id)
			tab.clipBox(id)
			if cg, ok := tab.compile(id); ok && len(cg.nodes) > colrMaxNodes {
				t.Fatalf("%d nodes", len(cg.nodes))
			}
			tab.colour(g, g)
		}
	})
}

// FuzzLayout lays out arbitrary text with arbitrary option bytes.
func FuzzLayout(f *testing.F) {
	f.Add("Hello wörld \u05d0\u05d1 fi\t\n\u0928\u092e", uint8(0), uint8(60))
	f.Fuzz(func(t *testing.T, s string, mode, wrap uint8) {
		if len(s) > 4096 || !utf8.ValidString(s) && len(s) > 64 {
			return
		}
		font := loadTestFont(t, "testdata/fonts/noto/NotoSans-Subset-Regular.ttf", 16)
		o := &Options{Font: font, LayoutMode: LayoutMode(mode % 6), WrappingLength: float64(wrap), WordBreaking: WordBreaking(mode / 6 % 4),
			Justification: Justification(mode / 24 % 3), Direction: Direction(mode / 72 % 3)}
		m1, err1 := Measure(s, o)
		m2, err2 := Measure(s, o)
		if (err1 == nil) != (err2 == nil) || (err1 == nil && (m1.Advance != m2.Advance || m1.LineCount != m2.LineCount)) {
			t.Fatal("layout is not deterministic")
		}
		Outline(s, o)
	})
}

var (
	tagCOLR = onefont.MakeTag("COLR")
	tagCPAL = onefont.MakeTag("CPAL")
)

func uint16ToGlyph(g int) onefont.GlyphID { return onefont.GlyphID(g) }
