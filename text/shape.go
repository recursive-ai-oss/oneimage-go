package text

import (
	"fmt"
	"sort"
	"unicode/utf8"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/oneimage"
)

// ShapeOptions configure [ShapeRun].
type ShapeOptions struct {
	// Language is a BCP 47 tag; empty uses the font's default language system.
	Language string
	// Kerning switches the kern feature; an explicit "kern" feature wins.
	Kerning Kerning
	// Vertical shapes the run to stand upright in a column: kerning off,
	// vert and vrt2 on (Features still win).
	Vertical bool
	// Features are applied on top of the script's defaults.
	Features []Feature
}

// Cluster is what cannot be positioned apart: a letter with its marks, a
// ligature, a syllable. Start and Length are byte offsets into the shaped
// text. Advances and outlines are in pixels at the font's size (72 DPI), y
// down, with the pen at the origin.
type Cluster struct {
	// Start and Length are the byte range of the cluster in the shaped text.
	Start, Length int
	// Advance is the horizontal advance, kerning included.
	Advance float64
	// VerticalAdvance is the height of the cluster in a column: the sum of
	// the vmtx advances, or the line height for a font without them.
	VerticalAdvance float64
	// HasMissingGlyph reports that a character is drawn as the missing-glyph box.
	HasMissingGlyph bool

	l *layout
	c *cell
}

// ShapeRun shapes one run of text in one font and returns its clusters in
// logical order, so each can be placed, rotated or stretched on its own. The
// run is not split by script or direction: the caller does that, and passes
// rtl for odd bidi levels. Text over [MaxShapeRunLength] bytes is refused.
func ShapeRun(text string, f *Font, rtl bool, so ShapeOptions) ([]Cluster, error) {
	if f == nil {
		return nil, fmt.Errorf("text: ShapeRun needs a font")
	}
	if len(text) > MaxShapeRunLength {
		return nil, fmt.Errorf("text: run of %d bytes is over the limit of %d", len(text), MaxShapeRunLength)
	}
	o := &Options{Font: f, Kerning: so.Kerning, Language: so.Language, Features: so.Features}
	if so.Vertical {
		o.LayoutMode = VerticalLeftRight
	}
	l := &layout{text: text, o: o, dpi: 72, styles: map[styleKey]*style{}, vertical: so.Vertical, sc: new(textScratch)}
	st := l.styleFor(-1, f.face, f)
	n := utf8.RuneCountInString(text)
	starts := make([]int, 0, n)
	runes := make([]rune, 0, n)
	for i, r := range text {
		starts = append(starts, i)
		runes = append(runes, r)
	}
	if n == 0 {
		return nil, nil
	}
	var sh onefont.Shaper
	var run onefont.Run
	script := ""
	level := onefont.BidiLevel(0)
	if rtl {
		level = 1
	}
	if err := l.shapeSegment(&sh, &run, &script, runes, starts, 0, n, st, level); err != nil {
		return nil, err
	}
	out := make([]Cluster, 0, len(l.cells))
	for i := range l.cells {
		c := &l.cells[i]
		cl := Cluster{Start: c.start, Length: c.end - c.start, Advance: c.adv, l: l, c: c}
		for _, g := range c.glyphs {
			if g.gid == 0 {
				cl.HasMissingGlyph = true
			}
		}
		if so.Vertical {
			l.uprightCell(c, true)
			cl.VerticalAdvance = c.vadv
		}
		out = append(out, cl)
	}
	return out, nil
}

// GlyphIDs returns the font's glyph numbers of the cluster, in drawing order.
// A ligature or a mark sequence has more or fewer glyphs than characters.
func (c *Cluster) GlyphIDs() []uint32 {
	out := make([]uint32, len(c.c.glyphs))
	for i, g := range c.c.glyphs {
		out[i] = uint32(g.gid)
	}
	return out
}

// Outline returns the cluster's glyphs as a path, pen at (0, 0), y down. Outlines
// are not hinted.
func (c *Cluster) Outline() (oneimage.Path, error) {
	var g gpath
	pen := 0.0
	for _, pg := range c.c.glyphs {
		pg := pg
		m := affine64{a: c.c.st.sx, d: -c.c.st.sy, e: pen + pg.x, f: -pg.y}
		g.addGlyph(pg.face.glyphOutline(pg.gid).segs, m)
		pen += pg.adv
	}
	return g.toPath()
}

// UprightOutline returns the glyphs as they stand in a vertical column: the
// origin is the middle of the column at the top of the cell, and the glyph is
// placed by VORG or the top side bearing exactly as the vertical layout modes
// place upright glyphs. Only a cluster of a run shaped with
// [ShapeOptions].Vertical has one.
func (c *Cluster) UprightOutline() (oneimage.Path, error) {
	var g gpath
	if c.l.vertical {
		pen := 0.0
		for _, pg := range c.c.glyphs {
			pg := pg
			x0, y0 := c.l.uprightOrigin(c.c, &pg, pen, 0, 0)
			g.addGlyph(pg.face.glyphOutline(pg.gid).segs, affine64{a: c.c.st.sx, d: -c.c.st.sy, e: x0, f: y0})
			pen += pg.vadv
		}
	}
	return g.toPath()
}

// UprightOrigin returns where the cluster's first glyph has its origin when it
// stands in a column, relative to the middle of the column at the top of the
// cell: the offset [Cluster.UprightOutline] applies. Only a cluster of a run
// shaped with [ShapeOptions].Vertical has one; others return zeros.
func (c *Cluster) UprightOrigin() (x, y float64) {
	if !c.l.vertical || len(c.c.glyphs) == 0 {
		return 0, 0
	}
	pg := c.c.glyphs[0]
	return c.l.uprightOrigin(c.c, &pg, 0, 0, 0)
}

// BidiLevels runs the Unicode bidirectional algorithm (UAX #9) on one text
// and returns the embedding level of every rune, plus the paragraph level
// of the first paragraph. A character that rule X9 removes has level 0xFF.
func BidiLevels(text string, d Direction) (levels []uint8, paragraphLevel int) {
	b := onefont.ResolveBidi(text, bidiDir(d))
	lv := b.Levels()
	levels = make([]uint8, len(lv))
	for i, v := range lv {
		levels[i] = uint8(v)
	}
	return levels, int(b.ParagraphLevel())
}

// VisualOrder applies rule L2 to levels and returns the logical index at each
// visual position, left to right. Levels of 0xFF (removed characters) are
// kept in place at the level of the character before them.
func VisualOrder(levels []uint8) []int {
	n := len(levels)
	order := make([]int, n)
	cells := make([]cell, n)
	prev := uint8(0)
	for i, lv := range levels {
		if lv == 0xFF {
			lv = prev
		}
		prev = lv
		cells[i].level = lv
		order[i] = i
	}
	reorderCells(cells, order)
	return order
}

// IsUpright reports whether r stands upright in vertical text: its
// Vertical_Orientation (UAX #50, Unicode 17) is U or Tu. The rest, Tr
// included, lie rotated a quarter turn clockwise.
func IsUpright(r rune) bool {
	i := sort.Search(len(uprightRanges), func(i int) bool { return uprightRanges[i][1] >= r })
	return i < len(uprightRanges) && uprightRanges[i][0] <= r
}
