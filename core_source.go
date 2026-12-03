package oneimage

import (
	"context"
	"fmt"
	"image"
	"io"
	"sync"
)

// WithValidate makes [Open] decode every frame before returning, so damaged
// pixel data fails at Open instead of at the first read.
func WithValidate(v bool) DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) { c.validate = v })
}

// WithAutoOrient chooses whether the Exif orientation is applied to the
// pixels. [Decode], [Open] and [Thumbnail] apply it by default; false returns
// the pixels as stored, with Metadata.Orientation untouched. With it applied,
// frames are upright, Width and Height are the upright size and
// Metadata.Orientation is 1. A [Decode] that asks for a [WithRegion] or
// [WithScale] keeps the stored orientation unless this is set to true, since
// the region is in stored coordinates.
func WithAutoOrient(v bool) DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) {
		if v {
			c.orient = 1
		} else {
			c.orient = -1
		}
	})
}

// WithFrameLimit asks the decoder to stop after the first n frames (n > 0).
func WithFrameLimit(n int) DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) { c.req.FrameLimit = n })
}

// WithSourceCheck registers a function [Open] and [Source] call before they
// decode pixels after the first load. A non-nil result makes the read fail
// with a [*SourceChangedError] wrapping it. A caller whose bytes come from a
// file stats it when opening and has the check compare size and modification
// time; the library itself never touches files.
func WithSourceCheck(check func() error) DecodeOption {
	return decodeOptFunc(func(c *decodeConfig) { c.check = check })
}

// Source is an image file opened for reading: its facts are known at once and
// its pixels are decoded when first asked for, frame by frame, and kept until
// [Source.Release]. Region reads decode only the needed part when the format's
// decoder can.
//
// Opening reads the header facts only (see [Identify]); damaged pixel data
// shows at the first read unless [WithValidate] asked for a full decode up
// front. The compressed bytes are held in memory. A Source is safe for
// concurrent use.
type Source struct {
	data   []byte // nil after Release for a Source opened on a ReaderAt
	ra     io.ReaderAt
	size   int64
	format Format
	cfg    decodeConfig
	orient bool // apply the stored orientation to the pixels
	stored int  // the file's orientation, 1 to 8

	info Info // as reported, with orientation applied when orient is set

	mu     sync.Mutex
	frames []Frame // decoded so far, in order, upright when orient is set
	meta   Metadata
	full   bool // all frames are in frames
	loops  int
	img    *Image // the decoded image's other facts (Format, Details)
}

// Open opens an image held in memory. The data is used without copying and
// must not change while the Source is in use. Options: [WithLimits],
// [WithValidate], [WithAutoOrient], [WithFormat], [WithRegistry],
// [WithSourceCheck].
func Open(data []byte, opts ...DecodeOption) (*Source, error) {
	return OpenContext(context.Background(), data, opts...)
}

// OpenContext is [Open] with a context: opening, and every later read of the
// returned Source ([Source.Frame], [Source.Region], [Source.Bands], ...), stops
// with ctx.Err() once ctx is cancelled. The Source keeps ctx for its whole
// life, so give it one that outlives the reads you want to make.
func OpenContext(ctx context.Context, data []byte, opts ...DecodeOption) (*Source, error) {
	c := newDecodeConfig(opts).withContext(ctx)
	if err := c.cancelled(); err != nil {
		return nil, err
	}
	f, err := c.pick(data)
	if err != nil {
		return nil, err
	}
	info, err := identifyBytes(data, c)
	if err != nil {
		return nil, err
	}
	return newSource(c, f, info, data)
}

// newSource builds the Source for an opened file; data is nil when the format
// is read through a ReaderAt.
func newSource(c *decodeConfig, f Format, info Info, data []byte) (*Source, error) {
	s := &Source{data: data, format: f, cfg: *c, orient: c.orient >= 0}
	s.info = info
	s.stored = info.Metadata.Orientation
	if s.orient {
		o := info.Metadata.Orientation
		if o >= 5 && o <= 8 {
			s.info.Width, s.info.Height = info.Height, info.Width
			s.info.FrameInfo = make([]FrameInfo, len(info.FrameInfo))
			for i, fi := range info.FrameInfo {
				s.info.FrameInfo[i] = FrameInfo{Width: fi.Height, Height: fi.Width, Delay: fi.Delay}
			}
		}
		s.info.Metadata.Orientation = 1
	}
	if c.validate {
		if _, err := s.Image(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// OpenReader is Open for a reader, which is read to its end first (up to
// Limits.MaxInputBytes).
func OpenReader(r io.Reader, opts ...DecodeOption) (*Source, error) {
	return OpenReaderContext(context.Background(), r, opts...)
}

// OpenReaderContext is [OpenReader] with the context of [OpenContext].
func OpenReaderContext(ctx context.Context, r io.Reader, opts ...DecodeOption) (*Source, error) {
	c := newDecodeConfig(opts).withContext(ctx)
	data, err := readAll(c.reader(r), c.req.Limits.MaxInputBytes)
	if err != nil {
		return nil, err
	}
	return OpenContext(ctx, data, opts...)
}

// OpenReaderAt is Open for a random-access source of the given size, such as
// a file the caller opened. The compressed bytes are read once to open the
// Source; [Source.Release] then drops them too, together with the decoded
// pixels, and the next read fetches them from r again (so r must stay open
// while the Source is used; pair it with [WithSourceCheck] to notice a file
// that changed).
func OpenReaderAt(r io.ReaderAt, size int64, opts ...DecodeOption) (*Source, error) {
	return OpenReaderAtContext(context.Background(), r, size, opts...)
}

// OpenReaderAtContext is [OpenReaderAt] with the context of [OpenContext].
func OpenReaderAtContext(ctx context.Context, r io.ReaderAt, size int64, opts ...DecodeOption) (*Source, error) {
	if s, handled, err := openReaderAtDirect(ctx, r, size, opts); handled {
		return s, err
	}
	s, err := OpenReaderContext(ctx, io.NewSectionReader(r, 0, size), opts...)
	if err != nil {
		return nil, err
	}
	s.ra, s.size = r, size
	return s, nil
}

// openReaderAtDirect opens a Source on a ReaderAt without buffering the file
// when the format's decoder reads one itself. handled is false when it does
// not, and the caller buffers the file.
func openReaderAtDirect(ctx context.Context, r io.ReaderAt, size int64, opts []DecodeOption) (s *Source, handled bool, err error) {
	if size < 0 {
		return nil, false, nil
	}
	c := newDecodeConfig(opts).withContext(ctx)
	head := make([]byte, min(size, SniffLength))
	if n, err := r.ReadAt(head, 0); n < len(head) {
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, true, err
	}
	f, err := c.pick(head)
	if err != nil {
		return nil, false, nil
	}
	rad, ok := f.Decoder.(ReaderAtDecoder)
	if !ok {
		return nil, false, nil
	}
	if err := c.cancelled(); err != nil {
		return nil, true, err
	}
	if size > c.req.Limits.MaxInputBytes {
		return nil, true, &LimitError{Format: f.Name, Limit: "input bytes", Value: size, Max: c.req.Limits.MaxInputBytes}
	}
	info, err := rad.IdentifyReaderAt(r, size, c.req.Limits)
	if err == nil {
		if info.Format == "" {
			info.Format = f.Name
		}
		info, err = normalizeInfo(info, c.req.Limits)
	}
	if err != nil {
		return nil, true, err
	}
	c.format, c.ra, c.raSize = f.Name, r, size
	s, err = newSource(c, f, info, nil)
	if err != nil {
		return nil, true, err
	}
	s.ra, s.size = r, size
	return s, true, nil
}

// bytes returns the compressed file, reading it again from the ReaderAt a
// Source was opened on when [Source.Release] dropped it. A file that changed
// or got shorter since is caught by [WithSourceCheck] or by the decoder.
func (s *Source) bytes() ([]byte, error) {
	if s.data != nil {
		return s.data, nil
	}
	if s.ra == nil {
		return nil, fmt.Errorf("%w: the source has no data", ErrOperation)
	}
	if err := s.checkSource(); err != nil {
		return nil, err
	}
	data, err := readAll(io.NewSectionReader(s.ra, 0, s.size), s.cfg.req.Limits.Resolved().MaxInputBytes)
	if err != nil {
		return nil, err
	}
	s.data = data
	return data, nil
}

// Info returns what the file declares. Width, Height, FrameInfo and
// Metadata.Orientation are those of the pixels Source delivers: upright when
// the orientation is applied (the default).
func (s *Source) Info() Info { return s.info }

// NumFrames returns the number of frames the file declares.
func (s *Source) NumFrames() int { return s.info.NumFrames }

// Bounds returns the bounds of the pixels (origin at zero).
func (s *Source) Bounds() image.Rectangle {
	return image.Rect(0, 0, s.info.Width, s.info.Height)
}

// Metadata returns the metadata blobs. With the orientation applied, the
// Orientation field is 1; the Exif block still holds the stored value, and
// [Encode] corrects it on output.
func (s *Source) Metadata() Metadata { return s.info.Metadata }

func (s *Source) checkSource() error {
	if err := s.cfg.cancelled(); err != nil {
		return err
	}
	if s.cfg.check == nil {
		return nil
	}
	if err := s.cfg.check(); err != nil {
		return &SourceChangedError{Err: err}
	}
	return nil
}

// decodeUpTo makes sure frames [0, n) are decoded.
func (s *Source) decodeUpTo(n int) error {
	if n > s.info.NumFrames {
		return fmt.Errorf("%w: frame %d of %d", ErrOperation, n-1, s.info.NumFrames)
	}
	if s.full || len(s.frames) >= n {
		return nil
	}
	if err := s.checkSource(); err != nil {
		return err
	}
	c := s.cfg
	c.req.FrameLimit = n
	if n >= s.info.NumFrames {
		c.req.FrameLimit = 0
	}
	var data []byte
	if c.ra == nil {
		var err error
		if data, err = s.bytes(); err != nil {
			return err
		}
	}
	img, err := decodeBytes(data, &c)
	if err != nil {
		return err
	}
	frames, meta, err := s.upright(img)
	if err != nil {
		return err
	}
	s.frames, s.meta, s.img, s.loops = frames, meta, img, img.LoopCount
	s.full = len(frames) >= s.info.NumFrames
	return nil
}

// upright applies the stored orientation to every frame when it is wanted.
func (s *Source) upright(img *Image) ([]Frame, Metadata, error) {
	meta := img.Metadata
	if !s.orient {
		return img.Frames, meta, nil
	}
	o := meta.Orientation
	meta.Orientation = 1
	if o == 1 {
		return img.Frames, meta, nil
	}
	out := make([]Frame, len(img.Frames))
	for i, f := range img.Frames {
		pm := FromImage(f.Image)
		if pm == nil {
			return nil, meta, errNoPixels()
		}
		q, err := Orient(pm, o)
		if err != nil {
			return nil, meta, err
		}
		out[i] = Frame{Image: q, Delay: f.Delay}
	}
	return out, meta, nil
}

// Frame returns frame i (0-based), decoding it, and the frames before it that
// compositing needs, when first asked. An index outside the file is an
// [ErrOperation].
func (s *Source) Frame(i int) (Frame, error) {
	if i < 0 || i >= s.info.NumFrames {
		return Frame{}, fmt.Errorf("%w: frame %d of %d", ErrOperation, i, s.info.NumFrames)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.decodeUpTo(i + 1); err != nil {
		return Frame{}, err
	}
	if i >= len(s.frames) {
		return Frame{}, &FormatError{Format: s.format.Name, Msg: "decoder returned fewer frames than declared"}
	}
	return s.frames[i], nil
}

// Image decodes every frame and returns the whole image: frames, loop count,
// metadata and the format's details.
func (s *Source) Image() (*Image, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.decodeUpTo(s.info.NumFrames); err != nil {
		return nil, err
	}
	out := *s.img
	out.Frames = append([]Frame(nil), s.frames...)
	out.Metadata = s.meta
	return &out, nil
}

// Region returns the rectangle r (in the coordinates of the delivered, upright
// pixels) of frame i as a new Pixmap with bounds at the origin. It equals the
// same rectangle cropped from the whole frame. A decoder that can decode a
// region (see [CapRegion]) is asked for just that part when the frame is not
// already decoded and no orientation has to be applied; otherwise the frame is
// decoded and kept, and the region copied from it. A rectangle that is empty or
// not inside the frame is an [ErrOperation].
func (s *Source) Region(i int, r image.Rectangle) (*Pixmap, error) {
	if i < 0 || i >= s.info.NumFrames {
		return nil, fmt.Errorf("%w: frame %d of %d", ErrOperation, i, s.info.NumFrames)
	}
	fb := s.info.FrameInfo[i]
	if r.Empty() || !r.In(image.Rect(0, 0, fb.Width, fb.Height)) {
		return nil, fmt.Errorf("%w: region %v lies outside the %dx%d frame", ErrOperation, r, fb.Width, fb.Height)
	}
	{
		// Only the region's rows are held while it is read.
		var out *Pixmap
		handled, err := s.rowsDirect(i, r, 256, func(b *Pixmap) error {
			if out == nil {
				if err := s.cfg.req.Limits.Resolved().CheckFrameBytes(s.format.Name, r.Dx(), r.Dy(), b.Format.BytesPerPixel()); err != nil {
					return err
				}
				out = NewPixmap(image.Rect(0, 0, r.Dx(), r.Dy()), b.Format)
			}
			return out.CopyFromImage(b, 0, b.Rect.Min.Y)
		})
		if handled {
			if err != nil {
				return nil, err
			}
			if out != nil {
				return out, nil
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	caps := s.format.Decoder.Capabilities()
	if len(s.frames) <= i && !s.full && caps&(CapRegion|CapRandomAccess) != 0 && s.noRotation() {
		if err := s.checkSource(); err != nil {
			return nil, err
		}
		c := s.cfg
		c.req.FrameLimit = i + 1
		c.req.Region = r
		var data []byte
		if c.ra == nil {
			var err error
			if data, err = s.bytes(); err != nil {
				return nil, err
			}
		}
		img, err := decodeBytes(data, &c)
		if err != nil {
			return nil, err
		}
		if i < len(img.Frames) {
			if pm := FromImage(img.Frames[i].Image); pm != nil {
				return pm.Clone(), nil
			}
		}
	}
	if err := s.decodeUpTo(i + 1); err != nil {
		return nil, err
	}
	pm := FromImage(s.frames[i].Image)
	if pm == nil {
		return nil, errNoPixels()
	}
	sub := pm.SubImage(r.Add(pm.Rect.Min)).(*Pixmap).Clone()
	sub.Rect = sub.Rect.Sub(sub.Rect.Min)
	return sub, nil
}

// noRotation reports whether the pixels need no orientation change, so a
// decoder's region is the delivered region.
func (s *Source) noRotation() bool { return !s.orient || s.stored == 1 }

// Release drops the decoded pixels (and, for a Source opened on a ReaderAt,
// the compressed bytes); the next read decodes again. The facts
// from Open stay.
func (s *Source) Release() {
	s.mu.Lock()
	s.frames, s.full, s.img = nil, false, nil
	if s.ra != nil {
		s.data = nil
	}
	s.mu.Unlock()
}
