package oneimage

import "math"

// Vec2 is a point or vector with fractional coordinates, in pixels unless a
// function says otherwise. Every float point in the library is a Vec2.
type Vec2 struct {
	// X is the horizontal coordinate, growing to the right.
	X float64
	// Y is the vertical coordinate, growing downwards.
	Y float64
}

// Matrix3x2 is the library's one affine map, written in the order SVG's
// matrix(a b c d e f) and canvas transforms use: a point (x, y) goes to
//
//	x' = x*M[0] + y*M[2] + M[4]
//	y' = x*M[1] + y*M[3] + M[5]
//
// Coordinates have their origin at the top-left corner, x to the right and y
// down, so a positive rotation turns clockwise on screen. The zero value maps
// every point to the origin; use [IdentityMatrix] for "no change".
//
// Matrices compose with [Matrix3x2.Mul]: m.Mul(n) applies m first, then n. The
// chaining methods [Matrix3x2.Rotate], [Matrix3x2.Scale],
// [Matrix3x2.Translate] and [Matrix3x2.Skew] read the same way: the step
// they add happens after what m already does. [Matrix3x2.Around] moves the
// fixed point of a map. The 3x3 [Matrix] is only for perspective maps.
type Matrix3x2 [6]float64

// IdentityMatrix is the map that changes nothing.
var IdentityMatrix = Matrix3x2{1, 0, 0, 1, 0, 0}

// TranslationMatrix moves points by (dx, dy).
func TranslationMatrix(dx, dy float64) Matrix3x2 { return Matrix3x2{1, 0, 0, 1, dx, dy} }

// ScaleMatrix scales about the origin.
func ScaleMatrix(sx, sy float64) Matrix3x2 { return Matrix3x2{sx, 0, 0, sy, 0, 0} }

// RotationMatrix turns points clockwise on screen (y down) by degrees about
// the origin. Use [Matrix3x2.Around] to turn about another point.
func RotationMatrix(degrees float64) Matrix3x2 {
	s, c := math.Sincos(degrees * math.Pi / 180)
	return Matrix3x2{c, s, -s, c, 0, 0}
}

// SkewMatrix is the shear in which x moves by tan(dxDegrees)*y and y by
// tan(dyDegrees)*x, about the origin.
func SkewMatrix(dxDegrees, dyDegrees float64) Matrix3x2 {
	return Matrix3x2{1, math.Tan(dyDegrees * math.Pi / 180), math.Tan(dxDegrees * math.Pi / 180), 1, 0, 0}
}

// Mul returns the map that applies m first and then n.
func (m Matrix3x2) Mul(n Matrix3x2) Matrix3x2 {
	return Matrix3x2{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

// Rotate returns m followed by a clockwise rotation about the origin.
func (m Matrix3x2) Rotate(degrees float64) Matrix3x2 { return m.Mul(RotationMatrix(degrees)) }

// Scale returns m followed by a scaling about the origin.
func (m Matrix3x2) Scale(sx, sy float64) Matrix3x2 { return m.Mul(ScaleMatrix(sx, sy)) }

// Translate returns m followed by a translation.
func (m Matrix3x2) Translate(dx, dy float64) Matrix3x2 { return m.Mul(TranslationMatrix(dx, dy)) }

// Skew returns m followed by a shear about the origin (see [SkewMatrix]).
func (m Matrix3x2) Skew(dxDegrees, dyDegrees float64) Matrix3x2 {
	return m.Mul(SkewMatrix(dxDegrees, dyDegrees))
}

// Around returns the map that does what m does as seen from the point
// (ox, oy): the point stays where m's linear part would leave it, so
// RotationMatrix(30).Around(cx, cy) turns about (cx, cy) and
// ScaleMatrix(2, 2).Around(ox, oy) leaves (ox, oy) fixed. Any translation
// already in m is kept.
func (m Matrix3x2) Around(ox, oy float64) Matrix3x2 {
	m[4] += ox - (ox*m[0] + oy*m[2])
	m[5] += oy - (ox*m[1] + oy*m[3])
	return m
}

// Apply maps a point.
func (m Matrix3x2) Apply(p Vec2) Vec2 {
	return Vec2{p.X*m[0] + p.Y*m[2] + m[4], p.X*m[1] + p.Y*m[3] + m[5]}
}

// Invert returns the inverse map and false when m is singular or not finite.
func (m Matrix3x2) Invert() (Matrix3x2, bool) {
	det := m[0]*m[3] - m[1]*m[2]
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return Matrix3x2{}, false
	}
	i0, i1, i2, i3 := m[3]/det, -m[1]/det, -m[2]/det, m[0]/det
	r := Matrix3x2{i0, i1, i2, i3, -(m[4]*i0 + m[5]*i2), -(m[4]*i1 + m[5]*i3)}
	for _, v := range r {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return Matrix3x2{}, false
		}
	}
	return r, true
}

// Matrix returns m as a 3x3 projective matrix (last row 0, 0, 1), for
// [Perspective] and [MatrixBuilder].
func (m Matrix3x2) Matrix() Matrix {
	return Matrix{m[0], m[2], m[4], m[1], m[3], m[5], 0, 0, 1}
}

func (m Matrix3x2) finite() bool {
	for _, v := range m {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}
