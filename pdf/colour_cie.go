package pdf

import (
	"math"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage/internal/icc"
)

// CIE-based spaces (ISO 32000-2 8.6.5.2 CalGray, 8.6.5.3 CalRGB, 8.6.5.4 Lab).
//
// The reader hands the parameters over as written. A colour goes through the
// formulas of the standard to CIE XYZ relative to the space's own white point,
// is adapted to the PCS white D50 by the Bradford matrix of ICC.1 Annex E (the
// adaptation the colour engine uses for the colorants of ICC profiles), turned
// into D50 Lab, and finished by the engine's Lab (D50) to sRGB transform with
// relative colorimetric intent. The black point is not used: the colours of a
// page are not stretched to the display's black.

// cieSpace is the parameters of one space made safe to compute with.
type cieSpace struct {
	kind   device.Space
	white  [3]float64
	gamma  [3]float64
	matrix [9]float64
	rng    [4]float64
	adapt  icc.Mat3 // XYZ relative to white -> XYZ relative to D50
}

// isCIE reports whether kind is one of the calibrated spaces.
func isCIE(k device.Space) bool { return k == device.CalGray || k == device.CalRGB || k == device.Lab }

func finitePositive(v float64) bool { return v > 0 && !math.IsInf(v, 0) }

// newCIESpace reads the parameters of a space. A nil CIE means the defaults; a
// parameter that cannot be used (a white point without positive coordinates, a
// gamma that is not positive, a range that is empty) takes its default too.
func newCIESpace(sp device.ColorSpace) *cieSpace {
	def := device.DefaultCIE()
	c := def
	if sp.CIE != nil {
		c = *sp.CIE
	}
	if !finitePositive(c.WhitePoint[0]) || !finitePositive(c.WhitePoint[1]) || !finitePositive(c.WhitePoint[2]) {
		c.WhitePoint = def.WhitePoint
	}
	for i, g := range c.Gamma {
		if !finitePositive(g) {
			c.Gamma[i] = 1
		}
	}
	for _, v := range c.Matrix {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			c.Matrix = def.Matrix
			break
		}
	}
	if !(c.Range[0] <= c.Range[1]) || !(c.Range[2] <= c.Range[3]) || math.IsInf(c.Range[0], 0) ||
		math.IsInf(c.Range[1], 0) || math.IsInf(c.Range[2], 0) || math.IsInf(c.Range[3], 0) {
		c.Range = def.Range
	}
	return &cieSpace{kind: sp.Kind, white: c.WhitePoint, gamma: c.Gamma, matrix: c.Matrix, rng: c.Range,
		adapt: icc.Adaptation(c.WhitePoint, icc.D50)}
}

// labOf turns XYZ relative to the space's white into D50 Lab.
func (s *cieSpace) labOf(xyz [3]float64) [3]float64 {
	return icc.XYZToLab(s.adapt.Apply(xyz))
}

// gammaOf decodes one component: 0..1 raised to the gamma.
func cieGamma(v, g float64) float64 {
	v = clamp01(v)
	if g == 1 {
		return v
	}
	return math.Pow(v, g)
}

// lab is the D50 Lab of a colour with the components comps of the space.
func (s *cieSpace) lab(comps [3]float64) [3]float64 {
	switch s.kind {
	case device.CalGray:
		a := cieGamma(comps[0], s.gamma[0])
		return s.labOf([3]float64{s.white[0] * a, s.white[1] * a, s.white[2] * a})
	case device.CalRGB:
		return s.labOf(s.rgbXYZ(cieGamma(comps[0], s.gamma[0]), cieGamma(comps[1], s.gamma[1]), cieGamma(comps[2], s.gamma[2])))
	}
	// Lab: L is 0..100, a and b are limited to the range (8.6.5.4).
	l := math.Min(math.Max(comps[0], 0), 100)
	if math.IsNaN(comps[0]) {
		l = 0
	}
	a := clampTo(comps[1], s.rng[0], s.rng[1])
	b := clampTo(comps[2], s.rng[2], s.rng[3])
	m := (l + 16) / 116
	g := func(x float64) float64 {
		if x >= 6.0/29.0 {
			return x * x * x
		}
		return 108.0 / 841.0 * (x - 4.0/29.0)
	}
	return s.labOf([3]float64{s.white[0] * g(m+a/500), s.white[1] * g(m), s.white[2] * g(m-b/200)})
}

func clampTo(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	return math.Min(math.Max(v, lo), hi)
}

// rgbXYZ applies the CalRGB matrix to the decoded components (8.6.5.3).
func (s *cieSpace) rgbXYZ(a, b, c float64) [3]float64 {
	m := &s.matrix
	return [3]float64{
		m[0]*a + m[3]*b + m[6]*c,
		m[1]*a + m[4]*b + m[7]*c,
		m[2]*a + m[5]*b + m[8]*c,
	}
}

// labSamples fills dst (L, a, b per pixel, as the Lab pixel format stores
// them) from n 8-bit pixels of the space.
func (s *cieSpace) labSamples(dst []float32, samples []byte, n int) {
	switch s.kind {
	case device.CalGray:
		var lut [256][3]float32
		for i := range lut {
			l := s.lab([3]float64{float64(i) / 255})
			lut[i] = [3]float32{float32(l[0]), float32(l[1]), float32(l[2])}
		}
		for i := 0; i < n; i++ {
			copy(dst[3*i:3*i+3], lut[samples[i]][:])
		}
	case device.CalRGB:
		var lin [3][256]float64
		for c := range lin {
			for i := range lin[c] {
				lin[c][i] = cieGamma(float64(i)/255, s.gamma[c])
			}
		}
		// One matrix from decoded components to D50 XYZ.
		m := &s.matrix
		am := icc.Mat3{{m[0], m[3], m[6]}, {m[1], m[4], m[7]}, {m[2], m[5], m[8]}}
		t := s.adapt.Mul(&am)
		for i := 0; i < n; i++ {
			v := [3]float64{lin[0][samples[3*i]], lin[1][samples[3*i+1]], lin[2][samples[3*i+2]]}
			l := icc.XYZToLab(t.Apply(v))
			dst[3*i], dst[3*i+1], dst[3*i+2] = float32(l[0]), float32(l[1]), float32(l[2])
		}
	default:
		// Samples 0..255 map onto L 0..100 and the a and b ranges.
		da, db := (s.rng[1]-s.rng[0])/255, (s.rng[3]-s.rng[2])/255
		var m [3][256]float64
		for i := 0; i < 256; i++ {
			m[0][i] = float64(i) * (100.0 / 255)
			m[1][i] = s.rng[0] + float64(i)*da
			m[2][i] = s.rng[2] + float64(i)*db
		}
		for i := 0; i < n; i++ {
			l := s.lab([3]float64{m[0][samples[3*i]], m[1][samples[3*i+1]], m[2][samples[3*i+2]]})
			dst[3*i], dst[3*i+1], dst[3*i+2] = float32(l[0]), float32(l[1]), float32(l[2])
		}
	}
}
