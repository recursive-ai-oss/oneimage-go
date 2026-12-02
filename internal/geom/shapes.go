package geom

import (
	"errors"
	"math"
)

// ErrShape is returned for shape parameters the factories refuse.
var ErrShape = errors.New("geom: invalid shape parameters")

// kappa is the cubic control distance for a quarter circle of radius 1.
const kappa = 0.5522847498307936

// Rectangle is the rectangle with corner (x, y) and size w by h, clockwise
// on screen from the top-left corner. A negative size is normalised.
func Rectangle(x, y, w, h float64) (Path, error) {
	if w < 0 {
		x, w = x+w, -w
	}
	if h < 0 {
		y, h = y+h, -h
	}
	var b Builder
	b.MoveTo(x, y)
	b.LineTo(x+w, y)
	b.LineTo(x+w, y+h)
	b.LineTo(x, y+h)
	b.Close()
	return b.Path()
}

// Ellipse is the ellipse with centre (cx, cy) and radii rx, ry, from the
// right-most point clockwise on screen, as four cubics.
func Ellipse(cx, cy, rx, ry float64) (Path, error) {
	rx, ry = math.Abs(rx), math.Abs(ry)
	var b Builder
	b.MoveTo(cx+rx, cy)
	b.CubicTo(cx+rx, cy+kappa*ry, cx+kappa*rx, cy+ry, cx, cy+ry)
	b.CubicTo(cx-kappa*rx, cy+ry, cx-rx, cy+kappa*ry, cx-rx, cy)
	b.CubicTo(cx-rx, cy-kappa*ry, cx-kappa*rx, cy-ry, cx, cy-ry)
	b.CubicTo(cx+kappa*rx, cy-ry, cx+rx, cy-kappa*ry, cx+rx, cy)
	b.Close()
	return b.Path()
}

// RoundedRectangle is a rectangle with quarter-circle corners of radius r,
// limited to half the shorter side, clockwise from the top edge.
func RoundedRectangle(x, y, w, h, r float64) (Path, error) {
	if w < 0 {
		x, w = x+w, -w
	}
	if h < 0 {
		y, h = y+h, -h
	}
	r = math.Max(0, math.Min(r, math.Min(w, h)/2))
	if r == 0 {
		return Rectangle(x, y, w, h)
	}
	k := kappa * r
	var b Builder
	b.MoveTo(x+r, y)
	b.LineTo(x+w-r, y)
	b.CubicTo(x+w-r+k, y, x+w, y+r-k, x+w, y+r)
	b.LineTo(x+w, y+h-r)
	b.CubicTo(x+w, y+h-r+k, x+w-r+k, y+h, x+w-r, y+h)
	b.LineTo(x+r, y+h)
	b.CubicTo(x+r-k, y+h, x, y+h-r+k, x, y+h-r)
	b.LineTo(x, y+r)
	b.CubicTo(x, y+r-k, x+r-k, y, x+r, y)
	b.Close()
	return b.Path()
}

// Polygon joins the points with straight segments and closes the figure.
// Fewer than two points give an empty path.
func Polygon(pts [][2]float64) (Path, error) { return poly(pts, true) }

// Polyline joins the points with straight segments and leaves the figure open.
func Polyline(pts [][2]float64) (Path, error) { return poly(pts, false) }

func poly(pts [][2]float64, closed bool) (Path, error) {
	if len(pts) < 2 {
		return Path{}, nil
	}
	if len(pts) > MaxCommands {
		return Path{}, ErrTooLarge
	}
	var b Builder
	b.MoveTo(pts[0][0], pts[0][1])
	for _, p := range pts[1:] {
		b.LineTo(p[0], p[1])
	}
	if closed {
		b.Close()
	}
	return b.Path()
}

// RegularPolygon has sides vertices on a circle of radius r around (cx, cy);
// the first vertex is straight up (turned clockwise by rotationDeg) and the
// vertices run clockwise on screen. Fewer than three sides are refused.
func RegularPolygon(cx, cy float64, sides int, r, rotationDeg float64) (Path, error) {
	if sides < 3 || sides > 1<<20 {
		return Path{}, ErrShape
	}
	pts := make([][2]float64, sides)
	for i := range pts {
		a := (-90 + rotationDeg + 360*float64(i)/float64(sides)) * math.Pi / 180
		pts[i] = [2]float64{cx + r*math.Cos(a), cy + r*math.Sin(a)}
	}
	return Polygon(pts)
}

// Star has prongs tips on the outer radius with inner vertices between
// them; the first tip is straight up (turned clockwise by rotationDeg).
// Fewer than two prongs are refused.
func Star(cx, cy float64, prongs int, inner, outer, rotationDeg float64) (Path, error) {
	if prongs < 2 || prongs > 1<<19 {
		return Path{}, ErrShape
	}
	pts := make([][2]float64, 2*prongs)
	for i := range pts {
		r := outer
		if i%2 == 1 {
			r = inner
		}
		a := (-90 + rotationDeg + 180*float64(i)/float64(prongs)) * math.Pi / 180
		pts[i] = [2]float64{cx + r*math.Cos(a), cy + r*math.Sin(a)}
	}
	return Polygon(pts)
}

// Combine concatenates the figures of the paths.
func Combine(ps ...Path) (Path, error) {
	var b Builder
	for _, p := range ps {
		b.AddPath(p)
	}
	return b.Path()
}
