package metafile

import (
	"image/color"
	"strconv"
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
	DeviceWidth, DeviceHeight     int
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
type Base struct{ Record int }

// RecordIndex implements [Command].
func (b Base) RecordIndex() int { return b.Record }

// BeginPicture is always the first command.
type BeginPicture struct {
	Base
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

// FillRule is the winding rule of a fill.
type FillRule uint8

// The fill rules.
const (
	NonZero FillRule = iota
	EvenOdd
)

// Clip combines a shape, in picture device units, with the current clip.
type Clip struct {
	Base
	Mode ClipMode
	Path Path
	Rule FillRule
}

// OffsetClip moves the current clip by Delta device units.
type OffsetClip struct {
	Base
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
	Path  Path
	Rule  FillRule
	Brush Brush
	Mix   MixMode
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
	DashOffset       float64
	DashCap          LineCap
	Alignment        PenAlignment
	StartCap, EndCap int
	Compound         []float32
	Transform        *Matrix
}

// PenSpec is a resolved pen.
type PenSpec struct {
	// Width is in logical units; a cosmetic pen is one device pixel.
	Width      float64
	IsCosmetic bool
	Color      color.NRGBA
	Cap        LineCap
	Join       LineJoin
	MiterLimit float64
	// Dashes are on/off lengths in logical units (pen widths for geometric
	// preset styles are already multiplied out); nil for a solid pen.
	Dashes []float64
	// GapColor is what shows between dashes (the opaque background colour),
	// nil when the gaps are transparent.
	GapColor *color.NRGBA
	// Brush, when not nil, paints the stroke instead of Color.
	Brush         Brush
	IsInsideFrame bool
	// Plus is set for EMF+ pens.
	Plus *PlusPenData
}

// StrokePath strokes a path in logical units.
type StrokePath struct {
	Base
	Path Path
	Pen  PenSpec
	Mix  MixMode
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
	Bitmap *DIB
	// Source is the rectangle of the bitmap in pixels.
	Source Rect
	// DestTopLeft, DestTopRight and DestBottomLeft place the source rectangle.
	DestTopLeft, DestTopRight, DestBottomLeft Point
	// Rop is the ternary raster operation (SRCCOPY = 0x00CC0020).
	Rop   uint32
	Brush Brush
	// Stretch is the stretch mode in force.
	Stretch StretchMode
	Kind    BlitKind
	// ConstantAlpha and UsePerPixelAlpha apply to BlitAlphaBlend.
	ConstantAlpha    uint8
	UsePerPixelAlpha bool
	// TransparentColor applies to BlitTransparentColor.
	TransparentColor color.NRGBA
	// Mask is a monochrome mask (MaskBlt) placed at MaskOrigin.
	Mask       *DIB
	MaskOrigin Point
	// TextColor and BackgroundColor colour 1-bit sources.
	TextColor, BackgroundColor color.NRGBA
}

// GradientVertex is a vertex of a [GradientFill].
type GradientVertex struct {
	Position Point
	Color    color.NRGBA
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
	Vertices []GradientVertex
	Indices  []int
	Mode     GradientMode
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
	FaceName string
	// Height is the character height in logical units (negative: em height).
	Height, Width                float64
	Weight                       int
	Italic, Underline, StrikeOut bool
	// Escapement and Orientation are in tenths of a degree.
	Escapement, Orientation int
	CharSet, PitchAndFamily int
	Quality                 int
}

// DrawText is a GDI text record: UTF-16 text decoded to a string, its font
// and colour, alignment, per-character advances when the record has them,
// and the opaque or clipped rectangle.
type DrawText struct {
	Base
	Text            string
	IsGlyphIndices  bool
	Origin          Point
	Horizontal      TextHAlign
	Vertical        TextVAlign
	Font            FontSpec
	Color           color.NRGBA
	Advances        []float64
	Background      *color.NRGBA
	OpaqueRectangle *Rect
	OpaqueColor     color.NRGBA
	ClipRectangle   *Rect
	RightToLeft     bool
	CharacterExtra  float64
	BreakExtra      float64
	BreakCount      int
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
	Kind CommentKind
	Data []byte
}

// Clear fills the whole surface with a colour (GDI+ Clear).
type Clear struct {
	Base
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
	Smoothing, SourceCopy, PixelOffsetHalf bool
	Interpolation                          ImageInterpolation
	TextHint, TextContrast                 int
	CompositingQuality                     int
	RenderingOrigin                        Point
}

// StringFormatSpec is a resolved GDI+ string format.
type StringFormatSpec struct {
	Alignment, LineAlignment              int
	NoWrap, Vertical, RightToLeft, NoClip bool
	Trimming                              int
	// HasFormat is false for a string drawn without a format; the margins are
	// then the GDI+ defaults.
	HasFormat                     bool
	LeadingMargin, TrailingMargin float64
}

// DrawString is a GDI+ string in a layout rectangle.
type DrawString struct {
	Base
	Text   string
	Font   FontSpec
	Layout Rect
	Format StringFormatSpec
	Brush  Brush
}

// DrawGlyphs is a GDI+ driver string: text with a position per character.
type DrawGlyphs struct {
	Base
	Text           string
	IsGlyphIndices bool
	Positions      []Point
	Origin         Point
	Font           FontSpec
	Brush          Brush
	Vertical       bool
	Transform      *Matrix
}

// Image is a decoded picture: NRGBA, top row first.
type Image struct {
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
	Image                                     *Image
	Source                                    Rect
	DestTopLeft, DestTopRight, DestBottomLeft Point
	Interpolation                             ImageInterpolation
	Wrap                                      EdgeWrap
	ClampColor                                color.NRGBA
	Opacity                                   float64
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
	Severity Severity
	Message  string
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

// Brush is a resolved fill source: [SolidBrush], [HatchBrush],
// [StyleHatchBrush], [PatternBrush], [TextureBrush], [LinearGradientBrush]
// or [PathGradientBrush].
type Brush interface {
	// BrushType is the language-neutral type name ("solid", "hatch", ...).
	BrushType() string
}

// SolidBrush is one colour.
type SolidBrush struct{ Color color.NRGBA }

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

// HatchBrush is a GDI hatch: 8 by 8 output pixels, anchored at Origin.
type HatchBrush struct {
	Kind       HatchKind
	Foreground color.NRGBA
	// Background is nil for a transparent background (SetBkMode TRANSPARENT).
	Background *color.NRGBA
	Origin     Point
}

// StyleHatchBrush is a GDI+ hatch style (0 to 53).
type StyleHatchBrush struct {
	Style                  int
	Foreground, Background color.NRGBA
}

// PatternBrush is a GDI bitmap pattern brush.
type PatternBrush struct {
	Bitmap                 *DIB
	Foreground, Background color.NRGBA
	Origin                 Point
	// UseTextColors colours a 1-bit pattern with the text and background colours.
	UseTextColors bool
}

// TextureBrush is a GDI+ texture brush.
type TextureBrush struct {
	Image     *Image
	Wrap      EdgeWrap
	Transform Matrix
}

// GradientStop is a colour at a position in 0..1.
type GradientStop struct {
	Position float32
	Color    color.NRGBA
}

// LinearGradientBrush is a GDI+ linear gradient.
type LinearGradientBrush struct {
	Start, End Point
	Stops      []GradientStop
	Wrap       EdgeWrap
	Transform  Matrix
}

// PathGradientBrush is a GDI+ path gradient.
type PathGradientBrush struct {
	Boundary       []Point
	BoundaryColors []color.NRGBA
	CenterColor    color.NRGBA
	Center         Point
	Wrap           EdgeWrap
	Transform      Matrix
}

// BrushType implements [Brush].
func (SolidBrush) BrushType() string { return "solid" }

// BrushType implements [Brush].
func (HatchBrush) BrushType() string { return "hatch" }

// BrushType implements [Brush].
func (StyleHatchBrush) BrushType() string { return "style-hatch" }

// BrushType implements [Brush].
func (PatternBrush) BrushType() string { return "pattern" }

// BrushType implements [Brush].
func (TextureBrush) BrushType() string { return "texture" }

// BrushType implements [Brush].
func (LinearGradientBrush) BrushType() string { return "linear-gradient" }

// BrushType implements [Brush].
func (PathGradientBrush) BrushType() string { return "path-gradient" }
