package icc

import "math"

// D50 is the PCS illuminant of ICC.1 clause 7.2.16 (rounded as the standard
// writes it). Lab values are relative to it.
var D50 = [3]float64{0.9642, 1.0, 0.8249}

// perceptualBlack is the PCS black of the v4 perceptual reference medium,
// L* = 3.1373 (ICC.1 clause 6.3.2 and Annex), as XYZ.
var perceptualBlack = [3]float64{0.00336, 0.0034731, 0.00287}

// Mat3 is a row-major 3x3 matrix.
type Mat3 [3][3]float64

// Apply multiplies the matrix by a column vector.
func (m *Mat3) Apply(v [3]float64) [3]float64 {
	return [3]float64{
		m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2],
	}
}

// Mul returns m*n.
func (m *Mat3) Mul(n *Mat3) Mat3 {
	var r Mat3
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			r[i][j] = m[i][0]*n[0][j] + m[i][1]*n[1][j] + m[i][2]*n[2][j]
		}
	}
	return r
}

// Inverse returns the inverse and whether the matrix was invertible.
func (m *Mat3) Inverse() (Mat3, bool) {
	a, b, c := m[0][0], m[0][1], m[0][2]
	d, e, f := m[1][0], m[1][1], m[1][2]
	g, h, i := m[2][0], m[2][1], m[2][2]
	det := a*(e*i-f*h) - b*(d*i-f*g) + c*(d*h-e*g)
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) < 1e-12 {
		return Mat3{}, false
	}
	return Mat3{
		{(e*i - f*h) / det, (c*h - b*i) / det, (b*f - c*e) / det},
		{(f*g - d*i) / det, (a*i - c*g) / det, (c*d - a*f) / det},
		{(d*h - e*g) / det, (b*g - a*h) / det, (a*e - b*d) / det},
	}, true
}

// XYZToLab converts D50-relative XYZ to CIE Lab (ICC.1 Annex A).
func XYZToLab(xyz [3]float64) [3]float64 {
	f := func(t float64) float64 {
		if t > 216.0/24389.0 {
			return math.Cbrt(t)
		}
		return (841.0/108.0)*t + 4.0/29.0
	}
	fx, fy, fz := f(xyz[0]/D50[0]), f(xyz[1]/D50[1]), f(xyz[2]/D50[2])
	return [3]float64{116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)}
}

// LabToXYZ is the inverse of XYZToLab.
func LabToXYZ(lab [3]float64) [3]float64 {
	g := func(t float64) float64 {
		if t > 6.0/29.0 {
			return t * t * t
		}
		return (108.0 / 841.0) * (t - 4.0/29.0)
	}
	fy := (lab[0] + 16) / 116
	fx, fz := fy+lab[1]/500, fy-lab[2]/200
	return [3]float64{D50[0] * g(fx), D50[1] * g(fy), D50[2] * g(fz)}
}

func clamp01(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// Bradford is the cone response matrix of ICC.1 Annex E.
var bradford = Mat3{{0.8951, 0.2664, -0.1614}, {-0.7502, 1.7135, 0.0367}, {0.0389, -0.0685, 1.0296}}

// Adaptation returns the Bradford chromatic adaptation matrix from white src
// to white dst (XYZ).
func Adaptation(src, dst [3]float64) Mat3 {
	s, d := bradford.Apply(src), bradford.Apply(dst)
	scale := Mat3{{d[0] / s[0], 0, 0}, {0, d[1] / s[1], 0}, {0, 0, d[2] / s[2]}}
	inv, _ := bradford.Inverse()
	t := scale.Mul(&bradford)
	return inv.Mul(&t)
}

// xyOf returns XYZ with Y=1 for a chromaticity.
func xyOf(x, y float64) [3]float64 { return [3]float64{x / y, 1, (1 - x - y) / y} }

// PrimariesMatrix returns the linear-RGB-to-XYZ matrix for the chromaticities
// of the three primaries and the white point, adapted to the PCS white with
// Bradford: what ICC.1 colorant tags hold.
func PrimariesMatrix(r, g, b, w [2]float64) Mat3 {
	cr, cg, cb := xyOf(r[0], r[1]), xyOf(g[0], g[1]), xyOf(b[0], b[1])
	m := Mat3{{cr[0], cg[0], cb[0]}, {cr[1], cg[1], cb[1]}, {cr[2], cg[2], cb[2]}}
	wp := xyOf(w[0], w[1])
	inv, _ := m.Inverse()
	s := inv.Apply(wp)
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			m[i][j] *= s[j]
		}
	}
	a := Adaptation(wp, D50)
	return a.Mul(&m)
}
