package svg

import (
	"bytes"
	"context"
	"errors"
	"image"

	"recursiveai.org/go/oneimage"
)

func errorsIsLimit(err error) bool { return errors.Is(err, oneimage.ErrLimit) }

func init() { oneimage.RegisterFormat(Format()) }

// Sniff reports whether head, the first bytes of a file, looks like an SVG
// document: text (UTF-8 or UTF-16) whose first element, after any XML
// declaration, comments and processing instructions, is svg.
func Sniff(head []byte) bool {
	if isGzip(head) {
		head = gzipPrefix(head)
	}
	if len(head) >= 2 && (head[0] == 0xFF && head[1] == 0xFE || head[0] == 0xFE && head[1] == 0xFF) {
		s, err := utf16Text(head[2:len(head)&^1], head[0] == 0xFE)
		if err != nil {
			return false
		}
		return sniffText(s)
	}
	if len(head) >= 3 && head[0] == 0xEF && head[1] == 0xBB && head[2] == 0xBF {
		head = head[3:]
	}
	return sniffText(string(head))
}

func sniffText(s string) bool {
	i := 0
	for i < len(s) {
		for i < len(s) && isXMLSpace(s[i]) {
			i++
		}
		rest := s[i:]
		switch {
		case len(rest) >= 2 && rest[:2] == "<?":
			e := bytes.Index([]byte(rest), []byte("?>"))
			if e < 0 {
				return false
			}
			i += e + 2
		case len(rest) >= 4 && rest[:4] == "<!--":
			e := bytes.Index([]byte(rest), []byte("-->"))
			if e < 0 {
				return false
			}
			i += e + 3
		case len(rest) >= 2 && rest[:2] == "<!":
			return false
		case len(rest) >= 1 && rest[0] == '<':
			j := 1
			for j < len(rest) && isNameChar(rest[j]) {
				j++
			}
			name := rest[1:j]
			if k := bytes.IndexByte([]byte(name), ':'); k >= 0 {
				name = name[k+1:]
			}
			return name == "svg"
		default:
			return false
		}
	}
	return false
}

type decoder struct{ opts []Option }

func (decoder) Capabilities() oneimage.Capabilities {
	return oneimage.CapRenderSize | oneimage.CapRegion | oneimage.CapRandomAccess
}

func (d decoder) cfgFor(lim oneimage.Limits) []Option {
	return append(append([]Option(nil), d.opts...), WithImageLimits(lim))
}

func (d decoder) Identify(data []byte, lim oneimage.Limits) (oneimage.Info, error) {
	w, h, err := Identify(data, d.cfgFor(lim)...)
	if err != nil {
		return oneimage.Info{}, err
	}
	return oneimage.Info{Format: formatName, Width: w, Height: h, NumFrames: 1, BitDepth: 8, HasAlpha: true}, nil
}

func (d decoder) Decode(data []byte, req *oneimage.DecodeRequest) (*oneimage.Image, error) {
	ctx := context.Background()
	if req.Context != nil {
		ctx = req.Context
	}
	doc, err := ParseContext(ctx, data, d.cfgFor(req.Limits)...)
	if err != nil {
		return nil, err
	}
	w, h := doc.PixelSize()
	if req.RenderSize.X > 0 && req.RenderSize.Y > 0 {
		w, h = req.RenderSize.X, req.RenderSize.Y
	}
	region := image.Rect(0, 0, w, h)
	if !req.Region.Empty() {
		region = req.Region
	}
	pm, err := doc.RenderRegionContext(ctx, w, h, region)
	if err != nil {
		return nil, err
	}
	return &oneimage.Image{Format: formatName, Frames: []oneimage.Frame{{Image: pm}}}, nil
}

// Format returns the SVG format for a registry. Options set the limits, fonts
// and defaults every document read through it uses. Importing this package
// registers Format() with the process-wide registry; use this to build a
// [oneimage.Registry] with other settings.
func Format(opts ...Option) oneimage.Format {
	return oneimage.Format{
		Name:       formatName,
		MIMEType:   "image/svg+xml",
		Extensions: []string{".svg", ".svgz"},
		Sniff:      Sniff,
		Decoder:    decoder{opts: opts},
	}
}

// Render parses data and draws it at width by height pixels (both zero for
// the natural size).
func Render(data []byte, width, height int, opts ...Option) (*oneimage.Pixmap, error) {
	return RenderContext(context.Background(), data, width, height, opts...)
}

// RenderContext is [Render] that stops when ctx is done; see
// [Document.RenderContext].
func RenderContext(ctx context.Context, data []byte, width, height int, opts ...Option) (*oneimage.Pixmap, error) {
	d, err := ParseContext(ctx, data, opts...)
	if err != nil {
		return nil, err
	}
	return d.RenderContext(ctx, width, height)
}
