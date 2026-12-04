package oneimage_test

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
)

// LimitError and UnsupportedError can carry the error of a reader the library
// sits on: the chain reaches it and the message shows it.
func TestLimitAndUnsupportedErrorsWrap(t *testing.T) {
	cause := errors.New("reader says no")
	le := &oneimage.LimitError{Format: "pdf", Limit: "document limit", Err: cause}
	if !errors.Is(le, cause) || !errors.Is(le, oneimage.ErrLimit) {
		t.Errorf("LimitError chain: %v", le)
	}
	if msg := le.Error(); !strings.Contains(msg, "reader says no") || strings.Contains(msg, "limit of 0") {
		t.Errorf("LimitError message %q", msg)
	}
	ue := &oneimage.UnsupportedError{Format: "pdf", Feature: "a feature", Err: cause}
	if !errors.Is(ue, cause) || !errors.Is(ue, oneimage.ErrUnsupported) || !strings.Contains(ue.Error(), "reader says no") {
		t.Errorf("UnsupportedError chain: %v", ue)
	}
	// Without a cause the messages are what they were.
	if got := (&oneimage.LimitError{Limit: "pixels", Value: 5, Max: 3}).Error(); got != "oneimage: pixels 5 exceeds the limit of 3" {
		t.Errorf("plain LimitError %q", got)
	}
	if got := (&oneimage.UnsupportedError{Format: "x", Feature: "y"}).Error(); got != "oneimage: x: unsupported y" {
		t.Errorf("plain UnsupportedError %q", got)
	}
}

// FormatOption values reach the decoder that knows them, in call order, and
// DecodeRequestOf reads the common options.
func TestFormatOptionAndRequestOf(t *testing.T) {
	req := oneimage.DecodeRequestOf(oneimage.FormatOption("a"), oneimage.WithParallelism(3), oneimage.FormatOption(7), oneimage.WithLimits(oneimage.Limits{MaxPixels: 99}))
	if len(req.FormatOptions) != 2 || req.FormatOptions[0] != "a" || req.FormatOptions[1] != 7 {
		t.Errorf("FormatOptions = %v", req.FormatOptions)
	}
	if req.Parallelism != 3 || req.Limits.MaxPixels != 99 {
		t.Errorf("Parallelism %d, MaxPixels %d", req.Parallelism, req.Limits.MaxPixels)
	}
}
