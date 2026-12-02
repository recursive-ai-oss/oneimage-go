package jpx

import (
	"errors"
	"fmt"
)

var (
	// ErrFormat: the stream is damaged or breaks the standard.
	ErrFormat = errors.New("jpx: invalid data")
	// ErrLimit: the stream asks for more than the configured limits allow.
	ErrLimit = errors.New("jpx: limit exceeded")
	// ErrUnsupported: the stream uses something this decoder leaves out.
	ErrUnsupported = errors.New("jpx: unsupported feature")
)

func formatErr(msg string) error      { return fmt.Errorf("%w: %s", ErrFormat, msg) }
func limitErr(msg string) error       { return fmt.Errorf("%w: %s", ErrLimit, msg) }
func unsupportedErr(msg string) error { return fmt.Errorf("%w: %s", ErrUnsupported, msg) }

func be16(b []byte) int { return int(b[0])<<8 | int(b[1]) }
func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}
