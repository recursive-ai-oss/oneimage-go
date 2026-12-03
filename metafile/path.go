package metafile

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/oneimage"
)

// Point is a position in the units of its command: logical units for geometry,
// picture device units for clip shapes.
type Point = oneimage.Vec2

// Matrix is a row-vector affine map: (x, y) goes to
// (x*M[0] + y*M[2] + M[4], x*M[1] + y*M[3] + M[5]).
type Matrix = oneimage.Matrix3x2

// Identity is the matrix that changes nothing.
var Identity = oneimage.IdentityMatrix

// Rect is a rectangle given by its edges. It is not normalised: Right may be
// less than Left.
type Rect struct {
	// Left, Top, Right and Bottom are the edges, in the units of the command
	// the rectangle belongs to.
	Left, Top, Right, Bottom float64
}

// Width is Right - Left.
func (r Rect) Width() float64 { return r.Right - r.Left }

// Height is Bottom - Top.
func (r Rect) Height() float64 { return r.Bottom - r.Top }

// Normalized returns the rectangle with Left <= Right and Top <= Bottom.
func (r Rect) Normalized() Rect {
	if r.Left > r.Right {
		r.Left, r.Right = r.Right, r.Left
	}
	if r.Top > r.Bottom {
		r.Top, r.Bottom = r.Bottom, r.Top
	}
	return r
}

// Verb is one step of a [Outline].
type Verb uint8

// The path verbs. A cubic takes three points; a close takes none.
const (
	MoveTo Verb = iota
	LineTo
	CubicTo
	Close
)

// Letter is the verb's SVG path letter: M, L, C or Z.
func (v Verb) Letter() byte { return "MLCZ"[v&3] }

// Outline is an immutable outline of straight lines and cubic Béziers. The zero
// value is the empty path. Build one with a [OutlineBuilder].
type Outline struct {
	verbs []Verb
	pts   []Point
}

// Verbs returns the verbs in drawing order. The slice must not be modified.
func (p Outline) Verbs() []Verb { return p.verbs }

// Points returns the points the verbs consume, in order. The slice must not
// be modified.
func (p Outline) Points() []Point { return p.pts }

// IsEmpty reports whether the path has no verbs.
func (p Outline) IsEmpty() bool { return len(p.verbs) == 0 }

// Bounds returns the extent of all points, control points included. An empty
// path has the zero rectangle.
func (p Outline) Bounds() Rect {
	if len(p.pts) == 0 {
		return Rect{}
	}
	r := Rect{p.pts[0].X, p.pts[0].Y, p.pts[0].X, p.pts[0].Y}
	for _, q := range p.pts[1:] {
		r.Left, r.Right = math.Min(r.Left, q.X), math.Max(r.Right, q.X)
		r.Top, r.Bottom = math.Min(r.Top, q.Y), math.Max(r.Bottom, q.Y)
	}
	return r
}

// boundsUnder is p.Transform(m).Bounds() without building the mapped path.
func (p Outline) boundsUnder(m Matrix) Rect {
	if len(p.pts) == 0 {
		return Rect{}
	}
	q := m.Apply(p.pts[0])
	r := Rect{q.X, q.Y, q.X, q.Y}
	for _, pt := range p.pts[1:] {
		q = m.Apply(pt)
		r.Left, r.Right = math.Min(r.Left, q.X), math.Max(r.Right, q.X)
		r.Top, r.Bottom = math.Min(r.Top, q.Y), math.Max(r.Bottom, q.Y)
	}
	return r
}

// Transform returns the path with every point mapped through m.
func (p Outline) Transform(m Matrix) Outline {
	q := Outline{verbs: p.verbs, pts: make([]Point, len(p.pts))}
	for i, pt := range p.pts {
		q.pts[i] = m.Apply(pt)
	}
	return q
}

// SVG returns the path as SVG 1.1 path data (section 8.3), absolute commands
// only, with numbers in the shortest form that reads back exactly.
func (p Outline) SVG() string {
	var sb strings.Builder
	i := 0
	num := func(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }
	for _, v := range p.verbs {
		if sb.Len() > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteByte(v.Letter())
		n := 0
		switch v {
		case MoveTo, LineTo:
			n = 1
		case CubicTo:
			n = 3
		}
		for k := 0; k < n && i < len(p.pts); k++ {
			if k > 0 {
				sb.WriteByte(' ')
			} else {
				sb.WriteByte(' ')
			}
			sb.WriteString(num(p.pts[i].X) + " " + num(p.pts[i].Y))
			i++
		}
	}
	return sb.String()
}

// Path converts the path to the drawing engine's path type. Non-finite
// points make the conversion fail.
func (p Outline) Path() (oneimage.Path, error) {
	var b oneimage.PathBuilder
	i := 0
	for _, v := range p.verbs {
		switch v {
		case MoveTo:
			b.MoveTo(p.pts[i].X, p.pts[i].Y)
			i++
		case LineTo:
			b.LineTo(p.pts[i].X, p.pts[i].Y)
			i++
		case CubicTo:
			b.CubicTo(p.pts[i].X, p.pts[i].Y, p.pts[i+1].X, p.pts[i+1].Y, p.pts[i+2].X, p.pts[i+2].Y)
			i += 3
		case Close:
			b.Close()
		}
	}
	return b.Path()
}

// OutlineBuilder builds a [Outline] one verb at a time, with a bound on the number
// of points. The zero value is not usable; start with [NewOutlineBuilder]. A
// builder that hits its bound keeps the error and ignores later calls;
// [OutlineBuilder.Err] and [OutlineBuilder.Build] report it.
type OutlineBuilder struct {
	max     int
	verbs   []Verb
	pts     []Point
	cur     Point
	start   Point
	has     bool
	err     error
	openFig bool
}

// OutlineBuilderOption configures [NewOutlineBuilder].
type OutlineBuilderOption func(*OutlineBuilder)

// WithMaxPoints bounds the points the builder holds. A value below 1 keeps
// the default, [DefaultLimits]().MaxPathPoints.
func WithMaxPoints(n int) OutlineBuilderOption {
	return func(b *OutlineBuilder) {
		if n >= 1 {
			b.max = n
		}
	}
}

// newOutlineBuilder returns a builder that holds at most max points.
func newOutlineBuilder(max int) *OutlineBuilder {
	if max < 1 {
		max = DefaultLimits().MaxPathPoints
	}
	b := &OutlineBuilder{max: max}
	if max <= 64 {
		// A small bound is the size of the figure it is for (a line, a
		// rectangle, an ellipse): one allocation each instead of growing.
		b.verbs, b.pts = make([]Verb, 0, max), make([]Point, 0, max)
	}
	return b
}

// NewOutlineBuilder returns an empty builder. It holds at most
// [DefaultLimits]().MaxPathPoints points unless [WithMaxPoints] says otherwise.
func NewOutlineBuilder(opts ...OutlineBuilderOption) *OutlineBuilder {
	b := &OutlineBuilder{max: DefaultLimits().MaxPathPoints}
	for _, o := range opts {
		if o != nil {
			o(b)
		}
	}
	return b
}

func (b *OutlineBuilder) room(n int) bool {
	if b.err != nil {
		return false
	}
	if len(b.pts)+n > b.max {
		b.err = &oneimage.LimitError{Format: "metafile", Limit: "path points", Value: int64(len(b.pts) + n), Max: int64(b.max)}
		return false
	}
	return true
}

// MoveTo starts a new figure at p.
func (b *OutlineBuilder) MoveTo(p Point) *OutlineBuilder {
	if !b.room(1) {
		return b
	}
	b.verbs = append(b.verbs, MoveTo)
	b.pts = append(b.pts, p)
	b.cur, b.start, b.has, b.openFig = p, p, true, true
	return b
}

// LineTo draws a line to p. Without a current point it starts a figure at p.
func (b *OutlineBuilder) LineTo(p Point) *OutlineBuilder {
	if !b.has || !b.openFig {
		if !b.has {
			return b.MoveTo(p)
		}
		// After a close the next figure starts at the closed figure's start.
		if !b.room(2) {
			return b
		}
		b.verbs = append(b.verbs, MoveTo, LineTo)
		b.pts = append(b.pts, b.start, p)
		b.cur, b.openFig = p, true
		return b
	}
	if !b.room(1) {
		return b
	}
	b.verbs = append(b.verbs, LineTo)
	b.pts = append(b.pts, p)
	b.cur = p
	return b
}

// CubicTo draws a cubic Bézier to end. Without a current point the figure
// starts at the first control point.
func (b *OutlineBuilder) CubicTo(c1, c2, end Point) *OutlineBuilder {
	if !b.has {
		if !b.room(4) {
			return b
		}
		b.verbs = append(b.verbs, MoveTo)
		b.pts = append(b.pts, c1)
		b.start, b.has, b.openFig = c1, true, true
	} else if !b.openFig {
		if !b.room(4) {
			return b
		}
		b.verbs = append(b.verbs, MoveTo)
		b.pts = append(b.pts, b.start)
		b.openFig = true
	} else if !b.room(3) {
		return b
	}
	b.verbs = append(b.verbs, CubicTo)
	b.pts = append(b.pts, c1, c2, end)
	b.cur = end
	return b
}

// Close closes the current figure; the current point returns to its start.
func (b *OutlineBuilder) Close() *OutlineBuilder {
	if b.err != nil || !b.has || !b.openFig {
		return b
	}
	b.verbs = append(b.verbs, Close)
	b.cur, b.openFig = b.start, false
	return b
}

// Rect adds a closed rectangle of four points, starting at its top left.
func (b *OutlineBuilder) Rect(left, top, right, bottom float64) *OutlineBuilder {
	if !b.room(4) {
		return b
	}
	b.MoveTo(Point{X: left, Y: top}).LineTo(Point{X: right, Y: top}).LineTo(Point{X: right, Y: bottom}).LineTo(Point{X: left, Y: bottom})
	return b.Close()
}

// AddPath appends the figures of p.
func (b *OutlineBuilder) AddPath(p Outline) *OutlineBuilder {
	if !b.room(len(p.pts)) {
		return b
	}
	b.verbs = append(b.verbs, p.verbs...)
	b.pts = append(b.pts, p.pts...)
	if len(p.pts) > 0 {
		b.has = true
		i := 0
		for _, v := range p.verbs {
			switch v {
			case MoveTo:
				b.start, b.cur, b.openFig = p.pts[i], p.pts[i], true
				i++
			case LineTo:
				b.cur = p.pts[i]
				i++
			case CubicTo:
				b.cur = p.pts[i+2]
				i += 3
			case Close:
				b.cur, b.openFig = b.start, false
			}
		}
	}
	return b
}

// buildOnce is Build for a builder that is dropped afterwards: the path takes
// the builder's own slices instead of copies.
func (b *OutlineBuilder) buildOnce() (Outline, error) {
	if b.err != nil {
		return Outline{}, b.err
	}
	return Outline{verbs: b.verbs[:len(b.verbs):len(b.verbs)], pts: b.pts[:len(b.pts):len(b.pts)]}, nil
}

// Reset empties the builder and clears its error.
func (b *OutlineBuilder) Reset() {
	b.verbs, b.pts = b.verbs[:0], b.pts[:0]
	b.cur, b.start, b.has, b.openFig, b.err = Point{}, Point{}, false, false, nil
}

// Len is the number of points added so far.
func (b *OutlineBuilder) Len() int { return len(b.pts) }

// IsEmpty reports whether nothing has been added.
func (b *OutlineBuilder) IsEmpty() bool { return len(b.verbs) == 0 }

// HasCurrentPoint reports whether a figure has been started.
func (b *OutlineBuilder) HasCurrentPoint() bool { return b.has }

// CurrentPoint is where the next line starts; the zero point when there is none.
func (b *OutlineBuilder) CurrentPoint() Point { return b.cur }

// FigureStart is where the current figure began; the zero point when there is none.
func (b *OutlineBuilder) FigureStart() Point { return b.start }

// Err returns the limit error the builder hit, if any.
func (b *OutlineBuilder) Err() error { return b.err }

// Build returns the path so far. Later calls on the builder do not change it.
// It returns the builder's error when a limit was hit.
func (b *OutlineBuilder) Build() (Outline, error) {
	if b.err != nil {
		return Outline{}, b.err
	}
	return Outline{verbs: append([]Verb(nil), b.verbs...), pts: append([]Point(nil), b.pts...)}, nil
}
