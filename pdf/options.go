package pdf

import (
	"image/color"
	"math"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/fonts"

	"recursiveai.org/go/oneimage"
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
// "trim-box" or "art-box".
func (b Box) String() string {
	switch b {
	case MediaBox:
		return "media-box"
	case BleedBox:
		return "bleed-box"
	case TrimBox:
		return "trim-box"
	case ArtBox:
		return "art-box"
	}
	return "crop-box"
}

// ParseBox reads a name written by [Box.String].
func ParseBox(s string) (Box, error) {
	for _, b := range []Box{CropBox, MediaBox, BleedBox, TrimBox, ArtBox} {
		if b.String() == s {
			return b, nil
		}
	}
	return 0, oneimage.ErrOperation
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

// String is "view", "print" or "none".
func (a Annotations) String() string {
	switch a {
	case AnnotationsPrint:
		return "print"
	case AnnotationsNone:
		return "none"
	}
	return "view"
}

// DefaultDPI is the resolution pages are drawn at when none is given.
const DefaultDPI = 150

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
	docLimits  onepdf.Limits
	frameLim   oneimage.Limits
	jbig2, jpx bool
	renderW    int // target size of every page; 0: natural
	renderH    int
	parallel   int
	fonts      onepdf.FontProvider // substitutes for fonts a file does not embed
}

func newConfig(opts []Option) config {
	c := config{
		dpi: DefaultDPI, generate: true, jbig2: true, jpx: true, fonts: fonts.Provider(),
		background: color.NRGBA{255, 255, 255, 255},
	}
	for _, o := range opts {
		if o != nil {
			o(&c)
		}
	}
	c.limits = c.limits.resolved()
	c.frameLim = c.frameLim.Resolved()
	return c
}

// Option configures [Render], [Open], [Format] and the other entry points.
type Option func(*config)

// WithDPI sets the resolution: a page is its box size in points times
// dpi/72 pixels wide and high, rounded to the nearest pixel (at least 1), and
// a page's /UserUnit scales it. The default is [DefaultDPI]. A value that is
// not positive and finite is ignored.
func WithDPI(dpi float64) Option {
	return func(c *config) {
		if dpi > 0 && !math.IsInf(dpi, 0) {
			c.dpi = dpi
		}
	}
}

// WithPages selects the pages that become frames: first is the zero-based
// index of the first page and count how many to draw. A count of zero (the
// default) means every page from first on; a count past the end gives the
// pages there are. A negative first or count is treated as 0.
func WithPages(first, count int) Option {
	return func(c *config) { c.first, c.count = max(first, 0), max(count, 0) }
}

// WithBox chooses the page box that defines the drawn area (default
// [CropBox]).
func WithBox(b Box) Option { return func(c *config) { c.box = b } }

// WithAnnotations chooses which annotations are drawn (default
// [AnnotationsView]).
func WithAnnotations(a Annotations) Option { return func(c *config) { c.annots = a } }

// WithGeneratedAppearances sets whether annotations and form fields that
// store no appearance get one generated, and text fields are rebuilt under
// /NeedAppearances (default true). Off, they are drawn as stored or not at
// all.
func WithGeneratedAppearances(on bool) Option { return func(c *config) { c.generate = on } }

// WithBackground sets the colour the page is drawn on, with straight alpha
// (default opaque white). A transparent background gives the page's content
// alone, as straight-alpha pixels.
func WithBackground(bg color.NRGBA) Option { return func(c *config) { c.background = bg } }

// WithPassword gives the password of an encrypted document: the user or the
// owner password. Without it the empty user password is tried, and when the
// password given does not open the document the empty one is tried too. A
// document none of them opens is an error matching [oneimage.ErrFormat] and
// [onepdf.ErrPassword].
func WithPassword(password string) Option { return func(c *config) { c.password = password } }

// WithLimits sets the render limits (see [Limits]).
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithDocumentLimits sets the limits of the PDF reader and interpreter: how
// much one file may make it parse, decode and run. A zero field takes the
// reader's default and a negative one removes that bound; see [onepdf.Limits].
func WithDocumentLimits(l onepdf.Limits) Option { return func(c *config) { c.docLimits = l } }

// WithFrameLimits sets the limits on the rasters produced: pixels and side of
// a page, number of pages and total pixels, bytes of a frame. The default is
// [oneimage.DefaultLimits].
func WithFrameLimits(l oneimage.Limits) Option { return func(c *config) { c.frameLim = l } }

// WithJBIG2 sets whether JBIG2 images are decoded (default true). Off, a
// JBIG2 image is left out and the rest of the page is drawn.
func WithJBIG2(on bool) Option { return func(c *config) { c.jbig2 = on } }

// WithJPX sets whether JPEG 2000 images are decoded (default true). Off, a
// JPEG 2000 image is left out and the rest of the page is drawn.
func WithJPX(on bool) Option { return func(c *config) { c.jpx = on } }

// WithRenderSize draws every selected page stretched to exactly w by h
// pixels. One zero side follows the page's aspect ratio and both zero (the
// default) draws the natural size; see [oneimage.FitRenderSize]. The page is
// drawn at the final size, not drawn large and reduced.
func WithRenderSize(w, h int) Option { return func(c *config) { c.renderW, c.renderH = w, h } }

// WithParallelism sets how many pages may be drawn at once by [Document.Render]
// (default 1). It changes speed only; the pixels are the same.
func WithParallelism(n int) Option { return func(c *config) { c.parallel = n } }

// WithFontProvider sets where substitutes come from for fonts a file does not
// embed (Arial, Times New Roman, the standard 14). The default is the
// substitute set of onepdf's fonts module (Liberation Sans, Serif and Mono plus
// symbol and maths faces), which is compiled in and needs no setup. A nil
// provider switches substitution off: such text keeps its widths and place but
// draws nothing, unless a provider was registered with onepdf itself. The
// provider is asked first, before any registered ones.
func WithFontProvider(p onepdf.FontProvider) Option { return func(c *config) { c.fonts = p } }
