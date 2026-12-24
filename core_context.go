package oneimage

import (
	"context"
	"fmt"
	"io"
)

// ctxOrNil returns ctx unless it can never be cancelled, so the common
// context.Background() costs no checks.
func ctxOrNil(ctx context.Context) context.Context {
	if ctx == nil || ctx.Done() == nil {
		return nil
	}
	return ctx
}

// withContext sets the call's context: ctx.Err() is checked while input is
// read and between steps, and the decoder gets it as [DecodeRequest.Context].
func (c *decodeConfig) withContext(ctx context.Context) *decodeConfig {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Done() != nil {
		c.ctx = ctx
	}
	c.req.Context = ctx
	return c
}

// ApplyContext is [Apply] that stops when ctx is cancelled: it checks before
// every operation, between the frames of an animation and between blocks of
// rows in the long kernels (resampling, filters, compositing, colour
// conversion), and returns ctx.Err() (not wrapped with an operation name).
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

func (c *decodeConfig) cancelled() error {
	if c.ctx == nil {
		return nil
	}
	return c.ctx.Err()
}

// cancelled returns the request's context error once it is done: decoders of
// many frames ask between one and the next.
func (r *DecodeRequest) cancelled() error {
	if r.Context == nil {
		return nil
	}
	return r.Context.Err()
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
