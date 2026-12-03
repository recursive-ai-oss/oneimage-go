package text

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"sync"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/woff"
)

// categoryError is a sentinel that also matches a category of the root
// package, so one test serves every library error.
type categoryError struct {
	msg string
	cat error
}

func (e *categoryError) Error() string { return e.msg }
func (e *categoryError) Unwrap() error { return e.cat }

// ErrFormat reports a font file that is damaged, not a font, or larger than
// [MaxFontFileBytes]. Errors from loading a font wrap it, and
// errors.Is(err, oneimage.ErrFormat) holds for them too.
var ErrFormat error = &categoryError{"text: invalid font", oneimage.ErrFormat}

// ErrLimit reports a request over one of the documented limits: more runs
// than [MaxRuns], more fallback families than [MaxFallbackFamilies], and the
// like. errors.Is(err, oneimage.ErrLimit) holds for it too.
var ErrLimit error = &categoryError{"text: limit exceeded", oneimage.ErrLimit}

// ErrNotFound reports a family name a [FontCollection] does not hold. It is a
// request that cannot be carried out, so errors.Is(err, oneimage.ErrOperation)
// holds for it too.
var ErrNotFound error = &categoryError{"text: font family not found", oneimage.ErrOperation}

// Limits on what fonts and layouts may ask for. Font files, strings and
// options are untrusted input.
const (
	// MaxFontFileBytes is the largest font file (after unpacking a web
	// font) that a FontCollection reads: 128 MiB.
	MaxFontFileBytes = 128 << 20
	// MaxRuns is the most [Run] values one [Options] may hold.
	MaxRuns = 16384
	// MaxFallbackFamilies is the most fallback families one [Options] may hold.
	MaxFallbackFamilies = 32
	// MaxShapeRunLength is the longest text, in bytes, that [ShapeRun] shapes.
	MaxShapeRunLength = 1 << 24
	// MaxTextBytes is the longest text a layout call accepts.
	MaxTextBytes = 1 << 26
)

// FontStyle is the weight and slant a face of a family is stored under. Faces
// are matched to a style by their OS/2 and head flags; a family keeps one face
// per style.
type FontStyle uint8

// The four styles a family can hold.
const (
	StyleRegular FontStyle = iota
	StyleBold
	StyleItalic
	StyleBoldItalic
)

// String returns the lower-case name: "regular", "bold", "italic" or
// "bold-italic", or FontStyle(n) for an unknown value.
func (s FontStyle) String() string {
	switch s {
	case StyleRegular:
		return "regular"
	case StyleBold:
		return "bold"
	case StyleItalic:
		return "italic"
	case StyleBoldItalic:
		return "bold-italic"
	}
	return fmt.Sprintf("FontStyle(%d)", uint8(s))
}

func (s FontStyle) bold() bool   { return s == StyleBold || s == StyleBoldItalic }
func (s FontStyle) italic() bool { return s == StyleItalic || s == StyleBoldItalic }

// FontMetrics are a face's vertical and decoration metrics in design units.
// The ascender and descender are the OS/2 typographic ones when the font sets
// USE_TYPO_METRICS, otherwise the hhea ones; the descender is negative.
type FontMetrics struct {
	// UnitsPerEm is the size of the design grid; every other metric is in
	// these units.
	UnitsPerEm int
	// Ascender is the height above the baseline of the line box (positive).
	Ascender int
	// Descender is the depth below the baseline of the line box (negative).
	Descender int
	// LineGap is the extra space between lines.
	LineGap int
	// LineHeight is Ascender - Descender + LineGap.
	LineHeight int
	// UnderlinePosition is the distance of the underline's centre from the
	// baseline (negative below it) and UnderlineThickness its thickness.
	UnderlinePosition int
	// UnderlineThickness is the thickness of the underline.
	UnderlineThickness int
	// StrikeoutPosition is the distance of the strikeout's top edge from the
	// baseline and StrikeoutSize its thickness.
	StrikeoutPosition int
	// StrikeoutSize is the thickness of the strikeout.
	StrikeoutSize int
	// XHeight and CapHeight are the heights of lower-case x and of capitals,
	// zero when the font does not say.
	XHeight int
	// CapHeight is the height of capitals.
	CapHeight int
	// GlyphCount is the number of glyphs in the face.
	GlyphCount int
}

// face is one parsed font face with the data layout needs derived once.
type face struct {
	f       *onefont.Face
	inst    *onefont.Instance // the design of a variable face; nil for the default design
	family  string
	style   FontStyle
	full    string
	upem    float64
	metrics FontMetrics
	weight  int
	italic  bool
	// OS/2 super- and subscript recommendations, in design units.
	supX, supY, supOff int
	subX, subY, subOff int

	mu       sync.Mutex
	outlines map[onefont.GlyphID]*outline
	boxes    map[onefont.GlyphID]glyphBox
	colrOnce sync.Once
	colr     *colrTable
	graphs   map[onefont.GlyphID]*colrGraph
	vertOnce sync.Once
	vert     *vertTables
	rtlmOnce sync.Once
	hasRtlm  bool
	hintMu   sync.Mutex
	hint     *hintFace
}

func newFace(f *onefont.Face) *face {
	m := f.Metrics()
	fc := &face{f: f, family: f.Family(), full: f.FullName(), upem: float64(f.UnitsPerEm())}
	switch {
	case m.IsBold && m.IsItalic:
		fc.style = StyleBoldItalic
	case m.IsBold:
		fc.style = StyleBold
	case m.IsItalic:
		fc.style = StyleItalic
	}
	fc.italic = m.IsItalic
	fc.weight = m.Weight
	if fc.weight == 0 {
		fc.weight = 400
		if m.IsBold {
			fc.weight = 700
		}
	}
	fc.metrics = faceMetrics(m)
	// OS/2: ySubscriptXSize at 10, ySubscriptYSize 12, ySubscriptYOffset 16,
	// ySuperscriptXSize 18, ySuperscriptYSize 20, ySuperscriptYOffset 24.
	em := int(m.UnitsPerEm)
	fc.supX, fc.supY, fc.supOff = em*65/100, em*60/100, int(m.SuperscriptYOffset)
	fc.subX, fc.subY, fc.subOff = em*65/100, em*60/100, int(m.SubscriptYOffset)
	if os2 := f.Table(onefont.TagOS2); len(os2) >= 26 {
		s16 := func(o int) int { return int(int16(binary.BigEndian.Uint16(os2[o:]))) }
		fc.subX, fc.subY = s16(10), s16(12)
		fc.supX, fc.supY = s16(18), s16(20)
	}
	fc.outlines = map[onefont.GlyphID]*outline{}
	return fc
}

// faceMetrics converts onefont's metrics to the package's, choosing the typo
// or the hhea set as the font asks.
func faceMetrics(m onefont.Metrics) FontMetrics {
	asc, desc, gap := m.Ascender, m.Descender, m.LineGap
	if m.UseTypoMetrics {
		asc, desc, gap = m.TypoAscent, m.TypoDescent, m.TypoLineGap
	}
	return FontMetrics{
		UnitsPerEm: int(m.UnitsPerEm), Ascender: int(asc), Descender: int(desc), LineGap: int(gap),
		LineHeight:         int(asc - desc + gap),
		UnderlinePosition:  int(m.UnderlinePosition),
		UnderlineThickness: int(m.UnderlineThickness),
		StrikeoutPosition:  int(m.StrikeoutPosition),
		StrikeoutSize:      int(m.StrikeoutSize),
		XHeight:            int(m.XHeight), CapHeight: int(m.CapHeight),
		GlyphCount: m.NumGlyphs,
	}
}

// font is the source of glyphs, advances and outlines: the instance when the
// face is set to a variable design, the face otherwise.
func (fc *face) font() onefont.Font {
	if fc.inst != nil {
		return fc.inst
	}
	return fc.f
}

// glyph returns the glyph for r, or 0 (the missing-glyph box) when the font
// has none.
func (fc *face) glyph(r rune) onefont.GlyphID { return fc.f.GlyphIndex(r) }

// FontFamily is the faces of one family name in a [FontCollection]: at most
// one per [FontStyle].
type FontFamily struct {
	name  string
	faces [4]*face
}

// Name returns the family name: the typographic family (name ID 16) when the
// font has one, otherwise the family name (ID 1).
func (f *FontFamily) Name() string { return f.name }

// Styles lists the styles the family has a face for, in the order
// StyleRegular, StyleBold, StyleItalic, StyleBoldItalic.
func (f *FontFamily) Styles() []FontStyle {
	var s []FontStyle
	for i, fc := range f.faces {
		if fc != nil {
			s = append(s, FontStyle(i))
		}
	}
	return s
}

// HasStyle reports whether the family has a face of exactly this style.
func (f *FontFamily) HasStyle(s FontStyle) bool { return s < 4 && f.faces[s] != nil }

// pick returns the face for a style, or the closest one when it is missing.
// Slant counts before weight, as in CSS font matching; bold and slant are
// never synthesised.
func (f *FontFamily) pick(s FontStyle) *face {
	if s < 4 && f.faces[s] != nil {
		return f.faces[s]
	}
	var best *face
	bestCost := 1 << 30
	for i, fc := range f.faces {
		if fc == nil {
			continue
		}
		cost := 0
		if FontStyle(i).italic() != s.italic() {
			cost += 2
		}
		if FontStyle(i).bold() != s.bold() {
			cost++
		}
		if cost < bestCost {
			best, bestCost = fc, cost
		}
	}
	return best
}

// Font returns the family's face for style at the size in points. A style the
// family lacks gets the closest face (slant first, then weight); bold and
// slant are never synthesised. The size must be positive and finite.
func (f *FontFamily) Font(size float64, style FontStyle) (*Font, error) {
	if !(size > 0) || size > 1e6 {
		return nil, fmt.Errorf("text: font size %v is not a positive number", size)
	}
	if f == nil {
		return nil, fmt.Errorf("%w: no font family", ErrNotFound)
	}
	fc := f.pick(style)
	if fc == nil {
		return nil, fmt.Errorf("%w: family %q has no faces", ErrNotFound, f.name)
	}
	return &Font{family: f, face: fc, size: size}, nil
}

// FontCollection holds the font families loaded into it. The zero value is an
// empty collection. Loading takes memory and CPU proportional to the font; a
// collection is safe for concurrent reads once loaded, but Add and
// AddCollection must not run at the same time as other calls.
type FontCollection struct {
	families []*FontFamily
}

// NewFontCollection returns an empty collection.
func NewFontCollection() *FontCollection { return &FontCollection{} }

// Len returns the number of families.
func (c *FontCollection) Len() int { return len(c.families) }

// Families returns the families in the order they were first added.
func (c *FontCollection) Families() []*FontFamily { return append([]*FontFamily(nil), c.families...) }

// Lookup finds a family by name, ignoring ASCII case.
func (c *FontCollection) Lookup(name string) (*FontFamily, bool) {
	for _, f := range c.families {
		if equalFoldASCII(f.name, name) {
			return f, true
		}
	}
	return nil, false
}

// Family is [FontCollection.Lookup] that reports a missing family as an error
// wrapping [ErrNotFound].
func (c *FontCollection) Family(name string) (*FontFamily, error) {
	if f, ok := c.Lookup(name); ok {
		return f, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrNotFound, name)
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// Add parses a font file (TrueType, OpenType with CFF outlines, WOFF or
// WOFF2) and adds its first face. For a TrueType Collection that is face 0;
// use [FontCollection.AddCollection] for every face. Faces with the family
// name of one already added join that family, replacing a face of the same
// style. The font bytes are used in place and must not change afterwards.
func (c *FontCollection) Add(data []byte) (*FontFamily, error) {
	faces, err := parseFaces(data, false)
	if err != nil {
		return nil, err
	}
	return c.put(faces[0]), nil
}

// AddCollection parses a font file and adds every face of it, returning the
// family of each face in file order. A file with one font adds that font.
func (c *FontCollection) AddCollection(data []byte) ([]*FontFamily, error) {
	faces, err := parseFaces(data, true)
	if err != nil {
		return nil, err
	}
	out := make([]*FontFamily, len(faces))
	for i, f := range faces {
		out[i] = c.put(f)
	}
	return out, nil
}

// AddReader is Add for a font read from r. A reader that is also an
// [io.Seeker] is sized first, so a file over [MaxFontFileBytes] fails without
// being read; any other reader is read up to one byte past the limit.
func (c *FontCollection) AddReader(r io.Reader) (*FontFamily, error) {
	data, err := readFont(r)
	if err != nil {
		return nil, err
	}
	return c.Add(data)
}

// AddCollectionReader is AddCollection for a font read from r, with the limits
// of [FontCollection.AddReader].
func (c *FontCollection) AddCollectionReader(r io.Reader) ([]*FontFamily, error) {
	data, err := readFont(r)
	if err != nil {
		return nil, err
	}
	return c.AddCollection(data)
}

func readFont(r io.Reader) ([]byte, error) {
	if s, ok := r.(io.Seeker); ok {
		cur, err := s.Seek(0, io.SeekCurrent)
		if err == nil {
			end, err := s.Seek(0, io.SeekEnd)
			if err == nil {
				if _, err := s.Seek(cur, io.SeekStart); err != nil {
					return nil, err
				}
				if end-cur > MaxFontFileBytes {
					return nil, fmt.Errorf("%w: file is %d bytes, over the limit of %d", ErrFormat, end-cur, MaxFontFileBytes)
				}
			}
		}
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxFontFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFontFileBytes {
		return nil, fmt.Errorf("%w: file is over the limit of %d bytes", ErrFormat, MaxFontFileBytes)
	}
	return data, nil
}

func (c *FontCollection) put(fc *face) *FontFamily {
	fam, ok := c.Lookup(fc.family)
	if !ok {
		fam = &FontFamily{name: fc.family}
		c.families = append(c.families, fam)
	}
	fam.faces[fc.style] = fc
	return fam
}

// parseFaces reads the first face, or all of them, of a font file.
func parseFaces(data []byte, all bool) ([]*face, error) {
	if len(data) > MaxFontFileBytes {
		return nil, fmt.Errorf("%w: file is over the limit of %d bytes", ErrFormat, MaxFontFileBytes)
	}
	if woff.Is(data) {
		sfnt, err := woff.Unpack(data, woff.Limits{MaxTable: MaxFontFileBytes, MaxTotal: MaxFontFileBytes})
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrFormat, err)
		}
		data = sfnt
	}
	n, err := onefont.NumFaces(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	if n < 1 {
		return nil, fmt.Errorf("%w: no faces", ErrFormat)
	}
	if !all {
		n = 1
	}
	faces := make([]*face, 0, n)
	for i := 0; i < n; i++ {
		f, err := onefont.Parse(data, onefont.WithFace(i))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrFormat, err)
		}
		// A bitmap-only colour font (CBDT or sbix) has no outlines; the caller
		// can still lay it out and take its bitmaps from Table.
		if f.OutlineFormat() == onefont.OutlineNone && !f.HasTable(onefont.MakeTag("CBDT")) && !f.HasTable(onefont.MakeTag("sbix")) {
			return nil, fmt.Errorf("%w: no outlines", ErrFormat)
		}
		faces = append(faces, newFace(f))
	}
	return faces, nil
}

// Font is a face of a family at a size in points. Pixels are points times the
// layout's DPI over 72, so at the default 72 DPI a size is the pixel height of
// the em square. A Font is immutable and safe for concurrent use.
type Font struct {
	family *FontFamily
	face   *face
	size   float64
}

// Family returns the family the font belongs to.
func (f *Font) Family() *FontFamily { return f.family }

// Style returns the style of the face in use, which can differ from the one
// asked for when the family lacked it.
func (f *Font) Style() FontStyle { return f.face.style }

// Size returns the size in points.
func (f *Font) Size() float64 { return f.size }

// Name returns the face's full name (name ID 4).
func (f *Font) Name() string { return f.face.full }

// WithSize returns the same face at another size.
func (f *Font) WithSize(size float64) (*Font, error) {
	if !(size > 0) || size > 1e6 {
		return nil, fmt.Errorf("text: font size %v is not a positive number", size)
	}
	return &Font{family: f.family, face: f.face, size: size}, nil
}

// Metrics returns the face's metrics in design units.
func (f *Font) Metrics() FontMetrics { return f.face.metrics }

// Weight returns the OS/2 weight class (400 when the face has none).
func (f *Font) Weight() int { return f.face.weight }

// IsItalic reports whether the face is italic or oblique.
func (f *Font) IsItalic() bool { return f.face.italic }

// SuperscriptRaise returns the OS/2 recommended superscript offset in pixels
// at the font's size and 72 DPI.
func (f *Font) SuperscriptRaise() float64 { return float64(f.face.supOff) * f.size / f.face.upem }

// SubscriptDrop returns the OS/2 recommended subscript offset in pixels at the
// font's size and 72 DPI.
func (f *Font) SubscriptDrop() float64 { return float64(f.face.subOff) * f.size / f.face.upem }

// HasGlyph reports whether the font's character map has a glyph for r.
func (f *Font) HasGlyph(r rune) bool { return f.face.glyph(r) != 0 }

// Advance returns the horizontal advance of r in pixels at 72 DPI, without
// kerning. A character the font lacks has the advance of the missing-glyph box.
func (f *Font) Advance(r rune) float64 {
	g := f.face.glyph(r)
	return float64(f.face.font().Advance(g)) * f.size / f.face.upem
}

// GlyphOutline returns the outline of r as a path in pixels at the font's size
// and 72 DPI, y down, with the pen at the origin. A character the font lacks
// gets the missing-glyph box.
func (f *Font) GlyphOutline(r rune) (oneimage.Path, error) {
	var g gpath
	gid := f.face.glyph(r)
	sc := f.size / f.face.upem
	g.addGlyph(f.face.glyphOutline(gid).segs, affine64{a: sc, d: -sc})
	return g.toPath()
}

// Table returns the bytes of the font's sfnt table with the four-letter tag,
// or nil when it has none. The slice is shared with the font: do not change it.
func (f *Font) Table(tag string) []byte {
	if len(tag) != 4 {
		return nil
	}
	return f.face.f.Table(onefont.MakeTag(tag))
}

// HasColorGlyph reports whether r has COLR layers (version 0) or a paint graph
// (version 1) in the font.
func (f *Font) HasColorGlyph(r rune) bool {
	t := f.face.colorTable()
	return t != nil && t.has(f.face.glyph(r))
}

// ColorPaletteCount returns the number of CPAL palettes, 0 for a font without
// colour glyphs.
func (f *Font) ColorPaletteCount() int {
	if t := f.face.colorTable(); t != nil {
		return t.numPalettes
	}
	return 0
}

// Axis is one design axis of a variable font (OpenType fvar). Values are on
// the scale the font's designer chose, such as 100 to 900 for weight.
type Axis struct {
	// Tag is the four-letter axis tag: "wght", "wdth", "slnt", "opsz", "ital"
	// or a custom one.
	Tag string
	// Min, Default and Max bound the axis; Default lies within them.
	Min, Default, Max float64
}

// Variation sets one axis to a value on the axis's own scale.
type Variation struct {
	// Tag is the four-letter axis tag ("wght", "wdth").
	Tag string
	// Value is the setting, clamped to the axis's range.
	Value float64
}

// Axes lists the variation axes of the font in fvar order. A font that is not
// variable has none.
func (f *Font) Axes() []Axis {
	ax := f.face.f.Axes()
	if len(ax) == 0 {
		return nil
	}
	out := make([]Axis, len(ax))
	for i, a := range ax {
		out[i] = Axis{Tag: a.Tag.String(), Min: float64(a.Min), Default: float64(a.Default), Max: float64(a.Max)}
	}
	return out
}

// WithVariations returns the font at the design the variations name: each
// value is clamped to its axis, axes not named keep their default, and a tag
// the font has no axis for is ignored. A font that is not variable is returned
// as it is. Glyphs, advances, metrics and shaping follow the design; hinting
// does not (a variable design is never hinted). The result has the same
// family, style and size as f.
func (f *Font) WithVariations(vars ...Variation) (*Font, error) {
	if len(f.face.f.Axes()) == 0 {
		return f, nil
	}
	ov := make([]onefont.Variation, 0, len(vars))
	for _, v := range vars {
		if len(v.Tag) != 4 || math.IsNaN(v.Value) || math.IsInf(v.Value, 0) {
			continue
		}
		ov = append(ov, onefont.Variation{Tag: onefont.MakeTag(v.Tag), Value: float32(v.Value)})
	}
	inst, err := f.face.f.Instance(ov...)
	if err != nil {
		return nil, fmt.Errorf("%w: variation: %v", ErrFormat, err)
	}
	nf := &face{
		f: f.face.f, inst: inst, family: f.face.family, style: f.face.style, full: f.face.full, upem: f.face.upem,
		weight: f.face.weight, italic: f.face.italic,
		supX: f.face.supX, supY: f.face.supY, supOff: f.face.supOff,
		subX: f.face.subX, subY: f.face.subY, subOff: f.face.subOff,
		outlines: map[onefont.GlyphID]*outline{},
	}
	nf.metrics = faceMetrics(inst.Metrics())
	return &Font{family: f.family, face: nf, size: f.size}, nil
}
