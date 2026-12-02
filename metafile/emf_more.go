package metafile

import (
	"image/color"
	"math"
	"unicode/utf16"
)

func decodeUTF16(u []uint16) string { return string(utf16.Decode(u)) }

// cp1252 maps the 0x80..0x9F range of Windows code page 1252; the rest of
// the page is Latin-1.
var cp1252 = [32]rune{
	0x20AC, 0x81, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x8D, 0x017D, 0x8F,
	0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x9D, 0x017E, 0x0178,
}

func decodeANSI(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		if c >= 0x80 && c < 0xA0 {
			r[i] = cp1252[c-0x80]
		} else {
			r[i] = rune(c)
		}
	}
	return string(r)
}

// ---------------------------------------------------------------- regions

// regionRects reads RGNDATA (a header and RECTLs) as rectangles.
func (e *emfInterp) regionRects(o, n int) ([]Rect, bool) {
	if n < 32 || !e.has(o, n) {
		return nil, false
	}
	hdr := int(e.u32(o))
	count := int(e.u32(o + 8))
	if hdr < 32 || count < 0 || count > e.lim.MaxRegionRectangles || hdr+16*count > n {
		if count > e.lim.MaxRegionRectangles {
			e.warn("region has more rectangles than the region limit; it is skipped")
		} else {
			e.warn("region data is damaged; it is skipped")
		}
		return nil, false
	}
	if !e.addWork(int64(count)) {
		return nil, false
	}
	rs := make([]Rect, count)
	for i := range rs {
		rs[i] = e.rectAt(o + hdr + 16*i)
	}
	return rs, true
}

func rectsPath(rs []Rect, m Matrix) Path {
	pb := NewPathBuilder(4*len(rs) + 8)
	for _, r := range rs {
		r = r.Normalized()
		pts := [4]Point{{r.Left, r.Top}, {r.Right, r.Top}, {r.Right, r.Bottom}, {r.Left, r.Bottom}}
		for i, p := range pts {
			p = m.Apply(p)
			if i == 0 {
				pb.MoveTo(p)
			} else {
				pb.LineTo(p)
			}
		}
		pb.Close()
	}
	p, _ := pb.Build()
	return p
}

func (e *emfInterp) extSelectClipRgn() {
	cb := int(e.u32(8))
	mode := int(e.u32(12))
	if cb <= 0 {
		if mode == 5 {
			e.emit(Clip{Base: Base{e.rec}, Mode: ClipReset})
		}
		return
	}
	rs, ok := e.regionRects(16, cb)
	if !ok {
		return
	}
	m, valid := clipModeOf(mode)
	if !valid {
		e.warn("clip region mode is not valid; the clip is unchanged")
		return
	}
	e.emit(Clip{Base: Base{e.rec}, Mode: m, Path: rectsPath(rs, e.total()), Rule: NonZero})
}

func (e *emfInterp) brushByHandle(h uint32) (Brush, bool) {
	var o object
	if h&0x80000000 != 0 {
		o = e.stock(int(h & 0x7FFFFFFF))
	} else if p, ok := e.objs[h]; ok {
		o = *p
	}
	if o.kind != objBrush {
		return nil, false
	}
	return e.brushSpec(o.brush), true
}

func (e *emfInterp) regionPaint(typ int) {
	var rs []Rect
	var ok bool
	var br Brush
	mix := e.dc.rop2
	var sw, sh float64
	hdr := 0
	switch typ {
	case emrFillRgn:
		rs, ok = e.regionRects(32, int(e.u32(24)))
		br, _ = e.brushByHandle(e.u32(28))
		hdr = 32
	case emrFrameRgn:
		rs, ok = e.regionRects(40, int(e.u32(24)))
		br, _ = e.brushByHandle(e.u32(28))
		sw, sh = float64(e.i32(32)), float64(e.i32(36))
		hdr = 40
	case emrInvertRgn, emrPaintRgn:
		rs, ok = e.regionRects(28, int(e.u32(24)))
		br = e.brushSpec(e.dc.brush.brush)
		hdr = 28
	}
	if !ok || len(rs) == 0 || e.br.open {
		return
	}
	bounds := e.rectAt(hdr + 16)
	path := rectsPath(rs, Identity)
	t := e.total()
	switch typ {
	case emrFillRgn, emrPaintRgn:
		if br == nil {
			return
		}
		e.ensureTransform()
		e.emit(FillPath{Base: Base{e.rec}, Path: path, Rule: NonZero, Brush: br, Mix: mix})
	case emrFrameRgn:
		if br == nil {
			return
		}
		// FrameRegion paints inside the region's edge: the region, less the
		// region moved by the stroke size in each of four directions.
		for _, d := range [4]Point{{-sw, 0}, {sw, 0}, {0, -sh}, {0, sh}} {
			e.save()
			e.emit(Clip{Base: Base{e.rec}, Mode: ClipIntersect, Path: path.Transform(t), Rule: NonZero})
			e.emit(Clip{Base: Base{e.rec}, Mode: ClipExclude, Path: path.Transform(Matrix{1, 0, 0, 1, d.X, d.Y}).Transform(t), Rule: NonZero})
			e.ensureTransform()
			e.emit(FillPath{Base: Base{e.rec}, Path: path, Rule: NonZero, Brush: br, Mix: mix})
			e.restore()
		}
	case emrInvertRgn:
		e.save()
		e.emit(Clip{Base: Base{e.rec}, Mode: ClipIntersect, Path: path.Transform(t), Rule: NonZero})
		e.ensureTransform()
		d := &e.dc
		e.emit(Blit{
			Base: Base{e.rec}, Rop: 0x00550009, Brush: br, Stretch: d.stretch, ConstantAlpha: 255,
			TextColor: d.textColor, BackgroundColor: d.bkColor,
			DestTopLeft: Point{bounds.Left, bounds.Top}, DestTopRight: Point{bounds.Right, bounds.Top}, DestBottomLeft: Point{bounds.Left, bounds.Bottom},
		})
		e.restore()
	}
}

// ---------------------------------------------------------------- text

const (
	etoOpaque     = 0x2
	etoClipped    = 0x4
	etoGlyphIndex = 0x10
	etoRTL        = 0x80
	etoNoRect     = 0x100
	etoSmallChars = 0x200
	etoPDY        = 0x2000
)

func (e *emfInterp) font() FontSpec {
	if e.dc.hasFont {
		return e.dc.font
	}
	return e.stock(13).font
}

// textRecord builds a DrawText from the fields an EMRTEXT carries.
func (e *emfInterp) textCommand(text string, glyphs bool, ref Point, opts uint32, rcl Rect, hasRect bool, adv []float64) {
	d := &e.dc
	if e.br.open {
		e.br.hasText = true
		e.warn("text inside a path bracket is not supported")
		return
	}
	if opts&etoGlyphIndex != 0 {
		e.warn("glyph-index text is read as character codes")
	}
	if opts&etoPDY != 0 {
		e.warn("vertical advances (ETO_PDY) are ignored")
	}
	e.ensureTransform()
	cmd := DrawText{
		Base: Base{e.rec}, Text: text, IsGlyphIndices: glyphs, Origin: ref, Font: e.font(), Color: d.textColor,
		OpaqueColor: d.bkColor, CharacterExtra: d.charExtra, BreakExtra: d.breakExtra, BreakCount: d.breakCount,
		RightToLeft: opts&etoRTL != 0 || d.textAlign&256 != 0,
	}
	switch d.textAlign & 6 {
	case 2:
		cmd.Horizontal = TextRight
	case 6:
		cmd.Horizontal = TextCenter
	}
	switch d.textAlign & 24 {
	case 8:
		cmd.Vertical = TextBottom
	case 24:
		cmd.Vertical = TextBaseline
	}
	if d.bkMode == 2 {
		c := d.bkColor
		cmd.Background = &c
	}
	if hasRect && opts&etoNoRect == 0 {
		if opts&etoOpaque != 0 {
			r := rcl
			cmd.OpaqueRectangle = &r
		}
		if opts&etoClipped != 0 {
			r := rcl
			cmd.ClipRectangle = &r
		}
	}
	cmd.Advances = adv
	if d.textAlign&1 != 0 { // TA_UPDATECP
		cmd.Origin = d.pos
	}
	e.emit(cmd)
	if d.textAlign&1 != 0 {
		d.pos.X += e.textWidth(cmd)
	}
}

// textWidth is the advance of a text command in logical units: the record's
// own advances, the caller's measurement, or half the font height per
// character.
func (e *emfInterp) textWidth(c DrawText) float64 {
	if len(c.Advances) > 0 {
		var s float64
		for _, a := range c.Advances {
			s += a
		}
		return s
	}
	if e.cfg.measure != nil {
		return e.cfg.measure(c.Font, c.Text)
	}
	return math.Abs(c.Font.Height) * 0.5 * float64(len([]rune(c.Text)))
}

func (e *emfInterp) readText(base int, wide bool, o int) (text string, glyphs bool, ref Point, opts uint32, rcl Rect, adv []float64, ok bool) {
	ref = e.pt(o)
	n := int(e.u32(o + 8))
	offStr := int(e.u32(o + 12))
	opts = e.u32(o + 16)
	rcl = e.rectAt(o + 20)
	offDx := int(e.u32(o + 36))
	if n < 0 || n > e.lim.MaxTextCharacters {
		e.warn("text is longer than the text limit; it is skipped")
		return
	}
	csz := 1
	if wide {
		csz = 2
	}
	if n > 0 && !e.has(offStr, n*csz) {
		e.warn("text lies outside its record; it is skipped")
		return
	}
	if wide {
		u := make([]uint16, n)
		for i := range u {
			u[i] = le16(e.rbuf, offStr+2*i)
		}
		text = decodeUTF16(u)
	} else if n > 0 {
		text = decodeANSI(e.rbuf[offStr : offStr+n])
	}
	glyphs = opts&etoGlyphIndex != 0
	if offDx != 0 && n > 0 {
		per := 1
		if opts&etoPDY != 0 {
			per = 2
		}
		if e.has(offDx, 4*n*per) {
			adv = make([]float64, n)
			for i := range adv {
				adv[i] = float64(e.i32(offDx + 4*per*i))
			}
		}
	}
	ok = true
	_ = base
	return
}

func (e *emfInterp) extTextOut(wide bool) {
	text, glyphs, ref, opts, rcl, adv, ok := e.readText(0, wide, 36)
	if !ok {
		return
	}
	e.textCommand(text, glyphs, ref, opts, rcl, true, adv)
}

func (e *emfInterp) polyTextOut(wide bool) {
	n := int(e.u32(36))
	if n < 0 || n > e.lim.MaxRecords || !e.has(40, 40*n) {
		e.warn("text list lies outside its record; the record is skipped")
		return
	}
	for i := 0; i < n; i++ {
		text, glyphs, ref, opts, rcl, adv, ok := e.readText(0, wide, 40+40*i)
		if !ok {
			continue
		}
		e.textCommand(text, glyphs, ref, opts, rcl, true, adv)
	}
}

func (e *emfInterp) smallTextOut() {
	ref := e.pt(8)
	n := int(e.u32(16))
	opts := e.u32(20)
	o := 36
	var bounds Rect
	hasB := false
	if opts&etoNoRect == 0 {
		bounds, hasB = e.rectAt(36), true
		o = 52
	}
	small := opts&etoSmallChars != 0
	if n < 0 || n > e.lim.MaxTextCharacters {
		e.warn("text is longer than the text limit; it is skipped")
		return
	}
	csz := 2
	if small {
		csz = 1
	}
	if !e.has(o, n*csz) {
		e.warn("text lies outside its record; it is skipped")
		return
	}
	var text string
	if small {
		text = decodeANSI(e.rbuf[o : o+n])
	} else {
		u := make([]uint16, n)
		for i := range u {
			u[i] = le16(e.rbuf, o+2*i)
		}
		text = decodeUTF16(u)
	}
	e.textCommand(text, opts&etoGlyphIndex != 0, ref, opts, bounds, hasB, nil)
}

// ---------------------------------------------------------------- bitmaps

type blitRec struct {
	xd, yd, cxd, cyd int32
	rop              uint32
	xs, ys, cxs, cys int32
	bmi, bits        []byte
	bk               *color.NRGBA
	fromBottom       bool
}

func (e *emfInterp) bytesAt(off, n int) []byte {
	if n <= 0 || !e.has(off, n) {
		return nil
	}
	return e.rbuf[off : off+n]
}

func (e *emfInterp) bitmapRecord(typ int) {
	var b blitRec
	var kind BlitKind
	var alpha uint8
	var perPixel bool
	var transparent color.NRGBA
	var maskDIB *DIB
	var maskOrigin Point
	switch typ {
	case emrBitBlt, emrStretchBlt, emrMaskBlt, emrAlphaBlend, emrTransparentBlt:
		b.xd, b.yd, b.cxd, b.cyd = e.i32(24), e.i32(28), e.i32(32), e.i32(36)
		b.rop = e.u32(40)
		b.xs, b.ys = e.i32(44), e.i32(48)
		bk := colorRef(e.u32(76))
		b.bk = &bk
		b.cxs, b.cys = b.cxd, b.cyd
		b.bmi = e.bytesAt(int(e.u32(84)), int(e.u32(88)))
		b.bits = e.bytesAt(int(e.u32(92)), int(e.u32(96)))
		switch typ {
		case emrStretchBlt, emrAlphaBlend, emrTransparentBlt:
			b.cxs, b.cys = e.i32(100), e.i32(104)
		}
		if typ == emrAlphaBlend {
			kind, alpha, perPixel = BlitAlphaBlend, e.rbuf[42], e.rbuf[43]&1 != 0
			b.rop = 0
		}
		if typ == emrTransparentBlt {
			kind, transparent = BlitTransparentColor, colorRef(b.rop)
			b.rop = 0x00CC0020
		}
		if typ == emrMaskBlt {
			mbmi := e.bytesAt(int(e.u32(112)), int(e.u32(116)))
			mbits := e.bytesAt(int(e.u32(120)), int(e.u32(124)))
			if mbmi != nil && mbits != nil {
				maskDIB = e.readDIB(mbmi, mbits)
			}
			maskOrigin = Point{float64(e.i32(100)), float64(e.i32(104))}
		}
	case emrSetDIBitsToDevice:
		b.xd, b.yd = e.i32(24), e.i32(28)
		b.xs, b.ys, b.cxs, b.cys = e.i32(32), e.i32(36), e.i32(40), e.i32(44)
		b.cxd, b.cyd = b.cxs, b.cys
		b.fromBottom = true
		b.bmi = e.bytesAt(int(e.u32(48)), int(e.u32(52)))
		b.bits = e.bytesAt(int(e.u32(56)), int(e.u32(60)))
		b.rop = 0x00CC0020
	case emrStretchDIBits:
		b.xd, b.yd = e.i32(24), e.i32(28)
		b.xs, b.ys, b.cxs, b.cys = e.i32(32), e.i32(36), e.i32(40), e.i32(44)
		b.bmi = e.bytesAt(int(e.u32(48)), int(e.u32(52)))
		b.bits = e.bytesAt(int(e.u32(56)), int(e.u32(60)))
		b.rop = e.u32(68)
		b.fromBottom = true
		b.cxd, b.cyd = e.i32(72), e.i32(76)
	case emrPlgBlt:
		e.note("PlgBlt is drawn into the parallelogram the record gives")
		p0, p1, p2 := e.pt(24), e.pt(32), e.pt(40)
		b.xs, b.ys, b.cxs, b.cys = e.i32(48), e.i32(52), e.i32(56), e.i32(60)
		b.bmi = e.bytesAt(int(e.u32(96)), int(e.u32(100)))
		b.bits = e.bytesAt(int(e.u32(104)), int(e.u32(108)))
		b.rop = 0x00CC0020
		bk := colorRef(e.u32(88))
		b.bk = &bk
		e.emitBlit(b, kind, alpha, perPixel, transparent, maskDIB, maskOrigin, &[3]Point{p0, p1, p2})
		return
	}
	e.emitBlit(b, kind, alpha, perPixel, transparent, maskDIB, maskOrigin, nil)
}

func (e *emfInterp) emitBlit(b blitRec, kind BlitKind, alpha uint8, perPixel bool, transparent color.NRGBA, mask *DIB, maskOrigin Point, dest *[3]Point) {
	if e.br.open {
		return
	}
	var dib *DIB
	if b.bmi != nil && b.bits != nil {
		dib = e.readDIB(b.bmi, b.bits)
		if dib == nil {
			return
		}
	} else if b.bmi != nil || b.bits != nil {
		e.warn("bitmap is missing its header or its bits; the record is skipped")
		return
	}
	d := &e.dc
	e.ensureTransform()
	c := Blit{
		Base: Base{e.rec}, Bitmap: dib, Rop: b.rop, Stretch: d.stretch, Kind: kind,
		ConstantAlpha: 255, UsePerPixelAlpha: perPixel, TransparentColor: transparent, Mask: mask, MaskOrigin: maskOrigin,
		TextColor: d.textColor, BackgroundColor: d.bkColor,
		Source: Rect{float64(b.xs), float64(b.ys), float64(b.xs + b.cxs), float64(b.ys + b.cys)},
	}
	if dib == nil {
		c.Source = Rect{}
	} else if b.fromBottom && !dib.TopDown {
		// SetDIBitsToDevice and StretchDIBits count source rows from the bottom
		// of a bottom-up bitmap.
		h := float64(dib.Height)
		c.Source.Top, c.Source.Bottom = h-float64(b.ys+b.cys), h-float64(b.ys)
	}
	if b.bk != nil {
		c.BackgroundColor = *b.bk
	}
	if kind == BlitAlphaBlend {
		c.ConstantAlpha = alpha
	}
	if kind == BlitTransparentColor {
		c.TransparentColor = transparent
	} else {
		c.TransparentColor = color.NRGBA{}
	}
	c.Brush = e.brushSpec(d.brush.brush)
	if dest != nil {
		c.DestTopLeft, c.DestTopRight, c.DestBottomLeft = dest[0], dest[1], dest[2]
	} else {
		x, y, w, h := float64(b.xd), float64(b.yd), float64(b.cxd), float64(b.cyd)
		c.DestTopLeft, c.DestTopRight, c.DestBottomLeft = Point{x, y}, Point{x + w, y}, Point{x, y + h}
	}
	e.emit(c)
}

func (e *emfInterp) gradientFill() {
	nv, nt, mode := int(e.u32(24)), int(e.u32(28)), e.u32(32)
	if nv < 0 || nt < 0 || nv > e.lim.MaxPathPoints || nt > e.lim.MaxPathPoints || !e.has(36, 16*nv) {
		e.warn("gradient data lies outside its record; the record is skipped")
		return
	}
	per := 3
	gm := GradientTriangle
	switch mode {
	case 0:
		per, gm = 2, GradientHorizontal
	case 1:
		per, gm = 2, GradientVertical
	case 2:
	default:
		e.warn("gradient mode is not valid; the record is skipped")
		return
	}
	io := 36 + 16*nv
	if !e.has(io, 4*per*nt) {
		e.warn("gradient triangles lie outside their record; the record is skipped")
		return
	}
	g := GradientFill{Base: Base{e.rec}, Mode: gm}
	g.Vertices = make([]GradientVertex, nv)
	for i := range g.Vertices {
		o := 36 + 16*i
		g.Vertices[i] = GradientVertex{
			Position: e.pt(o),
			Color:    color.NRGBA{byte(le16(e.rbuf, o+8) >> 8), byte(le16(e.rbuf, o+10) >> 8), byte(le16(e.rbuf, o+12) >> 8), 255},
		}
	}
	g.Indices = make([]int, nt*per)
	for i := range g.Indices {
		v := int(e.u32(io + 4*i))
		if v < 0 || v >= nv {
			e.warn("gradient index is out of range; the record is skipped")
			return
		}
		g.Indices[i] = v
	}
	if e.br.open {
		return
	}
	e.ensureTransform()
	e.emit(g)
}
