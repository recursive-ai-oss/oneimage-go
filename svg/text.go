package svg

import (
	"math"
	"slices"
	"strings"
	"sync"

	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/text"
)

// textStyle holds the inherited text properties.
type textStyle struct {
	families   []string
	weight     int
	italic     bool
	anchor     int // 0 start, 1 middle, 2 end
	letterSp   float64
	wordSp     float64
	letterPct  float64 // percent of the viewport width
	wordPct    float64
	rtl        bool
	vertical   bool
	dominant   string
	noKerning  bool
	upright    bool // glyph-orientation / text-orientation: upright
	xmlPreserv bool
	noAA       bool    // text-rendering: optimizeSpeed draws without anti-aliasing
	stretch    float64 // font-stretch as a percentage of normal width
	oblique    float64 // slant of an oblique font-style in degrees; 0 for none
	noOptical  bool    // font-optical-sizing: none
	variations []text.Variation
	// features are the OpenType features asked for by font-variant,
	// font-feature-settings and font-kerning, in the order they apply.
	features []text.Feature
	// the per-property parts, so a later declaration replaces only its own
	capsFeats, ligaFeats, numFeats, posFeats, setFeats []text.Feature
}

// letterSpacing and wordSpacing are the spacing in user units, a percentage
// being of the viewport width.
func (t *textStyle) letterSpacing(vp [2]float64) float64 { return t.letterSp + t.letterPct/100*vp[0] }
func (t *textStyle) wordSpacing(vp [2]float64) float64   { return t.wordSp + t.wordPct/100*vp[0] }

func defaultTextStyle() textStyle {
	return textStyle{families: []string{"serif"}, weight: 400, stretch: 100}
}

// splitFamilies reads a font-family list: comma separated names, optionally quoted.
func splitFamilies(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		p := strings.TrimSpace(part)
		if len(p) >= 2 && (p[0] == '\'' || p[0] == '"') && p[len(p)-1] == p[0] {
			p = p[1 : len(p)-1]
		}
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (r *renderer) resolveTextStyle(n *node, parent *style, s *style) {
	t := &s.textProps
	if v, ok := n.get("font-family"); ok {
		if f := splitFamilies(v); len(f) > 0 {
			t.families = f
		}
	}
	if v, ok := n.get("font-weight"); ok {
		switch k := keyword(v); k {
		case "bold":
			t.weight = 700
		case "bolder":
			// CSS Fonts 4 section 2.2: relative to the inherited weight.
			switch w := t.weight; {
			case w < 350:
				t.weight = 400
			case w < 550:
				t.weight = 700
			default:
				t.weight = 900
			}
		case "lighter":
			switch w := t.weight; {
			case w < 100:
			case w < 550:
				t.weight = 100
			case w < 750:
				t.weight = 400
			default:
				t.weight = 700
			}
		case "normal":
			t.weight = 400
		default:
			if f, ok := parseNumber(k); ok && f >= 1 && f <= 1000 {
				t.weight = int(f)
			}
		}
	}
	if v, ok := n.get("font-style"); ok {
		switch k := keyword(v); {
		case k == "italic":
			t.italic, t.oblique = true, 0
		case k == "normal":
			t.italic, t.oblique = false, 0
		case k == "oblique" || strings.HasPrefix(k, "oblique "):
			// CSS Fonts 4 section 2.3: oblique takes an optional angle, 14deg by default.
			t.italic, t.oblique = true, 14
			if f := strings.Fields(k); len(f) == 2 {
				if a, ok := parseAngle(f[1]); ok && a >= -90 && a <= 90 {
					t.oblique = a
				}
			}
		}
	}
	r.resolveTextVariations(n, t)
	if v, ok := n.get("text-anchor"); ok {
		switch keyword(v) {
		case "start":
			t.anchor = 0
		case "middle":
			t.anchor = 1
		case "end":
			t.anchor = 2
		}
	}
	spacing := func(name string, dst, pct *float64) {
		if v, ok := n.get(name); ok {
			if keyword(v) == "normal" {
				*dst, *pct = 0, 0
			} else if l, ok := parseLength(v); ok {
				// A percentage is of the viewport width, resolved at layout.
				*dst, *pct = 0, 0
				switch l.unit {
				case unitPct:
					*pct = l.v
				case unitEm:
					*dst = l.v * s.fontSize
				case unitEx:
					*dst = l.v * s.fontSize / 2
				default:
					*dst = l.v
				}
			}
		}
	}
	spacing("letter-spacing", &t.letterSp, &t.letterPct)
	spacing("word-spacing", &t.wordSp, &t.wordPct)
	if v, ok := n.get("kerning"); ok {
		// SVG 1.1 section 10.7: kerning="0" turns pair kerning off.
		if l, ok := parseLength(v); ok && l.v == 0 {
			t.noKerning = true
		}
	}
	if v, ok := n.get("direction"); ok {
		t.rtl = keyword(v) == "rtl"
	}
	// writing-mode applies to the text element only (SVG 1.1 section 10.7.2).
	wmv, wmok := "", false
	if n.name == "text" {
		for e := n; e != nil && !wmok; e = e.parent {
			wmv, wmok = e.get("writing-mode")
		}
	}
	if v, ok := wmv, wmok; ok {
		switch keyword(v) {
		case "tb", "tb-rl", "vertical-rl", "vertical-lr":
			t.vertical = true
		case "lr", "lr-tb", "rl", "rl-tb", "horizontal-tb":
			t.vertical = false
			t.rtl = t.rtl || keyword(v) == "rl" || keyword(v) == "rl-tb"
		}
	}
	if v, ok := n.get("dominant-baseline"); ok {
		// inherit and no-change keep the parent's baseline.
		if k := keyword(v); k != "inherit" && k != "no-change" {
			t.dominant = k
		}
	}
	if v, ok := n.get("font-kerning"); ok {
		t.noKerning = keyword(v) == "none"
	}
	// text-rendering on a tspan is ignored: it is the text element's property.
	if v, ok := n.get("text-rendering"); ok && keyword(v) != "inherit" && n.name != "tspan" {
		t.noAA = keyword(v) == "optimizespeed"
	}
	r.resolveTextFeatures(n, t)
	if v, ok := n.get("text-orientation"); ok {
		t.upright = keyword(v) == "upright"
	}
	if v, ok := n.get("xml:space"); ok {
		t.xmlPreserv = keyword(v) == "preserve"
	}
}

// faceEnt is one loaded face and what CSS font matching needs to know of it.
type faceEnt struct {
	proto  *text.Font // the face at a nominal size; WithSize makes the sized fonts
	weight int
	italic bool
	name   string // family name
}

func (e faceEnt) sized(size float64) (*text.Font, error) { return e.proto.WithSize(size) }

// fontSet is the fonts of a document, loaded once on first use.
type fontSet struct {
	byName map[string][]faceEnt
	names  []string // family names in load order
	first  []faceEnt
}

type fontHolder struct {
	once    sync.Once
	fs      *fontSet
	mu      sync.Mutex
	designs map[fontKey]*text.Font
}

// protoFonts lists one nominal-size font per face of the families, in family
// and style order.
func protoFonts(fams []*text.FontFamily) []*text.Font {
	var out []*text.Font
	for _, f := range fams {
		for _, st := range f.Styles() {
			if fo, err := f.Font(12, st); err == nil {
				out = append(out, fo)
			}
		}
	}
	return out
}

func (c *config) fontSet() *fontSet {
	c.fh.once.Do(func() {
		c.fh.designs = map[fontKey]*text.Font{}
		fs := &fontSet{byName: map[string][]faceEnt{}}
		// Every font file gets a collection of its own: faces of one family
		// that differ only in weight would otherwise share a style slot.
		var sources [][]*text.Font
		for _, data := range c.fonts {
			coll := text.NewFontCollection()
			fl, err := coll.AddCollection(data)
			if err != nil {
				continue
			}
			sources = append(sources, protoFonts(fl))
		}
		sources = append(sources, c.collFonts...)
		for _, fl := range sources {
			for _, fo := range fl {
				e := faceEnt{proto: fo, weight: fo.Weight(), italic: fo.IsItalic(), name: fo.Family().Name()}
				k := asciiLower(e.name)
				if len(fs.byName[k]) == 0 {
					fs.names = append(fs.names, k)
				}
				fs.byName[k] = append(fs.byName[k], e)
				fs.first = append(fs.first, e)
			}
		}
		c.fh.fs = fs
	})
	return c.fh.fs
}

// pickFace chooses the face of a family for a weight and slant (CSS Fonts 3
// section 5.2: slant first, then the nearest weight in the search order).
func pickFace(faces []faceEnt, weight int, italic bool) faceEnt {
	best := faces[0]
	bestScore := 1 << 30
	for _, e := range faces {
		score := 0
		if e.italic != italic {
			score += 100000
		}
		d := e.weight - weight
		switch {
		case weight == 400 && e.weight == 500, weight == 500 && e.weight == 400:
			score += 1
		case weight <= 500 && d > 0:
			score += 2000 + d
		case weight > 500 && d < 0:
			score += 2000 - d
		default:
			score += max(d, -d)
		}
		if score < bestScore {
			best, bestScore = e, score
		}
	}
	return best
}

// variableFont sets a variable font to the design the style asks for. The
// designs are kept: a document uses a handful, and every glyph asks again.
func (r *renderer) variableFont(fo *text.Font, ts *textStyle, size float64) *text.Font {
	axes := fo.Axes()
	if len(axes) == 0 {
		return fo
	}
	vars := ts.designFor(axes, size)
	key := fontKey{fo.Family(), fo.Style(), size, variationKey(vars)}
	r.cfg.fh.mu.Lock()
	defer r.cfg.fh.mu.Unlock()
	if v, ok := r.cfg.fh.designs[key]; ok {
		return v
	}
	vf, err := fo.WithVariations(vars...)
	if err != nil {
		vf = fo
	}
	if len(r.cfg.fh.designs) >= 256 {
		clear(r.cfg.fh.designs)
	}
	r.cfg.fh.designs[key] = vf
	return vf
}

type fontKey struct {
	fam  *text.FontFamily
	st   text.FontStyle
	size float64
	vars string
}

// faceList returns the faces to try for a style at a size, in order: the
// document's families, then the fallback families, then any loaded font.
func (r *renderer) faceList(ts *textStyle, size float64) []*text.Font {
	fs := r.cfg.fontSet()
	var out []*text.Font
	seen := map[string]bool{}
	var addName func(name string, depth int)
	addName = func(name string, depth int) {
		k := asciiLower(strings.TrimSpace(name))
		if g, ok := r.cfg.generic[k]; ok && depth < 3 {
			for _, m := range g {
				addName(m, depth+1)
			}
			return
		}
		faces := fs.byName[k]
		if len(faces) == 0 || seen[k] {
			return
		}
		seen[k] = true
		e := pickFace(faces, ts.weight, ts.italic)
		if fo, err := e.sized(size); err == nil {
			out = append(out, r.variableFont(fo, ts, size))
		}
	}
	for _, name := range ts.families {
		addName(name, 0)
	}
	// A list none of whose families exists falls back to the default family,
	// serif (CSS Fonts 3 section 3.1), before the configured fallbacks.
	if len(out) == 0 {
		addName("serif", 0)
	}
	for _, name := range r.cfg.fallback {
		addName(name, 0)
	}
	// Last resort for characters no listed family has: every other loaded
	// family in load order.
	for _, k := range fs.names {
		addName(k, 3)
	}
	if len(out) == 0 && len(fs.first) > 0 {
		e := fs.first[0]
		if fo, err := e.sized(size); err == nil {
			out = append(out, fo)
		}
	}
	return out
}

// tchar is one character of a text element with the style it is drawn in.
type tchar struct {
	r      rune
	st     *style
	el     *node
	x, y   float64 // absolute position, NaN when none
	dx, dy float64
	rot    float64 // degrees; NaN when unset
	path   *node   // textPath element it sits in
	hidden bool
}

// glyphGroup is the outline of consecutive glyphs sharing a style.
type glyphGroup struct {
	st     *style
	path   geom.Path
	hidden bool
}

type textLayout struct {
	groups []glyphGroup
	// under and over are the decoration bars drawn before and after the
	// glyphs (CSS Text Decoration 3, section 3: underlines and overlines
	// first, then the text, then line-through). Each bar is painted whole,
	// fill and stroke, so it covers the glyph strokes it crosses.
	under, over []glyphGroup
	bbox        rect
	has         bool
	// cells are the em boxes of the clusters: the text's own bounding box
	// runs over the whole line height, not just the ink.
	cells geom.Path
	// colour are the clusters drawn from colour glyph data.
	colour []colourGlyph
}

func (g *glyphGroup) add(p geom.Path) {
	g.path.Verbs = append(g.path.Verbs, p.Verbs...)
	g.path.Pts = append(g.path.Pts, p.Pts...)
}

// textCollector walks the text element tree into characters.
type textCollector struct {
	r      *renderer
	chars  []tchar
	vp     [2]float64
	lastSp bool // the last collected character was a collapsible space
	err    error
}

type listSpec struct {
	el         *node
	start, end int
}

func (r *renderer) collectText(n *node, st *style, vp [2]float64) ([]tchar, map[*node]*style, error) {
	tc := &textCollector{r: r, vp: vp, lastSp: true}
	styles := map[*node]*style{n: st}
	var specs []listSpec
	type frame struct {
		n     *node
		st    *style
		i     int
		start int
		path  *node
	}
	stack := []frame{{n: n, st: st, start: 0}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i == 0 {
			f.start = len(tc.chars)
		}
		if f.i >= len(f.n.kids) {
			specs = append(specs, listSpec{f.n, f.start, len(tc.chars)})
			stack = stack[:len(stack)-1]
			continue
		}
		k := f.n.kids[f.i]
		f.i++
		if k.isText() {
			tc.addText(k.text, f.st, f.n, f.path)
			continue
		}
		r.rereadUsed(k)
		if k.ns != nsSVG || isDisplayNone(k) || !r.conditionsPass(k) {
			continue
		}
		if len(stack) > 256 {
			continue
		}
		switch k.name {
		case "tspan", "a", "textPath":
			ks := r.resolveStyle(k, f.st)
			p := f.path
			if k.name == "textPath" {
				p = k
			}
			styles[k] = ks
			stack = append(stack, frame{n: k, st: ks, path: p})
		case "tref":
			if t := r.lookupHref(k); t != nil && t.ns == nsSVG && svgElementNames[t.name] {
				ks := r.resolveStyle(k, f.st)
				start := len(tc.chars)
				tc.addText(t.textContent(), ks, k, f.path)
				specs = append(specs, listSpec{k, start, len(tc.chars)})
			}
		}
		if tc.err != nil {
			return nil, nil, tc.err
		}
	}
	// A trailing collapsible space is removed.
	if len(tc.chars) > 0 && tc.lastSp && tc.chars[len(tc.chars)-1].r == ' ' && !tc.chars[len(tc.chars)-1].st.textProps.xmlPreserv {
		tc.chars = tc.chars[:len(tc.chars)-1]
	}
	// Position lists: outer elements first, inner ones override.
	// (specs close inner elements first, so walk them backwards).
	for i := len(specs) - 1; i >= 0; i-- {
		r.applyLists(tc.chars, specs[i], st, vp)
	}
	return tc.chars, styles, tc.err
}

func (tc *textCollector) addText(s string, st *style, el *node, path *node) {
	preserve := st.textProps.xmlPreserv
	for _, ch := range s {
		if ch == '\r' {
			continue
		}
		if ch == '\n' || ch == '\t' {
			ch = ' '
		}
		if ch == ' ' && !preserve {
			if tc.lastSp {
				continue
			}
			tc.lastSp = true
		} else {
			// A preserved space still counts as the previous space for the
			// collapsing of the default-space text that follows.
			tc.lastSp = ch == ' '
		}
		if v := tc.r.budget.textChars.Add(1); v > int64(tc.r.lim.MaxTextCharacters) {
			tc.err = errLimit("text characters", v, int64(tc.r.lim.MaxTextCharacters))
			return
		}
		tc.chars = append(tc.chars, tchar{r: ch, st: st, el: el, x: math.NaN(), y: math.NaN(), rot: math.NaN(), path: path, hidden: st.hidden})
	}
}

func (r *renderer) applyLists(chars []tchar, sp listSpec, st *style, vp [2]float64) {
	n := sp.el
	lens := func(name string, axis byte) []float64 {
		v, ok := n.get(name)
		if !ok {
			return nil
		}
		var out []float64
		for _, f := range strings.Fields(strings.ReplaceAll(v, ",", " ")) {
			l, ok := parseLength(f)
			if !ok {
				out = append(out, math.NaN())
				continue
			}
			switch l.unit {
			case unitEm:
				out = append(out, l.v*st.fontSize)
			case unitEx:
				out = append(out, l.v*st.fontSize/2)
			default:
				out = append(out, lengthPx(l, axis, vp))
			}
		}
		return out
	}
	xs, ys, dxs, dys := lens("x", 'x'), lens("y", 'y'), lens("dx", 'x'), lens("dy", 'y')
	for i := sp.start; i < sp.end && i < len(chars); i++ {
		k := i - sp.start
		if k < len(xs) && !math.IsNaN(xs[k]) {
			chars[i].x = xs[k]
		}
		if k < len(ys) && !math.IsNaN(ys[k]) {
			chars[i].y = ys[k]
		}
		if k < len(dxs) && !math.IsNaN(dxs[k]) {
			chars[i].dx += dxs[k]
		}
		if k < len(dys) && !math.IsNaN(dys[k]) {
			chars[i].dy += dys[k]
		}
	}
	if v, ok := n.get("rotate"); ok {
		var rs []float64
		for _, f := range strings.Fields(strings.ReplaceAll(v, ",", " ")) {
			a, ok := parseAngle(f)
			if !ok {
				a = 0
			}
			rs = append(rs, a)
		}
		if len(rs) > 0 {
			for i := sp.start; i < sp.end && i < len(chars); i++ {
				k := min(i-sp.start, len(rs)-1)
				chars[i].rot = rs[k]
			}
		}
	}
}

// glyphPath converts a text-package outline to the drawing engine's path.
func glyphPath(p interface{ SVG() string }) (geom.Path, bool) {
	g, err := geom.ParseSVG(p.SVG())
	if err != nil {
		return geom.Path{}, false
	}
	return g, true
}

// placed is a shaped cluster ready to be positioned.
type placed struct {
	ch       int // index of the first character
	adv      float64
	outline  geom.Path
	hasOut   bool
	x, y     float64 // pen position, filled by layout
	rot      float64
	vertical bool
	sideways bool
	xs       float64 // horizontal glyph scale from textLength; 0 means 1
	extra    float64 // advance added by textLength with lengthAdjust=spacing
	frame    mat     // the glyph's own frame in user space, set when it is emitted
	font     *text.Font
	upX, upY float64 // origin of an upright glyph in its column
	gids     []uint32
	str      string // the cluster's characters
	rtl      bool   // set in a right-to-left run
}

// sameFont reports whether two fonts are the same face at the same size, so
// text in both shapes as one run (ligatures and kerning reach across the
// boundary of two tspans).
func sameFont(a, b *text.Font) bool {
	if a == b {
		return true
	}
	return a != nil && b != nil && a.Family() == b.Family() && a.Style() == b.Style() && a.Size() == b.Size()
}

// sameShaping reports whether two styles ask for the same shaping.
func sameShaping(a, b *textStyle) bool {
	if a.noKerning != b.noKerning || variationKey(a.variations) != variationKey(b.variations) || a.weight != b.weight || a.stretch != b.stretch || a.italic != b.italic || a.oblique != b.oblique || a.letterSp != b.letterSp || a.letterPct != b.letterPct || len(a.features) != len(b.features) {
		return false
	}
	for i := range a.features {
		if a.features[i] != b.features[i] {
			return false
		}
	}
	return true
}

// uprightChar reports whether a character of vertical text stands upright.
func uprightChar(c *tchar) bool {
	return c.st.textProps.upright || text.IsUpright(c.r)
}

// textSpacing is the letter-spacing after a cluster. A letter of a cursive
// script takes none (CSS Text 3, 4.2, cursive tracking: spacing would pull the
// joined letters apart); the space between two words still does.
func textSpacing(it *placed, cs []tchar, vp [2]float64) float64 {
	c := &cs[it.ch]
	ls := c.st.textProps.letterSpacing(vp)
	if ls == 0 {
		return 0
	}
	if isCursiveRune(c.r) {
		return 0
	}
	return ls
}

// isCursiveRune reports whether r belongs to a script whose letters join:
// Arabic, Syriac, N'Ko, Mandaic and Mongolian. Combining marks and joiners
// of the blocks count.
func isCursiveRune(r rune) bool {
	switch {
	case r >= 0x0600 && r <= 0x06FF, r >= 0x0700 && r <= 0x074F, r >= 0x0750 && r <= 0x077F,
		r >= 0x07C0 && r <= 0x07FF, r >= 0x0840 && r <= 0x085F, r >= 0x0860 && r <= 0x086F,
		r >= 0x08A0 && r <= 0x08FF, r >= 0x1800 && r <= 0x18AF, r >= 0xFB50 && r <= 0xFDFF,
		r >= 0xFE70 && r <= 0xFEFF, r == 0x200D:
		return true
	}
	return false
}

func isSpaceRune(r rune) bool { return r == ' ' || r == 0xA0 }

// layoutText lays the characters out in the user space of the text element.
func (r *renderer) layoutText(n *node, st *style, vp [2]float64) (*textLayout, error) {
	chars, styles, err := r.collectText(n, st, vp)
	if err != nil || len(chars) == 0 {
		return nil, err
	}
	// A chunk starts at every character with an absolute x or y position
	// (SVG 1.1 section 10.5) and wherever the text path changes.
	var chunks [][2]int
	startI := 0
	for i := range chars {
		abs := !math.IsNaN(chars[i].x) || !math.IsNaN(chars[i].y)
		if i > startI && (abs || chars[i].path != chars[i-1].path) {
			chunks = append(chunks, [2]int{startI, i})
			startI = i
		}
	}
	chunks = append(chunks, [2]int{startI, len(chars)})
	lay := &textLayout{}
	r.lineAbove, r.lineBelow = r.textLineExtent(chars)
	curX, curY := 0.0, 0.0
	var pathCache = map[*node]*pathSampler{}
	for _, ck := range chunks {
		cs := chars[ck[0]:ck[1]]
		if !math.IsNaN(cs[0].x) {
			curX = cs[0].x
		}
		if !math.IsNaN(cs[0].y) {
			curY = cs[0].y
		}
		vert := cs[0].st.textProps.vertical
		items, err := r.shapeChunk(cs)
		if err != nil {
			return nil, err
		}
		r.adjustTextLength(items, cs, vert, vp)
		// The current text position moves with every cluster; dx and dy shift
		// it for good (SVG 1.1 section 10.5). The first character's offset
		// moves the chunk's origin, so it stays with the chunk when
		// reordering puts another character first.
		cx, cy := curX+cs[0].dx, curY+cs[0].dy
		o0 := cx
		if vert {
			o0 = cy
		}
		// dx and dy move a character and every later one in logical order
		// (SVG 2, text layout algorithm, adjust positions), so each cluster
		// sits at its own place in the run plus the sum of the offsets up to
		// its first character; in a right-to-left run that is not the order
		// the clusters are drawn in.
		cumX, cumY := make([]float64, len(cs)), make([]float64, len(cs))
		sx, sy := 0.0, 0.0
		for i := range cs {
			sx += cs[i].dx
			sy += cs[i].dy
			cumX[i], cumY[i] = sx, sy
		}
		nx, ny := curX, curY
		lo, hi := math.Inf(1), math.Inf(-1)
		for i := range items {
			it := &items[i]
			c := &cs[it.ch]
			ts := &c.st.textProps
			space := textSpacing(it, cs, vp)
			if isSpaceRune(c.r) {
				space += ts.wordSpacing(vp)
			}
			// Spacing added to a right-to-left run lies on the left of each
			// letter, so the letter moves right by it.
			pre := 0.0
			if it.rtl {
				pre = space + it.extra
			}
			if vert {
				it.x, it.y = nx+cumX[it.ch], ny+pre+cumY[it.ch]
			} else {
				it.x, it.y = nx+pre+cumX[it.ch], ny+cumY[it.ch]
			}
			it.rot = c.rot
			a := it.adv + space + it.extra
			p := it.x
			if vert {
				p = it.y
			}
			end := p + it.adv + it.extra
			if it.rtl {
				end = p + it.adv
			}
			lo, hi = math.Min(lo, p), math.Max(hi, end)
			if vert {
				ny += a
			} else {
				nx += a
			}
		}
		cx, cy = nx+sx, ny+sy
		// text-anchor moves the chunk by its extent: from the leftmost glyph
		// start to the rightmost glyph end, the spacing after the last
		// cluster not counted. So a chunk whose later characters reach back
		// past its origin starts at the anchor with its leftmost glyph, as the
		// reference renders show.
		shift := 0.0
		if len(items) > 0 {
			switch cs[0].st.textProps.anchor {
			case 0:
				shift = o0 - lo
			case 1:
				shift = o0 - (lo+hi)/2
			case 2:
				shift = o0 - hi
			}
		}
		pen := hi - o0
		if vert {
			curX, curY = cx, cy+shift
		} else {
			curX, curY = cx+shift, cy
		}
		if cs[0].path != nil {
			ps := r.pathSampler(cs[0].path, pathCache)
			r.placeOnPath(lay, items, cs, ps, shift, pen)
		} else {
			for i := range items {
				it := &items[i]
				if vert {
					it.y += shift
				} else {
					it.x += shift
				}
				r.emitGlyph(lay, it, cs, geom.Matrix{1, 0, 0, 1, it.x, it.y})
			}
		}
		r.emitDecorations(lay, items, cs, styles, vert)
	}
	if x0, y0, x1, y1, ok := lay.cells.Bounds(); ok {
		lay.bbox, lay.has = rect{x0, y0, x1, y1}, true
	}
	return lay, nil
}

// shapeChunk shapes the characters of one chunk, run by run, and returns the
// clusters in visual order with their advances.
func (r *renderer) shapeChunk(cs []tchar) ([]placed, error) {
	var sb strings.Builder
	offs := make([]int, len(cs)+1)
	for i, c := range cs {
		offs[i] = sb.Len()
		sb.WriteRune(c.r)
	}
	offs[len(cs)] = sb.Len()
	whole := sb.String()
	dir := text.DirectionLTR
	if cs[0].st.textProps.rtl {
		dir = text.DirectionRTL
	}
	vert := cs[0].st.textProps.vertical
	// Bidirectional order applies in a column too (CSS Writing Modes 3, 2.4):
	// an Arabic or Hebrew run lies sideways and reads from the bottom up.
	levels, _ := text.BidiLevels(whole, dir)
	charLevel := func(i int) uint8 {
		if levels == nil {
			return 0
		}
		// BidiLevels gives one level per character, not per byte. A
		// character that rule X9 removes (0xFF) takes its neighbour's level,
		// so a joiner stays in the run it joins.
		for ; i >= 0; i-- {
			if i < len(levels) && levels[i] != 0xFF {
				return levels[i]
			}
		}
		return 0
	}
	// split into runs of equal style, font and bidi level
	type run struct {
		a, b  int
		font  *text.Font
		level uint8
		items []placed
		// upright marks a run of vertical text whose characters stand
		// upright in the column; the others lie sideways and shape as
		// horizontal text, kerning included (CSS Writing Modes 3, 5.1).
		upright bool
	}
	var runs []*run
	faceCache := map[*style][]*text.Font{}
	fontOf := func(i int) *text.Font {
		st := cs[i].st
		fl, ok := faceCache[st]
		if !ok {
			size := st.fontSize
			if !(size > 0) || size > 1e5 {
				faceCache[st] = nil
				return nil
			}
			fl = r.faceList(&st.textProps, size)
			faceCache[st] = fl
		}
		for _, f := range fl {
			if f.HasGlyph(cs[i].r) || cs[i].r == ' ' && len(fl) > 0 && f == fl[0] {
				return f
			}
		}
		if len(fl) > 0 {
			return fl[0]
		}
		return nil
	}
	for i := 0; i < len(cs); {
		f := fontOf(i)
		j := i + 1
		lv := charLevel(i)
		up := vert && uprightChar(&cs[i])
		for j < len(cs) && sameFont(fontOf(j), f) && sameShaping(&cs[j].st.textProps, &cs[i].st.textProps) && charLevel(j) == lv && (!vert || uprightChar(&cs[j]) == up) {
			j++
		}
		runs = append(runs, &run{a: i, b: j, font: f, level: lv, upright: up})
		i = j
	}
	for _, rn := range runs {
		if rn.font == nil {
			// no font: characters take no space
			continue
		}
		ts := &cs[rn.a].st.textProps
		so := text.ShapeOptions{Vertical: vert && rn.upright, Features: ts.features}
		if ts.noKerning {
			so.Kerning = text.KerningNone
		}
		sub := whole[offs[rn.a]:offs[rn.b]]
		cl, err := text.ShapeRun(sub, rn.font, rn.level%2 == 1, so)
		if err != nil {
			continue
		}
		for _, c := range cl {
			// character index of the cluster start
			byteOff := offs[rn.a] + c.Start
			ci := rn.a
			for ci < rn.b && offs[ci+1] <= byteOff {
				ci++
			}
			p := placed{ch: ci, adv: c.Advance, vertical: vert, font: rn.font, gids: c.GlyphIDs(), str: sub[c.Start : c.Start+c.Length], rtl: rn.level%2 == 1}
			if vert {
				p.adv = c.Advance
				if rn.upright {
					p.adv = c.VerticalAdvance
					if m := rn.font.Metrics(); len(rn.font.Table("vmtx")) == 0 && m.UnitsPerEm > 0 {
						// Without vertical metrics a column steps by the height of the
						// line box, ascender to descender; the font's line gap is the
						// space between lines, not between the characters of a column.
						p.adv = c.VerticalAdvance - float64(m.LineGap)*rn.font.Size()/float64(m.UnitsPerEm)*float64(len(p.gids))
					}
					p.upX, p.upY = c.UprightOrigin()
					// The pen sits where the em square, centred in the
					// ascender-to-descender box, has its top, whatever vmtx,
					// VORG or the default say (as the reference places it).
					dy := 0.0
					if m := rn.font.Metrics(); m.UnitsPerEm > 0 {
						u := float64(m.UnitsPerEm)
						dy = float64(m.Ascender+m.Descender)/2*rn.font.Size()/u + rn.font.Size()/2 - p.upY
						p.upY += dy
					}
					if o, err := c.UprightOutline(); err == nil {
						p.outline, p.hasOut = glyphPath(o)
						p.outline = p.outline.Transform(geom.Matrix(translate(0, dy)))
					}
				} else if o, err := c.Outline(); err == nil {
					p.outline, p.hasOut = glyphPath(o)
					p.sideways = true
				}
			} else if o, err := c.Outline(); err == nil {
				p.outline, p.hasOut = glyphPath(o)
			}
			rn.items = append(rn.items, p)
		}
	}
	// Pair kerning reaches across the boundary of two runs in different
	// fonts: the last cluster of the earlier run takes the pair's adjustment
	// as its own font gives it.
	if !vert {
		for k := 0; k+1 < len(runs); k++ {
			a, b := runs[k], runs[k+1]
			if a.font == nil || b.font == nil || len(a.items) == 0 || a.level != b.level || a.level%2 == 1 {
				continue
			}
			ts := &cs[a.a].st.textProps
			if ts.noKerning || cs[a.b-1].r == ' ' || cs[b.a].r == ' ' {
				continue
			}
			last := &a.items[len(a.items)-1]
			if last.ch != a.b-1 {
				continue
			}
			pair := string(cs[a.b-1].r) + string(cs[b.a].r)
			two, err1 := text.ShapeRun(pair, a.font, false, text.ShapeOptions{Features: ts.features})
			one, err2 := text.ShapeRun(string(cs[a.b-1].r), a.font, false, text.ShapeOptions{Features: ts.features})
			if err1 != nil || err2 != nil || len(two) != 2 || len(one) != 1 {
				continue
			}
			last.adv += two[0].Advance - one[0].Advance
		}
	}
	// visual order of the runs by level (reverse odd-level sequences)
	var items []placed
	if levels == nil {
		for _, rn := range runs {
			items = append(items, rn.items...)
		}
	} else {
		lv := make([]uint8, len(runs))
		for i, rn := range runs {
			lv[i] = rn.level
		}
		for _, idx := range text.VisualOrder(lv) {
			rn := runs[idx]
			if rn.level%2 == 1 {
				for k := len(rn.items) - 1; k >= 0; k-- {
					items = append(items, rn.items[k])
				}
			} else {
				items = append(items, rn.items...)
			}
		}
	}
	return items, nil
}

// baselineShift is how far the glyph baseline moves up (positive) for the
// baseline-shift, dominant-baseline and alignment-baseline properties.
func (r *renderer) baselineShift(c *tchar, f *text.Font) float64 {
	shift := r.plainShift(c, f)
	if k := alignedKeyword(c); k != "" && f != nil {
		// CSS Inline 3, baseline-shift: top, center and bottom align the
		// inline box with the line box. The text element is one line.
		m := f.Metrics()
		u := float64(max(m.UnitsPerEm, 1))
		size := c.st.fontSize
		asc, desc := float64(m.Ascender)/u*size, -float64(m.Descender)/u*size
		switch k {
		case "top":
			return r.lineAbove - asc
		case "bottom":
			return desc - r.lineBelow
		default:
			return (r.lineAbove-r.lineBelow)/2 - (asc-desc)/2
		}
	}
	return shift
}

// alignedKeyword is the top, center or bottom baseline-shift keyword in
// force for a character, or "" when it has none.
func alignedKeyword(c *tchar) string {
	for e := c.el; e != nil && e.name != "text"; e = e.parent {
		if v, ok := e.get("baseline-shift"); ok {
			switch k := keyword(v); k {
			case "top", "center", "bottom":
				return k
			}
		}
	}
	return ""
}

// textLineExtent is how far the text element's line box reaches above and
// below the baseline: the union of every inline box at its own size, shifted
// as its baseline-shift says. Boxes aligned to the line itself count
// unshifted, so a tall one defines the line.
func (r *renderer) textLineExtent(chars []tchar) (above, below float64) {
	any := false
	for i := range chars {
		if alignedKeyword(&chars[i]) != "" {
			any = true
			break
		}
	}
	if !any {
		return 0, 0
	}
	for i := range chars {
		c := &chars[i]
		fl := r.faceList(&c.st.textProps, math.Max(c.st.fontSize, 0.001))
		if len(fl) == 0 {
			continue
		}
		m := fl[0].Metrics()
		u := float64(max(m.UnitsPerEm, 1))
		s := 0.0
		if alignedKeyword(c) == "" {
			s = r.plainShift(c, fl[0])
		}
		above = math.Max(above, float64(m.Ascender)/u*c.st.fontSize+s)
		below = math.Max(below, -float64(m.Descender)/u*c.st.fontSize-s)
	}
	return above, below
}

// plainShift is the baseline shift without the line-aligned keywords.
func (r *renderer) plainShift(c *tchar, f *text.Font) float64 {
	size := c.st.fontSize
	shift := 0.0
	if c.el != nil {
		for e := c.el; e != nil && e.name != "text"; e = e.parent {
			if v, ok := e.get("baseline-shift"); ok {
				switch k := keyword(v); k {
				case "sub":
					if f != nil {
						shift -= f.SubscriptDrop()
					} else {
						shift -= size * 0.2
					}
				case "super":
					if f != nil {
						shift += f.SuperscriptRaise()
					} else {
						shift += size * 0.4
					}
				case "baseline":
				default:
					if l, ok := parseLength(k); ok {
						if l.unit == unitPct {
							shift += size * l.v / 100
						} else if l.unit == unitEm {
							shift += l.v * size
						} else {
							shift += l.v
						}
					}
				}
			}
		}
	}
	if f != nil {
		m := f.Metrics()
		u := float64(max(m.UnitsPerEm, 1))
		asc, desc := float64(m.Ascender)/u*size, float64(m.Descender)/u*size
		base := ""
		if c.el != nil {
			// alignment-baseline is not inherited, except by an explicit inherit.
			for e := c.el; e != nil; e = e.parent {
				v, ok := e.get("alignment-baseline")
				if !ok {
					break
				}
				if base = keyword(v); base != "inherit" {
					break
				}
				base = ""
			}
		}
		if base == "" || base == "auto" || base == "baseline" {
			base = c.st.textProps.dominant
		}
		switch base {
		case "middle":
			shift -= float64(m.XHeight) / u * size / 2
		case "central":
			shift -= (asc + desc) / 2
		case "hanging":
			shift -= asc * 0.8
		case "text-before-edge", "before-edge", "text-top":
			shift -= asc
		case "text-after-edge", "after-edge", "text-bottom", "ideographic":
			shift -= desc
		case "mathematical":
			shift -= asc * 0.5
		}
	}
	return shift
}

// vertMid is how far the middle of a font's line box lies above the baseline.
func vertMid(f *text.Font, size float64) float64 {
	if f == nil {
		return 0
	}
	fm := f.Metrics()
	return float64(fm.Ascender+fm.Descender) / float64(max(fm.UnitsPerEm, 1)) * size / 2
}

func (r *renderer) emitGlyph(lay *textLayout, it *placed, cs []tchar, m geom.Matrix) {
	c := &cs[it.ch]
	f := it.font
	if f == nil {
		if fl := r.faceList(&c.st.textProps, math.Max(c.st.fontSize, 0.001)); len(fl) > 0 {
			f = fl[0]
		}
	}
	vert := it.vertical
	// plain is the glyph's frame without the textLength stretch: decorations
	// follow it, and their length is the (already stretched) advance.
	plain := mat(m)
	mm := plain
	if it.xs != 0 && it.xs != 1 {
		// The glyphs stretch along the text direction: across the page on a
		// line, down it in a column.
		if vert {
			mm = mm.mul(scaleM(1, it.xs))
		} else {
			mm = mm.mul(scaleM(it.xs, 1))
		}
	}
	shiftY := r.baselineShift(c, f)
	if vert {
		if it.sideways {
			// Sideways glyphs turn clockwise; the line box is centred on the pen's x.
			mm = mm.mul(mat{0, 1, -1, 0, 0, 0}).mul(translate(0, vertMid(f, c.st.fontSize)))
		}
	} else {
		mm = mm.mul(translate(0, -shiftY))
		plain = plain.mul(translate(0, -shiftY))
	}
	if !math.IsNaN(c.rot) && c.rot != 0 {
		a := c.rot * math.Pi / 180
		rot := mat{math.Cos(a), math.Sin(a), -math.Sin(a), math.Cos(a), 0, 0}
		mm = translate(mm[4], mm[5]).mul(rot).mul(mat{mm[0], mm[1], mm[2], mm[3], 0, 0})
		plain = translate(plain[4], plain[5]).mul(rot).mul(mat{plain[0], plain[1], plain[2], plain[3], 0, 0})
	}
	it.frame = plain
	if it.font != nil {
		if kind, ok := r.colourOf(it.font, it.str, it.gids, c.st.fontSize); ok {
			// The frame of a colour glyph: the plain one on a line; in a
			// column the upright origin, or the quarter turn of a sideways glyph.
			cf := plain
			if vert {
				cf = mat(m)
				if it.sideways {
					cf = cf.mul(mat{0, 1, -1, 0, 0, 0}).mul(translate(0, vertMid(f, c.st.fontSize)))
				} else {
					cf = cf.mul(translate(it.upX, it.upY))
				}
			}
			adv := it.adv
			if vert && !it.sideways {
				adv = it.font.Advance([]rune(it.str)[0])
			}
			lay.colour = append(lay.colour, colourGlyph{kind: kind, frame: cf, font: it.font, gids: it.gids, str: it.str, c: c, adv: adv})
			it.hasOut = false
		}
	}
	if !vert && f != nil && it.adv > 0 {
		fm := f.Metrics()
		u := float64(max(fm.UnitsPerEm, 1))
		top, bot := -float64(fm.Ascender)/u*c.st.fontSize, -float64(fm.Descender)/u*c.st.fontSize
		var b geom.Builder
		b.MoveTo(0, top)
		b.LineTo(it.adv, top)
		b.LineTo(it.adv, bot)
		b.LineTo(0, bot)
		b.Close()
		if gp, err := b.Path(); err == nil {
			cell := gp.Transform(geom.Matrix(plain))
			lay.cells.Verbs = append(lay.cells.Verbs, cell.Verbs...)
			lay.cells.Pts = append(lay.cells.Pts, cell.Pts...)
		}
	}
	if !it.hasOut || len(it.outline.Verbs) == 0 {
		return
	}
	r.addGlyph(lay, c, it.outline.Transform(geom.Matrix(mm)))
}

func (r *renderer) addGlyph(lay *textLayout, c *tchar, p geom.Path) {
	if n := len(lay.groups); n == 0 || lay.groups[n-1].st != c.st || lay.groups[n-1].hidden != c.hidden {
		lay.groups = append(lay.groups, glyphGroup{st: c.st, hidden: c.hidden})
	}
	lay.groups[len(lay.groups)-1].add(p)
	if x0, y0, x1, y1, ok := p.Bounds(); ok {
		b := rect{x0, y0, x1, y1}
		if !lay.has {
			lay.bbox, lay.has = b, true
		} else {
			lay.bbox = lay.bbox.union(b)
		}
	}
}

// textContentElement reports whether n is part of a text element's content.
func textContentElement(n *node) bool {
	switch n.name {
	case "text", "tspan", "textPath", "a", "altGlyph":
		return true
	}
	return false
}

// addDecoration records one decoration bar as a group of its own, never merged
// with glyph outlines.
func (r *renderer) addDecoration(lay *textLayout, c *tchar, p geom.Path, above bool) {
	g := glyphGroup{st: c.st, hidden: c.hidden}
	g.add(p)
	if above {
		lay.over = append(lay.over, g)
	} else {
		lay.under = append(lay.under, g)
	}
	if x0, y0, x1, y1, ok := p.Bounds(); ok {
		b := rect{x0, y0, x1, y1}
		if !lay.has {
			lay.bbox, lay.has = b, true
		} else {
			lay.bbox = lay.bbox.union(b)
		}
	}
}

// emitDecorations draws underline, overline and line-through for the
// characters whose element or ancestors ask for them (CSS Text Decoration 3).
// A run of clusters on one straight baseline gets one bar; a cluster that was
// moved off the line by dy or rotated gets a bar of its own, drawn in its own
// frame.
func (r *renderer) emitDecorations(lay *textLayout, items []placed, cs []tchar, styles map[*node]*style, vert bool) {
	if vert || len(items) == 0 {
		return
	}
	type deco struct {
		kind byte
		el   *node
	}
	decosOf := func(c *tchar) []deco {
		var kinds []deco
		for e := c.el; e != nil && e.name != "svg"; e = e.parent {
			// Decorations travel down the box tree, and display: contents
			// makes no box, so what it declares reaches no one (CSS Text
			// Decoration 3, section 2).
			if d, _ := e.get("display"); keyword(d) == "contents" {
				continue
			}
			if v, ok := e.get("text-decoration"); ok {
				// The decorating box is the text content element that carries
				// the property; set on a container outside the text, the text
				// element itself is the box (CSS Text Decoration 3, section 2).
				box := e
				if !textContentElement(e) {
					for t := c.el; t != nil; t = t.parent {
						if t.name == "text" {
							box = t
						}
					}
				}
				for _, w := range strings.Fields(keyword(v)) {
					switch w {
					case "underline":
						kinds = append(kinds, deco{'u', box})
					case "overline":
						kinds = append(kinds, deco{'o', box})
					case "line-through":
						kinds = append(kinds, deco{'l', box})
					}
				}
				break
			}
		}
		return kinds
	}
	// onLine reports whether b continues the straight baseline of a.
	onLine := func(a, b *placed) bool {
		fa, fb := a.frame, b.frame
		for k := 0; k < 4; k++ {
			if math.Abs(fa[k]-fb[k]) > 1e-9 {
				return false
			}
		}
		inv, ok := fa.invert()
		if !ok {
			return false
		}
		_, y := inv.apply(fb[4], fb[5])
		return math.Abs(y) < 1e-6
	}
	i := 0
	for i < len(items) {
		c := &cs[items[i].ch]
		kinds := decosOf(c)
		j := i + 1
		for j < len(items) && cs[items[j].ch].st == c.st && cs[items[j].ch].el == c.el && onLine(&items[i], &items[j]) {
			j++
		}
		if len(kinds) > 0 {
			fl := r.faceList(&c.st.textProps, math.Max(c.st.fontSize, 0.001))
			if len(fl) > 0 {
				m := fl[0].Metrics()
				u := float64(max(m.UnitsPerEm, 1))
				fr := items[i].frame
				inv, _ := fr.invert()
				lx, _ := inv.apply(items[j-1].frame[4], items[j-1].frame[5])
				x0, x1 := 0.0, lx+items[j-1].adv
				for _, d := range kinds {
					var pos, th float64
					th = float64(m.UnderlineThickness) / u * c.st.fontSize
					if th <= 0 {
						th = c.st.fontSize / 18
					}
					switch d.kind {
					case 'u':
						pos = -float64(m.UnderlinePosition) / u * c.st.fontSize
					case 'o':
						pos = -float64(m.Ascender) / u * c.st.fontSize
					case 'l':
						pos = -float64(m.StrikeoutPosition) / u * c.st.fontSize
						th = float64(m.StrikeoutSize) / u * c.st.fontSize
					}
					b := geom.Builder{}
					b.MoveTo(x0, pos-th/2)
					b.LineTo(x1, pos-th/2)
					b.LineTo(x1, pos+th/2)
					b.LineTo(x0, pos+th/2)
					b.Close()
					if gp, err := b.Path(); err == nil {
						// The bar is painted as the element that declares the
						// decoration paints its text (CSS Text Decoration 3).
						dc := *c
						if ds := styles[d.el]; ds != nil {
							dc.st = ds
							dc.hidden = ds.hidden
						}
						r.addDecoration(lay, &dc, gp.Transform(geom.Matrix(fr)), d.kind == 'l')
					}
				}
			}
		}
		i = j
	}
}

// ---- text on a path ----

// pathSampler walks a flattened path by arc length. The subpaths are
// joined end to end, a closing segment included (SVG 1.1 section 10.13: the
// path is the whole of the `d` data).
type pathSampler struct {
	segs []pathSeg
	ok   bool
	len  float64
}

type pathSeg struct{ x0, y0, x1, y1, start, length float64 }

func (r *renderer) pathSampler(tp *node, cache map[*node]*pathSampler) *pathSampler {
	if ps, ok := cache[tp]; ok {
		return ps
	}
	ps := &pathSampler{}
	cache[tp] = ps
	t := r.lookupHref(tp)
	if t == nil || t.ns != nsSVG {
		return ps
	}
	r.reread(t)
	var path geom.Path
	var ok bool
	switch t.name {
	case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon":
		st := r.resolveStyle(t, r.rootStyle())
		path, ok = r.shapeGeometry(t, &rctx{ctm: ident, st: st, vp: [2]float64{1, 1}})
	}
	if !ok {
		return ps
	}
	if tr, has := t.get("transform"); has {
		if m, ok := parseTransform(tr); ok {
			path = path.Transform(geom.Matrix(m))
		}
	}
	fl, err := path.Flatten(0.002, nil)
	if err != nil {
		return ps
	}
	total := 0.0
	add := func(x0, y0, x1, y1 float64) {
		l := math.Hypot(x1-x0, y1-y0)
		if l > 0 {
			ps.segs = append(ps.segs, pathSeg{x0, y0, x1, y1, total, l})
			total += l
		}
	}
	for _, fg := range fl.Figs {
		pts := fl.Points(fg)
		n := len(pts) / 2
		for i := 1; i < n; i++ {
			add(pts[2*i-2], pts[2*i-1], pts[2*i], pts[2*i+1])
		}
		if fg.Closed && n > 1 {
			add(pts[2*n-2], pts[2*n-1], pts[0], pts[1])
		}
		if len(ps.segs) > 4_000_000 {
			break
		}
	}
	ps.len = total
	ps.ok = total > 0
	return ps
}

// at returns the point and tangent angle s units along the path.
func (ps *pathSampler) at(s float64) (x, y, ang float64, ok bool) {
	if !ps.ok || s < 0 || s > ps.len {
		return 0, 0, 0, false
	}
	lo, hi := 0, len(ps.segs)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if ps.segs[mid].start <= s {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	g := ps.segs[lo]
	f := (s - g.start) / g.length
	f = math.Min(math.Max(f, 0), 1)
	return g.x0 + (g.x1-g.x0)*f, g.y0 + (g.y1-g.y0)*f, math.Atan2(g.y1-g.y0, g.x1-g.x0), true
}

func (r *renderer) placeOnPath(lay *textLayout, items []placed, cs []tchar, ps *pathSampler, shift, total float64) {
	if !ps.ok {
		return
	}
	tp := cs[0].path
	start := 0.0
	if v, ok := tp.get("startOffset"); ok {
		if l, ok := parseLength(v); ok {
			if l.unit == unitPct {
				start = l.v / 100 * ps.len
			} else {
				start = l.v
			}
		}
	}
	// positions in items are relative to the chunk's first pen at curX; use pen offsets
	base := 0.0
	if len(items) > 0 {
		base = items[0].x
	}
	for i := range items {
		it := &items[i]
		s := start + (it.x - base) + shift
		mid := s + it.adv/2
		x, y, ang, ok := ps.at(mid)
		if !ok {
			continue
		}
		// glyph origin sits adv/2 behind the midpoint along the tangent
		ox, oy := x-math.Cos(ang)*it.adv/2, y-math.Sin(ang)*it.adv/2
		m := geom.Matrix{math.Cos(ang), math.Sin(ang), -math.Sin(ang), math.Cos(ang), ox, oy}
		r.emitGlyph(lay, it, cs, m)
	}
}

// ---- drawing ----

func (r *renderer) drawText(n *node, c *rctx) error {
	lay, err := r.layoutText(n, c.st, c.vp)
	if err != nil || lay == nil {
		return err
	}
	bb := lay.bbox
	for _, list := range [][]glyphGroup{lay.under, lay.groups} {
		if err := r.drawGlyphGroups(c, list, bb); err != nil {
			return err
		}
	}
	if err := r.drawColourGlyphs(c, lay.colour); err != nil {
		return err
	}
	return r.drawGlyphGroups(c, lay.over, bb)
}

// drawGlyphGroups paints each group's fill and stroke in its paint order.
func (r *renderer) drawGlyphGroups(c *rctx, groups []glyphGroup, bb rect) error {
	for i := range groups {
		g := &groups[i]
		if g.hidden || g.st.hidden {
			continue
		}
		gc := *c
		gc.st = g.st
		if g.st.textProps.noAA && !g.st.crisp {
			gs := *g.st
			gs.crisp = true
			gc.st = &gs
		}
		for _, step := range g.st.order {
			var err error
			switch step {
			case 0:
				err = r.fillPathWith(&gc, g.path, bb)
			case 1:
				r.glyphStroke = true
				err = r.strokePathWith(&gc, g.path, bb)
				r.glyphStroke = false
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *renderer) textBBox(n *node, st *style, vp [2]float64, m mat) (rect, bool) {
	lay, err := r.layoutText(n, st, vp)
	if err != nil || lay == nil || !lay.has {
		return rect{}, false
	}
	if len(lay.cells.Verbs) > 0 {
		if x0, y0, x1, y1, ok := lay.cells.Transform(geom.Matrix(m)).Bounds(); ok {
			return rect{x0, y0, x1, y1}, true
		}
	}
	var acc rect
	has := false
	for _, g := range slices.Concat(lay.under, lay.groups, lay.over) {
		p := g.path.Transform(geom.Matrix(m))
		if x0, y0, x1, y1, ok := p.Bounds(); ok {
			b := rect{x0, y0, x1, y1}
			if !has {
				acc, has = b, true
			} else {
				acc = acc.union(b)
			}
		}
	}
	return acc, has
}

// adjustTextLength stretches the clusters of every element with a textLength
// attribute to that length: by spacing (the default) or by scaling the
// glyphs (SVG 1.1 section 10.4).
func (r *renderer) adjustTextLength(items []placed, cs []tchar, vert bool, vp [2]float64) {
	groups := map[*node][]int{}
	var order []*node
	for i := range items {
		for e := cs[items[i].ch].el; e != nil && e.name != "svg"; e = e.parent {
			if _, ok := e.get("textLength"); ok {
				if _, seen := groups[e]; !seen {
					order = append(order, e)
				}
				groups[e] = append(groups[e], i)
				break
			}
			if e.name == "text" {
				break
			}
		}
	}
	for _, e := range order {
		idx := groups[e]
		v, _ := e.get("textLength")
		l, ok := parseLength(v)
		if !ok || l.v < 0 {
			continue
		}
		target := l.v
		if l.unit == unitPct {
			target = l.v / 100 * vp[0]
		}
		natural := 0.0
		for _, i := range idx {
			natural += items[i].adv + textSpacing(&items[i], cs, vp)
		}
		if !(natural > 0) {
			continue
		}
		adj, _ := e.get("lengthAdjust")
		if keyword(adj) == "spacingandglyphs" {
			k := target / natural
			for _, i := range idx {
				items[i].adv *= k
				items[i].xs = k
			}
			continue
		}
		if len(idx) > 1 {
			d := (target - natural) / float64(len(idx)-1)
			if items[idx[0]].rtl {
				// The spacing of a right-to-left run lies on the left of
				// each letter, so the leftmost one, the last in reading
				// order, has none.
				for _, i := range idx[1:] {
					items[i].extra = d
				}
			} else {
				for _, i := range idx[:len(idx)-1] {
					items[i].extra = d
				}
			}
		}
	}
}
