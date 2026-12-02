package oneimage

import "recursiveai.org/go/oneimage/internal/blend"

// drawRGB is a colour without alpha.
type drawRGB [3]float32

// drawBlendPixel composites the straight-colour source (cs, as) onto the
// backdrop (cb, ab) with the shared blend kernel at full strength, then mixes
// the result back by cov on premultiplied values. All colours are in the
// working space. It returns the straight result.
func drawBlendPixel(mode BlendMode, comp AlphaComposition, cb drawRGB, ab float32, cs drawRGB, as float32, cov float32) (drawRGB, float32) {
	d := [4]float64{float64(cb[0]), float64(cb[1]), float64(cb[2]), float64(ab)}
	s := [4]float64{float64(cs[0]), float64(cs[1]), float64(cs[2]), float64(as)}
	blend.Pixel(&d, &s, uint8(mode), uint8(comp), 1)
	ao := float32(d[3])
	var pm drawRGB
	for i := range pm {
		pb := cb[i] * ab
		pm[i] = pb + cov*(float32(d[i])*ao-pb)
	}
	a := ab + cov*(ao-ab)
	if a <= 0 {
		return drawRGB{}, 0
	}
	return drawRGB{pm[0] / a, pm[1] / a, pm[2] / a}, a
}
