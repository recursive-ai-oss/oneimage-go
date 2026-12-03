package text

import (
	"sort"
	"sync/atomic"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/oneimage"
)

// outline is a glyph's outline in design units, y up, shared by every use.
type outline struct{ segs []onefont.PathSegment }

type glyphBox struct {
	tight onefont.Rect
	err   error
}

// glyphBounds returns the tight ink box of a glyph in font units, cached per
// face: laying text out asks for it once per glyph of every line. The cache is
// a table indexed by glyph id of atomic pointers, so a hit takes no lock.
func (fc *face) glyphBounds(g onefont.GlyphID) (onefont.Rect, error) {
	fc.tabOnce.Do(fc.initTables)
	if int(g) < len(fc.boxTab) {
		if b := fc.boxTab[g].Load(); b != nil {
			return b.tight, b.err
		}
	}
	tight, _, err := fc.font().GlyphBounds(g)
	if int(g) < len(fc.boxTab) {
		fc.boxTab[g].Store(&glyphBox{tight, err})
	}
	return tight, err
}

// initTables sizes the per-glyph caches to the face (at most 1<<16 glyphs).
func (fc *face) initTables() {
	n := min(fc.f.NumGlyphs(), 1<<16)
	fc.boxTab = make([]atomic.Pointer[glyphBox], n)
	fc.outTab = make([]atomic.Pointer[outline], n)
}

// glyphOutline returns the cached outline of a glyph; a glyph whose data is
// damaged has none.
func (fc *face) glyphOutline(g onefont.GlyphID) *outline {
	fc.tabOnce.Do(fc.initTables)
	if int(g) < len(fc.outTab) {
		if o := fc.outTab[g].Load(); o != nil {
			return o
		}
	}
	o := &outline{}
	if p, err := fc.font().GlyphPath(g); err == nil {
		o.segs = p.Segments
	}
	if int(g) < len(fc.outTab) {
		fc.outTab[g].Store(o)
	}
	return o
}

// Measure lays out text and reports its size, ink bounds and lines. Text is
// UTF-8 and offsets in the results are byte offsets. Measuring never depends
// on Options.Hinting, ColorFonts or Path. o is read during the call and not
// kept; a nil o or one without a Font is an error wrapping [oneimage.ErrOperation].
func Measure(text string, o *Options) (Metrics, error) {
	l, err := newLayoutScratch(text, o, true)
	if err != nil {
		return Metrics{}, err
	}
	m := l.metrics()
	l.release()
	return m, nil
}

// MeasureAdvance is Measure(...).Advance.
func MeasureAdvance(text string, o *Options) (Size, error) {
	m, err := Measure(text, o)
	return m.Advance, err
}

// MeasureBounds is Measure(...).Bounds.
func MeasureBounds(text string, o *Options) (Box, error) {
	m, err := Measure(text, o)
	return m.Bounds, err
}

// CountLines returns the number of lines the text wraps to.
func CountLines(text string, o *Options) (int, error) {
	m, err := Measure(text, o)
	return m.LineCount, err
}

// CharacterBounds returns the box of every character of the text, in logical
// order: one per grapheme cluster, or per ligature. Line break characters and
// the zero-width format characters have none.
func CharacterBounds(text string, o *Options) ([]CharacterBox, error) {
	l, err := newLayoutScratch(text, o, true)
	if err != nil {
		return nil, err
	}
	out := l.characterBounds()
	l.release()
	return out, nil
}

// cellInk returns the ink box of a cell in pixels.
func (l *layout) cellInk(c *cell) box {
	var b box
	l.cellInkInto(c, &b)
	return b
}

// cellInkInto widens b by the ink box of a cell.
func (l *layout) cellInkInto(c *cell, b *box) {
	pen := 0.0
	for gi := range c.glyphs {
		g := &c.glyphs[gi]
		tight, err := g.face.glyphBounds(g.gid)
		if err == nil && !tight.Empty() {
			m := l.glyphMatrix(c, g, pen)
			if m.b == 0 && m.c == 0 {
				// Axis-aligned: two opposite corners give the same box.
				x0, x1 := m.a*float64(tight.MinX)+m.e, m.a*float64(tight.MaxX)+m.e
				y0, y1 := m.d*float64(tight.MinY)+m.f, m.d*float64(tight.MaxY)+m.f
				b.add(min(x0, x1), min(y0, y1))
				b.add(max(x0, x1), max(y0, y1))
			} else {
				for _, p := range [4][2]float32{{tight.MinX, tight.MinY}, {tight.MaxX, tight.MinY}, {tight.MaxX, tight.MaxY}, {tight.MinX, tight.MaxY}} {
					q := m.apply(float64(p[0]), float64(p[1]))
					b.add(q.x, q.y)
				}
			}
		}
		if l.vertical {
			pen += g.vadv
		} else {
			pen += g.adv
		}
	}
}

func (l *layout) baselineOf(c *cell) float64 {
	return l.lines[c.line].baseline - c.st.shift
}

func (l *layout) metrics() Metrics {
	var m Metrics
	m.LineCount = len(l.lines)
	m.Advance = Size{l.widest, l.blockH}
	if l.vertical {
		m.Advance = Size{l.blockH, l.widest}
	}
	var ink box
	for i := range l.lines {
		ln := &l.lines[i]
		lm := LineMetrics{Advance: ln.adv, Ascender: ln.asc, Descender: ln.pitch - ln.asc, Baseline: ln.baseline, Left: ln.left, LineHeight: ln.pitch}
		if len(ln.cells) > 0 {
			lm.Start = l.cells[ln.cells[0]].start
			lm.Length = l.cells[ln.cells[len(ln.cells)-1]].end - lm.Start
		} else {
			lm.Start = ln.emptyAt
		}
		m.Lines = append(m.Lines, lm)
		for _, ci := range ln.cells {
			c := &l.cells[ci]
			if c.kind != cellDropped {
				l.cellInkInto(c, &ink)
			}
		}
	}
	if ink.ok {
		m.Bounds = Box{ink.x0, ink.y0, ink.x1 - ink.x0, ink.y1 - ink.y0}
	} else {
		m.Bounds = Box{X: l.bx, Y: l.by}
	}
	return m
}

func (l *layout) characterBounds() []CharacterBox {
	var out []CharacterBox
	for li := range l.lines {
		ln := &l.lines[li]
		for _, ci := range ln.cells {
			c := &l.cells[ci]
			if c.kind == cellDropped {
				continue
			}
			cb := CharacterBox{Index: c.start, CodePoint: c.r, Line: li}
			if l.vertical {
				cb.Bounds = Box{ln.top, c.y, ln.pitch, c.advY}
			} else {
				cb.Bounds = Box{c.x, ln.top, c.advX, ln.pitch}
			}
			if ink := l.cellInk(c); ink.ok {
				cb.Ink = Box{ink.x0, ink.y0, ink.x1 - ink.x0, ink.y1 - ink.y0}
			}
			out = append(out, cb)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Index < out[b].Index })
	return out
}

var _ = oneimage.Path{}
