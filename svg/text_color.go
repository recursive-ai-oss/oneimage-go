package svg

import (
	"encoding/binary"
	"image"
	imgcolor "image/color"
	"math"
	"strconv"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/text"
)

// Colour glyphs: COLR layers and paint graphs are painted by the text
// package; bitmap glyphs (CBDT and sbix) and OpenType SVG glyph documents are
// read here from the font's tables.

// colourKind says how a glyph is drawn in colour.
type colourKind uint8

const (
	colourNone colourKind = iota
	colourCOLR
	colourSVG
	colourBitmap
)

// colourGlyph is a cluster drawn from colour data, queued by layout.
type colourGlyph struct {
	kind  colourKind
	frame mat // glyph frame in user space: pen origin, x along the line, y down, font pixels
	font  *text.Font
	gids  []uint32
	str   string
	c     *tchar
	adv   float64
}

// colourTables are the colour tables of one font, parsed once.
type colourTables struct {
	cblc, cbdt []byte
	strikes    []cbStrike
	sbix       []byte
	sbixStrike []sbixStrike
	svgList    []byte // the SVG table's document list
	svgDocs    []svgDocRec
	upem       float64
}

type cbStrike struct {
	ppem  int
	subs  []cbSub
	array int // offset of the index subtable array
	nsubs int
	hAsc  int8
	hDesc int8
}

type cbSub struct {
	first, last int
	off         int // offset of the index subtable in the CBLC table
}

type sbixStrike struct {
	ppem int
	off  int
	n    int
}

type svgDocRec struct {
	first, last int
	off, length int
}

type colourKey struct {
	fam *text.FontFamily
	st  text.FontStyle
}

type colourHolder struct {
	mu     sync.Mutex
	tables map[colourKey]*colourTables
}

func be16(b []byte, o int) (int, bool) {
	if o < 0 || o+2 > len(b) {
		return 0, false
	}
	return int(binary.BigEndian.Uint16(b[o:])), true
}

func be32(b []byte, o int) (int, bool) {
	if o < 0 || o+4 > len(b) {
		return 0, false
	}
	v := binary.BigEndian.Uint32(b[o:])
	if v > math.MaxInt32 {
		return 0, false
	}
	return int(v), true
}

// colourTablesOf returns the colour tables of the font, or nil when it has
// none that this package reads.
func (r *renderer) colourTablesOf(f *text.Font) *colourTables {
	h := r.cfg.colour
	k := colourKey{f.Family(), f.Style()}
	h.mu.Lock()
	defer h.mu.Unlock()
	if t, ok := h.tables[k]; ok {
		return t
	}
	if h.tables == nil {
		h.tables = map[colourKey]*colourTables{}
	}
	t := &colourTables{upem: float64(max(f.Metrics().UnitsPerEm, 1))}
	t.cblc, t.cbdt = f.Table("CBLC"), f.Table("CBDT")
	t.parseCBLC()
	t.sbix = f.Table("sbix")
	t.parseSbix(f.Metrics().GlyphCount)
	t.parseSVG(f.Table("SVG "))
	if len(t.strikes) == 0 && len(t.sbixStrike) == 0 && len(t.svgDocs) == 0 {
		t = nil
	}
	h.tables[k] = t
	return t
}

func (t *colourTables) parseCBLC() {
	b := t.cblc
	n, ok := be32(b, 4)
	if !ok || len(t.cbdt) == 0 || n > 256 {
		return
	}
	for i := 0; i < n; i++ {
		o := 8 + 48*i
		arr, ok1 := be32(b, o)
		ns, ok2 := be32(b, o+8)
		if !ok1 || !ok2 || o+48 > len(b) || ns > 1<<16 {
			return
		}
		st := cbStrike{ppem: int(b[o+44]), array: arr, nsubs: ns, hAsc: int8(b[o+16]), hDesc: int8(b[o+17])}
		for j := 0; j < ns; j++ {
			e := arr + 8*j
			first, a := be16(b, e)
			last, c := be16(b, e+2)
			off, d := be32(b, e+4)
			if !a || !c || !d {
				break
			}
			st.subs = append(st.subs, cbSub{first, last, arr + off})
		}
		t.strikes = append(t.strikes, st)
	}
}

func (t *colourTables) parseSbix(numGlyphs int) {
	b := t.sbix
	n, ok := be32(b, 4)
	if !ok || n > 256 {
		return
	}
	for i := 0; i < n; i++ {
		off, ok := be32(b, 8+4*i)
		if !ok {
			return
		}
		ppem, ok := be16(b, off)
		if !ok {
			return
		}
		t.sbixStrike = append(t.sbixStrike, sbixStrike{ppem: ppem, off: off, n: numGlyphs})
	}
}

func (t *colourTables) parseSVG(b []byte) {
	lo, ok := be32(b, 2)
	if !ok {
		return
	}
	n, ok := be16(b, lo)
	if !ok {
		return
	}
	t.svgList = b[lo:]
	for i := 0; i < n; i++ {
		e := 2 + 12*i
		first, a := be16(t.svgList, e)
		last, c := be16(t.svgList, e+2)
		off, d := be32(t.svgList, e+4)
		ln, g := be32(t.svgList, e+8)
		if !a || !c || !d || !g || last < first || off+ln > len(t.svgList) {
			return
		}
		t.svgDocs = append(t.svgDocs, svgDocRec{first, last, off, ln})
	}
}

// svgDoc returns the document for a glyph.
func (t *colourTables) svgDoc(gid uint32) ([]byte, bool) {
	for _, d := range t.svgDocs {
		if int(gid) >= d.first && int(gid) <= d.last {
			return t.svgList[d.off : d.off+d.length], true
		}
	}
	return nil, false
}

// bitmapGlyph is a PNG bitmap and where it sits.
type bitmapGlyph struct {
	png      []byte
	left     float64 // pixels right of the pen origin to the left edge
	top      float64 // pixels above the baseline to the top edge
	w, h     int
	ppem     float64
	hasPlace bool
}

// cbdtGlyph finds the bitmap of a glyph in the largest strike.
func (t *colourTables) cbdtGlyph(gid uint32, size float64) (bitmapGlyph, bool) {
	// The largest strike: it is scaled down to the font size, never up.
	best := -1
	for i, s := range t.strikes {
		if best < 0 || s.ppem > t.strikes[best].ppem {
			best = i
		}
	}
	if best < 0 {
		return bitmapGlyph{}, false
	}
	st := t.strikes[best]
	b := t.cblc
	g := int(gid)
	for _, sub := range st.subs {
		if g < sub.first || g > sub.last {
			continue
		}
		format, _ := be16(b, sub.off)
		imgFormat, _ := be16(b, sub.off+2)
		dataBase, ok := be32(b, sub.off+4)
		if !ok {
			return bitmapGlyph{}, false
		}
		var off, ln int
		var bigM []byte // metrics from the subtable (image format 19)
		switch format {
		case 1, 3:
			w := 4
			if format == 3 {
				w = 2
			}
			i := g - sub.first
			var a, c int
			if format == 1 {
				a, _ = be32(b, sub.off+8+4*i)
				c, _ = be32(b, sub.off+8+4*(i+1))
			} else {
				a, _ = be16(b, sub.off+8+2*i)
				c, _ = be16(b, sub.off+8+2*(i+1))
			}
			_ = w
			off, ln = a, c-a
		case 2:
			size, _ := be32(b, sub.off+8)
			if sub.off+20 > len(b) {
				return bitmapGlyph{}, false
			}
			bigM = b[sub.off+12 : sub.off+20]
			off, ln = (g-sub.first)*size, size
		case 4:
			n, _ := be32(b, sub.off+8)
			found := false
			for i := 0; i < n && i < 1<<16; i++ {
				code, ok := be16(b, sub.off+12+4*i)
				if !ok {
					break
				}
				if code == g {
					a, _ := be16(b, sub.off+12+4*i+2)
					c, _ := be16(b, sub.off+12+4*(i+1)+2)
					off, ln, found = a, c-a, true
					break
				}
			}
			if !found {
				return bitmapGlyph{}, false
			}
		case 5:
			size, _ := be32(b, sub.off+8)
			if sub.off+20 > len(b) {
				return bitmapGlyph{}, false
			}
			bigM = b[sub.off+12 : sub.off+20]
			n, _ := be32(b, sub.off+20)
			found := false
			for i := 0; i < n && i < 1<<16; i++ {
				code, ok := be16(b, sub.off+24+2*i)
				if !ok {
					break
				}
				if code == g {
					off, ln, found = i*size, size, true
					break
				}
			}
			if !found {
				return bitmapGlyph{}, false
			}
		default:
			return bitmapGlyph{}, false
		}
		if ln <= 0 || dataBase+off < 0 || dataBase+off+ln > len(t.cbdt) {
			return bitmapGlyph{}, false
		}
		d := t.cbdt[dataBase+off : dataBase+off+ln]
		out := bitmapGlyph{ppem: float64(st.ppem), hasPlace: true}
		switch imgFormat {
		case 17: // small metrics, PNG
			if len(d) < 9 {
				return bitmapGlyph{}, false
			}
			out.h, out.w = int(d[0]), int(d[1])
			out.left, out.top = float64(int8(d[2])), float64(int8(d[3]))
			n := int(binary.BigEndian.Uint32(d[5:]))
			if n < 0 || 9+n > len(d) {
				return bitmapGlyph{}, false
			}
			out.png = d[9 : 9+n]
		case 18: // big metrics, PNG
			if len(d) < 12 {
				return bitmapGlyph{}, false
			}
			out.h, out.w = int(d[0]), int(d[1])
			out.left, out.top = float64(int8(d[2])), float64(int8(d[3]))
			n := int(binary.BigEndian.Uint32(d[8:]))
			if n < 0 || 12+n > len(d) {
				return bitmapGlyph{}, false
			}
			out.png = d[12 : 12+n]
		case 19: // metrics in the index subtable, PNG
			if len(bigM) < 8 || len(d) < 4 {
				return bitmapGlyph{}, false
			}
			out.h, out.w = int(bigM[0]), int(bigM[1])
			out.left, out.top = float64(int8(bigM[2])), float64(int8(bigM[3]))
			n := int(binary.BigEndian.Uint32(d))
			if n < 0 || 4+n > len(d) {
				return bitmapGlyph{}, false
			}
			out.png = d[4 : 4+n]
		default:
			return bitmapGlyph{}, false
		}
		return out, true
	}
	return bitmapGlyph{}, false
}

// sbixGlyph finds the PNG of a glyph in the largest strike. A 'dupe'
// record points at another glyph (Apple's sbix table, "dupe").
func (t *colourTables) sbixGlyph(gid uint32, size float64) (bitmapGlyph, bool) {
	best := -1
	for i, s := range t.sbixStrike {
		if best < 0 || s.ppem > t.sbixStrike[best].ppem {
			best = i
		}
	}
	if best < 0 {
		return bitmapGlyph{}, false
	}
	st := t.sbixStrike[best]
	g := int(gid)
	for hop := 0; hop < 4; hop++ {
		if g < 0 || g >= st.n {
			return bitmapGlyph{}, false
		}
		a, ok1 := be32(t.sbix, st.off+4+4*g)
		c, ok2 := be32(t.sbix, st.off+4+4*(g+1))
		if !ok1 || !ok2 || c-a < 8 || st.off+c > len(t.sbix) {
			return bitmapGlyph{}, false
		}
		d := t.sbix[st.off+a : st.off+c]
		ox := int(int16(binary.BigEndian.Uint16(d)))
		oy := int(int16(binary.BigEndian.Uint16(d[2:])))
		switch string(d[4:8]) {
		case "png ":
			return bitmapGlyph{png: d[8:], left: float64(ox), top: float64(oy), ppem: float64(st.ppem)}, true
		case "dupe":
			if len(d) < 10 {
				return bitmapGlyph{}, false
			}
			g = int(binary.BigEndian.Uint16(d[8:]))
		default:
			return bitmapGlyph{}, false
		}
	}
	return bitmapGlyph{}, false
}

// colourOf says how a cluster is drawn in colour, if it is.
func (r *renderer) colourOf(f *text.Font, str string, gids []uint32, size float64) (colourKind, bool) {
	if f == nil || len(gids) == 0 {
		return colourNone, false
	}
	// COLR is painted by the text package, one character at a time.
	if ch, _ := utf8.DecodeRuneInString(str); str != "" && f.HasColorGlyph(ch) {
		return colourCOLR, true
	}
	t := r.colourTablesOf(f)
	if t == nil {
		return colourNone, false
	}
	if _, ok := t.svgDoc(gids[0]); ok {
		return colourSVG, true
	}
	if len(gids) == 1 {
		if _, ok := t.cbdtGlyph(gids[0], size); ok {
			return colourBitmap, true
		}
		if _, ok := t.sbixGlyph(gids[0], size); ok {
			return colourBitmap, true
		}
	}
	return colourNone, false
}

// drawColourGlyphs paints the queued colour glyphs.
func (r *renderer) drawColourGlyphs(c *rctx, list []colourGlyph) error {
	for i := range list {
		g := &list[i]
		if g.c.hidden || g.c.st.hidden {
			continue
		}
		var err error
		switch g.kind {
		case colourBitmap:
			err = r.drawBitmapGlyph(c, g)
		case colourSVG:
			err = r.drawSVGGlyph(c, g)
		case colourCOLR:
			err = r.drawCOLRGlyph(c, g)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *renderer) drawBitmapGlyph(c *rctx, g *colourGlyph) error {
	t := r.colourTablesOf(g.font)
	if t == nil || len(g.gids) != 1 {
		return nil
	}
	size := g.font.Size()
	bg, ok := t.cbdtGlyph(g.gids[0], size)
	sbix := false
	if !ok {
		if bg, ok = t.sbixGlyph(g.gids[0], size); !ok {
			return nil
		}
		sbix = true
	}
	if len(bg.png) > r.lim.MaxImageBytes {
		return errLimit("image bytes", int64(len(bg.png)), int64(r.lim.MaxImageBytes))
	}
	if v := r.budget.imageBytes.Add(int64(len(bg.png))); v > int64(r.lim.MaxTotalImageBytes) {
		return errLimit("total image bytes", v, int64(r.lim.MaxTotalImageBytes))
	}
	img, err := oneimage.DecodeBytes(bg.png, oneimage.WithLimits(r.cfg.imgLimits))
	if err != nil {
		if errorsIsLimit(err) {
			return err
		}
		return nil
	}
	if len(img.Frames) == 0 || img.Frames[0].Image == nil {
		return nil
	}
	buf := toImgBuf(img.Frames[0].Image)
	if buf.w == 0 || buf.h == 0 || !(bg.ppem > 0) {
		return nil
	}
	s := size / bg.ppem
	// The pixel (0, 0) is the bitmap's top-left corner. CBDT gives the corner's
	// offset from the pen origin (bearing X right, bearing Y up); sbix gives the
	// offset of the bottom-left corner.
	left, top := bg.left*s, -bg.top*s
	if sbix {
		// The offsets of an sbix record place the bitmap's lower-left corner
		// relative to the lower-left corner of the glyph's outline box (the
		// reference renderings do the same: a bitmap with offset 0 sits on
		// the outline's lowest point, not on the baseline).
		xMin, yMax := glyphControlBox(g.font, g.str)
		left += xMin
		top = yMax - bg.top*s - float64(buf.h)*s
	}
	place := g.frame.mul(translate(left, top)).mul(scaleM(s, s))
	return r.paintGlyphBuf(c, buf, place)
}

// glyphControlBox is the left edge and the bottom of the box around all the
// points of the outline of the first character of str, control points
// included (as a font's own glyph box is kept), in pixels at the font's size
// with y down. It is 0, 0 for a glyph without outline.
func glyphControlBox(f *text.Font, str string) (xMin, yMax float64) {
	r, n := utf8.DecodeRuneInString(str)
	if n == 0 {
		return 0, 0
	}
	op, err := f.GlyphOutline(r)
	if err != nil {
		return 0, 0
	}
	p, _ := parsePathData(op.SVG())
	if len(p.Pts) < 2 {
		return 0, 0
	}
	xMin, yMax = p.Pts[0], p.Pts[1]
	for i := 0; i+1 < len(p.Pts); i += 2 {
		xMin, yMax = math.Min(xMin, p.Pts[i]), math.Max(yMax, p.Pts[i+1])
	}
	return xMin, yMax
}

// paintGlyphBuf draws a picture whose pixel grid maps to user space by place.
func (r *renderer) paintGlyphBuf(c *rctx, buf *imgBuf, place mat) error {
	iw, ih := float64(buf.w), float64(buf.h)
	m := c.ctm.mul(place)
	sx, sy := math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3])
	_, _ = sx, sy
	full := m.mul(scaleM(iw/float64(buf.w), ih/float64(buf.h)))
	inv, ok := full.invert()
	if !ok {
		return nil
	}
	p := &imagePainter{src: buf, inv: inv, opacity: 1}
	shape := rectPath(0, 0, iw, ih, 0, 0).Transform(geom.Matrix(place))
	return r.fillImageShape(c, shape, p)
}

// drawSVGGlyph draws the glyph's document from the font's SVG table. The
// document is in font units, y down, origin at the pen on the baseline.
func (r *renderer) drawSVGGlyph(c *rctx, g *colourGlyph) error {
	t := r.colourTablesOf(g.font)
	if t == nil || len(g.gids) == 0 {
		return nil
	}
	doc, ok := t.svgDoc(g.gids[0])
	if !ok {
		return nil
	}
	if r.cfg.imageDepth+1 > r.lim.MaxImageDepth {
		return errLimit("image depth", int64(r.cfg.imageDepth+1), int64(r.lim.MaxImageDepth))
	}
	if v := r.budget.imageBytes.Add(int64(len(doc))); v > int64(r.lim.MaxTotalImageBytes) {
		return errLimit("total image bytes", v, int64(r.lim.MaxTotalImageBytes))
	}
	sub := *r.cfg
	sub.budget = r.budget
	sub.imageDepth++
	nested, err := parseWith(doc, &sub)
	if err != nil {
		if errorsIsLimit(err) {
			return err
		}
		return nil
	}
	// A document may hold several glyphs, each in an element with the id
	// "glyph<N>" (OpenType SVG table): keep the one asked for.
	want := "glyph" + strconv.Itoa(int(g.gids[0]))
	hideOtherGlyphs(nested.root, want)
	s := g.font.Size() / t.upem
	m := c.ctm.mul(g.frame).mul(scaleM(s, s))
	rr := newRenderer(nested, nil)
	rr.budget = r.budget
	rr.canvas = r.canvas
	rr.ctx = r.ctx
	return nested.drawOnto(rr, c.dst, m)
}

// hideOtherGlyphs switches off every element whose id has the form glyphN and
// is not want, wherever it sits in the document.
func hideOtherGlyphs(root *node, want string) {
	stack := []*node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.isText() {
			continue
		}
		if id, ok := n.get("id"); ok && id != want && isGlyphID(id) && n != root {
			n.set("display", "none")
			continue
		}
		stack = append(stack, n.kids...)
	}
}

func isGlyphID(s string) bool {
	if len(s) < 6 || s[:5] != "glyph" {
		return false
	}
	for i := 5; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// drawCOLRGlyph paints a COLR glyph through the text package into a bitmap
// at device resolution and places it by pixel, so an axis-aligned glyph lands
// on the pixel grid without resampling.
func (r *renderer) drawCOLRGlyph(c *rctx, g *colourGlyph) error {
	M := c.ctm.mul(g.frame)
	sx, sy := math.Hypot(M[0], M[1]), math.Hypot(M[2], M[3])
	if !(sx > 0) || !(sy > 0) || math.IsInf(sx, 0) || math.IsInf(sy, 0) {
		return nil
	}
	fm := g.font.Metrics()
	u := float64(max(fm.UnitsPerEm, 1))
	size := g.font.Size()
	asc, desc := float64(fm.Ascender)/u*size, -float64(fm.Descender)/u*size
	pad := size * 0.25
	x0, x1 := -pad, g.adv+pad
	y0, y1 := -asc-pad, desc+pad
	scale := sx
	aligned := math.Abs(M[1]) < 1e-9 && math.Abs(M[2]) < 1e-9 && M[0] > 0 && M[3] > 0 && math.Abs(sx-sy) < 1e-9*sx
	w, h := int(math.Ceil((x1-x0)*scale))+2, int(math.Ceil((y1-y0)*scale))+2
	if w <= 0 || h <= 0 || w > 8192 || h > 8192 || w*h > 1<<24 {
		return nil
	}
	f2, err := g.font.WithSize(size * scale)
	if err != nil {
		return nil
	}
	// where the glyph origin falls inside the bitmap, in bitmap pixels
	ox, oy := -x0*scale, -y0*scale
	var place mat
	if aligned {
		// Put the bitmap's corner on a whole device pixel.
		dx, dy := M.apply(x0, y0)
		fx, fy := dx-math.Floor(dx), dy-math.Floor(dy)
		ox, oy = ox+fx, oy+fy
		inv, ok := c.ctm.invert()
		if !ok {
			return nil
		}
		place = inv.mul(translate(math.Floor(dx), math.Floor(dy)))
	} else {
		place = g.frame.mul(translate(x0, y0)).mul(scaleM(1/scale, 1/scale))
	}
	opts := &text.Options{Font: f2, Origin: oneimage.Vec2{X: ox, Y: oy}, Kerning: text.KerningNone}
	met, err := text.Measure(g.str, &text.Options{Font: f2})
	if err != nil || len(met.Lines) == 0 {
		return nil
	}
	opts.Origin.Y = oy - met.Lines[0].Baseline
	pm := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.NRGBA8)
	fg := oneimage.SolidBrush(g.c.st.currentFill())
	if err := text.Draw(pm, g.str, opts, fg, nil); err != nil {
		return nil
	}
	return r.paintGlyphBuf(c, toImgBuf(pm), place)
}

// currentFill is the colour COLR foreground layers take: the fill when it is
// a plain colour, else the current colour.
func (s *style) currentFill() (col imgcolor.NRGBA) {
	cc := s.color
	if s.fill.kind == paintColor {
		cc = s.fill.c
	}
	return imgcolor.NRGBA{R: uint8(math.Round(clamp01(cc.r) * 255)), G: uint8(math.Round(clamp01(cc.g) * 255)),
		B: uint8(math.Round(clamp01(cc.b) * 255)), A: 255}
}
