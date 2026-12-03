package pdf

import (
	"bytes"
	"context"

	"recursiveai.org/go/oneimage"
)

const formatName = "pdf"

func init() { oneimage.RegisterFormat(Format()) }

// IsPDF reports whether head, the leading bytes of a file, hold the PDF
// header "%PDF-" (ISO 32000-2 7.5.2). Readers accept junk before it, as long as
// it lies within the first kilobyte ([oneimage.SniffLength]).
func IsPDF(head []byte) bool {
	if len(head) > oneimage.SniffLength {
		head = head[:oneimage.SniffLength]
	}
	return bytes.Contains(head, []byte("%PDF-"))
}

// Format returns the oneimage format for PDF files (name "pdf", ".pdf",
// application/pdf), which reads pages and has no encoder. Its decoder draws
// every page as a frame with the given options, and honours the request's
// render size (every page stretched to it), limits and context. The format
// registered by this package's init uses the defaults: 150 dpi, the crop box,
// annotations as on screen and an opaque white page.
func Format(opts ...Option) oneimage.Format {
	return oneimage.Format{
		Name: formatName, MIMEType: "application/pdf", Extensions: []string{".pdf"},
		Sniff: IsPDF, Decoder: decoder{opts: opts},
	}
}

type decoder struct{ opts []Option }

func (decoder) Capabilities() oneimage.Capabilities { return oneimage.CapRenderSize }

// open applies the format's options under the request's limits: a decode's
// own limits can only lower the file and frame limits.
func (d decoder) open(data []byte, lim oneimage.Limits, extra ...Option) (*Document, error) {
	opts := append(append([]Option(nil), d.opts...), extra...)
	cfg := newConfig(opts)
	lr := lim.Resolved()
	fl := cfg.frameLim
	if lr.MaxPixels > 0 && (fl.MaxPixels <= 0 || lr.MaxPixels < fl.MaxPixels) {
		fl.MaxPixels = lr.MaxPixels
	}
	if lr.MaxDimension > 0 && (fl.MaxDimension <= 0 || lr.MaxDimension < fl.MaxDimension) {
		fl.MaxDimension = lr.MaxDimension
	}
	if lr.MaxTotalPixels > 0 && (fl.MaxTotalPixels <= 0 || lr.MaxTotalPixels < fl.MaxTotalPixels) {
		fl.MaxTotalPixels = lr.MaxTotalPixels
	}
	if lr.MaxFrames > 0 && (fl.MaxFrames <= 0 || lr.MaxFrames < fl.MaxFrames) {
		fl.MaxFrames = lr.MaxFrames
	}
	if lr.MaxFrameBytes > 0 && (fl.MaxFrameBytes <= 0 || lr.MaxFrameBytes < fl.MaxFrameBytes) {
		fl.MaxFrameBytes = lr.MaxFrameBytes
	}
	opts = append(opts, WithFrameLimits(fl))
	if lr.MaxInputBytes > 0 && lr.MaxInputBytes < cfg.limits.MaxFileBytes || (cfg.limits.MaxFileBytes == 0 && lr.MaxInputBytes > 0) {
		l := cfg.limits
		l.MaxFileBytes = lr.MaxInputBytes
		opts = append(opts, WithLimits(l))
	}
	return Open(data, opts...)
}

func (d decoder) Identify(data []byte, lim oneimage.Limits) (oneimage.Info, error) {
	doc, err := d.open(data, lim)
	if err != nil {
		return oneimage.Info{}, err
	}
	defer doc.Close()
	info := oneimage.Info{Format: formatName, BitDepth: 8, HasAlpha: true}
	first, end := doc.selected()
	for i := first; i < end; i++ {
		w, h, err := doc.PageSize(i)
		if err != nil {
			return oneimage.Info{}, err
		}
		if i == first {
			info.Width, info.Height = w, h
		}
		info.FrameInfo = append(info.FrameInfo, oneimage.FrameInfo{Width: w, Height: h})
	}
	info.NumFrames = len(info.FrameInfo)
	if info.NumFrames == 0 {
		return oneimage.Info{}, &oneimage.FormatError{Format: formatName, Msg: "the document has no page in the selection"}
	}
	return info, nil
}

func (d decoder) Decode(data []byte, req *oneimage.DecodeRequest) (*oneimage.Image, error) {
	var extra []Option
	lim := oneimage.Limits{}
	ctx := context.Background()
	if req != nil {
		lim = req.Limits
		if req.Context != nil {
			ctx = req.Context
		}
		if req.RenderSize.X != 0 || req.RenderSize.Y != 0 {
			extra = append(extra, WithRenderSize(req.RenderSize.X, req.RenderSize.Y))
		}
		if req.FrameLimit > 0 {
			extra = append(extra, func(c *config) {
				if c.count == 0 || c.count > req.FrameLimit {
					c.count = req.FrameLimit
				}
			})
		}
	}
	doc, err := d.open(data, lim, extra...)
	if err != nil {
		return nil, err
	}
	defer doc.Close()
	return doc.Render(ctx)
}

// Identify reads the sizes of the selected pages in pixels, without drawing
// them.
func Identify(data []byte, opts ...Option) (oneimage.Info, error) {
	return decoder{opts: opts}.Identify(data, oneimage.Limits{})
}
