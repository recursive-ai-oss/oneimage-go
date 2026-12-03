package metafile

import (
	"fmt"
	"image/color"
	"math"
)

// record interprets one EMF record (e.rbuf holds it, header included).
func (e *emfInterp) record(typ int) {
	if e.plus != nil && e.plus.gdiOff && !e.getDC && typ != emrComment && typ != emrHeader {
		return
	}
	d := &e.dc
	switch typ {
	case emrHeader:
		// handled up front
	case emrComment:
		e.comment()
	case emrSetMapMode:
		d.mapMode = int(e.u32(8))
		if d.mapMode < 1 || d.mapMode > 8 {
			d.mapMode = 1
		}
	case emrSetWindowExtEx:
		if v := e.pt(8); d.mapMode == 7 || d.mapMode == 8 {
			d.winExt = v
		}
	case emrSetWindowOrgEx:
		d.winOrg = e.pt(8)
	case emrSetViewportExtEx:
		if v := e.pt(8); d.mapMode == 7 || d.mapMode == 8 {
			d.vpExt = v
		}
	case emrSetViewportOrgEx:
		d.vpOrg = e.pt(8)
	case emrScaleWindowExtEx:
		d.winExt = scaleExt(d.winExt, e.i32(8), e.i32(12), e.i32(16), e.i32(20))
	case emrScaleViewportExtEx:
		d.vpExt = scaleExt(d.vpExt, e.i32(8), e.i32(12), e.i32(16), e.i32(20))
	case emrSetBrushOrgEx:
		d.brushOrg = e.pt(8)
	case emrSetBkMode:
		d.bkMode = int(e.u32(8))
	case emrSetPolyFillMode:
		d.polyFill = int(e.u32(8))
	case emrSetROP2:
		if v := e.u32(8); v >= 1 && v <= 16 {
			d.rop2 = MixMode(v)
		}
	case emrSetStretchBltMode:
		if v := e.u32(8); v >= 1 && v <= 4 {
			d.stretch = StretchMode(v)
		}
	case emrSetTextAlign:
		d.textAlign = e.u32(8)
	case emrSetTextColor:
		d.textColor = colorRef(e.u32(8))
	case emrSetBkColor:
		d.bkColor = colorRef(e.u32(8))
	case emrSetArcDirection:
		d.arcDir = int(e.u32(8))
	case emrSetMiterLimit:
		// The record holds the limit as a float; older writers stored an integer.
		if v := e.f32(8); v >= 1 && !math.IsInf(v, 0) {
			d.miter = v
		} else if u := float64(e.u32(8)); u >= 1 {
			d.miter = u
		}
	case emrSetTextJustification:
		d.breakExtra, d.breakCount = float64(e.i32(8)), int(e.i32(12))
	case emrCharExtra:
		d.charExtra = float64(e.i32(8))
	case emrSetLayout:
		d.layout = e.u32(8)
		if d.layout&1 != 0 {
			e.warn("right-to-left layout is not supported")
		}
	case emrSetMapperFlags, emrSetColorAdjustment, emrSetICMMode, emrSelectPalette, emrCreatePalette,
		emrSetPaletteEntries, emrResizePalette, emrRealizePalette, emrCreateColorSpace, emrCreateColorSpaceW,
		emrSetColorSpace, emrDeleteColorSpace, emrColorCorrectPalette, emrSetICMProfileA, emrSetICMProfileW,
		emrColorMatchToTargetW, emrPixelFormat, emrGLSRecord, emrGLSBoundedRecord, emrForceUFIMapping,
		emrSetLinkedUFIs, emrDrawEscape, emrExtEscape, emrNamedEscape:
		e.ignoredRecord(typ)
	case emrSetMetaRgn:
		e.warn("SetMetaRgn is not supported")
	case emrExtFloodFill:
		e.warn("ExtFloodFill is not supported")
	case emrWidenPath:
		e.warn("WidenPath is not supported")
	case emrFlattenPath:
		// Curves stay curves; the path is drawn as it is.
		e.note("FlattenPath leaves curves as they are")
	case emrSaveDC:
		e.saveDC()
	case emrRestoreDC:
		e.restoreDC(int(e.i32(8)))
	case emrSetWorldTransform:
		d.world = e.xform(8)
	case emrModifyWorldTransform:
		x := e.xform(8)
		switch e.u32(32) {
		case 1:
			d.world = Identity
		case 2:
			d.world = x.Mul(d.world)
		case 3:
			d.world = d.world.Mul(x)
		case 4:
			d.world = x
		}
	case emrSelectObject:
		e.selectObject(e.u32(8))
	case emrDeleteObject:
		h := e.u32(8)
		if _, ok := e.objs[h]; ok {
			delete(e.objs, h)
			e.nobj--
		} else if h&0x80000000 == 0 {
			e.warn("DeleteObject names an object that does not exist")
		}
	case emrCreatePen:
		e.createPen()
	case emrExtCreatePen:
		e.extCreatePen()
	case emrCreateBrushIndirect:
		e.createBrush()
	case emrCreateMonoBrush, emrCreateDIBPatternBrush:
		e.createDIBBrush(typ)
	case emrExtCreateFontIndirectW:
		e.createFont()
	case emrMoveToEx:
		e.moveTo(e.pt(8))
	case emrLineTo:
		e.lineTo(e.pt(8))
	case emrSetPixelV:
		e.setPixel()
	case emrPolyBezier, emrPolygon, emrPolyline, emrPolyBezierTo, emrPolylineTo:
		e.poly(typ, false)
	case emrPolyBezier16, emrPolygon16, emrPolyline16, emrPolyBezierTo16, emrPolylineTo16:
		e.poly(typ-(emrPolyBezier16-emrPolyBezier), true)
	case emrPolyPolyline, emrPolyPolygon:
		e.polyPoly(typ, false)
	case emrPolyPolyline16, emrPolyPolygon16:
		e.polyPoly(typ-(emrPolyBezier16-emrPolyBezier), true)
	case emrPolyDraw:
		e.polyDraw(false)
	case emrPolyDraw16:
		e.polyDraw(true)
	case emrRectangle, emrEllipse, emrRoundRect:
		e.boxShape(typ)
	case emrArc, emrChord, emrPie, emrArcTo:
		e.arcShape(typ)
	case emrAngleArc:
		e.angleArc()
	case emrBeginPath:
		e.br = pathBracket{open: true, b: newOutlineBuilder(e.lim.MaxPathPoints)}
	case emrEndPath:
		e.br.open = false
	case emrAbortPath:
		e.br = pathBracket{}
	case emrCloseFigure:
		if e.br.open {
			e.br.b.Close()
		}
	case emrFillPath, emrStrokeAndFillPath, emrStrokePath:
		e.paintPath(typ)
	case emrSelectClipPath:
		e.selectClipPath(int(e.u32(8)))
	case emrIntersectClipRect, emrExcludeClipRect:
		e.clipRect(typ)
	case emrOffsetClipRgn:
		e.ensureTransform()
		t := e.total()
		e.emit(OffsetClip{Base: Base{e.rec}, Delta: transformVec(t, e.pt(8))})
	case emrExtSelectClipRgn:
		e.extSelectClipRgn()
	case emrFillRgn, emrFrameRgn, emrInvertRgn, emrPaintRgn:
		e.regionPaint(typ)
	case emrBitBlt, emrStretchBlt, emrMaskBlt, emrPlgBlt, emrSetDIBitsToDevice, emrStretchDIBits,
		emrAlphaBlend, emrTransparentBlt:
		e.bitmapRecord(typ)
	case emrGradientFill:
		e.gradientFill()
	case emrExtTextOutA, emrExtTextOutW:
		e.extTextOut(typ == emrExtTextOutW)
	case emrPolyTextOutA, emrPolyTextOutW:
		e.polyTextOut(typ == emrPolyTextOutW)
	case emrSmallTextOut:
		e.smallTextOut()
	default:
		e.warn(fmt.Sprintf("Unknown record type %d", typ))
	}
}

func scaleExt(v Point, xn, xd, yn, yd int32) Point {
	if xd != 0 {
		v.X = math.Trunc(v.X * float64(xn) / float64(xd))
	}
	if yd != 0 {
		v.Y = math.Trunc(v.Y * float64(yn) / float64(yd))
	}
	return v
}

func (e *emfInterp) ignoredRecord(typ int) {
	switch typ {
	case emrDrawEscape, emrExtEscape, emrNamedEscape:
		e.note("driver escape is ignored")
	default:
		e.note("record has no effect on the picture and is ignored")
	}
}

func (e *emfInterp) xform(o int) Matrix {
	return Matrix{e.f32(o), e.f32(o + 4), e.f32(o + 8), e.f32(o + 12), e.f32(o + 16), e.f32(o + 20)}
}

func (e *emfInterp) saveDC() {
	if len(e.stack) >= e.lim.MaxSaveDepth {
		e.fail(limitErr("save depth", int64(len(e.stack))+1, int64(e.lim.MaxSaveDepth)))
		return
	}
	e.save()
	e.stack = append(e.stack, e.dc)
}

func (e *emfInterp) restoreDC(n int) {
	count := len(e.stack)
	if n < 0 {
		n = count + n
	} else {
		n = n - 1
	}
	// n is now the stack index to restore to; -1 .. count-1.
	if n < 0 || n >= count {
		e.warn("RestoreDC names more states than were saved; nothing is restored")
		return
	}
	// pop count-n states, emitting a restore for each
	for len(e.stack) > n {
		last := len(e.stack) - 1
		st := e.stack[last]
		e.stack = e.stack[:last]
		e.restore()
		if len(e.stack) == n {
			// the state restored is the one saved by the last pop; GDI also
			// keeps the path bracket and object table as they are
			e.dc = st
		}
	}
}

func (e *emfInterp) comment() {
	n := int(e.u32(8))
	if n < 0 || !e.has(12, n) {
		if e.has(12, 0) {
			n = len(e.rbuf) - 12
		} else {
			return
		}
	}
	data := e.rbuf[12 : 12+n]
	if len(data) >= 4 && le32(data, 0) == 0x2B464D45 { // "EMF+"
		e.plusRecords(data[4:])
		return
	}
	kind := CommentGeneric
	if len(data) >= 4 {
		switch le32(data, 0) {
		case 0x43494447: // "GDIC": the data starts after the identifier
			kind, data = CommentPublic, data[4:]
		case 0x53464D45: // "EMFS"
			kind, data = CommentSpool, data[4:]
		}
	}
	e.emit(Comment{Base: Base{e.rec}, Kind: kind, Data: append([]byte(nil), data...)})
}

// ---------------------------------------------------------------- objects

func (e *emfInterp) createPen() {
	h := e.u32(8)
	style := e.u32(12)
	w := float64(e.i32(16))
	c := colorRef(e.u32(24))
	e.newObject(h, object{kind: objPen, pen: penObj{style: style, width: w, color: c}})
}

func (e *emfInterp) extCreatePen() {
	h := e.u32(8)
	offBmi, cbBmi, offBits, cbBits := int(e.u32(12)), int(e.u32(16)), int(e.u32(20)), int(e.u32(24))
	style, w, bs := e.u32(28), float64(e.u32(32)), e.u32(36)
	c := colorRef(e.u32(40))
	hatch := int(e.u32(44))
	n := int(e.u32(48))
	p := penObj{style: style, width: w, color: c, ext: true}
	if style&0xF == 7 {
		if n < 0 || n > e.lim.MaxDashEntries || !e.has(52, 4*n) {
			e.warn("pen dash array is too long or cut short; the pen is ignored")
			return
		}
		for i := 0; i < n; i++ {
			p.dashes = append(p.dashes, float64(e.u32(52+4*i)))
		}
		p.hasUser = true
	}
	switch bs {
	case 1:
		p.style = p.style&^0xF | 5
	case 2:
		b := brushObj{kind: bsHatch, color: c, hatch: hatch}
		p.brush = &b
	case 3, 5, 6:
		if cbBmi > 0 && e.has(offBmi, cbBmi) && e.has(offBits, cbBits) {
			if dib := e.readDIB(e.rbuf[offBmi:offBmi+cbBmi], e.rbuf[offBits:offBits+cbBits]); dib != nil {
				p.brush = &brushObj{kind: bsDIB, dib: dib, color: c}
				p.color = color.NRGBA{}
				p.color = color.NRGBA{}
			}
		}
	}
	e.newObject(h, object{kind: objPen, pen: p})
}

func (e *emfInterp) createBrush() {
	h := e.u32(8)
	style := e.u32(12)
	c := colorRef(e.u32(16))
	hatch := int(e.u32(20))
	b := brushObj{color: c}
	switch style {
	case 0:
		b.kind = bsSolid
	case 1:
		b.kind = bsNull
	case 2:
		b.kind, b.hatch = bsHatch, hatch
	default:
		e.warn("brush style is not supported; the brush is ignored")
		return
	}
	e.newObject(h, object{kind: objBrush, brush: b})
}

func (e *emfInterp) createDIBBrush(typ int) {
	h := e.u32(8)
	var usage uint32
	var offBmi, cbBmi, offBits, cbBits int
	if typ == emrCreateDIBPatternBrush {
		// EMR_CREATEDIBPATTERNBRUSHPT: ihBrush, iUsage, offBmi, cbBmi, offBits, cbBits
		usage = e.u32(12)
		offBmi, cbBmi, offBits, cbBits = int(e.u32(16)), int(e.u32(20)), int(e.u32(24)), int(e.u32(28))
	} else {
		usage = e.u32(12)
		offBmi, cbBmi, offBits, cbBits = int(e.u32(16)), int(e.u32(20)), int(e.u32(24)), int(e.u32(28))
	}
	if !e.has(offBmi, cbBmi) || !e.has(offBits, cbBits) {
		e.warn("pattern brush bitmap lies outside its record; the brush is ignored")
		return
	}
	dib := e.readDIB(e.rbuf[offBmi:offBmi+cbBmi], e.rbuf[offBits:offBits+cbBits])
	if dib == nil {
		return
	}
	b := brushObj{kind: bsDIB, dib: dib, usage: usage}
	if typ == emrCreateMonoBrush {
		b.kind = bsMono
	}
	e.newObject(h, object{kind: objBrush, brush: b})
}

// readDIB decodes a bitmap, charging the pixel budget; nil (with a warning)
// when it cannot be read.
func (e *emfInterp) readDIB(info, bits []byte) *DIB {
	dib, err := parseDIB(info, bits, e.lim.MaxBitmapPixels)
	if err != nil {
		if _, ok := err.(*dibLimit); ok {
			e.warn("bitmap is larger than the bitmap pixel limit; it is skipped")
		} else {
			e.warn("bitmap cannot be read; it is skipped")
		}
		return nil
	}
	e.bmpPix += int64(dib.Width) * int64(dib.Height)
	if e.bmpPix > e.lim.MaxTotalBitmapPixels {
		e.fail(limitErr("total bitmap pixels", e.bmpPix, e.lim.MaxTotalBitmapPixels))
		return nil
	}
	e.addWork(int64(dib.Width) * int64(dib.Height) / 64)
	return dib
}

func (e *emfInterp) createFont() {
	h := e.u32(8)
	if !e.has(8+4+60, 0) {
		return
	}
	f := FontSpec{
		Height: float64(e.i32(12)), Width: float64(e.i32(16)), Escapement: int(e.i32(20)),
		Orientation: int(e.i32(24)), Weight: int(e.i32(28)),
		Italic: e.rbuf[32] != 0, Underline: e.rbuf[33] != 0, StrikeOut: e.rbuf[34] != 0,
		CharSet: int(e.rbuf[35]), Quality: int(e.rbuf[38]), PitchAndFamily: int(e.rbuf[39]),
	}
	f.FaceName = utf16z(e.rbuf, 40, 32)
	e.newObject(h, object{kind: objFont, font: f})
}

// utf16z reads up to max UTF-16 code units at o, stopping at NUL.
func utf16z(b []byte, o, max int) string {
	var u []uint16
	for i := 0; i < max && o+2*i+2 <= len(b); i++ {
		c := le16(b, o+2*i)
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return decodeUTF16(u)
}

// ---------------------------------------------------------------- resolving

func (e *emfInterp) brushSpec(b brushObj) Paint {
	d := &e.dc
	switch b.kind {
	case bsSolid:
		return SolidPaint{b.color}
	case bsNull:
		return nil
	case bsHatch:
		var bg *color.NRGBA
		if d.bkMode == 2 {
			c := d.bkColor
			bg = &c
		}
		k := HatchKind(b.hatch)
		if b.hatch < 0 || b.hatch > 5 {
			k = HatchHorizontal
		}
		return HatchPaint{Kind: k, Foreground: b.color, Background: bg, Origin: d.brushOrg}
	case bsDIB, bsMono:
		return PatternPaint{Bitmap: b.dib, Foreground: d.textColor, Background: d.bkColor, Origin: d.brushOrg, UseTextColors: b.kind == bsMono}
	}
	return nil
}

// penSpec resolves the selected pen; ok is false for a null pen.
func (e *emfInterp) penSpec() (PenSpec, bool) {
	d := &e.dc
	p := d.pen.pen
	style := p.style & 0xF
	if style == 5 {
		return PenSpec{}, false
	}
	var gap *color.NRGBA
	if d.bkMode == 2 {
		c := d.bkColor
		gap = &c
	}
	ps := PenSpec{Color: p.color, Cap: CapRound, Join: JoinRound, MiterLimit: d.miter}
	cosmetic := false
	if !p.ext {
		cosmetic = p.width <= 1
	} else {
		cosmetic = p.style&0xF0000 == 0
	}
	if cosmetic {
		ps.IsCosmetic, ps.Width = true, 1
		switch style {
		case 1:
			ps.Dashes = []float64{18, 6}
		case 2:
			ps.Dashes = []float64{3, 3}
		case 3:
			ps.Dashes = []float64{9, 6, 3, 6}
		case 4:
			ps.Dashes = []float64{9, 3, 3, 3, 3, 3}
		case 7:
			ps.Dashes = append([]float64(nil), p.dashes...)
		}
		if ps.Dashes != nil {
			ps.GapColor = gap
		}
	} else {
		ps.Width = p.width
		if p.ext {
			switch p.style & 0xF00 {
			case 0x100:
				ps.Cap = CapSquare
			case 0x200:
				ps.Cap = CapFlat
			}
			switch p.style & 0xF000 {
			case 0x1000:
				ps.Join = JoinBevel
			case 0x2000:
				ps.Join = JoinMiter
			}
			w := p.width
			switch style {
			case 1:
				ps.Dashes = []float64{3 * w, w}
			case 2:
				ps.Dashes = []float64{w, w}
			case 3:
				ps.Dashes = []float64{3 * w, w, w, w}
			case 4:
				ps.Dashes = []float64{3 * w, w, w, w, w, w}
			case 7:
				ps.Dashes = append([]float64(nil), p.dashes...)
			}
			if ps.Dashes != nil && style != 7 && ps.Cap != CapFlat {
				// The cap belongs to the dash: it grows by half the width at both
				// ends, so the dash shrinks and the gap grows by the width.
				for i := range ps.Dashes {
					if i%2 == 0 {
						ps.Dashes[i] = math.Max(0, ps.Dashes[i]-w)
					} else {
						ps.Dashes[i] += w
					}
				}
			}
			if ps.Dashes != nil {
				ps.GapColor = gap
			}
		}
	}
	if p.brush != nil {
		ps.Paint = e.brushSpec(*p.brush)
	}
	return ps, true
}
