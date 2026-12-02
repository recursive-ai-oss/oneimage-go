// Package enumtext implements the text forms of the library's enumerations
// from their String methods, so every enum works with encoding.TextMarshaler
// and encoding.TextUnmarshaler in the same way.
package enumtext

import (
	"errors"
	"strings"
)

// ErrUnknown is returned for a value or name that is not part of the enum.
var ErrUnknown = errors.New("unknown value")

// Marshal returns name as text. An unknown enum value prints as "Kind(n)",
// which is not a name, so it is an error rather than text that cannot be read
// back.
func Marshal(name string) ([]byte, error) {
	if strings.IndexByte(name, '(') >= 0 {
		return nil, ErrUnknown
	}
	return []byte(name), nil
}

// Parse finds the value in 0..max whose String is text, ignoring ASCII case.
func Parse[T ~uint8 | ~uint16 | ~int](text []byte, max int, str func(T) string) (T, error) {
	for v := 0; v <= max; v++ {
		n := str(T(v))
		if len(n) == len(text) && strings.IndexByte(n, '(') < 0 && foldEqual(n, text) {
			return T(v), nil
		}
	}
	return 0, ErrUnknown
}

func foldEqual(s string, b []byte) bool {
	for i := 0; i < len(s); i++ {
		x, y := s[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 32
		}
		if 'A' <= y && y <= 'Z' {
			y += 32
		}
		if x != y {
			return false
		}
	}
	return true
}
