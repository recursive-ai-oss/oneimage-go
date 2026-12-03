package oneimage

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sort"
	"sync"
)

// Registry is a set of formats and default limits: a configuration limited to
// the formats a caller chose. The process-wide registry that [RegisterFormat]
// fills serves the package-level functions; a Registry serves any call given
// [WithRegistry] (or [WithEncodeRegistry]). It is safe for concurrent use.
//
// Formats are tried in the order they were added, and the first whose
// signature matches wins, so a catch-all format added last only sees what the
// earlier ones refused.
type Registry struct {
	mu        sync.RWMutex
	formats   []Format
	limits    Limits
	hasLimits bool
}

// NewRegistry returns a registry holding the given formats, in order. A
// format without a name or signature test, or with a name already present,
// makes it fail: the error joins every such failure (see [errors.Join]), each
// an [ErrOperation], and the registry is nil.
func NewRegistry(formats ...Format) (*Registry, error) {
	r := &Registry{}
	var errs []error
	for _, f := range formats {
		if err := r.Add(f); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return r, nil
}

// DefaultRegistry returns a registry holding a copy of the process-wide
// formats at this moment, in registration order. Formats registered later are
// not added to it.
func DefaultRegistry() *Registry { return &Registry{formats: Formats()} }

// Add appends a format. An empty name, a missing Sniff or a name that is
// already present (ignoring ASCII case) is an [ErrOperation].
func (r *Registry) Add(f Format) error {
	if f.Name == "" || f.Sniff == nil {
		return fmt.Errorf("%w: a format needs a name and a Sniff function", ErrOperation)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := lookupIn(r.formats, f.Name); ok {
		return fmt.Errorf("%w: format %q is already in the registry", ErrOperation, f.Name)
	}
	r.formats = append(r.formats, f)
	return nil
}

// SetLimits sets the limits calls through this registry use when they carry
// none of their own ([WithLimits] on the call wins). Zero and negative fields
// mean what they mean in [Limits].
func (r *Registry) SetLimits(l Limits) {
	r.mu.Lock()
	r.limits, r.hasLimits = l, true
	r.mu.Unlock()
}

// Limits returns the limits of the registry, resolved: [DefaultLimits] filled
// in for fields never set.
func (r *Registry) Limits() Limits {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.limits.Resolved()
}

// Formats returns the formats in the order they were added.
func (r *Registry) Formats() []Format {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]Format(nil), r.formats...)
}

// Names returns the format names, sorted.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, len(r.formats))
	for i, f := range r.formats {
		names[i] = f.Name
	}
	sort.Strings(names)
	return names
}

// Lookup finds a format by name, ignoring ASCII case, or else by extension,
// as [LookupFormat] does.
func (r *Registry) Lookup(name string) (Format, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return lookupFormatIn(r.formats, name)
}

// ForExtension finds a format by file extension or path, as
// [FormatForExtension] does.
func (r *Registry) ForExtension(ext string) (Format, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return forExtensionIn(r.formats, ext)
}

// Detect returns the first format whose signature test accepts head (the
// first [SniffLength] bytes of the data).
func (r *Registry) Detect(head []byte) (Format, bool) {
	if len(head) > SniffLength {
		head = head[:SniffLength]
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return detectIn(r.formats, head)
}

// WithRegistry makes a call use the formats and default limits of r instead
// of the process-wide registry.
func WithRegistry(r *Registry) DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) { c.reg = r })
}

func lookupIn(list []Format, name string) (Format, bool) {
	n := asciiLower(name)
	for _, f := range list {
		if asciiLower(f.Name) == n {
			return f, true
		}
	}
	return Format{}, false
}

// lookupFormatIn finds a format by name and, failing that, by extension.
func lookupFormatIn(list []Format, name string) (Format, bool) {
	if f, ok := lookupIn(list, name); ok {
		return f, true
	}
	return forExtensionIn(list, name)
}

func detectIn(list []Format, head []byte) (Format, bool) {
	for _, f := range list {
		if f.Sniff(head) {
			return f, true
		}
	}
	return Format{}, false
}

// extensionOf is the extension, with its dot and in lower case, that s names:
// the part after the last dot of the last path element, or s itself ("png",
// ".png") when that element has no dot.
func extensionOf(s string) string {
	base := s
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' || s[i] == '\\' {
			base = s[i+1:]
			break
		}
	}
	ext := base
	for i := len(base) - 1; i >= 0; i-- {
		if base[i] == '.' {
			ext = base[i:]
			break
		}
	}
	ext = asciiLower(ext)
	if ext != "" && ext[0] != '.' {
		ext = "." + ext
	}
	return ext
}

func forExtensionIn(list []Format, s string) (Format, bool) {
	ext := extensionOf(s)
	if ext == "" || ext == "." {
		return Format{}, false
	}
	for _, f := range list {
		for _, e := range f.Extensions {
			if asciiLower(e) == ext {
				return f, true
			}
		}
	}
	return Format{}, false
}

// CheckMetadata verifies the metadata blobs against MaxMetadataBytes and
// returns a [*LimitError] when they are too large. Like every Check method it
// resolves the receiver itself, so unset fields mean the defaults. Text entries count with their keyword and text.
func (l Limits) CheckMetadata(format string, m Metadata) error {
	total := int64(m.TotalBytes())
	for _, t := range m.Text {
		total += int64(len(t.Keyword) + len(t.Text))
	}
	return l.CheckMetadataBytes(format, total)
}

// CheckMetadataBytes verifies a metadata size in bytes against
// MaxMetadataBytes.
func (l Limits) CheckMetadataBytes(format string, n int64) error {
	l = l.Resolved()
	if n > l.MaxMetadataBytes {
		return &LimitError{Format: format, Limit: "metadata bytes", Value: n, Max: l.MaxMetadataBytes}
	}
	return nil
}

// CheckFrames verifies a list of frame sizes (as width, height pairs) against
// the frame-count, per-frame, per-dimension and total-pixel limits. It is the
// check a decoder runs on a file's
// declared frames before allocating anything.
func (l Limits) CheckFrames(format string, sizes []image.Point) error {
	l = l.Resolved()
	if len(sizes) > l.MaxFrames {
		return &LimitError{Format: format, Limit: "frames", Value: int64(len(sizes)), Max: int64(l.MaxFrames)}
	}
	var total int64
	for _, s := range sizes {
		if err := l.CheckFrame(format, s.X, s.Y); err != nil {
			return err
		}
		total += int64(s.X) * int64(s.Y)
		if total > l.MaxTotalPixels {
			return &LimitError{Format: format, Limit: "total pixels", Value: total, Max: l.MaxTotalPixels}
		}
	}
	return nil
}

// normalizeInfo completes what a decoder's Identify reported and applies the
// limits that need the whole picture: frame sizes and counts, and metadata.
func normalizeInfo(info Info, lim Limits) (Info, error) {
	if info.NumFrames < 1 {
		info.NumFrames = 1
	}
	if info.Metadata.Orientation == 0 {
		info.Metadata.Orientation = exifOrientation(info.Metadata.Exif)
	}
	info.HasICC = info.HasICC || len(info.Metadata.ICC) > 0
	info.HasExif = info.HasExif || len(info.Metadata.Exif) > 0
	info.HasXMP = info.HasXMP || len(info.Metadata.XMP) > 0
	if len(info.FrameInfo) == 0 {
		// A decoder that lists no frames declares Frames pictures of the
		// canvas size; the count is bounded before the list is built.
		if info.NumFrames > lim.MaxFrames {
			return Info{}, &LimitError{Format: info.Format, Limit: "frames", Value: int64(info.NumFrames), Max: int64(lim.MaxFrames)}
		}
		for i := 0; i < info.NumFrames; i++ {
			info.FrameInfo = append(info.FrameInfo, FrameInfo{Width: info.Width, Height: info.Height})
		}
	}
	sizes := make([]image.Point, len(info.FrameInfo))
	for i, f := range info.FrameInfo {
		sizes[i] = image.Point{X: f.Width, Y: f.Height}
	}
	if err := lim.CheckFrames(info.Format, sizes); err != nil {
		return Info{}, err
	}
	if err := lim.CheckMetadata(info.Format, info.Metadata); err != nil {
		return Info{}, err
	}
	return info, nil
}

// ErrSourceChanged marks a source that changed between being opened and its
// pixels being read. See [WithSourceCheck].
var ErrSourceChanged = errors.New("oneimage: source changed since it was opened")

// SourceChangedError is the error a [Source] returns when its change check
// fails. It matches [ErrSourceChanged] and [ErrOperation].
type SourceChangedError struct {
	// Err is what the check reported.
	Err error
}

// Error describes the failed check.
func (e *SourceChangedError) Error() string {
	if e.Err != nil {
		return ErrSourceChanged.Error() + ": " + e.Err.Error()
	}
	return ErrSourceChanged.Error()
}

// Unwrap exposes the check's own error.
func (e *SourceChangedError) Unwrap() error { return e.Err }

// Is reports a match with ErrSourceChanged and ErrOperation.
func (e *SourceChangedError) Is(target error) bool {
	return target == ErrSourceChanged || target == ErrOperation
}

// EncodeOption configures [Encode] and [EncodeBytes].
type EncodeOption interface{ applyEncode(*encodeConfig) }

type encodeConfig struct {
	par    int
	ctx    context.Context
	limits Limits
	reg    *Registry
}

// resolvedLimits is the call's limits with defaults filled in.
func (c *encodeConfig) resolvedLimits() Limits {
	l := c.limits.Resolved()
	l.par = workersFor(c.par)
	return l
}

// WithEncodeRegistry looks the format up in r instead of the process-wide
// registry.
func WithEncodeRegistry(r *Registry) EncodeOption {
	return encodeOptFunc(func(c *encodeConfig) { c.reg = r })
}

// EncoderInfo describes what an [Encoder] accepts, so the core can prepare
// the image before the encoder sees it. An encoder reports it by implementing
// [InfoEncoder]; the zero value (what an encoder without the method gets)
// means any number of frames in any pixel format.
type EncoderInfo struct {
	// SingleFrame says the encoder writes one picture. [Encode] then passes
	// only the first frame, with a loop count of zero.
	SingleFrame bool
	// PixelFormats lists the formats the encoder reads, most preferred last
	// among equals. [Encode] converts each frame to the best of them (see
	// [BestFormat]) before calling the encoder. Empty means every format.
	PixelFormats []PixelFormat
}

// InfoEncoder is implemented by encoders that restrict their input. It is the
// one place a format states what it takes; new capabilities become fields of
// [EncoderInfo] rather than new interfaces.
type InfoEncoder interface {
	Encoder
	// EncoderInfo reports the encoder's capabilities. It must return the same
	// value every time.
	EncoderInfo() EncoderInfo
}

// EncodeRequest is what an encoder is told about the call it serves. It is
// the last argument of [Encoder.Encode]; the core always passes one, and
// code that calls an encoder directly may pass nil for defaults.
type EncodeRequest struct {
	// Limits are the call's limits with defaults filled in; the image has
	// already been checked against them.
	Limits Limits
	// Parallelism is the most goroutines this encode may use (the call's
	// [WithParallelism], resolved: at least 1). It changes speed only.
	Parallelism int
	// Context is the call's context ([EncodeContext]); never nil. Writes to
	// the destination already stop when it is cancelled; an encoder with long
	// stretches between writes checks it as well.
	Context context.Context
}

// BestFormat picks, from the formats an encoder takes, the one that keeps the
// most of a frame stored in src: the same sample type or the next wider one
// rather than a narrower one, the same colour model (gray widens to RGB only
// when gray is not offered), alpha kept when the source has it. It returns
// false when supported is empty. Among equals the earlier entry wins.
func BestFormat(src PixelFormat, supported []PixelFormat) (PixelFormat, bool) {
	best, bestCost, found := PixelFormat{}, 0, false
	for _, c := range supported {
		cost := 0
		switch {
		case c.Sample.Bits() < src.Sample.Bits():
			cost += 100
		case c.Sample.Bits() > src.Sample.Bits():
			cost += 10
		}
		if c.Sample != src.Sample && (c.Sample == Float16 || c.Sample == Float32 || src.Sample == Float16 || src.Sample == Float32) {
			cost += 5
		}
		switch {
		case c.Model == src.Model:
		case src.Model == Gray && c.Model == RGB:
			cost += 20
		default:
			cost += 1000
		}
		switch {
		case src.HasAlpha() && !c.HasAlpha():
			cost += 500
		case !src.HasAlpha() && c.HasAlpha():
			cost += 2
		case src.HasAlpha() && c.Alpha != src.Alpha:
			cost++
		}
		if !found || cost < bestCost {
			best, bestCost, found = c, cost, true
		}
	}
	return best, found
}

// prepareEncode checks img against the limits and returns the image the
// encoder gets: a shallow copy with a corrected Exif block and, for an
// InfoEncoder, the frames it takes in a format it reads.
func prepareEncode(img *Image, enc Encoder, c *encodeConfig) (*Image, error) {
	if len(img.Frames) == 0 {
		return nil, fmt.Errorf("%w: image has no frames", ErrOperation)
	}
	lim := c.resolvedLimits()
	sizes := make([]image.Point, len(img.Frames))
	for i, f := range img.Frames {
		if f.Image == nil {
			return nil, errNoPixels()
		}
		b := f.Image.Bounds()
		sizes[i] = image.Point{X: b.Dx(), Y: b.Dy()}
	}
	if err := lim.CheckFrames("", sizes); err != nil {
		return nil, err
	}
	if err := lim.CheckMetadata("", img.Metadata); err != nil {
		return nil, err
	}
	out := *img
	out.par = lim.par
	var info EncoderInfo
	if ie, ok := enc.(InfoEncoder); ok {
		info = ie.EncoderInfo()
	}
	if info.SingleFrame && len(out.Frames) > 1 {
		out.Frames, out.LoopCount = out.Frames[:1], 0
	}
	if len(img.Metadata.Exif) > 0 {
		o := img.Metadata.EffectiveOrientation()
		ex, err := ExifForOutput(img.Metadata.Exif, sizes[0].X, sizes[0].Y, o)
		if err != nil {
			ex = nil
		}
		out.Metadata.Exif = ex
	}
	if supported := info.PixelFormats; len(supported) > 0 {
		src := out.Frames
		out.Frames = make([]Frame, len(src))
		for i, f := range src {
			out.Frames[i] = f
			pm := FromImage(f.Image)
			if pm == nil {
				return nil, errNoPixels()
			}
			want, ok := BestFormat(pm.Format, supported)
			if !ok {
				return nil, &UnsupportedError{Feature: "any pixel format"}
			}
			if want != pm.Format {
				q, err := pm.Convert(want)
				if err != nil {
					return nil, err
				}
				pm = q
			}
			out.Frames[i].Image = pm
		}
	}
	return &out, nil
}
