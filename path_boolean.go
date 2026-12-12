package oneimage

import (
	"fmt"
	"math"

	"recursiveai.org/go/oneimage/internal/boolean"
	"recursiveai.org/go/oneimage/internal/geom"
)

// BooleanOp is a set operation on the regions two paths enclose.
type BooleanOp uint8

// Boolean operations.
const (
	// BoolUnion keeps what either path encloses.
	BoolUnion BooleanOp = iota
	// BoolIntersection keeps what both enclose.
	BoolIntersection
	// BoolDifference keeps what the subject encloses and the clip does not.
	BoolDifference
	// BoolXor keeps what exactly one encloses.
	BoolXor
)

// PathOption adjusts a path operation.
type PathOption func(*pathOpts)

type pathOpts struct {
	rule, clipRule FillRule
	tol            float64
	miter          float64
	err            error
}

// WithRule sets the fill rule that reads the subject path (default
// [FillNonZero]). For [UnionAll], [Path.Resolve] and [Path.Offset] it reads
// every path.
func WithRule(r FillRule) PathOption { return func(o *pathOpts) { o.rule = r } }

// WithClipRule sets the fill rule that reads the second path of a boolean
// operation (default [FillNonZero]).
func WithClipRule(r FillRule) PathOption { return func(o *pathOpts) { o.clipRule = r } }

// WithTolerance sets the flattening tolerance in pixels used to turn curves
// into segments first (default [DefaultFlatnessTolerance]); it must be
// positive.
func WithTolerance(t float64) PathOption {
	return func(o *pathOpts) {
		if !(t > 0) || math.IsInf(t, 0) {
			o.err = fmt.Errorf("%w: tolerance must be positive", ErrOperation)
		}
		o.tol = t
	}
}

// WithMiterLimit sets the miter limit of [Path.Offset] (default 4; at least 1).
func WithMiterLimit(l float64) PathOption { return func(o *pathOpts) { o.miter = l } }

func newPathOpts(opts []PathOption) (pathOpts, error) {
	o := pathOpts{tol: DefaultFlatnessTolerance, miter: 4}
	for _, f := range opts {
		if f != nil {
			f(&o)
		}
	}
	return o, o.err
}

func booleanRule(r FillRule) boolean.Rule {
	if r == FillEvenOdd {
		return boolean.EvenOdd
	}
	return boolean.NonZero
}

// pathOfFlat turns closed polygons into a Path.
func pathOfFlat(fl *geom.Flat) Path {
	var b geom.Builder
	for _, f := range fl.Figs {
		pts := fl.Points(f)
		for i := 0; i+1 < len(pts); i += 2 {
			if i == 0 {
				b.MoveTo(pts[0], pts[1])
			} else {
				b.LineTo(pts[i], pts[i+1])
			}
		}
		b.Close()
	}
	g, _ := b.Path()
	return Path{g}
}

// Boolean combines the regions the two paths enclose, each read under its own
// rule ([WithRule] for p, [WithClipRule] for other), so self-intersecting
// paths, shapes with holes and paths that overlap themselves work as they do
// when filled.
//
// The result is a path of straight-edged closed polygons: curves are
// flattened first (see [WithTolerance]). Outer contours and holes run in
// opposite directions, nothing overlaps and no two edges cross, so the result
// fills the same under either rule. Collinear vertices are removed, edges two
// shapes share on opposite sides vanish, and shapes that only touch at a
// point stay separate. An empty region gives an empty path.
//
// The work is exact: every coordinate is rounded to a grid of 1/256 pixel,
// intersection points are rounded to it too, and every decision is made in
// integer arithmetic, so collinear and coincident edges, shared vertices and
// slivers need no tolerances. Coordinates beyond +-33,554,432, more than 2^22
// flattened segments or an arrangement of more than 2^23 pieces fail with a
// [LimitError].
func (p Path) Boolean(op BooleanOp, other Path, opts ...PathOption) (Path, error) {
	o, err := newPathOpts(opts)
	if err != nil {
		return Path{}, err
	}
	if op > BoolXor {
		return Path{}, fmt.Errorf("%w: unknown boolean operation %d", ErrOperation, op)
	}
	a, err := p.g.Flatten(o.tol, nil)
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	b, err := other.g.Flatten(o.tol, nil)
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	res, err := boolean.Do(boolean.Op(op), &a, booleanRule(o.rule), &b, booleanRule(o.clipRule))
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	return pathOfFlat(&res), nil
}

// Union is Boolean with [BoolUnion].
func (p Path) Union(other Path, opts ...PathOption) (Path, error) {
	return p.Boolean(BoolUnion, other, opts...)
}

// Intersect is Boolean with [BoolIntersection].
func (p Path) Intersect(other Path, opts ...PathOption) (Path, error) {
	return p.Boolean(BoolIntersection, other, opts...)
}

// Subtract is Boolean with [BoolDifference]: p minus other.
func (p Path) Subtract(other Path, opts ...PathOption) (Path, error) {
	return p.Boolean(BoolDifference, other, opts...)
}

// Xor is Boolean with [BoolXor].
func (p Path) Xor(other Path, opts ...PathOption) (Path, error) {
	return p.Boolean(BoolXor, other, opts...)
}

// Resolve rewrites the region p encloses under rule as non-overlapping
// polygons (the result of [Path.Boolean] with an empty second path).
func (p Path) Resolve(rule FillRule, opts ...PathOption) (Path, error) {
	o, err := newPathOpts(opts)
	if err != nil {
		return Path{}, err
	}
	a, err := p.g.Flatten(o.tol, nil)
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	res, err := boolean.Resolve(&a, booleanRule(rule))
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	return pathOfFlat(&res), nil
}

// UnionAll merges any number of paths in one pass, each read under the rule
// of [WithRule]. Each path is resolved on its own first, so a path wound the
// other way, or with holes, does not cancel its neighbours.
func UnionAll(paths []Path, opts ...PathOption) (Path, error) {
	o, err := newPathOpts(opts)
	if err != nil {
		return Path{}, err
	}
	flats := make([]*geom.Flat, len(paths))
	rules := make([]boolean.Rule, len(paths))
	for i, p := range paths {
		fl, err := p.g.Flatten(o.tol, nil)
		if err != nil {
			return Path{}, mapGeomErr(err)
		}
		flats[i] = &fl
		rules[i] = booleanRule(o.rule)
	}
	res, err := boolean.UnionAll(flats, rules)
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	return pathOfFlat(&res), nil
}

// Offset grows (distance above 0) or shrinks (below 0) the region p encloses
// under [WithRule]: the region united with, or minus, the band of points
// within |distance| of its boundary. The band is the boundary stroked with
// the join (and, for [JoinMiter], the limit of [WithMiterLimit]), so corners
// of the result follow the join where the boundary turns away from the
// offset and stay sharp elsewhere. Shrinking removes parts thinner than twice
// the distance. The result is a path of non-overlapping polygons as for
// [Path.Boolean]; a distance of 0 resolves the path.
func (p Path) Offset(distance float64, join StrokeJoin, opts ...PathOption) (Path, error) {
	o, err := newPathOpts(opts)
	if err != nil {
		return Path{}, err
	}
	if !finite(distance) || math.Abs(distance) > MaxStrokeWidth/2 {
		return Path{}, fmt.Errorf("%w: offset distance %v is outside +-%d", ErrOperation, distance, MaxStrokeWidth/2)
	}
	a, err := p.g.Flatten(o.tol, nil)
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	region, err := boolean.Resolve(&a, booleanRule(o.rule))
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	if distance == 0 || len(region.Figs) == 0 {
		return pathOfFlat(&region), nil
	}
	st := geom.Style{Width: 2 * math.Abs(distance), Join: geom.Join(join), MiterLimit: o.miter}
	if err := st.Validate(); err != nil || join > JoinSquare {
		return Path{}, fmt.Errorf("%w: miter limit must be at least 1", ErrOperation)
	}
	// Each figure is stroked and resolved alone, so the rings of nested
	// contours (which wind in opposite directions) never cancel one another.
	var bands []*geom.Flat
	for _, f := range region.Figs {
		one := geom.Flat{Pts: region.Pts[2*f.Start : 2*f.End], Figs: []geom.Fig{{Start: 0, End: f.End - f.Start, Closed: true}}}
		outline, err := geom.Stroke(&one, st)
		if err != nil {
			return Path{}, mapGeomErr(err)
		}
		ofl, err := outline.Flatten(o.tol, nil)
		if err != nil {
			return Path{}, mapGeomErr(err)
		}
		bands = append(bands, &ofl)
	}
	band, err := boolean.UnionAll(bands, nil)
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	op := boolean.Union
	if distance < 0 {
		op = boolean.Subtract
	}
	res, err := boolean.Do(op, &region, boolean.NonZero, &band, boolean.NonZero)
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	return pathOfFlat(&res), nil
}
