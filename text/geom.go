package text

import (
	"math"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/oneimage"
)

type segKind uint8

const (
	segMove segKind = iota
	segLine
	segQuad
	segCubic
	segClose
)

type pt struct{ x, y float64 }

type seg struct {
	k segKind
	p [3]pt
}

// gpath is a path in pixels, y down.
type gpath struct{ segs []seg }

func (g *gpath) empty() bool { return len(g.segs) == 0 }

// affine64 maps (x, y) to (a*x + c*y + e, b*x + d*y + f).
type affine64 struct{ a, b, c, d, e, f float64 }

func (m affine64) apply(x, y float64) pt {
	return pt{m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f}
}

// addGlyph appends a font-unit, y-up outline mapped through m.
func (g *gpath) addGlyph(src []onefont.PathSegment, m affine64) {
	for _, s := range src {
		var o seg
		switch s.Kind {
		case onefont.PathMove:
			o.k = segMove
			o.p[0] = m.apply(float64(s.Pts[0].X), float64(s.Pts[0].Y))
		case onefont.PathLine:
			o.k = segLine
			o.p[0] = m.apply(float64(s.Pts[0].X), float64(s.Pts[0].Y))
		case onefont.PathQuad:
			o.k = segQuad
			o.p[0] = m.apply(float64(s.Pts[0].X), float64(s.Pts[0].Y))
			o.p[1] = m.apply(float64(s.Pts[1].X), float64(s.Pts[1].Y))
		case onefont.PathCubic:
			o.k = segCubic
			for i := 0; i < 3; i++ {
				o.p[i] = m.apply(float64(s.Pts[i].X), float64(s.Pts[i].Y))
			}
		default:
			o.k = segClose
		}
		g.segs = append(g.segs, o)
	}
}

// addRect appends a closed rectangle.
func (g *gpath) addRect(x0, y0, x1, y1 float64) {
	g.segs = append(g.segs,
		seg{k: segMove, p: [3]pt{{x0, y0}}},
		seg{k: segLine, p: [3]pt{{x1, y0}}},
		seg{k: segLine, p: [3]pt{{x1, y1}}},
		seg{k: segLine, p: [3]pt{{x0, y1}}},
		seg{k: segClose})
}

func (g *gpath) append(o *gpath) { g.segs = append(g.segs, o.segs...) }

type box struct {
	x0, y0, x1, y1 float64
	ok             bool
}

func (b *box) add(x, y float64) {
	if !b.ok {
		b.x0, b.y0, b.x1, b.y1, b.ok = x, y, x, y, true
		return
	}
	// Plain comparisons: coordinates here are finite, and a NaN never widens.
	if x < b.x0 {
		b.x0 = x
	}
	if y < b.y0 {
		b.y0 = y
	}
	if x > b.x1 {
		b.x1 = x
	}
	if y > b.y1 {
		b.y1 = y
	}
}

func (b *box) union(o box) {
	if o.ok {
		b.add(o.x0, o.y0)
		b.add(o.x1, o.y1)
	}
}

// quadExtrema adds the interior extreme of one coordinate of a quadratic.
func quadAt(a, c, b, t float64) float64 {
	u := 1 - t
	return u*u*a + 2*u*t*c + t*t*b
}

func cubicAt(a, c1, c2, b, t float64) float64 {
	u := 1 - t
	return u*u*u*a + 3*u*u*t*c1 + 3*u*t*t*c2 + t*t*t*b
}

// bounds returns the exact extent of the curves, not of their control
// polygons.
func (g *gpath) bounds() box {
	var b box
	var cur, start pt
	for _, s := range g.segs {
		switch s.k {
		case segMove:
			cur, start = s.p[0], s.p[0]
			b.add(cur.x, cur.y)
		case segLine:
			b.add(s.p[0].x, s.p[0].y)
			cur = s.p[0]
		case segQuad:
			b.add(s.p[1].x, s.p[1].y)
			for _, ax := range [2]int{0, 1} {
				var a, c, e float64
				if ax == 0 {
					a, c, e = cur.x, s.p[0].x, s.p[1].x
				} else {
					a, c, e = cur.y, s.p[0].y, s.p[1].y
				}
				if d := a - 2*c + e; d != 0 {
					if t := (a - c) / d; t > 0 && t < 1 {
						if ax == 0 {
							b.add(quadAt(a, c, e, t), quadAt(cur.y, s.p[0].y, s.p[1].y, t))
						} else {
							b.add(quadAt(cur.x, s.p[0].x, s.p[1].x, t), quadAt(a, c, e, t))
						}
					}
				}
			}
			cur = s.p[1]
		case segCubic:
			b.add(s.p[2].x, s.p[2].y)
			for ax := 0; ax < 2; ax++ {
				var a, c1, c2, e float64
				if ax == 0 {
					a, c1, c2, e = cur.x, s.p[0].x, s.p[1].x, s.p[2].x
				} else {
					a, c1, c2, e = cur.y, s.p[0].y, s.p[1].y, s.p[2].y
				}
				// Derivative: 3[(c1-a)(1-t)^2 + 2(c2-c1)(1-t)t + (e-c2)t^2].
				qa := -a + 3*c1 - 3*c2 + e
				qb := 2 * (a - 2*c1 + c2)
				qc := c1 - a
				var ts [2]float64
				n := 0
				if math.Abs(qa) < 1e-12 {
					if qb != 0 {
						ts[0], n = -qc/qb, 1
					}
				} else if disc := qb*qb - 4*qa*qc; disc >= 0 {
					sq := math.Sqrt(disc)
					ts[0], ts[1], n = (-qb+sq)/(2*qa), (-qb-sq)/(2*qa), 2
				}
				for _, t := range ts[:n] {
					if t > 0 && t < 1 {
						b.add(cubicAt(cur.x, s.p[0].x, s.p[1].x, s.p[2].x, t), cubicAt(cur.y, s.p[0].y, s.p[1].y, s.p[2].y, t))
					}
				}
			}
			cur = s.p[2]
		case segClose:
			cur = start
		}
	}
	return b
}

// transformed returns a copy mapped through m.
func (g *gpath) transformed(m affine64) *gpath {
	out := &gpath{segs: make([]seg, len(g.segs))}
	for i, s := range g.segs {
		o := s
		for j := range o.p {
			o.p[j] = m.apply(s.p[j].x, s.p[j].y)
		}
		out.segs[i] = o
	}
	return out
}

// toPath converts to the library's path type. Contours the builder cannot take
// (non-finite coordinates) fail the whole path.
func (g *gpath) toPath() (oneimage.Path, error) {
	var b oneimage.PathBuilder
	open := false
	for _, s := range g.segs {
		switch s.k {
		case segMove:
			b.MoveTo(s.p[0].x, s.p[0].y)
			open = true
		case segLine:
			b.LineTo(s.p[0].x, s.p[0].y)
		case segQuad:
			b.QuadTo(s.p[0].x, s.p[0].y, s.p[1].x, s.p[1].y)
		case segCubic:
			b.CubicTo(s.p[0].x, s.p[0].y, s.p[1].x, s.p[1].y, s.p[2].x, s.p[2].y)
		case segClose:
			if open {
				b.Close()
			}
		}
	}
	return b.Path()
}
