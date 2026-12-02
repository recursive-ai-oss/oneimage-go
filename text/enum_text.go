package text

import (
	"fmt"
	"strconv"

	"recursiveai.org/go/oneimage/internal/enumtext"
)

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v FontStyle) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("FontStyle", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *FontStyle) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, FontStyle.String)
	if err != nil {
		return enumParseError("FontStyle", text)
	}
	*v = x
	return nil
}

var horizontalAlignmentNames = [...]string{"left", "center", "right"}

// String returns the lower-case name, or HorizontalAlignment(n) for an unknown value.
func (v HorizontalAlignment) String() string {
	if int(v) < len(horizontalAlignmentNames) {
		return horizontalAlignmentNames[v]
	}
	return "HorizontalAlignment(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v HorizontalAlignment) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("HorizontalAlignment", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *HorizontalAlignment) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, HorizontalAlignment.String)
	if err != nil {
		return enumParseError("HorizontalAlignment", text)
	}
	*v = x
	return nil
}

var verticalAlignmentNames = [...]string{"top", "middle", "bottom"}

// String returns the lower-case name, or VerticalAlignment(n) for an unknown value.
func (v VerticalAlignment) String() string {
	if int(v) < len(verticalAlignmentNames) {
		return verticalAlignmentNames[v]
	}
	return "VerticalAlignment(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v VerticalAlignment) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("VerticalAlignment", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *VerticalAlignment) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, VerticalAlignment.String)
	if err != nil {
		return enumParseError("VerticalAlignment", text)
	}
	*v = x
	return nil
}

var textAlignmentNames = [...]string{"start", "center", "end"}

// String returns the lower-case name, or TextAlignment(n) for an unknown value.
func (v TextAlignment) String() string {
	if int(v) < len(textAlignmentNames) {
		return textAlignmentNames[v]
	}
	return "TextAlignment(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v TextAlignment) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("TextAlignment", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *TextAlignment) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, TextAlignment.String)
	if err != nil {
		return enumParseError("TextAlignment", text)
	}
	*v = x
	return nil
}

var justificationNames = [...]string{"none", "inter-word", "inter-character"}

// String returns the lower-case name, or Justification(n) for an unknown value.
func (v Justification) String() string {
	if int(v) < len(justificationNames) {
		return justificationNames[v]
	}
	return "Justification(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Justification) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Justification", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Justification) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Justification.String)
	if err != nil {
		return enumParseError("Justification", text)
	}
	*v = x
	return nil
}

var wordBreakingNames = [...]string{"standard", "break-all", "keep-all", "break-word"}

// String returns the lower-case name, or WordBreaking(n) for an unknown value.
func (v WordBreaking) String() string {
	if int(v) < len(wordBreakingNames) {
		return wordBreakingNames[v]
	}
	return "WordBreaking(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v WordBreaking) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("WordBreaking", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *WordBreaking) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, WordBreaking.String)
	if err != nil {
		return enumParseError("WordBreaking", text)
	}
	*v = x
	return nil
}

var directionNames = [...]string{"auto", "ltr", "rtl"}

// String returns the lower-case name, or Direction(n) for an unknown value.
func (v Direction) String() string {
	if int(v) < len(directionNames) {
		return directionNames[v]
	}
	return "Direction(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Direction) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Direction", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Direction) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Direction.String)
	if err != nil {
		return enumParseError("Direction", text)
	}
	*v = x
	return nil
}

var layoutModeNames = [...]string{"horizontal-top-bottom", "horizontal-bottom-top", "vertical-left-right", "vertical-right-left", "vertical-mixed-left-right", "vertical-mixed-right-left"}

// String returns the lower-case name, or LayoutMode(n) for an unknown value.
func (v LayoutMode) String() string {
	if int(v) < len(layoutModeNames) {
		return layoutModeNames[v]
	}
	return "LayoutMode(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v LayoutMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("LayoutMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *LayoutMode) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, LayoutMode.String)
	if err != nil {
		return enumParseError("LayoutMode", text)
	}
	*v = x
	return nil
}

var kerningNames = [...]string{"normal", "none"}

// String returns the lower-case name, or Kerning(n) for an unknown value.
func (v Kerning) String() string {
	if int(v) < len(kerningNames) {
		return kerningNames[v]
	}
	return "Kerning(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Kerning) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Kerning", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Kerning) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Kerning.String)
	if err != nil {
		return enumParseError("Kerning", text)
	}
	*v = x
	return nil
}

var hintingNames = [...]string{"none", "standard"}

// String returns the lower-case name, or Hinting(n) for an unknown value.
func (v Hinting) String() string {
	if int(v) < len(hintingNames) {
		return hintingNames[v]
	}
	return "Hinting(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Hinting) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Hinting", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Hinting) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Hinting.String)
	if err != nil {
		return enumParseError("Hinting", text)
	}
	*v = x
	return nil
}

var colorFontsNames = [...]string{"colr", "none"}

// String returns the lower-case name, or ColorFonts(n) for an unknown value.
func (v ColorFonts) String() string {
	if int(v) < len(colorFontsNames) {
		return colorFontsNames[v]
	}
	return "ColorFonts(" + strconv.Itoa(int(v)) + ")"
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v ColorFonts) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("ColorFonts", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *ColorFonts) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, ColorFonts.String)
	if err != nil {
		return enumParseError("ColorFonts", text)
	}
	*v = x
	return nil
}

func enumMarshalError(kind string, v int) error {
	return fmt.Errorf("text: cannot write %s value %d as text", kind, v)
}

func enumParseError(kind string, text []byte) error {
	return fmt.Errorf("text: unknown %s %q", kind, text)
}
