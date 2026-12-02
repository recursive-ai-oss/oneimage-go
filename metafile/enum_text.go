package metafile

import (
	"fmt"
	"strconv"

	"recursiveai.org/go/oneimage/internal/enumtext"
)

var verbNames = [...]string{"move-to", "line-to", "cubic-to", "close"}

// String returns the lower-case name, or Verb(n) for an unknown value.
func (v Verb) String() string {
	if int(v) < len(verbNames) {
		return verbNames[v]
	}
	return "Verb(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Verb) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Verb", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Verb) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Verb.String)
	if err != nil {
		return enumParseError("Verb", text)
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Kind) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Kind", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Kind) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Kind.String)
	if err != nil {
		return enumParseError("Kind", text)
	}
	*v = x
	return nil
}

var clipModeNames = [...]string{"reset", "replace", "intersect", "exclude", "union", "xor"}

// String returns the lower-case name, or ClipMode(n) for an unknown value.
func (v ClipMode) String() string {
	if int(v) < len(clipModeNames) {
		return clipModeNames[v]
	}
	return "ClipMode(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v ClipMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("ClipMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *ClipMode) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, ClipMode.String)
	if err != nil {
		return enumParseError("ClipMode", text)
	}
	*v = x
	return nil
}

var fillRuleNames = [...]string{"nonzero", "evenodd"}

// String returns the lower-case name, or FillRule(n) for an unknown value.
func (v FillRule) String() string {
	if int(v) < len(fillRuleNames) {
		return fillRuleNames[v]
	}
	return "FillRule(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v FillRule) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("FillRule", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *FillRule) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, FillRule.String)
	if err != nil {
		return enumParseError("FillRule", text)
	}
	*v = x
	return nil
}

var mixModeNames = [...]string{"black", "not-merge-pen", "mask-not-pen", "not-copy-pen", "mask-pen-not", "not", "xor-pen", "not-mask-pen", "mask-pen", "not-xor-pen", "nop", "merge-not-pen", "copy-pen", "merge-pen-not", "merge-pen", "white"}

// String returns the lower-case name, or MixMode(n) for an unknown value.
func (v MixMode) String() string {
	if v >= 1 && int(v) <= len(mixModeNames) {
		return mixModeNames[v-1]
	}
	return "MixMode(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v MixMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("MixMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *MixMode) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, MixMode.String)
	if err != nil {
		return enumParseError("MixMode", text)
	}
	*v = x
	return nil
}

var lineCapNames = [...]string{"round", "square", "flat"}

// String returns the lower-case name, or LineCap(n) for an unknown value.
func (v LineCap) String() string {
	if int(v) < len(lineCapNames) {
		return lineCapNames[v]
	}
	return "LineCap(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v LineCap) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("LineCap", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *LineCap) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, LineCap.String)
	if err != nil {
		return enumParseError("LineCap", text)
	}
	*v = x
	return nil
}

var lineJoinNames = [...]string{"round", "bevel", "miter"}

// String returns the lower-case name, or LineJoin(n) for an unknown value.
func (v LineJoin) String() string {
	if int(v) < len(lineJoinNames) {
		return lineJoinNames[v]
	}
	return "LineJoin(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v LineJoin) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("LineJoin", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *LineJoin) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, LineJoin.String)
	if err != nil {
		return enumParseError("LineJoin", text)
	}
	*v = x
	return nil
}

var penAlignmentNames = [...]string{"center", "inset"}

// String returns the lower-case name, or PenAlignment(n) for an unknown value.
func (v PenAlignment) String() string {
	if int(v) < len(penAlignmentNames) {
		return penAlignmentNames[v]
	}
	return "PenAlignment(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v PenAlignment) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("PenAlignment", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *PenAlignment) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, PenAlignment.String)
	if err != nil {
		return enumParseError("PenAlignment", text)
	}
	*v = x
	return nil
}

var blitKindNames = [...]string{"raster", "alpha-blend", "transparent-color"}

// String returns the lower-case name, or BlitKind(n) for an unknown value.
func (v BlitKind) String() string {
	if int(v) < len(blitKindNames) {
		return blitKindNames[v]
	}
	return "BlitKind(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v BlitKind) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("BlitKind", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *BlitKind) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, BlitKind.String)
	if err != nil {
		return enumParseError("BlitKind", text)
	}
	*v = x
	return nil
}

var stretchModeNames = [...]string{"black-on-white", "white-on-black", "color-on-color", "halftone"}

// String returns the lower-case name, or StretchMode(n) for an unknown value.
func (v StretchMode) String() string {
	if v >= 1 && int(v) <= len(stretchModeNames) {
		return stretchModeNames[v-1]
	}
	return "StretchMode(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v StretchMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("StretchMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *StretchMode) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, StretchMode.String)
	if err != nil {
		return enumParseError("StretchMode", text)
	}
	*v = x
	return nil
}

var gradientModeNames = [...]string{"horizontal", "vertical", "triangle"}

// String returns the lower-case name, or GradientMode(n) for an unknown value.
func (v GradientMode) String() string {
	if int(v) < len(gradientModeNames) {
		return gradientModeNames[v]
	}
	return "GradientMode(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v GradientMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("GradientMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *GradientMode) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, GradientMode.String)
	if err != nil {
		return enumParseError("GradientMode", text)
	}
	*v = x
	return nil
}

var textHAlignNames = [...]string{"left", "center", "right"}

// String returns the lower-case name, or TextHAlign(n) for an unknown value.
func (v TextHAlign) String() string {
	if int(v) < len(textHAlignNames) {
		return textHAlignNames[v]
	}
	return "TextHAlign(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v TextHAlign) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("TextHAlign", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *TextHAlign) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, TextHAlign.String)
	if err != nil {
		return enumParseError("TextHAlign", text)
	}
	*v = x
	return nil
}

var textVAlignNames = [...]string{"top", "baseline", "bottom"}

// String returns the lower-case name, or TextVAlign(n) for an unknown value.
func (v TextVAlign) String() string {
	if int(v) < len(textVAlignNames) {
		return textVAlignNames[v]
	}
	return "TextVAlign(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v TextVAlign) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("TextVAlign", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *TextVAlign) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, TextVAlign.String)
	if err != nil {
		return enumParseError("TextVAlign", text)
	}
	*v = x
	return nil
}

var commentKindNames = [...]string{"generic", "emf-plus", "spool", "public"}

// String returns the lower-case name, or CommentKind(n) for an unknown value.
func (v CommentKind) String() string {
	if int(v) < len(commentKindNames) {
		return commentKindNames[v]
	}
	return "CommentKind(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v CommentKind) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("CommentKind", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *CommentKind) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, CommentKind.String)
	if err != nil {
		return enumParseError("CommentKind", text)
	}
	*v = x
	return nil
}

var imageInterpolationNames = [...]string{"nearest", "bilinear"}

// String returns the lower-case name, or ImageInterpolation(n) for an unknown value.
func (v ImageInterpolation) String() string {
	if int(v) < len(imageInterpolationNames) {
		return imageInterpolationNames[v]
	}
	return "ImageInterpolation(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v ImageInterpolation) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("ImageInterpolation", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *ImageInterpolation) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, ImageInterpolation.String)
	if err != nil {
		return enumParseError("ImageInterpolation", text)
	}
	*v = x
	return nil
}

var edgeWrapNames = [...]string{"tile", "tile-flip-x", "tile-flip-y", "tile-flip-xy", "clamp"}

// String returns the lower-case name, or EdgeWrap(n) for an unknown value.
func (v EdgeWrap) String() string {
	if int(v) < len(edgeWrapNames) {
		return edgeWrapNames[v]
	}
	return "EdgeWrap(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v EdgeWrap) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("EdgeWrap", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *EdgeWrap) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, EdgeWrap.String)
	if err != nil {
		return enumParseError("EdgeWrap", text)
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Severity) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Severity", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Severity) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Severity.String)
	if err != nil {
		return enumParseError("Severity", text)
	}
	*v = x
	return nil
}

var hatchKindNames = [...]string{"horizontal", "vertical", "forward-diagonal", "backward-diagonal", "cross", "diagonal-cross"}

// String returns the lower-case name, or HatchKind(n) for an unknown value.
func (v HatchKind) String() string {
	if int(v) < len(hatchKindNames) {
		return hatchKindNames[v]
	}
	return "HatchKind(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v HatchKind) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("HatchKind", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *HatchKind) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, HatchKind.String)
	if err != nil {
		return enumParseError("HatchKind", text)
	}
	*v = x
	return nil
}

func enumMarshalError(kind string, v int) error {
	return fmt.Errorf("metafile: cannot write %s value %d as text", kind, v)
}

func enumParseError(kind string, text []byte) error {
	return fmt.Errorf("metafile: unknown %s %q", kind, text)
}
