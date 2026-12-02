package oneimage

import (
	"fmt"
	"strconv"

	"recursiveai.org/go/oneimage/internal/enumtext"
)

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v BlendMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("BlendMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *BlendMode) UnmarshalText(text []byte) error {
	x, err := ParseBlendMode(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v AlphaComposition) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("AlphaComposition", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *AlphaComposition) UnmarshalText(text []byte) error {
	x, err := ParseAlphaComposition(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v RenderingIntent) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("RenderingIntent", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *RenderingIntent) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, RenderingIntent.String)
	if err != nil {
		return enumParseError("RenderingIntent", text)
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Dither) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Dither", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Dither) UnmarshalText(text []byte) error {
	x, err := ParseDither(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Quantizer) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Quantizer", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Quantizer) UnmarshalText(text []byte) error {
	x, err := ParseQuantizer(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v EdgeDetector) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("EdgeDetector", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *EdgeDetector) UnmarshalText(text []byte) error {
	x, err := ParseEdgeDetector(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v TaperSide) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("TaperSide", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *TaperSide) UnmarshalText(text []byte) error {
	x, err := ParseTaperSide(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v TaperCorner) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("TaperCorner", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *TaperCorner) UnmarshalText(text []byte) error {
	x, err := ParseTaperCorner(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v JPEGSubsampling) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("JPEGSubsampling", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *JPEGSubsampling) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, JPEGSubsampling.String)
	if err != nil {
		return enumParseError("JPEGSubsampling", text)
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Filter) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Filter", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Filter) UnmarshalText(text []byte) error {
	x, err := ParseFilter(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Fit) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Fit", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Fit) UnmarshalText(text []byte) error {
	x, err := ParseFit(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Anchor) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Anchor", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Anchor) UnmarshalText(text []byte) error {
	x, err := ParseAnchor(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Edge) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Edge", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Edge) UnmarshalText(text []byte) error {
	x, err := ParseEdge(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Axis) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Axis", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Axis) UnmarshalText(text []byte) error {
	x, err := ParseAxis(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Channel) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Channel", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Channel) UnmarshalText(text []byte) error {
	x, err := ParseChannel(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v CurveInterpolation) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("CurveInterpolation", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *CurveInterpolation) UnmarshalText(text []byte) error {
	x, err := ParseCurveInterpolation(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v BrightnessMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("BrightnessMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *BrightnessMode) UnmarshalText(text []byte) error {
	x, err := ParseBrightnessMode(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v PosterizeMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("PosterizeMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *PosterizeMode) UnmarshalText(text []byte) error {
	x, err := ParsePosterizeMode(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v QuantizeAlpha) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("QuantizeAlpha", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *QuantizeAlpha) UnmarshalText(text []byte) error {
	x, err := ParseQuantizeAlpha(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v EqualizeMethod) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("EqualizeMethod", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *EqualizeMethod) UnmarshalText(text []byte) error {
	x, err := ParseEqualizeMethod(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v SampleType) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("SampleType", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *SampleType) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, SampleType.String)
	if err != nil {
		return enumParseError("SampleType", text)
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v ColorModel) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("ColorModel", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *ColorModel) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, ColorModel.String)
	if err != nil {
		return enumParseError("ColorModel", text)
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v AlphaMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("AlphaMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *AlphaMode) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, AlphaMode.String)
	if err != nil {
		return enumParseError("AlphaMode", text)
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v TIFFCompression) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("TIFFCompression", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *TIFFCompression) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 65535, TIFFCompression.String)
	if err != nil {
		return enumParseError("TIFFCompression", text)
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v BlindnessMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("BlindnessMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *BlindnessMode) UnmarshalText(text []byte) error {
	x, err := ParseBlindnessMode(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

var repetitionNames = [...]string{"clamp", "repeat", "reflect", "dont-fill"}

// String returns the lower-case name, or Repetition(n) for an unknown value.
func (v Repetition) String() string {
	if int(v) < len(repetitionNames) {
		return repetitionNames[v]
	}
	return "Repetition(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Repetition) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Repetition", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Repetition) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Repetition.String)
	if err != nil {
		return enumParseError("Repetition", text)
	}
	*v = x
	return nil
}

var samplingNames = [...]string{"nearest", "bilinear"}

// String returns the lower-case name, or Sampling(n) for an unknown value.
func (v Sampling) String() string {
	if int(v) < len(samplingNames) {
		return samplingNames[v]
	}
	return "Sampling(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Sampling) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Sampling", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Sampling) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Sampling.String)
	if err != nil {
		return enumParseError("Sampling", text)
	}
	*v = x
	return nil
}

var hatchStyleNames = [...]string{"horizontal", "vertical", "forward-diagonal", "backward-diagonal", "percent10", "percent20", "min"}

// String returns the lower-case name, or HatchStyle(n) for an unknown value.
func (v HatchStyle) String() string {
	if int(v) < len(hatchStyleNames) {
		return hatchStyleNames[v]
	}
	return "HatchStyle(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v HatchStyle) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("HatchStyle", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *HatchStyle) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, HatchStyle.String)
	if err != nil {
		return enumParseError("HatchStyle", text)
	}
	*v = x
	return nil
}

var strokeJoinNames = [...]string{"miter", "round", "bevel", "square"}

// String returns the lower-case name, or StrokeJoin(n) for an unknown value.
func (v StrokeJoin) String() string {
	if int(v) < len(strokeJoinNames) {
		return strokeJoinNames[v]
	}
	return "StrokeJoin(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v StrokeJoin) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("StrokeJoin", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *StrokeJoin) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, StrokeJoin.String)
	if err != nil {
		return enumParseError("StrokeJoin", text)
	}
	*v = x
	return nil
}

var strokeCapNames = [...]string{"butt", "round", "square"}

// String returns the lower-case name, or StrokeCap(n) for an unknown value.
func (v StrokeCap) String() string {
	if int(v) < len(strokeCapNames) {
		return strokeCapNames[v]
	}
	return "StrokeCap(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v StrokeCap) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("StrokeCap", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *StrokeCap) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, StrokeCap.String)
	if err != nil {
		return enumParseError("StrokeCap", text)
	}
	*v = x
	return nil
}

var gIFDisposalNames = [...]string{"none", "keep", "background", "previous"}

// String returns the lower-case name, or GIFDisposal(n) for an unknown value.
func (v GIFDisposal) String() string {
	if int(v) < len(gIFDisposalNames) {
		return gIFDisposalNames[v]
	}
	return "GIFDisposal(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v GIFDisposal) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("GIFDisposal", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *GIFDisposal) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, GIFDisposal.String)
	if err != nil {
		return enumParseError("GIFDisposal", text)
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

var booleanOpNames = [...]string{"union", "intersection", "difference", "xor"}

// String returns the lower-case name, or BooleanOp(n) for an unknown value.
func (v BooleanOp) String() string {
	if int(v) < len(booleanOpNames) {
		return booleanOpNames[v]
	}
	return "BooleanOp(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v BooleanOp) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("BooleanOp", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *BooleanOp) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, BooleanOp.String)
	if err != nil {
		return enumParseError("BooleanOp", text)
	}
	*v = x
	return nil
}

var pNGColorNames = [...]string{"auto", "truecolor", "indexed"}

// String returns the lower-case name, or PNGColor(n) for an unknown value.
func (v PNGColor) String() string {
	if int(v) < len(pNGColorNames) {
		return pNGColorNames[v]
	}
	return "PNGColor(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v PNGColor) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("PNGColor", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *PNGColor) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, PNGColor.String)
	if err != nil {
		return enumParseError("PNGColor", text)
	}
	*v = x
	return nil
}

var pNGFilterNames = [...]string{"adaptive", "none", "sub", "up", "average", "paeth"}

// String returns the lower-case name, or PNGFilter(n) for an unknown value.
func (v PNGFilter) String() string {
	if int(v) < len(pNGFilterNames) {
		return pNGFilterNames[v]
	}
	return "PNGFilter(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v PNGFilter) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("PNGFilter", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *PNGFilter) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, PNGFilter.String)
	if err != nil {
		return enumParseError("PNGFilter", text)
	}
	*v = x
	return nil
}

var webPExactNames = [...]string{"default", "on", "off"}

// String returns the lower-case name, or WebPExact(n) for an unknown value.
func (v WebPExact) String() string {
	if int(v) < len(webPExactNames) {
		return webPExactNames[v]
	}
	return "WebPExact(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v WebPExact) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("WebPExact", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *WebPExact) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, WebPExact.String)
	if err != nil {
		return enumParseError("WebPExact", text)
	}
	*v = x
	return nil
}

func enumMarshalError(kind string, v int) error {
	return fmt.Errorf("%w: cannot write %s value %d as text", ErrOperation, kind, v)
}

func enumParseError(kind string, text []byte) error {
	return fmt.Errorf("%w: unknown %s %q", ErrOperation, kind, text)
}
