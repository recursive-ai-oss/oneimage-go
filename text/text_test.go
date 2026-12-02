package text

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
)

const (
	fontBox    = "testdata/fonts/own/KitBox-Regular.ttf"
	fontColor0 = "testdata/fonts/own/KitColorV0-Regular.ttf"
	fontColor1 = "testdata/fonts/own/KitColorV1-Regular.ttf"
	fontColrV1 = "testdata/fonts/colrv1/ColrV1-TestGlyphs.ttf"
	fontDeva   = "testdata/fonts/noto/NotoSansDevanagari-Subset-Regular.ttf"
	fontVert   = "testdata/fonts/own/KitVertical-Regular.ttf"
)

var (
	black = color.NRGBA{0, 0, 0, 255}
	white = color.NRGBA{255, 255, 255, 255}
)

func canvas(t testing.TB, w, h int) *oneimage.Pixmap {
	t.Helper()
	p := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.NRGBA8)
	if err := p.ClearColor(white); err != nil {
		t.Fatal(err)
	}
	return p
}

func pixel(p *oneimage.Pixmap, x, y int) [3]uint8 {
	r, g, b, _ := p.At(x, y).RGBA()
	return [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
}

func near(a, b [3]uint8, tol int) bool {
	for i := range a {
		if d := int(a[i]) - int(b[i]); d > tol || d < -tol {
			return false
		}
	}
	return true
}

func TestColourV0Palettes(t *testing.T) {
	f := loadTestFont(t, fontColor0, 100)
	if n := f.ColorPaletteCount(); n != 2 {
		t.Fatalf("palette count %d, want 2", n)
	}
	if !f.HasColorGlyph('A') || f.HasColorGlyph(' ') {
		t.Error("HasColorGlyph wrong for A or space")
	}
	for pal, want := range [][3]uint8{{255, 0, 0}, {0, 0, 255}, {255, 0, 0}} {
		// The last palette index is past the end and selects palette 0.
		idx := pal
		if pal == 2 {
			idx = 9
		}
		p := canvas(t, 200, 150)
		o := &Options{Font: f, Origin: oneimage.Vec2{X: 10, Y: 10}, Palette: idx}
		if err := Draw(p, "A", o, oneimage.SolidBrush(black), nil); err != nil {
			t.Fatal(err)
		}
		if got := pixel(p, 60, 35); !near(got, want, 1) {
			t.Errorf("palette %d: layer colour %v, want %v", idx, got, want)
		}
		if got := pixel(p, 60, 65); !near(got, [3]uint8{}, 1) {
			t.Errorf("palette %d: foreground layer %v, want the brush", idx, got)
		}
	}
	// Colour off: every glyph is its plain outline in the brush colour.
	p := canvas(t, 200, 150)
	o := &Options{Font: f, Origin: oneimage.Vec2{X: 10, Y: 10}, ColorFonts: ColorFontsNone}
	if err := Draw(p, "A", o, oneimage.SolidBrush(black), nil); err != nil {
		t.Fatal(err)
	}
	if got := pixel(p, 60, 35); !near(got, [3]uint8{}, 1) {
		t.Errorf("ColorFontsNone drew %v", got)
	}
	// No brush: the foreground layer draws nothing, the coloured one stays.
	p = canvas(t, 200, 150)
	if err := Draw(p, "A", &Options{Font: f, Origin: oneimage.Vec2{X: 10, Y: 10}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := pixel(p, 60, 35); !near(got, [3]uint8{255, 0, 0}, 1) {
		t.Errorf("without a brush the coloured layer is %v", got)
	}
	if got := pixel(p, 60, 65); near(got, [3]uint8{}, 20) {
		t.Errorf("without a brush the foreground layer is drawn: %v", got)
	}
}

func TestColourV1(t *testing.T) {
	f := loadTestFont(t, fontColor1, 100)
	p := canvas(t, 200, 150)
	if err := Draw(p, "A", &Options{Font: f, Origin: oneimage.Vec2{X: 10, Y: 10}}, oneimage.SolidBrush(black), nil); err != nil {
		t.Fatal(err)
	}
	if got := pixel(p, 60, 60); !near(got, [3]uint8{255, 0, 0}, 1) {
		t.Errorf("solid paint %v", got)
	}
	// The gradient glyph blends its two stops (straight interpolation).
	p = canvas(t, 200, 150)
	if err := Draw(p, "B", &Options{Font: f, Origin: oneimage.Vec2{X: 10.5, Y: 10}}, oneimage.SolidBrush(black), nil); err != nil {
		t.Fatal(err)
	}
	if got := pixel(p, 60, 55); !near(got, [3]uint8{128, 100, 0}, 2) {
		t.Errorf("gradient midpoint %v", got)
	}
	// The big test font paints several colours in one glyph.
	g := loadTestFont(t, fontColrV1, 100)
	p = canvas(t, 200, 150)
	if err := Draw(p, "\U000F0100", &Options{Font: g, Origin: oneimage.Vec2{X: 10, Y: 10}}, oneimage.SolidBrush(black), nil); err != nil {
		t.Fatal(err)
	}
	seen := map[[3]uint8]bool{}
	for y := 14; y < 81; y++ {
		for x := 22; x < 98; x++ {
			c := pixel(p, x, y)
			seen[[3]uint8{c[0] / 24, c[1] / 24, c[2] / 24}] = true
		}
	}
	if len(seen) < 3 {
		t.Errorf("the paint graph drew %d colours, want at least 3", len(seen))
	}
}

// colrTestTable builds a minimal version 1 COLR table with the given paints.
// Each paint is a body placed after the header; offsets are patched by the
// caller through the returned positions.
type colrBuilder struct {
	b       []byte
	records [][2]int // glyph id, paint offset
	layers  []int
}

func (c *colrBuilder) paint(raw ...byte) int {
	c.b = append(c.b, raw...)
	return len(c.b) - len(raw)
}

// build assembles: header (34 bytes), BaseGlyphList, LayerList, then the
// paints. Paint offsets given to paint() are relative to the paint area.
func (c *colrBuilder) build() []byte {
	head := make([]byte, 34)
	binary.BigEndian.PutUint16(head[0:], 1)
	baseOff := 34
	layerOff := baseOff + 4 + 6*len(c.records)
	paintOff := layerOff + 4 + 4*len(c.layers)
	list := make([]byte, 4+6*len(c.records))
	binary.BigEndian.PutUint32(list, uint32(len(c.records)))
	for i, r := range c.records {
		binary.BigEndian.PutUint16(list[4+6*i:], uint16(r[0]))
		binary.BigEndian.PutUint32(list[6+6*i:], uint32(paintOff+r[1]-baseOff))
	}
	ll := make([]byte, 4+4*len(c.layers))
	binary.BigEndian.PutUint32(ll, uint32(len(c.layers)))
	for i, l := range c.layers {
		binary.BigEndian.PutUint32(ll[4+4*i:], uint32(paintOff+l-layerOff))
	}
	binary.BigEndian.PutUint32(head[14:], uint32(baseOff))
	binary.BigEndian.PutUint32(head[18:], uint32(layerOff))
	return append(append(append(head, list...), ll...), c.b...)
}

func colrCPAL() []byte {
	b := make([]byte, 12+2+4)
	binary.BigEndian.PutUint16(b[2:], 1)  // entries
	binary.BigEndian.PutUint16(b[4:], 1)  // palettes
	binary.BigEndian.PutUint16(b[6:], 1)  // records
	binary.BigEndian.PutUint32(b[8:], 14) // records offset
	copy(b[14:], []byte{0, 0, 255, 255})
	return b
}

func TestColrBudgets(t *testing.T) {
	solid := []byte{2, 0, 0, 0x40, 0}
	t.Run("cycle", func(t *testing.T) {
		var c colrBuilder
		a := c.paint(11, 0, 2) // PaintColrGlyph 2
		bp := c.paint(11, 0, 1)
		c.records = [][2]int{{1, a}, {2, bp}}
		tab := parseColr(c.build(), colrCPAL())
		if tab == nil {
			t.Fatal("table rejected")
		}
		if _, ok := tab.compile(1); ok {
			t.Error("a cycle compiled")
		}
	})
	t.Run("self", func(t *testing.T) {
		var c colrBuilder
		a := c.paint(11, 0, 1)
		c.records = [][2]int{{1, a}}
		tab := parseColr(c.build(), colrCPAL())
		if _, ok := tab.compile(1); ok {
			t.Error("a glyph that paints itself compiled")
		}
	})
	t.Run("deep", func(t *testing.T) {
		// Nested translates over a solid: 10 deep is fine, 100 is over the budget.
		nest := func(n int) *colrTable {
			var c colrBuilder
			for i := 0; i < n; i++ {
				// PaintTranslate: format 14, child offset (the next paint, 8 bytes on), dx, dy.
				c.paint(14, 0, 0, 8, 0, 1, 0, 1)
			}
			c.paint(solid...)
			c.records = [][2]int{{1, 0}}
			return parseColr(c.build(), colrCPAL())
		}
		if _, ok := nest(10).compile(1); !ok {
			t.Error("a shallow graph did not compile")
		}
		if _, ok := nest(100).compile(1); ok {
			t.Error("a graph over the depth budget compiled")
		}
	})
	t.Run("fan-out", func(t *testing.T) {
		// Each level is a PaintColrLayers of two copies of the level below:
		// 2^levels nodes if expanded without a budget.
		fan := func(levels int) *colrTable {
			var c colrBuilder
			below := c.paint(solid...)
			for i := 0; i < levels; i++ {
				c.layers = append(c.layers, below, below)
				below = c.paint(1, 2, 0, 0, 0, byte(len(c.layers)-2))
			}
			c.records = [][2]int{{1, below}}
			return parseColr(c.build(), colrCPAL())
		}
		if g, ok := fan(4).compile(1); !ok || len(g.nodes) != 1+31 {
			t.Errorf("a small fan-out failed: %v", ok)
		}
		if _, ok := fan(20).compile(1); ok {
			t.Error("exponential sharing compiled")
		}
	})
	t.Run("fine", func(t *testing.T) {
		var c colrBuilder
		leaf := c.paint(solid...)
		c.records = [][2]int{{1, leaf}}
		tab := parseColr(c.build(), colrCPAL())
		if g, ok := tab.compile(1); !ok || len(g.nodes) != 2 {
			t.Errorf("a solid paint did not compile: %v", ok)
		}
	})
	t.Run("truncated", func(t *testing.T) {
		var c colrBuilder
		leaf := c.paint(solid...)
		c.records = [][2]int{{1, leaf}}
		full := c.build()
		for n := 0; n < len(full); n++ {
			if tab := parseColr(full[:n], colrCPAL()); tab != nil {
				tab.compile(1)
				tab.has(1)
			}
		}
	})
}

func TestTabWidth(t *testing.T) {
	f := loadTestFont(t, fontBox, 20)
	space, err := Measure(" ", &Options{Font: f})
	if err != nil {
		t.Fatal(err)
	}
	adv := func(w float64) float64 {
		m, err := Measure("\t", &Options{Font: f, TabWidth: w})
		if err != nil {
			t.Fatal(err)
		}
		return m.Advance.Width
	}
	_ = space
	sp := f.Advance(' ')
	if got := adv(0); math.Abs(got-4*sp) > 1e-9 {
		t.Errorf("default tab %v, want 4 spaces = %v", got, 4*sp)
	}
	if got := adv(2); math.Abs(got-2*sp) > 1e-9 {
		t.Errorf("tab of 2 is %v, want %v", got, 2*sp)
	}
	if got := adv(NoTab); got != 0 {
		t.Errorf("NoTab advances %v, want 0", got)
	}
}

func TestRunPenKeepsCallBrush(t *testing.T) {
	f := loadTestFont(t, fontBox, 40)
	pen := oneimage.SolidPen(color.NRGBA{255, 0, 0, 255}, 4)
	p := canvas(t, 120, 80)
	o := &Options{Font: f, Origin: oneimage.Vec2{X: 10, Y: 10}, Runs: []Run{{Start: 0, End: 2, Pen: &pen}}}
	if err := Draw(p, "AB", o, oneimage.SolidBrush(black), nil); err != nil {
		t.Fatal(err)
	}
	m, _ := Measure("AB", o)
	cy := int(m.Bounds.Y + m.Bounds.Height/2)
	if got := pixel(p, 30, 28); !near(got, [3]uint8{}, 1) {
		t.Errorf("glyph interior %v: a run with only a pen must still fill with the call's brush", got)
	}
	if got := pixel(p, int(m.Bounds.X)-1, cy); !near(got, [3]uint8{255, 0, 0}, 40) {
		t.Errorf("outline %v, want red", got)
	}
}

func TestSyllableIsOneCluster(t *testing.T) {
	f := loadTestFont(t, fontDeva, 40)
	cl, err := ShapeRun("\u0915\u094d\u0937 \u0928\u092e\u0938\u094d\u0924\u0947", f, false, ShapeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var starts []int
	for _, c := range cl {
		starts = append(starts, c.Start)
	}
	want := []int{0, 9, 10, 13, 16}
	if len(starts) != len(want) {
		t.Fatalf("cluster starts %v, want %v", starts, want)
	}
	for i := range want {
		if starts[i] != want[i] {
			t.Fatalf("cluster starts %v, want %v", starts, want)
		}
	}
}

func TestVerticalOriginDefault(t *testing.T) {
	// The font has a VORG table with no per-glyph records: its default
	// vertical origin (880 units) applies to every glyph, the vert form of
	// the ideographic comma included.
	f := loadTestFont(t, fontVert, 20)
	cl, err := ShapeRun("\u3042\u3001", f, false, ShapeOptions{Vertical: true})
	if err != nil {
		t.Fatal(err)
	}
	p, err := cl[1].UprightOutline()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := p.Bounds()
	if math.Abs(b.Min.Y-13.6) > 0.02 || math.Abs(b.Max.Y-17.6) > 0.02 {
		t.Errorf("comma at y %v..%v, want 13.6..17.6", b.Min.Y, b.Max.Y)
	}
}

func TestDecorationFollowsPath(t *testing.T) {
	f := loadTestFont(t, fontBox, 20)
	var pb oneimage.PathBuilder
	pb.MoveTo(0, 0)
	pb.LineTo(300, 300)
	diag, err := pb.Path()
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := Outline("AAAA", &Options{Font: f, Path: &diag})
	deco, _ := Outline("AAAA", &Options{Font: f, Path: &diag, Runs: []Run{{Start: 0, End: 4, Decorations: Underline | Strikeout}}})
	a, _ := plain.Flatten(0.1)
	b, _ := deco.Flatten(0.1)
	if len(b) <= len(a) {
		t.Fatal("no decoration was added")
	}
	// Every point of the added shapes lies close to the path y = x.
	for _, pl := range b[len(a):] {
		for _, v := range pl.Points {
			if d := math.Abs(v.X-v.Y) / math.Sqrt2; d > 20 {
				t.Fatalf("decoration point %v is %.1f px off the path", v, d)
			}
		}
	}
}

func lineCount(t *testing.T, s string, o *Options) int {
	t.Helper()
	m, err := Measure(s, o)
	if err != nil {
		t.Fatal(err)
	}
	return m.LineCount
}

func TestWrapModes(t *testing.T) {
	f := loadTestFont(t, fontBox, 20)
	w := f.Advance('A')
	text := "AAAAAA AAAAAAAAAAAA"
	std := lineCount(t, text, &Options{Font: f, WrappingLength: 7.5 * w})
	if std != 2 {
		t.Errorf("standard wrapping: %d lines, want 2 (a long word overflows)", std)
	}
	bw := lineCount(t, text, &Options{Font: f, WrappingLength: 7.5 * w, WordBreaking: BreakWord})
	if bw != 3 {
		t.Errorf("break-word: %d lines, want 3", bw)
	}
	all := lineCount(t, "AAAAAAAAAAAAAAAAAAAA", &Options{Font: f, WrappingLength: 4.5 * w, WordBreaking: BreakAll})
	if all != 5 {
		t.Errorf("break-all: %d lines, want 5", all)
	}
	one := lineCount(t, "AAAAAAAAAAAAAAAAAAAA", &Options{Font: f, WrappingLength: 4.5 * w})
	if one != 1 {
		t.Errorf("a word without opportunities stays whole: %d lines", one)
	}
}

func TestBidiLineOrder(t *testing.T) {
	lv, para := BidiLevels("ab \u05d0\u05d1\u05d2 cd", DirectionAuto)
	if para != 0 || lv[3] != 1 || lv[0] != 0 {
		t.Errorf("levels %v para %d", lv, para)
	}
	order := VisualOrder(lv)
	want := []int{0, 1, 2, 5, 4, 3, 6, 7, 8}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("visual order %v, want %v", order, want)
		}
	}
}

func TestFallback(t *testing.T) {
	c := NewFontCollection()
	box, err := c.Add(readTestFile(t, fontBox))
	if err != nil {
		t.Fatal(err)
	}
	fb, err := c.Add(readTestFile(t, "testdata/fonts/own/KitFallback-Regular.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := box.Font(20, StyleRegular)
	// Find a code point only the fallback maps.
	var r rune
	ff, _ := fb.Font(20, StyleRegular)
	for c := rune(0x21); c < 0x3000 && r == 0; c++ {
		if ff.HasGlyph(c) && !f.HasGlyph(c) {
			r = c
		}
	}
	if r == 0 {
		t.Skip("the fallback font has no extra characters")
	}
	m1, _ := Measure(string(r), &Options{Font: f})
	m2, _ := Measure(string(r), &Options{Font: f, Fallback: []*FontFamily{fb}})
	if m1.Bounds == m2.Bounds && m1.Advance == m2.Advance {
		t.Errorf("the fallback face was not used for %U", r)
	}
}

func TestLimits(t *testing.T) {
	f := loadTestFont(t, fontBox, 20)
	big := strings.Repeat("a", MaxTextBytes+1)
	if _, err := Measure(big, &Options{Font: f}); err == nil {
		t.Error("text over MaxTextBytes accepted")
	}
	runs := make([]Run, MaxRuns+1)
	if _, err := Measure("a", &Options{Font: f, Runs: runs}); err == nil {
		t.Error("too many runs accepted")
	}
	if _, err := Measure("a", &Options{}); err == nil {
		t.Error("a missing font accepted")
	}
	if _, err := Measure("a", &Options{Font: f, DPI: math.NaN()}); err == nil {
		t.Error("NaN DPI accepted")
	}
	c := NewFontCollection()
	if _, err := c.Add([]byte("not a font")); err == nil {
		t.Error("garbage accepted as a font")
	}
}
