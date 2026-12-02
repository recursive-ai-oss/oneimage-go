package oneimage

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"sort"
	"sync"
)

// Capabilities lists the hints a [Decoder] honours itself. The core only sends
// a hint a decoder declares; for the others it falls back (cropping after the
// decode) or refuses.
type Capabilities uint32

const (
	// CapRegion: the decoder decodes only [DecodeRequest.Region].
	CapRegion Capabilities = 1 << iota
	// CapScale: the decoder can decode at 1/ScaleDenominator size directly
	// (JPEG's DCT scaling, for example), cheaper than decode-then-resize.
	CapScale
	// CapRenderSize: the format is vector or resolution independent and the
	// decoder rasterises at [DecodeRequest.RenderSize] (SVG, metafiles,
	// PDF pages).
	CapRenderSize
)

// DecodeRequest is what a decoder is asked for. It is the low-level form of
// the [DecodeOption] values the happy-path functions take.
type DecodeRequest struct {
	// Limits bounds allocation; the core passes it through [Limits.Resolved],
	// so decoders can use it directly.
	Limits Limits
	// KeepIndexed asks for palette images as *image.Paletted frames instead of
	// expanding them to a Pixmap. Decoders without palettes ignore it.
	KeepIndexed bool
	// Region, when not empty, asks for only that rectangle of the full-size
	// image (full-size pixel coordinates, origin at the top left). The result's
	// bounds start at (0, 0). Sent only to decoders with CapRegion; the core
	// crops for the others.
	Region image.Rectangle
	// ScaleDenominator asks for 1/n size, n of 1, 2, 4 or 8 (0 means 1). Sent
	// only to decoders with CapScale. When a Region is also set it is in
	// full-size coordinates, and the result is the scaled region.
	ScaleDenominator int
	// RenderSize asks vector formats to rasterise at this size in pixels. The
	// zero value means the format's own size. Sent only to decoders with
	// CapRenderSize.
	RenderSize image.Point
}

// Decoder reads one format. Implementations are stateless and safe for
// concurrent use; they treat data as hostile: no panic, no hang, every
// allocation within req.Limits.
type Decoder interface {
	// Capabilities reports the request hints the decoder honours.
	Capabilities() Capabilities
	// Identify reads the header facts without decoding pixels.
	Identify(data []byte, lim Limits) (Info, error)
	// Decode decodes every frame. Errors are [*FormatError], [*LimitError] or
	// [*UnsupportedError]. Returned frames are composited, full-canvas
	// pictures.
	Decode(data []byte, req *DecodeRequest) (*Image, error)
}

// Encoder writes one format.
type Encoder interface {
	// Encode writes img. opts is nil for defaults, or the format's options
	// type (for PNG, *[PNGOptions]); any other type is an [ErrOperation]. The
	// output depends only on img and opts.
	Encode(w io.Writer, img *Image, opts any) error
}

// Format describes a registered image format. Packages outside the core
// (SVG, metafiles, and so on) register theirs the same way from init.
type Format struct {
	// Name is the lower-case format name: "png", "jpeg", ...
	Name string
	// MIMEType is the media type, such as "image/png".
	MIMEType string
	// Extensions are lower-case file extensions with the dot, most common first.
	Extensions []string
	// Sniff reports whether head, the first bytes of a file (up to
	// [SniffLength]), look like this format. It must be cheap and must not
	// accept another format's signature.
	Sniff func(head []byte) bool
	// Decoder and Encoder are optional: a format may only read or only write.
	Decoder Decoder
	Encoder Encoder
}

// SniffLength is how many leading bytes Sniff functions are given.
const SniffLength = 512

var (
	regMu   sync.RWMutex
	formats []Format // registration order
)

// RegisterFormat adds a format. It panics on an empty or duplicate name or a
// missing Sniff, since those are programming errors found at start-up.
func RegisterFormat(f Format) {
	if f.Name == "" || f.Sniff == nil {
		panic("oneimage: RegisterFormat needs a name and a Sniff function")
	}
	regMu.Lock()
	defer regMu.Unlock()
	for _, g := range formats {
		if g.Name == f.Name {
			panic("oneimage: format registered twice: " + f.Name)
		}
	}
	formats = append(formats, f)
}

// Formats returns the registered formats in registration order.
func Formats() []Format {
	regMu.RLock()
	defer regMu.RUnlock()
	return append([]Format(nil), formats...)
}

// FormatNames returns the names of the registered formats, sorted.
func FormatNames() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	names := make([]string, len(formats))
	for i, f := range formats {
		names[i] = f.Name
	}
	sort.Strings(names)
	return names
}

// LookupFormat finds a registered format by name.
func LookupFormat(name string) (Format, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	for _, f := range formats {
		if f.Name == name {
			return f, true
		}
	}
	return Format{}, false
}

// FormatForExtension finds a registered format by file extension, with or
// without the dot, compared ignoring ASCII case.
func FormatForExtension(ext string) (Format, bool) {
	ext = asciiLower(ext)
	if ext != "" && ext[0] != '.' {
		ext = "." + ext
	}
	regMu.RLock()
	defer regMu.RUnlock()
	for _, f := range formats {
		for _, e := range f.Extensions {
			if e == ext {
				return f, true
			}
		}
	}
	return Format{}, false
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// Detect returns the format whose signature head carries, trying the
// registered formats in order. head should be the first SniffLength bytes of
// the file (fewer if the file is shorter).
func Detect(head []byte) (Format, bool) {
	if len(head) > SniffLength {
		head = head[:SniffLength]
	}
	regMu.RLock()
	defer regMu.RUnlock()
	for _, f := range formats {
		if f.Sniff(head) {
			return f, true
		}
	}
	return Format{}, false
}

// DecodeOption configures [Decode], [DecodeBytes], [Identify] and
// [IdentifyBytes].
type DecodeOption func(*decodeConfig)

type decodeConfig struct {
	req    DecodeRequest
	format string
}

// WithLimits sets the resource limits; the default is [DefaultLimits].
func WithLimits(l Limits) DecodeOption { return func(c *decodeConfig) { c.req.Limits = l } }

// WithKeepIndexed asks for palette images as *image.Paletted.
func WithKeepIndexed() DecodeOption { return func(c *decodeConfig) { c.req.KeepIndexed = true } }

// WithRegion decodes only r (full-size coordinates). A decoder that cannot
// decode a region directly decodes everything and crops.
func WithRegion(r image.Rectangle) DecodeOption { return func(c *decodeConfig) { c.req.Region = r } }

// WithScale decodes at 1/n size (n of 1, 2, 4 or 8). A format that cannot scale
// while decoding returns an [ErrUnsupported] error; resize the result instead.
func WithScale(n int) DecodeOption { return func(c *decodeConfig) { c.req.ScaleDenominator = n } }

// WithRenderSize rasterises resolution-independent formats at w by h pixels;
// raster formats ignore it.
func WithRenderSize(w, h int) DecodeOption {
	return func(c *decodeConfig) { c.req.RenderSize = image.Point{X: w, Y: h} }
}

// WithFormat forces a format by name instead of detecting it from the bytes.
func WithFormat(name string) DecodeOption { return func(c *decodeConfig) { c.format = name } }

func newDecodeConfig(opts []DecodeOption) *decodeConfig {
	c := &decodeConfig{}
	for _, o := range opts {
		o(c)
	}
	c.req.Limits = c.req.Limits.Resolved()
	return c
}

// readAll drains r up to max bytes and fails with a LimitError beyond that.
func readAll(r io.Reader, max int64) ([]byte, error) {
	var buf bytes.Buffer
	if l, ok := r.(interface{ Len() int }); ok {
		if n := int64(l.Len()); n <= max {
			buf.Grow(l.Len())
		}
	}
	n, err := io.Copy(&buf, io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if n > max {
		return nil, &LimitError{Limit: "input bytes", Max: max}
	}
	return buf.Bytes(), nil
}

func (c *decodeConfig) pick(data []byte) (Format, error) {
	if c.format != "" {
		f, ok := LookupFormat(c.format)
		if !ok || f.Decoder == nil {
			return f, &UnsupportedError{Feature: "decoding " + c.format}
		}
		return f, nil
	}
	f, ok := Detect(data)
	if !ok {
		return f, &FormatError{Msg: "unrecognised image format"}
	}
	if f.Decoder == nil {
		return f, &UnsupportedError{Format: f.Name, Feature: "decoding"}
	}
	return f, nil
}

// Decode reads an image from r in any registered format, detected from its
// first bytes. The whole input is read into memory first, up to
// Limits.MaxInputBytes. Animated images give every frame.
func Decode(r io.Reader, opts ...DecodeOption) (*Image, error) {
	c := newDecodeConfig(opts)
	data, err := readAll(r, c.req.Limits.MaxInputBytes)
	if err != nil {
		return nil, err
	}
	return decodeBytes(data, c)
}

// DecodeBytes is Decode for data already in memory; the decoder reads it
// without copying.
func DecodeBytes(data []byte, opts ...DecodeOption) (*Image, error) {
	return decodeBytes(data, newDecodeConfig(opts))
}

func decodeBytes(data []byte, c *decodeConfig) (*Image, error) {
	f, err := c.pick(data)
	if err != nil {
		return nil, err
	}
	caps := f.Decoder.Capabilities()
	req := c.req
	req.Region = req.Region.Canon()
	cropAfter := image.Rectangle{}
	if !req.Region.Empty() && caps&CapRegion == 0 {
		cropAfter = req.Region
		req.Region = image.Rectangle{}
	}
	if req.ScaleDenominator > 1 {
		switch req.ScaleDenominator {
		case 2, 4, 8:
		default:
			return nil, fmt.Errorf("%w: scale denominator %d is not 1, 2, 4 or 8", ErrOperation, req.ScaleDenominator)
		}
		if caps&CapScale == 0 {
			return nil, &UnsupportedError{Format: f.Name, Feature: "scaled decoding"}
		}
	}
	if caps&CapRenderSize == 0 {
		req.RenderSize = image.Point{}
	}
	img, err := f.Decoder.Decode(data, &req)
	if err != nil {
		return nil, err
	}
	if img.Format == "" {
		img.Format = f.Name
	}
	if !cropAfter.Empty() {
		return cropImage(img, cropAfter)
	}
	return img, nil
}

// cropImage returns img limited to r (full-size coordinates), with bounds
// starting at the origin. A rectangle outside the image is an ErrOperation.
func cropImage(img *Image, r image.Rectangle) (*Image, error) {
	b := img.Bounds()
	if !r.In(b) {
		return nil, fmt.Errorf("%w: region %v lies outside the %v image", ErrOperation, r, b)
	}
	out := *img
	out.Frames = make([]Frame, len(img.Frames))
	for i, f := range img.Frames {
		out.Frames[i] = f
		switch m := f.Image.(type) {
		case *Pixmap:
			sub := m.SubImage(r).(*Pixmap).Clone()
			sub.Rect = sub.Rect.Sub(r.Min)
			out.Frames[i].Image = sub
		case *image.Paletted:
			sub := m.SubImage(r).(*image.Paletted)
			cp := image.NewPaletted(image.Rect(0, 0, r.Dx(), r.Dy()), sub.Palette)
			for y := 0; y < r.Dy(); y++ {
				copy(cp.Pix[y*cp.Stride:y*cp.Stride+r.Dx()], sub.Pix[y*sub.Stride:])
			}
			out.Frames[i].Image = cp
		default:
			return nil, fmt.Errorf("%w: cannot crop a %T frame", ErrOperation, f.Image)
		}
	}
	return &out, nil
}

// Identify reports the format, size, frame count and metadata flags of the
// image in r without decoding pixels. Like [Decode] it reads the input into
// memory, up to Limits.MaxInputBytes.
func Identify(r io.Reader, opts ...DecodeOption) (Info, error) {
	c := newDecodeConfig(opts)
	data, err := readAll(r, c.req.Limits.MaxInputBytes)
	if err != nil {
		return Info{}, err
	}
	return identifyBytes(data, c)
}

// IdentifyBytes is Identify for data in memory.
func IdentifyBytes(data []byte, opts ...DecodeOption) (Info, error) {
	return identifyBytes(data, newDecodeConfig(opts))
}

func identifyBytes(data []byte, c *decodeConfig) (Info, error) {
	f, err := c.pick(data)
	if err != nil {
		return Info{}, err
	}
	info, err := f.Decoder.Identify(data, c.req.Limits)
	if err != nil {
		return Info{}, err
	}
	if info.Format == "" {
		info.Format = f.Name
	}
	return info, nil
}

// Encode writes img in the named format. img may be any image.Image; an *Image
// brings its frames, metadata and format details along. opts is nil for the
// defaults or the format's options type (*[PNGOptions] for "png").
func Encode(w io.Writer, img image.Image, format string, opts any) error {
	f, ok := LookupFormat(format)
	if !ok || f.Encoder == nil {
		return &UnsupportedError{Feature: "encoding " + format}
	}
	if img == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	return f.Encoder.Encode(w, NewImage(img), opts)
}

// EncodeBytes is Encode into a new byte slice.
func EncodeBytes(img image.Image, format string, opts any) ([]byte, error) {
	var buf bytes.Buffer
	if err := Encode(&buf, img, format, opts); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// errOptions reports options of the wrong type for a format.
func errOptions(format string, opts any) error {
	return fmt.Errorf("%w: the %s encoder does not take %T options", ErrOperation, format, opts)
}
