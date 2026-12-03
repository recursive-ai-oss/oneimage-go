package oneimage

import (
	"errors"
	"fmt"
	"math"

	"recursiveai.org/go/oneimage/internal/boolean"
	"recursiveai.org/go/oneimage/internal/geom"
)

// FillRule decides which points a path with overlapping or nested figures
// encloses.
type FillRule uint8

// Fill rules.
const (
	// FillNonZero encloses points whose winding number is not zero (the
	// default everywhere).
	FillNonZero FillRule = iota
	// FillEvenOdd encloses points a ray from outside crosses an odd number of
	// times.
	FillEvenOdd
)

// Path is a list of figures made of straight lines and Bézier curves, in
// pixel coordinates (x to the right, y down). A Path is immutable: every
// method returns a new one. The zero Path is empty. Arcs (SVG elliptical arcs
// included) are stored as cubics of at most 90 degrees.
//
// Build paths with [PathBuilder], the shape functions ([RectPath],
// [EllipsePath], ...) and [ParsePath].
type Path struct{ g geom.Path }

// Path limits.
const (
	// MaxFlattenedPoints bounds the points of one flattening; drawing a path
	// that needs more fails with a [LimitError].
	MaxFlattenedPoints = geom.MaxFlattenedPoints
	// MaxPathCommands bounds the commands of one path.
	MaxPathCommands = geom.MaxCommands
	// MaxStrokeWidth bounds a pen's width.
	MaxStrokeWidth = geom.MaxStrokeWidth
	// MaxDashEntries bounds the entries of a dash pattern.
	MaxDashEntries = geom.MaxDashEntries
	// DefaultFlatnessTolerance is the distance in pixels a flattened curve may
	// stray from the true curve.
	DefaultFlatnessTolerance = geom.DefaultTolerance
)

// mapGeomErr turns the geometry packages' errors into the library's
// categories.
func mapGeomErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, geom.ErrTooLarge):
		return &LimitError{Limit: "path size", Max: MaxFlattenedPoints}
	case errors.Is(err, boolean.ErrLimit):
		return &LimitError{Limit: "boolean operation size", Max: boolean.MaxSegments}
	case errors.Is(err, geom.ErrSVGSyntax):
		return &FormatError{Format: "svg path", Msg: "malformed path data"}
	case errors.Is(err, geom.ErrNonFinite):
		return fmt.Errorf("%w: a path coordinate is NaN or infinite", ErrOperation)
	}
	return fmt.Errorf("%w: %v", ErrOperation, err)
}

// PathBuilder assembles a [Path]. The zero value is ready to use. Errors
// (NaN or infinite coordinates, too many commands) are remembered and
// reported by Path.
//
// A segment added when no figure is open starts a new figure at the current
// point, which after Close is the start of the figure just closed. A MoveTo
// that is followed by another MoveTo (or by nothing) leaves no trace.
type PathBuilder struct{ b geom.Builder }

// MoveTo starts a new figure at (x, y).
func (b *PathBuilder) MoveTo(x, y float64) *PathBuilder { b.b.MoveTo(x, y); return b }

// LineTo adds a straight segment to (x, y).
func (b *PathBuilder) LineTo(x, y float64) *PathBuilder { b.b.LineTo(x, y); return b }

// QuadTo adds a quadratic Bézier with control point (cx, cy) ending at (x, y).
func (b *PathBuilder) QuadTo(cx, cy, x, y float64) *PathBuilder { b.b.QuadTo(cx, cy, x, y); return b }

// CubicTo adds a cubic Bézier with control points (c1x, c1y) and (c2x, c2y)
// ending at (x, y).
func (b *PathBuilder) CubicTo(c1x, c1y, c2x, c2y, x, y float64) *PathBuilder {
	b.b.CubicTo(c1x, c1y, c2x, c2y, x, y)
	return b
}

// ArcTo adds an SVG elliptical arc (SVG 1.1 appendix F.6) to (x, y): radii
// rx and ry, an x-axis rotation in degrees, and the large-arc and sweep
// flags. Radii too small to reach are scaled up; a zero radius gives a
// straight line; an arc that ends where it starts adds nothing.
func (b *PathBuilder) ArcTo(rx, ry, rotationDegrees float64, large, sweep bool, x, y float64) *PathBuilder {
	b.b.ArcTo(rx, ry, rotationDegrees, large, sweep, x, y)
	return b
}

// Close closes the open figure with a straight segment to its start.
func (b *PathBuilder) Close() *PathBuilder { b.b.Close(); return b }

// AddPath appends every figure of p.
func (b *PathBuilder) AddPath(p Path) *PathBuilder { b.b.AddPath(p.g); return b }

// Reset discards the figures built so far (not a remembered error).
func (b *PathBuilder) Reset() *PathBuilder { b.b.Reset(); return b }

// CurrentPoint returns where the next segment would start.
func (b *PathBuilder) CurrentPoint() Vec2 {
	x, y := b.b.CurrentPoint()
	return Vec2{x, y}
}

// Path returns the path built so far, or the first error.
func (b *PathBuilder) Path() (Path, error) {
	g, err := b.b.Path()
	return Path{g}, mapGeomErr(err)
}

// ParsePath reads SVG path data (SVG 1.1 section 8: M L H V C S Q T A Z in
// both cases). Parsing is strict: the data must start with a move, and the
// first malformed command fails the whole parse with a [FormatError] (SVG's
// "render up to the error" is not done). Data is bounded to 64 MiB and 2^25
// commands. Empty data is an empty path.
func ParsePath(svg string) (Path, error) {
	g, err := geom.ParseSVG(svg)
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	return Path{g}, nil
}

// SVG writes the path as SVG path data (M, L, Q, C and Z only: arcs are
// stored as cubics).
func (p Path) SVG() string { return p.g.SVG() }

// IsEmpty reports whether the path has no figure that draws anything.
func (p Path) IsEmpty() bool { return p.g.Empty() }

// FigureCount returns the number of figures that hold at least one segment.
func (p Path) FigureCount() int { return p.g.FigureCount() }

// CurrentPoint returns the end of the last segment (the start of the last
// figure when it is closed) and false for an empty path.
func (p Path) CurrentPoint() (Vec2, bool) {
	x, y, ok := p.g.CurrentPoint()
	return Vec2{x, y}, ok
}

// PathBounds is an axis-aligned box.
type PathBounds struct {
	// Min is the corner with the smallest coordinates.
	Min Vec2
	// Max is the corner with the largest coordinates.
	Max Vec2
}

// Width returns the extent in x.
func (b PathBounds) Width() float64 { return b.Max.X - b.Min.X }

// Height returns the extent in y.
func (b PathBounds) Height() float64 { return b.Max.Y - b.Min.Y }

// Bounds returns the tight bounding box of the path, curve extrema included,
// and false for an empty path.
func (p Path) Bounds() (PathBounds, bool) {
	x0, y0, x1, y1, ok := p.g.Bounds()
	return PathBounds{Vec2{x0, y0}, Vec2{x1, y1}}, ok
}

// Length returns the length of the path flattened to tolerance (in pixels,
// positive), closing segments included.
func (p Path) Length(tolerance float64) (float64, error) {
	if err := checkTolerance(tolerance); err != nil {
		return 0, err
	}
	l, err := p.g.Length(tolerance)
	return l, mapGeomErr(err)
}

// Polyline is one flattened figure.
type Polyline struct {
	// Points are the vertices in order.
	Points []Vec2
	// Closed says the last vertex joins back to the first.
	Closed bool
}

// Flatten turns curves into straight segments that stay within tolerance
// pixels of the true curve; the tolerance must be positive ([DefaultFlatnessTolerance]
// is the usual one). A result over [MaxFlattenedPoints] points fails with a
// [LimitError].
func (p Path) Flatten(tolerance float64) ([]Polyline, error) {
	if err := checkTolerance(tolerance); err != nil {
		return nil, err
	}
	fl, err := p.g.Flatten(tolerance, nil)
	if err != nil {
		return nil, mapGeomErr(err)
	}
	return polylinesOf(&fl), nil
}

func checkTolerance(t float64) error {
	if !(t > 0) || math.IsInf(t, 0) {
		return fmt.Errorf("%w: flattening tolerance must be positive", ErrOperation)
	}
	return nil
}

func polylinesOf(fl *geom.Flat) []Polyline {
	out := make([]Polyline, 0, len(fl.Figs))
	for _, f := range fl.Figs {
		pts := fl.Points(f)
		pl := Polyline{Closed: f.Closed, Points: make([]Vec2, len(pts)/2)}
		for i := range pl.Points {
			pl.Points[i] = Vec2{pts[2*i], pts[2*i+1]}
		}
		out = append(out, pl)
	}
	return out
}

// Transform returns the path with every point mapped by m. A map that leaves
// the finite range makes drawing the path fail.
func (p Path) Transform(m Matrix3x2) Path { return Path{p.g.Transform(geom.Matrix(m))} }

// Translate moves the path by (dx, dy).
func (p Path) Translate(dx, dy float64) Path { return p.Transform(TranslationMatrix(dx, dy)) }

// Scale scales the path about the origin.
func (p Path) Scale(sx, sy float64) Path { return p.Transform(ScaleMatrix(sx, sy)) }

// Rotate turns the path clockwise on screen by degrees about (cx, cy).
func (p Path) Rotate(degrees, cx, cy float64) Path {
	return p.Transform(RotationMatrix(degrees).Around(cx, cy))
}

// Reverse returns the path with every figure traversed backwards: the same
// shape with the opposite winding.
func (p Path) Reverse() Path { return Path{p.g.Reverse()} }

// RectPath is the rectangle with corner (x, y) and size w by h, clockwise on
// screen from the top-left corner. A negative size is normalised.
func RectPath(x, y, w, h float64) (Path, error) {
	g, err := geom.Rectangle(x, y, w, h)
	return Path{g}, mapGeomErr(err)
}

// EllipsePath is the ellipse with centre (cx, cy) and radii rx and ry, from
// the right-most point clockwise on screen.
func EllipsePath(cx, cy, rx, ry float64) (Path, error) {
	g, err := geom.Ellipse(cx, cy, rx, ry)
	return Path{g}, mapGeomErr(err)
}

// CirclePath is the circle with centre (cx, cy) and radius r.
func CirclePath(cx, cy, r float64) (Path, error) { return EllipsePath(cx, cy, r, r) }

// RoundedRectPath is a rectangle whose corners are quarter circles of radius
// r, limited to half the shorter side.
func RoundedRectPath(x, y, w, h, r float64) (Path, error) {
	g, err := geom.RoundedRectangle(x, y, w, h, r)
	return Path{g}, mapGeomErr(err)
}

// PolygonPath joins the points with straight segments and closes the figure.
// Fewer than two points give an empty path.
func PolygonPath(points []Vec2) (Path, error) {
	g, err := geom.Polygon(vecPairs(points))
	return Path{g}, mapGeomErr(err)
}

// PolylinePath joins the points with straight segments and leaves the figure
// open. Fewer than two points give an empty path.
func PolylinePath(points []Vec2) (Path, error) {
	g, err := geom.Polyline(vecPairs(points))
	return Path{g}, mapGeomErr(err)
}

func vecPairs(v []Vec2) [][2]float64 {
	out := make([][2]float64, len(v))
	for i, p := range v {
		out[i] = [2]float64{p.X, p.Y}
	}
	return out
}

// RegularPolygonPath has sides vertices on a circle of radius r around
// (cx, cy). The first vertex is straight up, turned clockwise by
// rotationDegrees; the vertices run clockwise on screen. Fewer than three
// sides are refused.
func RegularPolygonPath(cx, cy float64, sides int, r, rotationDegrees float64) (Path, error) {
	g, err := geom.RegularPolygon(cx, cy, sides, r, rotationDegrees)
	return Path{g}, mapGeomErr(err)
}

// StarPath has prongs tips on the outer radius with inner vertices between
// them; the first tip is straight up, turned clockwise by rotationDegrees.
// Fewer than two prongs are refused.
func StarPath(cx, cy float64, prongs int, innerRadius, outerRadius, rotationDegrees float64) (Path, error) {
	g, err := geom.Star(cx, cy, prongs, innerRadius, outerRadius, rotationDegrees)
	return Path{g}, mapGeomErr(err)
}

// CombinePaths concatenates the figures of the paths.
func CombinePaths(paths ...Path) (Path, error) {
	gs := make([]geom.Path, len(paths))
	for i, p := range paths {
		gs[i] = p.g
	}
	g, err := geom.Combine(gs...)
	return Path{g}, mapGeomErr(err)
}
