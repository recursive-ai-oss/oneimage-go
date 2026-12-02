package jbig2

import (
	"errors"
	"fmt"
)

// The three error categories every decoder in the module reports. Wrapped
// errors keep a message saying what went wrong.
var (
	// ErrFormat: the stream is damaged or breaks the standard.
	ErrFormat = errors.New("jbig2: invalid data")
	// ErrLimit: the stream asks for more than the configured limits allow.
	ErrLimit = errors.New("jbig2: limit exceeded")
	// ErrUnsupported: the stream uses something this decoder leaves out.
	ErrUnsupported = errors.New("jbig2: unsupported feature")
)

func formatErr(msg string) error      { return fmt.Errorf("%w: %s", ErrFormat, msg) }
func limitErr(msg string) error       { return fmt.Errorf("%w: %s", ErrLimit, msg) }
func unsupportedErr(msg string) error { return fmt.Errorf("%w: %s", ErrUnsupported, msg) }

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func be16(b []byte) uint32 { return uint32(b[0])<<8 | uint32(b[1]) }
