package oneimage

import (
	"image/color"
	"math"
	"slices"
)

// gradStops is a sorted colour ramp with its interpolation prepared for both
// the encoded and the linear-light working space.
type gradStops struct {
	pos      []float64
	enc, lin [][4]float64 // premultiplied unless straight blending was asked for
	straight bool
	rep      Repetition
}

func newGradStops(stops []Stop, o *brushOpts) (*gradStops, error) {
	if len(stops) == 0 || len(stops) > 1<<16 {
		return nil, brushErr("a gradient needs between 1 and 65536 stops")
	}
	st := append([]Stop(nil), stops...)
	for _, s := range st {
		if !finite(s.Position) {
			return nil, brushErr("a gradient stop position is not finite")
		}
	}
	slices.SortStableFunc(st, func(a, b Stop) int {
		switch {
		case a.Position < b.Position:
			return -1
		case a.Position > b.Position:
			return 1
		}
		return 0
	})
	g := &gradStops{straight: o.straight, rep: o.repetition}
	for _, s := range st {
		c := nrgbaF(s.Color)
		var e, l [4]float64
		for i := 0; i < 3; i++ {
			e[i] = float64(c[i])
			l[i] = drawS2LExact(float64(c[i]))
		}
		e[3], l[3] = float64(c[3]), float64(c[3])
		if !g.straight {
			for i := 0; i < 3; i++ {
				e[i] *= e[3]
				l[i] *= l[3]
			}
		}
		g.pos = append(g.pos, s.Position)
		g.enc = append(g.enc, e)
		g.lin = append(g.lin, l)
	}
	return g, nil
}

// eval writes the colour at position t as straight RGBA in the chosen space.
func (g *gradStops) eval(t float64, linear bool, out []float32) {
	if math.IsNaN(t) {
		out[0], out[1], out[2], out[3] = 0, 0, 0, 0
		return
	}
	switch g.rep {
	case GradientRepeat:
		if !math.IsInf(t, 0) {
			t -= math.Floor(t)
		}
	case GradientReflect:
		if !math.IsInf(t, 0) {
			t = 1 - math.Abs(math.Mod(t-2*math.Floor(t/2), 2)-1)
		}
	case GradientDontFill:
		if t < 0 || t > 1 {
			out[0], out[1], out[2], out[3] = 0, 0, 0, 0
			return
		}
	}
	cols := g.enc
	if linear {
		cols = g.lin
	}
	n := len(g.pos)
	var c [4]float64
	switch {
	case t <= g.pos[0]:
		c = cols[0]
	case t >= g.pos[n-1]:
		c = cols[n-1]
	default:
		k := 0
		for k+1 < n && g.pos[k+1] < t {
			k++
		}
		// k is the last index with pos[k] < t, so pos[k] < t <= pos[k+1]
		span := g.pos[k+1] - g.pos[k]
		f := (t - g.pos[k]) / span
		for i := 0; i < 4; i++ {
			c[i] = cols[k][i] + (cols[k+1][i]-cols[k][i])*f
		}
	}
	if !g.straight {
		if c[3] > 0 {
			c[0], c[1], c[2] = c[0]/c[3], c[1]/c[3], c[2]/c[3]
		} else {
			c[0], c[1], c[2] = 0, 0, 0
		}
	}
	out[0], out[1], out[2], out[3] = float32(c[0]), float32(c[1]), float32(c[2]), float32(c[3])
}

// gradBrush is every gradient: a position function over brush space plus a
// ramp.
type gradBrush struct {
	stops *gradStops
	inv   Matrix3x2
	pos   func(x, y float64) float64
}

func (b *gradBrush) FillRow(x, y int, rgba []float32) { b.paintRow(x, y, nil, rgba, false) }

func (b *gradBrush) paintRow(x, y int, _ []float32, out []float32, linear bool) {
	n := len(out) / 4
	fy := float64(y) + 0.5
	for i := 0; i < n; i++ {
		fx := float64(x+i) + 0.5
		u := fx*b.inv[0] + fy*b.inv[2] + b.inv[4]
		v := fx*b.inv[1] + fy*b.inv[3] + b.inv[5]
		b.stops.eval(b.pos(u, v), linear, out[4*i:4*i+4])
	}
}

// LinearGradientBrush paints the position of the projection of each pixel
// centre on the line from start to end, mapped through the stops. Stops are
// sorted by position (stably, so two stops at one position make a hard
// edge); before the first stop the first colour holds and after the last the
// last, unless [WithRepetition] says otherwise. Colours blend in the image's
// encoded values, premultiplied by alpha (see [WithStraightBlend]), or in
// linear light in a linear fill. start and end are in brush space (see
// [WithBrushTransform]) and must differ.
func LinearGradientBrush(start, end Vec2, stops []Stop, opts ...BrushOption) (Brush, error) {
	o := newBrushOpts(opts)
	inv, err := o.inverse()
	if err != nil {
		return nil, err
	}
	dx, dy := end.X-start.X, end.Y-start.Y
	if !finite(start.X, start.Y, end.X, end.Y) || dx*dx+dy*dy == 0 || math.IsInf(dx*dx+dy*dy, 0) {
		return nil, brushErr("a linear gradient needs two different finite points")
	}
	gs, err := newGradStops(stops, &o)
	if err != nil {
		return nil, err
	}
	l2 := dx*dx + dy*dy
	return &gradBrush{stops: gs, inv: inv, pos: func(x, y float64) float64 {
		return ((x-start.X)*dx + (y-start.Y)*dy) / l2
	}}, nil
}

// RadialGradientBrush paints the distance from centre divided by radius. With
// [WithFocal] it is a two-circle gradient as SVG 2 defines it. radius must be
// positive.
func RadialGradientBrush(centre Vec2, radius float64, stops []Stop, opts ...BrushOption) (Brush, error) {
	o := newBrushOpts(opts)
	inv, err := o.inverse()
	if err != nil {
		return nil, err
	}
	fc, fr := centre, 0.0
	if o.hasFocal {
		fc, fr = o.focal, o.focalRadius
	}
	if !finite(centre.X, centre.Y, radius, fc.X, fc.Y, fr) || !(radius > 0) || !(fr >= 0) {
		return nil, brushErr("a radial gradient needs a finite centre, a positive radius and a focal radius of 0 or more")
	}
	gs, err := newGradStops(stops, &o)
	if err != nil {
		return nil, err
	}
	ex, ey, dr := centre.X-fc.X, centre.Y-fc.Y, radius-fr
	a := ex*ex + ey*ey - dr*dr
	return &gradBrush{stops: gs, inv: inv, pos: func(x, y float64) float64 {
		dx, dy := x-fc.X, y-fc.Y
		b := dx*ex + dy*ey + fr*dr
		c := dx*dx + dy*dy - fr*fr
		if math.Abs(a) < 1e-12 {
			return c / (2 * b)
		}
		disc := b*b - a*c
		if disc < 0 {
			return math.NaN()
		}
		sq := math.Sqrt(disc)
		t1, t2 := (b+sq)/a, (b-sq)/a
		hi, lo := math.Max(t1, t2), math.Min(t1, t2)
		switch {
		case fr+dr*hi >= 0:
			return hi
		case fr+dr*lo >= 0:
			return lo
		}
		return math.NaN()
	}}, nil
}

// EllipticGradientBrush paints the normalised distance in an ellipse around
// centre whose first axis runs to axisEnd and whose other axis is axisRatio
// times as long; with [WithSquaredDistance] the square of the distance.
func EllipticGradientBrush(centre, axisEnd Vec2, axisRatio float64, stops []Stop, opts ...BrushOption) (Brush, error) {
	o := newBrushOpts(opts)
	inv, err := o.inverse()
	if err != nil {
		return nil, err
	}
	ax, ay := axisEnd.X-centre.X, axisEnd.Y-centre.Y
	l := math.Hypot(ax, ay)
	if !finite(centre.X, centre.Y, axisEnd.X, axisEnd.Y, axisRatio) || !(l > 0) || math.IsInf(l, 0) || !(axisRatio > 0) {
		return nil, brushErr("an elliptic gradient needs a finite, non-empty axis and a positive ratio")
	}
	gs, err := newGradStops(stops, &o)
	if err != nil {
		return nil, err
	}
	ux, uy := ax/l, ay/l
	sq := o.squared
	return &gradBrush{stops: gs, inv: inv, pos: func(x, y float64) float64 {
		px, py := x-centre.X, y-centre.Y
		u := (px*ux + py*uy) / l
		s := (-px*uy + py*ux) / (l * axisRatio)
		d2 := u*u + s*s
		if sq {
			return d2
		}
		return math.Sqrt(d2)
	}}, nil
}

// MaxPathGradientPoints bounds the vertices of a path gradient.
const MaxPathGradientPoints = 4096

type pathGradBrush struct {
	tris []pgTri
}

type pgTri struct {
	x0, y0, x1, y1, x2, y2 float64
	den                    float64
	c0, c1, c2             [4]float32
	minX, minY, maxX, maxY float64
}

// PathGradientBrush blends the vertex colours barycentrically over the
// triangles (centre, point i, point i+1), wrapping at the end; pixels outside
// them are transparent. The default centre is the centroid of the points
// with the mean of the colours (see [WithPathGradientCentre]). It takes
// between 3 and 4096 points, one colour each, and evaluates at pixel
// centres in the image's grid.
func PathGradientBrush(points []Vec2, colors []color.NRGBA, opts ...BrushOption) (Brush, error) {
	n := len(points)
	if n < 3 || n > MaxPathGradientPoints || len(colors) != n {
		return nil, brushErr("a path gradient needs between 3 and %d points and one colour for each", MaxPathGradientPoints)
	}
	o := newBrushOpts(opts)
	cols := make([][4]float32, n)
	var cx, cy float64
	var mean [4]float32
	for i, p := range points {
		if !finite(p.X, p.Y) {
			return nil, brushErr("a path gradient point is not finite")
		}
		cols[i] = nrgbaF(colors[i])
		for k := range mean {
			mean[k] += cols[i][k] / float32(n)
		}
		cx += p.X / float64(n)
		cy += p.Y / float64(n)
	}
	cc := mean
	if o.hasCentre {
		if !finite(o.centre.X, o.centre.Y) {
			return nil, brushErr("a path gradient centre is not finite")
		}
		cx, cy = o.centre.X, o.centre.Y
		cc = nrgbaF(o.centreCol)
	}
	b := &pathGradBrush{}
	for i := 0; i < n; i++ {
		p1, p2 := points[i], points[(i+1)%n]
		t := pgTri{x0: cx, y0: cy, x1: p1.X, y1: p1.Y, x2: p2.X, y2: p2.Y, c0: cc, c1: cols[i], c2: cols[(i+1)%n]}
		t.den = (t.y1-t.y2)*(t.x0-t.x2) + (t.x2-t.x1)*(t.y0-t.y2)
		if t.den == 0 || math.IsInf(t.den, 0) {
			continue
		}
		t.minX, t.maxX = math.Min(t.x0, math.Min(t.x1, t.x2)), math.Max(t.x0, math.Max(t.x1, t.x2))
		t.minY, t.maxY = math.Min(t.y0, math.Min(t.y1, t.y2)), math.Max(t.y0, math.Max(t.y1, t.y2))
		b.tris = append(b.tris, t)
	}
	return b, nil
}

func (b *pathGradBrush) FillRow(x, y int, rgba []float32) { b.paintRow(x, y, nil, rgba, false) }

func (b *pathGradBrush) paintRow(x, y int, _ []float32, out []float32, linear bool) {
	n := len(out) / 4
	fy := float64(y) + 0.5
	const eps = 1e-5 // the outline is inclusive
	for i := 0; i < n; i++ {
		fx := float64(x+i) + 0.5
		o := out[4*i : 4*i+4]
		o[0], o[1], o[2], o[3] = 0, 0, 0, 0
		for k := range b.tris {
			t := &b.tris[k]
			if fx < t.minX-eps || fx > t.maxX+eps || fy < t.minY-eps || fy > t.maxY+eps {
				continue
			}
			l0 := ((t.y1-t.y2)*(fx-t.x2) + (t.x2-t.x1)*(fy-t.y2)) / t.den
			l1 := ((t.y2-t.y0)*(fx-t.x2) + (t.x0-t.x2)*(fy-t.y2)) / t.den
			l2 := 1 - l0 - l1
			if l0 < -eps || l1 < -eps || l2 < -eps {
				continue
			}
			for c := 0; c < 4; c++ {
				o[c] = float32(l0)*t.c0[c] + float32(l1)*t.c1[c] + float32(l2)*t.c2[c]
			}
			break
		}
	}
	if linear {
		drawRowToLinear(out, n)
	}
}
