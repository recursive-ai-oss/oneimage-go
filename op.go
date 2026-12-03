package oneimage

import (
	"context"
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"
)

// Op is one image operation: an immutable value that carries its parameters,
// can name itself in language-neutral terms, and applies itself to every
// frame of an image.
//
// Operations are built with constructors such as [Resize], [Crop] or
// [Rotate] and run with [Apply] or [Image.Apply]. An Op never changes its
// input: it returns a new image (frames are new pixmaps, metadata is copied)
// or, when the parameters make it an identity (a crop of the whole image, a
// rotation by 360 degrees, a resize to the same size), the input itself.
// Every frame of an animation is processed. Ops are safe for concurrent use.
type Op interface {
	// Name is the operation's snake_case name, such as "resize".
	Name() string
	// Params lists the parameters, defaults included, in a fixed order, as
	// plain values: int, float64, bool, string (an enumerated value in
	// lower-case kebab words), []int (a colour as r, g, b, a in 0..255) or
	// []float64. Together with Name they describe the operation without Go
	// types, so another implementation can rebuild it.
	Params() []Param
	// Apply runs the operation on every frame of img.
	Apply(img *Image) (*Image, error)
}

// Param is one named parameter of an [Op].
type Param struct {
	// Name is the parameter's language-neutral name, such as "sigma".
	Name string
	// Value is its value: a bool, int, float64, string or a slice of int or
	// float64.
	Value any
}

// Apply runs ops on img in order and returns the result. An empty list, or a
// list of identity operations, returns img itself. Errors carry the failing
// operation's name and match [ErrOperation], [ErrLimit] or [ErrUnsupported].
func Apply(img *Image, ops ...Op) (*Image, error) {
	ops = opFuse(ops)
	for _, op := range ops {
		out, err := op.Apply(img)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op.Name(), err)
		}
		img = out
	}
	return img, nil
}

// Apply runs ops on m in order; see [Apply].
func (m *Image) Apply(ops ...Op) (*Image, error) { return Apply(m, ops...) }

// FormatOp writes op as `name(parameter=value, ...)` with the parameters in
// the order Params gives them. Booleans read True or False, colours
// [r, g, b, a], enumerated values are lower-case words.
func FormatOp(op Op) string {
	var b strings.Builder
	b.WriteString(op.Name())
	b.WriteByte('(')
	for i, p := range op.Params() {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(p.Name)
		b.WriteByte('=')
		b.WriteString(formatParamValue(p.Value))
	}
	b.WriteByte(')')
	return b.String()
}

func formatParamValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "none"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	case []int:
		parts := make([]string, len(x))
		for i, n := range x {
			parts[i] = strconv.Itoa(n)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []float64:
		parts := make([]string, len(x))
		for i, n := range x {
			parts[i] = strconv.FormatFloat(n, 'g', -1, 64)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprint(v)
}

// Describe returns the operation graph of running ops on img, one line per
// node, outermost (last) operation first and each input indented two spaces
// further, ending with the decoded source:
//
//	crop(x=1, y=1, width=5, height=5) -> 5x5
//	  gaussian_blur(sigma=1, ...) -> 20x20
//	    decode(format=png, frames=1) -> 40x30
//
// To report each node's size Describe runs the operations on img. An option
// that was passed to an operation which does not read it (WithDither on a
// resize, say) is named after the node as `[ignored: WithDither]`; the doc
// comment of every With option lists the operations that read it.
func Describe(img *Image, ops ...Op) ([]string, error) {
	nodes := make([]string, 0, len(ops)+1)
	nodes = append(nodes, fmt.Sprintf("decode(format=%s, frames=%d) -> %dx%d", orNone(img.Format), len(img.Frames), img.Width(), img.Height()))
	cur := img
	for _, op := range ops {
		out, err := op.Apply(cur)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op.Name(), err)
		}
		cur = out
		node := fmt.Sprintf("%s -> %dx%d", FormatOp(op), cur.Width(), cur.Height())
		if ign := ignoredOptions(op); len(ign) > 0 {
			node += " [ignored: " + strings.Join(ign, ", ") + "]"
		}
		nodes = append(nodes, node)
	}
	lines := make([]string, len(nodes))
	for i := range nodes {
		lines[i] = strings.Repeat("  ", i) + nodes[len(nodes)-1-i]
	}
	return lines, nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// opMapFrames applies fn to every frame's pixmap and returns the new image.
// When fn returns its input for every frame, img itself is returned.
func opMapFrames(img *Image, fn func(*Pixmap) (*Pixmap, error)) (*Image, error) {
	if img == nil || len(img.Frames) == 0 {
		return nil, fmt.Errorf("%w: image without frames", ErrOperation)
	}
	var out *Image
	for i, f := range img.Frames {
		if img.ctx != nil {
			if err := img.ctx.Err(); err != nil {
				return nil, err
			}
		}
		if f.Image == nil {
			return nil, fmt.Errorf("%w: frame %d has no pixels", ErrOperation, i)
		}
		src := FromImage(f.Image)
		if src == nil {
			return nil, fmt.Errorf("%w: frame %d has no pixels", ErrOperation, i)
		}
		dst, err := fn(src)
		if err != nil {
			return nil, err
		}
		// A kernel that saw the cancellation stops early and leaves a partial
		// result; it is never returned.
		if img.ctx != nil {
			if err := img.ctx.Err(); err != nil {
				return nil, err
			}
		}
		if out == nil && dst == f.Image {
			continue
		}
		if out == nil {
			cp := *img
			cp.Frames = make([]Frame, len(img.Frames))
			copy(cp.Frames, img.Frames)
			out = &cp
		}
		out.Frames[i].Image = dst
	}
	if out == nil {
		return img, nil
	}
	return out, nil
}

// Filter selects a resampling kernel.
type Filter uint8

// The resampling filters. FilterAuto, the zero value, picks per axis: Lanczos3
// where the axis shrinks and Catmull-Rom otherwise. FilterBilinear is the
// triangle filter.
const (
	FilterAuto Filter = iota
	FilterNearest
	FilterBox
	FilterBilinear
	FilterCatmullRom
	FilterMitchell
	FilterLanczos2
	FilterLanczos3
	FilterLanczos5
	FilterLanczos8
	FilterHermite
	FilterRobidoux
	FilterRobidouxSharp
	FilterSpline
	FilterWelch
)

var filterNames = [...]string{"auto", "nearest", "box", "bilinear", "catmull-rom", "mitchell", "lanczos2", "lanczos3",
	"lanczos5", "lanczos8", "hermite", "robidoux", "robidoux-sharp", "spline", "welch"}

// String returns the name of the Filter, spelled as its text form and Parse function read it.
func (f Filter) String() string {
	if int(f) < len(filterNames) {
		return filterNames[f]
	}
	return "Filter(" + strconv.Itoa(int(f)) + ")"
}

// ParseFilter reads a filter name as String writes it; "bicubic" and
// "triangle" are accepted as aliases of Catmull-Rom and bilinear. Names are
// compared ignoring ASCII case.
func ParseFilter(s string) (Filter, error) {
	s = asciiLower(s)
	switch s {
	case "bicubic":
		return FilterCatmullRom, nil
	case "triangle":
		return FilterBilinear, nil
	}
	for i, n := range filterNames {
		if n == s {
			return Filter(i), nil
		}
	}
	return 0, fmt.Errorf("%w: unknown filter %q", ErrOperation, s)
}

// Fit says how [Resize] fits an image into a width-by-height box.
type Fit uint8

// The fit modes. The aliases FitMax (contain) and FitCrop (cover) name the
// same behaviour.
const (
	// FitContain scales to the largest size inside the box, keeping the
	// aspect ratio. The result can be smaller than the box in one dimension.
	FitContain Fit = iota
	// FitCover scales to the smallest size covering the box and crops the
	// overflow (placed by the anchor): the result is exactly the box, or
	// smaller when upscaling is off and the image is smaller.
	FitCover
	// FitStretch scales each axis to the box, ignoring the aspect ratio.
	FitStretch
	// FitPad is FitContain on a canvas of exactly the box size, filled with
	// the background around the image.
	FitPad
	// FitBoxPad is FitPad, except an image that already fits in the box is
	// not scaled, only placed.
	FitBoxPad
	// FitMin scales so the result is at least as large as the box in both
	// dimensions without upscaling beyond the original: an image that already
	// reaches the box in either dimension keeps its size.
	FitMin

	FitMax  = FitContain
	FitCrop = FitCover
)

var fitNames = [...]string{"contain", "cover", "stretch", "pad", "box-pad", "min"}

// String returns the name of the Fit, spelled as its text form and Parse function read it.
func (f Fit) String() string {
	if int(f) < len(fitNames) {
		return fitNames[f]
	}
	return "Fit(" + strconv.Itoa(int(f)) + ")"
}

// ParseFit reads a fit name; "max" and "crop" are aliases of contain and
// cover.
func ParseFit(s string) (Fit, error) {
	s = asciiLower(s)
	switch s {
	case "max":
		return FitContain, nil
	case "crop":
		return FitCover, nil
	}
	for i, n := range fitNames {
		if n == s {
			return Fit(i), nil
		}
	}
	return 0, fmt.Errorf("%w: unknown fit %q", ErrOperation, s)
}

// Anchor places a smaller box inside a bigger one: the image on a padded
// canvas, or the window kept by a cover crop.
type Anchor uint8

// The anchors. AnchorSmart only matters for a cover crop, where it picks the
// window with the most detail (the largest sum of Sobel gradient magnitudes
// of the luma, ties to the window nearest the centre); everywhere else it
// behaves like AnchorCenter. A difference that does not split evenly rounds
// the offset down.
const (
	AnchorCenter Anchor = iota
	AnchorTopLeft
	AnchorTop
	AnchorTopRight
	AnchorLeft
	AnchorRight
	AnchorBottomLeft
	AnchorBottom
	AnchorBottomRight
	AnchorSmart
)

var anchorNames = [...]string{"center", "top-left", "top", "top-right", "left", "right", "bottom-left", "bottom", "bottom-right", "smart"}

// String returns the name of the Anchor, spelled as its text form and Parse function read it.
func (a Anchor) String() string {
	if int(a) < len(anchorNames) {
		return anchorNames[a]
	}
	return "Anchor(" + strconv.Itoa(int(a)) + ")"
}

// ParseAnchor reads an anchor name as String writes it.
func ParseAnchor(s string) (Anchor, error) {
	s = asciiLower(s)
	for i, n := range anchorNames {
		if n == s {
			return Anchor(i), nil
		}
	}
	return 0, fmt.Errorf("%w: unknown anchor %q", ErrOperation, s)
}

// Edge says what a sample taken outside the image sees: a transform's source
// beyond the border, or the rows added by [Pad].
type Edge uint8

// The edge modes.
const (
	// EdgeConstant uses the background colour. It is the default.
	EdgeConstant Edge = iota
	// EdgeClamp repeats the border pixel.
	EdgeClamp
	// EdgeMirror reflects the image, repeating the border pixel once (abc
	// reads cba|abc|cba).
	EdgeMirror
	// EdgeWrap tiles the image.
	EdgeWrap
)

var edgeNames = [...]string{"constant", "clamp", "mirror", "wrap"}

// String returns the name of the Edge, spelled as its text form and Parse function read it.
func (e Edge) String() string {
	if int(e) < len(edgeNames) {
		return edgeNames[e]
	}
	return "Edge(" + strconv.Itoa(int(e)) + ")"
}

// ParseEdge reads an edge mode name as String writes it.
func ParseEdge(s string) (Edge, error) {
	s = asciiLower(s)
	for i, n := range edgeNames {
		if n == s {
			return Edge(i), nil
		}
	}
	return 0, fmt.Errorf("%w: unknown edge mode %q", ErrOperation, s)
}

// Axis names the direction of a [Flip].
type Axis uint8

// The flip axes: FlipHorizontal mirrors left to right, FlipVertical top to
// bottom.
const (
	FlipHorizontal Axis = iota
	FlipVertical
)

// String returns the name of the Axis, spelled as its text form and Parse function read it.
func (a Axis) String() string {
	if a == FlipVertical {
		return "vertical"
	}
	return "horizontal"
}

// ParseAxis reads "horizontal" or "vertical".
func ParseAxis(s string) (Axis, error) {
	switch asciiLower(s) {
	case "horizontal":
		return FlipHorizontal, nil
	case "vertical":
		return FlipVertical, nil
	}
	return 0, fmt.Errorf("%w: unknown flip axis %q", ErrOperation, s)
}

// opConfig is what OpOption values fill in.
type opConfig struct {
	ctx        context.Context
	filter     Filter
	fit        Fit
	anchor     Anchor
	noUpscale  bool
	stored     bool // work on stored values instead of linear light
	background color.Color
	edge       Edge
	noExpand   bool
	limits     Limits
	// linearSet and edgeSet record that the caller chose the space or the edge
	// mode, so an operation whose default differs from the zero value can tell.
	linearSet, edgeSet bool
	x                  opExtra
	keepMeta           bool
	par                int
	// setOpts lists the named options the call passed, in order, for Describe.
	setOpts []string
}

// OpOption adjusts an operation built by a constructor such as [Resize] or
// [Rotate]. An option an operation has no use for is ignored; each
// constructor lists the ones it reads.
type OpOption interface{ applyOp(*opConfig) }

func newOpConfig(opts []OpOption) *opConfig {
	c := &opConfig{}
	for _, o := range opts {
		o.applyOp(c)
	}
	c.limits = c.limits.Resolved()
	return c
}

// WithFilter selects the resampling kernel (default [FilterAuto]). Read by
// [Resize], [ThumbnailOp], [ResizeInto], [Rotate], [Affine] and [Perspective].
func WithFilter(f Filter) OpOption { return opOpt("WithFilter", func(c *opConfig) { c.filter = f }) }

// WithFit selects how [Resize] fits the box (default [FitContain]); [ThumbnailOp]
// reads it too.
func WithFit(f Fit) OpOption { return opOpt("WithFit", func(c *opConfig) { c.fit = f }) }

// WithAnchor selects where the box sits when [Resize] or [ThumbnailOp] crops
// or pads (default [AnchorCenter]).
func WithAnchor(a Anchor) OpOption { return opOpt("WithAnchor", func(c *opConfig) { c.anchor = a }) }

// WithUpscale turns enlarging on or off for [Resize] and [ThumbnailOp]
// (default on for Resize; thumbnails turn it off). With it off, a fit that would enlarge keeps the image size.
func WithUpscale(on bool) OpOption {
	return opOpt("WithUpscale", func(c *opConfig) { c.noUpscale = !on })
}

// WithKeepMetadata makes [ThumbnailOp] (and so [Thumbnail], [ThumbnailImage]
// and [Source.Thumbnail]) keep the Exif, XMP, IPTC and text blobs
// it drops by default (they can carry location and other private data). The
// ICC profile is always kept, and the Exif block is corrected for the new size
// and orientation when the image is saved.
func WithKeepMetadata(on bool) OpOption {
	return opOpt("WithKeepMetadata", func(c *opConfig) { c.keepMeta = on })
}

// WithLinear chooses the space an operation works in: true converts sRGB-encoded colour to linear light and back, false
// works on the stored values. Alpha is always premultiplied for the maths.
// The default differs by operation and is stated on each one. Read by
// [Resize], [ThumbnailOp], [ResizeInto], [Rotate], [Affine], [Perspective],
// [BoxBlur], [Convolve], [GaussianBlur], [GaussianSharpen], [Sharpen],
// [Composite], [Fill], [ChannelMixer], [Flatten], [Grayscale],
// [HueSaturationLightness], [Threshold], [BrightnessContrast], [Curves],
// [Exposure], [Gamma], [Invert], [Levels] and [Posterize]; for the tone
// operations "linear" means the sRGB curve.
func WithLinear(on bool) OpOption {
	return opOpt("WithLinear", func(c *opConfig) { c.stored, c.linearSet = !on, true })
}

// WithBackground sets the colour of areas the result has no source for
// (canvas padding, the corners of a rotated image). Read by [Resize],
// [ThumbnailOp], [ResizeInto], [Rotate], [Affine], [Perspective], [Pad],
// [Trim] and [Flatten]. The default is
// transparent black. An image without an alpha channel keeps only the colour.
// color.NRGBA values are used exactly; other colours are converted.
func WithBackground(c color.Color) OpOption {
	return opOpt("WithBackground", func(o *opConfig) { o.background = c })
}

// WithEdge selects what samples outside the source see (default
// [EdgeConstant]; [EdgeClamp] for filters). Read by [Rotate], [Affine],
// [Perspective], [Pad], [BoxBlur], [Convolve], [GaussianBlur],
// [GaussianSharpen], [Sharpen], [BokehBlur], [DetectEdges] and [Sobel].
func WithEdge(e Edge) OpOption {
	return opOpt("WithEdge", func(c *opConfig) { c.edge, c.edgeSet = e, true })
}

// WithExpand chooses whether [Rotate], [Affine] or [Perspective] grows the
// canvas to hold the whole transformed image (the default) or keeps the source
// size.
func WithExpand(on bool) OpOption { return opOpt("WithExpand", func(c *opConfig) { c.noExpand = !on }) }

func (c *opConfig) backgroundParam() []int {
	r, g, b, a := opNRGBA(c.background)
	return []int{int(r), int(g), int(b), int(a)}
}

// opNRGBA returns a colour as straight 8-bit channels; nil is transparent
// black.
func opNRGBA(c color.Color) (r, g, b, a uint8) {
	switch v := c.(type) {
	case nil:
		return 0, 0, 0, 0
	case color.NRGBA:
		return v.R, v.G, v.B, v.A
	case *color.NRGBA:
		return v.R, v.G, v.B, v.A
	}
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	return n.R, n.G, n.B, n.A
}

// checkOutput verifies a result size against the limits.
func (c *opConfig) checkOutput(name string, frames, w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: empty result size %dx%d", ErrOperation, w, h)
	}
	if err := c.limits.CheckFrame(name, w, h); err != nil {
		return err
	}
	return c.limits.CheckTotal(name, frames, w, h)
}

func opFinite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// imgCtx is the context ApplyContext attached to img, or nil.
func imgCtx(img *Image) context.Context {
	if img == nil {
		return nil
	}
	return img.ctx
}
