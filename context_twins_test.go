package oneimage

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"sync/atomic"
	"testing"
)

// stopAfterCtx reports cancellation after n checks of Err; the number of
// checks made is the measure of work done after the cancellation.
type stopAfterCtx struct {
	context.Context
	n     int64
	calls atomic.Int64
}

func newStopAfter(n int64) *stopAfterCtx {
	// A cancellable parent, so Done is not nil and the call really checks.
	parent, cancel := context.WithCancel(context.Background())
	_ = cancel
	return &stopAfterCtx{Context: parent, n: n}
}

func (s *stopAfterCtx) Err() error {
	if s.calls.Add(1) > s.n {
		return context.Canceled
	}
	return nil
}

// Every Context twin returns an error matching context.Canceled once its
// context trips, and stops within a few checks of it instead of running the
// whole job (a full run makes far more checks than the bound).
func TestContextTwinsStopPromptly(t *testing.T) {
	src := streamTestPixmap(1200, 1200, NRGBA8, 5)
	data, err := EncodeBytes(src, "png", &PNGOptions{Compression: 1})
	if err != nil {
		t.Fatal(err)
	}
	const slack = 40
	cases := []struct {
		name string
		trip int64 // checks that pass before the context trips
		run  func(ctx context.Context) error
	}{
		{"DecodeContext", 3, func(ctx context.Context) error {
			_, err := DecodeContext(ctx, &slowReader{r: bytes.NewReader(data)})
			return err
		}},
		{"DecodeBytesContext", 0, func(ctx context.Context) error { _, err := DecodeBytesContext(ctx, data); return err }},
		{"IdentifyContext", 3, func(ctx context.Context) error {
			_, err := IdentifyContext(ctx, &slowReader{r: bytes.NewReader(data)})
			return err
		}},
		{"OpenContext", 0, func(ctx context.Context) error { _, err := OpenContext(ctx, data); return err }},
		{"OpenReaderContext", 3, func(ctx context.Context) error {
			_, err := OpenReaderContext(ctx, &slowReader{r: bytes.NewReader(data)})
			return err
		}},
		{"OpenReaderAtContext", 0, func(ctx context.Context) error {
			_, err := OpenReaderAtContext(ctx, bytes.NewReader(data), int64(len(data)))
			return err
		}},
		{"EncodeContext", 3, func(ctx context.Context) error {
			return EncodeContext(ctx, &slowWriter{}, src, "png", &PNGOptions{Compression: 1})
		}},
		{"EncodeBytesContext", 0, func(ctx context.Context) error {
			_, err := EncodeBytesContext(ctx, src, "png", nil)
			return err
		}},
		{"ThumbnailContext", 3, func(ctx context.Context) error {
			_, err := ThumbnailContext(ctx, &slowReader{r: bytes.NewReader(data)}, 64, 64)
			return err
		}},
		{"ThumbnailBytesContext", 0, func(ctx context.Context) error {
			_, err := ThumbnailBytesContext(ctx, data, 64, 64)
			return err
		}},
		{"ThumbnailImageContext", 0, func(ctx context.Context) error {
			_, err := ThumbnailImageContext(ctx, src, 64, 64)
			return err
		}},
		{"ApplyContext", 3, func(ctx context.Context) error {
			_, err := ApplyContext(ctx, NewImage(src), Resize(300, 300), Invert(), Resize(50, 50))
			return err
		}},
	}
	for _, c := range cases {
		ctx := newStopAfter(c.trip)
		err := c.run(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v, want context.Canceled", c.name, err)
		}
		if got := ctx.calls.Load(); got > c.trip+slack {
			t.Errorf("%s: %d checks, work went on after cancellation", c.name, got)
		}
		// A live context changes nothing: the same call succeeds.
		live, cancel := context.WithCancel(context.Background())
		if err := c.run(live); err != nil {
			t.Errorf("%s with a live context: %v", c.name, err)
		}
		cancel()
	}
}

// slowReader hands out small reads, so a reader-based call checks its context
// many times while draining it.
type slowReader struct{ r io.Reader }

func (s *slowReader) Read(p []byte) (int, error) { return s.r.Read(p[:min(len(p), 4096)]) }

// slowWriter accepts everything, as small writes arrive one by one.
type slowWriter struct{}

func (slowWriter) Write(p []byte) (int, error) { return len(p), nil }

// The cancellation inside a resize kernel: the rows are checked, so a trip a
// few checks in leaves most of the image unprocessed.
func TestResizeKernelStopsBetweenRows(t *testing.T) {
	src := NewPixmap(image.Rect(0, 0, 2000, 2000), NRGBA8)
	// The checks before the kernel (ApplyContext, the frame loop) pass; only
	// the kernel's own row checks can trip it.
	ctx := newStopAfter(3)
	_, err := ApplyContext(ctx, NewImage(src), Resize(1000, 1000, WithParallelism(1)))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if got := ctx.calls.Load(); got > 10 {
		t.Errorf("%d checks after a trip at 3: the kernel kept going", got)
	}
}
