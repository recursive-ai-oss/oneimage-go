// Package blend is the per-pixel blend and Porter-Duff kernel shared by the
// compositing operations, the drawing engine and layers. Modes and operators
// are numbered as oneimage.BlendMode and oneimage.AlphaComposition.
package blend

import "math"

// Blend modes and operators the kernel treats specially; the others are
// reached by number.
const (
	ModeNormal      uint8 = 0
	ModeMultiply    uint8 = 1
	ModeScreen      uint8 = 2
	ModeOverlay     uint8 = 3
	ModeDarken      uint8 = 4
	ModeLighten     uint8 = 5
	ModeColorDodge  uint8 = 6
	ModeColorBurn   uint8 = 7
	ModeHardLight   uint8 = 8
	ModeSoftLight   uint8 = 9
	ModeDifference  uint8 = 10
	ModeExclusion   uint8 = 11
	ModeAdd         uint8 = 12
	ModeLinearDodge uint8 = 13
	ModeSubtract    uint8 = 14
	ModeLinearBurn  uint8 = 15
	ModeVividLight  uint8 = 16
	ModeLinearLight uint8 = 17
	ModePinLight    uint8 = 18
	ModeHardMix     uint8 = 19
	ModeDivide      uint8 = 20
	ModeHue         uint8 = 21
	ModeSaturation  uint8 = 22
	ModeColor       uint8 = 23
	ModeLuminosity  uint8 = 24
)

const (
	CompSrcOver  uint8 = 0
	CompDestOver uint8 = 1
	CompClear    uint8 = 2
	CompSrc      uint8 = 3
	CompDest     uint8 = 4
	CompSrcIn    uint8 = 5
	CompDestIn   uint8 = 6
	CompSrcOut   uint8 = 7
	CompDestOut  uint8 = 8
	CompSrcAtop  uint8 = 9
	CompDestAtop uint8 = 10
	CompXor      uint8 = 11
	CompPlus     uint8 = 12
)

func blendClamp(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func blendB2F(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func blendDodge(cb, cs float64) float64 {
	switch {
	case cb == 0:
		return 0
	case cs >= 1:
		return 1
	}
	return math.Min(1, cb/(1-cs))
}

func blendBurn(cb, cs float64) float64 {
	switch {
	case cb >= 1:
		return 1
	case cs <= 0:
		return 0
	}
	return 1 - math.Min(1, (1-cb)/cs)
}

func blendHardLight(cb, cs float64) float64 {
	if cs <= 0.5 {
		return cb * 2 * cs
	}
	return cb + (2*cs - 1) - cb*(2*cs-1)
}

func blendSeparable(m uint8, cb, cs float64) float64 {
	switch m {
	case ModeMultiply:
		return cb * cs
	case ModeScreen:
		return cb + cs - cb*cs
	case ModeOverlay:
		return blendHardLight(cs, cb)
	case ModeDarken:
		return math.Min(cb, cs)
	case ModeLighten:
		return math.Max(cb, cs)
	case ModeColorDodge:
		return blendDodge(cb, cs)
	case ModeColorBurn:
		return blendBurn(cb, cs)
	case ModeHardLight:
		return blendHardLight(cb, cs)
	case ModeSoftLight:
		var d float64
		if cb <= 0.25 {
			d = ((16*cb-12)*cb + 4) * cb
		} else {
			d = math.Sqrt(cb)
		}
		if cs <= 0.5 {
			return cb - (1-2*cs)*cb*(1-cb)
		}
		return cb + (2*cs-1)*(d-cb)
	case ModeDifference:
		return math.Abs(cb - cs)
	case ModeExclusion:
		return cb + cs - 2*cb*cs
	case ModeAdd, ModeLinearDodge:
		return math.Min(1, cb+cs)
	case ModeSubtract:
		return math.Max(0, cb-cs)
	case ModeLinearBurn:
		return math.Max(0, cb+cs-1)
	case ModeVividLight:
		if cs < 0.5 {
			return blendBurn(cb, 2*cs)
		}
		return blendDodge(cb, 2*(cs-0.5))
	case ModeLinearLight:
		return blendClamp(cb + 2*cs - 1)
	case ModePinLight:
		if cs < 0.5 {
			return math.Min(cb, 2*cs)
		}
		return math.Max(cb, 2*cs-1)
	case ModeHardMix:
		return blendB2F(cb+cs >= 1)
	case ModeDivide:
		if cs == 0 {
			return blendB2F(cb != 0)
		}
		return math.Min(1, cb/cs)
	}
	return cs
}

func blendLum(c [3]float64) float64 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }

func blendClipColor(c [3]float64) [3]float64 {
	l := blendLum(c)
	n, x := math.Min(c[0], math.Min(c[1], c[2])), math.Max(c[0], math.Max(c[1], c[2]))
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

func blendSetLum(c [3]float64, l float64) [3]float64 {
	d := l - blendLum(c)
	return blendClipColor([3]float64{c[0] + d, c[1] + d, c[2] + d})
}

func blendSat(c [3]float64) float64 {
	return math.Max(c[0], math.Max(c[1], c[2])) - math.Min(c[0], math.Min(c[1], c[2]))
}

func blendSetSat(c [3]float64, s float64) [3]float64 {
	mx, mn := math.Max(c[0], math.Max(c[1], c[2])), math.Min(c[0], math.Min(c[1], c[2]))
	if mx-mn <= 0 {
		return [3]float64{}
	}
	k := s / (mx - mn)
	return [3]float64{(c[0] - mn) * k, (c[1] - mn) * k, (c[2] - mn) * k}
}

func blendNonSeparable(m uint8, cb, cs [3]float64) [3]float64 {
	switch m {
	case ModeHue:
		return blendSetLum(blendSetSat(cs, blendSat(cb)), blendLum(cb))
	case ModeSaturation:
		return blendSetLum(blendSetSat(cb, blendSat(cs)), blendLum(cb))
	case ModeColor:
		return blendSetLum(cs, blendLum(cb))
	}
	return blendSetLum(cb, blendLum(cs)) // luminosity
}

// blendFactors returns the Porter–Duff factors (Fa, Fb) of the source alpha a
// and backdrop alpha b.
func blendFactors(op uint8, a, b float64) (fa, fb float64) {
	switch op {
	case CompDestOver:
		return 1 - b, 1
	case CompClear:
		return 0, 0
	case CompSrc:
		return 1, 0
	case CompDest:
		return 0, 1
	case CompSrcIn:
		return b, 0
	case CompDestIn:
		return 0, a
	case CompSrcOut:
		return 1 - b, 0
	case CompDestOut:
		return 0, 1 - a
	case CompSrcAtop:
		return b, 1 - a
	case CompDestAtop:
		return 1 - b, a
	case CompXor:
		return 1 - b, 1 - a
	case CompPlus:
		return 1, 1
	}
	return 1, 1 - a // src-over
}

// Pixel composites the straight RGBA pixel src (alpha scaled by opacity)
// onto dst in place. Colours are in whatever space the caller works in.
func Pixel(dst, src *[4]float64, mode, comp uint8, opacity float64) {
	ab, as := dst[3], src[3]*opacity
	cb := [3]float64{dst[0], dst[1], dst[2]}
	cs := [3]float64{src[0], src[1], src[2]}
	var bl [3]float64
	if mode >= ModeHue {
		bl = blendNonSeparable(mode, cb, cs)
	} else if mode == ModeNormal {
		bl = cs
	} else {
		for i := 0; i < 3; i++ {
			bl[i] = blendSeparable(mode, cb[i], cs[i])
		}
	}
	fa, fb := blendFactors(comp, as, ab)
	ao := as*fa + ab*fb
	wa, wb := as*fa, ab*fb
	var co [3]float64
	for i := 0; i < 3; i++ {
		// Where the backdrop is transparent the source colour shows unchanged.
		c2 := (1-ab)*cs[i] + ab*bl[i]
		co[i] = wa*c2 + wb*cb[i]
	}
	if comp == CompPlus {
		ao = math.Min(ao, 1)
		for i := range co {
			co[i] = math.Min(co[i], 1)
		}
	}
	if ao > 0 {
		for i := range co {
			dst[i] = blendClamp(co[i] / math.Max(ao, 1e-12))
		}
	} else {
		dst[0], dst[1], dst[2] = 0, 0, 0
	}
	dst[3] = ao
}

// Row blends the premultiplied RGBA float32 row src onto dst in place (equal
// lengths, four values per pixel). The result is premultiplied.
func Row(dst, src []float32, mode, comp uint8, opacity float32) {
	n := min(len(dst), len(src)) / 4
	// A source with no alpha leaves the backdrop alone under these operators.
	keep := comp == CompSrcOver || comp == CompDestOver || comp == CompDest || comp == CompSrcAtop || comp == CompPlus
	for i := 0; i < n; i++ {
		if keep && !(src[4*i+3]*opacity > 0) {
			continue
		}
		d, s := unpremul(dst[4*i:4*i+4]), unpremul(src[4*i:4*i+4])
		Pixel(&d, &s, mode, comp, float64(opacity))
		dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = float32(d[0]*d[3]), float32(d[1]*d[3]), float32(d[2]*d[3]), float32(d[3])
	}
}

func unpremul(p []float32) [4]float64 {
	a := float64(p[3])
	if a <= 0 {
		return [4]float64{}
	}
	return [4]float64{float64(p[0]) / a, float64(p[1]) / a, float64(p[2]) / a, a}
}
