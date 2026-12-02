package oneimage

import (
	"fmt"
	"image"
	"math"
	"strings"

	"recursiveai.org/go/oneimage/internal/resample"
)

// PointF is a point with fractional coordinates.
type PointF struct{ X, Y float64 }

// Matrix is a 3x3 projective matrix in row-major order. It maps source
// coordinates to destination coordinates as column vectors,
// (x', y', w') = M * (x, y, 1), with the origin at the top-left corner of the
// top-left pixel (pixel edges, so a pixel centre is at +0.5), x to the right
// and y down. An affine map has w' = 1 (last row 0, 0, 1).
type Matrix [9]float64

// MatrixIdentity returns the identity matrix.
func MatrixIdentity() Matrix { return Matrix{1, 0, 0, 0, 1, 0, 0, 0, 1} }

// MatrixFromAffine returns the affine map x' = a*x + b*y + tx,
// y' = c*x + d*y + ty.
func MatrixFromAffine(a, b, c, d, tx, ty float64) Matrix {
	return Matrix{a, b, tx, c, d, ty, 0, 0, 1}
}

// MatrixTranslation returns the translation by (x, y).
func MatrixTranslation(x, y float64) Matrix { return Matrix{1, 0, x, 0, 1, y, 0, 0, 1} }

// MatrixScale returns the scaling by (sx, sy) about the point (ox, oy), which
// stays fixed.
func MatrixScale(sx, sy, ox, oy float64) Matrix {
	return Matrix{sx, 0, ox - sx*ox, 0, sy, oy - sy*oy, 0, 0, 1}
}

// MatrixRotation returns the clockwise rotation (on a screen with y down) by
// degrees about the point (cx, cy).
func MatrixRotation(degrees, cx, cy float64) Matrix {
	s, c := math.Sincos(degrees * math.Pi / 180)
	return Matrix{c, -s, cx - c*cx + s*cy, s, c, cy - s*cx - c*cy, 0, 0, 1}
}

// MatrixSkew returns the shear in which x moves by tan(dx) * (y - oy) and y by
// tan(dy) * (x - ox), with dx and dy in degrees; the point (ox, oy) stays
// fixed.
func MatrixSkew(dxDegrees, dyDegrees, ox, oy float64) Matrix {
	tx, ty := math.Tan(dxDegrees*math.Pi/180), math.Tan(dyDegrees*math.Pi/180)
	return Matrix{1, tx, -tx * oy, ty, 1, -ty * ox, 0, 0, 1}
}

// TaperSide names the edge of a rectangle a taper pulls in.
type TaperSide uint8

// The edges a taper can pull in.
const (
	TaperTop TaperSide = iota
	TaperBottom
	TaperLeft
	TaperRight
)

var taperSideNames = [...]string{"top", "bottom", "left", "right"}

func (s TaperSide) String() string {
	if int(s) < len(taperSideNames) {
		return taperSideNames[s]
	}
	return "TaperSide(" + fmt.Sprint(int(s)) + ")"
}

// TaperCorner says which end of the pulled-in edge moves.
type TaperCorner uint8

// Both ends move symmetrically; or only the left (or top) end; or only the
// right (or bottom) end.
const (
	TaperBoth TaperCorner = iota
	TaperLeftOrTop
	TaperRightOrBottom
)

var taperCornerNames = [...]string{"both", "left-or-top", "right-or-bottom"}

func (c TaperCorner) String() string {
	if int(c) < len(taperCornerNames) {
		return taperCornerNames[c]
	}
	return "TaperCorner(" + fmt.Sprint(int(c)) + ")"
}

// ParseTaperSide reads "top", "bottom", "left" or "right".
func ParseTaperSide(s string) (TaperSide, error) {
	s = asciiLower(s)
	for i, n := range taperSideNames {
		if n == s {
			return TaperSide(i), nil
		}
	}
	return 0, fmt.Errorf("%w: unknown taper side %q", ErrOperation, s)
}

// ParseTaperCorner reads "both", "left-or-top" or "right-or-bottom".
func ParseTaperCorner(s string) (TaperCorner, error) {
	s = asciiLower(s)
	for i, n := range taperCornerNames {
		if n == s {
			return TaperCorner(i), nil
		}
	}
	return 0, fmt.Errorf("%w: unknown taper corner %q", ErrOperation, s)
}

// MatrixTaper returns the map that pulls the named edge of a width x height
// rectangle in to amount (0 < amount <= 1) of its length, keeping the
// opposite edge: a trapezoid. Other values are an [ErrOperation].
func MatrixTaper(width, height float64, side TaperSide, corner TaperCorner, amount float64) (Matrix, error) {
	if !(amount > 0 && amount <= 1) || !(width > 0) || !(height > 0) || !opFinite(width, height) {
		return Matrix{}, fmt.Errorf("%w: taper needs a positive size and 0 < amount <= 1", ErrOperation)
	}
	src := [4]PointF{{0, 0}, {width, 0}, {width, height}, {0, height}}
	dst := src
	switch side {
	case TaperTop, TaperBottom:
		l, r := 0, 1
		if side == TaperBottom {
			l, r = 3, 2
		}
		n := width * (1 - amount)
		switch corner {
		case TaperBoth:
			dst[l].X += n / 2
			dst[r].X -= n / 2
		case TaperRightOrBottom:
			dst[r].X -= n
		default:
			dst[l].X += n
		}
	default:
		t, b := 0, 3
		if side == TaperRight {
			t, b = 1, 2
		}
		n := height * (1 - amount)
		switch corner {
		case TaperBoth:
			dst[t].Y += n / 2
			dst[b].Y -= n / 2
		case TaperRightOrBottom:
			dst[b].Y -= n
		default:
			dst[t].Y += n
		}
	}
	return geomQuadMatrix(src, dst)
}

// MatrixFromQuads returns the projective map taking the four points from to
// the four points to, in corresponding order. Both quadrilaterals must be
// convex and not degenerate, otherwise the error is an [ErrOperation].
func MatrixFromQuads(from, to [4]PointF) (Matrix, error) {
	if !geomConvex(from) || !geomConvex(to) {
		return Matrix{}, fmt.Errorf("%w: a quadrilateral is not convex", ErrOperation)
	}
	return geomQuadMatrix(from, to)
}

// MatrixFromRectangle returns the map taking the corners of a width x height
// rectangle (top-left, top-right, bottom-right, bottom-left) to corners.
func MatrixFromRectangle(width, height float64, corners [4]PointF) (Matrix, error) {
	return MatrixFromQuads([4]PointF{{0, 0}, {width, 0}, {width, height}, {0, height}}, corners)
}

func geomConvex(q [4]PointF) bool {
	sign := 0
	for i := 0; i < 4; i++ {
		a, b, c := q[i], q[(i+1)%4], q[(i+2)%4]
		cross := (b.X-a.X)*(c.Y-b.Y) - (b.Y-a.Y)*(c.X-b.X)
		if !opFinite(cross) || cross == 0 {
			return false
		}
		s := 1
		if cross < 0 {
			s = -1
		}
		if sign != 0 && s != sign {
			return false
		}
		sign = s
	}
	return true
}

// geomQuadMatrix solves the direct linear transform for four point pairs.
func geomQuadMatrix(src, dst [4]PointF) (Matrix, error) {
	var a [8][9]float64
	for i := 0; i < 4; i++ {
		x, y, u, v := src[i].X, src[i].Y, dst[i].X, dst[i].Y
		a[2*i] = [9]float64{x, y, 1, 0, 0, 0, -u * x, -u * y, u}
		a[2*i+1] = [9]float64{0, 0, 0, x, y, 1, -v * x, -v * y, v}
	}
	for c := 0; c < 8; c++ {
		p := c
		for r := c + 1; r < 8; r++ {
			if math.Abs(a[r][c]) > math.Abs(a[p][c]) {
				p = r
			}
		}
		if math.Abs(a[p][c]) < 1e-12 || math.IsNaN(a[p][c]) {
			return Matrix{}, fmt.Errorf("%w: the four points do not define a projective map", ErrOperation)
		}
		a[c], a[p] = a[p], a[c]
		for r := 0; r < 8; r++ {
			if r == c {
				continue
			}
			f := a[r][c] / a[c][c]
			for k := c; k < 9; k++ {
				a[r][k] -= f * a[c][k]
			}
		}
	}
	var s [8]float64
	for i := range s {
		s[i] = a[i][8] / a[i][i]
	}
	return Matrix{s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], 1}, nil
}

// Then returns the map that applies m first and n second.
func (m Matrix) Then(n Matrix) Matrix { return geomMul(n, m) }

func geomMul(a, b Matrix) Matrix {
	var r Matrix
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			r[i*3+j] = a[i*3]*b[j] + a[i*3+1]*b[3+j] + a[i*3+2]*b[6+j]
		}
	}
	return r
}

// Det returns the determinant.
func (m Matrix) Det() float64 {
	return m[0]*(m[4]*m[8]-m[5]*m[7]) - m[1]*(m[3]*m[8]-m[5]*m[6]) + m[2]*(m[3]*m[7]-m[4]*m[6])
}

// Inverse returns the inverse map, or an [ErrUnsupported] error for a
// singular matrix.
func (m Matrix) Inverse() (Matrix, error) {
	d := m.Det()
	if !opFinite(d) || math.Abs(d) < 1e-12 {
		return Matrix{}, &UnsupportedError{Feature: "a singular matrix"}
	}
	return Matrix{
		(m[4]*m[8] - m[5]*m[7]) / d, (m[2]*m[7] - m[1]*m[8]) / d, (m[1]*m[5] - m[2]*m[4]) / d,
		(m[5]*m[6] - m[3]*m[8]) / d, (m[0]*m[8] - m[2]*m[6]) / d, (m[2]*m[3] - m[0]*m[5]) / d,
		(m[3]*m[7] - m[4]*m[6]) / d, (m[1]*m[6] - m[0]*m[7]) / d, (m[0]*m[4] - m[1]*m[3]) / d,
	}, nil
}

// Point maps (x, y); ok is false when the point goes to infinity.
func (m Matrix) Point(x, y float64) (px, py float64, ok bool) {
	w := m[6]*x + m[7]*y + m[8]
	if w == 0 {
		return 0, 0, false
	}
	return (m[0]*x + m[1]*y + m[2]) / w, (m[3]*x + m[4]*y + m[5]) / w, true
}

// MatrixBuilder composes a projective map from steps, as the image it is
// applied to is only known later: steps that default to the image centre
// (rotation, skew) or the whole image (a quad) resolve against its size. A
// step is appended (applied after the ones so far) or prepended (applied
// before them). The zero value is an empty builder; steps return the builder.
type MatrixBuilder struct {
	steps []geomStep
}

type geomStep struct {
	kind   string // matrix, taper, quad, rotation_degrees, scale, skew_degrees, translation
	pre    bool
	m      Matrix
	args   []float64
	side   TaperSide
	corner TaperCorner
	given  [2]bool // for rotation: cx and cy given; for skew: ox and oy given
}

func (b *MatrixBuilder) add(s geomStep) *MatrixBuilder {
	b.steps = append(b.steps, s)
	return b
}

// AppendMatrix adds the map m after the existing steps.
func (b *MatrixBuilder) AppendMatrix(m Matrix) *MatrixBuilder {
	return b.add(geomStep{kind: "matrix", m: m})
}

// PrependMatrix adds the map m before the existing steps.
func (b *MatrixBuilder) PrependMatrix(m Matrix) *MatrixBuilder {
	return b.add(geomStep{kind: "matrix", pre: true, m: m})
}

// AppendTaper adds a taper of the whole image after the existing steps.
func (b *MatrixBuilder) AppendTaper(side TaperSide, corner TaperCorner, amount float64) *MatrixBuilder {
	return b.add(geomStep{kind: "taper", side: side, corner: corner, args: []float64{amount}})
}

// PrependTaper adds a taper of the whole image before the existing steps.
func (b *MatrixBuilder) PrependTaper(side TaperSide, corner TaperCorner, amount float64) *MatrixBuilder {
	return b.add(geomStep{kind: "taper", pre: true, side: side, corner: corner, args: []float64{amount}})
}

// AppendQuad adds the map taking the image rectangle to the four corners
// (top-left, top-right, bottom-right, bottom-left) after the existing steps.
func (b *MatrixBuilder) AppendQuad(corners [4]PointF) *MatrixBuilder {
	args := make([]float64, 0, 8)
	for _, c := range corners {
		args = append(args, c.X, c.Y)
	}
	return b.add(geomStep{kind: "quad", args: args})
}

// AppendRotationDegrees adds a clockwise rotation about the image centre
// after the existing steps.
func (b *MatrixBuilder) AppendRotationDegrees(degrees float64) *MatrixBuilder {
	return b.add(geomStep{kind: "rotation_degrees", args: []float64{degrees}})
}

// AppendRotationAbout adds a clockwise rotation about (cx, cy).
func (b *MatrixBuilder) AppendRotationAbout(degrees, cx, cy float64) *MatrixBuilder {
	return b.add(geomStep{kind: "rotation_degrees", args: []float64{degrees, cx, cy}, given: [2]bool{true, true}})
}

// PrependRotationDegrees adds a clockwise rotation about the image centre
// before the existing steps.
func (b *MatrixBuilder) PrependRotationDegrees(degrees float64) *MatrixBuilder {
	return b.add(geomStep{kind: "rotation_degrees", pre: true, args: []float64{degrees}})
}

// AppendScale adds a scaling about the origin after the existing steps.
func (b *MatrixBuilder) AppendScale(x, y float64) *MatrixBuilder {
	return b.add(geomStep{kind: "scale", args: []float64{x, y}})
}

// PrependScale adds a scaling about the origin before the existing steps.
func (b *MatrixBuilder) PrependScale(x, y float64) *MatrixBuilder {
	return b.add(geomStep{kind: "scale", pre: true, args: []float64{x, y}})
}

// AppendSkewDegrees adds a shear about the image centre after the existing
// steps.
func (b *MatrixBuilder) AppendSkewDegrees(x, y float64) *MatrixBuilder {
	return b.add(geomStep{kind: "skew_degrees", args: []float64{x, y}})
}

// AppendSkewAbout adds a shear about (ox, oy).
func (b *MatrixBuilder) AppendSkewAbout(x, y, ox, oy float64) *MatrixBuilder {
	return b.add(geomStep{kind: "skew_degrees", args: []float64{x, y, ox, oy}, given: [2]bool{true, true}})
}

// PrependSkewDegrees adds a shear about the image centre before the existing
// steps.
func (b *MatrixBuilder) PrependSkewDegrees(x, y float64) *MatrixBuilder {
	return b.add(geomStep{kind: "skew_degrees", pre: true, args: []float64{x, y}})
}

// AppendTranslation adds a translation after the existing steps.
func (b *MatrixBuilder) AppendTranslation(x, y float64) *MatrixBuilder {
	return b.add(geomStep{kind: "translation", args: []float64{x, y}})
}

// PrependTranslation adds a translation before the existing steps.
func (b *MatrixBuilder) PrependTranslation(x, y float64) *MatrixBuilder {
	return b.add(geomStep{kind: "translation", pre: true, args: []float64{x, y}})
}

// PrependRotationAbout adds a clockwise rotation about (cx, cy) before the
// existing steps.
func (b *MatrixBuilder) PrependRotationAbout(degrees, cx, cy float64) *MatrixBuilder {
	return b.add(geomStep{kind: "rotation_degrees", pre: true, args: []float64{degrees, cx, cy}, given: [2]bool{true, true}})
}

// PrependSkewAbout adds a shear about (ox, oy) before the existing steps.
func (b *MatrixBuilder) PrependSkewAbout(x, y, ox, oy float64) *MatrixBuilder {
	return b.add(geomStep{kind: "skew_degrees", pre: true, args: []float64{x, y, ox, oy}, given: [2]bool{true, true}})
}

// PrependQuad adds the map taking the image rectangle to the four corners
// before the existing steps.
func (b *MatrixBuilder) PrependQuad(corners [4]PointF) *MatrixBuilder {
	args := make([]float64, 0, 8)
	for _, c := range corners {
		args = append(args, c.X, c.Y)
	}
	return b.add(geomStep{kind: "quad", pre: true, args: args})
}

// Matrix resolves the steps for an image of width x height pixels.
func (b *MatrixBuilder) Matrix(width, height int) (Matrix, error) {
	w, h := float64(width), float64(height)
	m := MatrixIdentity()
	for _, s := range b.steps {
		var n Matrix
		switch s.kind {
		case "matrix":
			n = s.m
		case "taper":
			t, err := MatrixTaper(w, h, s.side, s.corner, s.args[0])
			if err != nil {
				return Matrix{}, err
			}
			n = t
		case "quad":
			var c [4]PointF
			for i := range c {
				c[i] = PointF{s.args[2*i], s.args[2*i+1]}
			}
			t, err := MatrixFromRectangle(w, h, c)
			if err != nil {
				return Matrix{}, err
			}
			n = t
		case "rotation_degrees":
			cx, cy := w/2, h/2
			if s.given[0] {
				cx, cy = s.args[1], s.args[2]
			}
			n = MatrixRotation(s.args[0], cx, cy)
		case "scale":
			n = MatrixScale(s.args[0], s.args[1], 0, 0)
		case "skew_degrees":
			ox, oy := w/2, h/2
			if s.given[0] {
				ox, oy = s.args[2], s.args[3]
			}
			n = MatrixSkew(s.args[0], s.args[1], ox, oy)
		default:
			n = MatrixTranslation(s.args[0], s.args[1])
		}
		if s.pre {
			m = geomMul(m, n)
		} else {
			m = geomMul(n, m)
		}
	}
	return m, nil
}

func (b *MatrixBuilder) describe() string {
	parts := make([]string, len(b.steps))
	for i, s := range b.steps {
		dir := "append"
		if s.pre {
			dir = "prepend"
		}
		parts[i] = fmt.Sprintf("%s_%s%v", dir, s.kind, s.args)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// ---- operations ----

type transformOp struct {
	name    string
	degrees float64
	m       Matrix
	builder *MatrixBuilder
	cfg     *opConfig
}

// Rotate returns the operation that turns the image clockwise by degrees.
// Multiples of 90 move pixels exactly and ignore every option. Other angles
// resample through [WithFilter] (default Catmull-Rom), in linear light unless
// [WithLinear](false); by default the canvas grows to hold the whole rotated
// image ([WithExpand](false) keeps the size and cuts the corners) and
// uncovered areas show the background ([WithBackground], or what [WithEdge]
// says for the other edge modes). A non-finite angle is an [ErrOperation].
func Rotate(degrees float64, opts ...OpOption) Op {
	return &transformOp{name: "rotate", degrees: degrees, cfg: newOpConfig(opts)}
}

// Affine returns the operation that applies x' = a*x + b*y + tx,
// y' = c*x + d*y + ty to the image, with the options of [Rotate]. With
// expansion on (the default) the canvas is the bounding box of the
// transformed image and its origin moves with it, so a pure translation
// shifts nothing visible. A singular matrix is an [ErrUnsupported].
func Affine(a, b, c, d, tx, ty float64, opts ...OpOption) Op {
	return &transformOp{name: "affine", m: MatrixFromAffine(a, b, c, d, tx, ty), cfg: newOpConfig(opts)}
}

// Perspective returns the operation that applies the projective map m, with
// the options of [Rotate]. All four corners of the image must land on the
// same side of the horizon (w' > 0, or all < 0, in which case the matrix is
// negated); otherwise, and for a singular matrix, the error is an
// [ErrUnsupported]. Pixels whose source lies behind the horizon show the
// background.
func Perspective(m Matrix, opts ...OpOption) Op {
	return &transformOp{name: "perspective", m: m, cfg: newOpConfig(opts)}
}

// PerspectiveBuilder is [Perspective] with the matrix resolved from b for
// each image's size.
func PerspectiveBuilder(b *MatrixBuilder, opts ...OpOption) Op {
	return &transformOp{name: "perspective", builder: b, cfg: newOpConfig(opts)}
}

// PerspectiveCorners is [Perspective] with the map taking the image's
// corners (top-left, top-right, bottom-right, bottom-left) to corners, which
// must form a convex quadrilateral ([ErrOperation] otherwise).
func PerspectiveCorners(corners [4]PointF, opts ...OpOption) Op {
	b := (&MatrixBuilder{}).AppendQuad(corners)
	return &transformOp{name: "perspective", builder: b, cfg: newOpConfig(opts)}
}

func (o *transformOp) Name() string { return o.name }

func (o *transformOp) Params() []Param {
	c := o.cfg
	var ps []Param
	switch {
	case o.name == "rotate":
		ps = []Param{{"degrees", o.degrees}}
	case o.name == "affine":
		m := o.m
		ps = []Param{{"a", m[0]}, {"b", m[1]}, {"c", m[3]}, {"d", m[4]}, {"tx", m[2]}, {"ty", m[5]}}
	case o.builder != nil:
		ps = []Param{{"builder", o.builder.describe()}}
	default:
		ps = []Param{{"matrix", o.m[:]}}
	}
	return append(ps, Param{"expand", !c.noExpand}, Param{"filter", c.filter.String()}, Param{"edge", c.edge.String()},
		Param{"linear", !c.stored}, Param{"background", c.backgroundParam()})
}

func (o *transformOp) Apply(img *Image) (*Image, error) {
	c := o.cfg
	w, h := img.Width(), img.Height()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("%w: empty image", ErrOperation)
	}
	if int(c.edge) >= len(edgeNames) || int(c.filter) >= len(filterNames) {
		return nil, fmt.Errorf("%w: unknown filter or edge mode", ErrOperation)
	}
	var m Matrix
	switch {
	case o.name == "rotate":
		if !opFinite(o.degrees) {
			return nil, fmt.Errorf("%w: rotation angle is not finite", ErrOperation)
		}
		k := math.Mod(o.degrees, 360)
		if k < 0 {
			k += 360
		}
		switch k {
		case 0:
			return img, nil
		case 90:
			return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) { return geomPermute(p, 6), nil })
		case 180:
			return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) { return geomPermute(p, 3), nil })
		case 270:
			return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) { return geomPermute(p, 8), nil })
		}
		m = MatrixRotation(o.degrees, float64(w)/2, float64(h)/2)
	case o.builder != nil:
		var err error
		if m, err = o.builder.Matrix(w, h); err != nil {
			return nil, err
		}
	default:
		m = o.m
	}
	for _, v := range m {
		if !opFinite(v) {
			return nil, fmt.Errorf("%w: matrix has a non-finite entry", ErrOperation)
		}
	}
	if math.Abs(m.Det()) < 1e-12 {
		return nil, &UnsupportedError{Feature: "a singular matrix"}
	}
	corners := [4][2]float64{{0, 0}, {float64(w), 0}, {float64(w), float64(h)}, {0, float64(h)}}
	pos, neg := 0, 0
	for _, p := range corners {
		if m[6]*p[0]+m[7]*p[1]+m[8] > 0 {
			pos++
		} else if m[6]*p[0]+m[7]*p[1]+m[8] < 0 {
			neg++
		}
	}
	switch {
	case neg == 4:
		for i := range m {
			m[i] = -m[i]
		}
	case pos != 4:
		return nil, &UnsupportedError{Feature: "a projective map with the image crossing the horizon"}
	}
	ow, oh, ox, oy := w, h, 0.0, 0.0
	if !c.noExpand {
		lo := [2]float64{math.Inf(1), math.Inf(1)}
		hi := [2]float64{math.Inf(-1), math.Inf(-1)}
		for _, p := range corners {
			x, y, _ := m.Point(p[0], p[1])
			lo[0], lo[1] = math.Min(lo[0], x), math.Min(lo[1], y)
			hi[0], hi[1] = math.Max(hi[0], x), math.Max(hi[1], y)
		}
		fw, fh := math.Ceil(hi[0]-lo[0]-1e-6), math.Ceil(hi[1]-lo[1]-1e-6)
		if !opFinite(fw, fh) || fw > 1<<30 || fh > 1<<30 {
			return nil, &LimitError{Format: o.name, Limit: "result size"}
		}
		ow, oh = max(int(fw), 1), max(int(fh), 1)
		ox, oy = lo[0], lo[1]
	}
	if err := c.checkOutput(o.name, len(img.Frames), ow, oh); err != nil {
		return nil, err
	}
	inv, err := m.Inverse()
	if err != nil {
		return nil, err
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		return geomSample(p, inv, ow, oh, ox, oy, c)
	})
}

// geomSample renders the ow x oh result: output pixel (i, j) has its centre
// at (ox+i+0.5, oy+j+0.5) in destination space; the inverse map takes it
// back into the source, where a separable kernel reconstructs the value
// between the pixel centres.
func geomSample(p *Pixmap, inv Matrix, ow, oh int, ox, oy float64, c *opConfig) (*Pixmap, error) {
	src, converted, err := resizeStraight(p)
	if err != nil {
		return nil, err
	}
	resizeInitLUTs()
	s := newResizeSpec(src.Format, !c.stored)
	sw, sh, nc := src.Rect.Dx(), src.Rect.Dy(), s.nc
	px, err := geomPixel(src.Format, c.background)
	if err != nil {
		return nil, err
	}
	bgw := make([]float32, nc)
	resizeUnpackRow(px, 0, s, bgw)
	wk := make([]float32, sw*sh*nc)
	resizeParallel(sh, resizeWorkers(c.par, sh, int64(sw)*int64(sh)), func(lo, hi int) {
		for y := lo; y < hi; y++ {
			resizeUnpackRow(src, src.Rect.Min.Y+y, s, wk[y*sw*nc:(y+1)*sw*nc])
		}
	})

	filter := c.filter
	var taps int
	var ktab []float32
	const kres = 1024
	var sup float64
	nearest := filter == FilterNearest
	if filter == FilterAuto {
		filter = FilterCatmullRom
	}
	rf := resizeKernelFilter(filter, false)
	if nearest {
		taps = 1
	} else {
		sup = resample.Support(rf)
		taps = 2 * int(math.Ceil(sup))
		ktab = make([]float32, int(sup*kres)+2)
		for i := range ktab {
			ktab[i] = float32(resample.Kernel(rf, float64(i)/kres))
		}
	}
	kernel := func(d float64) float32 {
		d = math.Abs(d)
		x := d * kres
		i := int(x)
		if i+1 >= len(ktab) {
			return 0
		}
		f := float32(x - float64(i))
		return ktab[i] + (ktab[i+1]-ktab[i])*f
	}
	edge := c.edge
	out := NewPixmap(image.Rect(0, 0, ow, oh), src.Format)
	resizeParallel(oh, resizeWorkers(c.par, oh, int64(ow)*int64(oh)*int64(taps*taps+1)), func(lo, hi int) {
		row := make([]float32, ow*nc)
		wx := make([]float32, taps)
		wy := make([]float32, taps)
		ixs := make([]int, taps)
		oxs := make([]bool, taps)
		hs := make([]float32, nc)
		acc := make([]float32, nc)
		locate := func(idx, n int) (int, bool) {
			if edge == EdgeConstant {
				if idx < 0 || idx >= n {
					return 0, true
				}
				return idx, false
			}
			return geomEdgeIndex(idx, n, edge), false
		}
		for j := lo; j < hi; j++ {
			dy := oy + float64(j) + 0.5
			for i := 0; i < ow; i++ {
				dx := ox + float64(i) + 0.5
				qw := inv[6]*dx + inv[7]*dy + inv[8]
				o := row[i*nc : i*nc+nc : i*nc+nc]
				sx := (inv[0]*dx + inv[1]*dy + inv[2]) / qw
				sy := (inv[3]*dx + inv[4]*dy + inv[5]) / qw
				if qw == 0 || !opFinite(sx, sy) {
					copy(o, bgw)
					continue
				}
				for k := range acc {
					acc[k] = 0
				}
				if nearest {
					ix, ox1 := locate(int(math.Floor(sx)), sw)
					iy, oy1 := locate(int(math.Floor(sy)), sh)
					if ox1 || oy1 {
						copy(o, bgw)
					} else {
						copy(o, wk[(iy*sw+ix)*nc:(iy*sw+ix)*nc+nc])
					}
					continue
				}
				u, v := sx-0.5, sy-0.5
				jx, jy := int(math.Floor(u)), int(math.Floor(v))
				t := taps / 2
				var sumx, sumy float32
				for k := 0; k < taps; k++ {
					fx := jx - t + 1 + k
					wx[k] = kernel(u - float64(fx))
					sumx += wx[k]
					ixs[k], oxs[k] = locate(fx, sw)
				}
				for k := 0; k < taps; k++ {
					wy[k] = kernel(v - float64(jy-t+1+k))
					sumy += wy[k]
				}
				if sumx == 0 || sumy == 0 {
					copy(o, bgw)
					continue
				}
				ix := 1 / sumx
				iy := 1 / sumy
				for a := 0; a < taps; a++ {
					fy := jy - t + 1 + a
					ry, outY := locate(fy, sh)
					for k := range hs {
						hs[k] = 0
					}
					for b := 0; b < taps; b++ {
						w := wx[b] * ix
						if outY || oxs[b] {
							for k := range hs {
								hs[k] += w * bgw[k]
							}
							continue
						}
						q := wk[(ry*sw+ixs[b])*nc : (ry*sw+ixs[b])*nc+nc]
						for k := range hs {
							hs[k] += w * q[k]
						}
					}
					w := wy[a] * iy
					for k := range acc {
						acc[k] += w * hs[k]
					}
				}
				copy(o, acc)
			}
			resizePackRow(out, j, row, s)
		}
	})
	if converted {
		return out.Convert(p.Format)
	}
	return out, nil
}
