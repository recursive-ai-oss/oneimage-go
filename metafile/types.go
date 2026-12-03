package metafile

import (
	"image/color"
	"strconv"

	"recursiveai.org/go/oneimage"
)

// Kind says which family a file belongs to.
type Kind uint8

// The file kinds.
const (
	KindEMF Kind = iota
	KindWMF
)

// String is "emf" or "wmf".
func (k Kind) String() string {
	switch k {
	case KindEMF:
		return "emf"
	case KindWMF:
		return "wmf"
	}
	return "Kind(" + strconv.Itoa(int(k)) + ")"
}

// Info describes a metafile from its header alone.
type Info struct {
	// Kind is KindEMF or KindWMF.
	Kind Kind
	// DeviceBounds is the inclusive bounds of the picture in device units
	// (EMF header Bounds); for WMF the placeable bounding box.
	DeviceBounds Rect
	// Frame is the picture frame in 0.01 mm (EMF header Frame); for WMF the
	// bounding box scaled to the same unit.
	Frame Rect
	// DeviceWidth and DeviceHeight are the reference device size in pixels;
	// DeviceWidthMM and DeviceHeightMM the same device in millimetres.
	DeviceWidth, DeviceHeight int
	// DeviceWidth and DeviceHeight are the reference device size in pixels; DeviceWidthMM and DeviceHeightMM the same device in millimetres.
	DeviceWidthMM, DeviceHeightMM float64
	// PictureRectangle is the part of device space the picture occupies: the
	// frame converted to reference-device pixels. Width and Height of the
	// natural picture come from it.
	PictureRectangle Rect
	// Description is the EMF header description (both strings joined with a
	// NUL replaced by a space); empty when there is none.
	Description string
	// RecordCount is the number of records the header declares.
	RecordCount int
	// HasEMFPlus reports an EMF+ header record; IsEMFPlusOnly that the file
	// carries nothing GDI can draw.
	HasEMFPlus, IsEMFPlusOnly bool
}

// Width is the natural width of the picture in pixels.
func (i Info) Width() float64 { return i.PictureRectangle.Width() }

// Height is the natural height of the picture in pixels.
func (i Info) Height() float64 { return i.PictureRectangle.Height() }

// Command is one step of the device-independent drawing stream. The concrete
// types are [BeginPicture], [Save], [Restore], [SetTransform], [Clip],
// [OffsetClip], [FillPath], [StrokePath], [Blit], [GradientFill], [DrawText],
// [Comment], [Clear], [RenderingHints], [DrawString], [DrawGlyphs],
// [DrawImage] and [Diagnostic]; switch on the type to read one.
type Command interface {
	// Name is the language-neutral command name ("fill-path", ...).
	Name() string
	// RecordIndex is the index of the source record: the EMF header is 0, the
	// first WMF record is 0, an EMF+ record carries the index of the
	// EMR_COMMENT that holds it, and the picture's own command -1.
	RecordIndex() int
}

// Base carries the record index every command has.
type Base struct {
	// Record is the index of the source record; see [Command.RecordIndex].
	Record int
}

// RecordIndex implements [Command].
func (b Base) RecordIndex() int { return b.Record }

// BeginPicture is always the first command.
type BeginPicture struct {
	Base
	// Info is the header's facts.
	Info Info
}

// Save pushes the (transform, clip) pair.
type Save struct{ Base }

// Restore pops the pair a [Save] pushed.
type Restore struct{ Base }

// SetTransform sets the map from logical coordinates to picture device
// units; mapping mode, window and viewport and world transforms are all
// folded into it.
type SetTransform struct {
	Base
	// Transform maps logical coordinates to picture device units.
	Transform Matrix
}

// ClipMode says how a [Clip] combines with the current clip.
type ClipMode uint8

// The clip modes.
const (
	ClipReset ClipMode = iota
	ClipReplace
	ClipIntersect
	ClipExclude
	ClipUnion
	ClipXor
)

// FillRule is the winding rule of a fill; it is [oneimage.FillRule], whose
// values mean the same here.
type FillRule = oneimage.FillRule

// The fill rules.
const (
	// NonZero encloses points whose winding number is not zero.
	NonZero = oneimage.FillNonZero
	// EvenOdd encloses points a ray from outside crosses an odd number of times.
	EvenOdd = oneimage.FillEvenOdd
)

// Clip combines a shape, in picture device units, with the current clip.
type Clip struct {
	Base
	// Mode says how Path combines with the current clip.
	Mode ClipMode
	// Path is the clip shape in picture device units.
	Path Outline
	// Rule is the winding rule of Path.
	Rule FillRule
}

// OffsetClip moves the current clip by Delta device units.
type OffsetClip struct {
	Base
	// Delta is the offset in picture device units.
	Delta Point
}

// MixMode is a binary raster operation (R2_*): how a pen or brush combines
// with the destination.
type MixMode uint8

// The binary raster operations, with GDI's numbers.
const (
	MixBlack MixMode = iota + 1
	MixNotMergePen
	MixMaskNotPen
	MixNotCopyPen
	MixMaskPenNot
	MixNot
	MixXorPen
	MixNotMaskPen
	MixMaskPen
	MixNotXorPen
	MixNop
	MixMergeNotPen
	MixCopyPen
	MixMergePenNot
	MixMergePen
	MixWhite
)

// FillPath fills a path in logical units.
type FillPath struct {
	Base
	// Path is the shape to fill, in logical units.
	Path Outline
	// Rule is the winding rule of Path.
	Rule FillRule
	// Paint is what fills the shape.
	Paint Paint
	// Mix says how the paint combines with the destination; 0 and [MixCopyPen] replace it.
	Mix MixMode
}

// LineCap is the shape of a stroke's ends.
type LineCap uint8

// The line caps.
const (
	CapRound LineCap = iota
	CapSquare
	CapFlat
)

// LineJoin is the shape of a stroke's corners.
type LineJoin uint8

// The line joins.
const (
	JoinRound LineJoin = iota
	JoinBevel
	JoinMiter
)

// PenAlignment says on which side of the path a GDI+ pen draws.
type PenAlignment uint8

// The pen alignments.
const (
	AlignCenter PenAlignment = iota
	AlignInset
)

// PlusPenData is what an EMF+ pen adds to a [PenSpec].
type PlusPenData struct {
	// DashOffset is the distance into the dash pattern at which the line starts, in pen widths.
	DashOffset float64
	// DashCap is the shape of the ends of each dash.
	DashCap LineCap
	// Alignment says on which side of the path the pen draws.
	Alignment PenAlignment
	// StartCap and EndCap are the EMF+ line cap codes of the line's two ends (0 flat, 1 square, 2 round, 3 triangle, and the anchor caps from 0x10).
	StartCap, EndCap int
	// Compound lists the start and end of each compound line part as fractions of the pen width.
	Compound []float32
	// Transform is the pen's own transform, or nil.
	Transform *Matrix
}

// PenSpec is a resolved pen.
type PenSpec struct {
	// Width is in logical units; a cosmetic pen is one device pixel.
	Width float64
	// IsCosmetic reports a cosmetic pen: one device pixel wide whatever Width says.
	IsCosmetic bool
	// Color is the stroke colour, used when Paint is nil.
	Color color.NRGBA
	// Cap is the shape of the ends of open lines.
	Cap LineCap
	// Join is the shape of corners.
	Join LineJoin
	// MiterLimit is the longest miter, as a multiple of half the width.
	MiterLimit float64
	// Dashes are on/off lengths in logical units (pen widths for geometric
	// preset styles are already multiplied out); nil for a solid pen.
	Dashes []float64
	// GapColor is what shows between dashes (the opaque background colour),
	// nil when the gaps are transparent.
	GapColor *color.NRGBA
	// Paint, when not nil, paints the stroke instead of Color.
	Paint Paint
	// IsInsideFrame reports a pen that draws inside the shape's frame (PS_INSIDEFRAME).
	IsInsideFrame bool
	// Plus is set for EMF+ pens.
	Plus *PlusPenData
}

// StrokePath strokes a path in logical units.
type StrokePath struct {
	Base
	// Path is the shape to stroke, in logical units.
	Path Outline
	// Pen is the resolved pen.
	Pen PenSpec
	// Mix says how the stroke combines with the destination; 0 and [MixCopyPen] replace it.
	Mix MixMode
}

// BlitKind says how a [Blit] combines source and destination.
type BlitKind uint8

// The blit kinds.
const (
	BlitRaster BlitKind = iota
	BlitAlphaBlend
	BlitTransparentColor
)

// StretchMode is GDI's stretch mode for shrinking bitmaps.
type StretchMode uint8

// The stretch modes, with GDI's numbers.
const (
	StretchBlackOnWhite StretchMode = iota + 1
	StretchWhiteOnBlack
	StretchColorOnColor
	StretchHalftone
)

// Blit draws a bitmap (or a pattern when Bitmap is nil) into a
// parallelogram, with a ternary raster operation.
type Blit struct {
	Base
	// Bitmap is the source picture; nil means the Paint pattern.
	Bitmap *DIB
	// Source is the rectangle of the bitmap in pixels.
	Source Rect
	// DestTopLeft, DestTopRight and DestBottomLeft place the source rectangle.
	DestTopLeft, DestTopRight, DestBottomLeft Point
	// Rop is the ternary raster operation (SRCCOPY = 0x00CC0020).
	Rop uint32
	// Paint is the brush a raster operation uses as its pattern.
	Paint Paint
	// Stretch is the stretch mode in force.
	Stretch StretchMode
	// Kind says how source and destination combine.
	Kind BlitKind
	// ConstantAlpha and UsePerPixelAlpha apply to BlitAlphaBlend.
	ConstantAlpha uint8
	// ConstantAlpha and UsePerPixelAlpha apply to BlitAlphaBlend: the constant alpha, 0 to 255, and whether the source's own alpha counts.
	UsePerPixelAlpha bool
	// TransparentColor applies to BlitTransparentColor.
	TransparentColor color.NRGBA
	// Mask is a monochrome mask (MaskBlt) placed at MaskOrigin.
	Mask *DIB
	// MaskOrigin is where Mask starts, in mask pixels.
	MaskOrigin Point
	// TextColor and BackgroundColor colour 1-bit sources.
	TextColor, BackgroundColor color.NRGBA
}

// GradientVertex is a vertex of a [GradientFill].
type GradientVertex struct {
	// Position is the vertex position in logical units.
	Position Point
	// Color is the vertex colour.
	Color color.NRGBA
}

// GradientMode is how a [GradientFill] reads its indices.
type GradientMode uint8

// The gradient modes.
const (
	GradientHorizontal GradientMode = iota
	GradientVertical
	GradientTriangle
)

// GradientFill is GDI's GradientFill: pairs of vertex indices for the
// rectangle modes, triples for triangles.
type GradientFill struct {
	Base
	// Vertices are the points the indices refer to.
	Vertices []GradientVertex
	// Indices are pairs of vertex indices for the rectangle modes and triples for triangles.
	Indices []int
	// Mode says how Indices are read.
	Mode GradientMode
}

// TextHAlign is the horizontal text alignment.
type TextHAlign uint8

// The horizontal alignments.
const (
	TextLeft TextHAlign = iota
	TextCenter
	TextRight
)

// TextVAlign is the vertical text alignment.
type TextVAlign uint8

// The vertical alignments.
const (
	TextTop TextVAlign = iota
	TextBaseline
	TextBottom
)

// FontSpec is a resolved font. Fonts are not looked up here; the renderer
// chooses the face.
type FontSpec struct {
	// FaceName is the requested face name; the renderer looks it up.
	FaceName string
	// Height is the character height in logical units (negative: em height).
	Height, Width float64
	// Weight is the CSS-like weight, 400 normal and 700 bold; 0 means the default.
	Weight int
	// Italic, Underline and StrikeOut are the font's style flags.
	Italic, Underline, StrikeOut bool
	// Escapement and Orientation are in tenths of a degree.
	Escapement, Orientation int
	// CharSet is GDI's character set number and PitchAndFamily its pitch and family flags; both help choose a substitute face.
	CharSet, PitchAndFamily int
	// Quality is GDI's output quality number.
	Quality int
}

// DrawText is a GDI text record: UTF-16 text decoded to a string, its font
// and colour, alignment, per-character advances when the record has them,
// and the opaque or clipped rectangle.
type DrawText struct {
	Base
	// Text is the string drawn.
	Text string
	// IsGlyphIndices reports that Text holds glyph indices of the font rather than characters.
	IsGlyphIndices bool
	// Origin is the reference point in logical units.
	Origin Point
	// Horizontal is the horizontal alignment of Origin to the text.
	Horizontal TextHAlign
	// Vertical is the vertical alignment of Origin to the text.
	Vertical TextVAlign
	// Font is the resolved font.
	Font FontSpec
	// Color is the text colour.
	Color color.NRGBA
	// Advances are the per-character advances in logical units, or nil when the record has none.
	Advances []float64
	// Background is the colour drawn behind the text, or nil for a transparent one.
	Background *color.NRGBA
	// OpaqueRectangle is filled with OpaqueColor before the text is drawn, in logical units; nil for none.
	OpaqueRectangle *Rect
	// OpaqueColor is the fill colour of OpaqueRectangle.
	OpaqueColor color.NRGBA
	// ClipRectangle clips the text, in logical units; nil for none.
	ClipRectangle *Rect
	// RightToLeft reports right-to-left reading order.
	RightToLeft bool
	// CharacterExtra is the extra space after each character, in logical units.
	CharacterExtra float64
	// BreakExtra is the extra space for the break characters, in total, in logical units.
	BreakExtra float64
	// BreakCount is the number of break characters BreakExtra spreads over.
	BreakCount int
}

// CommentKind classifies a metafile comment.
type CommentKind uint8

// The comment kinds.
const (
	CommentGeneric CommentKind = iota
	CommentEMFPlus
	CommentSpool
	CommentPublic
)

// Comment is a comment record's data (EMF+ records are interpreted and do not
// appear as comments).
type Comment struct {
	Base
	// Kind classifies the comment.
	Kind CommentKind
	// Data is the comment's payload as stored.
	Data []byte
}

// Clear fills the whole surface with a colour (GDI+ Clear).
type Clear struct {
	Base
	// Color is the fill colour.
	Color color.NRGBA
}

// ImageInterpolation is the sampling used when an image is scaled.
type ImageInterpolation uint8

// The interpolation modes.
const (
	InterpNearest ImageInterpolation = iota
	InterpBilinear
)

// RenderingHints is the whole GDI+ quality state after one of its records.
type RenderingHints struct {
	Base
	// Smoothing, SourceCopy and PixelOffsetHalf are the GDI+ anti-aliasing, source-copy compositing and half-pixel offset settings.
	Smoothing, SourceCopy, PixelOffsetHalf bool
	// Interpolation is the image sampling in force.
	Interpolation ImageInterpolation
	// TextHint is the EMF+ text rendering hint and TextContrast the gamma setting, as stored.
	TextHint, TextContrast int
	// CompositingQuality is the EMF+ compositing quality, as stored.
	CompositingQuality int
	// RenderingOrigin is the origin of dithering and hatch patterns, in device units.
	RenderingOrigin Point
}

// StringFormatSpec is a resolved GDI+ string format.
type StringFormatSpec struct {
	// Alignment and LineAlignment place the text along and across a line (0 near, 1 centre, 2 far).
	Alignment, LineAlignment int
	// NoWrap, Vertical, RightToLeft and NoClip are the string format flags: no line wrapping, vertical lines, right-to-left reading order and no clipping to the layout rectangle.
	NoWrap, Vertical, RightToLeft, NoClip bool
	// Trimming is the EMF+ trimming code as stored.
	Trimming int
	// HasFormat is false for a string drawn without a format; the margins are
	// then the GDI+ defaults.
	HasFormat bool
	// LeadingMargin and TrailingMargin are the margins at the start and end of a line, in em.
	LeadingMargin, TrailingMargin float64
}

// DrawString is a GDI+ string in a layout rectangle.
type DrawString struct {
	Base
	// Text is the string drawn.
	Text string
	// Font is the resolved font.
	Font FontSpec
	// Layout is the layout rectangle in logical units.
	Layout Rect
	// Format is the resolved string format.
	Format StringFormatSpec
	// Paint fills the glyphs.
	Paint Paint
}

// DrawGlyphs is a GDI+ driver string: text with a position per character.
type DrawGlyphs struct {
	Base
	// Text is the string drawn, one character per position.
	Text string
	// IsGlyphIndices reports that Text holds glyph indices of the font rather than characters.
	IsGlyphIndices bool
	// Positions are the character positions relative to Origin, or nil to advance by the font's widths.
	Positions []Point
	// Origin is the position of the first character in logical units.
	Origin Point
	// Font is the resolved font.
	Font FontSpec
	// Paint fills the glyphs.
	Paint Paint
	// Vertical reports vertical text.
	Vertical bool
	// Transform applies to the glyph positions, or nil.
	Transform *Matrix
}

// Bitmap is a decoded picture: NRGBA, top row first.
type Bitmap struct {
	// Width and Height are the size in pixels.
	Width, Height int
	// Pixels holds Width*Height*4 bytes of NRGBA.
	Pixels []byte
}

// EdgeWrap says what an image or texture does outside its bounds.
type EdgeWrap uint8

// The wrap modes.
const (
	WrapTile EdgeWrap = iota
	WrapTileFlipX
	WrapTileFlipY
	WrapTileFlipXY
	WrapClamp
)

// DrawImage draws an image into a parallelogram.
type DrawImage struct {
	Base
	// Bitmap is the picture to draw.
	Bitmap *Bitmap
	// Source is the part of the bitmap drawn, in pixels.
	Source Rect
	// DestTopLeft, DestTopRight and DestBottomLeft place the source rectangle in logical units.
	DestTopLeft, DestTopRight, DestBottomLeft Point
	// Interpolation is the sampling used when the image is scaled.
	Interpolation ImageInterpolation
	// Wrap says what the image does outside its bounds.
	Wrap EdgeWrap
	// ClampColor is the colour outside the bounds for WrapClamp.
	ClampColor color.NRGBA
	// Opacity is the image opacity, 0 to 1.
	Opacity float64
}

// Severity ranks a [Diagnostic].
type Severity uint8

// The severities.
const (
	SeverityInfo Severity = iota
	SeverityWarning
	SeverityError
)

// String is "info", "warning" or "error".
func (s Severity) String() string {
	if int(s) < len(severityNames) {
		return severityNames[s]
	}
	return "Severity(" + strconv.Itoa(int(s)) + ")"
}

var severityNames = [...]string{"info", "warning", "error"}

// Diagnostic reports something the interpreter skipped or could not honour.
type Diagnostic struct {
	Base
	// Severity ranks the diagnostic.
	Severity Severity
	// Message says what was skipped and why, in plain words.
	Message string
	// RecordType is the type number of the source record (EMF record type,
	// WMF function number, EMF+ record type).
	RecordType int
}

// Name implementations.

// Name implements [Command].
func (BeginPicture) Name() string { return "begin-picture" }

// Name implements [Command].
func (Save) Name() string { return "save" }

// Name implements [Command].
func (Restore) Name() string { return "restore" }

// Name implements [Command].
func (SetTransform) Name() string { return "set-transform" }

// Name implements [Command].
func (Clip) Name() string { return "clip" }

// Name implements [Command].
func (OffsetClip) Name() string { return "offset-clip" }

// Name implements [Command].
func (FillPath) Name() string { return "fill-path" }

// Name implements [Command].
func (StrokePath) Name() string { return "stroke-path" }

// Name implements [Command].
func (Blit) Name() string { return "blit" }

// Name implements [Command].
func (GradientFill) Name() string { return "gradient-fill" }

// Name implements [Command].
func (DrawText) Name() string { return "draw-text" }

// Name implements [Command].
func (Comment) Name() string { return "comment" }

// Name implements [Command].
func (Clear) Name() string { return "clear" }

// Name implements [Command].
func (RenderingHints) Name() string { return "rendering-hints" }

// Name implements [Command].
func (DrawString) Name() string { return "draw-string" }

// Name implements [Command].
func (DrawGlyphs) Name() string { return "draw-glyphs" }

// Name implements [Command].
func (DrawImage) Name() string { return "draw-image" }

// Name implements [Command].
func (Diagnostic) Name() string { return "diagnostic" }

// Paint is a resolved fill source: [SolidPaint], [HatchPaint],
// [StyleHatchPaint], [PatternPaint], [TexturePaint], [LinearGradientPaint]
// or [PathGradientPaint].
type Paint interface {
	// PaintType is the language-neutral type name ("solid", "hatch", ...).
	PaintType() string
}

// SolidPaint is one colour.
type SolidPaint struct {
	// Color is the colour.
	Color color.NRGBA
}

// HatchKind is a GDI hatch style.
type HatchKind uint8

// The GDI hatch styles.
const (
	HatchHorizontal HatchKind = iota
	HatchVertical
	HatchForwardDiagonal
	HatchBackwardDiagonal
	HatchCross
	HatchDiagonalCross
)

// HatchPaint is a GDI hatch: 8 by 8 output pixels, anchored at Origin.
type HatchPaint struct {
	// Kind is the hatch style.
	Kind HatchKind
	// Foreground is the colour of the hatch lines.
	Foreground color.NRGBA
	// Background is nil for a transparent background (SetBkMode TRANSPARENT).
	Background *color.NRGBA
	// Origin is the anchor of the pattern in device pixels.
	Origin Point
}

// StyleHatchPaint is a GDI+ hatch style (0 to 53).
type StyleHatchPaint struct {
	// Style is the GDI+ hatch style number, 0 to 53.
	Style int
	// Foreground and Background are the colours of the hatch lines and of the gaps.
	Foreground, Background color.NRGBA
}

// PatternPaint is a GDI bitmap pattern brush.
type PatternPaint struct {
	// Bitmap is the pattern's picture.
	Bitmap *DIB
	// Foreground and Background colour a 1-bit pattern.
	Foreground, Background color.NRGBA
	// Origin is the anchor of the pattern in device pixels.
	Origin Point
	// UseTextColors colours a 1-bit pattern with the text and background colours.
	UseTextColors bool
}

// TexturePaint is a GDI+ texture brush.
type TexturePaint struct {
	// Bitmap is the texture's picture.
	Bitmap *Bitmap
	// Wrap says what the texture does outside its bounds.
	Wrap EdgeWrap
	// Transform maps texture space to logical units.
	Transform Matrix
}

// GradientStop is a colour at a position in 0..1.
type GradientStop struct {
	// Position is where the stop lies along the gradient, 0 to 1.
	Position float32
	// Color is the colour at the stop.
	Color color.NRGBA
}

// LinearGradientPaint is a GDI+ linear gradient.
type LinearGradientPaint struct {
	// Start and End are the gradient line's end points in logical units.
	Start, End Point
	// Stops are the colours along the line, by position.
	Stops []GradientStop
	// Wrap says what the gradient does beyond its end points.
	Wrap EdgeWrap
	// Transform maps gradient space to logical units.
	Transform Matrix
}

// PathGradientPaint is a GDI+ path gradient.
type PathGradientPaint struct {
	// Boundary is the points of the outline the gradient follows, in logical units.
	Boundary []Point
	// BoundaryColors is the colour of each boundary point.
	BoundaryColors []color.NRGBA
	// CenterColor is the colour at Center.
	CenterColor color.NRGBA
	// Center is the centre point in logical units.
	Center Point
	// Wrap says what the gradient does beyond its boundary.
	Wrap EdgeWrap
	// Transform maps gradient space to logical units.
	Transform Matrix
}

// PaintType implements [Paint].
func (SolidPaint) PaintType() string { return "solid" }

// PaintType implements [Paint].
func (HatchPaint) PaintType() string { return "hatch" }

// PaintType implements [Paint].
func (StyleHatchPaint) PaintType() string { return "style-hatch" }

// PaintType implements [Paint].
func (PatternPaint) PaintType() string { return "pattern" }

// PaintType implements [Paint].
func (TexturePaint) PaintType() string { return "texture" }

// PaintType implements [Paint].
func (LinearGradientPaint) PaintType() string { return "linear-gradient" }

// PaintType implements [Paint].
func (PathGradientPaint) PaintType() string { return "path-gradient" }
