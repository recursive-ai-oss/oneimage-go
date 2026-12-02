package geom

import "math"

// arcCubics converts the SVG elliptical arc from (x0, y0) to (x, y) into
// cubic Béziers of at most 90 degrees each (SVG 1.1 F.6.5 gives the centre
// parameterisation, F.6.6 the radius correction). A zero radius, or
// coincident points, give a straight line.
func arcCubics(x0, y0, rx, ry, rotDeg float64, large, sweep bool, x, y float64,
	cubic func(c1x, c1y, c2x, c2y, ex, ey float64), line func(ex, ey float64)) {
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		line(x, y)
		return
	}
	phi := math.Mod(rotDeg, 360) * math.Pi / 180
	cosP, sinP := math.Cos(phi), math.Sin(phi)
	dx2, dy2 := (x0-x)/2, (y0-y)/2
	x1p := cosP*dx2 + sinP*dy2
	y1p := -sinP*dx2 + cosP*dy2
	// F.6.6: scale the radii up when the arc cannot reach.
	lam := x1p*x1p/(rx*rx) + y1p*y1p/(ry*ry)
	if lam > 1 {
		s := math.Sqrt(lam)
		rx *= s
		ry *= s
	}
	rx2, ry2 := rx*rx, ry*ry
	num := rx2*ry2 - rx2*y1p*y1p - ry2*x1p*x1p
	den := rx2*y1p*y1p + ry2*x1p*x1p
	coef := 0.0
	if den != 0 && num > 0 {
		coef = math.Sqrt(num / den)
	}
	if large == sweep {
		coef = -coef
	}
	cxp := coef * rx * y1p / ry
	cyp := -coef * ry * x1p / rx
	cx := cosP*cxp - sinP*cyp + (x0+x)/2
	cy := sinP*cxp + cosP*cyp + (y0+y)/2
	ux, uy := (x1p-cxp)/rx, (y1p-cyp)/ry
	vx, vy := (-x1p-cxp)/rx, (-y1p-cyp)/ry
	theta := math.Atan2(uy, ux)
	dth := math.Atan2(vy, vx) - theta
	if sweep && dth < 0 {
		dth += 2 * math.Pi
	} else if !sweep && dth > 0 {
		dth -= 2 * math.Pi
	}
	if math.IsNaN(dth) || math.IsNaN(theta) || math.IsNaN(cx) || math.IsNaN(cy) {
		line(x, y)
		return
	}
	n := int(math.Ceil(math.Abs(dth)/(math.Pi/2) - 1e-6))
	if n < 1 {
		n = 1
	}
	step := dth / float64(n)
	t := 4.0 / 3.0 * math.Tan(step/4)
	for i := 0; i < n; i++ {
		a0, a1 := theta+float64(i)*step, theta+float64(i+1)*step
		c0, s0 := math.Cos(a0), math.Sin(a0)
		c1, s1 := math.Cos(a1), math.Sin(a1)
		// control points on the unit circle, then scaled, rotated, moved
		p1x, p1y := c0-t*s0, s0+t*c0
		p2x, p2y := c1+t*s1, s1-t*c1
		mp := func(ux, uy float64) (float64, float64) {
			ux, uy = ux*rx, uy*ry
			return cosP*ux - sinP*uy + cx, sinP*ux + cosP*uy + cy
		}
		ax, ay := mp(p1x, p1y)
		bx, by := mp(p2x, p2y)
		ex, ey := mp(c1, s1)
		if i == n-1 {
			ex, ey = x, y // land exactly on the requested end point
		}
		cubic(ax, ay, bx, by, ex, ey)
	}
}
