package oneimage

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"io"
	"math"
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
	// CapRandomAccess: the decoder reads any part of a frame without decoding
	// the rest (tiled or block-structured data), so region reads are cheap.
	// It implies CapRegion: the core sends regions to such a decoder.
	CapRandomAccess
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
	// FrameLimit, when positive, says the caller needs only the first n frames:
	// a decoder may stop after them. Frames are composited, so the first n are
	// the same either way. A decoder may ignore it and return all frames; the
	// core drops the extra ones.
	FrameLimit int
	// Region, when not empty, asks for only that rectangle of the full-size
	// image (full-size pixel coordinates, origin at the top left; pixels of
	// the render when RenderSize is set). The result's bounds start at
	// (0, 0). Sent only to decoders with CapRegion or CapRandomAccess; the
	// core crops for the others.
	Region image.Rectangle
	// ScaleDenominator asks for 1/n size, n of 1, 2, 4 or 8 (0 means 1). Sent
	// only to decoders with CapScale. When a Region is also set it is in
	// full-size coordinates, and the result is the scaled region.
	ScaleDenominator int
	// RenderSize asks vector formats to rasterise at this size in pixels. Both
	// sides zero means the format's own size; one zero side follows the
	// natural aspect ratio ([FitRenderSize] resolves it, and every renderer
	// should use it). The core rejects a negative side with [ErrOperation].
	// Sent only to decoders with CapRenderSize.
	RenderSize image.Point
	// Parallelism is the most goroutines this decode may use (the call's
	// [WithParallelism], resolved: at least 1). It changes speed only.
	Parallelism int
	// FormatOptions holds the values given with [FormatOption], in call order.
	// A decoder takes the ones it knows and ignores the rest.
	FormatOptions []any
	// Context is cancelled when the caller gives up ([DecodeContext],
	// [OpenContext], [ThumbnailContext]). The core sets it on every request it
	// builds; a decoder that can take long (rasterising a vector format, a
	// large animation) checks it at its natural steps and returns its Err. A
	// nil Context means no cancellation.
	Context context.Context
}

// Decoder reads one format. A decoder returns finished pictures (an [*Image]),
// not rows written into a caller's sink, so there is no row order to get wrong.
// Implementations are stateless and safe for concurrent use; they treat data as hostile: no panic, no hang, every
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

// ReaderAtDecoder is implemented by decoders that can read a file lazily from
// an [io.ReaderAt] instead of holding all of it in memory: a tiled format
// fetching only the tiles a region needs, for example. [OpenReaderAt] uses it
// when the format's decoder has it and keeps no copy of the file; for every
// other decoder the core reads the whole input into memory first. The
// contract of [Decoder] applies: hostile input, no panic, every allocation
// within the limits.
type ReaderAtDecoder interface {
	Decoder
	// IdentifyReaderAt is [Decoder.Identify] over a file of size bytes.
	IdentifyReaderAt(r io.ReaderAt, size int64, lim Limits) (Info, error)
	// DecodeReaderAt is [Decoder.Decode] over a file of size bytes.
	DecodeReaderAt(r io.ReaderAt, size int64, req *DecodeRequest) (*Image, error)
}

// Encoder writes one format. An encoder that restricts its input (one frame,
// some pixel formats) also implements [InfoEncoder].
//
// Every built-in encoder documents its options type on the format's entry
// point ([PNGOptions], [JPEGOptions], [GIFOptions], [WebPOptions],
// [TIFFOptions], [BMPOptions], [ICOOptions]); [Format.NewOptions] returns a
// fresh zero value of it for generic callers.
type Encoder interface {
	// Encode writes img. opts is nil for defaults, or a pointer to the
	// format's options type (for PNG, *[PNGOptions]); any other type is an
	// [ErrOperation]. req carries the call's limits, parallelism and context;
	// a nil req means the default limits, one goroutine per core and no
	// cancellation. The output depends only on img and opts, never on req.
	Encode(w io.Writer, img *Image, opts any, req *EncodeRequest) error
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
	// Encoder writes the format; nil for a format that is only read.
	Encoder Encoder
	// NewOptions, when set, returns a new zero options value for the encoder,
	// the pointer type [Encoder.Encode] accepts (a *[PNGOptions] for "png"). It
	// lets generic code, such as a command-line tool or a web handler, fill
	// in a format's options by field name without knowing the type. Nil means
	// the format takes no options.
	NewOptions func() any
}

// SniffLength is how many leading bytes Sniff functions are given.
const SniffLength = 1024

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

// LookupFormat finds a registered format by name, ignoring ASCII case. A name
// that matches no format is tried as a file extension, so "jpg" and "tif"
// find "jpeg" and "tiff" (see [FormatForExtension]); a format's own name wins.
func LookupFormat(name string) (Format, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	return lookupFormatIn(formats, name)
}

// FormatForExtension finds a registered format by file extension, compared
// ignoring ASCII case. ext may be the extension with or without its dot
// ("png", ".png") or a file name or path ("dir/photo.JPG"), whose extension
// is the part after the last dot of the last path element.
func FormatForExtension(ext string) (Format, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	return forExtensionIn(formats, ext)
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
	return detectIn(formats, head)
}

// DecodeOption configures [Decode], [DecodeBytes], [Identify] and
// [IdentifyBytes].
type DecodeOption interface{ applyDecode(*decodeConfig) }

type decodeConfig struct {
	par       int
	req       DecodeRequest
	format    string
	reg       *Registry
	limitsSet bool
	validate  bool
	orient    int // 0 unset, 1 on, -1 off
	check     func() error
	ctx       context.Context

	// ra and raSize, set by a Source whose decoder reads a ReaderAt, stand in
	// for the data bytes in decodeBytes.
	ra     io.ReaderAt
	raSize int64
}

// WithKeepIndexed asks for palette images as *image.Paletted.
func WithKeepIndexed() DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) { c.req.KeepIndexed = true })
}

// WithRegion decodes only r (full-size coordinates). A decoder that cannot
// decode a region directly decodes everything and crops.
func WithRegion(r image.Rectangle) DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) { c.req.Region = r })
}

// WithScale decodes at 1/n size (n of 1, 2, 4 or 8). A format that cannot scale
// while decoding returns an [ErrUnsupported] error; resize the result instead.
func WithScale(n int) DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) { c.req.ScaleDenominator = n })
}

// WithRenderSize rasterises resolution-independent formats (SVG, metafiles)
// at w by h pixels; raster formats ignore it. Both sides zero (the default) is
// the picture's natural size; one zero side follows the natural aspect ratio;
// a negative side fails the decode with [ErrOperation]. [FitRenderSize] states
// the rule.
func WithRenderSize(w, h int) DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) { c.req.RenderSize = image.Point{X: w, Y: h} })
}

// WithFormat forces a format by name instead of detecting it from the bytes.
func WithFormat(name string) DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) { c.format = name })
}

func newDecodeConfig(opts []DecodeOption) *decodeConfig {
	c := &decodeConfig{}
	for _, o := range opts {
		o.applyDecode(c)
	}
	if !c.limitsSet && c.reg != nil && c.reg.hasLimits {
		c.req.Limits = c.reg.limits
	}
	c.req.Limits = c.req.Limits.Resolved()
	c.req.Parallelism = workersFor(c.par)
	return c
}

// FormatOption wraps a value that only one format's decoder understands, so a
// format package can offer options of its own that work wherever options are
// taken: its option type embeds the result, which makes it a [CommonOption],
// and the decoder finds v again in [DecodeRequest.FormatOptions]. A call that
// is not decoding ignores it.
func FormatOption(v any) CommonOption {
	return commonOption{dec: func(c *decodeConfig) { c.req.FormatOptions = append(c.req.FormatOptions, v) }}
}

// DecodeRequestOf returns the request the options describe, as the core would
// hand it to a decoder: limits resolved against their defaults, parallelism
// resolved to at least 1 (the call's [WithParallelism], else the process-wide
// setting), and no context. It lets a format package that takes options of
// its own beside the common ones ([WithLimits], [WithParallelism]) read the
// common ones.
func DecodeRequestOf(opts ...DecodeOption) DecodeRequest {
	return newDecodeConfig(opts).req
}

// readAll drains r up to max bytes and fails with a LimitError beyond that.
func readAll(r io.Reader, max int64) ([]byte, error) {
	var buf bytes.Buffer
	if l, ok := r.(interface{ Len() int }); ok {
		if n := int64(l.Len()); n <= max {
			buf.Grow(l.Len())
		}
	}
	var src io.Reader = r
	if max < math.MaxInt64 {
		src = io.LimitReader(r, max+1)
	}
	n, err := io.Copy(&buf, src)
	if err != nil {
		return nil, err
	}
	if n > max {
		return nil, &LimitError{Limit: "input bytes", Max: max}
	}
	return buf.Bytes(), nil
}

func (c *decodeConfig) pick(data []byte) (Format, error) {
	lookup, detect := LookupFormat, Detect
	if c.reg != nil {
		lookup, detect = c.reg.Lookup, c.reg.Detect
	}
	if c.format != "" {
		f, ok := lookup(c.format)
		if !ok || f.Decoder == nil {
			return f, &UnsupportedError{Feature: "decoding " + c.format}
		}
		return f, nil
	}
	f, ok := detect(data)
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
//
// Pixels come upright, as from [Open] and [Thumbnail]: a stored Exif
// orientation is applied and Metadata.Orientation reads 1 afterwards.
// WithAutoOrient(false) returns the pixels as stored. A call that also asks
// for a [WithRegion] or [WithScale] works in the stored frame, so it keeps
// the stored orientation unless WithAutoOrient(true) is given.
func Decode(r io.Reader, opts ...DecodeOption) (*Image, error) {
	return DecodeContext(context.Background(), r, opts...)
}

// DecodeContext is [Decode] that stops when ctx is cancelled or its deadline
// passes, returning ctx.Err(). The context is checked while the input is read
// and is passed to the decoder as [DecodeRequest.Context], so formats that
// render (SVG, metafiles) or layer-composite (PSD) stop within a step of the
// cancellation; a decoder that cannot be interrupted finishes its frame first.
func DecodeContext(ctx context.Context, r io.Reader, opts ...DecodeOption) (*Image, error) {
	c := newDecodeConfig(opts).withContext(ctx)
	data, err := readAll(c.reader(r), c.req.Limits.MaxInputBytes)
	if err != nil {
		return nil, err
	}
	return decodeOriented(data, c)
}

// DecodeBytes is Decode for data already in memory; the decoder reads it
// without copying.
func DecodeBytes(data []byte, opts ...DecodeOption) (*Image, error) {
	return DecodeBytesContext(context.Background(), data, opts...)
}

// DecodeBytesContext is [DecodeBytes] with the cancellation of [DecodeContext].
func DecodeBytesContext(ctx context.Context, data []byte, opts ...DecodeOption) (*Image, error) {
	return decodeOriented(data, newDecodeConfig(opts).withContext(ctx))
}

// decodeOriented decodes and, when the caller asked for it with
// [WithAutoOrient], turns the pixels upright.
func decodeOriented(data []byte, c *decodeConfig) (*Image, error) {
	img, err := decodeBytes(data, c)
	if err == nil && img.Metadata.Orientation == 0 {
		img.Metadata.Orientation = exifOrientation(img.Metadata.Exif)
	}
	if err != nil || c.orient < 0 {
		return img, err
	}
	if c.orient == 0 && (!c.req.Region.Empty() || c.req.ScaleDenominator > 1) {
		return img, err
	}
	o := img.Metadata.Orientation
	img.Metadata.Orientation = 1
	if o <= 1 {
		return img, nil
	}
	for i, f := range img.Frames {
		pm := FromImage(f.Image)
		if pm == nil {
			return nil, errNoPixels()
		}
		q, err := Orient(pm, o)
		if err != nil {
			return nil, err
		}
		img.Frames[i].Image = q
	}
	return img, nil
}

func decodeBytes(data []byte, c *decodeConfig) (*Image, error) {
	if err := c.cancelled(); err != nil {
		return nil, err
	}
	f, err := c.pick(data)
	if err != nil {
		return nil, err
	}
	caps := f.Decoder.Capabilities()
	req := c.req
	req.Region = req.Region.Canon()
	cropAfter := image.Rectangle{}
	if rd, ok := f.Decoder.(RowDecoder); ok && data != nil && !req.Region.Empty() && req.ScaleDenominator <= 1 && caps&(CapRegion|CapRandomAccess|CapRenderSize) == 0 {
		// Only the region's rows are held, however large the frame is.
		req.Limits = req.Limits.Resolved()
		if img, handled, err := decodeRegionRows(f, rd, data, &req); handled {
			return img, err
		}
	}
	if !req.Region.Empty() && caps&(CapRegion|CapRandomAccess) == 0 {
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
	} else if req.RenderSize.X < 0 || req.RenderSize.Y < 0 {
		return nil, fmt.Errorf("%w: render size %dx%d must not be negative", ErrOperation, req.RenderSize.X, req.RenderSize.Y)
	}
	var img *Image
	if rad, ok := f.Decoder.(ReaderAtDecoder); ok && data == nil && c.ra != nil {
		img, err = rad.DecodeReaderAt(c.ra, c.raSize, &req)
	} else {
		img, err = f.Decoder.Decode(data, &req)
	}
	if err != nil {
		return nil, err
	}
	if img == nil || len(img.Frames) == 0 {
		return nil, &FormatError{Format: f.Name, Msg: "decoder returned no frames"}
	}
	if img.Format == "" {
		img.Format = f.Name
	}
	if req.FrameLimit > 0 && len(img.Frames) > req.FrameLimit {
		img.Frames = img.Frames[:req.FrameLimit]
	}
	if err := req.Limits.CheckMetadata(f.Name, img.Metadata); err != nil {
		return nil, err
	}
	if img.Metadata.Orientation == 0 {
		img.Metadata.Orientation = exifOrientation(img.Metadata.Exif)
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
	return IdentifyContext(context.Background(), r, opts...)
}

// IdentifyContext is [Identify] that stops reading when ctx is cancelled.
func IdentifyContext(ctx context.Context, r io.Reader, opts ...DecodeOption) (Info, error) {
	c := newDecodeConfig(opts).withContext(ctx)
	data, err := readAll(c.reader(r), c.req.Limits.MaxInputBytes)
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
	return normalizeInfo(info, c.req.Limits)
}

// Encode writes img in the named format, given as a name or a registered
// extension ("png", "jpg", ".tif"; see [LookupFormat]). img may be any image.Image; an *Image
// brings its frames, metadata and format details along. opts is nil for the
// defaults or the format's options type (*[PNGOptions] for "png").
//
// Before the encoder runs, the Exif block of an *Image is corrected for the
// image's size and orientation (see [ExifForOutput]); a block that cannot be
// parsed is dropped rather than written with stale tags. Encoders that list
// the pixel formats they take (see [InfoEncoder]) get frames converted to the
// best of them.
func Encode(w io.Writer, img image.Image, format string, opts any, eopts ...EncodeOption) error {
	return EncodeContext(context.Background(), w, img, format, opts, eopts...)
}

// EncodeContext is [Encode] that stops when ctx is cancelled: the context is
// checked before encoding starts and at every write to w, so an encoder that
// writes as it goes is interrupted within one buffer, and it is passed to a
// encoder as [EncodeRequest.Context]. The error is ctx.Err().
func EncodeContext(ctx context.Context, w io.Writer, img image.Image, format string, opts any, eopts ...EncodeOption) error {
	var c encodeConfig
	for _, o := range eopts {
		o.applyEncode(&c)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Done() != nil {
		c.ctx = ctx
	}
	lookup := LookupFormat
	if c.reg != nil {
		lookup = c.reg.Lookup
	}
	f, ok := lookup(format)
	if !ok || f.Encoder == nil {
		return &UnsupportedError{Feature: "encoding " + format}
	}
	if img == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	if c.ctx != nil {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		w = &ctxWriter{ctx: c.ctx, w: w}
	}
	prepared, err := prepareEncode(NewImage(img), f.Encoder, &c)
	if err != nil {
		return err
	}
	return f.Encoder.Encode(w, prepared, opts, &EncodeRequest{Limits: c.resolvedLimits(), Parallelism: workersFor(c.par), Context: ctx})
}

// EncodeBytes is Encode into a new byte slice.
func EncodeBytes(img image.Image, format string, opts any, eopts ...EncodeOption) ([]byte, error) {
	return EncodeBytesContext(context.Background(), img, format, opts, eopts...)
}

// EncodeBytesContext is [EncodeBytes] with the cancellation of [EncodeContext].
func EncodeBytesContext(ctx context.Context, img image.Image, format string, opts any, eopts ...EncodeOption) ([]byte, error) {
	var buf bytes.Buffer
	if err := EncodeContext(ctx, &buf, img, format, opts, eopts...); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// errOptions reports options of the wrong type for a format.
func errOptions(format string, opts any) error {
	return fmt.Errorf("%w: the %s encoder does not take %T options", ErrOperation, format, opts)
}
