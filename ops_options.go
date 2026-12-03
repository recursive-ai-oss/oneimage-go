package oneimage

import (
	"fmt"
	"image"
	"image/color"
	"strconv"
)

// This file holds the options and enumerations of the tone, filter,
// compositing and analysis operations. Every option is an [OpOption]; an
// operation reads the ones it names and ignores the rest.

// opExtra carries the option values of the tone, filter and compositing
// operations; the zero value is every operation's default.
type opExtra struct {
	opacity    float64
	opacitySet bool
	blend      BlendMode
	comp       AlphaComposition
	channel    Channel
	curve      CurveInterpolation
	bcMode     BrightnessMode
	posterMode PosterizeMode
	perChannel bool
	sigmaY     float64
	sigmaYSet  bool
	upper      color.Color
	lower      color.Color
	noSync     bool
	grayFormat bool
	quantizer  Quantizer
	qalpha     QuantizeAlpha
	dither     Dither
	scale      float64
	scaleSet   bool
	area       image.Rectangle
	maskLuma   bool
	eqLevels   int
	eqClip     bool
	eqLimit    float64
	eqLimitSet bool
	eqTiles    int
	eqMethod   EqualizeMethod
}

// linearOr returns the space the caller chose, or def when none was chosen.
func (c *opConfig) linearOr(def bool) bool {
	if c.linearSet {
		return !c.stored
	}
	return def
}

// edgeOr returns the edge mode the caller chose, or def when none was chosen.
func (c *opConfig) edgeOr(def Edge) Edge {
	if c.edgeSet {
		return c.edge
	}
	return def
}

func opEnumParse(kind, s string, names []string) (int, error) {
	s = asciiLower(s)
	for i, n := range names {
		if n == s {
			return i, nil
		}
	}
	return 0, fmt.Errorf("%w: unknown %s %q", ErrOperation, kind, s)
}

func opEnumName(names []string, i int, kind string) string {
	if i >= 0 && i < len(names) {
		return names[i]
	}
	return kind + "(" + strconv.Itoa(i) + ")"
}

// Channel names the colour channel a per-channel tone operation works on.
type Channel uint8

// The channels. ChannelAll, the zero value, is every colour channel; a gray
// image accepts only ChannelAll.
const (
	ChannelAll Channel = iota
	ChannelRed
	ChannelGreen
	ChannelBlue
)

var channelNames = []string{"all", "red", "green", "blue"}

// String returns the name of the Channel, spelled as its text form and Parse function read it.
func (c Channel) String() string { return opEnumName(channelNames, int(c), "Channel") }

// ParseChannel reads a channel name as String writes it.
func ParseChannel(s string) (Channel, error) {
	i, err := opEnumParse("channel", s, channelNames)
	return Channel(i), err
}

// CurveInterpolation says how [Curves] joins its points.
type CurveInterpolation uint8

// The interpolations. CurveMonotone, the default, is a monotone cubic
// (Fritsch–Carlson) that never overshoots between points; CurveNatural is the
// natural cubic spline, which may.
const (
	CurveMonotone CurveInterpolation = iota
	CurveNatural
)

var curveNames = []string{"monotone", "natural"}

// String returns the name of the CurveInterpolation, spelled as its text form and Parse function read it.
func (c CurveInterpolation) String() string {
	return opEnumName(curveNames, int(c), "CurveInterpolation")
}

// ParseCurveInterpolation reads "monotone" or "natural".
func ParseCurveInterpolation(s string) (CurveInterpolation, error) {
	i, err := opEnumParse("curve interpolation", s, curveNames)
	return CurveInterpolation(i), err
}

// BrightnessMode selects the formula of [BrightnessContrast].
type BrightnessMode uint8

// The modes. BrightnessLinear is the default: a slope of tan((contrast+1)·π/4)
// about mid-gray plus the brightness offset. BrightnessPhotoshopLegacy is the
// integer-era formula (contrast cut to 1/255 steps, brightness scaled by 150).
// BrightnessPhotoshopSmooth is a soft-knee approximation of the current
// Photoshop control: it follows the linear formula through a smooth S-shaped
// ease, and is the identity when both settings are zero.
const (
	BrightnessLinear BrightnessMode = iota
	BrightnessPhotoshopLegacy
	BrightnessPhotoshopSmooth
)

var brightnessNames = []string{"linear", "photoshop-legacy", "photoshop-smooth"}

// String returns the name of the BrightnessMode, spelled as its text form and Parse function read it.
func (m BrightnessMode) String() string { return opEnumName(brightnessNames, int(m), "BrightnessMode") }

// ParseBrightnessMode reads a mode name as String writes it.
func ParseBrightnessMode(s string) (BrightnessMode, error) {
	i, err := opEnumParse("brightness mode", s, brightnessNames)
	return BrightnessMode(i), err
}

// PosterizeMode selects how [Posterize] picks its levels.
type PosterizeMode uint8

// The modes. PosterizeNearest rounds to the nearest of n evenly spaced
// levels. PosterizeBuckets splits the range into n equal buckets and gives
// each the level at its position, so the top bucket reaches full scale.
const (
	PosterizeNearest PosterizeMode = iota
	PosterizeBuckets
)

var posterizeNames = []string{"nearest", "buckets"}

// String returns the name of the PosterizeMode, spelled as its text form and Parse function read it.
func (m PosterizeMode) String() string { return opEnumName(posterizeNames, int(m), "PosterizeMode") }

// ParsePosterizeMode reads "nearest" or "buckets".
func ParsePosterizeMode(s string) (PosterizeMode, error) {
	i, err := opEnumParse("posterize mode", s, posterizeNames)
	return PosterizeMode(i), err
}

// QuantizeAlpha says what [Quantize] does with partial transparency.
type QuantizeAlpha uint8

// QuantizeAlphaFull keeps alpha as part of the colour (the default).
// QuantizeAlphaBinary makes every pixel fully opaque or fully transparent
// first (alpha of 128 and above is opaque).
const (
	QuantizeAlphaFull QuantizeAlpha = iota
	QuantizeAlphaBinary
)

var quantAlphaNames = []string{"full", "binary"}

// String returns the name of the QuantizeAlpha, spelled as its text form and Parse function read it.
func (m QuantizeAlpha) String() string { return opEnumName(quantAlphaNames, int(m), "QuantizeAlpha") }

// ParseQuantizeAlpha reads "full" or "binary".
func ParseQuantizeAlpha(s string) (QuantizeAlpha, error) {
	i, err := opEnumParse("alpha mode", s, quantAlphaNames)
	return QuantizeAlpha(i), err
}

// ParseQuantizer reads a quantizer name as [Quantizer.String] writes it.
func ParseQuantizer(s string) (Quantizer, error) {
	i, err := opEnumParse("quantizer", s, []string{"wu", "octree", "web-safe", "werner"})
	return Quantizer(i), err
}

// ParseDither reads a dither name as [Dither.String] writes it.
func ParseDither(s string) (Dither, error) {
	i, err := opEnumParse("dither", s, ditherNames[:])
	return Dither(i), err
}

// EqualizeMethod selects the algorithm of [HistogramEqualization].
type EqualizeMethod uint8

// The methods. EqualizeGlobal uses one histogram for the whole image.
// EqualizeAdaptiveTile builds a histogram per tile and interpolates between
// the tiles' mappings. EqualizeAdaptiveSlidingWindow uses a window around
// every pixel.
const (
	EqualizeGlobal EqualizeMethod = iota
	EqualizeAdaptiveTile
	EqualizeAdaptiveSlidingWindow
)

var equalizeNames = []string{"global", "adaptive-tile-interpolation", "adaptive-sliding-window"}

// String returns the name of the EqualizeMethod, spelled as its text form and Parse function read it.
func (m EqualizeMethod) String() string { return opEnumName(equalizeNames, int(m), "EqualizeMethod") }

// ParseEqualizeMethod reads a method name as String writes it.
func ParseEqualizeMethod(s string) (EqualizeMethod, error) {
	i, err := opEnumParse("equalization method", s, equalizeNames)
	return EqualizeMethod(i), err
}

// WithChannel selects the colour channel of [Levels] and [Curves] (default
// [ChannelAll]).
func WithChannel(c Channel) OpOption {
	return opOpt("WithChannel", func(o *opConfig) { o.x.channel = c })
}

// WithCurveInterpolation selects how [Curves] joins its points (default
// [CurveMonotone]).
func WithCurveInterpolation(i CurveInterpolation) OpOption {
	return opOpt("WithCurveInterpolation", func(o *opConfig) { o.x.curve = i })
}

// WithBrightnessMode selects the formula of [BrightnessContrast] (default
// [BrightnessLinear]).
func WithBrightnessMode(m BrightnessMode) OpOption {
	return opOpt("WithBrightnessMode", func(o *opConfig) { o.x.bcMode = m })
}

// WithPosterizeMode selects the levels of [Posterize] (default
// [PosterizeNearest]).
func WithPosterizeMode(m PosterizeMode) OpOption {
	return opOpt("WithPosterizeMode", func(o *opConfig) { o.x.posterMode = m })
}

// WithPerChannel makes [Threshold] compare each colour channel on its own
// instead of the luma (default false; ignored for gray images).
func WithPerChannel(on bool) OpOption {
	return opOpt("WithPerChannel", func(o *opConfig) { o.x.perChannel = on })
}

// WithSigmaY gives [GaussianBlur] a different sigma along y; the default is
// the x sigma. A sigma of 0 leaves that axis unblurred.
func WithSigmaY(s float64) OpOption {
	return opOpt("WithSigmaY", func(o *opConfig) { o.x.sigmaY, o.x.sigmaYSet = s, true })
}

// WithColors sets the colours [AdaptiveThreshold] and [BinaryDither] give to
// pixels above (upper, default white) and at or below (lower, default black)
// their threshold. A nil colour keeps the default.
func WithColors(upper, lower color.Color) OpOption {
	return opOpt("WithColors", func(o *opConfig) { o.x.upper, o.x.lower = upper, lower })
}

// WithSyncChannels chooses whether [AutoLevel] scales the three colour
// channels by one common gain (true, the default, which keeps hue) or maps
// each channel through the luminance curve.
func WithSyncChannels(on bool) OpOption {
	return opOpt("WithSyncChannels", func(o *opConfig) { o.x.noSync = !on })
}

// WithGrayFormat makes [Grayscale] return a gray-model image instead of an RGB
// image holding equal channels (default false).
func WithGrayFormat(on bool) OpOption {
	return opOpt("WithGrayFormat", func(o *opConfig) { o.x.grayFormat = on })
}

// WithQuantizer selects the palette method of [Quantize] (default
// [QuantizerWu]).
func WithQuantizer(q Quantizer) OpOption {
	return opOpt("WithQuantizer", func(o *opConfig) { o.x.quantizer = q })
}

// WithQuantizeAlpha selects how [Quantize] treats alpha (default
// [QuantizeAlphaFull]).
func WithQuantizeAlpha(a QuantizeAlpha) OpOption {
	return opOpt("WithQuantizeAlpha", func(o *opConfig) { o.x.qalpha = a })
}

// WithDither selects the dither of [Quantize] (default [DitherNone]). It is
// read only by Quantize and ignored by every other op: [DitherToPalette] and
// [BinaryDither] take their dither as an argument, and GIF encoding takes it
// from [GIFOptions].Dither.
func WithDither(d Dither) OpOption { return opOpt("WithDither", func(o *opConfig) { o.x.dither = d }) }

// WithDitherScale scales the strength of the dither of [Quantize],
// [DitherToPalette] and [BinaryDither] (default 1): ordered
// dithers scale their threshold amplitude, error diffusion the diffused error.
// At 0 every dither is a plain nearest-colour mapping.
func WithDitherScale(s float64) OpOption {
	return opOpt("WithDitherScale", func(o *opConfig) { o.x.scale, o.x.scaleSet = s, true })
}

// WithArea limits [Vignette] and [Glow] to a rectangle (default the whole
// image). The effect centres on the rectangle and is zero outside it.
func WithArea(r image.Rectangle) OpOption {
	return opOpt("WithArea", func(o *opConfig) { o.x.area = r })
}

// WithOpacity scales the source alpha of [Composite] and [Fill] (default 1).
func WithOpacity(a float64) OpOption {
	return opOpt("WithOpacity", func(o *opConfig) { o.x.opacity, o.x.opacitySet = a, true })
}

// WithBlend selects the blend mode of [Composite] and [Fill] (default
// [BlendNormal]).
func WithBlend(m BlendMode) OpOption { return opOpt("WithBlend", func(o *opConfig) { o.x.blend = m }) }

// WithComposition selects the Porter–Duff operator of [Composite] and [Fill]
// (default [CompSrcOver]).
func WithComposition(a AlphaComposition) OpOption {
	return opOpt("WithComposition", func(o *opConfig) { o.x.comp = a })
}

// WithMaskLuminance makes [ApplyMask] read the mask's luminance (weighted by
// its alpha) instead of its alpha channel.
func WithMaskLuminance(on bool) OpOption {
	return opOpt("WithMaskLuminance", func(o *opConfig) { o.x.maskLuma = on })
}

// WithEqualization sets the options of [HistogramEqualization]: the number of
// luminance levels (default 256) and the number of tiles per side for the
// adaptive-tile method (default 8).
func WithEqualization(levels, tiles int) OpOption {
	return opOpt("WithEqualization", func(o *opConfig) { o.x.eqLevels, o.x.eqTiles = levels, tiles })
}

// WithClipLimit turns on histogram clipping for [HistogramEqualization] at
// limit counts per bin (default 350 when clipping is on without a limit). The
// excess is spread evenly over all bins.
func WithClipLimit(limit float64) OpOption {
	return opOpt("WithClipLimit", func(o *opConfig) { o.x.eqClip, o.x.eqLimit, o.x.eqLimitSet = true, limit, true })
}

// WithEqualizeMethod selects the algorithm of [HistogramEqualization] (default
// [EqualizeGlobal]).
func WithEqualizeMethod(m EqualizeMethod) OpOption {
	return opOpt("WithEqualizeMethod", func(o *opConfig) { o.x.eqMethod = m })
}

func opColorParam(c color.Color, def [4]int) []int {
	if c == nil {
		return []int{def[0], def[1], def[2], def[3]}
	}
	r, g, b, a := opNRGBA(c)
	return []int{int(r), int(g), int(b), int(a)}
}

// opParams keeps param lists readable.
func opParams(ps ...Param) []Param { return ps }
