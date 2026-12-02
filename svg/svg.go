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
// Two layers: [Parse], [Document.Render] and [Document.RenderRegion] are
// the low level; each has a Context twin ([ParseContext],
// [Document.RenderContext], [Document.RenderRegionContext], [RenderContext])
// that stops when its context is done. [Render] and [Format] (registered as "svg" with the
// oneimage registry when this package is imported) are the happy path.
//
// Static SVG 1.1 and the parts of SVG 2 and CSS that documents use are
// drawn: shapes, paths, strokes with dashes and markers, gradients and
// patterns, clip paths and masks, groups with opacity, blend modes and
// isolation, use, symbol, nested svg, switch, data: images, the full SVG 1.1
// filter primitive set with the CSS filter functions, and style sheets.
// Animation, scripting and foreignObject are ignored.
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
//   - A pattern tile keeps its exact period; the tile is not rounded up to
//     whole pixels, and a tile whose transforms cancel is snapped to the
//     pixel grid.
//   - Under a rotation or skew a filter runs on the element's own axes and
//     is drawn back through the transform, as browsers do. The region of a
//     filter on an axis-aligned element takes its origin rounded down and its
//     size rounded up separately.
//   - A filter reference that cannot be resolved removes the element
//     (Filter Effects 1), and feConvolveMatrix cases the specification leaves
//     undefined (a bias other than 0 on premultiplied input, edgeMode wrap
//     with a kernel larger than the region) follow the formulas literally.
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
	"io"
	"math"
	"strings"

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

// Limits bounds what one document may cost. A zero field takes its default;
// a negative field is replaced by the default as well, since an unbounded
// document is never wanted. Every bound is checked before the allocation or
// work it guards, and breaking one returns an error matching
// [oneimage.ErrLimit].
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
	// MaxTextCharacters bounds the characters of text, copies made by use
	// included. Default 1 million.
	MaxTextCharacters int
	// MaxInstances bounds the elements drawn through use, symbol, markers,
	// patterns, masks and clip paths. Default 500,000.
	MaxInstances int
	// MaxReferenceDepth bounds chains of references (use to use, clip path
	// to clip path, pattern, marker, filter and mask chains). Default 32.
	MaxReferenceDepth int
	// MaxLayerDepth bounds nested offscreen layers. Default 32.
	MaxLayerDepth int
	// MaxImageDepth bounds nested image documents. Default 3.
	MaxImageDepth int
	// MaxImageBytes bounds one data: payload; MaxTotalImageBytes all of them
	// in a document. Defaults 16 MiB and 64 MiB.
	MaxImageBytes, MaxTotalImageBytes int
	// MaxFilterPixels bounds one filter region in device pixels. Default 64 million.
	MaxFilterPixels int
	// MaxFilterDepth bounds filters nested through feImage. Default 4.
	MaxFilterDepth int
	// MaxPatternTilePixels bounds a pattern tile in device pixels; a larger
	// tile is drawn coarser, not refused. Default 16 million.
	MaxPatternTilePixels int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxDocumentBytes: 32 << 20, MaxElements: 500_000, MaxDepth: 256, MaxAttributesPerElement: 512,
		MaxNameLength: 256, MaxNamespaceBindings: 256, MaxRootTagScanBytes: 1 << 20,
		MaxFilterPrimitives: 256, MaxPathSegments: 4_000_000, MaxCSSBytes: 2 << 20, MaxCSSRules: 20_000,
		MaxCSSMatchSteps: 100_000_000, MaxTextCharacters: 1_000_000, MaxInstances: 500_000,
		MaxReferenceDepth: 32, MaxLayerDepth: 32, MaxImageDepth: 3, MaxImageBytes: 16 << 20,
		MaxTotalImageBytes: 64 << 20, MaxFilterPixels: 64_000_000, MaxFilterDepth: 4,
		MaxPatternTilePixels: 16_000_000,
	}
}

// resolved fills zero and negative fields with the defaults.
func (l Limits) resolved() Limits {
	d := DefaultLimits()
	f := func(v *int, def int) {
		if *v <= 0 {
			*v = def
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
	return l
}

type config struct {
	limits     Limits
	imgLimits  oneimage.Limits
	fontSize   float64
	languages  []string
	noSystem   bool
	fonts      [][]byte
	colls      []*text.FontCollection
	generic    map[string][]string
	fallback   []string
	imageDepth int
	budget     *sharedBudget
	fh         *fontHolder
	colour     *colourHolder
}

// sharedBudget is what nested image documents share with their parent.
type sharedBudget struct {
	imageBytes int64
	segments   int64
	textChars  int64
}

// Option configures parsing and rendering.
type Option func(*config)

// WithLimits sets the document limits; zero fields keep their defaults.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithImageLimits sets the oneimage limits that bound the output raster and
// the decoding of embedded images. The default is [oneimage.DefaultLimits].
func WithImageLimits(l oneimage.Limits) Option { return func(c *config) { c.imgLimits = l } }

// WithDefaultFontSize sets the size in CSS pixels of the medium font: the
// size of text, and the em of lengths, that nothing in the document sets.
// The default is 16, as in browsers.
func WithDefaultFontSize(px float64) Option {
	return func(c *config) {
		if px > 0 && !math.IsInf(px, 0) && !math.IsNaN(px) {
			c.fontSize = px
		}
	}
}

// WithLanguages sets the user's languages, most preferred first, that
// systemLanguage is tested against. The default is "en".
func WithLanguages(langs ...string) Option {
	return func(c *config) { c.languages = append([]string(nil), langs...) }
}

// WithSystemFonts allows (the default) or forbids installed fonts. This
// library never reads the file system, so the setting only records the
// caller's intent for text rendering; fonts come from [WithFont].
func WithSystemFonts(allow bool) Option { return func(c *config) { c.noSystem = !allow } }

// WithFont registers a font file (TrueType, OpenType, TTC, WOFF) for text.
func WithFont(data []byte) Option {
	return func(c *config) { c.fonts = append(c.fonts, data) }
}

// WithFonts adds every face of a font collection to the fonts text can use,
// after those given with [WithFont]; a collection filled with
// [text.FontCollection.AddFS] serves a document that way. The collection is
// read when the first text is drawn, so it should not change during a render.
// A nil collection is ignored.
func WithFonts(c *text.FontCollection) Option {
	return func(cfg *config) {
		if c != nil {
			cfg.colls = append(cfg.colls, c)
		}
	}
}

// WithGenericFamily sets the families tried, in order, for a CSS generic
// family name (serif, sans-serif, monospace, cursive, fantasy).
func WithGenericFamily(generic string, families ...string) Option {
	return func(c *config) {
		if c.generic == nil {
			c.generic = map[string][]string{}
		}
		c.generic[asciiLower(generic)] = append([]string(nil), families...)
	}
}

// WithFallbackFamilies sets the families tried, in order, for characters the
// document's own font-family list cannot show.
func WithFallbackFamilies(families ...string) Option {
	return func(c *config) { c.fallback = append([]string(nil), families...) }
}

func newConfig(opts []Option) *config {
	c := &config{fontSize: 16, languages: []string{"en"}}
	for _, o := range opts {
		o(c)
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
var ErrNotSVG = errors.New("svg: the document root is not an svg element")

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
		return nil, fmt.Errorf("%w: %w", &oneimage.FormatError{Format: formatName, Msg: "the document root is not an svg element"}, ErrNotSVG)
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
	c.budget.segments += int64(n)
	if c.budget.segments > int64(c.limits.MaxPathSegments) {
		return errLimit("path segments", c.budget.segments, int64(c.limits.MaxPathSegments))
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
			return errFormat("the document has no size")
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
// size in pixels, rounded up. A root start tag that does not end within
// [Limits.MaxRootTagScanBytes] is a limit error; a document whose root
// gives no size is parsed whole.
func Identify(data []byte, opts ...Option) (width, height int, err error) {
	cfg := newConfig(opts)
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
