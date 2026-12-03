package metafile

import (
	"context"
	"image"
	"math"

	"recursiveai.org/go/oneimage"
)

func init() {
	oneimage.RegisterFormat(EMFFormat())
	oneimage.RegisterFormat(WMFFormat())
}

// EMFFormat returns the oneimage format for EMF files (name "emf",
// ".emf", image/emf). Its decoder draws the picture at the size asked for
// (the natural size by default) with the given render options; the format
// registered by this package's init uses the defaults: smooth edges, a
// transparent background and no fonts.
func EMFFormat(opts ...RenderOption) oneimage.Format {
	return oneimage.Format{Name: "emf", MIMEType: "image/emf", Extensions: []string{".emf"}, Sniff: IsEMF, Decoder: decoder{name: "emf", opts: opts}}
}

// WMFFormat returns the oneimage format for WMF files (name "wmf", ".wmf",
// image/wmf), configured like [EMFFormat].
func WMFFormat(opts ...RenderOption) oneimage.Format {
	return oneimage.Format{Name: "wmf", MIMEType: "image/wmf", Extensions: []string{".wmf"}, Sniff: IsWMF, Decoder: decoder{name: "wmf", opts: opts}}
}

type decoder struct {
	name string
	opts []RenderOption
}

func (decoder) Capabilities() oneimage.Capabilities { return oneimage.CapRenderSize }

func (d decoder) limits(lim oneimage.Limits) Limits {
	l := DefaultLimits()
	if lim.MaxInputBytes > 0 && lim.MaxInputBytes < int64(l.MaxFileBytes) {
		l.MaxFileBytes = int(lim.MaxInputBytes)
	}
	if lim.MaxPixels > 0 && lim.MaxPixels < l.MaxBitmapPixels {
		l.MaxBitmapPixels = lim.MaxPixels
	}
	return l
}

func (d decoder) Identify(data []byte, lim oneimage.Limits) (oneimage.Info, error) {
	info, err := Identify(data, WithLimits(d.limits(lim)))
	if err != nil {
		return oneimage.Info{}, err
	}
	w, h := int(math.Round(info.Width())), int(math.Round(info.Height()))
	return oneimage.Info{Format: d.name, Width: max(w, 1), Height: max(h, 1), NumFrames: 1, BitDepth: 8, HasAlpha: true}, nil
}

func (d decoder) Decode(data []byte, req *oneimage.DecodeRequest) (*oneimage.Image, error) {
	ctx := reqContext(req)
	doc, err := ParseContext(ctx, data, WithLimits(d.limits(req.Limits)))
	if err != nil {
		return nil, err
	}
	opts := append([]RenderOption(nil), d.opts...)
	if req.RenderSize != (image.Point{}) {
		opts = append(opts, WithRenderSize(req.RenderSize.X, req.RenderSize.Y))
	}
	pm, err := doc.RenderContext(ctx, opts...)
	if err != nil {
		return nil, err
	}
	return &oneimage.Image{Format: d.name, Frames: []oneimage.Frame{{Image: pm}}}, nil
}

// reqContext returns the request's context, or context.Background() for a
// request without one.
func reqContext(req *oneimage.DecodeRequest) context.Context {
	if req != nil && req.Context != nil {
		return req.Context
	}
	return context.Background()
}
