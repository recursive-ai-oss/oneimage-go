package psd

import (
	"fmt"

	"recursiveai.org/go/oneimage/internal/enumtext"
)

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v ColorMode) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("ColorMode", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *ColorMode) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, ColorMode.String)
	if err != nil {
		return enumParseError("ColorMode", text)
	}
	*v = x
	return nil
}

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Compression) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Compression", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Compression) UnmarshalText(text []byte) error {
	x, err := enumtext.Parse(text, 255, Compression.String)
	if err != nil {
		return enumParseError("Compression", text)
	}
	*v = x
	return nil
}

func enumMarshalError(kind string, v int) error {
	return fmt.Errorf("psd: cannot write %s value %d as text", kind, v)
}

func enumParseError(kind string, text []byte) error {
	return fmt.Errorf("psd: unknown %s %q", kind, text)
}
