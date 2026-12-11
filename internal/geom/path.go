// Package geom holds the geometry the drawing engine builds on: paths of
// lines and Bézier curves, SVG path data, shape factories, flattening and
// the stroker. Paths are plain data; nothing here touches pixels.
package geom

import (
	"errors"
	"math"
	"slices"
)

// Verb is one path command.
type Verb uint8

// Path verbs. MoveTo, LineTo, QuadTo and CubicTo take 1, 1, 2 and 3 points;
// Close takes none.
const (
	MoveTo Verb = iota + 1
	LineTo
	QuadTo
	CubicTo
	Close
)

// Path is a list of figures as verbs and their points (x, y pairs). The zero
// value is the empty path. A Path is treated as immutable once built.
type Path struct {
	Verbs []Verb
	Pts   []float64
}

// ErrNonFinite is returned for NaN and infinite coordinates.
var ErrNonFinite = errors.New("geom: coordinate is not finite")

// ErrTooLarge is returned when a path or its flattening exceeds a bound.
var ErrTooLarge = errors.New("geom: path exceeds a size bound")

// Bounds on paths. MaxFlattenedPoints bounds the points of one flattening,
// MaxCommands the verbs of one path.
const (
	MaxFlattenedPoints = 1 << 24
	MaxCommands        = 1 << 25
)

func pointsOf(v Verb) int {
	switch v {
	case MoveTo, LineTo:
		return 1
	case QuadTo:
		return 2
	case CubicTo:
		return 3
	}
	return 0
}

// Empty reports whether the path has no figure that draws anything.
func (p Path) Empty() bool { return p.FigureCount() == 0 }

// FigureCount returns the number of figures that hold at least one segment.
func (p Path) FigureCount() int {
	n := 0
	started := false
	for _, v := range p.Verbs {
		switch v {
		case MoveTo:
			started = false
		case Close:
		default:
			if !started {
				n++
				started = true
			}
		}
	}
	return n
}

// Builder assembles a Path with the family's rules: a drawing command after
// a close starts a new figure at the figure's start point, a move that is
// followed by another move is dropped, and an arc is stored as cubics of at
// most 90 degrees.
type Builder struct {
	p      Path
	cx, cy float64
	sx, sy float64
	open   bool // a figure is open (a MoveTo has been issued and not closed)
	err    error
}

// Grow makes room for verbs more commands and pts more coordinates, so a
// path of known size is built without the copies appending makes.
func (b *Builder) Grow(verbs, pts int) {
	b.p.Verbs = slices.Grow(b.p.Verbs, verbs)
	b.p.Pts = slices.Grow(b.p.Pts, pts)
}

// Err returns the first error (a non-finite coordinate, or a size bound).
func (b *Builder) Err() error { return b.err }

func (b *Builder) check(v ...float64) bool {
	if b.err != nil {
		return false
	}
	for _, f := range v {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			b.err = ErrNonFinite
			return false
		}
	}
	if len(b.p.Verbs) >= MaxCommands {
		b.err = ErrTooLarge
		return false
	}
	return true
}

// CurrentPoint returns the point the next segment starts from.
func (b *Builder) CurrentPoint() (x, y float64) { return b.cx, b.cy }

// Reset discards everything built so far.
func (b *Builder) Reset() {
	*b = Builder{err: b.err}
}

// MoveTo starts a new figure.
func (b *Builder) MoveTo(x, y float64) {
	if !b.check(x, y) {
		return
	}
	// A lone move is dropped when another move follows it.
	if n := len(b.p.Verbs); n > 0 && b.p.Verbs[n-1] == MoveTo {
		b.p.Verbs = b.p.Verbs[:n-1]
		b.p.Pts = b.p.Pts[:len(b.p.Pts)-2]
	}
	b.p.Verbs = append(b.p.Verbs, MoveTo)
	b.p.Pts = append(b.p.Pts, x, y)
	b.cx, b.cy, b.sx, b.sy = x, y, x, y
	b.open = true
}

// begin makes sure a figure is open; after a close (or at the start) a new
// one starts at the current point.
func (b *Builder) begin() {
	if !b.open {
		b.p.Verbs = append(b.p.Verbs, MoveTo)
		b.p.Pts = append(b.p.Pts, b.cx, b.cy)
		b.sx, b.sy = b.cx, b.cy
		b.open = true
	}
}

// LineTo adds a straight segment.
func (b *Builder) LineTo(x, y float64) {
	if !b.check(x, y) {
		return
	}
	b.begin()
	b.p.Verbs = append(b.p.Verbs, LineTo)
	b.p.Pts = append(b.p.Pts, x, y)
	b.cx, b.cy = x, y
}

// QuadTo adds a quadratic Bézier.
func (b *Builder) QuadTo(cx, cy, x, y float64) {
	if !b.check(cx, cy, x, y) {
		return
	}
	b.begin()
	b.p.Verbs = append(b.p.Verbs, QuadTo)
	b.p.Pts = append(b.p.Pts, cx, cy, x, y)
	b.cx, b.cy = x, y
}

// CubicTo adds a cubic Bézier.
func (b *Builder) CubicTo(c1x, c1y, c2x, c2y, x, y float64) {
	if !b.check(c1x, c1y, c2x, c2y, x, y) {
		return
	}
	b.begin()
	b.p.Verbs = append(b.p.Verbs, CubicTo)
	b.p.Pts = append(b.p.Pts, c1x, c1y, c2x, c2y, x, y)
	b.cx, b.cy = x, y
}

// Close closes the open figure; the current point returns to its start.
func (b *Builder) Close() {
	if b.err != nil || !b.open {
		return
	}
	if len(b.p.Verbs) >= MaxCommands {
		b.err = ErrTooLarge
		return
	}
	n := len(b.p.Verbs)
	if b.p.Verbs[n-1] == MoveTo {
		// A figure of a lone move has nothing to close.
		b.p.Verbs = b.p.Verbs[:n-1]
		b.p.Pts = b.p.Pts[:len(b.p.Pts)-2]
		b.open = false
		return
	}
	b.p.Verbs = append(b.p.Verbs, Close)
	b.cx, b.cy = b.sx, b.sy
	b.open = false
}

// ArcTo adds an SVG elliptical arc (SVG 1.1 F.6) as cubics. An arc whose end
// is the current point adds nothing; a zero radius gives a straight line.
func (b *Builder) ArcTo(rx, ry, rotationDeg float64, large, sweep bool, x, y float64) {
	if !b.check(rx, ry, rotationDeg, x, y) {
		return
	}
	if x == b.cx && y == b.cy {
		return
	}
	b.begin()
	x0, y0 := b.cx, b.cy
	arcCubics(x0, y0, rx, ry, rotationDeg, large, sweep, x, y, func(c1x, c1y, c2x, c2y, ex, ey float64) {
		b.p.Verbs = append(b.p.Verbs, CubicTo)
		b.p.Pts = append(b.p.Pts, c1x, c1y, c2x, c2y, ex, ey)
	}, func(ex, ey float64) {
		b.p.Verbs = append(b.p.Verbs, LineTo)
		b.p.Pts = append(b.p.Pts, ex, ey)
	})
	b.cx, b.cy = x, y
}

// AddPath appends every figure of q.
func (b *Builder) AddPath(q Path) {
	if b.err != nil {
		return
	}
	if len(b.p.Verbs)+len(q.Verbs) > MaxCommands {
		b.err = ErrTooLarge
		return
	}
	// A pending lone move would be followed by q's own move.
	if n := len(b.p.Verbs); n > 0 && b.p.Verbs[n-1] == MoveTo {
		b.p.Verbs = b.p.Verbs[:n-1]
		b.p.Pts = b.p.Pts[:len(b.p.Pts)-2]
	}
	b.p.Verbs = append(b.p.Verbs, q.Verbs...)
	b.p.Pts = append(b.p.Pts, q.Pts...)
	b.open = false
	// The current point is where the last figure of q ended.
	b.cx, b.cy = lastPoint(q, b.cx, b.cy)
}

func lastPoint(p Path, dx, dy float64) (float64, float64) {
	n := len(p.Pts)
	if len(p.Verbs) == 0 || n < 2 {
		return dx, dy
	}
	if p.Verbs[len(p.Verbs)-1] == Close {
		// back to the start of the last figure
		pi := n
		for i := len(p.Verbs) - 1; i >= 0; i-- {
			pi -= 2 * pointsOf(p.Verbs[i])
			if p.Verbs[i] == MoveTo {
				return p.Pts[pi], p.Pts[pi+1]
			}
		}
	}
	return p.Pts[n-2], p.Pts[n-1]
}

// Path returns what has been built. A trailing lone move is left out.
func (b *Builder) Path() (Path, error) {
	p, err := b.take()
	if err != nil {
		return Path{}, err
	}
	return Path{Verbs: append([]Verb(nil), p.Verbs...), Pts: append([]float64(nil), p.Pts...)}, nil
}

// Use makes the builder build in the storage of p, emptied: with Storage it
// lets a caller that builds many paths in turn keep one set of buffers.
func (b *Builder) Use(p Path) { b.p.Verbs, b.p.Pts = p.Verbs[:0], p.Pts[:0] }

// Storage returns the buffers the builder has grown, for the next Use.
func (b *Builder) Storage() Path { return b.p }

// Take is Path without the copy, for a builder that is thrown away afterwards.
func (b *Builder) Take() (Path, error) { return b.take() }

// take is Path for a builder that is thrown away afterwards: the result
// shares the builder's storage instead of copying it.
func (b *Builder) take() (Path, error) {
	if b.err != nil {
		return Path{}, b.err
	}
	p := b.p
	if n := len(p.Verbs); n > 0 && p.Verbs[n-1] == MoveTo {
		p.Verbs = p.Verbs[: n-1 : n-1]
		p.Pts = p.Pts[: len(p.Pts)-2 : len(p.Pts)-2]
	}
	return p, nil
}

// Matrix is a row-vector affine map: x' = x*M[0] + y*M[2] + M[4],
// y' = x*M[1] + y*M[3] + M[5].
type Matrix [6]float64

// Identity is the identity map.
var Identity = Matrix{1, 0, 0, 1, 0, 0}

// Apply maps a point.
func (m Matrix) Apply(x, y float64) (float64, float64) {
	return x*m[0] + y*m[2] + m[4], x*m[1] + y*m[3] + m[5]
}

// Mul returns the map that applies m first, then n.
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

// Det returns the determinant of the linear part.
func (m Matrix) Det() float64 { return m[0]*m[3] - m[1]*m[2] }

// Finite reports whether every entry is finite.
func (m Matrix) Finite() bool {
	for _, v := range m {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// Invert returns the inverse map; ok is false for a singular or non-finite
// matrix.
func (m Matrix) Invert() (Matrix, bool) {
	d := m.Det()
	if d == 0 || math.IsNaN(d) || math.IsInf(d, 0) || !m.Finite() {
		return Matrix{}, false
	}
	i0, i1, i2, i3 := m[3]/d, -m[1]/d, -m[2]/d, m[0]/d
	r := Matrix{i0, i1, i2, i3, -(m[4]*i0 + m[5]*i2), -(m[4]*i1 + m[5]*i3)}
	return r, r.Finite()
}

// MaxScale returns the largest singular value of the linear part: how much
// the map can stretch a length.
func (m Matrix) MaxScale() float64 {
	a, b, c, d := m[0], m[1], m[2], m[3]
	s1 := a*a + b*b + c*c + d*d
	det := a*d - b*c
	disc := math.Sqrt(math.Max(0, s1*s1-4*det*det))
	return math.Sqrt((s1 + disc) / 2)
}

// Transform returns the path with every point mapped.
func (p Path) Transform(m Matrix) Path {
	q := Path{Verbs: p.Verbs, Pts: make([]float64, len(p.Pts))}
	for i := 0; i+1 < len(p.Pts); i += 2 {
		q.Pts[i], q.Pts[i+1] = m.Apply(p.Pts[i], p.Pts[i+1])
	}
	return q
}

// TransformInto is Transform into dst, reusing its storage.
func (p Path) TransformInto(dst *Path, m Matrix) {
	dst.Verbs = append(dst.Verbs[:0], p.Verbs...)
	dst.Pts = slices.Grow(dst.Pts[:0], len(p.Pts))[:len(p.Pts)]
	for i := 0; i+1 < len(p.Pts); i += 2 {
		dst.Pts[i], dst.Pts[i+1] = m.Apply(p.Pts[i], p.Pts[i+1])
	}
}

// TransformInPlace maps every point of p, which must not be shared with
// another path (the result of a stroke is not).
func (p *Path) TransformInPlace(m Matrix) {
	for i := 0; i+1 < len(p.Pts); i += 2 {
		p.Pts[i], p.Pts[i+1] = m.Apply(p.Pts[i], p.Pts[i+1])
	}
}

// Finite reports whether every coordinate is finite.
func (p Path) Finite() bool {
	for _, v := range p.Pts {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// Reverse returns the path with every figure traversed backwards; closed
// figures stay closed.
func (p Path) Reverse() Path {
	var out Path
	out.Verbs = make([]Verb, 0, len(p.Verbs))
	out.Pts = make([]float64, 0, len(p.Pts))
	pi := 0
	i := 0
	for i < len(p.Verbs) {
		// one figure: from a MoveTo up to the next
		j := i + 1
		for j < len(p.Verbs) && p.Verbs[j] != MoveTo {
			j++
		}
		fig := p.Verbs[i:j]
		start := pi
		np := 0
		for _, v := range fig {
			np += pointsOf(v)
		}
		pts := p.Pts[start : start+2*np]
		pi += 2 * np
		i = j
		closed := fig[len(fig)-1] == Close
		// vertices of the figure in order: index 0 is the move point
		type seg struct {
			v Verb
			o int // offset of this segment's points in pts
		}
		var segs []seg
		o := 2
		for _, v := range fig[1:] {
			if v == Close {
				continue
			}
			segs = append(segs, seg{v, o})
			o += 2 * pointsOf(v)
		}
		// end point of the last segment starts the reversed figure
		endPoint := func(s seg) (float64, float64) {
			k := s.o + 2*pointsOf(s.v) - 2
			return pts[k], pts[k+1]
		}
		if len(segs) == 0 {
			continue
		}
		ex, ey := endPoint(segs[len(segs)-1])
		out.Verbs = append(out.Verbs, MoveTo)
		out.Pts = append(out.Pts, ex, ey)
		for k := len(segs) - 1; k >= 0; k-- {
			s := segs[k]
			// start point of s
			var px, py float64
			if k == 0 {
				px, py = pts[0], pts[1]
			} else {
				px, py = endPoint(segs[k-1])
			}
			switch s.v {
			case LineTo:
				out.Verbs = append(out.Verbs, LineTo)
				out.Pts = append(out.Pts, px, py)
			case QuadTo:
				out.Verbs = append(out.Verbs, QuadTo)
				out.Pts = append(out.Pts, pts[s.o], pts[s.o+1], px, py)
			case CubicTo:
				out.Verbs = append(out.Verbs, CubicTo)
				out.Pts = append(out.Pts, pts[s.o+2], pts[s.o+3], pts[s.o], pts[s.o+1], px, py)
			}
		}
		if closed {
			out.Verbs = append(out.Verbs, Close)
		}
	}
	return out
}

// Bounds returns the tight bounding box of the path including curve
// extrema; ok is false for an empty path.
func (p Path) Bounds() (minX, minY, maxX, maxY float64, ok bool) {
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	add := func(x, y float64) {
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
		ok = true
	}
	var cx, cy float64
	pi := 0
	// A figure of only a move contributes nothing.
	for i, v := range p.Verbs {
		switch v {
		case MoveTo:
			cx, cy = p.Pts[pi], p.Pts[pi+1]
			pi += 2
			if i+1 < len(p.Verbs) && p.Verbs[i+1] != MoveTo {
				add(cx, cy)
			}
		case LineTo:
			cx, cy = p.Pts[pi], p.Pts[pi+1]
			add(cx, cy)
			pi += 2
		case QuadTo:
			x1, y1, x2, y2 := p.Pts[pi], p.Pts[pi+1], p.Pts[pi+2], p.Pts[pi+3]
			// extremum of each coordinate: t = (p0-p1)/(p0-2p1+p2)
			for _, t := range [2]float64{quadExtremum(cx, x1, x2), quadExtremum(cy, y1, y2)} {
				if t > 0 && t < 1 {
					mt := 1 - t
					add(mt*mt*cx+2*mt*t*x1+t*t*x2, mt*mt*cy+2*mt*t*y1+t*t*y2)
				}
			}
			add(x2, y2)
			cx, cy = x2, y2
			pi += 4
		case CubicTo:
			x1, y1, x2, y2, x3, y3 := p.Pts[pi], p.Pts[pi+1], p.Pts[pi+2], p.Pts[pi+3], p.Pts[pi+4], p.Pts[pi+5]
			var ts [4]float64
			n := cubicExtrema(cx, x1, x2, x3, ts[:0])
			n = append(n, cubicExtrema(cy, y1, y2, y3, nil)...)
			for _, t := range n {
				if t > 0 && t < 1 {
					mt := 1 - t
					a, b, c, d := mt*mt*mt, 3*mt*mt*t, 3*mt*t*t, t*t*t
					add(a*cx+b*x1+c*x2+d*x3, a*cy+b*y1+c*y2+d*y3)
				}
			}
			add(x3, y3)
			cx, cy = x3, y3
			pi += 6
		}
	}
	return
}

func quadExtremum(p0, p1, p2 float64) float64 {
	d := p0 - 2*p1 + p2
	if d == 0 {
		return -1
	}
	return (p0 - p1) / d
}

// cubicExtrema returns the parameters in (0,1) where one coordinate of a
// cubic has a zero derivative.
func cubicExtrema(p0, p1, p2, p3 float64, dst []float64) []float64 {
	// derivative / 3: a t^2 + b t + c with
	a := -p0 + 3*p1 - 3*p2 + p3
	b := 2 * (p0 - 2*p1 + p2)
	c := p1 - p0
	if math.Abs(a) < 1e-14*(math.Abs(b)+math.Abs(c)+1e-300) {
		if b != 0 {
			dst = append(dst, -c/b)
		}
		return dst
	}
	disc := b*b - 4*a*c
	if disc < 0 {
		return dst
	}
	sq := math.Sqrt(disc)
	// stable roots
	q := -0.5 * (b + math.Copysign(sq, b))
	dst = append(dst, q/a)
	if q != 0 {
		dst = append(dst, c/q)
	}
	return dst
}

// CurrentPoint returns the end of the last segment (or the start of the last
// figure after a close), and false for an empty path.
func (p Path) CurrentPoint() (x, y float64, ok bool) {
	if len(p.Verbs) == 0 {
		return 0, 0, false
	}
	x, y = lastPoint(p, 0, 0)
	return x, y, true
}

// PreimageBox returns the box, in the space m maps from, that contains
// everything m maps into the box (x0, y0, x1, y1): the bounds of the box's
// corners under the inverse. It is nil when m cannot be inverted.
func (m Matrix) PreimageBox(box [4]float64) *[4]float64 {
	inv, ok := m.Invert()
	if !ok {
		return nil
	}
	out := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, c := range [4][2]float64{{box[0], box[1]}, {box[2], box[1]}, {box[2], box[3]}, {box[0], box[3]}} {
		x, y := inv.Apply(c[0], c[1])
		out[0], out[1] = math.Min(out[0], x), math.Min(out[1], y)
		out[2], out[3] = math.Max(out[2], x), math.Max(out[3], y)
	}
	for _, v := range out {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
	}
	return &out
}
