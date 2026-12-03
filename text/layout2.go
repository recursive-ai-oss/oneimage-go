package text

import (
	"fmt"
	"slices"
	"sort"
	"unicode/utf8"

	"recursiveai.org/go/onefont"
)

func (l *layout) shapeSegment(sh *onefont.Shaper, run *onefont.Run, script *string, runes []rune, starts []int, a, b int, st *style, level onefont.BidiLevel) error {
	text := l.text
	sa := starts[a]
	sb := len(text)
	if b < len(starts) {
		sb = starts[b]
	}
	seg := text[sa:sb]
	rtl := level != onefont.BidiRemoved && level&1 == 1
	if rtl && !st.face.rtlm() {
		// Mirror paired characters by code point, as rule L4 says, unless the
		// font does it through its own rtlm feature.
		// Only same-length replacements, in place, so cluster offsets still
		// index the original text (invalid bytes are runes of one byte).
		buf := []byte(seg)
		changed := false
		for k, r := range runes[a:b] {
			if r == utf8.RuneError {
				continue
			}
			if m, ok := onefont.BidiMirror(r); ok && utf8.RuneLen(m) == utf8.RuneLen(r) {
				utf8.EncodeRune(buf[starts[a+k]-sa:], m)
				changed = true
			}
		}
		if changed {
			seg = string(buf)
		}
	}
	o := l.o
	var feats []onefont.Feature
	if o.Kerning == KerningNone {
		feats = append(feats, onefont.Feature{Tag: onefont.MakeTag("kern"), Value: 0})
	}
	if l.vertical {
		feats = append(feats, onefont.Feature{Tag: onefont.MakeTag("kern"), Value: 0},
			onefont.Feature{Tag: onefont.MakeTag("vert"), Value: 1}, onefont.Feature{Tag: onefont.MakeTag("vrt2"), Value: 1})
	}
	for _, f := range o.Features {
		t, err := onefont.ParseTag(f.Tag)
		if err != nil {
			continue
		}
		feats = append(feats, onefont.Feature{Tag: t, Value: f.Value})
	}
	opts := []onefont.ShapeOption{onefont.WithDirection(onefont.DirectionLTR)}
	if rtl {
		opts[0] = onefont.WithDirection(onefont.DirectionRTL)
	}
	if len(feats) > 0 {
		opts = append(opts, onefont.WithFeatures(feats...))
	}
	if o.Language != "" {
		opts = append(opts, onefont.WithLanguage(o.Language))
	}
	if *script != "" {
		opts = append(opts, onefont.WithDefaultScript(*script))
	}
	if err := sh.Shape(run, seg, st.face.font(), opts...); err != nil {
		return fmt.Errorf("%w: shaping: %v", ErrLimit, err)
	}
	if run.Script != "" && run.Script != "Zyyy" {
		*script = run.Script
	}
	n := run.Len()
	if n == 0 {
		l.cells = append(l.cells, cell{start: sa, end: sb, r: runes[a], st: st, kind: cellDropped, level: uint8(level)})
		return nil
	}
	groups := l.sc.groups[:0]
	for i := 0; i < n; i++ {
		c := run.Clusters[i]
		if len(groups) > 0 && groups[len(groups)-1].cluster == c {
			groups[len(groups)-1].g1 = i + 1
			continue
		}
		groups = append(groups, shapeGroup{i, i + 1, c})
	}
	if rtl {
		for i, j := 0, len(groups)-1; i < j; i, j = i+1, j-1 {
			groups[i], groups[j] = groups[j], groups[i]
		}
	}
	// A cluster is never smaller than a grapheme cluster (UAX #29): a shaper
	// that clusters an Indic conjunct per consonant and virama leaves the
	// syllable in pieces, which GB9c joins.
	// Text below U+0300 has no combining marks, so every rune is a cluster of
	// its own (line breaks never reach a segment) and there is nothing to join.
	if len(groups) > 1 && slices.ContainsFunc(runes[a:b], func(r rune) bool { return r >= 0x300 }) {
		gb := l.sc.seg.AppendGraphemeBreaks(l.sc.gb[:0], seg)
		l.sc.gb = gb
		merged := groups[:1]
		for _, g := range groups[1:] {
			i := sort.SearchInts(gb, g.cluster)
			if i < len(gb) && gb[i] == g.cluster {
				merged = append(merged, g)
				continue
			}
			p := &merged[len(merged)-1]
			p.g0, p.g1 = min(p.g0, g.g0), max(p.g1, g.g1)
		}
		groups = merged
	}
	ng := st.face.f.NumGlyphs()
	// One backing array holds the glyphs of every cell of the segment.
	var slab []placedGlyph
	if l.reuse {
		// The layout is dropped after measuring, so its glyph arrays can be
		// carved from one pooled arena (a full arena is replaced, not grown:
		// cells already point into the old one).
		if cap(l.sc.slab)-len(l.sc.slab) < n {
			l.sc.slab = make([]placedGlyph, 0, max(n, 2*cap(l.sc.slab)))
		}
		m := len(l.sc.slab)
		l.sc.slab = l.sc.slab[:m+n]
		slab = l.sc.slab[m : m+n : m+n]
	} else {
		slab = make([]placedGlyph, n)
	}
	used := 0
	for gi, g := range groups {
		start := sa + g.cluster
		if gi == 0 {
			start = sa
		}
		end := sb
		if gi+1 < len(groups) {
			end = sa + groups[gi+1].cluster
		}
		if end <= start {
			continue
		}
		r, size := utf8.DecodeRuneInString(text[start:end])
		c := cell{start: start, end: end, r: r, st: st, level: uint8(level)}
		if (r == ' ' || r == 0xA0) && end-start == size {
			c.kind = cellSpace
		}
		c.glyphs = slab[used : used : used+g.g1-g.g0]
		for i := g.g0; i < g.g1; i++ {
			gid := run.Glyphs[i]
			if int(gid) >= ng {
				gid = 0
			}
			pg := placedGlyph{gid: gid, face: st.face,
				x:    float64(run.OffsetX[i]) * st.sx,
				y:    float64(run.OffsetY[i]) * st.sy,
				adv:  float64(run.AdvanceX[i]) * st.sx,
				vadv: float64(run.AdvanceY[i]) * st.sy}
			c.adv += pg.adv
			c.glyphs = append(c.glyphs, pg)
		}
		used += len(c.glyphs)
		l.cells = append(l.cells, c)
	}
	return nil
}

// wrap cuts the cells into lines: paragraphs end at line break characters,
// each is wrapped greedily at the break opportunities.
func (l *layout) wrap() {
	o := l.o
	seg, lbs := &l.sc.seg, &l.sc.lbs
	wl := o.WrappingLength
	i := 0
	n := len(l.cells)
	for i < n {
		j := i
		for j < n && l.cells[j].kind != cellNewline {
			j++
		}
		// Paragraph is cells[i:j]; cells[j] (if any) is its line break.
		if j > i {
			l.wrapParagraph(seg, lbs, i, j, wl)
		} else {
			c := &l.cells[j]
			l.lines = append(l.lines, lineInfo{emptyAt: c.start, emptySt: c.st, rtl: l.paraRTL(c.start)})
		}
		if j < n && j > i {
			// nothing more: the break only ends the paragraph.
		}
		i = j + 1
	}
}

func (l *layout) paraRTL(at int) bool {
	k := sort.Search(len(l.paras), func(i int) bool { return l.paras[i].end > at })
	if k < len(l.paras) {
		return l.paras[k].level&1 == 1
	}
	return false
}

func (l *layout) width(c *cell) float64 {
	if l.vertical {
		return c.vadv
	}
	return c.adv
}

func (l *layout) wrapParagraph(seg *onefont.Segmenter, lbs *[]onefont.LineBreak, i, j int, wl float64) {
	cells := l.cells[i:j]
	n := len(cells)
	rtl := l.paraRTL(cells[0].start)
	if wl <= 0 {
		l.addLine(i, j, rtl)
		return
	}
	mode := l.o.WordBreaking
	ps, pe := cells[0].start, cells[n-1].end
	opp := slices.Grow(l.sc.opp[:0], n+1)[:n+1]
	clear(opp)
	l.sc.opp = opp
	if mode != BreakAll {
		*lbs = seg.AppendLineBreaks((*lbs)[:0], l.text[ps:pe])
		for _, b := range *lbs {
			at := ps + b.Pos
			k := sort.Search(n, func(x int) bool { return cells[x].start >= at })
			if k < n && cells[k].start == at && k > 0 {
				opp[k] = true
			}
		}
		if mode == BreakKeepAll {
			for k := 1; k < n; k++ {
				if opp[k] && onefont.IsEastAsianWide(cells[k-1].r) {
					opp[k] = false
				}
			}
		}
	}
	allowed := func(k int) bool {
		if mode == BreakAll {
			return cells[k].kind != cellSpace && cells[k].kind != cellDropped
		}
		return opp[k]
	}
	const eps = 1e-6
	s := 0
	for s < n {
		best := -1
		broke := false
		total, visible := 0.0, 0.0
		for k := s; k < n; k++ {
			if k > s && allowed(k) {
				if visible <= wl+eps {
					best = k
				} else {
					broke = true
					break
				}
			}
			w := l.width(&cells[k])
			total += w
			if cells[k].kind != cellSpace {
				visible = total
			}
		}
		if !broke && visible <= wl+eps {
			best = n
		}
		if best < 0 {
			if mode == BreakWord {
				w := 0.0
				k := s
				for k < n && (k == s || w+l.width(&cells[k]) <= wl+eps) {
					w += l.width(&cells[k])
					k++
				}
				best = k
			} else {
				k := s + 1
				for k < n && !allowed(k) {
					k++
				}
				best = k
			}
		}
		l.addLine(i+s, i+best, rtl)
		s = best
	}
}

func (l *layout) addLine(a, b int, rtl bool) {
	if len(l.ident) < len(l.cells) {
		if cap(l.sc.ident) >= len(l.cells) && l.reuse {
			l.ident = l.sc.ident[:len(l.cells)]
		} else {
			l.ident = make([]int, len(l.cells))
		}
		for k := range l.ident {
			l.ident[k] = k
		}
	}
	if len(l.visAll) < len(l.cells) {
		l.visAll = make([]int, len(l.cells))
	}
	li := lineInfo{rtl: rtl, cells: l.ident[a:b:b], visual: l.visAll[a:a:b]}
	for k := a; k < b; k++ {
		l.cells[k].line = len(l.lines)
	}
	l.lines = append(l.lines, li)
}

// place measures every line and positions the cells.
func (l *layout) place() {
	if l.vertical {
		l.placeVertical()
		return
	}
	o := l.o
	wl := o.WrappingLength
	for li := range l.lines {
		ln := &l.lines[li]
		if len(ln.cells) == 0 {
			ln.pitch, ln.asc = ln.emptySt.pitch, ln.emptySt.asc
			continue
		}
		ln.pitch, ln.asc = 0, 0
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
		nv := len(ln.cells)
		for nv > 0 && l.cells[ln.cells[nv-1]].kind == cellSpace {
			nv--
		}
		ln.nVisible = nv
		for _, ci := range ln.cells[:nv] {
			ln.adv += l.cells[ci].adv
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
	l.blockGeometry()
	for li := range l.lines {
		ln := &l.lines[li]
		slack := l.blockW - ln.adv
		ta := o.Alignment
		if ln.rtl {
			switch ta {
			case LineStart:
				ta = LineEnd
			case LineEnd:
				ta = LineStart
			}
		}
		ln.left = l.bx
		switch ta {
		case LineCenter:
			ln.left += slack / 2
		case LineEnd:
			ln.left += slack
		}
		ln.baseline = ln.top + ln.asc
		l.positionLine(ln)
	}
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func (l *layout) blockGeometry() {
	o := l.o
	nl := len(l.lines)
	for i := range l.lines {
		l.widest = maxf(l.widest, l.lines[i].adv)
		l.blockH += l.lines[i].pitch
	}
	l.blockW = l.widest
	if o.WrappingLength > 0 && o.Alignment != LineStart {
		l.blockW = o.WrappingLength
	}
	l.bx = o.Origin.X
	switch o.HorizontalAlignment {
	case AlignCenter:
		l.bx -= l.blockW / 2
	case AlignRight:
		l.bx -= l.blockW
	}
	l.by = o.Origin.Y
	switch o.VerticalAlignment {
	case AlignMiddle:
		l.by -= l.blockH / 2
	case AlignBottom:
		l.by -= l.blockH
	}
	acc := l.by
	if o.LayoutMode == HorizontalBottomTop {
		for i := nl - 1; i >= 0; i-- {
			l.lines[i].top = acc
			acc += l.lines[i].pitch
		}
		return
	}
	for i := 0; i < nl; i++ {
		l.lines[i].top = acc
		acc += l.lines[i].pitch
	}
}

// positionLine sets the x of every cell of a horizontal line, in the order the
// bidirectional algorithm (rules L1 and L2) displays them.
func (l *layout) positionLine(ln *lineInfo) {
	nv := ln.nVisible
	vis := append(l.sc.vis[:0], ln.cells[:nv]...)
	l.sc.vis = vis
	hasOdd := ln.rtl
	for _, ci := range vis {
		if l.cells[ci].level&1 == 1 {
			hasOdd = true
		}
	}
	if hasOdd {
		reorderCells(l.cells, vis)
	}
	pen := ln.left
	trail := ln.cells[nv:]
	for _, ci := range trail {
		l.cells[ci].trailing = true
	}
	trailW := 0.0
	for _, ci := range trail {
		trailW += l.cells[ci].adv
	}
	ln.visual = ln.visual[:0]
	if ln.rtl && trailW > 0 {
		p := ln.left - trailW
		for k := len(trail) - 1; k >= 0; k-- {
			c := &l.cells[trail[k]]
			c.x = p
			p += c.adv
			ln.visual = append(ln.visual, trail[k])
		}
	}
	lastVisible := -1
	for k := len(vis) - 1; k >= 0; k-- {
		if l.cells[vis[k]].kind != cellDropped {
			lastVisible = k
			break
		}
	}
	for k, ci := range vis {
		c := &l.cells[ci]
		c.x = pen
		w := c.adv
		if c.kind == cellSpace {
			w += ln.extraW
		}
		if c.kind != cellDropped && k != lastVisible {
			w += ln.extraC
		}
		c.advX = w
		pen += w
		ln.visual = append(ln.visual, ci)
	}
	if !ln.rtl {
		for _, ci := range trail {
			c := &l.cells[ci]
			c.x = pen
			c.advX = c.adv
			pen += c.adv
			ln.visual = append(ln.visual, ci)
		}
	} else {
		for _, ci := range trail {
			l.cells[ci].advX = l.cells[ci].adv
		}
	}
}

// reorderCells applies rule L2 to the cells listed in order: from the highest
// level down to the lowest odd level, reverse every run at or above it.
func reorderCells(cells []cell, order []int) {
	maxL, minOdd := uint8(0), uint8(255)
	for _, ci := range order {
		lv := cells[ci].level
		if lv > maxL {
			maxL = lv
		}
		if lv&1 == 1 && lv < minOdd {
			minOdd = lv
		}
	}
	for lv := maxL; lv >= minOdd && lv > 0; lv-- {
		for i := 0; i < len(order); {
			if cells[order[i]].level < lv {
				i++
				continue
			}
			j := i
			for j < len(order) && cells[order[j]].level >= lv {
				j++
			}
			for a, b := i, j-1; a < b; a, b = a+1, b-1 {
				order[a], order[b] = order[b], order[a]
			}
			i = j
		}
	}
}
