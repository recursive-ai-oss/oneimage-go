package metafile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"

	"recursiveai.org/go/oneimage"
)

// Limits bounds what the interpreter reads and builds. Every size a record
// declares is checked against its own length and these limits before memory is
// allocated. A zero field takes its default (see [DefaultLimits]) and a
// negative field switches that bound off, as in [oneimage.Limits]; switching
// one off removes a safety bound, so do it only for files you trust (see
// [UnrestrictedLimits]).
//
// Breaking MaxFileBytes, MaxRecords, MaxCommands, MaxSaveDepth,
// MaxTotalBitmapPixels or MaxWork fails the parse with an error that matches
// [oneimage.ErrLimit]. The other limits skip the offending record or object
// with a warning [Diagnostic] and go on.
type Limits struct {
	// MaxFileBytes bounds the input. Default 256 MiB.
	MaxFileBytes int
	// MaxRecords bounds the records read. Default 4 million.
	MaxRecords int
	// MaxCommands bounds the commands produced. Default 8 million.
	MaxCommands int
	// MaxObjects bounds the object table (EMF handles and EMF+ object ids).
	// Default 65536.
	MaxObjects int
	// MaxPathPoints bounds the points of one path. Default 4 million.
	MaxPathPoints int
	// MaxBitmapPixels bounds one bitmap. Default 2^26 (64 Mpixel).
	MaxBitmapPixels int64
	// MaxTotalBitmapPixels bounds all bitmaps decoded in one file. Default 2^28.
	MaxTotalBitmapPixels int64
	// MaxSaveDepth bounds nested saves (GDI SaveDC, EMF+ Save and containers).
	// Default 1024.
	MaxSaveDepth int
	// MaxRegionRectangles bounds the rectangles of one region. Default 1 million.
	MaxRegionRectangles int
	// MaxTextCharacters bounds one string. Default 1 million.
	MaxTextCharacters int
	// MaxDashEntries bounds a custom dash array. Default 1024.
	MaxDashEntries int
	// MaxWork bounds the interpreter's total effort, counted in records, points,
	// pixels/64 and similar units. Default 2^31.
	MaxWork int64
	// MaxEmbeddedEMFBytes bounds the EMF reassembled from a WMF's escape
	// records, checked against the declared size before allocating. Default 64 MiB.
	MaxEmbeddedEMFBytes int
	// MaxNestedDepth bounds metafiles inside EMF+ images. Default 4.
	MaxNestedDepth int
	// MaxPlusObjectBytes bounds one EMF+ object and the sum of its parts.
	// Default 64 MiB.
	MaxPlusObjectBytes int
	// MaxPaintPasses bounds what one render may paint (default 1000): each
	// shape counts the part of the picture its box covers (a line no more
	// than its length times its width), twice under a clip. The sum may not
	// exceed this many times the pixels of the picture at the size rendered,
	// or 1<<29 pixels if that is more.
	MaxPaintPasses int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxFileBytes: 256 << 20, MaxRecords: 4_000_000, MaxCommands: 8_000_000,
		MaxObjects: 65536, MaxPathPoints: 4_000_000, MaxBitmapPixels: 1 << 26,
		MaxTotalBitmapPixels: 1 << 28, MaxSaveDepth: 1024, MaxRegionRectangles: 1_000_000,
		MaxTextCharacters: 1_000_000, MaxDashEntries: 1024, MaxWork: 1 << 31,
		MaxEmbeddedEMFBytes: 64 << 20, MaxNestedDepth: 4, MaxPlusObjectBytes: 64 << 20,
		MaxPaintPasses: 1000,
	}
}

// UnrestrictedLimits returns limits that are all off. A file read with them
// can use as much memory and time as it asks for.
func UnrestrictedLimits() Limits {
	return Limits{MaxFileBytes: -1, MaxRecords: -1, MaxCommands: -1, MaxObjects: -1, MaxPathPoints: -1,
		MaxBitmapPixels: -1, MaxTotalBitmapPixels: -1, MaxSaveDepth: -1, MaxRegionRectangles: -1,
		MaxTextCharacters: -1, MaxDashEntries: -1, MaxWork: -1, MaxEmbeddedEMFBytes: -1,
		MaxNestedDepth: -1, MaxPlusObjectBytes: -1, MaxPaintPasses: -1}
}

// resolved fills zero fields with the defaults and turns negative fields into
// a bound too large to matter.
func (l Limits) resolved() Limits {
	d := DefaultLimits()
	pick := func(v *int, def int) {
		if *v == 0 {
			*v = def
		} else if *v < 0 {
			*v = math.MaxInt32
		}
	}
	pick(&l.MaxFileBytes, d.MaxFileBytes)
	pick(&l.MaxRecords, d.MaxRecords)
	pick(&l.MaxCommands, d.MaxCommands)
	pick(&l.MaxObjects, d.MaxObjects)
	pick(&l.MaxPathPoints, d.MaxPathPoints)
	pick(&l.MaxSaveDepth, d.MaxSaveDepth)
	pick(&l.MaxRegionRectangles, d.MaxRegionRectangles)
	pick(&l.MaxTextCharacters, d.MaxTextCharacters)
	pick(&l.MaxDashEntries, d.MaxDashEntries)
	pick(&l.MaxEmbeddedEMFBytes, d.MaxEmbeddedEMFBytes)
	pick(&l.MaxNestedDepth, d.MaxNestedDepth)
	pick(&l.MaxPlusObjectBytes, d.MaxPlusObjectBytes)
	pick(&l.MaxPaintPasses, d.MaxPaintPasses)
	pick64 := func(v *int64, def int64) {
		if *v == 0 {
			*v = def
		} else if *v < 0 {
			*v = math.MaxInt64
		}
	}
	pick64(&l.MaxBitmapPixels, d.MaxBitmapPixels)
	pick64(&l.MaxTotalBitmapPixels, d.MaxTotalBitmapPixels)
	pick64(&l.MaxWork, d.MaxWork)
	return l
}

// Option configures reading and rendering. One type serves both, and a call
// uses the options it has a use for and ignores the rest:
//
//   - [Parse], [ParseContext], [Read] and [ReadContext] read [WithLimits],
//     [WithEmbeddedEMF] and [WithMeasureText];
//   - [Identify] reads [WithLimits] only;
//   - [Document.Render] and [Document.RenderContext] read [WithRenderSize],
//     [WithAntialiasing], [WithBackground], [WithFonts],
//     [WithFontSubstitutions] and [WithDefaultFamily];
//   - [EMFFormat] and [WMFFormat] keep every option, reading at decode time
//     what Parse and Render would.
//
// Each option's own doc names the calls that read it.
type Option func(*optionSet)

type readConfig struct {
	ctx        context.Context
	limits     Limits
	noEmbedded bool
	measure    func(f FontSpec, text string) float64
}

// cancelled reports the context's error, wrapped, once it is done.
func (c *readConfig) cancelled() error {
	if c.ctx == nil {
		return nil
	}
	return ctxErr(c.ctx)
}

// ctxErr reports the context's error, wrapped, once it is done.
func ctxErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("metafile: %w", err)
	}
	return nil
}

// ctxReader fails reads once its context is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := ctxErr(c.ctx); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// WithLimits sets the limits; a zero field keeps its default and a negative
// field switches the bound off (see [Limits]). Read by Parse, Read, Identify
// and the registered formats.
func WithLimits(l Limits) Option { return func(c *optionSet) { c.limits = l } }

// WithEmbeddedEMF chooses whether a WMF that carries an enhanced metafile in
// its escape records is read through that EMF (the default, true) or through
// its own records (false). Read by Parse, Read and the registered formats;
// Identify reports the header of the file as it is.
func WithEmbeddedEMF(prefer bool) Option { return func(c *optionSet) { c.noEmbedded = !prefer } }

// WithMeasureText supplies text widths, in logical units, for records that
// carry none. It is needed for text alignment and the update-current-position
// mode; without it such text is placed by an estimate of half the font height
// per character. Read by Parse, Read and the registered formats.
func WithMeasureText(f func(font FontSpec, text string) float64) Option {
	return func(c *optionSet) { c.measure = f }
}

func newConfig(opts []Option) readConfig {
	var set optionSet
	for _, o := range opts {
		if o != nil {
			o(&set)
		}
	}
	c := set.readConfig
	c.limits = c.limits.resolved()
	return c
}

// Document is a parsed metafile: its header facts and the command stream.
// Parsing interprets the file once; the document can be walked any number of
// times.
type Document struct {
	info  Info
	cmds  []Command
	diags []Diagnostic
	// passes is Limits.MaxPaintPasses of the read.
	passes int
}

// Info returns the header facts.
func (d *Document) Info() Info { return d.info }

// Commands returns the command stream, BeginPicture first. The slice must not
// be modified.
func (d *Document) Commands() []Command { return d.cmds }

// Diagnostics returns the diagnostics, in stream order; they are also part of
// the command stream.
func (d *Document) Diagnostics() []Diagnostic { return d.diags }

// All iterates over the command stream; use it when the caller wants to stop
// early, to test a context between commands or to switch on command types
// itself. [Document.Play] suits an exporter that handles each type with its own
// function and has no use for early exit; [Document.Commands] returns the same
// stream as a slice, which is the cheap form when the caller needs random access
// or several passes.
func (d *Document) All() iter.Seq[Command] {
	return func(yield func(Command) bool) {
		for _, c := range d.cmds {
			if !yield(c) {
				return
			}
		}
	}
}

// Visitor receives commands by type; any field may be nil. A field is called
// for each command of its type, in stream order, by [Document.Play].
type Visitor struct {
	// BeginPicture receives each [BeginPicture] command.
	BeginPicture func(BeginPicture)
	// Save receives each [Save] command.
	Save func(Save)
	// Restore receives each [Restore] command.
	Restore func(Restore)
	// SetTransform receives each [SetTransform] command.
	SetTransform func(SetTransform)
	// Clip receives each [Clip] command.
	Clip func(Clip)
	// OffsetClip receives each [OffsetClip] command.
	OffsetClip func(OffsetClip)
	// FillPath receives each [FillPath] command.
	FillPath func(FillPath)
	// StrokePath receives each [StrokePath] command.
	StrokePath func(StrokePath)
	// Blit receives each [Blit] command.
	Blit func(Blit)
	// GradientFill receives each [GradientFill] command.
	GradientFill func(GradientFill)
	// DrawText receives each [DrawText] command.
	DrawText func(DrawText)
	// Comment receives each [Comment] command.
	Comment func(Comment)
	// Clear receives each [Clear] command.
	Clear func(Clear)
	// RenderingHints receives each [RenderingHints] command.
	RenderingHints func(RenderingHints)
	// DrawString receives each [DrawString] command.
	DrawString func(DrawString)
	// DrawGlyphs receives each [DrawGlyphs] command.
	DrawGlyphs func(DrawGlyphs)
	// DrawImage receives each [DrawImage] command.
	DrawImage func(DrawImage)
	// Diagnostic receives each [Diagnostic] command.
	Diagnostic func(Diagnostic)
}

// Play calls the visitor's function for each command in order.
func (d *Document) Play(v Visitor) {
	_ = d.PlayContext(context.Background(), v)
}

// PlayContext is [Document.Play] that checks ctx before each command and
// stops with an error wrapping ctx.Err() once it is done, so a visitor that
// does real work per command can be interrupted between commands.
func (d *Document) PlayContext(ctx context.Context, v Visitor) error {
	for _, c := range d.cmds {
		if err := ctxErr(ctx); err != nil {
			return err
		}
		switch c := c.(type) {
		case BeginPicture:
			if v.BeginPicture != nil {
				v.BeginPicture(c)
			}
		case Save:
			if v.Save != nil {
				v.Save(c)
			}
		case Restore:
			if v.Restore != nil {
				v.Restore(c)
			}
		case SetTransform:
			if v.SetTransform != nil {
				v.SetTransform(c)
			}
		case Clip:
			if v.Clip != nil {
				v.Clip(c)
			}
		case OffsetClip:
			if v.OffsetClip != nil {
				v.OffsetClip(c)
			}
		case FillPath:
			if v.FillPath != nil {
				v.FillPath(c)
			}
		case StrokePath:
			if v.StrokePath != nil {
				v.StrokePath(c)
			}
		case Blit:
			if v.Blit != nil {
				v.Blit(c)
			}
		case GradientFill:
			if v.GradientFill != nil {
				v.GradientFill(c)
			}
		case DrawText:
			if v.DrawText != nil {
				v.DrawText(c)
			}
		case Comment:
			if v.Comment != nil {
				v.Comment(c)
			}
		case Clear:
			if v.Clear != nil {
				v.Clear(c)
			}
		case RenderingHints:
			if v.RenderingHints != nil {
				v.RenderingHints(c)
			}
		case DrawString:
			if v.DrawString != nil {
				v.DrawString(c)
			}
		case DrawGlyphs:
			if v.DrawGlyphs != nil {
				v.DrawGlyphs(c)
			}
		case DrawImage:
			if v.DrawImage != nil {
				v.DrawImage(c)
			}
		case Diagnostic:
			if v.Diagnostic != nil {
				v.Diagnostic(c)
			}
		}
	}
	return nil
}

// IsEMF reports whether head, the leading bytes of a file, starts an EMF:
// an EMR_HEADER record of at least 88 bytes with the " EMF" signature.
func IsEMF(head []byte) bool {
	return len(head) >= 44 && le32(head, 0) == 1 && le32(head, 40) == 0x464D4520
}

// IsWMF reports whether head starts a WMF: a placeable header (key
// 0x9AC6CDD7, [MS-WMF] 2.2.2.6) or the standard header's type (1 for memory,
// 2 for disk) and header size of 9 words ([MS-WMF] 2.2.2.1). The version
// field is not tested, so files that state an unusual version still open.
func IsWMF(head []byte) bool {
	if len(head) >= 4 && le32(head, 0) == 0x9AC6CDD7 {
		return true
	}
	if len(head) < 4 {
		return false
	}
	typ, hs := le16(head, 0), le16(head, 2)
	return (typ == 1 || typ == 2) && hs == 9
}

// EMFHeaderLength and WMFHeaderLength are how many leading bytes the format
// signature tests need.
const (
	EMFHeaderLength = 44
	WMFHeaderLength = 6
)

func le16(b []byte, o int) uint16 { return uint16(b[o]) | uint16(b[o+1])<<8 }
func le32(b []byte, o int) uint32 {
	return uint32(b[o]) | uint32(b[o+1])<<8 | uint32(b[o+2])<<16 | uint32(b[o+3])<<24
}

func formatErr(msg string) error {
	return &oneimage.FormatError{Format: "metafile", Msg: msg}
}

func limitErr(what string, value, max int64) error {
	return &oneimage.LimitError{Format: "metafile", Limit: what, Value: value, Max: max}
}

// Read reads at most [Limits.MaxFileBytes] bytes from r and parses them like
// [Parse]; a longer input is a limit error.
func Read(r io.Reader, opts ...Option) (*Document, error) {
	return ReadContext(context.Background(), r, opts...)
}

// ReadContext is [Read] that stops when ctx is done: it fails the read in
// progress and checks again before each record is interpreted. The error
// wraps ctx.Err(), so errors.Is(err, context.Canceled) holds.
func ReadContext(ctx context.Context, r io.Reader, opts ...Option) (*Document, error) {
	c := newConfig(opts)
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(ctxReader{ctx, r}, int64(c.limits.MaxFileBytes)+1))
	if err != nil {
		return nil, err
	}
	return ParseContext(ctx, data, opts...)
}

// Parse interprets a metafile. The kind (EMF or WMF) is detected from the
// bytes. A file whose header is unreadable fails with an error matching
// [oneimage.ErrFormat] (errors.Is, or errors.As with *[oneimage.FormatError]);
// one that breaks a limit with [oneimage.ErrLimit] (errors.As with
// *[oneimage.LimitError]).
// Anything wrong inside the records is a [Diagnostic] and the rest of the
// file is still read.
func Parse(data []byte, opts ...Option) (doc *Document, err error) {
	return ParseContext(context.Background(), data, opts...)
}

// ParseContext is [Parse] that stops when ctx is done. The context is checked
// before each record is interpreted (and before each EMF+ record inside a
// comment), so a cancelled parse reads at most one more record; the error
// wraps ctx.Err(), so errors.Is(err, context.Canceled) holds.
func ParseContext(ctx context.Context, data []byte, opts ...Option) (doc *Document, err error) {
	c := newConfig(opts)
	c.ctx = ctx
	if err := c.cancelled(); err != nil {
		return nil, err
	}
	if len(data) > c.limits.MaxFileBytes {
		return nil, limitErr("file bytes", int64(len(data)), int64(c.limits.MaxFileBytes))
	}
	defer func() {
		// The interpreter is written not to panic; this keeps a bug in it from
		// taking the caller down and reports it as damaged data.
		if r := recover(); r != nil {
			doc, err = nil, formatErr(fmt.Sprint("internal error: ", r))
		}
	}()
	switch {
	case IsEMF(data):
		return parseEMF(data, &c, 0)
	case IsWMF(data):
		return parseWMF(data, &c, 0)
	}
	return nil, formatErr("not an EMF or WMF file")
}

// Identify reads the header facts without interpreting the drawing.
func Identify(data []byte, opts ...Option) (Info, error) {
	c := newConfig(opts)
	if len(data) > c.limits.MaxFileBytes {
		return Info{}, limitErr("file bytes", int64(len(data)), int64(c.limits.MaxFileBytes))
	}
	switch {
	case IsEMF(data):
		return emfInfo(data)
	case IsWMF(data):
		return wmfInfo(data)
	}
	return Info{}, formatErr("not an EMF or WMF file")
}

func errorsIsLimit(err error) bool { return errors.Is(err, oneimage.ErrLimit) }
