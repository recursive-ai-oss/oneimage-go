// Package svg renders SVG documents to pixels, written for oneimage.
//
// A document is read by a strict, bounded XML parser (no DOCTYPE, no
// entities beyond the five predefined ones and numeric references), styled
// by a CSS subset, and drawn at any output size and for any region of it, so
// a request for a 400 px thumbnail rasterises at 400 px instead of scaling a
// larger picture. Nothing a document names outside itself is ever opened:
// an external reference is treated as dangling, which SVG defines (an
// image or use draws nothing, a paint server falls back to its fallback
// colour or none, a missing filter removes the element, a missing clip path
// or mask is ignored). Only data: URIs resolve.
//
// Two layers: [Parse], [Read], [Document.Render] and [Document.RenderRegion]
// are the low level; each has a Context twin ([ParseContext], [ReadContext],
// [Document.RenderContext], [Document.RenderRegionContext]) that stops when
// its context is done. [Render] (with its twin [RenderContext]) and [Format]
// (registered as "svg" with the oneimage registry when this package is
// imported) are the happy path.
//
// A render takes a width and a height in pixels: both zero is the natural
// size, one zero side follows the document's aspect ratio. The fonts of text
// come from [WithFont] and [WithFonts] only; the package never reads installed
// fonts. Every [Limits] field follows one rule: zero is the default, negative
// switches the bound off ([UnrestrictedLimits]).
//
// Static SVG 1.1 and the parts of SVG 2 and CSS that documents use are
// drawn: shapes, paths, strokes with dashes and markers, gradients and
// patterns, clip paths (a clipPath element, or the clip-path property as a
// basic shape or geometry box) and masks, groups with opacity, blend modes and
// isolation, use, symbol, nested svg, switch, data: images, the full SVG 1.1
// filter primitive set with the CSS filter functions, and style sheets that
// may also set the geometry properties (x, y, width, height, rx, ry, cx, cy
// and r). Animation, scripting and foreignObject are ignored.
//
// # Deliberate behaviour
//
// These follow the specifications or browsers where renderers that
// sample or snap differ:
//
//   - Anti-aliasing uses exact area coverage, so edges, decoration bars and
//     one-unit frames at the border differ from renderers that sample (by a
//     few levels on the pixels they touch). With anti-aliasing off a pixel
//     is drawn when its centre is inside the shape, an edge exactly through
//     the centre counting as outside.
//   - A pattern tile whose transforms cancel is sampled on the pixel grid
//     without smoothing; the reference smooths it.
//   - Under a rotation or skew a filter runs on the element's own axes and
//     is drawn back through the transform, as browsers do. The region of a
//     filter on an axis-aligned element takes its origin rounded down and its
//     size rounded up separately.
//   - A filter reference that cannot be resolved removes the element
//     (Filter Effects 1), and feConvolveMatrix cases the specification leaves
//     undefined (a bias other than 0 on premultiplied input, edgeMode wrap
//     with a kernel larger than the region) follow the formulas literally.
//   - clip-path accepts inset(), circle(), ellipse(), polygon(), path(), shape(),
//     rect() and xywh() with a geometry box, or a box alone (CSS Masking 1
//     section 5.1). Without a box the reference box is the stroke bounding
//     box; view-box sits at the origin of the user coordinate system with the
//     size of the nearest viewBox or viewport; a value that does not parse
//     clips nothing. mix-blend-mode and isolation are CSS properties only,
//     not presentation attributes.
//   - CSS width and height size a rect, an image and the outermost svg only
//     (a nested svg, use and symbol keep their attributes); x and y also
//     place a nested svg. A filter on a rect, circle or ellipse of zero
//     size, a path with no segments, an empty polygon or polyline, or an
//     image of zero width or height draws nothing, as the element is not
//     rendered.
//   - The translate, rotate and scale properties apply before transform
//     (CSS Transforms 2); the reference box of their percentages and of
//     transform-origin is the nearest viewport unless transform-box says
//     otherwise. They are CSS properties only: the rotate attribute of text
//     keeps its meaning.
//   - mask-image takes a list of layers: linear-gradient(), radial-gradient()
//     and conic-gradient() (and their repeating forms), url() of a data:
//     picture or of a mask element. Each layer has its own mask-mode,
//     mask-composite, mask-size, mask-position, mask-repeat, mask-origin and
//     mask-clip (CSS Masking 1 section 7), with border-box and margin-box
//     meaning the stroke bounding box, padding-box and content-box the fill
//     bounding box. These are CSS properties only. A url() of anything but a
//     data: picture is an empty layer, which masks the element out. The mask
//     shorthand takes only a url() of a mask element.
//   - A filter result is tainted when it comes from an feFlood whose
//     flood-color is currentcolor, or from a primitive with a tainted input.
//     An feDisplacementMap whose displacement map is tainted passes its
//     input through (Filter Effects 1 sections 15.1 and 15.2). An
//     feConvolveMatrix with a divisor of 0 uses the sum of its kernel, as
//     when none is given.
//   - [Document.ApplyFilter] runs a filter element over a picture that did
//     not come from the document.
//   - Text: font-weight is any number from 1 to 1000 (CSS Fonts 4), and a
//     weight of 600 or more takes the bold face when no face lies between.
//
// A marker is never drawn inside itself, directly or through a use element,
// and a loop of masks is cut at the element that closes it, in document
// order.
package svg

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	stdcolor "image/color"
	"io"
	"math"
	"strings"
	"sync/atomic"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/flate"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/text"
)

const formatName = "svg"

func errFormat(msg string, args ...any) error {
	return &oneimage.FormatError{Format: formatName, Msg: fmt.Sprintf(msg, args...)}
}

func errLimit(what string, v, max int64) error {
	return &oneimage.LimitError{Format: formatName, Limit: what, Value: v, Max: max}
}

// Limits bounds what one document may cost. A zero field takes its default and
// a negative field switches that bound off, as in [oneimage.Limits]; switching
// one off removes a safety bound, so do it only for documents you trust (see
// [UnrestrictedLimits]). Every bound is checked before the allocation or work
// it guards, and breaking one returns an error matching [oneimage.ErrLimit].
//
// The text and image budgets belong to a render, not to the document and not
// to a band: every render starts them afresh, and a render of more than 4
// million pixels, which is drawn in bands, charges them once. The bands after
// the first redraw the same text and images for their own rows, so such a
// render may repeat that work up to ceil(width*height/4M) times without
// counting it again; a document that fits the limits in one band fits them
// in all.
type Limits struct {
	// MaxDocumentBytes bounds the document, and the output of gzip. Default 32 MiB.
	MaxDocumentBytes int
	// MaxElements bounds the elements read. Default 500,000.
	MaxElements int
	// MaxDepth bounds element nesting; the root is level 1. Default 256.
	MaxDepth int
	// MaxAttributesPerElement counts namespace declarations too. Default 512.
	MaxAttributesPerElement int
	// MaxNameLength bounds element and attribute names, in characters. Default 256.
	MaxNameLength int
	// MaxNamespaceBindings bounds the declarations in scope at once. Default 256.
	MaxNamespaceBindings int
	// MaxRootTagScanBytes bounds how far [Identify] reads for the end of
	// the root start tag. Default 1 MiB.
	MaxRootTagScanBytes int
	// MaxFilterPrimitives bounds the primitives of one filter. Default 256.
	MaxFilterPrimitives int
	// MaxPathSegments bounds the segments of all paths and the points of
	// all polylines in the document. Default 4,000,000.
	MaxPathSegments int
	// MaxCSSBytes bounds all style sheets and style attributes, in
	// characters. Default 2 MiB.
	MaxCSSBytes int
	// MaxCSSRules bounds the rules, one per selector of a list. Default 20,000.
	MaxCSSRules int
	// MaxCSSMatchSteps bounds selector matching work. Default 100 million.
	MaxCSSMatchSteps int
	// MaxTextCharacters bounds the characters of text in one render, copies
	// made by use included. Default 1 million. A render that splits into
	// bands (more than 4 million pixels) counts once, as a one-band render of
	// the same document does; see [Limits] on what the later bands cost.
	MaxTextCharacters int
	// MaxInstances bounds the elements drawn through use, symbol, markers,
	// patterns, masks and clip paths. Elements measured through use for a
	// bounding box, which a gradient, pattern, mask, clip path or filter on
	// it asks for, are counted apart and held to twice as many. Default
	// 500,000.
	MaxInstances int
	// MaxReferenceDepth bounds chains of references (use to use, clip path
	// to clip path, pattern, marker, filter and mask chains). Default 32.
	MaxReferenceDepth int
	// MaxLayerDepth bounds nested offscreen layers. Default 32.
	MaxLayerDepth int
	// MaxImageDepth bounds nested image documents. Default 3.
	MaxImageDepth int
	// MaxImageBytes bounds one data: payload; MaxTotalImageBytes all of them
	// in one render, nested documents included. Defaults 16 MiB and 64 MiB.
	// Both are counted per render: a render that splits into bands counts the
	// payloads once, as a one-band render does.
	MaxImageBytes, MaxTotalImageBytes int
	// MaxFilterPixels bounds one filter region in device pixels. Default 64 million.
	MaxFilterPixels int
	// MaxFilterDepth bounds filters nested through feImage. Default 4.
	MaxFilterDepth int
	// MaxPatternTilePixels bounds a pattern tile in device pixels; a larger
	// tile is drawn coarser, not refused. Default 16 million.
	MaxPatternTilePixels int
	// MaxPaintPasses bounds what one render paints in all, as a multiple of
	// the pixels of the whole picture at the size rendered: what every shape,
	// text and image fills, what every layer composites, and the buffers of
	// masks, clips, filters and pattern tiles, with each copy made by use,
	// markers and patterns counted again. Each shape, buffer and filter
	// primitive counts 256 pixels besides. A small document can ask for any
	// amount of this within the other limits. Every picture may paint 1<<29
	// pixels, whatever its size, so that small pictures may hold very many
	// shapes. Default 1,000; dense maps and charts paint about a hundred times
	// their canvas. A region of a picture has the budget of the whole.
	MaxPaintPasses int
	// MaxInstancedContent bounds what references make a render read again: an
	// element drawn through use, a marker, pattern, mask or clip path, or
	// measured through use, and a gradient, pattern, filter or text path each
	// time it is referred to, count 16, each of their attributes and
	// properties 16 more than its characters, and each child 1. It stops a long attribute behind thousands of copies.
	// Default 268,435,456.
	MaxInstancedContent int
	// MaxTotalImagePixels bounds the decoded pixels of the raster pictures
	// embedded in the document that one render draws, added up with each
	// distinct picture counted once. Default 268,435,456.
	MaxTotalImagePixels int
}

// DefaultLimits returns the limits a zero [Limits] stands for.
func DefaultLimits() Limits {
	return Limits{
		MaxDocumentBytes: 32 << 20, MaxElements: 500_000, MaxDepth: 256, MaxAttributesPerElement: 512,
		MaxNameLength: 256, MaxNamespaceBindings: 256, MaxRootTagScanBytes: 1 << 20,
		MaxFilterPrimitives: 256, MaxPathSegments: 4_000_000, MaxCSSBytes: 2 << 20, MaxCSSRules: 20_000,
		MaxCSSMatchSteps: 100_000_000, MaxTextCharacters: 1_000_000, MaxInstances: 500_000,
		MaxReferenceDepth: 32, MaxLayerDepth: 32, MaxImageDepth: 3, MaxImageBytes: 16 << 20,
		MaxTotalImageBytes: 64 << 20, MaxFilterPixels: 64_000_000, MaxFilterDepth: 4,
		MaxPatternTilePixels: 16_000_000, MaxPaintPasses: 1000, MaxInstancedContent: 1 << 28,
		MaxTotalImagePixels: 1 << 28,
	}
}

// UnrestrictedLimits returns limits that are all off. A document read with
// them can use as much time and memory as it asks for, so they are for input
// you trust.
func UnrestrictedLimits() Limits {
	var l Limits
	for _, f := range l.fields() {
		*f = -1
	}
	return l
}

// fields lists the addresses of every limit.
func (l *Limits) fields() []*int {
	return []*int{&l.MaxDocumentBytes, &l.MaxElements, &l.MaxDepth, &l.MaxAttributesPerElement,
		&l.MaxNameLength, &l.MaxNamespaceBindings, &l.MaxRootTagScanBytes, &l.MaxFilterPrimitives,
		&l.MaxPathSegments, &l.MaxCSSBytes, &l.MaxCSSRules, &l.MaxCSSMatchSteps, &l.MaxTextCharacters,
		&l.MaxInstances, &l.MaxReferenceDepth, &l.MaxLayerDepth, &l.MaxImageDepth, &l.MaxImageBytes,
		&l.MaxTotalImageBytes, &l.MaxFilterPixels, &l.MaxFilterDepth, &l.MaxPatternTilePixels,
		&l.MaxPaintPasses, &l.MaxInstancedContent, &l.MaxTotalImagePixels}
}

// resolved fills zero fields with the defaults and turns negative fields into
// a bound too large to matter.
func (l Limits) resolved() Limits {
	d := DefaultLimits()
	f := func(v *int, def int) {
		if *v == 0 {
			*v = def
		} else if *v < 0 {
			*v = math.MaxInt32
		}
	}
	f(&l.MaxDocumentBytes, d.MaxDocumentBytes)
	f(&l.MaxElements, d.MaxElements)
	f(&l.MaxDepth, d.MaxDepth)
	f(&l.MaxAttributesPerElement, d.MaxAttributesPerElement)
	f(&l.MaxNameLength, d.MaxNameLength)
	f(&l.MaxNamespaceBindings, d.MaxNamespaceBindings)
	f(&l.MaxRootTagScanBytes, d.MaxRootTagScanBytes)
	f(&l.MaxFilterPrimitives, d.MaxFilterPrimitives)
	f(&l.MaxPathSegments, d.MaxPathSegments)
	f(&l.MaxCSSBytes, d.MaxCSSBytes)
	f(&l.MaxCSSRules, d.MaxCSSRules)
	f(&l.MaxCSSMatchSteps, d.MaxCSSMatchSteps)
	f(&l.MaxTextCharacters, d.MaxTextCharacters)
	f(&l.MaxInstances, d.MaxInstances)
	f(&l.MaxReferenceDepth, d.MaxReferenceDepth)
	f(&l.MaxLayerDepth, d.MaxLayerDepth)
	f(&l.MaxImageDepth, d.MaxImageDepth)
	f(&l.MaxImageBytes, d.MaxImageBytes)
	f(&l.MaxTotalImageBytes, d.MaxTotalImageBytes)
	f(&l.MaxFilterPixels, d.MaxFilterPixels)
	f(&l.MaxFilterDepth, d.MaxFilterDepth)
	f(&l.MaxPatternTilePixels, d.MaxPatternTilePixels)
	f(&l.MaxPaintPasses, d.MaxPaintPasses)
	f(&l.MaxInstancedContent, d.MaxInstancedContent)
	f(&l.MaxTotalImagePixels, d.MaxTotalImagePixels)
	return l
}

type config struct {
	limits     Limits
	imgLimits  oneimage.Limits
	fontSize   float64
	languages  []string
	fonts      [][]byte
	collFonts  [][]*text.Font // snapshots of the collections given to WithFonts
	generic    map[string][]string
	fallback   []string
	bg         [4]float32 // premultiplied background of every render; zero is none
	imageDepth int
	budget     *sharedBudget
	fh         *fontHolder
	colour     *colourHolder
}

// sharedBudget is what nested image documents share with their parent, and
// what the bands of one render share: atomic, so the total a render is held to
// never depends on how its work is scheduled.
type sharedBudget struct {
	imageBytes atomic.Int64
	segments   atomic.Int64
	// read is the content read again for references (see reread).
	read      atomic.Int64
	textChars atomic.Int64
	// painted is shared by all the bands of a render.
	painted *atomic.Int64
	// maxPaint is what may be painted in all.
	maxPaint int64
	tiles    *tileCache
	pictures *pictureSet
}

// newBudget returns a budget that already holds the given path segments.
func newBudget(segments int64) *sharedBudget {
	b := &sharedBudget{painted: new(atomic.Int64), tiles: new(tileCache), pictures: new(pictureSet)}
	b.segments.Store(segments)
	return b
}

// Option configures parsing and rendering: [Parse], [Read], [Identify],
// [Render] and [Format] take them. Options are applied in order, and where two
// set the same thing the later wins; a few collect (see [WithFont]).
type Option interface{ applyOption(*config) }

type optionFunc func(*config)

func (f optionFunc) applyOption(c *config) { f(c) }

// RenderOption configures one render of a [Document].
type RenderOption interface{ applyRender(*renderConfig) }

type renderConfig struct{ bg [4]float32 }

type renderOptionFunc func(*renderConfig)

func (f renderOptionFunc) applyRender(c *renderConfig) { f(c) }

// BackgroundOption is an option that is both an [Option] and a [RenderOption]:
// [WithBackground] returns one, so it can be set for every render of a
// document at [Parse] or for one call of [Document.Render].
type BackgroundOption interface {
	Option
	RenderOption
}

type backgroundOption struct {
	opt optionFunc
	ren renderOptionFunc
}

func (o backgroundOption) applyOption(c *config)       { o.opt(c) }
func (o backgroundOption) applyRender(c *renderConfig) { o.ren(c) }

// WithBackground draws the render over an opaque or translucent colour
// instead of leaving it transparent where nothing is drawn: the document is
// composited source-over onto c. The default is none (fully transparent
// black). Given to [Parse] or [Read] it applies to every render of the
// document; given to [Document.Render] it applies to that call and wins.
func WithBackground(c stdcolor.Color) BackgroundOption {
	r, g, b, a := c.RGBA()
	p := [4]float32{float32(r) / 65535, float32(g) / 65535, float32(b) / 65535, float32(a) / 65535}
	return backgroundOption{
		opt: func(cfg *config) { cfg.bg = p },
		ren: func(rc *renderConfig) { rc.bg = p },
	}
}

// WithLimits sets the document limits; a zero field keeps its default and a
// negative field switches the bound off (see [Limits]).
func WithLimits(l Limits) Option { return optionFunc(func(c *config) { c.limits = l }) }

// WithImageLimits sets the oneimage limits that bound the output raster and
// the decoding of embedded images. The default is [oneimage.DefaultLimits].
func WithImageLimits(l oneimage.Limits) Option {
	return optionFunc(func(c *config) { c.imgLimits = l })
}

// WithDefaultFontSize sets the size in CSS pixels of the medium font: the
// size of text, and the em of lengths, that nothing in the document sets.
// The default is 16, as in browsers. A value that is not positive and finite
// is ignored.
func WithDefaultFontSize(px float64) Option {
	return optionFunc(func(c *config) {
		if px > 0 && !math.IsInf(px, 0) && !math.IsNaN(px) {
			c.fontSize = px
		}
	})
}

// WithLanguages sets the user's languages, most preferred first, that
// systemLanguage is tested against. The default is "en".
func WithLanguages(langs ...string) Option {
	return optionFunc(func(c *config) { c.languages = append([]string(nil), langs...) })
}

// WithFont adds a font file (TrueType, OpenType, TTC, WOFF) to the fonts text
// can use. It may be given many times and together with [WithFonts]; the
// order of the options does not matter: faces from WithFont come first, in
// the order given, then those of the collections given with WithFonts. The
// library never reads installed fonts, so text draws only with fonts given
// this way. A file that is not a font is ignored.
func WithFont(data []byte) Option {
	return optionFunc(func(c *config) { c.fonts = append(c.fonts, data) })
}

// WithFonts adds every face of a font collection to the fonts text can use,
// after those given with [WithFont]; a collection filled with
// [text.FontCollection.AddFS] serves a document that way. The families and
// faces the collection holds when the option is applied are copied, so the
// [Document] stays immutable: later changes to the collection do not reach
// it, and it can be rendered from many goroutines while the caller goes on
// using the collection. A nil collection is ignored. The metafile package's
// WithFonts means the same.
func WithFonts(c *text.FontCollection) Option {
	return optionFunc(func(cfg *config) {
		if c != nil {
			cfg.collFonts = append(cfg.collFonts, protoFonts(c.Families()))
		}
	})
}

// WithGenericFamily sets the families tried, in order, for a CSS generic
// family name (serif, sans-serif, monospace, cursive, fantasy).
func WithGenericFamily(generic string, families ...string) Option {
	return optionFunc(func(c *config) {
		if c.generic == nil {
			c.generic = map[string][]string{}
		}
		c.generic[asciiLower(generic)] = append([]string(nil), families...)
	})
}

// WithFallbackFamilies sets the families tried, in order, for characters the
// document's own font-family list cannot show.
func WithFallbackFamilies(families ...string) Option {
	return optionFunc(func(c *config) { c.fallback = append([]string(nil), families...) })
}

func newConfig(opts []Option) *config {
	c := &config{fontSize: 16, languages: []string{"en"}}
	for _, o := range opts {
		if o != nil {
			o.applyOption(c)
		}
	}
	c.limits = c.limits.resolved()
	c.imgLimits = c.imgLimits.Resolved()
	c.fh = &fontHolder{}
	c.colour = &colourHolder{}
	if c.budget == nil {
		c.budget = &sharedBudget{}
	}
	return c
}

// Document is a parsed, styled SVG document. It is immutable and safe for
// concurrent use; render it as often and at as many sizes as needed.
type Document struct {
	cfg  *config
	root *node
	ids  map[string]*node
	// natural size in user units, and the root's viewBox
	w, h   float64
	vb     viewBox
	hasVB  bool
	aspect aspect
}

// Size returns the natural size of the document in pixels: the root's width
// and height, or the viewBox's size where one side or both are missing.
func (d *Document) Size() (w, h float64) { return d.w, d.h }

// PixelSize is the natural size rounded up to whole pixels (at least 1).
func (d *Document) PixelSize() (w, h int) { return ceilPx(d.w), ceilPx(d.h) }

func ceilPx(v float64) int {
	if v <= 1 {
		return 1
	}
	if v > 1<<24 {
		return 1 << 24
	}
	return int(math.Ceil(v - 1e-9))
}

// ErrNotSVG is wrapped by the format error for data that is not an SVG document.
var ErrNotSVG = errors.New("the document root is not an svg element")

// gzipDataStart returns the offset of the deflate data after the header of
// RFC 1952 section 2.3.
func gzipDataStart(b []byte) (int, error) {
	if len(b) < 18 {
		return 0, errFormat("truncated gzip stream")
	}
	if b[2] != 8 {
		return 0, errFormat("gzip compression method %d is not deflate", b[2])
	}
	flg := b[3]
	i := 10
	if flg&4 != 0 {
		if i+2 > len(b) {
			return 0, errFormat("truncated gzip header")
		}
		i += 2 + int(b[i]) | int(b[i+1])<<8
	}
	for _, bit := range []byte{8, 16} {
		if flg&bit != 0 {
			for i < len(b) && b[i] != 0 {
				i++
			}
			i++
		}
	}
	if flg&2 != 0 {
		i += 2
	}
	if i >= len(b)-8 {
		return 0, errFormat("truncated gzip stream")
	}
	return i, nil
}

// gzipPrefix inflates the first bytes of a gzip stream, ignoring errors, to
// look at the start of the document.
func gzipPrefix(b []byte) []byte {
	i, err := gzipDataStart(b)
	if err != nil {
		return nil
	}
	r := flate.NewReader(strings.NewReader(string(b[i:])))
	buf := make([]byte, 512)
	n, _ := io.ReadFull(r, buf)
	return buf[:n]
}

// gunzip inflates a gzip stream under the document cap, checking the CRC-32
// and length of RFC 1952.
func gunzip(b []byte, lim *Limits, ratio float64) ([]byte, error) {
	i, err := gzipDataStart(b)
	if err != nil {
		return nil, err
	}
	r := flate.NewReader(strings.NewReader(string(b[i:])))
	r.SetLimits(int64(lim.MaxDocumentBytes)+1, ratio)
	var out []byte
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		out = append(out, buf[:n]...)
		if len(out) > lim.MaxDocumentBytes {
			return nil, errLimit("document bytes", int64(len(out)), int64(lim.MaxDocumentBytes))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			var le *oneimage.LimitError
			if errors.As(err, &le) {
				return nil, errLimit("gzip expansion", 0, int64(ratio))
			}
			return nil, errFormat("bad gzip data: %v", err)
		}
	}
	consumed := int(r.Consumed())
	tr := b[i+consumed:]
	if len(tr) < 8 {
		return nil, errFormat("truncated gzip trailer")
	}
	crc := uint32(tr[0]) | uint32(tr[1])<<8 | uint32(tr[2])<<16 | uint32(tr[3])<<24
	isz := uint32(tr[4]) | uint32(tr[5])<<8 | uint32(tr[6])<<16 | uint32(tr[7])<<24
	if crc32.ChecksumIEEE(out) != crc {
		return nil, errFormat("gzip CRC-32 mismatch")
	}
	if isz != uint32(len(out)) {
		return nil, errFormat("gzip length mismatch")
	}
	return out, nil
}

func isGzip(b []byte) bool { return len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b }

// Parse reads a document: plain SVG or gzip-compressed (.svgz).
func Parse(data []byte, opts ...Option) (*Document, error) {
	return ParseContext(context.Background(), data, opts...)
}

// Read reads a document from r, which may deliver plain or gzip-compressed
// SVG, and parses it like [Parse]. It reads at most [Limits.MaxDocumentBytes]
// bytes (a larger input is a limit error), so a reader that never ends costs
// that much memory at most.
func Read(r io.Reader, opts ...Option) (*Document, error) {
	return ReadContext(context.Background(), r, opts...)
}

// ReadContext is [Read] that gives up when ctx is done: it checks before
// reading and again before parsing, and the error wraps ctx.Err().
func ReadContext(ctx context.Context, r io.Reader, opts ...Option) (*Document, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	cfg := newConfig(opts)
	max := int64(cfg.limits.MaxDocumentBytes)
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, errLimit("document bytes", int64(len(data)), max)
	}
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	return parseWith(data, cfg)
}

// ParseContext is [Parse] that gives up when ctx is done: it checks before it
// starts and returns an error wrapping ctx.Err(), so errors.Is(err,
// context.Canceled) holds. Parsing is a single pass bounded by the limits and
// is not interrupted midway.
func ParseContext(ctx context.Context, data []byte, opts ...Option) (*Document, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	return parseWith(data, newConfig(opts))
}

// ctxErr reports the context's error, wrapped, once it is done.
func ctxErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("svg: %w", err)
	}
	return nil
}

func parseWith(data []byte, cfg *config) (*Document, error) {
	lim := &cfg.limits
	if isGzip(data) {
		out, err := gunzip(data, lim, cfg.imgLimits.MaxExpansionRatio)
		if err != nil {
			return nil, err
		}
		data = out
	}
	if len(data) > lim.MaxDocumentBytes {
		return nil, errLimit("document bytes", int64(len(data)), int64(lim.MaxDocumentBytes))
	}
	root, err := parseXML(data, lim)
	if err != nil {
		return nil, err
	}
	if root.name != "svg" || root.ns != nsSVG {
		return nil, &oneimage.FormatError{Format: formatName, Msg: "not an SVG document", Err: ErrNotSVG}
	}
	if err := applyStyles(root, lim); err != nil {
		return nil, err
	}
	d := &Document{cfg: cfg, root: root, ids: map[string]*node{}}
	if err := d.prepare(); err != nil {
		return nil, err
	}
	if err := d.naturalSize(); err != nil {
		return nil, err
	}
	return d, nil
}

// prepare indexes ids and reads the geometry of every shape, counting path
// segments against the limit as it goes.
func (d *Document) prepare() error {
	stack := []*node{d.root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.isText() {
			continue
		}
		if id, ok := n.get("id"); ok && id != "" {
			if _, dup := d.ids[id]; !dup {
				d.ids[id] = n
			}
		}
		if n.ns == nsSVG {
			if err := d.cfg.readShape(n); err != nil {
				return err
			}
		}
		for i := len(n.kids) - 1; i >= 0; i-- {
			stack = append(stack, n.kids[i])
		}
	}
	d.breakMaskCycles()
	return nil
}

func (c *config) countSegments(n int) error {
	if v := c.budget.segments.Add(int64(n)); v > int64(c.limits.MaxPathSegments) {
		return errLimit("path segments", v, int64(c.limits.MaxPathSegments))
	}
	return nil
}

// naturalSize fills in the size from width, height and viewBox (SVG 1.1
// section 5.1.2; a missing side comes from the viewBox's aspect ratio).
func (d *Document) naturalSize() error {
	n := d.root
	if v, ok := n.get("viewBox"); ok {
		if vb, ok := parseViewBox(v); ok {
			d.vb, d.hasVB = vb, true
		}
	}
	d.aspect = defaultAspect
	if v, ok := n.get("preserveAspectRatio"); ok {
		d.aspect = parseAspect(v)
	}
	fs := d.cfg.fontSize
	get := func(name string) (float64, bool, bool) { // value, present, percent
		v, ok := n.get(name)
		if !ok {
			return 0, false, false
		}
		l, ok := parseLength(v)
		if !ok {
			return 0, false, false
		}
		switch l.unit {
		case unitPct:
			return l.v, false, true
		case unitEm:
			return l.v * fs, true, false
		case unitEx:
			return l.v * fs / 2, true, false
		}
		return l.v, true, false
	}
	w, wok, wpct := get("width")
	h, hok, hpct := get("height")
	if wpct && d.hasVB {
		w, wok = d.vb.w*w/100, true
	}
	if hpct && d.hasVB {
		h, hok = d.vb.h*h/100, true
	}
	switch {
	case wok && hok:
	case d.hasVB && wok:
		h = w * d.vb.h / d.vb.w
	case d.hasVB && hok:
		w = h * d.vb.w / d.vb.h
	case d.hasVB:
		w, h = d.vb.w, d.vb.h
	default:
		// No size at all: SVG leaves it undefined; use the extent of the
		// content like browsers do for a replaced element of 100%.
		bw, bh, ok := d.contentExtent()
		if !ok {
			// Nothing to measure (a document that only defines filters or
			// gradients, say): CSS 2 section 10.3.2 gives a replaced element
			// with no intrinsic size 300 x 150.
			bw, bh = 300, 150
		}
		if !wok {
			w = bw
		}
		if !hok {
			h = bh
		}
	}
	if !(w > 0) || !(h > 0) || math.IsInf(w, 0) || math.IsInf(h, 0) {
		return errFormat("the document size %gx%g is not positive", w, h)
	}
	d.w, d.h = w, h
	return nil
}

func (d *Document) contentExtent() (float64, float64, bool) {
	r := newRenderer(d, nil)
	bb, ok := r.bboxChildren(d.root, ident, r.rootStyle(), [2]float64{100, 100}, 0)
	if !ok || bb.x1 <= 0 || bb.y1 <= 0 {
		return 0, 0, false
	}
	return bb.x1, bb.y1, true
}

// Identify reads only the root start tag of data and returns the natural
// size in pixels, rounded up, in a [oneimage.Info] (one frame, 8 bits, with
// alpha). A root start tag that does not end within
// [Limits.MaxRootTagScanBytes] is a limit error; a document whose root gives
// no size is parsed whole.
func Identify(data []byte, opts ...Option) (oneimage.Info, error) {
	cfg := newConfig(opts)
	w, h, err := identifySize(data, cfg)
	if err != nil {
		return oneimage.Info{}, err
	}
	return oneimage.Info{Format: formatName, Width: w, Height: h, NumFrames: 1, BitDepth: 8, HasAlpha: true}, nil
}

func identifySize(data []byte, cfg *config) (int, int, error) {
	if !isGzip(data) {
		if w, h, ok, err := identifyRoot(data, cfg); err != nil || ok {
			return w, h, err
		}
	}
	d, err := parseWith(data, cfg)
	if err != nil {
		return 0, 0, err
	}
	w, h := d.PixelSize()
	return w, h, nil
}

// identifyRoot scans the root start tag for width, height and viewBox.
func identifyRoot(data []byte, cfg *config) (int, int, bool, error) {
	s, err := decodeText(data)
	if err != nil {
		return 0, 0, false, nil
	}
	lim := &cfg.limits
	i := 0
	// Skip declarations, comments and processing instructions before the root.
	for i < len(s) {
		for i < len(s) && isXMLSpace(s[i]) {
			i++
		}
		switch {
		case strings.HasPrefix(s[i:], "<?"):
			e := strings.Index(s[i:], "?>")
			if e < 0 {
				return 0, 0, false, nil
			}
			i += e + 2
		case strings.HasPrefix(s[i:], "<!--"):
			e := strings.Index(s[i:], "-->")
			if e < 0 {
				return 0, 0, false, nil
			}
			i += e + 3
		default:
			goto root
		}
	}
root:
	if i >= len(s) || s[i] != '<' {
		return 0, 0, false, nil
	}
	end := -1
	var q byte
	limit := min(len(s), i+lim.MaxRootTagScanBytes)
	for j := i + 1; j < limit; j++ {
		c := s[j]
		if q != 0 {
			if c == q {
				q = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			q = c
		} else if c == '>' {
			end = j
			break
		}
	}
	if end < 0 {
		if len(s) > i+lim.MaxRootTagScanBytes {
			return 0, 0, false, errLimit("root start tag scan bytes", int64(len(s)-i), int64(lim.MaxRootTagScanBytes))
		}
		return 0, 0, false, nil
	}
	// Parse the start tag alone as an empty element.
	tag := strings.TrimSuffix(s[i:end], "/") + "/>"
	root, err := parseXML([]byte(tag), lim)
	if err != nil || root.name != "svg" || root.ns != nsSVG {
		return 0, 0, false, nil
	}
	d := &Document{cfg: cfg, root: root, ids: map[string]*node{}}
	if _, okW := root.get("width"); !okW {
		if _, okV := root.get("viewBox"); !okV {
			return 0, 0, false, nil
		}
	}
	if d.naturalSize() != nil {
		return 0, 0, false, nil
	}
	w, h := d.PixelSize()
	return w, h, true, nil
}

// pathFromBuilder is used by shape reading.
func finishPath(b *geom.Builder) geom.Path {
	p, _ := b.Path()
	return p
}

var _ = image.Rect

// breakMaskCycles drops the mask property of every element that closes a loop
// of masks (SVG 1.1 section 14.4 leaves loops undefined). Masks are walked in
// document order, so which link of a loop is cut does not depend on rendering
// order; every other element of the loop keeps its mask and nothing is
// skipped.
func (d *Document) breakMaskCycles() {
	var masks []*node
	stack := []*node{d.root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.isText() {
			continue
		}
		if n.ns == nsSVG && n.name == "mask" {
			masks = append(masks, n)
		}
		for i := len(n.kids) - 1; i >= 0; i-- {
			stack = append(stack, n.kids[i])
		}
	}
	if len(masks) == 0 {
		return
	}
	const (
		white = iota
		gray
		black
	)
	color := map[*node]int{}
	// links lists, in document order, the elements inside m that carry a mask
	// property pointing at a mask element.
	links := func(m *node) []*node {
		var out []*node
		st := []*node{m}
		for len(st) > 0 {
			n := st[len(st)-1]
			st = st[:len(st)-1]
			if n.isText() {
				continue
			}
			if d.maskTarget(n) != nil {
				out = append(out, n)
			}
			for i := len(n.kids) - 1; i >= 0; i-- {
				st = append(st, n.kids[i])
			}
		}
		return out
	}
	type frame struct {
		m     *node
		links []*node
		i     int
	}
	for _, start := range masks {
		if color[start] != white {
			continue
		}
		color[start] = gray
		fs := []frame{{m: start, links: links(start)}}
		for len(fs) > 0 {
			f := &fs[len(fs)-1]
			if f.i == len(f.links) {
				color[f.m] = black
				fs = fs[:len(fs)-1]
				continue
			}
			e := f.links[f.i]
			f.i++
			t := d.maskTarget(e)
			if t == nil {
				continue
			}
			switch color[t] {
			case gray:
				e.set("mask", "none")
			case white:
				color[t] = gray
				fs = append(fs, frame{m: t, links: links(t)})
			}
		}
	}
}

// maskTarget returns the mask element n's mask property names, if any.
func (d *Document) maskTarget(n *node) *node {
	v, ok := n.get("mask")
	if !ok {
		return nil
	}
	id, _, ok := parseURLRef(strings.TrimSpace(v))
	if !ok || id == "" {
		return nil
	}
	if t := d.ids[id]; t != nil && t.ns == nsSVG && t.name == "mask" {
		return t
	}
	return nil
}
