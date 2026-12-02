package text

import (
	"math"
	"testing"
)

// The heights are the rows of the hinted bitmaps FreeType's TrueType
// interpreter produces for the same font (read through Pillow as a black box),
// which grid-fit stem heights to whole pixels.
func TestHintedHeights(t *testing.T) {
	want := map[float64][4]float64{ // H, x, o, g
		9:  {7, 5, 5, 7},
		10: {8, 6, 6, 9},
		11: {8, 6, 6, 9},
		12: {9, 7, 7, 10},
		13: {9, 7, 7, 10},
		14: {10, 8, 8, 12},
		16: {12, 9, 9, 13},
	}
	for px, hs := range want {
		f := loadTestFont(t, "testdata/fonts/noto/NotoSans-Hinted-Subset.ttf", px)
		for i, r := range "Hxog" {
			p, err := Outline(string(r), &Options{Font: f, Hinting: HintingStandard})
			if err != nil {
				t.Fatal(err)
			}
			b, _ := p.Bounds()
			if h := b.Height(); math.Abs(h-hs[i]) > 0.02 {
				t.Errorf("%v px %c: hinted height %.3f, want %v", px, r, h, hs[i])
			}
		}
	}
}

// Hinting moves y only: x positions and measuring do not change.
func TestHintingMovesOnlyY(t *testing.T) {
	f := loadTestFont(t, "testdata/fonts/noto/NotoSans-Hinted-Subset.ttf", 12)
	plain, _ := Outline("Hxog", &Options{Font: f})
	hinted, _ := Outline("Hxog", &Options{Font: f, Hinting: HintingStandard})
	pb, _ := plain.Bounds()
	hb, _ := hinted.Bounds()
	if math.Abs(pb.Min.X-hb.Min.X) > 0.02 || math.Abs(pb.Max.X-hb.Max.X) > 0.02 {
		t.Errorf("x extent moved: %v vs %v", pb, hb)
	}
	if pb.Min.Y == hb.Min.Y && pb.Max.Y == hb.Max.Y {
		t.Error("hinting changed nothing")
	}
	m1, _ := Measure("Hxog", &Options{Font: f})
	m2, _ := Measure("Hxog", &Options{Font: f, Hinting: HintingStandard})
	if m1.Advance != m2.Advance || m1.Bounds != m2.Bounds {
		t.Errorf("measuring depends on hinting: %v vs %v", m1, m2)
	}
}

// Hinting is skipped for fonts without instructions, tiny and huge sizes,
// text on a path and vertical text.
func TestHintingSkipped(t *testing.T) {
	g := loadTestFont(t, "testdata/fonts/noto/NotoSans-Hinted-Subset.ttf", 3)
	a, _ := Outline("H", &Options{Font: g})
	b, _ := Outline("H", &Options{Font: g, Hinting: HintingStandard})
	if a.SVG() != b.SVG() {
		t.Error("3 px text was hinted")
	}
	n := loadTestFont(t, "testdata/fonts/own/KitBox-Regular.ttf", 12)
	a, _ = Outline("AB", &Options{Font: n})
	b, _ = Outline("AB", &Options{Font: n, Hinting: HintingStandard})
	if a.SVG() != b.SVG() {
		t.Error("a font without instructions was hinted")
	}
	h := loadTestFont(t, "testdata/fonts/noto/NotoSans-Hinted-Subset.ttf", 12)
	a, _ = Outline("Hx", &Options{Font: h, LayoutMode: VerticalLeftRight})
	b, _ = Outline("Hx", &Options{Font: h, LayoutMode: VerticalLeftRight, Hinting: HintingStandard})
	if a.SVG() != b.SVG() {
		t.Error("vertical text was hinted")
	}
}

// A font whose programs fail draws unhinted and never panics.
func TestHintingSurvivesGarbagePrograms(t *testing.T) {
	data := readTestFile(t, "testdata/fonts/noto/NotoSans-Hinted-Subset.ttf")
	for _, tag := range []string{"fpgm", "prep"} {
		d := append([]byte(nil), data...)
		corruptTable(t, d, tag, 0xFF)
		c := NewFontCollection()
		fam, err := c.Add(d)
		if err != nil {
			t.Fatal(err)
		}
		f, _ := fam.Font(12, StyleRegular)
		if _, err := Outline("Hxog", &Options{Font: f, Hinting: HintingStandard}); err != nil {
			t.Errorf("%s: %v", tag, err)
		}
	}
}
