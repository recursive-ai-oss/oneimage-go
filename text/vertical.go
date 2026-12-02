package text

import (
	"encoding/binary"

	"recursiveai.org/go/onefont"
)

// vertTables are the vertical metrics of a face: vmtx advances and tops (with
// vhea) and the vertical origins of VORG.
type vertTables struct {
	numLong  int
	vmtx     []byte
	vorg     []byte
	defOrg   int
	vorgRecs int
}

func (fc *face) vertical() *vertTables {
	fc.vertOnce.Do(func() {
		vt := &vertTables{}
		if vhea, vmtx := fc.f.Table(onefont.MakeTag("vhea")), fc.f.Table(onefont.MakeTag("vmtx")); len(vhea) >= 36 && len(vmtx) >= 4 {
			vt.numLong = int(binary.BigEndian.Uint16(vhea[34:]))
			vt.vmtx = vmtx
			if vt.numLong*4 > len(vmtx) {
				vt.numLong = len(vmtx) / 4
			}
		}
		if v := fc.f.Table(onefont.MakeTag("VORG")); len(v) >= 8 {
			n := int(binary.BigEndian.Uint16(v[6:]))
			if 8+4*n <= len(v) {
				vt.vorg, vt.vorgRecs = v, n
				vt.defOrg = int(int16(binary.BigEndian.Uint16(v[4:])))
			}
		}
		fc.vert = vt
	})
	return fc.vert
}

// vertAdvance returns the glyph's height in a column in design units: the
// vmtx advance, or the line height for a font without vertical metrics.
func (fc *face) vertAdvance(g onefont.GlyphID) float64 {
	vt := fc.vertical()
	if vt.numLong > 0 {
		i := int(g)
		if i >= vt.numLong {
			i = vt.numLong - 1
		}
		return float64(binary.BigEndian.Uint16(vt.vmtx[4*i:]))
	}
	return float64(fc.metrics.LineHeight)
}

// vertOrigin returns, in design units above the baseline, where the glyph's
// vertical origin sits: VORG, else the top side bearing plus the glyph's top,
// else the ascender.
func (fc *face) vertOrigin(g onefont.GlyphID) float64 {
	vt := fc.vertical()
	if vt.vorgRecs > 0 {
		lo, hi := 0, vt.vorgRecs
		for lo < hi {
			m := (lo + hi) / 2
			rec := vt.vorg[8+4*m:]
			switch id := int(binary.BigEndian.Uint16(rec)); {
			case id == int(g):
				return float64(int16(binary.BigEndian.Uint16(rec[2:])))
			case id < int(g):
				lo = m + 1
			default:
				hi = m
			}
		}
		return float64(vt.defOrg)
	}
	if vt.numLong > 0 {
		if tight, _, err := fc.f.GlyphBounds(g); err == nil {
			i := int(g)
			var tsb int
			if i < vt.numLong {
				tsb = int(int16(binary.BigEndian.Uint16(vt.vmtx[4*i+2:])))
			} else if o := 4*vt.numLong + 2*(i-vt.numLong); o+2 <= len(vt.vmtx) {
				tsb = int(int16(binary.BigEndian.Uint16(vt.vmtx[o:])))
			}
			return float64(tsb) + float64(tight.MaxY)
		}
	}
	return float64(fc.metrics.Ascender)
}

// uprightCell decides whether a cell stands upright and sets its height in a
// column: the sum of the glyphs' vertical advances when upright, otherwise the
// horizontal advance of a glyph lying on its side.
func (l *layout) uprightCell(c *cell, plain bool) {
	if c.kind == cellDropped || c.kind == cellNewline {
		return
	}
	if c.kind == cellTab {
		c.vadv = c.adv
		return
	}
	c.upright = plain || IsUpright(c.r)
	c.vadv = 0
	for i := range c.glyphs {
		g := &c.glyphs[i]
		if c.upright {
			g.vadv = g.face.vertAdvance(g.gid) * c.st.sy
		} else {
			g.vadv = g.adv
		}
		c.vadv += g.vadv
	}
}

// uprightMatrix maps a glyph's design units to layout pixels for a glyph that
// stands in a column: centred on colCenter, the vertical origin at top+pen.
func (l *layout) uprightMatrix(c *cell, g *placedGlyph, pen, colCenter, top float64) affine64 {
	st := c.st
	fc := g.face
	vo := fc.vertOrigin(g.gid) * st.sy
	var x0 float64
	if IsUpright(c.r) {
		x0 = colCenter - float64(fc.f.Advance(g.gid))*st.sx/2
	} else if tight, _, err := fc.f.GlyphBounds(g.gid); err == nil && !tight.Empty() {
		x0 = colCenter - float64(tight.MinX+tight.MaxX)/2*st.sx
	} else {
		x0 = colCenter - float64(fc.f.Advance(g.gid))*st.sx/2
	}
	return affine64{a: st.sx, d: -st.sy, e: x0, f: top + pen + vo}
}

func (l *layout) uprightOrigin(c *cell, g *placedGlyph, pen, colCenter, top float64) (float64, float64) {
	m := l.uprightMatrix(c, g, pen, colCenter, top)
	return m.e, m.f
}

// glyphMatrix maps one glyph's design units to layout pixels. pen is the
// advance of the glyphs before it in the cell.
func (l *layout) glyphMatrix(c *cell, g *placedGlyph, pen float64) affine64 {
	st := c.st
	if !l.vertical {
		return affine64{a: st.sx, d: -st.sy, e: c.x + pen + g.x, f: l.baselineOf(c) - g.y}
	}
	ln := &l.lines[c.line]
	if c.upright {
		return l.uprightMatrix(c, g, pen, ln.top+ln.pitch/2, c.y)
	}
	// Lying on its side, turned a quarter turn clockwise: the glyph's up
	// points east and its advance runs south.
	bx := ln.top + ln.pitch - ln.asc - st.shift
	return affine64{a: 0, b: st.sx, c: st.sy, d: 0, e: bx - g.y, f: c.y + pen + g.x}
}

// placeVertical measures the columns and positions the cells along them.
func (l *layout) placeVertical() {
	o := l.o
	wl := o.WrappingLength
	for li := range l.lines {
		ln := &l.lines[li]
		l.lineMetrics(ln)
		nv := len(ln.cells)
		for nv > 0 && l.cells[ln.cells[nv-1]].kind == cellSpace {
			nv--
		}
		ln.nVisible = nv
		for _, ci := range ln.cells[:nv] {
			ln.adv += l.cells[ci].vadv
		}
		if wl > 0 && ln.adv < wl && nv > 0 {
			switch o.Justification {
			case JustifyInterWord:
				k := 0
				for _, ci := range ln.cells[:nv] {
					if l.cells[ci].kind == cellSpace {
						k++
					}
				}
				if k > 0 {
					ln.extraW, ln.adv = (wl-ln.adv)/float64(k), wl
				}
			case JustifyInterCharacter:
				k := -1
				for _, ci := range ln.cells[:nv] {
					if l.cells[ci].kind != cellDropped {
						k++
					}
				}
				if k > 0 {
					ln.extraC, ln.adv = (wl-ln.adv)/float64(k), wl
				}
			}
		}
	}
	nl := len(l.lines)
	for i := range l.lines {
		l.widest = maxf(l.widest, l.lines[i].adv)
		l.blockH += l.lines[i].pitch
	}
	length := l.widest
	if wl > 0 && o.TextAlignment != TextStart {
		length = wl
	}
	l.blockW = length
	l.bx = o.Origin.X
	switch o.HorizontalAlignment {
	case AlignCenter:
		l.bx -= l.blockH / 2
	case AlignRight:
		l.bx -= l.blockH
	}
	l.by = o.Origin.Y
	switch o.VerticalAlignment {
	case AlignMiddle:
		l.by -= length / 2
	case AlignBottom:
		l.by -= length
	}
	acc := l.bx
	for i := 0; i < nl; i++ {
		l.lines[i].top = acc
		acc += l.lines[i].pitch
	}
	if o.LayoutMode.leftward() {
		acc = l.bx + l.blockH
		for i := 0; i < nl; i++ {
			acc -= l.lines[i].pitch
			l.lines[i].top = acc
		}
	}
	for li := range l.lines {
		ln := &l.lines[li]
		slack := length - ln.adv
		ln.left = l.by
		switch o.TextAlignment {
		case TextCenter:
			ln.left += slack / 2
		case TextEnd:
			ln.left += slack
		}
		ln.baseline = ln.top + ln.pitch - ln.asc
		pen := ln.left
		last := -1
		for k := ln.nVisible - 1; k >= 0; k-- {
			if l.cells[ln.cells[k]].kind != cellDropped {
				last = k
				break
			}
		}
		for k, ci := range ln.cells {
			c := &l.cells[ci]
			c.y = pen
			w := c.vadv
			if k < ln.nVisible {
				if c.kind == cellSpace {
					w += ln.extraW
				}
				if c.kind != cellDropped && k != last {
					w += ln.extraC
				}
			}
			c.advY = w
			c.x = ln.top + ln.pitch/2
			pen += w
			ln.visual = append(ln.visual, ci)
		}
	}
}

// lineMetrics sets a line's pitch and ascent from its cells.
func (l *layout) lineMetrics(ln *lineInfo) {
	if len(ln.cells) == 0 {
		ln.pitch, ln.asc = ln.emptySt.pitch, ln.emptySt.asc
		return
	}
	for _, ci := range ln.cells {
		c := &l.cells[ci]
		if c.kind == cellDropped {
			continue
		}
		ln.pitch = maxf(ln.pitch, c.st.pitch)
		ln.asc = maxf(ln.asc, c.st.asc)
	}
	if ln.pitch == 0 {
		c := &l.cells[ln.cells[0]]
		ln.pitch, ln.asc = c.st.pitch, c.st.asc
	}
}
