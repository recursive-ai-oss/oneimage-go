package oneimage

import (
	"errors"
	"fmt"
)

// The sentinel errors group every failure by what the caller can do about it.
// Use [errors.Is] to test for a category and [errors.As] with [*FormatError],
// [*LimitError] or [*UnsupportedError] to read the details.
var (
	// ErrFormat marks data that is not a valid image of its format: a bad
	// signature, a checksum that does not match, truncation, a field the
	// specification forbids. Data in no known format is also an ErrFormat.
	ErrFormat = errors.New("oneimage: invalid image data")
	// ErrLimit marks a resource bound hit before the work was done:
	// dimensions, pixel count, frame count, metadata size or expansion ratio.
	// See [Limits].
	ErrLimit = errors.New("oneimage: limit exceeded")
	// ErrUnsupported marks valid data that uses something the library does
	// not read or write, or a request it cannot serve.
	ErrUnsupported = errors.New("oneimage: unsupported")
	// ErrOperation marks a call that cannot succeed whatever the data is:
	// an empty image to encode, a size or index out of range, a nil
	// argument, an option the format has no meaning for. Retrying with the
	// same arguments fails the same way.
	ErrOperation = errors.New("oneimage: invalid request")
)

// FormatError describes invalid image data. It matches [ErrFormat].
type FormatError struct {
	// Format is the format being read, or empty when none was detected.
	Format string
	// Msg says what is wrong, in plain words.
	Msg string
	// Offset is the byte position in the data where the problem was found
	// (for PNG, the start of the offending chunk), or 0 when the decoder
	// does not know. It is a hint for diagnostics, not a promise.
	Offset int64
	// Err is an underlying error, if any.
	Err error
}

// Error describes the invalid data, with its format and offset when known.
func (e *FormatError) Error() string {
	s := "oneimage: "
	if e.Format != "" {
		s += e.Format + ": "
	}
	s += e.Msg
	if e.Offset > 0 {
		s += fmt.Sprintf(" (at byte %d)", e.Offset)
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap lets errors.Is match both ErrFormat and the underlying error.
func (e *FormatError) Unwrap() []error {
	if e.Err != nil {
		return []error{ErrFormat, e.Err}
	}
	return []error{ErrFormat}
}

// LimitError reports which limit was exceeded. It matches [ErrLimit].
type LimitError struct {
	// Format is the format being read, or empty.
	Format string
	// Limit names the bound, such as "pixels per frame".
	Limit string
	// Value is the amount asked for (0 when unknown) and Max the bound.
	Value, Max int64
	// Err is the underlying error, such as a limit error of a reader this
	// library sits on; nil when there is none. [errors.Is] and [errors.As]
	// look through it.
	Err error
}

// Error names the limit and the amount that exceeded it.
func (e *LimitError) Error() string {
	s := "oneimage: "
	if e.Format != "" {
		s += e.Format + ": "
	}
	if e.Err != nil && e.Value == 0 && e.Max == 0 {
		return s + e.Limit + " exceeded: " + e.Err.Error()
	}
	if e.Value > 0 {
		return s + fmt.Sprintf("%s %d exceeds the limit of %d", e.Limit, e.Value, e.Max)
	}
	return s + fmt.Sprintf("%s exceeds the limit of %d", e.Limit, e.Max)
}

// Is reports a match with ErrLimit.
func (e *LimitError) Is(target error) bool { return target == ErrLimit }

// Unwrap returns the underlying error, if any.
func (e *LimitError) Unwrap() error { return e.Err }

// UnsupportedError describes a valid but unsupported feature. It matches
// [ErrUnsupported].
type UnsupportedError struct {
	// Format is the format involved, or empty when none applies.
	Format string
	// Feature names what is not supported, in plain words: "scaled decoding",
	// "encoding xyz".
	Feature string
	// Err is the underlying error, such as an unsupported-feature error of a
	// reader this library sits on; nil when there is none. [errors.Is] and
	// [errors.As] look through it.
	Err error
}

// Error describes the unsupported feature.
func (e *UnsupportedError) Error() string {
	msg := "oneimage: unsupported " + e.Feature
	if e.Format != "" {
		msg = "oneimage: " + e.Format + ": unsupported " + e.Feature
	}
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

// Is reports a match with ErrUnsupported.
func (e *UnsupportedError) Is(target error) bool { return target == ErrUnsupported }

// Unwrap returns the underlying error, if any.
func (e *UnsupportedError) Unwrap() error { return e.Err }

func formatErr(format, msg string, args ...any) error {
	return &FormatError{Format: format, Msg: fmt.Sprintf(msg, args...)}
}
