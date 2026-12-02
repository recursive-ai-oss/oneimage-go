package oneimage

import (
	"context"
	"fmt"
	"io"
)

// WithContext makes a decode, an [Identify] or a [Source] stop when ctx is
// cancelled or its deadline passes: the error is then ctx.Err(). The context is
// checked while the input is read, before each decode step that a [Source]
// starts, and between the bands [Source.Bands] delivers. A decoder that is
// already running on a frame is not interrupted inside the frame, so
// cancellation is prompt for streams and bands and frame-grained otherwise.
func WithContext(ctx context.Context) DecodeOption {
	return func(c *decodeConfig) { c.ctx = ctx }
}

// WithEncodeContext makes [Encode] stop when ctx is cancelled: it is checked
// before encoding starts and at every write to the destination, so an encoder
// that writes as it goes is interrupted within one buffer. The error is
// ctx.Err().
func WithEncodeContext(ctx context.Context) EncodeOption {
	return func(c *encodeConfig) { c.ctx = ctx }
}

// ApplyContext is [Apply] that stops when ctx is cancelled: it checks before
// every operation and between the frames of an animation, and returns
// ctx.Err() (not wrapped with an operation name). A single frame's work is not
// interrupted midway.
func ApplyContext(ctx context.Context, img *Image, ops ...Op) (*Image, error) {
	ops = opFuse(ops)
	for _, op := range ops {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		in := *img
		in.ctx = ctx
		out, err := op.Apply(&in)
		if err != nil {
			if cerr := ctx.Err(); cerr != nil && err == cerr {
				return nil, cerr
			}
			return nil, fmt.Errorf("%s: %w", op.Name(), err)
		}
		if out == &in {
			out = img
		} else if out.ctx != nil {
			cp := *out
			cp.ctx = nil
			out = &cp
		}
		img = out
	}
	return img, nil
}

// ApplyContext runs ops on m; see [ApplyContext].
func (m *Image) ApplyContext(ctx context.Context, ops ...Op) (*Image, error) {
	return ApplyContext(ctx, m, ops...)
}

// WithOpContext makes [Thumbnail] (which reads, decodes and scales in one
// call) stop when ctx is cancelled; it is checked while reading the input and
// between its steps. Other operations ignore it: run them with [ApplyContext].
func WithOpContext(ctx context.Context) OpOption {
	return func(c *opConfig) { c.ctx = ctx }
}

func (c *decodeConfig) cancelled() error {
	if c.ctx == nil {
		return nil
	}
	return c.ctx.Err()
}

// reader wraps r so reads stop with the context's error.
func (c *decodeConfig) reader(r io.Reader) io.Reader {
	if c.ctx == nil {
		return r
	}
	return &ctxReader{ctx: c.ctx, r: r}
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

type ctxWriter struct {
	ctx context.Context
	w   io.Writer
}

func (w *ctxWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.w.Write(p)
}
