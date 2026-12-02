package text

import "recursiveai.org/go/oneimage"

// Size is a width and height in pixels.
type Size struct {
	// Width and Height are in pixels.
	Width, Height float64
}

// Box is a box in pixels: its top-left corner and size. The standard library has
// no float rectangle (image.Rectangle is integer), and a text box is naturally
// corner plus size rather than two corners, so text has its own.
type Box struct {
	// X and Y are the top-left corner and Width and Height the size, in pixels
	// with y down.
	X, Y, Width, Height float64
}

// HorizontalAlignment places the text block horizontally on the origin: the
// block's left edge, centre or right edge. It ignores the text direction.
type HorizontalAlignment uint8

// Horizontal alignments.
const (
	AlignLeft HorizontalAlignment = iota
	AlignCenter
	AlignRight
)

// VerticalAlignment places the block (lines times pitch tall) on the origin.
type VerticalAlignment uint8

// Vertical alignments.
const (
	AlignTop VerticalAlignment = iota
	AlignMiddle
	AlignBottom
)

// Alignment aligns each line inside the block. AlignStart and AlignEnd follow the
// paragraph direction: the start of a right-to-left paragraph is its right
// edge. Centre and End use the slack against the wrapping length, or against
// the widest line when there is none.
type Alignment uint8

// Line alignments. AlignLineCenter is not AlignCenter, which places the whole
// block ([HorizontalAlignment]).
const (
	AlignStart Alignment = iota
	AlignLineCenter
	AlignEnd
)

// Justification stretches lines to the wrapping length. Every line with
// something to widen is stretched, the last one included.
type Justification uint8

// Justifications.
const (
	JustifyNone Justification = iota
	// JustifyInterWord widens every space (U+0020 and U+00A0, not tabs).
	JustifyInterWord
	// JustifyInterCharacter widens after every cluster but the last.
	JustifyInterCharacter
)

// WordBreaking decides where wrapped lines may end; it needs a wrapping length.
type WordBreaking uint8

// Word breaking modes.
const (
	// BreakStandard ends lines only at UAX #14 opportunities; a word longer
	// than the line keeps its own line and overflows.
	BreakStandard WordBreaking = iota
	// BreakAll allows a break between any two clusters (not before white
	// space), so lines fill to the length.
	BreakAll
	// BreakKeepAll is BreakStandard without opportunities right after an East
	// Asian wide or fullwidth character, so CJK text breaks only at spaces.
	BreakKeepAll
	// BreakWord is BreakStandard, except that a word that does not fit on a
	// line of its own is broken between clusters (CSS overflow-wrap).
	BreakWord
)

// Direction is the base direction of the paragraphs.
type Direction uint8

// Directions.
const (
	// DirectionAuto takes each paragraph's direction from its first strong
	// character, falling back to left to right.
	DirectionAuto Direction = iota
	DirectionLTR
	DirectionRTL
)

// LayoutMode chooses horizontal lines or vertical columns.
type LayoutMode uint8

// Layout modes.
const (
	// HorizontalTopBottom stacks lines downward from the origin.
	HorizontalTopBottom LayoutMode = iota
	// HorizontalBottomTop stacks lines upward; each line still reads left to right.
	HorizontalBottomTop
	// VerticalLeftRight sets columns, stacked to the right, with every
	// character upright.
	VerticalLeftRight
	// VerticalRightLeft is VerticalLeftRight with columns stacked to the left.
	VerticalRightLeft
	// VerticalMixedLeftRight stands the characters UAX #50 calls upright
	// and turns the others a quarter turn clockwise; columns go right.
	VerticalMixedLeftRight
	// VerticalMixedRightLeft is VerticalMixedLeftRight with columns going left.
	VerticalMixedRightLeft
)

func (m LayoutMode) vertical() bool { return m >= VerticalLeftRight }
func (m LayoutMode) mixed() bool    { return m == VerticalMixedLeftRight || m == VerticalMixedRightLeft }
func (m LayoutMode) leftward() bool { return m == VerticalRightLeft || m == VerticalMixedRightLeft }

// Kerning switches the font's kern feature.
type Kerning uint8

// Kerning modes.
const (
	KerningNormal Kerning = iota
	KerningNone
)

// Hinting selects TrueType grid fitting of drawn outlines.
type Hinting uint8

// Hinting modes.
const (
	// HintingNone draws the design outlines (the default).
	HintingNone Hinting = iota
	// HintingStandard runs the font's instructions at the drawing size in
	// the backward-compatible mode: only y positions move. Layout, advances
	// and measuring never depend on it.
	HintingStandard
)

// ColorFonts selects colour glyph painting.
type ColorFonts uint8

// Colour font modes.
const (
	// ColorFontsCOLR paints COLR version 0 and 1 glyphs in colour (the default).
	ColorFontsCOLR ColorFonts = iota
	// ColorFontsNone draws every glyph as a plain outline.
	ColorFontsNone
)

// Feature is an OpenType feature setting: a four-letter tag and a value. Value
// 0 switches the feature off, 1 on, larger values pick alternates.
type Feature struct {
	// Tag is the four-letter feature tag ("liga", "smcp").
	Tag string
	// Value is 0 for off, 1 for on, or the alternate to pick.
	Value uint32
}

// FeatureOn is the setting that switches the feature with the given tag on.
func FeatureOn(tag string) Feature { return Feature{tag, 1} }

// FeatureOff is the setting that switches the feature with the given tag off.
func FeatureOff(tag string) Feature { return Feature{tag, 0} }

// Attributes shift and scale a run.
type Attributes uint8

// Run attributes.
const (
	AttrNone Attributes = iota
	// AttrSuperscript scales the run by the font's OS/2 superscript size and
	// raises its baseline by the recommended offset.
	AttrSuperscript
	// AttrSubscript is the same, lowered.
	AttrSubscript
)

// Decorations are lines drawn with a run.
type Decorations uint8

// Decoration bits.
const (
	Underline Decorations = 1 << iota
	Strikeout
	Overline
)

// Run gives the part of the text from Start to End (byte offsets, End
// exclusive) its own look. Where runs overlap, the last one in the list wins
// for each character.
type Run struct {
	// Start and End are the byte range of the run in the text, End exclusive.
	Start, End int
	// Font replaces Options.Font for the run (any family, style or size).
	Font *Font
	// Attributes shift and scale the run; the default is none.
	Attributes Attributes
	// Decorations are the lines drawn with the run; the default is none.
	Decorations Decorations
	// Brush and Pen replace the paint of the draw call for the run's glyphs
	// and for the decorations drawn as filled rectangles; nil keeps the
	// call's own.
	Brush oneimage.Brush
	// Pen outlines the run's glyphs; see Brush.
	Pen *oneimage.Pen
	// UnderlinePen, StrikeoutPen and OverlinePen stroke that decoration as a
	// line with the pen (its width is the thickness) instead of filling a
	// rectangle.
	UnderlinePen, StrikeoutPen, OverlinePen *oneimage.Pen
}

// NoTab is the [Options.TabWidth] that gives tabs no width.
const NoTab = -1

// Options say how a text is laid out. The zero value of every field except
// Font is a usable default; Font is required.
//
// [Measure], [Draw] and the other layout calls read Options while they run and
// keep nothing of it afterwards, so one value can be changed and reused between
// calls; it must not change during one.
type Options struct {
	// Font is the font of the text, at its own size in points. Required.
	Font *Font
	// Origin is where the block is placed; see the alignments.
	Origin oneimage.Vec2
	// DPI scales point sizes to pixels: pixels = points * DPI / 72. Zero means 72.
	DPI float64
	// WrappingLength wraps lines at this many pixels (a vertical mode: columns
	// this tall). Zero or less means no wrapping.
	WrappingLength float64
	// LineSpacing multiplies the line pitch, which is the size in pixels (one
	// em) at 1. Zero means 1.
	LineSpacing float64
	// TabWidth is how many space widths a tab advances. Zero means 4 (the
	// zero value is the default); a negative value, conventionally [NoTab],
	// makes tabs advance by nothing.
	TabWidth float64
	// HorizontalAlignment places the block on Origin; the default is AlignLeft.
	HorizontalAlignment HorizontalAlignment
	// VerticalAlignment places the block on Origin; the default is AlignTop.
	VerticalAlignment VerticalAlignment
	// Alignment aligns each line in the block; the default is AlignStart.
	Alignment Alignment
	// Justification stretches lines to WrappingLength; the default is none.
	Justification Justification
	// WordBreaking decides where wrapped lines end; the default is BreakStandard.
	WordBreaking WordBreaking
	// Direction is the base direction of paragraphs; the default is DirectionAuto.
	Direction Direction
	// LayoutMode chooses lines or columns; the default is HorizontalTopBottom.
	LayoutMode LayoutMode
	// Kerning switches the font's kern feature; the default is KerningNormal.
	Kerning Kerning
	// Features are applied in order on top of the script's defaults; later
	// settings of a tag replace earlier ones. An explicit "kern" wins over Kerning.
	Features []Feature
	// Language is a BCP 47 tag ("tr") or an OpenType language tag in capitals.
	Language string
	// Hinting selects grid fitting of drawn outlines; the default is none.
	Hinting Hinting
	// ColorFonts defaults to painting COLR glyphs; layout and outlines ignore it.
	ColorFonts ColorFonts
	// Palette selects the CPAL palette; an index past the last one selects 0.
	Palette int
	// Fallback families are tried in order, per grapheme cluster, for
	// characters the run's font cannot map. At most MaxFallbackFamilies.
	Fallback []*FontFamily
	// Runs style parts of the text; at most MaxRuns.
	Runs []Run
	// Path, when it has length, lays the text along its first contour.
	Path *oneimage.Path
}

// Clone returns a copy that shares nothing mutable with o.
func (o *Options) Clone() *Options {
	c := *o
	c.Features = append([]Feature(nil), o.Features...)
	c.Fallback = append([]*FontFamily(nil), o.Fallback...)
	c.Runs = append([]Run(nil), o.Runs...)
	if o.Path != nil {
		p := *o.Path
		c.Path = &p
	}
	return &c
}

// LineMetrics describe one laid-out line (one column in a vertical mode).
type LineMetrics struct {
	// Start and Length are the line's byte range in the text, in logical
	// order, trailing spaces included, the line break character excluded.
	Start, Length int
	// Advance is the line's width without trailing spaces, justification
	// included.
	Advance float64
	// Ascender and Descender split the line pitch at the baseline.
	Ascender, Descender float64
	// Baseline is the y of the baseline (x of the column centre in a vertical mode).
	Baseline float64
	// Left is the x of the line's left edge (y of the top of a column).
	Left float64
	// LineHeight is the line pitch.
	LineHeight float64
}

// Metrics is the result of measuring a text.
type Metrics struct {
	// Advance is the widest line without trailing spaces times the lines
	// times the pitch; it does not depend on origin or alignment.
	Advance Size
	// Bounds is the ink: exact curve extents, positioned.
	Bounds Box
	// LineCount is the number of lines (or columns) laid out.
	LineCount int
	// Lines holds the metrics of each line, in order; len(Lines) == LineCount.
	Lines []LineMetrics
}

// CharacterBox is the box of one character (grapheme cluster, or the
// ligature it is part of).
type CharacterBox struct {
	// Index is the byte offset of the cluster's first code point and
	// CodePoint that code point.
	Index int
	// CodePoint is the first code point of the cluster.
	CodePoint rune
	// Line is the zero-based index of the line (or column) holding the cluster.
	Line int
	// Bounds is the advance box (pen position by line pitch) and Ink the box
	// of the glyph outlines, zero when there are none.
	Bounds Box
	// Ink is the box of the glyph outlines; see Bounds.
	Ink Box
}
