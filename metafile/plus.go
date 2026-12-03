package metafile

import (
	"fmt"
	"image/color"
	"math"
)

// EMF+ record types ([MS-EMFPLUS] 2.1.1.1).
const (
	plusHeader               = 0x4001
	plusEOF                  = 0x4002
	plusComment              = 0x4003
	plusGetDC                = 0x4004
	plusMultiFormatStart     = 0x4005
	plusMultiFormatSection   = 0x4006
	plusMultiFormatEnd       = 0x4007
	plusObject               = 0x4008
	plusClear                = 0x4009
	plusFillRects            = 0x400A
	plusDrawRects            = 0x400B
	plusFillPolygon          = 0x400C
	plusDrawLines            = 0x400D
	plusFillEllipse          = 0x400E
	plusDrawEllipse          = 0x400F
	plusFillPie              = 0x4010
	plusDrawPie              = 0x4011
	plusDrawArc              = 0x4012
	plusFillRegion           = 0x4013
	plusFillPath             = 0x4014
	plusDrawPath             = 0x4015
	plusFillClosedCurve      = 0x4016
	plusDrawClosedCurve      = 0x4017
	plusDrawCurve            = 0x4018
	plusDrawBeziers          = 0x4019
	plusDrawImage            = 0x401A
	plusDrawImagePoints      = 0x401B
	plusDrawString           = 0x401C
	plusSetRenderingOrigin   = 0x401D
	plusSetAntiAliasMode     = 0x401E
	plusSetTextRenderingHint = 0x401F
	plusSetTextContrast      = 0x4020
	plusSetInterpolationMode = 0x4021
	plusSetPixelOffsetMode   = 0x4022
	plusSetCompositingMode   = 0x4023
	plusSetCompositingQual   = 0x4024
	plusSave                 = 0x4025
	plusRestore              = 0x4026
	plusBeginContainer       = 0x4027
	plusBeginContainerNoPar  = 0x4028
	plusEndContainer         = 0x4029
	plusSetWorldTransform    = 0x402A
	plusResetWorldTransform  = 0x402B
	plusMultiplyWorld        = 0x402C
	plusTranslateWorld       = 0x402D
	plusScaleWorld           = 0x402E
	plusRotateWorld          = 0x402F
	plusSetPageTransform     = 0x4030
	plusResetClip            = 0x4031
	plusSetClipRect          = 0x4032
	plusSetClipPath          = 0x4033
	plusSetClipRegion        = 0x4034
	plusOffsetClip           = 0x4035
	plusDrawDriverString     = 0x4036
	plusStrokeFillPath       = 0x4037
	plusSerializableObject   = 0x4038
	plusSetTSGraphics        = 0x4039
	plusSetTSClip            = 0x403A
)

func pt(x, y float64) Point { return Point{X: x, Y: y} }

// plusBuf reads little-endian values from a record's data. A read past the end
// returns zero and marks the record damaged, so parsers need no bounds check
// of their own.
type plusBuf struct {
	b   []byte
	bad bool
}

func (r *plusBuf) has(o, n int) bool {
	if o < 0 || n < 0 || o > len(r.b) || n > len(r.b)-o {
		r.bad = true
		return false
	}
	return true
}

func (r *plusBuf) u32(o int) uint32 {
	if !r.has(o, 4) {
		return 0
	}
	return le32(r.b, o)
}

func (r *plusBuf) i32(o int) int32 { return int32(r.u32(o)) }

func (r *plusBuf) u16(o int) uint16 {
	if !r.has(o, 2) {
		return 0
	}
	return le16(r.b, o)
}

func (r *plusBuf) f32(o int) float64 {
	v := float64(math.Float32frombits(r.u32(o)))
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func (r *plusBuf) argb(o int) color.NRGBA {
	v := r.u32(o)
	return color.NRGBA{R: byte(v >> 16), G: byte(v >> 8), B: byte(v), A: byte(v >> 24)}
}

func (r *plusBuf) matrix(o int) Matrix {
	return Matrix{r.f32(o), r.f32(o + 4), r.f32(o + 8), r.f32(o + 12), r.f32(o + 16), r.f32(o + 20)}
}

func (r *plusBuf) slice(o, n int) []byte {
	if !r.has(o, n) {
		return nil
	}
	return r.b[o : o+n]
}

type plusSaved struct {
	index                  uint32
	world, page, container Matrix
}

type plusPending struct {
	typ   int
	total int
	buf   []byte
}

type plusState struct {
	gdiOff                 bool
	dpi                    float64
	world, page, container Matrix
	stack                  []plusSaved
	objs                   [256]*plusObj
	nobj                   int
	pending                map[int]*plusPending
	hints                  RenderingHints
	hintsSent              bool
}

func newPlusState() *plusState {
	return &plusState{
		dpi: 96, world: Identity, page: Identity, container: Identity,
		pending: map[int]*plusPending{},
		hints:   RenderingHints{Interpolation: InterpBilinear, TextContrast: 4000},
	}
}

// total is the map from EMF+ world coordinates to picture device units: the
// world transform, then the page transform, then the container's base
// ([MS-EMFPLUS] 2.3.6 and 2.3.7).
func (s *plusState) total() Matrix { return s.world.Mul(s.page).Mul(s.container) }

func (e *emfInterp) diagType(sev Severity, msg string, rec, rtype int) {
	d := Diagnostic{Base: Base{rec}, Severity: sev, Message: msg, RecordType: rtype}
	e.diags = append(e.diags, d)
	e.emit(d)
}

// plusRecords walks the EMF+ records of one EMR_COMMENT (data follows the
// "EMF+" identifier). Once EMF+ records are seen the GDI records are skipped
// until a GetDC record asks for them ([MS-EMFPLUS] 2.3.3.2).
func (e *emfInterp) plusRecords(data []byte) {
	if e.plus == nil {
		e.plus = newPlusState()
	}
	ps := e.plus
	ps.gdiOff = true
	e.getDC = false
	if !ps.hintsSent {
		ps.hintsSent = true
		e.diagType(SeverityInfo, "The file holds EMF+ records: they are interpreted, and the GDI records are played only inside GetDC sections.", e.rec, 1)
		h := ps.hints
		h.Base = Base{e.rec}
		e.emit(h)
	}
	pos := 0
	for pos+12 <= len(data) && e.err == nil {
		typ, flags := int(le16(data, pos)), int(le16(data, pos+2))
		size, dsize := int64(le32(data, pos+4)), int64(le32(data, pos+8))
		if size < 12 || int64(pos)+size > int64(len(data)) || dsize > size-12 {
			e.diagType(SeverityWarning, "an EMF+ record runs past its comment", e.rec, typ)
			return
		}
		if !e.addWork(1) {
			return
		}
		body := &plusBuf{b: data[pos+12 : pos+12+int(dsize)]}
		e.rtype = typ
		e.plusRecord(ps, typ, flags, body)
		if body.bad && e.err == nil {
			e.warn(fmt.Sprintf("EMF+ record 0x%04x is damaged; skipped", typ))
		}
		pos += int(size)
	}
}

func (e *emfInterp) plusSync(ps *plusState) { e.setTransform(ps.total()) }

func (e *emfInterp) plusFill(ps *plusState, p Outline, rule FillRule, br Paint) {
	if br == nil || p.IsEmpty() {
		return
	}
	e.plusSync(ps)
	e.emit(FillPath{Base: Base{e.rec}, Path: p, Rule: rule, Paint: br, Mix: MixCopyPen})
}

func (e *emfInterp) plusStroke(ps *plusState, p Outline, pen PenSpec) {
	if p.IsEmpty() {
		return
	}
	e.plusSync(ps)
	e.emit(StrokePath{Base: Base{e.rec}, Path: p, Pen: pen, Mix: MixCopyPen})
}

// plusBrushArg reads the brush a record names: its flags' bit 15 says the
// four bytes at o are an ARGB colour, otherwise an object id.
func (e *emfInterp) plusBrushArg(ps *plusState, flags int, b *plusBuf, o int) (Paint, bool) {
	if flags&0x8000 != 0 {
		return SolidPaint{b.argb(o)}, true
	}
	id := b.u32(o)
	if id < 256 {
		if ob := ps.objs[id]; ob != nil && ob.brush != nil {
			return ob.brush, true
		}
	}
	e.warn("EMF+ record names a brush that is not defined; it is skipped")
	return nil, false
}

func (e *emfInterp) plusPenArg(ps *plusState, id uint32) (PenSpec, bool) {
	if id < 256 {
		if ob := ps.objs[id]; ob != nil && ob.kind == plusObjPen {
			return ob.pen, true
		}
	}
	e.warn("EMF+ record names a pen that is not defined; it is skipped")
	return PenSpec{}, false
}

func (e *emfInterp) plusPathArg(ps *plusState, id int) (*plusPath, bool) {
	if id >= 0 && id < 256 {
		if ob := ps.objs[id]; ob != nil && ob.kind == plusObjPath {
			return ob.path, true
		}
	}
	e.warn("EMF+ record names a path that is not defined; it is skipped")
	return nil, false
}

// plusPoints reads count points: 16-bit integers when the record's compressed
// flag (bit 14) is set, else single-precision pairs.
func (e *emfInterp) plusPoints(b *plusBuf, o, count, flags int) []Point {
	size := 8
	if flags&0x4000 != 0 {
		size = 4
	}
	if count < 0 || count > e.lim.MaxPathPoints || !b.has(o, count*size) {
		b.bad = true
		return nil
	}
	if !e.addWork(int64(count)) {
		return nil
	}
	pts := make([]Point, count)
	for i := range pts {
		if size == 4 {
			pts[i] = pt(float64(int16(b.u16(o+4*i))), float64(int16(b.u16(o+4*i+2))))
		} else {
			pts[i] = pt(b.f32(o+8*i), b.f32(o+8*i+4))
		}
	}
	return pts
}

func (e *emfInterp) plusRects(b *plusBuf, o, count, flags int) []Rect {
	size := 16
	if flags&0x4000 != 0 {
		size = 8
	}
	if count < 0 || count > e.lim.MaxRegionRectangles || !b.has(o, count*size) {
		b.bad = true
		return nil
	}
	if !e.addWork(int64(count)) {
		return nil
	}
	rs := make([]Rect, count)
	for i := range rs {
		var x, y, w, h float64
		if size == 8 {
			x, y, w, h = float64(int16(b.u16(o+8*i))), float64(int16(b.u16(o+8*i+2))), float64(int16(b.u16(o+8*i+4))), float64(int16(b.u16(o+8*i+6)))
		} else {
			x, y, w, h = b.f32(o+16*i), b.f32(o+16*i+4), b.f32(o+16*i+8), b.f32(o+16*i+12)
		}
		rs[i] = Rect{x, y, x + w, y + h}
	}
	return rs
}

func plusRectPath(r Rect) Outline {
	pb := newOutlineBuilder(8)
	pb.Rect(r.Left, r.Top, r.Right, r.Bottom)
	p, _ := pb.Build()
	return p
}

func plusPolygon(pts []Point, closed bool) Outline {
	pb := newOutlineBuilder(len(pts) + 2)
	for i, p := range pts {
		if i == 0 {
			pb.MoveTo(p)
		} else {
			pb.LineTo(p)
		}
	}
	if closed {
		pb.Close()
	}
	p, _ := pb.Build()
	return p
}

func (e *emfInterp) plusHint(ps *plusState) {
	h := ps.hints
	h.Base = Base{e.rec}
	e.emit(h)
}

func (e *emfInterp) plusRecord(ps *plusState, typ, flags int, b *plusBuf) {
	switch typ {
	case plusHeader:
		ps.dpi = float64(b.u32(8))
		if ps.dpi <= 0 || ps.dpi > 1e6 {
			ps.dpi = 96
		}
	case plusEOF, plusComment, plusSetTSGraphics, plusSetTSClip:
	case plusGetDC:
		e.getDC = true
	case plusMultiFormatStart, plusMultiFormatSection, plusMultiFormatEnd:
		e.warn("multi-format EMF+ records are not supported")
	case plusSerializableObject:
		e.warn("EMF+ serializable objects are not supported")
	case plusStrokeFillPath:
		e.warn("EmfPlusStrokeFillPath has no defined layout and is skipped")
	case plusObject:
		e.plusObjectRecord(ps, flags, b)
	case plusClear:
		e.emit(Clear{Base: Base{e.rec}, Color: b.argb(0)})
	case plusSetAntiAliasMode:
		ps.hints.Smoothing = flags&1 != 0
		e.plusHint(ps)
	case plusSetRenderingOrigin:
		ps.hints.RenderingOrigin = pt(float64(b.i32(0)), float64(b.i32(4)))
		e.plusHint(ps)
	case plusSetTextRenderingHint:
		ps.hints.TextHint = flags & 0xFF
		e.plusHint(ps)
	case plusSetTextContrast:
		ps.hints.TextContrast = flags & 0xFFF
		e.plusHint(ps)
	case plusSetInterpolationMode:
		// InterpolationMode 5 is nearest neighbour; every other mode samples smoothly.
		ps.hints.Interpolation = InterpBilinear
		if flags&0xFF == 5 {
			ps.hints.Interpolation = InterpNearest
		}
		e.plusHint(ps)
	case plusSetPixelOffsetMode:
		m := flags & 0xFF
		ps.hints.PixelOffsetHalf = m == 2 || m == 4
		e.plusHint(ps)
	case plusSetCompositingMode:
		ps.hints.SourceCopy = flags&0xFF == 1
		e.plusHint(ps)
	case plusSetCompositingQual:
		ps.hints.CompositingQuality = flags & 0xFF
		e.plusHint(ps)
	case plusFillRects:
		br, ok := e.plusBrushArg(ps, flags, b, 0)
		if !ok {
			return
		}
		for _, r := range e.plusRects(b, 8, int(b.u32(4)), flags) {
			e.plusFill(ps, plusRectPath(r), NonZero, br)
		}
	case plusDrawRects:
		pen, ok := e.plusPenArg(ps, uint32(flags&0xFF))
		if !ok {
			return
		}
		for _, r := range e.plusRects(b, 4, int(b.u32(0)), flags) {
			e.plusStroke(ps, plusRectPath(r), pen)
		}
	case plusFillPolygon:
		br, ok := e.plusBrushArg(ps, flags, b, 0)
		if !ok {
			return
		}
		pts := e.plusPoints(b, 8, int(b.u32(4)), flags)
		e.plusFill(ps, plusPolygon(pts, true), EvenOdd, br)
	case plusDrawLines:
		pen, ok := e.plusPenArg(ps, uint32(flags&0xFF))
		if !ok {
			return
		}
		pts := e.plusPoints(b, 4, int(b.u32(0)), flags)
		e.plusStroke(ps, plusPolygon(pts, flags&0x2000 != 0), pen)
	case plusFillEllipse:
		br, ok := e.plusBrushArg(ps, flags, b, 0)
		if !ok {
			return
		}
		for _, r := range e.plusRects(b, 4, 1, flags) {
			e.plusFill(ps, ellipseFigure(r), NonZero, br)
		}
	case plusDrawEllipse:
		pen, ok := e.plusPenArg(ps, uint32(flags&0xFF))
		if !ok {
			return
		}
		for _, r := range e.plusRects(b, 0, 1, flags) {
			e.plusStroke(ps, ellipseFigure(r), pen)
		}
	case plusFillPie:
		br, ok := e.plusBrushArg(ps, flags, b, 0)
		if !ok {
			return
		}
		start, sweep := b.f32(4), b.f32(8)
		for _, r := range e.plusRects(b, 12, 1, flags) {
			e.plusFill(ps, plusArcPath(r, start, sweep, true), NonZero, br)
		}
	case plusDrawPie, plusDrawArc:
		pen, ok := e.plusPenArg(ps, uint32(flags&0xFF))
		if !ok {
			return
		}
		start, sweep := b.f32(0), b.f32(4)
		for _, r := range e.plusRects(b, 8, 1, flags) {
			e.plusStroke(ps, plusArcPath(r, start, sweep, typ == plusDrawPie), pen)
		}
	case plusFillRegion:
		br, ok := e.plusBrushArg(ps, flags, b, 0)
		if !ok {
			return
		}
		if p, rule, ok := e.plusRegionPath(ps, flags&0xFF); ok {
			e.plusFill(ps, p, rule, br)
		}
	case plusFillPath:
		br, ok := e.plusBrushArg(ps, flags, b, 0)
		if !ok {
			return
		}
		if po, ok := e.plusPathArg(ps, flags&0xFF); ok {
			rule := EvenOdd
			if po.winding {
				rule = NonZero
			}
			e.plusFill(ps, po.path, rule, br)
		}
	case plusDrawPath:
		pen, ok := e.plusPenArg(ps, b.u32(0))
		if !ok {
			return
		}
		if po, ok := e.plusPathArg(ps, flags&0xFF); ok {
			e.plusStroke(ps, po.path, pen)
		}
	case plusFillClosedCurve:
		br, ok := e.plusBrushArg(ps, flags, b, 0)
		if !ok {
			return
		}
		pts := e.plusPoints(b, 12, int(b.u32(8)), flags)
		rule := EvenOdd
		if flags&0x2000 != 0 {
			rule = NonZero
		}
		e.plusFill(ps, plusCardinal(pts, b.f32(4), true), rule, br)
	case plusDrawClosedCurve:
		pen, ok := e.plusPenArg(ps, uint32(flags&0xFF))
		if !ok {
			return
		}
		pts := e.plusPoints(b, 8, int(b.u32(4)), flags)
		e.plusStroke(ps, plusCardinal(pts, b.f32(0), true), pen)
	case plusDrawCurve:
		pen, ok := e.plusPenArg(ps, uint32(flags&0xFF))
		if !ok {
			return
		}
		tension, off, segs := b.f32(0), int(b.u32(4)), int(b.u32(8))
		pts := e.plusPoints(b, 16, int(b.u32(12)), flags)
		if off < 0 || segs < 0 || off > len(pts) || segs+1 > len(pts)-off {
			b.bad = true
			return
		}
		e.plusStroke(ps, plusCardinal(pts[off:off+segs+1], tension, false), pen)
	case plusDrawBeziers:
		pen, ok := e.plusPenArg(ps, uint32(flags&0xFF))
		if !ok {
			return
		}
		pts := e.plusPoints(b, 4, int(b.u32(0)), flags)
		if len(pts) == 0 {
			return
		}
		pb := newOutlineBuilder(len(pts) + 1)
		pb.MoveTo(pts[0])
		for i := 1; i+2 < len(pts); i += 3 {
			pb.CubicTo(pts[i], pts[i+1], pts[i+2])
		}
		p, _ := pb.Build()
		e.plusStroke(ps, p, pen)
	case plusDrawImage, plusDrawImagePoints:
		e.plusDrawImage(ps, typ, flags, b)
	case plusDrawString:
		e.plusDrawString(ps, flags, b)
	case plusDrawDriverString:
		e.plusDrawDriverString(ps, flags, b)
	case plusSave:
		e.plusPush(ps, b.u32(0))
	case plusBeginContainer:
		dx, dy, dw, dh := b.f32(0), b.f32(4), b.f32(8), b.f32(12)
		sx, sy, sw, sh := b.f32(16), b.f32(20), b.f32(24), b.f32(28)
		parent := ps.total()
		if !e.plusPush(ps, b.u32(32)) {
			return
		}
		// The source rectangle maps onto the destination rectangle in the
		// parent's coordinates; the page unit is taken as pixels.
		scx, scy := safeDivOne(dw, sw), safeDivOne(dh, sh)
		base := Matrix{scx, 0, 0, scy, dx - sx*scx, dy - sy*scy}
		ps.container, ps.world, ps.page = base.Mul(parent), Identity, Identity
	case plusBeginContainerNoPar:
		parent := ps.total()
		if !e.plusPush(ps, b.u32(0)) {
			return
		}
		ps.container, ps.world, ps.page = parent, Identity, Identity
	case plusRestore, plusEndContainer:
		e.plusPop(ps, b.u32(0))
	case plusSetWorldTransform:
		ps.world = b.matrix(0)
	case plusResetWorldTransform:
		ps.world = Identity
	case plusMultiplyWorld:
		e.plusApply(ps, flags, b.matrix(0))
	case plusTranslateWorld:
		e.plusApply(ps, flags, Matrix{1, 0, 0, 1, b.f32(0), b.f32(4)})
	case plusScaleWorld:
		e.plusApply(ps, flags, Matrix{b.f32(0), 0, 0, b.f32(4), 0, 0})
	case plusRotateWorld:
		a := b.f32(0) * math.Pi / 180
		c, s := math.Cos(a), math.Sin(a)
		e.plusApply(ps, flags, Matrix{c, s, -s, c, 0, 0})
	case plusSetPageTransform:
		// PageUnit: 1 display (1/75 inch), 2 pixel, 3 point, 4 inch, 5 document
		// (1/300 inch), 6 millimetre; the dpi is the header's.
		per := map[int]float64{1: ps.dpi / 75, 2: 1, 3: ps.dpi / 72, 4: ps.dpi, 5: ps.dpi / 300, 6: ps.dpi / 25.4}[flags&0xFF]
		if per == 0 {
			per = 1
		}
		s := per * b.f32(0)
		ps.page = Matrix{s, 0, 0, s, 0, 0}
	case plusResetClip:
		e.emit(Clip{Base: Base{e.rec}, Mode: ClipReset})
	case plusSetClipRect:
		r := Rect{b.f32(0), b.f32(4), b.f32(0) + b.f32(8), b.f32(4) + b.f32(12)}
		e.plusClip(ps, flags, plusRectPath(r), NonZero)
	case plusSetClipPath:
		if po, ok := e.plusPathArg(ps, flags&0xFF); ok {
			rule := EvenOdd
			if po.winding {
				rule = NonZero
			}
			e.plusClip(ps, flags, po.path, rule)
		}
	case plusSetClipRegion:
		id := flags & 0xFF
		if ob := ps.objs[id]; ob != nil && ob.kind == plusObjRegion && len(ob.region.nodes) > 0 && ob.region.nodes[0].kind == rgnInfinite {
			e.emit(Clip{Base: Base{e.rec}, Mode: ClipReset})
			return
		}
		if p, rule, ok := e.plusRegionPath(ps, id); ok {
			e.plusClip(ps, flags, p, rule)
		}
	case plusOffsetClip:
		e.emit(OffsetClip{Base: Base{e.rec}, Delta: pt(b.f32(0), b.f32(4))})
	default:
		e.warn(fmt.Sprintf("EMF+ record 0x%04x is not supported", typ))
	}
}

func safeDivOne(a, b float64) float64 {
	if b == 0 || a/b != a/b || math.IsInf(a/b, 0) {
		return 1
	}
	return a / b
}

// plusApply combines x with the world transform: the A flag (bit 13) says x
// is applied after the current transform, otherwise before it.
func (e *emfInterp) plusApply(ps *plusState, flags int, x Matrix) {
	if flags&0x2000 != 0 {
		ps.world = ps.world.Mul(x)
	} else {
		ps.world = x.Mul(ps.world)
	}
}

func (e *emfInterp) plusPush(ps *plusState, index uint32) bool {
	if len(ps.stack) >= e.lim.MaxSaveDepth {
		e.fail(limitErr("save depth", int64(len(ps.stack))+1, int64(e.lim.MaxSaveDepth)))
		return false
	}
	ps.stack = append(ps.stack, plusSaved{index, ps.world, ps.page, ps.container})
	e.save()
	return true
}

func (e *emfInterp) plusPop(ps *plusState, index uint32) {
	for k := len(ps.stack) - 1; k >= 0; k-- {
		if ps.stack[k].index != index {
			continue
		}
		for len(ps.stack) > k {
			s := ps.stack[len(ps.stack)-1]
			ps.stack = ps.stack[:len(ps.stack)-1]
			ps.world, ps.page, ps.container = s.world, s.page, s.container
			e.restore()
		}
		return
	}
	e.warn("EMF+ Restore names a state that was not saved")
}

// plusClip combines a path in world units with the clip. Complement is
// replaced by Replace, as the interpreter documents.
func (e *emfInterp) plusClip(ps *plusState, flags int, p Outline, rule FillRule) {
	mode := [...]ClipMode{ClipReplace, ClipIntersect, ClipUnion, ClipXor, ClipExclude, ClipReplace}
	m := (flags >> 8) & 0xF
	if m == 5 {
		e.warn("the Complement combine mode is read as Replace")
	}
	cm := ClipReplace
	if m < len(mode) {
		cm = mode[m]
	}
	e.emit(Clip{Base: Base{e.rec}, Mode: cm, Path: p.Transform(ps.total()), Rule: rule})
}

// plusCardinal builds a cardinal spline: the tangent at a point is the tension
// times (next - previous), the Bézier controls sit a third of a tangent from
// each end, and an open spline's end tangents use the one neighbour.
func plusCardinal(pts []Point, tension float64, closed bool) Outline {
	n := len(pts)
	if n < 2 {
		return Outline{}
	}
	tangent := func(i int) Point {
		var a, c Point
		if closed {
			a, c = pts[(i-1+n)%n], pts[(i+1)%n]
		} else {
			a, c = pts[0], pts[n-1]
			if i > 0 {
				a = pts[i-1]
			}
			if i < n-1 {
				c = pts[i+1]
			}
		}
		return pt(tension*(c.X-a.X), tension*(c.Y-a.Y))
	}
	pb := newOutlineBuilder(3*n + 2)
	pb.MoveTo(pts[0])
	segs := n - 1
	if closed {
		segs = n
	}
	for i := 0; i < segs; i++ {
		j := (i + 1) % n
		ti, tj := tangent(i), tangent(j)
		pb.CubicTo(pt(pts[i].X+ti.X/3, pts[i].Y+ti.Y/3), pt(pts[j].X-tj.X/3, pts[j].Y-tj.Y/3), pts[j])
	}
	if closed {
		pb.Close()
	}
	p, _ := pb.Build()
	return p
}

// plusArcPath draws an arc or pie. [MS-EMFPLUS] angles are degrees clockwise
// from the x axis, measured as rays from the ellipse's centre; they are
// converted to the ellipse's parametric angle.
func plusArcPath(r Rect, start, sweep float64, pie bool) Outline {
	r = r.Normalized()
	cx, cy, rx, ry := (r.Left+r.Right)/2, (r.Top+r.Bottom)/2, r.Width()/2, r.Height()/2
	param := func(phi float64) float64 { return math.Atan2(rx*math.Sin(phi), ry*math.Cos(phi)) }
	t0 := param(start * math.Pi / 180)
	var delta float64
	if math.Abs(sweep) >= 360 {
		delta = math.Copysign(2*math.Pi, sweep)
	} else {
		delta = param((start+sweep)*math.Pi/180) - t0
		if sweep > 0 {
			delta = math.Mod(math.Mod(delta, 2*math.Pi)+2*math.Pi, 2*math.Pi)
		} else {
			delta = -math.Mod(math.Mod(-delta, 2*math.Pi)+2*math.Pi, 2*math.Pi)
		}
	}
	pb := newOutlineBuilder(64)
	sp := pt(cx+rx*math.Cos(t0), cy+ry*math.Sin(t0))
	if pie {
		pb.MoveTo(pt(cx, cy)).LineTo(sp)
	} else {
		pb.MoveTo(sp)
	}
	arcSegments(pb, cx, cy, rx, ry, t0, delta)
	if pie {
		pb.Close()
	}
	p, _ := pb.Build()
	return p
}
