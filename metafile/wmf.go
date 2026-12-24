package metafile

import (
	"fmt"
	"math"
)

// WMF function numbers ([MS-WMF] 2.1.1.1) the translator reads.
const (
	wmfEOF                = 0x0000
	wmfSetBkColor         = 0x0201
	wmfSetBkMode          = 0x0102
	wmfSetMapMode         = 0x0103
	wmfSetROP2            = 0x0104
	wmfSetRelAbs          = 0x0105
	wmfSetPolyFillMode    = 0x0106
	wmfSetStretchBltMode  = 0x0107
	wmfSetTextCharExtra   = 0x0108
	wmfSetTextColor       = 0x0209
	wmfSetTextJustify     = 0x020A
	wmfSetWindowOrg       = 0x020B
	wmfSetWindowExt       = 0x020C
	wmfSetViewportOrg     = 0x020D
	wmfSetViewportExt     = 0x020E
	wmfOffsetWindowOrg    = 0x020F
	wmfOffsetViewportOrg  = 0x0211
	wmfScaleWindowExt     = 0x0410
	wmfScaleViewportExt   = 0x0412
	wmfSaveDC             = 0x001E
	wmfRestoreDC          = 0x0127
	wmfSetTextAlign       = 0x012E
	wmfSetMapperFlags     = 0x0231
	wmfSelectPalette      = 0x0234
	wmfEscape             = 0x0626
	wmfCreatePenIndirect  = 0x02FA
	wmfCreateBrushIndirct = 0x02FC
	wmfCreateFontIndirect = 0x02FB
	wmfCreatePalette      = 0x00F7
	wmfCreateRegion       = 0x06FF
	wmfDibCreatePatBrush  = 0x0142
	wmfCreatePatternBrush = 0x01F9
	wmfSelectObject       = 0x012D
	wmfDeleteObject       = 0x01F0
	wmfMoveTo             = 0x0214
	wmfLineTo             = 0x0213
	wmfPolygon            = 0x0324
	wmfPolyline           = 0x0325
	wmfPolyPolygon        = 0x0538
	wmfRectangle          = 0x041B
	wmfEllipse            = 0x0418
	wmfRoundRect          = 0x061C
	wmfArc                = 0x0817
	wmfPie                = 0x081A
	wmfChord              = 0x0830
	wmfSetPixel           = 0x041F
	wmfTextOut            = 0x0521
	wmfExtTextOut         = 0x0A32
	wmfPatBlt             = 0x061D
	wmfDibBitBlt          = 0x0940
	wmfDibStretchBlt      = 0x0B41
	wmfStretchDIB         = 0x0F43
	wmfSetDIBitsToDevice  = 0x0D33
	wmfBitBlt             = 0x0922
	wmfStretchBlt         = 0x0B23
	wmfIntersectClipRect  = 0x0416
	wmfExcludeClipRect    = 0x0415
	wmfOffsetClipRgn      = 0x0220
	wmfSelectClipRegion   = 0x012C
	wmfFillRegion         = 0x0228
	wmfFrameRegion        = 0x0429
	wmfPaintRegion        = 0x012B
	wmfInvertRegion       = 0x012A
	wmfFloodFill          = 0x0419
	wmfExtFloodFill       = 0x0548
)

type wmfRec struct {
	fn uint16
	p  []byte
}

type wmfFile struct {
	box       [4]int // placeable bounding box (l, t, r, b), valid when placeable
	placeable bool
	inch      int
	recs      []wmfRec
	truncated bool
}

// wmfParse reads the header ([MS-WMF] 2.2.2.1 and 2.2.2.6) and slices the
// records. A record whose size is below 3 words or runs past the end of the
// data ends the list and marks the file truncated.
func wmfParse(data []byte, maxRecords int) (*wmfFile, error) {
	f := &wmfFile{inch: 96}
	pos := 0
	if len(data) >= 4 && le32(data, 0) == 0x9AC6CDD7 {
		if len(data) < 22+18 {
			return nil, formatErr("not a WMF header")
		}
		f.box = [4]int{int(int16(le16(data, 6))), int(int16(le16(data, 8))), int(int16(le16(data, 10))), int(int16(le16(data, 12)))}
		if v := int(le16(data, 14)); v != 0 {
			f.inch = v
		}
		f.placeable = f.box[2]-f.box[0] > 0 && f.box[3]-f.box[1] > 0
		pos = 22
	}
	if len(data) < pos+18 {
		return nil, formatErr("not a WMF header")
	}
	if t, hs := le16(data, pos), le16(data, pos+2); (t != 1 && t != 2) || hs != 9 {
		return nil, formatErr("not a WMF header")
	}
	pos += 18
	for pos+6 <= len(data) {
		size, fn := int64(le32(data, pos)), le16(data, pos+4)
		if size < 3 || pos+int(size)*2 > len(data) || int(size) > len(data) {
			f.truncated = true
			return f, nil
		}
		if len(f.recs) >= maxRecords {
			return nil, limitErr("records", int64(len(f.recs))+1, int64(maxRecords))
		}
		f.recs = append(f.recs, wmfRec{fn, data[pos+6 : pos+int(size)*2]})
		pos += int(size) * 2
		if fn == wmfEOF {
			return f, nil
		}
	}
	f.truncated = true
	return f, nil
}

func (f *wmfFile) windowExt() (h, w int16, ok bool) {
	for _, r := range f.recs {
		if r.fn == wmfSetWindowExt && len(r.p) >= 4 {
			return int16(le16(r.p, 0)), int16(le16(r.p, 2)), true
		}
	}
	return 0, 0, false
}

// drawnBounds is the extent of the coordinates of rectangle, ellipse and
// rounded-rectangle records, used to size a file that states no size.
func (f *wmfFile) drawnBounds() (b [4]int, ok bool) {
	for _, r := range f.recs {
		var k int
		switch r.fn {
		case wmfRectangle, wmfEllipse:
			k = 0
		case wmfRoundRect:
			k = 4
		default:
			continue
		}
		if len(r.p) < k+8 {
			continue
		}
		bo, ri, to, le := int(int16(le16(r.p, k))), int(int16(le16(r.p, k+2))), int(int16(le16(r.p, k+4))), int(int16(le16(r.p, k+6)))
		if !ok {
			b, ok = [4]int{le, to, le, to}, true
		}
		b[0], b[2] = min(b[0], le, ri), max(b[2], le, ri)
		b[1], b[3] = min(b[1], to, bo), max(b[3], to, bo)
	}
	return
}

// wmfLayout gives the picture size in pixels at 96 per inch and the window
// the drawing starts in: a placeable file is its bounding box divided by the
// units per inch; without a header the first SetWindowExt, else the drawn
// bounds, else 256 x 256.
func (f *wmfFile) layout() (w, h float64, bbox [4]int) {
	switch {
	case f.placeable:
		l, t, r, b := f.box[0], f.box[1], f.box[2], f.box[3]
		return float64(r-l) * 96 / float64(f.inch), float64(b-t) * 96 / float64(f.inch), [4]int{l, t, r - l, b - t}
	default:
		if wh, ww, ok := f.windowExt(); ok {
			return math.Abs(float64(ww)), math.Abs(float64(wh)), [4]int{0, 0, int(ww), int(wh)}
		}
		if d, ok := f.drawnBounds(); ok {
			return float64(d[2] - d[0]), float64(d[3] - d[1]), [4]int{d[0], d[1], d[2] - d[0], d[3] - d[1]}
		}
	}
	return 256, 256, [4]int{0, 0, 256, 256}
}

func wmfInfoOf(f *wmfFile) Info {
	w, h, _ := f.layout()
	const mmW, mmH = 1024.0 / 96 * 25.4, 768.0 / 96 * 25.4
	return Info{
		Kind: KindWMF, DeviceBounds: Rect{0, 0, math.Round(w) - 1, math.Round(h) - 1},
		Frame:       Rect{0, 0, w / 96 * 2540, h / 96 * 2540},
		DeviceWidth: 1024, DeviceHeight: 768, DeviceWidthMM: mmW, DeviceHeightMM: mmH,
		PictureRectangle: Rect{0, 0, w, h}, RecordCount: len(f.recs),
	}
}

func wmfInfo(data []byte) (Info, error) {
	f, err := wmfParse(data, DefaultLimits().MaxRecords)
	if err != nil {
		return Info{}, err
	}
	return wmfInfoOf(f), nil
}

// wmfEmbedded reassembles an enhanced metafile carried in
// META_ESCAPE records of the ENHANCED_METAFILE kind ([MS-WMF] 2.3.6.25;
// the piece sits at offset 44 of each record and the pieces concatenate in file
// order). ok is false when the file carries none. A
// declared size above max, or chunks that disagree, set err; no memory is
// allocated for a size above the limit.
func (f *wmfFile) embedded(max int) (emf []byte, ok bool, err error) {
	var total int64 = -1
	for _, r := range f.recs {
		p := r.p
		if r.fn != wmfEscape || len(p) < 38 || le16(p, 0) != 0x000F || le32(p, 4) != 0x43464D57 || le32(p, 8) != 1 {
			continue
		}
		cur, size := int64(le32(p, 26)), int64(le32(p, 34))
		if total < 0 {
			total = size
			if total > int64(max) {
				return nil, true, limitErr("embedded EMF bytes", total, int64(max))
			}
			emf = make([]byte, 0, min(total, 1<<20))
		} else if size != total {
			return nil, true, formatErr("embedded EMF chunks disagree about the size")
		}
		if cur < 0 || 38+cur > int64(len(p)) || int64(len(emf))+cur > total {
			return nil, true, formatErr("embedded EMF chunk is damaged")
		}
		// RemainingBytes counts the EMF bytes still to come after this chunk;
		// a value that disagrees with the chunks seen so far means the
		// sequence is not trustworthy and the WMF records are played instead.
		if int64(le32(p, 30)) != total-int64(len(emf))-cur {
			return nil, true, formatErr("embedded EMF chunk disagrees about the bytes remaining")
		}
		emf = append(emf, p[38:38+cur]...)
	}
	if total < 0 {
		return nil, false, nil
	}
	if int64(len(emf)) != total {
		return nil, true, formatErr("embedded EMF is incomplete")
	}
	return emf, true, nil
}

func parseWMF(data []byte, cfg *readConfig, depth int) (*Document, error) {
	f, err := wmfParse(data, cfg.limits.MaxRecords)
	if err != nil {
		return nil, err
	}
	info := wmfInfoOf(f)
	var embedNote string
	if !cfg.noEmbedded {
		emf, found, eerr := f.embedded(cfg.limits.MaxEmbeddedEMFBytes)
		if found && eerr == nil {
			doc, perr := parseEMF(emf, cfg, depth)
			if cerr := cfg.cancelled(); cerr != nil {
				return nil, cerr
			}
			if perr == nil {
				doc.info.Kind = KindWMF
				if len(doc.cmds) > 0 {
					if bp, ok := doc.cmds[0].(BeginPicture); ok {
						bp.Info.Kind = KindWMF
						doc.cmds[0] = bp
					}
				}
				return doc, nil
			}
			embedNote = "the embedded enhanced metafile is damaged; the WMF records are played"
		} else if found {
			embedNote = "the embedded enhanced metafile is not used (" + eerr.Error() + "); the WMF records are played"
		}
	}
	w, h, bbox := f.layout()
	e := newEMFInterp(nil, cfg, info)
	e.exclusive = true
	e.depth = depth
	e.out = append(e.out, BeginPicture{Base: Base{-1}, Info: info})
	if embedNote != "" {
		e.rec, e.rtype = 0, wmfEscape
		e.warn(embedNote)
	}
	t := &wmfTr{e: e, vpW: int(math.Round(w)), vpH: int(math.Round(h))}
	t.winOrg = [2]int{bbox[0], bbox[1]}
	t.winExt = [2]int{bbox[2], bbox[3]}
	if t.winExt[0] == 0 {
		t.winExt[0] = 1
	}
	if t.winExt[1] == 0 {
		t.winExt[1] = 1
	}
	t.vpExt = [2]int{t.vpW, t.vpH}
	e.rec = -1
	t.ints(emrSetMapMode, 8)
	t.syncMap()
	for i, r := range f.recs {
		if e.err != nil {
			break
		}
		if !e.addWork(1) {
			break
		}
		e.rec, e.rtype = i, int(r.fn)
		t.translate(r.fn, r.p)
	}
	if e.err != nil {
		return nil, e.err
	}
	if f.truncated {
		e.rec, e.rtype = len(f.recs), 0
		e.warn("the file is truncated")
	}
	return &Document{info: info, cmds: e.out, diags: e.diags, passes: e.lim.MaxPaintPasses}, nil
}

// wmfObj is one slot of the WMF object table.
type wmfObj struct {
	kind    uint8 // 1 pen, 2 brush, 3 font, 4 palette, 5 region
	regions []Rect
}

type wmfTr struct {
	e              *emfInterp
	vpW, vpH       int
	winOrg, winExt [2]int
	vpOrg, vpExt   [2]int
	objs           []*wmfObj
}

func (t *wmfTr) play(typ int, body []byte) {
	n := 8 + len(body)
	b := make([]byte, n+(-n)&3)
	putLE32(b, 0, uint32(typ))
	putLE32(b, 4, uint32(len(b)))
	copy(b[8:], body)
	t.e.rbuf = b
	t.e.record(typ)
}

func putLE32(b []byte, o int, v uint32) {
	b[o], b[o+1], b[o+2], b[o+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}

func i32bytes(v ...int32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		putLE32(b, 4*i, uint32(x))
	}
	return b
}

func (t *wmfTr) ints(typ int, v ...int32) { t.play(typ, i32bytes(v...)) }

func (t *wmfTr) syncMap() {
	t.ints(emrSetWindowOrgEx, int32(t.winOrg[0]), int32(t.winOrg[1]))
	t.ints(emrSetWindowExtEx, int32(t.winExt[0]), int32(t.winExt[1]))
	t.ints(emrSetViewportOrgEx, int32(t.vpOrg[0]), int32(t.vpOrg[1]))
	t.ints(emrSetViewportExtEx, int32(t.vpExt[0]), int32(t.vpExt[1]))
}

// alloc takes the lowest free slot, as GDI does.
func (t *wmfTr) alloc(o *wmfObj) (int, bool) {
	for i, s := range t.objs {
		if s == nil {
			t.objs[i] = o
			return i, true
		}
	}
	if len(t.objs) >= t.e.lim.MaxObjects {
		t.e.warn("too many objects; the object is ignored")
		return 0, false
	}
	t.objs = append(t.objs, o)
	return len(t.objs) - 1, true
}

func (t *wmfTr) obj(i int) *wmfObj {
	if i < 0 || i >= len(t.objs) {
		return nil
	}
	return t.objs[i]
}

// rd reads little-endian values from a record's parameters; anything past the
// end reads as zero and marks the record damaged.
type wmfRd struct {
	p   []byte
	bad bool
}

func (r *wmfRd) s16(o int) int32 {
	if o < 0 || o+2 > len(r.p) {
		r.bad = true
		return 0
	}
	return int32(int16(le16(r.p, o)))
}

func (r *wmfRd) u16(o int) uint32 {
	if o < 0 || o+2 > len(r.p) {
		r.bad = true
		return 0
	}
	return uint32(le16(r.p, o))
}

func (r *wmfRd) u32(o int) uint32 {
	if o < 0 || o+4 > len(r.p) {
		r.bad = true
		return 0
	}
	return le32(r.p, o)
}

func (t *wmfTr) translate(fn uint16, p []byte) {
	r := &wmfRd{p: p}
	t.dispatch(fn, r)
	if r.bad {
		t.e.warn(fmt.Sprintf("record 0x%04x is damaged; skipped", fn))
	}
}

func (t *wmfTr) dispatch(fn uint16, r *wmfRd) {
	e := t.e
	switch fn {
	case wmfSaveDC:
		t.play(emrSaveDC, nil)
	case wmfRestoreDC:
		t.ints(emrRestoreDC, r.s16(0))
	case wmfSetMapMode:
		t.ints(emrSetMapMode, int32(r.u16(0)))
	case wmfSetWindowOrg:
		t.winOrg = [2]int{int(r.s16(2)), int(r.s16(0))}
		t.syncMap()
	case wmfSetWindowExt:
		t.winExt = [2]int{int(r.s16(2)), int(r.s16(0))}
		t.syncMap()
	case wmfSetViewportOrg:
		t.vpOrg = [2]int{int(r.s16(2)), int(r.s16(0))}
		t.syncMap()
	case wmfSetViewportExt:
		t.vpExt = [2]int{int(r.s16(2)), int(r.s16(0))}
		t.syncMap()
	case wmfOffsetWindowOrg:
		t.winOrg = [2]int{t.winOrg[0] + int(r.s16(2)), t.winOrg[1] + int(r.s16(0))}
		t.syncMap()
	case wmfOffsetViewportOrg:
		t.vpOrg = [2]int{t.vpOrg[0] + int(r.s16(2)), t.vpOrg[1] + int(r.s16(0))}
		t.syncMap()
	case wmfScaleWindowExt, wmfScaleViewportExt:
		yd, yn, xd, xn := int(r.s16(0)), int(r.s16(2)), int(r.s16(4)), int(r.s16(6))
		ext := &t.winExt
		if fn == wmfScaleViewportExt {
			ext = &t.vpExt
		}
		if xd != 0 {
			ext[0] = ext[0] * xn / xd
		}
		if yd != 0 {
			ext[1] = ext[1] * yn / yd
		}
		t.syncMap()
	case wmfSetBkMode:
		t.ints(emrSetBkMode, int32(r.u16(0)))
	case wmfSetBkColor:
		t.ints(emrSetBkColor, int32(r.u32(0)))
	case wmfSetTextColor:
		t.ints(emrSetTextColor, int32(r.u32(0)))
	case wmfSetTextAlign:
		t.ints(emrSetTextAlign, int32(r.u16(0)))
	case wmfSetTextCharExtra:
		t.ints(emrCharExtra, r.s16(0))
	case wmfSetTextJustify:
		t.ints(emrSetTextJustification, r.s16(2), r.s16(0))
	case wmfSetPolyFillMode:
		t.ints(emrSetPolyFillMode, int32(r.u16(0)))
	case wmfSetROP2:
		t.ints(emrSetROP2, int32(r.u16(0)))
	case wmfSetStretchBltMode:
		t.ints(emrSetStretchBltMode, int32(r.u16(0)))
	case wmfSetRelAbs, wmfSetMapperFlags, wmfSelectPalette, wmfEOF, wmfEscape,
		0x0035, 0x0036, 0x0037, 0x0139, 0x0436, 0x0149:
		// Palette work, mapper flags, relative/absolute mode, layout and
		// printer escapes do not change what is drawn.
	case wmfCreatePenIndirect:
		if i, ok := t.alloc(&wmfObj{kind: 1}); ok {
			t.ints(emrCreatePen, int32(i+1), int32(r.u16(0)), r.s16(2), r.s16(4), int32(r.u32(6)))
		}
	case wmfCreateBrushIndirct:
		if i, ok := t.alloc(&wmfObj{kind: 2}); ok {
			style := r.u16(0)
			if style <= 2 {
				t.ints(emrCreateBrushIndirect, int32(i+1), int32(style), int32(r.u32(2)), int32(r.u16(6)))
			} else {
				t.ints(emrCreateBrushIndirect, int32(i+1), 1, 0, 0)
			}
		}
	case wmfCreateFontIndirect:
		t.createFont(r)
	case wmfCreatePalette:
		t.alloc(&wmfObj{kind: 4})
	case wmfCreateRegion:
		t.alloc(&wmfObj{kind: 5, regions: t.region(r.p)})
	case wmfDibCreatePatBrush:
		if i, ok := t.alloc(&wmfObj{kind: 2}); ok {
			bmi, bits, good := wmfSplitDIB(r.p, 4)
			if !good {
				t.ints(emrCreateBrushIndirect, int32(i+1), 1, 0, 0)
				e.warn("pattern brush bitmap is damaged; the brush is hollow")
				return
			}
			fixed := 32
			body := i32bytes(int32(i+1), int32(r.u16(2)), int32(fixed), int32(len(bmi)), int32(fixed+len(bmi)), int32(len(bits)))
			t.play(emrCreateDIBPatternBrush, append(append(body, bmi...), bits...))
		}
	case wmfCreatePatternBrush:
		if i, ok := t.alloc(&wmfObj{kind: 2}); ok {
			t.ints(emrCreateBrushIndirect, int32(i+1), 0, 0, 0)
			e.warn("CreatePatternBrush is approximated by a solid brush")
		}
	case wmfSelectObject:
		i := int(r.u16(0))
		o := t.obj(i)
		switch {
		case o == nil:
			e.warn(fmt.Sprintf("SelectObject names object %d, which does not exist", i))
		case o.kind == 5:
			t.selectClip(o.regions)
		case o.kind != 4:
			t.ints(emrSelectObject, int32(i+1))
		}
	case wmfDeleteObject:
		i := int(r.u16(0))
		if o := t.obj(i); o != nil {
			t.objs[i] = nil
			if o.kind >= 1 && o.kind <= 3 {
				t.ints(emrDeleteObject, int32(i+1))
			}
		} else {
			e.warn(fmt.Sprintf("DeleteObject names object %d, which does not exist", i))
		}
	case wmfMoveTo:
		t.ints(emrMoveToEx, r.s16(2), r.s16(0))
	case wmfLineTo:
		t.ints(emrLineTo, r.s16(2), r.s16(0))
	case wmfPolygon, wmfPolyline:
		n := int(r.s16(0))
		if n < 0 || 2+4*n > len(r.p) {
			r.bad = true
			return
		}
		body := append(i32bytes(0, 0, 0, 0, int32(n)), r.p[2:2+4*n]...)
		if fn == wmfPolygon {
			t.play(emrPolygon16, body)
		} else {
			t.play(emrPolyline16, body)
		}
	case wmfPolyPolygon:
		n := int(r.u16(0))
		if 2+2*n > len(r.p) {
			r.bad = true
			return
		}
		total := 0
		counts := make([]int32, n)
		for i := range counts {
			counts[i] = int32(le16(r.p, 2+2*i))
			total += int(counts[i])
		}
		off := 2 + 2*n
		if off+4*total > len(r.p) {
			r.bad = true
			return
		}
		body := append(i32bytes(0, 0, 0, 0, int32(n), int32(total)), i32bytes(counts...)...)
		t.play(emrPolyPolygon16, append(body, r.p[off:off+4*total]...))
	case wmfRectangle, wmfEllipse:
		b, ri, to, l := r.s16(0), r.s16(2), r.s16(4), r.s16(6)
		typ := emrRectangle
		if fn == wmfEllipse {
			typ = emrEllipse
		}
		t.ints(typ, l, to, ri, b)
	case wmfRoundRect:
		h, w, b, ri, to, l := r.s16(0), r.s16(2), r.s16(4), r.s16(6), r.s16(8), r.s16(10)
		t.ints(emrRoundRect, l, to, ri, b, w, h)
	case wmfArc, wmfPie, wmfChord:
		ye, xe, ys, xs, b, ri, to, l := r.s16(0), r.s16(2), r.s16(4), r.s16(6), r.s16(8), r.s16(10), r.s16(12), r.s16(14)
		typ := map[uint16]int{wmfArc: emrArc, wmfPie: emrPie, wmfChord: emrChord}[fn]
		t.ints(typ, l, to, ri, b, xs, ys, xe, ye)
	case wmfSetPixel:
		t.ints(emrSetPixelV, r.s16(6), r.s16(4), int32(r.u32(0)), 0)
	case wmfTextOut:
		n := int(r.s16(0))
		if n < 0 || 2+n > len(r.p) {
			r.bad = true
			return
		}
		off := 2 + n + n%2
		y, x := r.s16(off), r.s16(off+2)
		t.textOut(r.p[2:2+n], x, y, 0, nil, [4]int32{})
	case wmfExtTextOut:
		y, x, n, opts := r.s16(0), r.s16(2), int(r.u16(4)), r.u16(6)
		off := 8
		var rect [4]int32
		if opts&6 != 0 {
			for i := range rect {
				rect[i] = r.s16(off + 2*i)
			}
			off += 8
		}
		if n > e.lim.MaxTextCharacters {
			e.warn("text is longer than the text limit; it is skipped")
			return
		}
		if off+n > len(r.p) {
			r.bad = true
			return
		}
		text := r.p[off : off+n]
		off += n + n%2
		var dx []int32
		if n > 0 && len(r.p) >= off+2*n {
			dx = make([]int32, n)
			for i := range dx {
				dx[i] = r.s16(off + 2*i)
			}
		}
		t.textOut(text, x, y, opts, dx, rect)
	case wmfPatBlt:
		t.patBlt(r.s16(10), r.s16(8), r.s16(6), r.s16(4), r.u32(0))
	case wmfDibBitBlt, wmfDibStretchBlt, wmfStretchDIB, wmfSetDIBitsToDevice, wmfBitBlt, wmfStretchBlt:
		t.bitmap(fn, r)
	case wmfIntersectClipRect, wmfExcludeClipRect:
		typ := emrIntersectClipRect
		if fn == wmfExcludeClipRect {
			typ = emrExcludeClipRect
		}
		t.ints(typ, r.s16(6), r.s16(4), r.s16(2), r.s16(0))
	case wmfOffsetClipRgn:
		t.ints(emrOffsetClipRgn, r.s16(2), r.s16(0))
	case wmfSelectClipRegion:
		if o := t.obj(int(r.u16(0))); o != nil && o.kind == 5 {
			t.selectClip(o.regions)
		} else {
			t.selectClip(nil)
		}
	case wmfFillRegion:
		reg, br := t.obj(int(r.u16(0))), int(r.u16(2))
		if reg != nil && reg.kind == 5 && t.obj(br) != nil {
			data := wmfRegionData(reg.regions)
			t.play(emrFillRgn, append(i32bytes(0, 0, 0, 0, int32(len(data)), int32(br+1)), data...))
		}
	case wmfFrameRegion:
		reg, br := t.obj(int(r.u16(0))), int(r.u16(2))
		h, w := r.s16(4), r.s16(6)
		if reg != nil && reg.kind == 5 && t.obj(br) != nil {
			data := wmfRegionData(reg.regions)
			t.play(emrFrameRgn, append(i32bytes(0, 0, 0, 0, int32(len(data)), int32(br+1), w, h), data...))
		}
	case wmfPaintRegion, wmfInvertRegion:
		if reg := t.obj(int(r.u16(0))); reg != nil && reg.kind == 5 {
			data := wmfRegionData(reg.regions)
			typ := emrPaintRgn
			if fn == wmfInvertRegion {
				typ = emrInvertRgn
			}
			t.play(typ, append(i32bytes(0, 0, 0, 0, int32(len(data))), data...))
		}
	case wmfFloodFill, wmfExtFloodFill:
		e.warn("flood fill is not supported")
	default:
		e.warn(fmt.Sprintf("unknown WMF function 0x%04x", fn))
	}
}

func (t *wmfTr) selectClip(rects []Rect) {
	if rects == nil {
		t.ints(emrExtSelectClipRgn, 0, 5)
		return
	}
	data := wmfRegionData(rects)
	t.play(emrExtSelectClipRgn, append(i32bytes(int32(len(data)), 5), data...))
}

// wmfRegionData builds RGNDATA ([MS-EMF] 2.2.? RegionData): a 32-byte header
// then the rectangles.
func wmfRegionData(rects []Rect) []byte {
	var bound Rect
	for i, r := range rects {
		if i == 0 {
			bound = r
		}
		bound.Left, bound.Top = math.Min(bound.Left, r.Left), math.Min(bound.Top, r.Top)
		bound.Right, bound.Bottom = math.Max(bound.Right, r.Right), math.Max(bound.Bottom, r.Bottom)
	}
	b := i32bytes(32, 1, int32(len(rects)), int32(16*len(rects)), int32(bound.Left), int32(bound.Top), int32(bound.Right), int32(bound.Bottom))
	for _, r := range rects {
		b = append(b, i32bytes(int32(r.Left), int32(r.Top), int32(r.Right), int32(r.Bottom))...)
	}
	return b
}

// region reads a Region object ([MS-WMF] 2.2.1.5): one rectangle per pair of
// values in each scan.
func (t *wmfTr) region(p []byte) []Rect {
	if len(p) < 22 {
		t.e.warn("region object is damaged; it is empty")
		return []Rect{}
	}
	nscans := int(le16(p, 10))
	rects := []Rect{}
	o := 22
	for s := 0; s < nscans; s++ {
		if o+6 > len(p) {
			break
		}
		cnt, top, bottom := int(le16(p, o)), le16(p, o+2), le16(p, o+4)
		o += 6
		if o+cnt*2+2 > len(p) {
			break
		}
		for k := 0; k+1 < cnt; k += 2 {
			if len(rects) >= t.e.lim.MaxRegionRectangles {
				t.e.warn("region has more rectangles than the region limit; the rest is dropped")
				return rects
			}
			rects = append(rects, Rect{float64(le16(p, o+2*k)), float64(top), float64(le16(p, o+2*k+2)), float64(bottom)})
		}
		o += cnt*2 + 2
	}
	return rects
}

func (t *wmfTr) createFont(r *wmfRd) {
	i, ok := t.alloc(&wmfObj{kind: 3})
	if !ok {
		return
	}
	h, w, esc, ori, weight := r.s16(0), r.s16(2), r.s16(4), r.s16(6), r.s16(8)
	if len(r.p) < 18 {
		r.bad = true
		return
	}
	var face []byte
	for _, c := range r.p[18:] {
		if c == 0 {
			break
		}
		face = append(face, c)
	}
	body := i32bytes(int32(i+1), h, w, esc, ori, weight)
	body = append(body, r.p[10], r.p[11], r.p[12], r.p[13], r.p[14], r.p[15], r.p[16], r.p[17])
	name := make([]byte, 64)
	for k, c := range []rune(decodeANSI(face)) {
		if k >= 31 || c > 0xFFFF {
			break
		}
		name[2*k], name[2*k+1] = byte(c), byte(c>>8)
	}
	t.play(emrExtCreateFontIndirectW, append(body, name...))
}

// textOut writes an EMR_EXTTEXTOUTA with the string and, when given, the
// character advances ([MS-EMF] 2.2.5 EmrText).
func (t *wmfTr) textOut(text []byte, x, y int32, opts uint32, dx []int32, rect [4]int32) {
	const fixed = 76
	textAt := fixed
	dxAt := (textAt + len(text) + 3) &^ 3
	var offDx int32
	if dx != nil {
		offDx = int32(dxAt)
	}
	body := i32bytes(0, 0, 0, 0, 1, 0, 0)
	putLE32(body, 20, 0x3F800000)
	putLE32(body, 24, 0x3F800000)
	body = append(body, i32bytes(x, y, int32(len(text)), int32(textAt), int32(opts), rect[0], rect[1], rect[2], rect[3], offDx)...)
	body = append(body, text...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	if dx != nil {
		body = append(body, i32bytes(dx...)...)
	}
	t.play(emrExtTextOutA, body)
}

func (t *wmfTr) patBlt(x, y, w, h int32, rop uint32) {
	// EMR_BITBLT without a bitmap paints the brush through the raster operation.
	body := i32bytes(0, 0, 0, 0, x, y, w, h, int32(rop), 0, 0)
	body = append(body, i32bytes(0x3F800000, 0, 0, 0x3F800000, 0, 0)...)
	body = append(body, i32bytes(0, 0, 0, 0, 0, 0)...)
	t.play(emrBitBlt, body)
}

// wmfSplitDIB cuts a packed DIB at p[start:] into its info header (with
// colour table and bit masks) and the pixel bits.
func wmfSplitDIB(p []byte, start int) (info, bits []byte, ok bool) {
	if start+12 > len(p) {
		return nil, nil, false
	}
	d := p[start:]
	hs := int(le32(d, 0))
	var n, ent, extra int
	switch {
	case hs == 12:
		bpp := int(le16(d, 10))
		if bpp <= 8 {
			n = 1 << bpp
		}
		ent = 3
	case hs >= 40 && len(d) >= 40:
		bpp, comp, used := int(le16(d, 14)), le32(d, 16), int(le32(d, 32))
		if bpp <= 8 {
			n = used
			if n == 0 || n > 1<<bpp {
				n = 1 << bpp
			}
		} else {
			n = min(used, 256)
		}
		ent = 4
		if comp == 3 && hs == 40 {
			extra = 12
		}
	default:
		return nil, nil, false
	}
	cut := hs + extra + n*ent
	if cut > len(d) {
		return nil, nil, false
	}
	return d[:cut], d[cut:], true
}

func (t *wmfTr) stretchDIBits(xd, yd, cxd, cyd int32, bmi, bits []byte, xs, ys, cxs, cys int32, rop uint32) {
	const fixed = 8 + 72
	offBmi, offBits := int32(fixed), int32(fixed+len(bmi))
	if len(bits) == 0 {
		offBits = 0
	}
	head := i32bytes(0, 0, 0, 0, xd, yd, xs, ys, cxs, cys, offBmi, int32(len(bmi)), offBits, int32(len(bits)), 0, int32(rop), cxd, cyd)
	t.play(emrStretchDIBits, append(append(head, bmi...), bits...))
}

func (t *wmfTr) bitmap(fn uint16, r *wmfRd) {
	p := r.p
	rop := r.u32(0)
	switch fn {
	case wmfStretchDIB:
		sh, sw, ys, xs, dh, dw, yd, xd := r.s16(6), r.s16(8), r.s16(10), r.s16(12), r.s16(14), r.s16(16), r.s16(18), r.s16(20)
		bmi, bits, ok := wmfSplitDIB(p, 22)
		if !ok {
			t.e.warn("bitmap is damaged; the record is skipped")
			return
		}
		t.stretchDIBits(xd, yd, dw, dh, bmi, bits, xs, ys, sw, sh, rop)
	case wmfDibStretchBlt:
		sh, sw, ys, xs, dh, dw, yd, xd := r.s16(4), r.s16(6), r.s16(8), r.s16(10), r.s16(12), r.s16(14), r.s16(16), r.s16(18)
		bmi, bits, ok := wmfSplitDIB(p, 20)
		if !ok {
			t.patBlt(xd, yd, dw, dh, rop)
			return
		}
		t.stretchDIBits(xd, yd, dw, dh, bmi, bits, xs, ys, sw, sh, rop)
	case wmfDibBitBlt:
		ys, xs, h, w, yd, xd := r.s16(4), r.s16(6), r.s16(8), r.s16(10), r.s16(12), r.s16(14)
		if len(p) <= 20 {
			t.patBlt(xd, yd, w, h, rop)
			return
		}
		bmi, bits, ok := wmfSplitDIB(p, 16)
		if !ok {
			t.e.warn("bitmap is damaged; the record is skipped")
			return
		}
		t.stretchDIBits(xd, yd, w, h, bmi, bits, xs, ys, w, h, rop)
	case wmfSetDIBitsToDevice:
		scans, start, ys, xs, h, w, yd, xd := r.s16(2), r.s16(4), r.s16(6), r.s16(8), r.s16(10), r.s16(12), r.s16(14), r.s16(16)
		bmi, bits, ok := wmfSplitDIB(p, 18)
		if !ok {
			t.e.warn("bitmap is damaged; the record is skipped")
			return
		}
		const fixed = 8 + 68
		offBits := int32(fixed + len(bmi))
		head := i32bytes(0, 0, 0, 0, xd, yd, xs, ys, w, h, fixed, int32(len(bmi)), offBits, int32(len(bits)), int32(r.u16(0)), start, scans)
		t.play(emrSetDIBitsToDevice, append(append(head, bmi...), bits...))
	case wmfBitBlt, wmfStretchBlt:
		// A Bitmap16 object ([MS-WMF] 2.2.2.1): rows are top-down and padded to
		// 16 bits; it is played as the equivalent device-independent bitmap.
		var ys, xs, sw, sh, dw, dh, yd, xd int32
		var off int
		if fn == wmfBitBlt {
			ys, xs, dh, dw, yd, xd = r.s16(4), r.s16(6), r.s16(8), r.s16(10), r.s16(12), r.s16(14)
			sw, sh, off = dw, dh, 16
		} else {
			sh, sw, ys, xs, dh, dw, yd, xd = r.s16(4), r.s16(6), r.s16(8), r.s16(10), r.s16(12), r.s16(14), r.s16(16), r.s16(18)
			off = 20
		}
		if len(p) <= off+2 {
			t.patBlt(xd, yd, dw, dh, rop)
			return
		}
		if off+10 > len(p) {
			r.bad = true
			return
		}
		bw, bh, wb, bpp := int(int16(le16(p, off+2))), int(int16(le16(p, off+4))), int(int16(le16(p, off+6))), int(p[off+9])
		bits := p[off+10:]
		if (bpp != 1 && bpp != 16 && bpp != 24 && bpp != 32) || bw <= 0 || bh <= 0 || wb <= 0 || bw > 1<<16 || bh > 1<<16 || len(bits) < wb*bh {
			t.e.warn("this Bitmap16 form is not interpreted")
			return
		}
		stride := (bw*bpp + 31) / 32 * 4
		rowBytes := (bw*bpp + 7) / 8
		if rowBytes > wb || int64(stride)*int64(bh) > int64(t.e.lim.MaxBitmapPixels)*4 {
			t.e.warn("this Bitmap16 form is not interpreted")
			return
		}
		rows := make([]byte, stride*bh)
		for y := 0; y < bh; y++ {
			copy(rows[y*stride:y*stride+rowBytes], bits[y*wb:y*wb+rowBytes])
		}
		hdr := i32bytes(40, int32(bw), int32(-bh), 1|int32(bpp)<<16, 0, 0, 0, 0, 0, 0)
		if bpp == 1 {
			hdr = append(hdr, 0, 0, 0, 0, 255, 255, 255, 0)
		}
		t.stretchDIBits(xd, yd, dw, dh, hdr, rows, xs, ys, sw, sh, rop)
	}
}
