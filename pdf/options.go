package pdf

import (
	"fmt"
	"image/color"
	"math"
	"strconv"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/fonts"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/enumtext"
)

// Box names the page boundary that defines the area drawn (ISO 32000-2
// 14.11.2).
type Box uint8

// Page boxes. The zero value is the crop box, which is what viewers draw.
const (
	// CropBox is the visible page, limited to the media box; a page without
	// one is drawn by its media box.
	CropBox Box = iota
	// MediaBox is the physical page, whatever the crop box says.
	MediaBox
	// BleedBox, TrimBox and ArtBox are the print boxes. A page that lacks
	// one is drawn by its crop box.
	BleedBox
	TrimBox
	ArtBox
)

// String is the box's kebab-case name: "crop-box", "media-box", "bleed-box",
// "trim-box" or "art-box"; a value outside the five prints as "Box(n)".
func (b Box) String() string {
	switch b {
	case CropBox:
		return "crop-box"
	case MediaBox:
		return "media-box"
	case BleedBox:
		return "bleed-box"
	case TrimBox:
		return "trim-box"
	case ArtBox:
		return "art-box"
	}
	return "Box(" + strconv.Itoa(int(b)) + ")"
}

// ParseBox reads a name written by [Box.String], ignoring ASCII case. An
// unknown name is an error matching [oneimage.ErrOperation] that quotes it.
func ParseBox(s string) (Box, error) {
	b, err := enumtext.Parse([]byte(s), int(ArtBox), Box.String)
	if err != nil {
		return 0, fmt.Errorf("%w: unknown box %q", oneimage.ErrOperation, s)
	}
	return b, nil
}

// MarshalText implements [encoding.TextMarshaler]: the name String returns. It
// fails for a value outside the five boxes.
func (b Box) MarshalText() ([]byte, error) {
	t, err := enumtext.Marshal(b.String())
	if err != nil {
		return nil, fmt.Errorf("%w: cannot write box value %d as text", oneimage.ErrOperation, uint8(b))
	}
	return t, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (b *Box) UnmarshalText(text []byte) error {
	v, err := ParseBox(string(text))
	if err != nil {
		return err
	}
	*b = v
	return nil
}

// Annotations says which annotations are drawn after the page content.
type Annotations uint8

// Annotation modes. The zero value draws what a viewer shows on screen.
const (
	// AnnotationsView draws every annotation that is not hidden and not
	// marked NoView.
	AnnotationsView Annotations = iota
	// AnnotationsPrint draws the annotations that have the Print flag and are
	// not hidden.
	AnnotationsPrint
	// AnnotationsNone draws page content only.
	AnnotationsNone
)

// String is "view", "print" or "none"; a value outside the three prints as
// "Annotations(n)".
func (a Annotations) String() string {
	switch a {
	case AnnotationsView:
		return "view"
	case AnnotationsPrint:
		return "print"
	case AnnotationsNone:
		return "none"
	}
	return "Annotations(" + strconv.Itoa(int(a)) + ")"
}

// ParseAnnotations reads a name written by [Annotations.String], ignoring ASCII
// case. An unknown name is an error matching [oneimage.ErrOperation] that
// quotes it.
func ParseAnnotations(s string) (Annotations, error) {
	a, err := enumtext.Parse([]byte(s), int(AnnotationsNone), Annotations.String)
	if err != nil {
		return 0, fmt.Errorf("%w: unknown annotation mode %q", oneimage.ErrOperation, s)
	}
	return a, nil
}

// MarshalText implements [encoding.TextMarshaler]: the name String returns. It
// fails for a value outside the three modes.
func (a Annotations) MarshalText() ([]byte, error) {
	t, err := enumtext.Marshal(a.String())
	if err != nil {
		return nil, fmt.Errorf("%w: cannot write annotation mode value %d as text", oneimage.ErrOperation, uint8(a))
	}
	return t, nil
}

// UnmarshalText implements [encoding.TextUnmarshaler]; names are compared
// ignoring ASCII case.
func (a *Annotations) UnmarshalText(text []byte) error {
	v, err := ParseAnnotations(string(text))
	if err != nil {
		return err
	}
	*a = v
	return nil
}

// DefaultDPI is the resolution pages are drawn at when none is given.
const DefaultDPI = 150

// DocumentLimits are the limits of the PDF reader and interpreter: how much one
// file may make it parse, decode and run. It is onepdf's type, so a caller
// needs no other import to build one, and its fields and defaults are
// onepdf's: a zero field takes the reader's default and a negative one removes
// that bound.
type DocumentLimits = onepdf.Limits

// FontProvider supplies substitutes for fonts a file does not embed. It is
// onepdf's type; see [WithFontProvider].
type FontProvider = onepdf.FontProvider

// config is the resolved option set.
type config struct {
	dpi        float64
	first      int
	count      int // 0: every page from first
	box        Box
	annots     Annotations
	generate   bool
	background color.NRGBA
	password   string
	limits     Limits
	docLimits  DocumentLimits
	frameLim   oneimage.Limits
	jbig2, jpx bool
	renderW    int // target size of every page; 0: natural
	renderH    int
	parallel   int          // goroutine cap of one call, at least 1
	fonts      FontProvider // substitutes for fonts a file does not embed
}

func newConfig(opts []Option) config {
	c := config{
		dpi: DefaultDPI, generate: true, jbig2: true, jpx: true, fonts: fonts.Provider(),
		background: color.NRGBA{255, 255, 255, 255},
		parallel:   oneimage.Parallelism(),
	}
	// The common options ([oneimage.WithLimits], [oneimage.WithParallelism])
	// are read first, through the core, so the options of this package that
	// follow can refine them.
	var common []oneimage.DecodeOption
	for _, o := range opts {
		if _, ok := o.(*pdfOption); !ok && o != nil {
			common = append(common, o)
		}
	}
	if len(common) > 0 {
		req := oneimage.DecodeRequestOf(common...)
		c.parallel, c.frameLim = max(req.Parallelism, 1), req.Limits
	}
	for _, o := range opts {
		if p, ok := o.(*pdfOption); ok && p != nil {
			p.f(&c)
		}
	}
	c.limits = c.limits.resolved()
	c.frameLim = c.frameLim.Resolved()
	return c
}

// Option configures [Render], [Open], [Format] and the other entry points. The
// options of this package are the functions below that return one; every
// [oneimage.CommonOption] is an Option too, so [oneimage.WithLimits] (the limits
// on the rasters produced) and [oneimage.WithParallelism] (the goroutines one
// call may use) work here as everywhere. The type is sealed: only this package
// and the root package make options.
//
// The options of this package are also [oneimage.DecodeOption] values, so they
// can go to [oneimage.Decode] and the other root calls that read PDF through the
// registered format; a call that is not decoding ignores them.
type Option interface {
	oneimage.CommonOption
}

// pdfOption is an option of this package. It embeds the root's wrapper for the
// value, which is what lets it pass as a common option; this package finds it
// again by type.
type pdfOption struct {
	oneimage.CommonOption
	f func(*config)
}

func opt(f func(*config)) Option {
	o := &pdfOption{f: f}
	o.CommonOption = oneimage.FormatOption(o)
	return o
}

// WithDPI sets the resolution: a page is its box size in points times
// dpi/72 pixels wide and high, rounded to the nearest pixel (at least 1), and
// a page's /UserUnit scales it. The default is [DefaultDPI]. A value that is
// not positive and finite is ignored.
func WithDPI(dpi float64) Option {
	return opt(func(c *config) {
		if dpi > 0 && !math.IsInf(dpi, 0) {
			c.dpi = dpi
		}
	})
}

// WithPages selects the pages that become frames: first is the zero-based
// index of the first page and count how many to draw. A count of zero (the
// default) means every page from first on; a count past the end gives the
// pages there are. A negative first or count is treated as 0. For an arbitrary
// list of pages, open the document once and call [Document.RenderPage] for each.
func WithPages(first, count int) Option {
	return opt(func(c *config) { c.first, c.count = max(first, 0), max(count, 0) })
}

// WithBox chooses the page box that defines the drawn area (default
// [CropBox]).
func WithBox(b Box) Option { return opt(func(c *config) { c.box = b }) }

// WithAnnotations chooses which annotations are drawn (default
// [AnnotationsView]).
func WithAnnotations(a Annotations) Option { return opt(func(c *config) { c.annots = a }) }

// WithGeneratedAppearances sets whether annotations and form fields that
// store no appearance get one generated, and text fields are rebuilt under
// /NeedAppearances (default true). Off, they are drawn as stored or not at
// all.
func WithGeneratedAppearances(on bool) Option { return opt(func(c *config) { c.generate = on }) }

// WithBackground sets the colour the page is drawn on (default opaque white).
// bg is converted to straight (non-premultiplied) 8-bit RGBA once, as
// [color.NRGBAModel] does; a nil colour keeps the default. A transparent
// background gives the page's content alone, as straight-alpha pixels.
func WithBackground(bg color.Color) Option {
	return opt(func(c *config) {
		if bg != nil {
			c.background = color.NRGBAModel.Convert(bg).(color.NRGBA)
		}
	})
}

// WithPassword gives the password of an encrypted document: the user or the
// owner password. Without it the empty user password is tried, and when the
// password given does not open the document the empty one is tried too. A
// document none of them opens is an error matching [ErrPassword] and
// [oneimage.ErrFormat].
func WithPassword(password string) Option { return opt(func(c *config) { c.password = password }) }

// WithRenderLimits sets the render limits (see [Limits]). The limits on the
// rasters produced are [oneimage.WithLimits], and those of the reader
// [WithDocumentLimits].
func WithRenderLimits(l Limits) Option { return opt(func(c *config) { c.limits = l }) }

// WithDocumentLimits sets the limits of the PDF reader and interpreter (see
// [DocumentLimits]).
func WithDocumentLimits(l DocumentLimits) Option { return opt(func(c *config) { c.docLimits = l }) }

// WithJBIG2 sets whether JBIG2 images are decoded (default true). Off, a
// JBIG2 image is left out and the rest of the page is drawn. The switch exists
// so a policy for hostile input can turn off one of the two newest and most
// intricate image decoders (see also [WithJPX]).
func WithJBIG2(on bool) Option { return opt(func(c *config) { c.jbig2 = on }) }

// WithJPX sets whether JPEG 2000 images are decoded (default true). Off, a
// JPEG 2000 image is left out and the rest of the page is drawn. See
// [WithJBIG2] for why the switch exists.
func WithJPX(on bool) Option { return opt(func(c *config) { c.jpx = on }) }

// WithRenderSize draws every selected page stretched to exactly w by h
// pixels. One zero side follows the page's aspect ratio and both zero (the
// default) draws the natural size; see [oneimage.FitRenderSize]. The page is
// drawn at the final size, not drawn large and reduced.
func WithRenderSize(w, h int) Option {
	return opt(func(c *config) { c.renderW, c.renderH = w, h })
}

// WithFontProvider sets where substitutes come from for fonts a file does not
// embed (Arial, Times New Roman, the standard 14). The default is the
// substitute set of onepdf's fonts module (Liberation Sans, Serif and Mono plus
// symbol and maths faces), which is compiled in and needs no setup. A nil
// provider switches substitution off: such text keeps its widths and place but
// draws nothing, unless a provider was registered with onepdf itself. The
// provider is asked first, before any registered ones.
func WithFontProvider(p FontProvider) Option { return opt(func(c *config) { c.fonts = p }) }
