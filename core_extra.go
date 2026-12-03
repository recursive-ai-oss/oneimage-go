package oneimage

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"io"
	"runtime"
	"sync/atomic"
)

// ThumbnailBytes is [Thumbnail] for an image held in memory.
func ThumbnailBytes(data []byte, width, height int, opts ...OpOption) (*Image, error) {
	return ThumbnailBytesContext(context.Background(), data, width, height, opts...)
}

// ThumbnailBytesContext is [ThumbnailBytes] with the cancellation of
// [ThumbnailContext].
func ThumbnailBytesContext(ctx context.Context, data []byte, width, height int, opts ...OpOption) (*Image, error) {
	return ThumbnailContext(ctx, bytes.NewReader(data), width, height, opts...)
}

// Thumbnail is the package function [Thumbnail] for an opened Source: it
// decodes at a reduced size where the format can, without keeping the decoded
// frames in the Source. The Source's context ([OpenContext]) stops it. The
// options are those of [Thumbnail]; [WithLimits] bounds the work, as the
// Source's own limits do not carry over.
func (s *Source) Thumbnail(width, height int, opts ...OpOption) (*Image, error) {
	c := newOpConfig(opts)
	c.ctx = s.cfg.ctx
	if err := s.checkSource(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	data, err := s.bytes()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return thumbnailData(data, width, height, c)
}

// ThumbnailImage scales a decoded image to fit inside a width-by-height box
// with the same rules as [Thumbnail] (never enlarging unless
// [WithUpscale](true), upright, Exif/XMP/IPTC and text dropped unless
// [WithKeepMetadata], ICC profile kept). The input is not changed.
func ThumbnailImage(img image.Image, width, height int, opts ...OpOption) (*Image, error) {
	return ThumbnailImageContext(context.Background(), img, width, height, opts...)
}

// ThumbnailImageContext is [ThumbnailImage] that stops when ctx is cancelled,
// as [ApplyContext] does.
func ThumbnailImageContext(ctx context.Context, img image.Image, width, height int, opts ...OpOption) (*Image, error) {
	if img == nil {
		return nil, fmt.Errorf("%w: no image", ErrOperation)
	}
	return ApplyContext(ctx, NewImage(img), ThumbnailOp(width, height, opts...))
}

// Convert reads an image from r, applies ops to it in order and writes the
// result to w in the named format (a name or registered extension, see
// [Encode]), with that format's default options. It is [Decode], [Apply] and
// [Encode] in one call: the image comes upright, all frames go through every
// op, and the metadata is kept except where an op drops it. A [ThumbnailOp]
// among the ops strips the private blocks (Exif, XMP, IPTC, text) as
// [Thumbnail] does; without one they are carried to the output.
func Convert(w io.Writer, format string, r io.Reader, ops ...Op) error {
	return ConvertContext(context.Background(), w, format, r, ops...)
}

// ConvertContext is [Convert] that stops when ctx is cancelled or its
// deadline passes, returning ctx.Err(): the context reaches the reading, the
// decoder, every op and the encoder.
func ConvertContext(ctx context.Context, w io.Writer, format string, r io.Reader, ops ...Op) error {
	if _, ok := LookupFormat(format); !ok {
		return &UnsupportedError{Feature: "encoding " + format}
	}
	img, err := DecodeContext(ctx, r)
	if err != nil {
		return err
	}
	if len(ops) > 0 {
		if img, err = ApplyContext(ctx, img, ops...); err != nil {
			return err
		}
	}
	return EncodeContext(ctx, w, img, format, nil)
}

// WebSafePalette returns the 139 distinct named colours of CSS Color 4 that
// [QuantizerWebSafe] uses, opaque, in the order the quantizer indexes them.
// Pass it to [DitherToPalette] to map an image onto it.
func WebSafePalette() []color.NRGBA { return quantPalette(QuantizerWebSafe) }

// WernerPalette returns the 110 colours of [QuantizerWerner] (Werner's
// Nomenclature of Colours), opaque, in the order the quantizer indexes them.
func WernerPalette() []color.NRGBA { return quantPalette(QuantizerWerner) }

func quantPalette(q Quantizer) []color.NRGBA {
	src := q.fixedPalette()
	out := make([]color.NRGBA, len(src))
	for i, c := range src {
		out[i] = color.NRGBA{R: c[0], G: c[1], B: c[2], A: 255}
	}
	return out
}

var maxParallelism atomic.Int64

// SetParallelism sets the process-wide default for how many goroutines one
// resize, filter, composite, colour conversion, decode or encode uses; a call
// that passes [WithParallelism] uses that instead. n <= 0 (the default) means
// runtime.GOMAXPROCS. It is safe to call while other goroutines are running
// operations: a running call keeps the value it started with, and the next
// one sees the new value. The setting changes speed only: results are
// identical for every value.
func SetParallelism(n int) { maxParallelism.Store(int64(max(n, 0))) }

// Parallelism returns the effective limit set by [SetParallelism]: the number
// of goroutines one operation may use.
func Parallelism() int {
	if n := int(maxParallelism.Load()); n > 0 {
		return n
	}
	return runtime.GOMAXPROCS(0)
}

// workersFor turns a per-call cap into a goroutine count: positive values are
// used as given, 0 means the process-wide setting and a negative value means
// runtime.GOMAXPROCS.
func workersFor(par int) int {
	switch {
	case par > 0:
		return par
	case par < 0:
		return runtime.GOMAXPROCS(0)
	}
	return Parallelism()
}

// ResizePixmap scales src into dst, which fixes the output size and format:
// the source is stretched to dst's bounds (use [ResizeSize] to find the size
// that keeps an aspect ratio) and converted to dst's pixel format. Options
// read: [WithFilter], [WithLinear], [WithLimits]. It lets a caller that
// resizes many images of one size reuse their output buffers.
func ResizePixmap(dst *Pixmap, src image.Image, opts ...OpOption) error {
	if dst == nil || src == nil {
		return fmt.Errorf("%w: ResizePixmap needs a source and a destination", ErrOperation)
	}
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	if w == 0 || h == 0 {
		return fmt.Errorf("%w: empty destination", ErrOperation)
	}
	all := append(append([]OpOption(nil), opts...), WithFit(FitStretch))
	out, err := Resize(w, h, all...).Apply(NewImage(src))
	if err != nil {
		return err
	}
	return dst.CopyFromImage(out.Frames[0].Image, 0, 0)
}
