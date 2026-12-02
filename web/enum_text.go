package web

import (
	"fmt"

	"recursiveai.org/go/oneimage/internal/enumtext"
)

// MarshalText implements [encoding.TextMarshaler]. It fails for an unknown
// value; otherwise it is the name String returns.
func (v Algorithm) MarshalText() ([]byte, error) {
	b, err := enumtext.Marshal(v.String())
	if err != nil {
		return nil, enumMarshalError("Algorithm", int(v))
	}
	return b, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (v *Algorithm) UnmarshalText(text []byte) error {
	x, err := ParseAlgorithm(string(text))
	if err != nil {
		return err
	}
	*v = x
	return nil
}

func enumMarshalError(kind string, v int) error {
	return fmt.Errorf("web: cannot write %s value %d as text", kind, v)
}

func enumParseError(kind string, text []byte) error {
	return fmt.Errorf("web: unknown %s %q", kind, text)
}
