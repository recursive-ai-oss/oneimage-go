package text

import (
	"fmt"
	"math"
	"reflect"
	"sort"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/oneimage"
)

// part is what one brush and pen paint: plain glyph outlines and filled
// decorations, then colour layers and stroked decorations.
type part struct {
	run    int // a run with this paint, or -1 for the call's own paint
	plain  gpath
	layers []colourLayer
	// strokes are decorations stroked with a pen of their own.
	strokes []strokedLine
}

type colourLayer struct {
	index int
	// foreground layers take the part's brush; otherwise rgba is used.
	foreground bool
	rgba       [4]float32
	path       gpath
	// group is a COLR v1 glyph painted as one unit; nil for v0 layers.
	group *colrGroup
}

type strokedLine struct {
	pen  *oneimage.Pen
	path gpath
}

func sameBrush(a, b oneimage.Brush) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	return ta == tb && ta.Comparable() && a == b
}

func samePen(a, b *oneimage.Pen) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a == b {
		return true
	}
	return false
}

// runPaintIndex returns the part that run's paint belongs to, adding it.
func (l *layout) partFor(parts *[]part, run int) *part {
	var br oneimage.Brush
	var pen *oneimage.Pen
	if run >= 0 {
		br, pen = l.o.Runs[run].Brush, l.o.Runs[run].Pen
	}
	for i := range *parts {
		p := &(*parts)[i]
		var pb oneimage.Brush
		var pp *oneimage.Pen
		if p.run >= 0 {
			pb, pp = l.o.Runs[p.run].Brush, l.o.Runs[p.run].Pen
		}
		if sameBrush(pb, br) && samePen(pp, pen) {
			return p
		}
	}
	*parts = append(*parts, part{run: run})
	return &(*parts)[len(*parts)-1]
}

// router places glyphs along a path.
type router struct {
	pts    []oneimage.Vec2
	cum    []float64
	closed bool
	total  float64
}

func newRouter(p *oneimage.Path) (*router, error) {
	lines, err := p.Flatten(0.1)
	if err != nil {
		return nil, err
	}
	for _, pl := range lines {
		pts := append([]oneimage.Vec2(nil), pl.Points...)
		if pl.Closed && len(pts) > 0 {
			pts = append(pts, pts[0])
		}
		r := &router{pts: pts, closed: pl.Closed}
		r.cum = make([]float64, len(pts))
		for i := 1; i < len(pts); i++ {
			r.cum[i] = r.cum[i-1] + math.Hypot(pts[i].X-pts[i-1].X, pts[i].Y-pts[i-1].Y)
		}
		if len(pts) > 1 {
			r.total = r.cum[len(pts)-1]
		}
		if r.total > 0 {
			return r, nil
		}
	}
	return nil, fmt.Errorf("%w: the path has no length", oneimage.ErrOperation)
}

// at returns the point and unit tangent at distance d along the path.
func (r *router) at(d float64) (pt, pt) {
	if r.closed {
		d = math.Mod(d, r.total)
		if d < 0 {
			d += r.total
		}
	}
	n := len(r.pts)
	i := sort.Search(n, func(k int) bool { return r.cum[k] >= d })
	if i < 1 {
		i = 1
	}
	if i > n-1 {
		i = n - 1
	}
	// Skip zero-length segments.
	for i < n-1 && r.cum[i] == r.cum[i-1] {
		i++
	}
	a, b := r.pts[i-1], r.pts[i]
	seglen := r.cum[i] - r.cum[i-1]
	tx, ty := 1.0, 0.0
	if seglen > 0 {
		tx, ty = (b.X-a.X)/seglen, (b.Y-a.Y)/seglen
	}
	t := d - r.cum[i-1]
	return pt{a.X + tx*t, a.Y + ty*t}, pt{tx, ty}
}

// cellMatrix returns the map from layout coordinates to the output for the
// glyphs of one cell: the identity, or the rigid move onto the path.
func (l *layout) cellMatrix(rt *router, c *cell) affine64 {
	if rt == nil {
		return affine64{a: 1, d: 1}
	}
	var ax float64
	if l.vertical {
		ax = c.x
	} else {
		ax = c.x + c.advX/2
	}
	p, t := rt.at(ax)
	// layout (x, y) -> P + (x-ax)*t + y*n, n = (-ty, tx) is right of travel in y-down.
	return affine64{a: t.x, b: t.y, c: -t.y, d: t.x, e: p.x - ax*t.x, f: p.y - ax*t.y}
}

func compose(outer, inner affine64) affine64 {
	return affine64{
		a: outer.a*inner.a + outer.c*inner.b, b: outer.b*inner.a + outer.d*inner.b,
		c: outer.a*inner.c + outer.c*inner.d, d: outer.b*inner.c + outer.d*inner.d,
		e: outer.a*inner.e + outer.c*inner.f + outer.e, f: outer.b*inner.e + outer.d*inner.f + outer.f,
	}
}

// buildParts turns the laid-out text into outlines grouped by paint.
func (l *layout) buildParts(hinted, colour bool) ([]part, error) {
	var rt *router
	if l.o.Path != nil && !l.vertical {
		r, err := newRouter(l.o.Path)
		if err != nil {
			return nil, err
		}
		rt = r
	}
	var parts []part
	for li := range l.lines {
		ln := &l.lines[li]
		for _, ci := range ln.cells {
			c := &l.cells[ci]
			if c.kind == cellDropped || len(c.glyphs) == 0 {
				continue
			}
			m := l.cellMatrix(rt, c)
			p := l.partFor(&parts, c.st.run)
			pen := 0.0
			for gi := range c.glyphs {
				g := &c.glyphs[gi]
				gm := compose(m, l.glyphMatrix(c, g, pen))
				if l.vertical {
					pen += g.vadv
				} else {
					pen += g.adv
				}
				if colour && l.addColour(p, g, c, gm) {
					continue
				}
				// Hinting moves outlines only for upright horizontal text off a
				// path, and not for super- or subscript runs.
				if hinted && l.o.Hinting == HintingStandard && c.st.attr == AttrNone && !l.vertical && l.o.Path == nil {
					if segs, ok := g.face.hintedOutline(g.gid, c.st.px); ok {
						p.plain.addGlyph(segs, gm)
						continue
					}
				}
				p.plain.addGlyph(g.face.glyphOutline(g.gid).segs, gm)
			}
		}
		l.addDecorations(&parts, ln, rt)
	}
	return parts, nil
}

// decoration geometry in design units: centre position above the baseline and
// thickness.
func decoMetrics(fc *face, d Decorations) (pos, thick float64) {
	m := fc.metrics
	em := fc.upem
	switch d {
	case Underline:
		pos, thick = float64(m.UnderlinePosition), float64(m.UnderlineThickness)
		if thick <= 0 {
			pos, thick = -em/10, em/20
		}
	case Strikeout:
		pos, thick = float64(m.StrikeoutPosition), float64(m.StrikeoutSize)
		if thick <= 0 {
			pos, thick = 3*em/10, em/20
		}
	default: // overline
		up, ut := float64(m.UnderlinePosition), float64(m.UnderlineThickness)
		if ut <= 0 {
			up, ut = -em/10, em/20
		}
		pos, thick = em-up, ut
	}
	return
}

func (l *layout) addDecorations(parts *[]part, ln *lineInfo, rt *router) {
	if l.vertical {
		return
	}
	for _, kind := range [3]Decorations{Underline, Strikeout, Overline} {
		type span struct {
			x0, x1 float64
			st     *style
			c      *cell // the first cell, whose place on the path a path decoration follows
		}
		var cur *span
		flush := func() {
			if cur == nil {
				return
			}
			s := cur
			cur = nil
			run := s.st.run
			fc := s.st.face
			pos, thick := decoMetrics(fc, kind)
			yc := ln.baseline - s.st.shift - pos*s.st.sy
			h := thick * s.st.sy
			pr := l.partFor(parts, run)
			var pn *oneimage.Pen
			if run >= 0 {
				switch kind {
				case Underline:
					pn = l.o.Runs[run].UnderlinePen
				case Strikeout:
					pn = l.o.Runs[run].StrikeoutPen
				default:
					pn = l.o.Runs[run].OverlinePen
				}
			}
			var g gpath
			if pn != nil {
				g.segs = append(g.segs, seg{k: segMove, p: [3]pt{{s.x0, yc}}}, seg{k: segLine, p: [3]pt{{s.x1, yc}}})
			} else {
				g.addRect(s.x0, yc-h/2, s.x1, yc+h/2)
			}
			if rt != nil {
				// On a path each cell carries its own piece of the line.
				g = *g.transformed(l.cellMatrix(rt, s.c))
			}
			if pn != nil {
				pr.strokes = append(pr.strokes, strokedLine{pen: pn, path: g})
			} else {
				pr.plain.append(&g)
			}
		}
		// Visible cells only; the decoration stops at the last visible glyph.
		for k, ci := range ln.visual {
			c := &l.cells[ci]
			_ = k
			if c.trailing {
				flush()
				continue
			}
			if c.kind == cellDropped {
				continue
			}
			has := c.st.run >= 0 && l.o.Runs[c.st.run].Decorations&kind != 0
			if !has {
				flush()
				continue
			}
			if cur != nil && (rt != nil || cur.st.run != c.st.run || cur.st.face != c.st.face || cur.st.px != c.st.px || cur.st.attr != c.st.attr || math.Abs(cur.x1-c.x) > 1e-9) {
				flush()
			}
			if cur == nil {
				cur = &span{x0: c.x, x1: c.x + c.advX, st: c.st, c: c}
			} else {
				cur.x1 = c.x + c.advX
			}
		}
		flush()
	}
}

var _ = onefont.PathMove
