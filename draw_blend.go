package oneimage

import (
	"fmt"
	"math"
)

// BlendMode says how the colour of a fill combines with the colour under it
// before the Porter-Duff composition decides what shows. The separable modes
// and the four colour modes follow W3C Compositing and Blending Level 1
// (sections 10.1 and 10.2); the others use the Photoshop definitions.
type BlendMode uint8

// Blend modes. BlendAdd and BlendLinearDodge are the same function.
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
	blendModeCount
)

var blendNames = [...]string{"normal", "multiply", "screen", "overlay", "darken", "lighten", "color-dodge",
	"color-burn", "hard-light", "soft-light", "difference", "exclusion", "add", "linear-dodge", "subtract",
	"linear-burn", "vivid-light", "linear-light", "pin-light", "hard-mix", "divide", "hue", "saturation",
	"color", "luminosity"}

// String returns the language-neutral name of the mode (such as
// "color-dodge").
func (m BlendMode) String() string {
	if m < blendModeCount {
		return blendNames[m]
	}
	return fmt.Sprintf("BlendMode(%d)", uint8(m))
}

// ParseBlendMode is the inverse of [BlendMode.String]. The comparison is
// case-sensitive ASCII.
func ParseBlendMode(s string) (BlendMode, bool) {
	for i, n := range blendNames {
		if n == s {
			return BlendMode(i), true
		}
	}
	return 0, false
}

// Composition is a Porter-Duff operator: which parts of the source and of
// the backdrop remain, by alpha.
type Composition uint8

// Compositions. CompSrcOver is the usual "paint over".
const (
	CompSrcOver Composition = iota
	CompClear
	CompSrc
	CompDest
	CompDestOver
	CompSrcIn
	CompDestIn
	CompSrcOut
	CompDestOut
	CompSrcAtop
	CompDestAtop
	CompXor
	CompPlus
	compositionCount
)

var compNames = [...]string{"src-over", "clear", "src", "dest", "dest-over", "src-in", "dest-in", "src-out",
	"dest-out", "src-atop", "dest-atop", "xor", "plus"}

// String returns the language-neutral name of the operator (such as
// "dest-out").
func (c Composition) String() string {
	if c < compositionCount {
		return compNames[c]
	}
	return fmt.Sprintf("Composition(%d)", uint8(c))
}

// ParseComposition is the inverse of [Composition.String].
func ParseComposition(s string) (Composition, bool) {
	for i, n := range compNames {
		if n == s {
			return Composition(i), true
		}
	}
	return 0, false
}

// drawFactors returns the Porter-Duff factors of the source and the
// backdrop (W3C Compositing 9.1).
func drawFactors(c Composition, as, ab float32) (fa, fb float32) {
	switch c {
	case CompClear:
		return 0, 0
	case CompSrc:
		return 1, 0
	case CompDest:
		return 0, 1
	case CompDestOver:
		return 1 - ab, 1
	case CompSrcIn:
		return ab, 0
	case CompDestIn:
		return 0, as
	case CompSrcOut:
		return 1 - ab, 0
	case CompDestOut:
		return 0, 1 - as
	case CompSrcAtop:
		return ab, 1 - as
	case CompDestAtop:
		return 1 - ab, as
	case CompXor:
		return 1 - ab, 1 - as
	case CompPlus:
		return 1, 1
	}
	return 1, 1 - as // src-over
}

func drawDodge(cb, cs float32) float32 {
	switch {
	case cb == 0:
		return 0
	case cs >= 1:
		return 1
	}
	return min(1, cb/(1-cs))
}

func drawBurn(cb, cs float32) float32 {
	switch {
	case cb >= 1:
		return 1
	case cs <= 0:
		return 0
	}
	return 1 - min(1, (1-cb)/cs)
}

func drawHardLight(cb, cs float32) float32 {
	if cs <= 0.5 {
		return cb * 2 * cs
	}
	t := 2*cs - 1
	return cb + t - cb*t
}

func drawSoftLight(cb, cs float32) float32 {
	if cs <= 0.5 {
		return cb - (1-2*cs)*cb*(1-cb)
	}
	var d float32
	if cb <= 0.25 {
		d = ((16*cb-12)*cb + 4) * cb
	} else {
		d = float32(math.Sqrt(float64(cb)))
	}
	return cb + (2*cs-1)*(d-cb)
}

// drawSeparable is the blend function B(cb, cs) of one channel.
func drawSeparable(m BlendMode, cb, cs float32) float32 {
	switch m {
	case BlendMultiply:
		return cb * cs
	case BlendScreen:
		return cb + cs - cb*cs
	case BlendOverlay:
		return drawHardLight(cs, cb)
	case BlendDarken:
		return min(cb, cs)
	case BlendLighten:
		return max(cb, cs)
	case BlendColorDodge:
		return drawDodge(cb, cs)
	case BlendColorBurn:
		return drawBurn(cb, cs)
	case BlendHardLight:
		return drawHardLight(cb, cs)
	case BlendSoftLight:
		return drawSoftLight(cb, cs)
	case BlendDifference:
		return float32(math.Abs(float64(cb - cs)))
	case BlendExclusion:
		return cb + cs - 2*cb*cs
	case BlendAdd, BlendLinearDodge:
		return min(1, cb+cs)
	case BlendSubtract:
		return max(0, cb-cs)
	case BlendLinearBurn:
		return max(0, cb+cs-1)
	case BlendVividLight:
		if cs < 0.5 {
			return drawBurn(cb, 2*cs)
		}
		return drawDodge(cb, 2*(cs-0.5))
	case BlendLinearLight:
		return min(1, max(0, cb+2*cs-1))
	case BlendPinLight:
		if cs < 0.5 {
			return min(cb, 2*cs)
		}
		return max(cb, 2*cs-1)
	case BlendHardMix:
		if cb+cs >= 1 {
			return 1
		}
		return 0
	case BlendDivide:
		if cs == 0 {
			if cb == 0 {
				return 0
			}
			return 1
		}
		return min(1, cb/cs)
	}
	return cs
}

type drawRGB [3]float32

func drawLum(c drawRGB) float32 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }

func drawClipColor(c drawRGB) drawRGB {
	l := drawLum(c)
	n := min(c[0], c[1], c[2])
	x := max(c[0], c[1], c[2])
	if n < 0 {
		for i := range c {
			c[i] = l + (c[i]-l)*l/(l-n)
		}
	}
	if x > 1 {
		for i := range c {
			c[i] = l + (c[i]-l)*(1-l)/(x-l)
		}
	}
	return c
}

func drawSetLum(c drawRGB, l float32) drawRGB {
	d := l - drawLum(c)
	return drawClipColor(drawRGB{c[0] + d, c[1] + d, c[2] + d})
}

func drawSat(c drawRGB) float32 { return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]) }

func drawSetSat(c drawRGB, s float32) drawRGB {
	mx, mn := max(c[0], c[1], c[2]), min(c[0], c[1], c[2])
	rng := mx - mn
	if !(rng > 0) {
		return drawRGB{}
	}
	f := s / rng
	return drawRGB{(c[0] - mn) * f, (c[1] - mn) * f, (c[2] - mn) * f}
}

// drawNonSeparable is the blend function of the four colour modes.
func drawNonSeparable(m BlendMode, cb, cs drawRGB) drawRGB {
	switch m {
	case BlendHue:
		return drawSetLum(drawSetSat(cs, drawSat(cb)), drawLum(cb))
	case BlendSaturation:
		return drawSetLum(drawSetSat(cb, drawSat(cs)), drawLum(cb))
	case BlendColor:
		return drawSetLum(cs, drawLum(cb))
	}
	return drawSetLum(cb, drawLum(cs)) // luminosity
}

// drawBlendPixel composites the straight-colour source (cs, as) onto the
// backdrop (cb, ab) with the operator at full strength, then mixes the
// result back by cov on premultiplied values. All colours are in the working
// space. It returns the straight result.
func drawBlendPixel(mode BlendMode, comp Composition, cb drawRGB, ab float32, cs drawRGB, as float32, cov float32) (drawRGB, float32) {
	var cs2 drawRGB
	switch {
	case mode == BlendNormal:
		cs2 = cs
	case mode >= BlendHue:
		bl := drawNonSeparable(mode, cb, cs)
		for i := range cs2 {
			cs2[i] = (1-ab)*cs[i] + ab*bl[i]
		}
	default:
		for i := range cs2 {
			cs2[i] = (1-ab)*cs[i] + ab*drawSeparable(mode, cb[i], cs[i])
		}
	}
	fa, fb := drawFactors(comp, as, ab)
	ao := as*fa + ab*fb
	wa, wb := as*fa, ab*fb
	var co drawRGB // premultiplied
	for i := range co {
		co[i] = wa*cs2[i] + wb*cb[i]
	}
	if comp == CompPlus {
		ao = min(ao, 1)
		for i := range co {
			co[i] = min(co[i], 1)
		}
	}
	// the straight colour of the operator's result, clipped to 0..1, then back
	// to premultiplied; this is the value the coverage mixes towards
	var pr drawRGB
	if ao > 0 {
		for i := range pr {
			v := co[i] / ao
			pr[i] = min(1, max(0, v)) * ao
		}
	}
	var pm drawRGB
	for i := range pm {
		pb := cb[i] * ab
		pm[i] = pb + cov*(pr[i]-pb)
	}
	a := ab + cov*(ao-ab)
	if a <= 0 {
		return drawRGB{}, 0
	}
	return drawRGB{pm[0] / a, pm[1] / a, pm[2] / a}, a
}
