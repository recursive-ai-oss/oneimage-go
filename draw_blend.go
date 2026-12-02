package oneimage

import (
	"fmt"
	"math"
)

// drawBlendMode says how the colour of a fill combines with the colour under it
// before the Porter-Duff composition decides what shows. The separable modes
// and the four colour modes follow W3C Compositing and Blending Level 1
// (sections 10.1 and 10.2); the others use the Photoshop definitions.
type drawBlendMode uint8

// Blend modes. drawBlendAdd and drawBlendLinearDodge are the same function.
const (
	drawBlendNormal drawBlendMode = iota
	drawBlendMultiply
	drawBlendScreen
	drawBlendOverlay
	drawBlendDarken
	drawBlendLighten
	drawBlendColorDodge
	drawBlendColorBurn
	drawBlendHardLight
	drawBlendSoftLight
	drawBlendDifference
	drawBlendExclusion
	drawBlendAdd
	drawBlendLinearDodge
	drawBlendSubtract
	drawBlendLinearBurn
	drawBlendVividLight
	drawBlendLinearLight
	drawBlendPinLight
	drawBlendHardMix
	drawBlendDivide
	drawBlendHue
	drawBlendSaturation
	drawBlendColor
	drawBlendLuminosity
	drawBlendModeCount
)

var blendNames = [...]string{"normal", "multiply", "screen", "overlay", "darken", "lighten", "color-dodge",
	"color-burn", "hard-light", "soft-light", "difference", "exclusion", "add", "linear-dodge", "subtract",
	"linear-burn", "vivid-light", "linear-light", "pin-light", "hard-mix", "divide", "hue", "saturation",
	"color", "luminosity"}

// String returns the language-neutral name of the mode (such as
// "color-dodge").
func (m drawBlendMode) String() string {
	if m < drawBlendModeCount {
		return blendNames[m]
	}
	return fmt.Sprintf("drawBlendMode(%d)", uint8(m))
}

// drawParseBlendMode is the inverse of [drawBlendMode.String]. The comparison is
// case-sensitive ASCII.
func drawParseBlendMode(s string) (drawBlendMode, bool) {
	for i, n := range blendNames {
		if n == s {
			return drawBlendMode(i), true
		}
	}
	return 0, false
}

// drawComposition is a Porter-Duff operator: which parts of the source and of
// the backdrop remain, by alpha.
type drawComposition uint8

// Compositions. drawCompSrcOver is the usual "paint over".
const (
	drawCompSrcOver drawComposition = iota
	drawCompClear
	drawCompSrc
	drawCompDest
	drawCompDestOver
	drawCompSrcIn
	drawCompDestIn
	drawCompSrcOut
	drawCompDestOut
	drawCompSrcAtop
	drawCompDestAtop
	drawCompXor
	drawCompPlus
	drawCompositionCount
)

var compNames = [...]string{"src-over", "clear", "src", "dest", "dest-over", "src-in", "dest-in", "src-out",
	"dest-out", "src-atop", "dest-atop", "xor", "plus"}

// String returns the language-neutral name of the operator (such as
// "dest-out").
func (c drawComposition) String() string {
	if c < drawCompositionCount {
		return compNames[c]
	}
	return fmt.Sprintf("drawComposition(%d)", uint8(c))
}

// drawParseComposition is the inverse of [drawComposition.String].
func drawParseComposition(s string) (drawComposition, bool) {
	for i, n := range compNames {
		if n == s {
			return drawComposition(i), true
		}
	}
	return 0, false
}

// drawFactors returns the Porter-Duff factors of the source and the
// backdrop (W3C Compositing 9.1).
func drawFactors(c drawComposition, as, ab float32) (fa, fb float32) {
	switch c {
	case drawCompClear:
		return 0, 0
	case drawCompSrc:
		return 1, 0
	case drawCompDest:
		return 0, 1
	case drawCompDestOver:
		return 1 - ab, 1
	case drawCompSrcIn:
		return ab, 0
	case drawCompDestIn:
		return 0, as
	case drawCompSrcOut:
		return 1 - ab, 0
	case drawCompDestOut:
		return 0, 1 - as
	case drawCompSrcAtop:
		return ab, 1 - as
	case drawCompDestAtop:
		return 1 - ab, as
	case drawCompXor:
		return 1 - ab, 1 - as
	case drawCompPlus:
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
func drawSeparable(m drawBlendMode, cb, cs float32) float32 {
	switch m {
	case drawBlendMultiply:
		return cb * cs
	case drawBlendScreen:
		return cb + cs - cb*cs
	case drawBlendOverlay:
		return drawHardLight(cs, cb)
	case drawBlendDarken:
		return min(cb, cs)
	case drawBlendLighten:
		return max(cb, cs)
	case drawBlendColorDodge:
		return drawDodge(cb, cs)
	case drawBlendColorBurn:
		return drawBurn(cb, cs)
	case drawBlendHardLight:
		return drawHardLight(cb, cs)
	case drawBlendSoftLight:
		return drawSoftLight(cb, cs)
	case drawBlendDifference:
		return float32(math.Abs(float64(cb - cs)))
	case drawBlendExclusion:
		return cb + cs - 2*cb*cs
	case drawBlendAdd, drawBlendLinearDodge:
		return min(1, cb+cs)
	case drawBlendSubtract:
		return max(0, cb-cs)
	case drawBlendLinearBurn:
		return max(0, cb+cs-1)
	case drawBlendVividLight:
		if cs < 0.5 {
			return drawBurn(cb, 2*cs)
		}
		return drawDodge(cb, 2*(cs-0.5))
	case drawBlendLinearLight:
		return min(1, max(0, cb+2*cs-1))
	case drawBlendPinLight:
		if cs < 0.5 {
			return min(cb, 2*cs)
		}
		return max(cb, 2*cs-1)
	case drawBlendHardMix:
		if cb+cs >= 1 {
			return 1
		}
		return 0
	case drawBlendDivide:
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
func drawNonSeparable(m drawBlendMode, cb, cs drawRGB) drawRGB {
	switch m {
	case drawBlendHue:
		return drawSetLum(drawSetSat(cs, drawSat(cb)), drawLum(cb))
	case drawBlendSaturation:
		return drawSetLum(drawSetSat(cb, drawSat(cs)), drawLum(cb))
	case drawBlendColor:
		return drawSetLum(cs, drawLum(cb))
	}
	return drawSetLum(cb, drawLum(cs)) // luminosity
}

// drawBlendPixel composites the straight-colour source (cs, as) onto the
// backdrop (cb, ab) with the operator at full strength, then mixes the
// result back by cov on premultiplied values. All colours are in the working
// space. It returns the straight result.
func drawBlendPixel(mode drawBlendMode, comp drawComposition, cb drawRGB, ab float32, cs drawRGB, as float32, cov float32) (drawRGB, float32) {
	var cs2 drawRGB
	switch {
	case mode == drawBlendNormal:
		cs2 = cs
	case mode >= drawBlendHue:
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
	if comp == drawCompPlus {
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
