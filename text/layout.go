package text

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/oneimage"
)

// style is what a run of text looks like at one face: size, scale, shift.
type style struct {
	font  *Font
	face  *face
	px    float64 // size in pixels
	sx    float64 // design units to pixels, horizontally
	sy    float64 // and vertically
	shift float64 // baseline shift upward in pixels
	pitch float64 // line pitch of a line holding only this style
	asc   float64 // ascent inside the line box
	run   int     // index into Options.Runs, or -1
	attr  Attributes
}

type placedGlyph struct {
	gid  onefont.GlyphID
	face *face
	x, y float64 // offset from the cell's pen in pixels; y up
	adv  float64
	vadv float64
}

type cellKind uint8

const (
	cellText cellKind = iota
	cellSpace
	cellTab
	cellDropped
	cellNewline
)

type cell struct {
	start, end int
	r          rune
	st         *style
	kind       cellKind
	glyphs     []placedGlyph
	adv        float64 // horizontal advance
	advX       float64 // advance as placed, justification included
	advY       float64 // advance along the column as placed
	vadv       float64 // advance along a vertical column
	level      uint8
	// placement
	x, y float64
	line int
	// upright is set for cells that stand upright in a vertical mode.
	upright  bool
	trailing bool
}

type lineInfo struct {
	cells    []int // logical order
	visual   []int // left-to-right order, trailing spaces last (or first for rtl)
	rtl      bool  // paragraph direction
	pitch    float64
	asc      float64
	adv      float64
	extraW   float64 // justification per space
	extraC   float64 // and per cluster
	left     float64
	top      float64
	baseline float64
	nVisible int // cells before trailing spaces
	emptyAt  int
	emptySt  *style
}

type layout struct {
	text  string
	o     *Options
	dpi   float64
	cells []cell
	lines []lineInfo
	// block geometry
	blockW, blockH float64
	widest         float64
	bx, by         float64
	vertical       bool
	styles         map[styleKey]*style
	paras          []paraInfo
	sc             *textScratch
	lastKey        styleKey // the style looked up last: text rarely changes style
	lastStyle      *style
	visAll         []int // backing array of the lines' visual orders
	reuse          bool  // the caller drops the layout after measuring: cells come from the scratch
	ident          []int // 0..n-1: every line's cell list is a window of it
}

// textScratch holds the buffers one layout needs while it is built. They are
// pooled: laying out again allocates only where the text outgrew them.
type textScratch struct {
	shaper onefont.Shaper
	run    onefont.Run
	seg    onefont.Segmenter
	gb     []int
	starts []int
	runes  []rune
	levels []onefont.BidiLevel
	groups []shapeGroup
	opp    []bool
	lbs    []onefont.LineBreak
	vis    []int
	cells  []cell
	slab   []placedGlyph
	ident  []int
}

var textScratchPool = sync.Pool{New: func() any { return new(textScratch) }}

type shapeGroup struct{ g0, g1, cluster int }

type styleKey struct {
	run  int
	face *face
}

func (o *Options) dpiValue() float64 {
	if o.DPI > 0 {
		return o.DPI
	}
	return 72
}

func (o *Options) spacing() float64 {
	if o.LineSpacing != 0 {
		return o.LineSpacing
	}
	return 1
}

func (o *Options) tabs() float64 {
	if o.TabWidth < 0 {
		return 0
	}
	if o.TabWidth != 0 {
		return o.TabWidth
	}
	return 4
}

func finite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

func (o *Options) validate(text string) error {
	if o == nil || o.Font == nil {
		return fmt.Errorf("%w: text: a font is required", oneimage.ErrOperation)
	}
	if len(text) > MaxTextBytes {
		return fmt.Errorf("%w: text of %d bytes", ErrLimit, len(text))
	}
	if len(o.Runs) > MaxRuns {
		return fmt.Errorf("%w: %d runs, at most %d", ErrLimit, len(o.Runs), MaxRuns)
	}
	if len(o.Fallback) > MaxFallbackFamilies {
		return fmt.Errorf("%w: %d fallback families, at most %d", ErrLimit, len(o.Fallback), MaxFallbackFamilies)
	}
	if !finite(o.Origin.X, o.Origin.Y, o.DPI, o.WrappingLength, o.LineSpacing, o.TabWidth) {
		return fmt.Errorf("text: option values must be finite")
	}
	if o.DPI < 0 || o.DPI > 1e5 {
		return fmt.Errorf("text: DPI %v out of range", o.DPI)
	}
	return nil
}

func (l *layout) styleFor(run int, fc *face, base *Font) *style {
	k := styleKey{run, fc}
	if l.lastStyle != nil && l.lastKey == k {
		return l.lastStyle
	}
	if s, ok := l.styles[k]; ok {
		l.lastKey, l.lastStyle = k, s
		return s
	}
	o := l.o
	size := base.size
	px := size * l.dpi / 72
	sx, sy := px/fc.upem, px/fc.upem
	st := &style{font: base, face: fc, px: px, run: run}
	pitch := px * o.spacing()
	if run >= 0 {
		st.attr = o.Runs[run].Attributes
	}
	switch st.attr {
	case AttrSuperscript:
		sx *= float64(fc.supX) / fc.upem
		sy *= float64(fc.supY) / fc.upem
		pitch *= float64(fc.supY) / fc.upem
		st.shift = float64(fc.supOff) * sy
	case AttrSubscript:
		sx *= float64(fc.subX) / fc.upem
		sy *= float64(fc.subY) / fc.upem
		pitch *= float64(fc.subY) / fc.upem
		st.shift = -float64(fc.subOff) * sy
	}
	st.sx, st.sy, st.pitch = sx, sy, pitch
	m := fc.metrics
	natural := float64(m.LineHeight) * sy
	st.asc = float64(m.Ascender)*sy - (natural-pitch)/2
	l.styles[k] = st
	l.lastKey, l.lastStyle = k, st
	return st
}

// isDropped reports the zero-width format characters layout leaves out:
// zero width space and joiners, direction marks, the word joiner, the byte
// order mark, the soft hyphen and the bidi embedding and isolate controls.
func isDropped(r rune) bool {
	switch {
	case r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2060 && r <= 0x2064, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return r == 0xFEFF || r == 0x00AD || r == 0x061C
}

func isLineBreakRune(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

func newLayout(text string, o *Options) (*layout, error) {
	return newLayoutScratch(text, o, false)
}

// newLayoutScratch builds the layout. With reuse set the caller reads the
// result and calls release; the layout's own arrays then come from the pool.
func newLayoutScratch(text string, o *Options, reuse bool) (*layout, error) {
	if err := o.validate(text); err != nil {
		return nil, err
	}
	l := &layout{text: text, o: o, dpi: o.dpiValue(), styles: map[styleKey]*style{}, vertical: o.LayoutMode.vertical(), reuse: reuse}
	l.sc = textScratchPool.Get().(*textScratch)
	err := l.build()
	if err == nil {
		if l.vertical {
			for i := range l.cells {
				l.uprightCell(&l.cells[i], !o.LayoutMode.mixed())
			}
		}
		l.wrap()
		l.place()
	}
	if err != nil || !reuse {
		l.sc.cells = nil
		textScratchPool.Put(l.sc)
		l.sc = nil
	}
	if err != nil {
		return nil, err
	}
	return l, nil
}

// release returns the scratch of a layout made with reuse; the layout must
// not be used afterwards.
func (l *layout) release() {
	if l.sc == nil {
		return
	}
	l.sc.cells = l.cells[:0]
	l.sc.ident = l.ident
	textScratchPool.Put(l.sc)
	l.sc = nil
}

// resolveRuns maps every rune to the last run covering it.
func resolveRuns(text string, runs []Run, starts []int) []int32 {
	out := make([]int32, len(starts))
	for i := range out {
		out[i] = -1
	}
	if len(runs) == 0 {
		return out
	}
	// next[i] is the first rune at or after i that no later run has claimed.
	next := make([]int32, len(starts)+1)
	for i := range next {
		next[i] = int32(i)
	}
	find := func(i int32) int32 {
		root := i
		for next[root] != root {
			root = next[root]
		}
		for next[i] != root {
			next[i], i = root, next[i]
		}
		return root
	}
	for ri := len(runs) - 1; ri >= 0; ri-- {
		r := runs[ri]
		a := sort.SearchInts(starts, r.Start)
		b := sort.SearchInts(starts, r.End)
		if r.End <= r.Start || a >= b {
			continue
		}
		for i := find(int32(a)); int(i) < b; i = find(i) {
			out[i] = int32(ri)
			next[i] = i + 1
		}
	}
	return out
}

func (l *layout) build() error {
	text, o := l.text, l.o
	sc := l.sc
	n := utf8.RuneCountInString(text)
	starts := slices.Grow(sc.starts[:0], n)
	runes := slices.Grow(sc.runes[:0], n)
	for i, r := range text {
		starts = append(starts, i)
		runes = append(runes, r)
	}
	sc.starts, sc.runes = starts, runes
	runOf := resolveRuns(text, o.Runs, starts)
	sc.gb = sc.seg.AppendGraphemeBreaks(sc.gb[:0], text)
	gb := sc.gb

	// Bidi levels per rune.
	levels := slices.Grow(sc.levels[:0], n)[:n]
	clear(levels)
	sc.levels = levels
	var bidi *onefont.Bidi
	if needBidi(runes, o.Direction) {
		bidi = onefont.ResolveBidi(text, bidiDir(o.Direction))
		copy(levels, bidi.Levels())
	}
	prev := onefont.BidiLevel(0)
	for i, lv := range levels {
		if lv == onefont.BidiRemoved {
			levels[i] = prev
		} else {
			prev = lv
		}
	}

	if l.reuse && cap(sc.cells) > n {
		l.cells = sc.cells[:0]
	} else {
		l.cells = make([]cell, 0, n+1)
	}
	l.sc.slab = l.sc.slab[:0]
	shaper, run := &sc.shaper, &sc.run
	script := ""

	// Clusters in logical order → cells.
	gi := 0   // rune index of the cluster start
	next := 0 // first rune whose byte offset is at or past the cluster end
	var lastFace *face
	type pend struct {
		a, b  int // rune index range of the segment
		st    *style
		level onefont.BidiLevel
	}
	var cur *pend
	flush := func() error {
		if cur == nil {
			return nil
		}
		p := cur
		cur = nil
		return l.shapeSegment(shaper, run, &script, runes, starts, p.a, p.b, p.st, p.level)
	}
	runStyle := func(ri int32) *Font {
		if ri >= 0 && o.Runs[ri].Font != nil {
			return o.Runs[ri].Font
		}
		return o.Font
	}
	for _, end := range gb {
		a := gi
		for next < n && starts[next] < end {
			next++
		}
		b := next
		if end >= len(text) {
			b = n
		}
		gi = b
		if a >= b {
			continue
		}
		r0 := runes[a]
		ri := runOf[a]
		base := runStyle(ri)
		fc := base.face
		switch {
		case isLineBreakRune(r0):
			if err := flush(); err != nil {
				return err
			}
			end2 := end
			if r0 == '\r' && b-a == 2 {
				end2 = end
			}
			l.cells = append(l.cells, cell{start: starts[a], end: end2, r: r0, kind: cellNewline, st: l.styleFor(int(ri), fc, base), level: uint8(levels[a])})
			continue
		case r0 == '\t':
			if err := flush(); err != nil {
				return err
			}
			if lastFace != nil && lastFace.f != nil && false {
				fc = lastFace
			}
			st := l.styleFor(int(ri), fc, base)
			sp := fc.glyph(' ')
			adv := float64(fc.font().Advance(sp)) * st.sx * o.tabs()
			l.cells = append(l.cells, cell{start: starts[a], end: starts[a] + 1, r: r0, kind: cellTab, st: st, adv: adv, vadv: st.pitch, level: uint8(levels[a])})
			continue
		case isDropped(r0):
			if err := flush(); err != nil {
				return err
			}
			l.cells = append(l.cells, cell{start: starts[a], end: end, r: r0, kind: cellDropped, st: l.styleFor(int(ri), fc, base), level: uint8(levels[a])})
			continue
		}
		if len(o.Fallback) > 0 && fc.glyph(r0) == 0 {
			for _, fam := range o.Fallback {
				if fam == nil {
					continue
				}
				cand := fam.pick(fc.style)
				if cand != nil && cand.glyph(r0) != 0 {
					fc = cand
					break
				}
			}
		}
		fnt := base
		if fc != base.face {
			fnt = &Font{family: base.family, face: fc, size: base.size}
		}
		st := l.styleFor(int(ri), fc, fnt)
		lastFace = fc
		if cur != nil && cur.st == st && cur.level == levels[a] && cur.b == a {
			cur.b = b
		} else {
			if err := flush(); err != nil {
				return err
			}
			cur = &pend{a, b, st, levels[a]}
		}
		// A cluster that ends in ZWNJ ends the shaping run.
		if runes[b-1] == 0x200C {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	_ = bidi
	if bidi != nil {
		l.assignParagraphs(bidi)
	}
	return nil
}

func bidiDir(d Direction) onefont.Direction {
	switch d {
	case DirectionLTR:
		return onefont.DirectionLTR
	case DirectionRTL:
		return onefont.DirectionRTL
	}
	return onefont.DirectionAuto
}

// needBidi reports whether running the bidirectional algorithm can change
// anything: plain left-to-right text without right-to-left capable characters
// skips it.
func needBidi(runes []rune, d Direction) bool {
	if d == DirectionRTL {
		return len(runes) > 0
	}
	for _, r := range runes {
		if r >= 0x590 {
			return true
		}
	}
	return false
}

type paraInfo struct{ start, end, level int }

func (l *layout) assignParagraphs(b *onefont.Bidi) {
	for _, p := range b.Paragraphs() {
		l.paras = append(l.paras, paraInfo{p.Start, p.End, int(p.Level)})
	}
}
