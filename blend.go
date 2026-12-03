package oneimage

import "recursiveai.org/go/oneimage/internal/blend"

// BlendMode is how a source colour combines with the backdrop colour under
// it before the alpha operator is applied. The separable modes follow the W3C
// Compositing and Blending Level 1 definitions (section 10.1) and the
// non-separable ones its section 10.2; the modes that specification omits use
// the Photoshop definitions.
type BlendMode uint8

// The blend modes. BlendNormal, the zero value, shows the source colour.
// BlendAdd and BlendLinearDodge are the same mode under two names.
const (
	BlendNormal BlendMode = iota
	BlendMultiply
	BlendScreen
	BlendOverlay
	BlendDarken
	BlendLighten
	BlendColorDodge
	BlendColorBurn
	BlendHardLight
	BlendSoftLight
	BlendDifference
	BlendExclusion
	BlendAdd
	BlendLinearDodge
	BlendSubtract
	BlendLinearBurn
	BlendVividLight
	BlendLinearLight
	BlendPinLight
	BlendHardMix
	BlendDivide
	BlendHue
	BlendSaturation
	BlendColor
	BlendLuminosity
)

var blendNames = []string{"normal", "multiply", "screen", "overlay", "darken", "lighten", "color-dodge", "color-burn",
	"hard-light", "soft-light", "difference", "exclusion", "add", "linear-dodge", "subtract", "linear-burn", "vivid-light",
	"linear-light", "pin-light", "hard-mix", "divide", "hue", "saturation", "color", "luminosity"}

// String returns the name of the BlendMode, spelled as its text form and Parse function read it.
func (m BlendMode) String() string { return opEnumName(blendNames, int(m), "BlendMode") }

// ParseBlendMode reads a blend mode name as String writes it.
func ParseBlendMode(s string) (BlendMode, error) {
	i, err := opEnumParse("blend mode", s, blendNames)
	return BlendMode(i), err
}

// AlphaComposition is a Porter–Duff operator: how source and backdrop
// coverage combine.
type AlphaComposition uint8

// The operators; CompSrcOver, the zero value, is the usual "paint on top".
const (
	CompSrcOver AlphaComposition = iota
	CompDestOver
	CompClear
	CompSrc
	CompDest
	CompSrcIn
	CompDestIn
	CompSrcOut
	CompDestOut
	CompSrcAtop
	CompDestAtop
	CompXor
	CompPlus
)

var compNames = []string{"src-over", "dest-over", "clear", "src", "dest", "src-in", "dest-in", "src-out", "dest-out",
	"src-atop", "dest-atop", "xor", "plus"}

// String returns the name of the AlphaComposition, spelled as its text form and Parse function read it.
func (a AlphaComposition) String() string { return opEnumName(compNames, int(a), "AlphaComposition") }

// ParseAlphaComposition reads an operator name as String writes it.
func ParseAlphaComposition(s string) (AlphaComposition, error) {
	i, err := opEnumParse("alpha composition", s, compNames)
	return AlphaComposition(i), err
}

// blendKeepsOpaque reports whether the operator leaves a fully opaque backdrop
// opaque; the others would make an image without alpha transparent.
func (a AlphaComposition) keepsOpaque() bool {
	return a == CompSrcOver || a == CompSrcAtop || a == CompDest || a == CompDestOver
}

// BlendRow blends the source row onto the destination row in place with the
// blend mode, then the Porter–Duff operator. Both rows hold NRGBA
// float32 pixels (four values per pixel, 0..1) in the same colour space and
// must have equal length; opacity in 0..1 scales the source alpha. The
// result keeps straight alpha; colour under zero alpha is 0. The same
// kernel, on premultiplied rows, is internal/blend.Row.
func BlendRow(dst, src []float32, mode BlendMode, comp AlphaComposition, opacity float32) {
	n := min(len(dst), len(src)) / 4
	for i := 0; i < n; i++ {
		d := [4]float64{float64(dst[4*i]), float64(dst[4*i+1]), float64(dst[4*i+2]), float64(dst[4*i+3])}
		s := [4]float64{float64(src[4*i]), float64(src[4*i+1]), float64(src[4*i+2]), float64(src[4*i+3])}
		blendPixel(&d, &s, mode, comp, float64(opacity))
		dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = float32(d[0]), float32(d[1]), float32(d[2]), float32(d[3])
	}
}

func blendPixel(dst, src *[4]float64, mode BlendMode, comp AlphaComposition, opacity float64) {
	blend.Pixel(dst, src, uint8(mode), uint8(comp), opacity)
}
