package metafile

import (
	"encoding/binary"
	"image/color"
	"math"
	"unicode/utf16"
)

// EMF record types ([MS-EMF] 2.1.1).
const (
	emrHeader                 = 1
	emrPolyBezier             = 2
	emrPolygon                = 3
	emrPolyline               = 4
	emrPolyBezierTo           = 5
	emrPolylineTo             = 6
	emrPolyPolyline           = 7
	emrPolyPolygon            = 8
	emrSetWindowExtEx         = 9
	emrSetWindowOrgEx         = 10
	emrSetViewportExtEx       = 11
	emrSetViewportOrgEx       = 12
	emrSetBrushOrgEx          = 13
	emrEOF                    = 14
	emrSetPixelV              = 15
	emrSetMapperFlags         = 16
	emrSetMapMode             = 17
	emrSetBkMode              = 18
	emrSetPolyFillMode        = 19
	emrSetROP2                = 20
	emrSetStretchBltMode      = 21
	emrSetTextAlign           = 22
	emrSetColorAdjustment     = 23
	emrSetTextColor           = 24
	emrSetBkColor             = 25
	emrOffsetClipRgn          = 26
	emrMoveToEx               = 27
	emrSetMetaRgn             = 28
	emrExcludeClipRect        = 29
	emrIntersectClipRect      = 30
	emrScaleViewportExtEx     = 31
	emrScaleWindowExtEx       = 32
	emrSaveDC                 = 33
	emrRestoreDC              = 34
	emrSetWorldTransform      = 35
	emrModifyWorldTransform   = 36
	emrSelectObject           = 37
	emrCreatePen              = 38
	emrCreateBrushIndirect    = 39
	emrDeleteObject           = 40
	emrAngleArc               = 41
	emrEllipse                = 42
	emrRectangle              = 43
	emrRoundRect              = 44
	emrArc                    = 45
	emrChord                  = 46
	emrPie                    = 47
	emrSelectPalette          = 48
	emrCreatePalette          = 49
	emrSetPaletteEntries      = 50
	emrResizePalette          = 51
	emrRealizePalette         = 52
	emrExtFloodFill           = 53
	emrLineTo                 = 54
	emrArcTo                  = 55
	emrPolyDraw               = 56
	emrSetArcDirection        = 57
	emrSetMiterLimit          = 58
	emrBeginPath              = 59
	emrEndPath                = 60
	emrCloseFigure            = 61
	emrFillPath               = 62
	emrStrokeAndFillPath      = 63
	emrStrokePath             = 64
	emrFlattenPath            = 65
	emrWidenPath              = 66
	emrSelectClipPath         = 67
	emrAbortPath              = 68
	emrComment                = 70
	emrFillRgn                = 71
	emrFrameRgn               = 72
	emrInvertRgn              = 73
	emrPaintRgn               = 74
	emrExtSelectClipRgn       = 75
	emrBitBlt                 = 76
	emrStretchBlt             = 77
	emrMaskBlt                = 78
	emrPlgBlt                 = 79
	emrSetDIBitsToDevice      = 80
	emrStretchDIBits          = 81
	emrExtCreateFontIndirectW = 82
	emrExtTextOutA            = 83
	emrExtTextOutW            = 84
	emrPolyBezier16           = 85
	emrPolygon16              = 86
	emrPolyline16             = 87
	emrPolyBezierTo16         = 88
	emrPolylineTo16           = 89
	emrPolyPolyline16         = 90
	emrPolyPolygon16          = 91
	emrPolyDraw16             = 92
	emrCreateMonoBrush        = 93
	emrCreateDIBPatternBrush  = 94
	emrExtCreatePen           = 95
	emrPolyTextOutA           = 96
	emrPolyTextOutW           = 97
	emrSetICMMode             = 98
	emrCreateColorSpace       = 99
	emrSetColorSpace          = 100
	emrDeleteColorSpace       = 101
	emrGLSRecord              = 102
	emrGLSBoundedRecord       = 103
	emrPixelFormat            = 104
	emrDrawEscape             = 105
	emrExtEscape              = 106
	emrSmallTextOut           = 108
	emrForceUFIMapping        = 109
	emrNamedEscape            = 110
	emrColorCorrectPalette    = 111
	emrSetICMProfileA         = 112
	emrSetICMProfileW         = 113
	emrAlphaBlend             = 114
	emrSetLayout              = 115
	emrTransparentBlt         = 116
	emrGradientFill           = 118
	emrSetLinkedUFIs          = 119
	emrSetTextJustification   = 120
	emrColorMatchToTargetW    = 121
	emrCreateColorSpaceW      = 122
	emrCharExtra              = 0xFF01 // internal: SetTextCharacterExtra, which EMF has no record for
)

type object struct {
	kind  uint8 // objNone, objPen, objBrush, objFont
	pen   penObj
	brush brushObj
	font  FontSpec
}

const (
	objNone uint8 = iota
	objPen
	objBrush
	objFont
	objOther
)

type penObj struct {
	style   uint32 // PS_* with end cap, join and type bits (extended pens)
	width   float64
	color   color.NRGBA
	brush   *brushObj // extended pen with a brush
	dashes  []float64
	ext     bool
	hasUser bool
}

type brushObj struct {
	kind  uint8 // bsSolid, bsNull, bsHatch, bsDIB, bsMono
	color color.NRGBA
	hatch int
	dib   *DIB
	usage uint32
}

const (
	bsSolid uint8 = iota
	bsNull
	bsHatch
	bsDIB
	bsMono
)

// dcState is the part of the device context SaveDC keeps.
type dcState struct {
	mapMode            int
	winOrg, winExt     Point
	vpOrg, vpExt       Point
	world              Matrix
	pen, brush         object
	font               FontSpec
	hasFont            bool
	textColor, bkColor color.NRGBA
	bkMode             int
	textAlign          uint32
	polyFill           int
	rop2               MixMode
	stretch            StretchMode
	arcDir             int
	miter              float64
	brushOrg           Point
	pos                Point
	charExtra          float64
	breakExtra         float64
	breakCount         int
	layout             uint32
}

type pathBracket struct {
	open    bool
	b       *OutlineBuilder
	hasText bool
}

type emfInterp struct {
	totalKey totalKey // the last arguments of total and its result
	totalVal Matrix
	totalOK  bool
	data     []byte
	cfg      *readConfig
	lim      Limits
	info     Info
	out      []Command
	diags    []Diagnostic
	rec      int // index of the record being read
	rtype    int
	rbuf     []byte // the current record, header included

	dc    dcState
	stack []dcState
	objs  map[uint32]*object
	nobj  int

	br     pathBracket
	work   int64
	bmpPix int64

	devW, devH float64
	mmW, mmH   float64
	plus       *plusState
	depth      int
	err        error
	recCount   int
	getDC      bool
	exclusive  bool // WMF: boxes already exclude their right and bottom edges
	lastT      Matrix
	lastOnce   bool
	tstack     []tstate
}

func (e *emfInterp) fail(err error) {
	if e.err == nil {
		e.err = err
	}
}

func (e *emfInterp) addWork(n int64) bool {
	if err := e.cfg.cancelled(); err != nil {
		e.fail(err)
		return false
	}
	e.work += n
	if e.work > e.lim.MaxWork {
		e.fail(limitErr("work", e.work, e.lim.MaxWork))
		return false
	}
	return true
}

func (e *emfInterp) emit(c Command) {
	if len(e.out) >= e.lim.MaxCommands {
		e.fail(limitErr("commands", int64(len(e.out))+1, int64(e.lim.MaxCommands)))
		return
	}
	e.out = append(e.out, c)
}

func (e *emfInterp) diag(sev Severity, msg string) {
	d := Diagnostic{Base: Base{e.rec}, Severity: sev, Message: msg, RecordType: e.rtype}
	e.diags = append(e.diags, d)
	e.emit(d)
}

func (e *emfInterp) warn(msg string) { e.diag(SeverityWarning, msg) }
func (e *emfInterp) note(msg string) { e.diag(SeverityInfo, msg) }

// emfInfo reads the header record.
func emfInfo(data []byte) (Info, error) {
	if !IsEMF(data) || len(data) < 8 {
		return Info{}, formatErr("not an EMF file")
	}
	size := int(le32(data, 4))
	if size < 88 || size > len(data) || size%4 != 0 && size < 100 {
		if size < 88 || size > len(data) {
			return Info{}, formatErr("EMF header record is damaged")
		}
	}
	var in Info
	in.Kind = KindEMF
	i32 := func(o int) float64 { return float64(int32(le32(data, o))) }
	in.DeviceBounds = Rect{i32(8), i32(12), i32(16), i32(20)}
	in.Frame = Rect{i32(24), i32(28), i32(32), i32(36)}
	in.RecordCount = int(le32(data, 52))
	nDesc, offDesc := int(le32(data, 64)), int(le32(data, 68))
	in.DeviceWidth, in.DeviceHeight = int(int32(le32(data, 72))), int(int32(le32(data, 76)))
	in.DeviceWidthMM, in.DeviceHeightMM = i32(80), i32(84)
	if nDesc > 0 && offDesc >= 88 && offDesc+nDesc*2 <= size {
		u := make([]uint16, nDesc)
		for i := range u {
			u[i] = le16(data, offDesc+2*i)
		}
		for i, c := range u {
			if c == 0 {
				u[i] = ' '
			}
		}
		for len(u) > 0 && u[len(u)-1] == ' ' {
			u = u[:len(u)-1]
		}
		in.Description = string(utf16.Decode(u))
	}
	// Picture rectangle: the frame (0.01 mm) in reference-device pixels.
	pxX, pxY := 0.0, 0.0
	if in.DeviceWidthMM > 0 && in.DeviceHeightMM > 0 {
		pxX = float64(in.DeviceWidth) / in.DeviceWidthMM / 100
		pxY = float64(in.DeviceHeight) / in.DeviceHeightMM / 100
	}
	f := in.Frame.Normalized()
	pr := Rect{f.Left * pxX, f.Top * pxY, f.Right * pxX, f.Bottom * pxY}
	if !(pr.Width() > 0 && pr.Height() > 0) || math.IsInf(pr.Width(), 0) || math.IsInf(pr.Height(), 0) || pr.Width() > 1e7 || pr.Height() > 1e7 {
		b := in.DeviceBounds.Normalized()
		pr = Rect{b.Left, b.Top, b.Right + 1, b.Bottom + 1}
	}
	in.PictureRectangle = pr
	// EMF+ header: the first record after the header is a comment "EMF+"
	// holding EmfPlusHeader (type 0x4001); its flags bit 0 marks a dual file.
	if size+8 <= len(data) && le32(data, size) == emrComment {
		rs := int(le32(data, size+4))
		if rs >= 8+4+12 && size+rs <= len(data) && le32(data, size+12) == 0x2B464D45 && le16(data, size+16) == 0x4001 {
			in.HasEMFPlus = true
			in.IsEMFPlusOnly = le16(data, size+18)&1 == 0
		}
	}
	return in, nil
}

func parseEMF(data []byte, cfg *readConfig, depth int) (*Document, error) {
	info, err := emfInfo(data)
	if err != nil {
		return nil, err
	}
	e := newEMFInterp(data, cfg, info)
	e.depth = depth
	e.out = append(e.out, BeginPicture{Base: Base{-1}, Info: info})
	e.run()
	if e.err != nil {
		return nil, e.err
	}
	return &Document{info: info, cmds: e.out, diags: e.diags, passes: e.lim.MaxPaintPasses}, nil
}

func newEMFInterp(data []byte, cfg *readConfig, info Info) *emfInterp {
	e := &emfInterp{data: data, cfg: cfg, lim: cfg.limits, info: info, objs: map[uint32]*object{}}
	e.devW, e.devH = float64(info.DeviceWidth), float64(info.DeviceHeight)
	e.mmW, e.mmH = info.DeviceWidthMM, info.DeviceHeightMM
	if !(e.devW > 0 && e.devH > 0 && e.mmW > 0 && e.mmH > 0) {
		e.devW, e.devH, e.mmW, e.mmH = 1024, 768, 270.93, 203.2
	}
	e.resetDC()
	return e
}

func (e *emfInterp) resetDC() {
	e.dc = dcState{
		mapMode: 1, winExt: pt(1, 1), vpExt: pt(1, 1), world: Identity,
		textColor: color.NRGBA{A: 255}, bkColor: color.NRGBA{255, 255, 255, 255}, bkMode: 2,
		polyFill: 1, rop2: MixCopyPen, stretch: StretchBlackOnWhite, arcDir: 1, miter: 10,
	}
	e.dc.pen = e.stock(7)
	e.dc.brush = e.stock(0)
}

func (e *emfInterp) run() {
	data := e.data
	off := 0
	for off+8 <= len(data) {
		typ := int(le32(data, off))
		size := int(le32(data, off+4))
		e.rec, e.rtype = e.recCount, typ
		if e.recCount >= e.lim.MaxRecords {
			e.fail(limitErr("records", int64(e.recCount)+1, int64(e.lim.MaxRecords)))
			return
		}
		if !e.addWork(1) {
			return
		}
		if size < 8 || size%4 != 0 {
			e.diag(SeverityError, "record size is not valid; the rest of the file is ignored")
			return
		}
		if off+size > len(data) {
			e.warn("record is cut short by the end of the file")
			return
		}
		e.rbuf = data[off : off+size]
		e.recCount++
		if typ == emrEOF {
			return
		}
		e.record(typ)
		if e.err != nil {
			return
		}
		off += size
	}
}

// helpers reading the current record's body (offset 8 on).

func (e *emfInterp) u32(o int) uint32 {
	if o < 0 || o+4 > len(e.rbuf) {
		return 0
	}
	return binary.LittleEndian.Uint32(e.rbuf[o:])
}

func (e *emfInterp) i32(o int) int32 { return int32(e.u32(o)) }

func (e *emfInterp) f32(o int) float64 {
	v := float64(math.Float32frombits(e.u32(o)))
	return v
}

func (e *emfInterp) has(o, n int) bool { return o >= 0 && n >= 0 && o+n <= len(e.rbuf) }

func (e *emfInterp) pt(o int) Point { return pt(float64(e.i32(o)), float64(e.i32(o+4))) }

func (e *emfInterp) rectAt(o int) Rect {
	return Rect{float64(e.i32(o)), float64(e.i32(o + 4)), float64(e.i32(o + 8)), float64(e.i32(o + 12))}
}

func colorRef(v uint32) color.NRGBA {
	return color.NRGBA{R: byte(v), G: byte(v >> 8), B: byte(v >> 16), A: 255}
}

func (e *emfInterp) stock(n int) object {
	switch n {
	case 0:
		return object{kind: objBrush, brush: brushObj{kind: bsSolid, color: color.NRGBA{255, 255, 255, 255}}}
	case 1:
		return object{kind: objBrush, brush: brushObj{kind: bsSolid, color: color.NRGBA{192, 192, 192, 255}}}
	case 2:
		return object{kind: objBrush, brush: brushObj{kind: bsSolid, color: color.NRGBA{128, 128, 128, 255}}}
	case 3:
		return object{kind: objBrush, brush: brushObj{kind: bsSolid, color: color.NRGBA{64, 64, 64, 255}}}
	case 4:
		return object{kind: objBrush, brush: brushObj{kind: bsSolid, color: color.NRGBA{A: 255}}}
	case 5:
		return object{kind: objBrush, brush: brushObj{kind: bsNull}}
	case 6:
		return object{kind: objPen, pen: penObj{width: 1, color: color.NRGBA{255, 255, 255, 255}}}
	case 7:
		return object{kind: objPen, pen: penObj{width: 1, color: color.NRGBA{A: 255}}}
	case 8:
		return object{kind: objPen, pen: penObj{style: 5, width: 1}}
	case 18:
		return object{kind: objBrush, brush: brushObj{kind: bsSolid, color: color.NRGBA{255, 255, 255, 255}}}
	case 19:
		return object{kind: objPen, pen: penObj{width: 1, color: color.NRGBA{A: 255}}}
	case 10, 11, 12, 13, 14, 16, 17:
		face := "System"
		h := -13.0
		switch n {
		case 11, 16:
			face = "Courier New"
		case 12:
			face = "Arial"
			h = -12
		case 17:
			face = "Tahoma"
			h = -11
		}
		return object{kind: objFont, font: FontSpec{FaceName: face, Height: h, Weight: 400, PitchAndFamily: 0}}
	}
	return object{kind: objOther}
}

// pageMatrix is the logical-to-device map of the mapping mode, window and
// viewport ([MS-EMF] 2.1.21 MapMode).
func (e *emfInterp) pageMatrix() Matrix {
	d := &e.dc
	var sx, sy float64
	pxX, pxY := e.devW/e.mmW, e.devH/e.mmH // pixels per millimetre
	switch d.mapMode {
	case 2:
		sx, sy = pxX*0.1, -pxY*0.1
	case 3:
		sx, sy = pxX*0.01, -pxY*0.01
	case 4:
		sx, sy = pxX*0.254, -pxY*0.254
	case 5:
		sx, sy = pxX*0.0254, -pxY*0.0254
	case 6:
		sx, sy = pxX*25.4/1440, -pxY*25.4/1440
	case 7, 8:
		sx, sy = safeDiv(d.vpExt.X, d.winExt.X), safeDiv(d.vpExt.Y, d.winExt.Y)
		if d.mapMode == 7 {
			ax, ay := math.Abs(sx), math.Abs(sy)
			m := math.Min(ax, ay)
			sx, sy = math.Copysign(m, sx), math.Copysign(m, sy)
		}
	default:
		sx, sy = 1, 1
	}
	return Matrix{sx, 0, 0, sy, d.vpOrg.X - d.winOrg.X*sx, d.vpOrg.Y - d.winOrg.Y*sy}
}

func safeDiv(a, b float64) float64 {
	if b == 0 {
		return 1
	}
	return a / b
}

// total is the logical-to-device matrix in force.
func (e *emfInterp) total() Matrix {
	d := &e.dc
	k := totalKey{d.mapMode, d.winOrg, d.winExt, d.vpOrg, d.vpExt, d.world}
	if e.totalOK && k == e.totalKey {
		return e.totalVal
	}
	m := d.world.Mul(e.pageMatrix())
	e.totalKey, e.totalVal, e.totalOK = k, m, true
	return m
}

// totalKey is what total depends on in the device context (the page size
// is fixed for the whole file), so a repeated call returns the last result.
type totalKey struct {
	mapMode                      int
	winOrg, winExt, vpOrg, vpExt Point
	world                        Matrix
}

// ensureTransform writes a SetTransform when the matrix in force differs from
// the last one the stream carries.
func (e *emfInterp) ensureTransform() Matrix {
	t := e.total()
	e.setTransform(t)
	return t
}

// setTransform writes a SetTransform when m differs from the matrix the stream
// has in force.
func (e *emfInterp) setTransform(m Matrix) {
	if !e.lastOnce || m != e.lastT {
		e.emit(SetTransform{Base: Base{e.rec}, Transform: m})
		e.lastT, e.lastOnce = m, true
	}
}

// save writes a Save and remembers the transform in force, which Restore brings back.
func (e *emfInterp) save() {
	e.emit(Save{Base{e.rec}})
	e.tstack = append(e.tstack, tstate{e.lastT, e.lastOnce})
}

func (e *emfInterp) restore() {
	e.emit(Restore{Base{e.rec}})
	if n := len(e.tstack); n > 0 {
		e.lastT, e.lastOnce = e.tstack[n-1].m, e.tstack[n-1].once
		e.tstack = e.tstack[:n-1]
	}
}

type tstate struct {
	m    Matrix
	once bool
}

func (e *emfInterp) selectObject(h uint32) {
	if h&0x80000000 != 0 {
		o := e.stock(int(h & 0x7FFFFFFF))
		e.applySelect(o)
		return
	}
	o, ok := e.objs[h]
	if !ok {
		e.warn("SelectObject names an object that does not exist")
		return
	}
	e.applySelect(*o)
}

func (e *emfInterp) applySelect(o object) {
	switch o.kind {
	case objPen:
		e.dc.pen = o
	case objBrush:
		e.dc.brush = o
	case objFont:
		e.dc.font, e.dc.hasFont = o.font, true
	}
}

func (e *emfInterp) newObject(h uint32, o object) {
	if int(h) >= e.lim.MaxObjects || h == 0 && false {
		e.warn("object handle is beyond the object limit; the object is ignored")
		return
	}
	if _, exists := e.objs[h]; !exists {
		if e.nobj >= e.lim.MaxObjects {
			e.warn("too many objects; the object is ignored")
			return
		}
		e.nobj++
	}
	cp := o
	e.objs[h] = &cp
}

// transformVec maps a vector (no translation) through m.
func transformVec(m Matrix, v Point) Point { return pt(v.X*m[0]+v.Y*m[2], v.X*m[1]+v.Y*m[3]) }
