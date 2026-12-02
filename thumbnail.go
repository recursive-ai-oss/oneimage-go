package oneimage

import (
	"context"
	"fmt"
	"io"
)

// Thumbnail reads an image from r and returns it scaled to fit inside a
// width-by-height box, the way [Resize] with [FitContain] does but never
// enlarging (unless [WithUpscale](true) is passed), turned upright by its Exif
// orientation, with the Exif, XMP and IPTC blocks and text entries dropped (they
// can carry location and other private data; [WithKeepMetadata] keeps them)
// and the ICC profile kept. All frames
// of an animation are scaled.
//
// A format whose decoder can decode at a reduced size (JPEG's DCT scaling) is
// asked to, so a large photograph is never fully decoded; the result then
// differs from decode-then-resize by rounding only. Options read: [WithFilter],
// [WithFit], [WithAnchor], [WithUpscale], [WithLinear], [WithBackground] and
// [WithLimits], whose limits also bound the decode.
func Thumbnail(r io.Reader, width, height int, opts ...OpOption) (*Image, error) {
	return ThumbnailContext(context.Background(), r, width, height, opts...)
}

// ThumbnailContext is [Thumbnail] that stops when ctx is cancelled or its
// deadline passes, returning ctx.Err(). The context is checked while the input
// is read, passed to the decoder ([DecodeRequest.Context]) and checked between
// the frames and blocks of rows of the scaling.
func ThumbnailContext(ctx context.Context, r io.Reader, width, height int, opts ...OpOption) (*Image, error) {
	c := newOpConfig(opts)
	c.ctx = ctxOrNil(ctx)
	if width < 0 || height < 0 || (width == 0 && height == 0) {
		return nil, fmt.Errorf("%w: thumbnail needs a width or a height", ErrOperation)
	}
	if c.ctx != nil {
		r = &ctxReader{ctx: c.ctx, r: r}
	}
	data, err := readAll(r, c.limits.MaxInputBytes)
	if err != nil {
		return nil, err
	}
	return thumbnailData(data, width, height, c)
}

// thumbnailData is Thumbnail for an input already in memory.
func thumbnailData(data []byte, width, height int, c *opConfig) (*Image, error) {
	if width < 0 || height < 0 || (width == 0 && height == 0) {
		return nil, fmt.Errorf("%w: thumbnail needs a width or a height", ErrOperation)
	}
	dec := &decodeConfig{}
	dec.req.Limits = c.limits
	dec.par = c.par
	dec.req.Parallelism = workersFor(c.par)
	dec.req.Limits.par = dec.req.Parallelism
	scale := 1
	var srcW, srcH int
	if f, ok := Detect(data); ok && f.Decoder != nil && f.Decoder.Capabilities()&CapScale != 0 && c.fit == FitContain {
		if info, err := f.Decoder.Identify(data, c.limits); err == nil && info.Width > 0 && info.Height > 0 {
			srcW, srcH = info.Width, info.Height
			scale = thumbScale(srcW, srcH, width, height, !c.noUpscale)
		}
	}
	if scale > 1 {
		dec.req.ScaleDenominator = scale
	}
	dec.ctx = c.ctx
	dec.req.Context = c.ctx
	if dec.req.Context == nil {
		dec.req.Context = context.Background()
	}
	img, err := decodeBytes(data, dec)
	if err != nil {
		return nil, err
	}
	// Stripped before any pixel work: the orientation is applied from the
	// block and the block is then dropped.
	o := img.Metadata.EffectiveOrientation()
	img, err = AutoOrient().Apply(img)
	if err != nil {
		return nil, err
	}
	var op Op
	if scale > 1 {
		// Land on the size the full-size image would have, not on the
		// rounding of the reduced one.
		if o >= 5 {
			srcW, srcH = srcH, srcW
		}
		tw, th, err := ResizeSize(srcW, srcH, width, height, FitContain, !c.noUpscale)
		if err != nil {
			return nil, err
		}
		op = Resize(tw, th, WithFit(FitStretch), WithFilter(c.filter), WithLinear(!c.stored), WithLimits(c.limits), WithParallelism(c.par))
	} else {
		op = &resizeOp{name: "thumbnail", w: width, h: height, cfg: c}
	}
	if c.ctx != nil {
		if err := c.ctx.Err(); err != nil {
			return nil, err
		}
		cp := *img
		cp.ctx = c.ctx
		img = &cp
	}
	out, err := op.Apply(img)
	if err != nil {
		return nil, err
	}
	if out == img {
		cp := *img
		out = &cp
	}
	if !c.keepMeta {
		out.Metadata.Exif, out.Metadata.XMP, out.Metadata.IPTC, out.Metadata.Text = nil, nil, nil, nil
	}
	return out, nil
}

// thumbScale picks the largest of 8, 4 and 2 that still leaves the decoded
// image at least as large as the final size in both dimensions, whichever
// way an Exif orientation turns it.
func thumbScale(sw, sh, width, height int, upscale bool) int {
	tw, th, err := ResizeSize(sw, sh, width, height, FitContain, upscale)
	if err != nil {
		return 1
	}
	vw, vh, err := ResizeSize(sh, sw, width, height, FitContain, upscale)
	if err != nil {
		return 1
	}
	for _, n := range []int{8, 4, 2} {
		if sw/n >= tw && sh/n >= th && sh/n >= vw && sw/n >= vh {
			return n
		}
	}
	return 1
}
