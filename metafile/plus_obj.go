package metafile

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"

	"recursiveai.org/go/oneimage"
)

// EMF+ object types ([MS-EMFPLUS] 2.1.1.20).
const (
	plusObjBrush  = 1
	plusObjPen    = 2
	plusObjPath   = 3
	plusObjRegion = 4
	plusObjImage  = 5
	plusObjFont   = 6
	plusObjFormat = 7
	plusObjAttrs  = 8
)

type plusPath struct {
	path    Outline
	winding bool
}

type plusImage struct {
	img  *Bitmap
	meta *Document
}

type plusObj struct {
	kind   int
	brush  Paint
	pen    PenSpec
	path   *plusPath
	region *plusRegion
	image  *plusImage
	font   FontSpec
	format StringFormatSpec
	wrap   EdgeWrap
	clamp  color.NRGBA
}

// plusObjectRecord handles EmfPlusObject ([MS-EMFPLUS] 2.3.5.1). Bit 15 (the
// C flag) says the object continues in the next record: such a record starts
// with TotalObjectSize, and every record's data is the next part of the
// object. The record with the flag clear ends it.
func (e *emfInterp) plusObjectRecord(ps *plusState, flags int, b *plusBuf) {
	otype, oid := (flags>>8)&0x7F, flags&0xFF
	max := e.lim.MaxPlusObjectBytes
	data := b.b
	if flags&0x8000 != 0 {
		total := int64(b.u32(0))
		if total > int64(max) {
			delete(ps.pending, oid)
			e.warn("EMF+ object is larger than the object size limit; it is skipped")
			return
		}
		part := b.slice(4, len(b.b)-4)
		cur := ps.pending[oid]
		if cur == nil || cur.typ != otype {
			cur = &plusPending{typ: otype, total: int(total)}
			ps.pending[oid] = cur
		}
		if int64(len(cur.buf))+int64(len(part)) > int64(max) {
			delete(ps.pending, oid)
			e.warn("EMF+ object is larger than the object size limit; it is skipped")
			return
		}
		cur.buf = append(cur.buf, part...)
		if len(cur.buf) >= cur.total {
			delete(ps.pending, oid)
			e.plusDefine(ps, otype, oid, cur.buf[:cur.total])
		}
		return
	}
	if cur := ps.pending[oid]; cur != nil && cur.typ == otype {
		delete(ps.pending, oid)
		if int64(len(cur.buf))+int64(len(data)) > int64(max) {
			e.warn("EMF+ object is larger than the object size limit; it is skipped")
			return
		}
		cur.buf = append(cur.buf, data...)
		data = cur.buf[:min(cur.total, len(cur.buf))]
	}
	if len(data) > max {
		e.warn("EMF+ object is larger than the object size limit; it is skipped")
		return
	}
	e.plusDefine(ps, otype, oid, data)
}

func (e *emfInterp) plusDefine(ps *plusState, otype, oid int, data []byte) {
	if ps.objs[oid] == nil && ps.nobj >= e.lim.MaxObjects {
		e.warn("too many objects; the object is ignored")
		return
	}
	r := &plusBuf{b: data}
	o := &plusObj{kind: otype}
	switch otype {
	case plusObjBrush:
		o.brush, _ = e.plusBrush(r, 0)
	case plusObjPen:
		o.pen = e.plusPen(r)
	case plusObjPath:
		o.path = e.plusPathObject(r)
	case plusObjRegion:
		o.region = e.plusRegionObject(r)
	case plusObjImage:
		o.image, _ = e.plusImage(r, 0)
	case plusObjFont:
		em, style, n := r.f32(4), r.u32(12), int(r.u32(20))
		if n < 0 || n > 1<<16 || !r.has(24, 2*n) {
			r.bad = true
			break
		}
		u := make([]uint16, n)
		for i := range u {
			u[i] = le16(data, 24+2*i)
		}
		o.font = FontSpec{FaceName: decodeUTF16(u), Height: -em, Weight: 400, CharSet: 1,
			Italic: style&2 != 0, Underline: style&4 != 0, StrikeOut: style&8 != 0}
		if style&1 != 0 {
			o.font.Weight = 700
		}
	case plusObjFormat:
		flags := r.u32(4)
		o.format = StringFormatSpec{
			Alignment: int(r.u32(12)), LineAlignment: int(r.u32(16)), HasFormat: true,
			LeadingMargin: r.f32(36), TrailingMargin: r.f32(40), Trimming: int(r.i32(48)),
			NoClip: flags&0x4000 != 0, NoWrap: flags&0x1000 != 0, RightToLeft: flags&1 != 0, Vertical: flags&2 != 0,
		}
	case plusObjAttrs:
		o.wrap, o.clamp = plusWrap(r.u32(8), WrapClamp), r.argb(12)
	default:
		e.warn(fmt.Sprintf("EMF+ object type %d is not supported", otype))
		return
	}
	if r.bad || e.err != nil {
		if e.err == nil {
			e.warn("EMF+ object is damaged; it is ignored")
		}
		return
	}
	if ps.objs[oid] == nil {
		ps.nobj++
	}
	ps.objs[oid] = o
}

func plusWrap(v uint32, def EdgeWrap) EdgeWrap {
	if v <= 4 {
		return EdgeWrap(v)
	}
	return def
}

func lerpARGB(a, b color.NRGBA, f float64) color.NRGBA {
	l := func(x, y byte) byte {
		v := math.Floor(float64(x) + (float64(y)-float64(x))*f + 0.5)
		return byte(math.Max(0, math.Min(255, v)))
	}
	return color.NRGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), l(a.A, b.A)}
}

// plusBrush reads an EmfPlusBrush at o: version, type, data ([MS-EMFPLUS]
// 2.2.1.1). It returns the offset after the brush.
func (e *emfInterp) plusBrush(r *plusBuf, o int) (Paint, int) {
	btype := r.u32(o + 4)
	o += 8
	switch btype {
	case 0:
		return SolidPaint{r.argb(o)}, o + 4
	case 1:
		return StyleHatchPaint{Style: int(r.u32(o)), Foreground: r.argb(o + 4), Background: r.argb(o + 8)}, o + 12
	case 2:
		bflags, wrap := r.u32(o), r.u32(o+4)
		o += 8
		xf := Identity
		if bflags&2 != 0 {
			xf = r.matrix(o)
			o += 24
		}
		im, end := e.plusImage(r, o)
		if im == nil || im.img == nil {
			r.bad = true
			return nil, end
		}
		return TexturePaint{Bitmap: im.img, Wrap: plusWrap(wrap, WrapTile), Transform: xf}, end
	case 3:
		bflags, wrap := r.u32(o), r.u32(o+4)
		center := r.argb(o + 8)
		cp := pt(r.f32(o+12), r.f32(o+16))
		n := int(r.u32(o + 20))
		if n < 0 || n > e.lim.MaxPathPoints || !r.has(o+24, 4*n) {
			r.bad = true
			return nil, o
		}
		colors := make([]color.NRGBA, n)
		for i := range colors {
			colors[i] = r.argb(o + 24 + 4*i)
		}
		o += 24 + 4*n
		var boundary []Point
		if bflags&1 != 0 {
			size := int(r.u32(o))
			sub := &plusBuf{b: r.slice(o+4, size)}
			if sub.b == nil {
				r.bad = true
				return nil, o
			}
			if po := e.plusPathObject(sub); po != nil {
				boundary = append(boundary, po.path.Points()...)
			}
			r.bad = r.bad || sub.bad
			o += 4 + size
		} else {
			np := int(r.u32(o))
			if np < 0 || np > e.lim.MaxPathPoints || !r.has(o+4, 8*np) {
				r.bad = true
				return nil, o
			}
			boundary = make([]Point, np)
			for i := range boundary {
				boundary[i] = pt(r.f32(o+4+8*i), r.f32(o+8+8*i))
			}
			o += 4 + 8*np
		}
		xf := Identity
		if bflags&2 != 0 {
			xf = r.matrix(o)
			o += 24
		}
		if bflags&0x4 != 0 || bflags&0x8 != 0 {
			e.warn("path gradient blend ramps are not supported; the brush is drawn without them")
		}
		if len(colors) == 1 { // one surrounding colour serves every boundary point
			c := colors[0]
			colors = make([]color.NRGBA, len(boundary))
			for i := range colors {
				colors[i] = c
			}
		}
		return PathGradientPaint{Boundary: boundary, BoundaryColors: colors, CenterColor: center, Center: cp,
			Wrap: plusWrap(wrap, WrapTile), Transform: xf}, o
	case 4:
		bflags, wrap := r.u32(o), r.u32(o+4)
		x, y, w := r.f32(o+8), r.f32(o+12), r.f32(o+16)
		c1, c2 := r.argb(o+24), r.argb(o+28)
		o += 40
		xf := Identity
		if bflags&2 != 0 {
			xf = r.matrix(o)
			o += 24
		}
		stops := []GradientStop{{0, c1}, {1, c2}}
		cnt := 0
		if bflags&0xC != 0 {
			cnt = int(r.u32(o))
		}
		switch {
		case bflags&0x4 != 0: // preset colours: positions, then ARGB colours (2.2.2.24)
			if cnt < 0 || cnt > 1<<16 || !r.has(o+4, 8*cnt) {
				r.bad = true
				return nil, o
			}
			stops = make([]GradientStop, cnt)
			for i := range stops {
				stops[i] = GradientStop{float32(r.f32(o + 4 + 4*i)), r.argb(o + 4 + 4*cnt + 4*i)}
			}
			o += 4 + 8*cnt
		case bflags&0x8 != 0: // blend factors: the start colour moved towards the end colour
			if cnt < 0 || cnt > 1<<16 || !r.has(o+4, 8*cnt) {
				r.bad = true
				return nil, o
			}
			stops = make([]GradientStop, cnt)
			for i := range stops {
				stops[i] = GradientStop{float32(r.f32(o + 4 + 4*i)), lerpARGB(c1, c2, r.f32(o+4+4*cnt+4*i))}
			}
			o += 4 + 8*cnt
		}
		return LinearGradientPaint{Start: pt(x, y), End: pt(x+w, y), Stops: stops, Wrap: plusWrap(wrap, WrapTile), Transform: xf}, o
	}
	e.warn(fmt.Sprintf("EMF+ brush type %d is not supported", btype))
	r.bad = true
	return nil, o
}

// plusPen reads an EmfPlusPen ([MS-EMFPLUS] 2.2.1.7): version, type, the pen
// data with its optional fields, then the pen's brush.
func (e *emfInterp) plusPen(r *plusBuf) PenSpec {
	flags := r.u32(8)
	width := r.f32(16)
	o := 20
	caps := map[int]LineCap{0: CapFlat, 1: CapSquare, 2: CapRound}
	capOf := func(v int) LineCap {
		if c, ok := caps[v]; ok {
			return c
		}
		return CapFlat
	}
	pl := &PlusPenData{StartCap: -1, EndCap: -1, DashCap: CapFlat}
	join, miter, style := JoinMiter, 10.0, uint32(0)
	start, end := -1, -1
	var custom []float64
	if flags&0x1 != 0 {
		m := r.matrix(o)
		pl.Transform = &m
		o += 24
	}
	if flags&0x2 != 0 {
		start = int(r.i32(o))
		o += 4
	}
	if flags&0x4 != 0 {
		end = int(r.i32(o))
		o += 4
	}
	if flags&0x8 != 0 {
		join = [...]LineJoin{JoinMiter, JoinBevel, JoinRound, JoinMiter}[min(r.u32(o), 3)]
		o += 4
	}
	if flags&0x10 != 0 {
		miter = r.f32(o)
		o += 4
	}
	if flags&0x20 != 0 {
		style = r.u32(o)
		o += 4
	}
	if flags&0x40 != 0 {
		pl.DashCap = capOf(int(r.u32(o)))
		o += 4
	}
	if flags&0x80 != 0 {
		pl.DashOffset = r.f32(o)
		o += 4
	}
	if flags&0x100 != 0 {
		n := int(r.u32(o))
		if n < 0 || n > e.lim.MaxDashEntries || !r.has(o+4, 4*n) {
			e.warn("pen dash array is too long or cut short; the pen is ignored")
			r.bad = true
			return PenSpec{}
		}
		for i := 0; i < n; i++ {
			custom = append(custom, r.f32(o+4+4*i))
		}
		o += 4 + 4*n
	}
	if flags&0x200 != 0 {
		if r.u32(o) == 1 {
			pl.Alignment = AlignInset
		}
		o += 4
	}
	if flags&0x400 != 0 {
		n := int(r.u32(o))
		if n < 0 || n > e.lim.MaxDashEntries || !r.has(o+4, 4*n) {
			r.bad = true
			return PenSpec{}
		}
		for i := 0; i < n; i++ {
			pl.Compound = append(pl.Compound, float32(r.f32(o+4+4*i)))
		}
		o += 4 + 4*n
		e.warn("compound pens are drawn as solid lines")
	}
	br, _ := e.plusBrush(r, o)
	cp := capOf(start)
	if start == -1 {
		cp = capOf(end)
	}
	if start > 2 {
		pl.StartCap = start
	}
	if end > 2 {
		pl.EndCap = end
	}
	if start > 2 || end > 2 {
		e.warn("triangle, anchor and custom line caps are drawn flat")
	}
	dashes := custom
	if len(dashes) == 0 {
		dashes = map[uint32][]float64{1: {3, 1}, 2: {1, 1}, 3: {3, 1, 1, 1}, 4: {3, 1, 1, 1, 1, 1}}[style]
	}
	ps := PenSpec{Width: width, IsCosmetic: width == 0, Color: color.NRGBA{A: 255}, Cap: cp, Join: join, MiterLimit: miter, Plus: pl}
	if width == 0 {
		ps.Width = 1
	}
	if len(dashes) > 0 {
		ps.Dashes = make([]float64, len(dashes))
		for i, d := range dashes {
			ps.Dashes[i] = d * ps.Width
		}
	}
	if sb, ok := br.(SolidPaint); ok {
		ps.Color = sb.Color
	} else {
		ps.Paint = br
	}
	return ps
}

// plusPathObject reads an EmfPlusPath ([MS-EMFPLUS] 2.2.1.6): version, point
// count, flags, the points, then one type byte per point.
func (e *emfInterp) plusPathObject(r *plusBuf) *plusPath {
	cnt, pflags := int(r.u32(4)), r.u32(8)
	if cnt < 0 || cnt > e.lim.MaxPathPoints {
		e.warn("EMF+ path has more points than the path point limit; it is skipped")
		r.bad = true
		return nil
	}
	o := 12
	psz := 8
	if pflags&0x4000 != 0 {
		psz = 4
	}
	if !r.has(o, cnt*psz+cnt) {
		r.bad = true
		return nil
	}
	if !e.addWork(int64(cnt)) {
		return nil
	}
	pts := make([]Point, cnt)
	for i := range pts {
		if psz == 4 {
			pts[i] = pt(float64(int16(r.u16(o+4*i))), float64(int16(r.u16(o+4*i+2))))
		} else {
			pts[i] = pt(r.f32(o+8*i), r.f32(o+8*i+4))
		}
	}
	types := r.b[o+cnt*psz : o+cnt*psz+cnt]
	pb := newOutlineBuilder(cnt + 2)
	for i := 0; i < cnt; {
		switch types[i] & 0x0F {
		case 0:
			pb.MoveTo(pts[i])
			i++
		case 1:
			pb.LineTo(pts[i])
			if types[i]&0x80 != 0 {
				pb.Close()
			}
			i++
		case 3:
			if i+2 < cnt {
				pb.CubicTo(pts[i], pts[i+1], pts[i+2])
				if types[i+2]&0x80 != 0 {
					pb.Close()
				}
			}
			i += 3
		default:
			i++
		}
	}
	p, err := pb.Build()
	if err != nil {
		e.fail(err)
		return nil
	}
	return &plusPath{path: p, winding: pflags&0x2000 != 0}
}

// ---------------------------------------------------------------- images

func (e *emfInterp) plusImage(r *plusBuf, o int) (*plusImage, int) {
	typ := r.u32(o + 4)
	switch typ {
	case 1:
		return e.plusBitmap(r, o)
	case 2:
		mtype, size := r.u32(o+8), int(r.u32(o+12))
		data := r.slice(o+16, size)
		if data == nil {
			return nil, o
		}
		return e.plusNested(mtype, data), o + 16 + size
	}
	e.warn(fmt.Sprintf("EMF+ image type %d is not supported", typ))
	r.bad = true
	return nil, o
}

// plusNested parses a metafile held in an image. Nesting is bounded by
// MaxNestedDepth.
func (e *emfInterp) plusNested(mtype uint32, data []byte) *plusImage {
	if e.depth+1 > e.lim.MaxNestedDepth || e.depth+1 > 16 {
		e.warn("a metafile inside an image is nested deeper than the nesting limit; it is skipped")
		return &plusImage{}
	}
	var doc *Document
	var err error
	sub := *e.cfg
	switch {
	case mtype == 1 || mtype == 2:
		doc, err = parseWMF(data, &sub, e.depth+1)
	case IsEMF(data):
		doc, err = parseEMF(data, &sub, e.depth+1)
	default:
		err = formatErr("not a metafile")
	}
	if err != nil {
		if errorsIsLimit(err) {
			e.fail(err)
		} else {
			e.warn("a metafile inside an image cannot be read; it is skipped")
		}
		return &plusImage{}
	}
	return &plusImage{meta: doc}
}

var plusPixelFormats = map[uint32]string{
	0x0026200A: "argb", 0x000E200B: "pargb", 0x00022009: "rgb32", 0x00021808: "rgb24", 0x00030803: "indexed8",
	0x00021005: "rgb555", 0x00021006: "rgb565", 0x00061007: "argb1555", 0x00030402: "indexed4", 0x00030101: "indexed1",
	0x0010300C: "rgb48", 0x0034400D: "argb64", 0x001A400E: "pargb64",
}

// plusBitmap reads an EmfPlusBitmap ([MS-EMFPLUS] 2.2.2.2) at o (the image
// header's version and type come first) and returns NRGBA, top row
// first.
func (e *emfInterp) plusBitmap(r *plusBuf, o int) (*plusImage, int) {
	w, h, stride, fmtID, ctype := int(r.i32(o+8)), int(r.i32(o+12)), int(r.i32(o+16)), r.u32(o+20), r.u32(o+24)
	o += 28
	if r.bad {
		return nil, o
	}
	if ctype == 1 { // a compressed picture (PNG, JPEG, GIF, TIFF): the core decoders read it
		return e.plusCompressed(r, o)
	}
	if w <= 0 || h <= 0 || int64(w)*int64(h) > e.lim.MaxBitmapPixels {
		e.warn("EMF+ bitmap is empty or larger than the bitmap pixel limit; it is skipped")
		r.bad = true
		return nil, o
	}
	kind, ok := plusPixelFormats[fmtID]
	if !ok {
		e.warn(fmt.Sprintf("EMF+ pixel format 0x%08x is not supported", fmtID))
		r.bad = true
		return nil, o
	}
	var palette []color.NRGBA
	if kind == "indexed8" || kind == "indexed4" || kind == "indexed1" {
		n := int(r.u32(o + 4))
		if n < 0 || n > 256 || !r.has(o+8, 4*n) {
			r.bad = true
			return nil, o
		}
		palette = make([]color.NRGBA, n)
		for i := range palette {
			palette[i] = r.argb(o + 8 + 4*i)
		}
		o += 8 + 4*n
	}
	bpp := map[string]int{"argb": 32, "pargb": 32, "rgb32": 32, "rgb24": 24, "indexed8": 8, "rgb555": 16, "rgb565": 16, "argb1555": 16,
		"indexed4": 4, "indexed1": 1, "rgb48": 48, "argb64": 64, "pargb64": 64}[kind]
	// The pixel data must lie inside the object before anything is allocated.
	if stride < (w*bpp+7)/8 || int64(stride)*int64(h) > int64(len(r.b)) || !r.has(o, stride*h) {
		e.warn("EMF+ bitmap pixels lie outside the object; it is skipped")
		r.bad = true
		return nil, o
	}
	e.bmpPix += int64(w) * int64(h)
	if e.bmpPix > e.lim.MaxTotalBitmapPixels {
		e.fail(limitErr("total bitmap pixels", e.bmpPix, e.lim.MaxTotalBitmapPixels))
		return nil, o
	}
	if !e.addWork(int64(w) * int64(h) / 64) {
		return nil, o
	}
	pix := make([]byte, 4*w*h)
	exp := func(v, max uint32) byte { return byte((v*255 + max/2) / max) }
	for y := 0; y < h; y++ {
		row := r.b[o+y*stride : o+(y+1)*stride]
		out := pix[4*w*y:]
		for x := 0; x < w; x++ {
			var c color.NRGBA
			switch kind {
			case "argb":
				c = color.NRGBA{row[4*x+2], row[4*x+1], row[4*x], row[4*x+3]}
			case "pargb":
				bb, g, rr, a := row[4*x], row[4*x+1], row[4*x+2], row[4*x+3]
				un := func(v byte) byte {
					if a == 0 || a == 255 {
						return v
					}
					return byte(min(255, (int(v)*255+int(a)/2)/int(a)))
				}
				c = color.NRGBA{un(rr), un(g), un(bb), a}
			case "rgb32":
				c = color.NRGBA{row[4*x+2], row[4*x+1], row[4*x], 255}
			case "rgb24":
				c = color.NRGBA{row[3*x+2], row[3*x+1], row[3*x], 255}
			case "rgb48", "argb64", "pargb64":
				n := 3
				if kind != "rgb48" {
					n = 4
				}
				ch := func(i int) uint32 { return uint32(le16(row, 2*n*x+2*i)) }
				bb, g, rr, a := ch(0), ch(1), ch(2), uint32(65535)
				if n == 4 {
					a = ch(3)
				}
				if kind == "pargb64" && a != 0 && a != 65535 {
					bb, g, rr = min(65535, (bb*65535+a/2)/a), min(65535, (g*65535+a/2)/a), min(65535, (rr*65535+a/2)/a)
				}
				c = color.NRGBA{exp(rr, 65535), exp(g, 65535), exp(bb, 65535), exp(a, 65535)}
			case "rgb555", "argb1555":
				v := uint32(le16(row, 2*x))
				c = color.NRGBA{exp((v>>10)&31, 31), exp((v>>5)&31, 31), exp(v&31, 31), 255}
				if kind == "argb1555" && v&0x8000 == 0 {
					c.A = 0
				}
			case "rgb565":
				v := uint32(le16(row, 2*x))
				c = color.NRGBA{exp(v>>11, 31), exp((v>>5)&63, 63), exp(v&31, 31), 255}
			case "indexed8", "indexed4", "indexed1":
				bits := map[string]int{"indexed8": 8, "indexed4": 4, "indexed1": 1}[kind]
				per := 8 / bits
				idx := int(row[x/per]>>(8-bits-(x%per)*bits)) & (1<<bits - 1)
				if idx < len(palette) {
					c = palette[idx]
				}
			}
			out[4*x], out[4*x+1], out[4*x+2], out[4*x+3] = c.R, c.G, c.B, c.A
		}
	}
	return &plusImage{img: &Bitmap{Width: w, Height: h, Pixels: pix}}, o + stride*h
}

func (e *emfInterp) plusCompressed(r *plusBuf, o int) (*plusImage, int) {
	data := r.b[min(o, len(r.b)):]
	// The object may be padded after the picture; a PNG ends with its IEND chunk.
	if len(data) >= 8 && string(data[1:4]) == "PNG" {
		if i := bytes.Index(data, []byte("IEND")); i >= 0 && i+8 <= len(data) {
			data = data[:i+8]
		}
	}
	lim := oneimage.Limits{MaxPixels: e.lim.MaxBitmapPixels, MaxTotalPixels: e.lim.MaxTotalBitmapPixels, MaxFrames: 1}
	img, err := oneimage.DecodeBytes(data, oneimage.WithLimits(lim), oneimage.WithFrameLimit(1))
	if err != nil || img == nil || len(img.Frames) == 0 {
		e.warn("EMF+ compressed picture cannot be decoded; it is skipped")
		r.bad = true
		return nil, len(r.b)
	}
	b := img.Frames[0].Image.Bounds()
	e.bmpPix += int64(b.Dx()) * int64(b.Dy())
	if e.bmpPix > e.lim.MaxTotalBitmapPixels {
		e.fail(limitErr("total bitmap pixels", e.bmpPix, e.lim.MaxTotalBitmapPixels))
		return nil, len(r.b)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img.Frames[0].Image, b.Min, draw.Src)
	return &plusImage{img: &Bitmap{Width: b.Dx(), Height: b.Dy(), Pixels: dst.Pix}}, len(r.b)
}

// plusDrawImage handles DrawImage (rectangle) and DrawImagePoints
// (parallelogram) with a source rectangle in pixels.
func (e *emfInterp) plusDrawImage(ps *plusState, typ, flags int, b *plusBuf) {
	id := flags & 0xFF
	ob := ps.objs[id]
	if ob == nil || ob.kind != plusObjImage || ob.image == nil || (ob.image.img == nil && ob.image.meta == nil) {
		e.warn("EMF+ record names an image that is not defined; it is skipped")
		return
	}
	attr, unit := b.u32(0), b.u32(4)
	src := Rect{b.f32(8), b.f32(12), b.f32(8) + b.f32(16), b.f32(12) + b.f32(20)}
	if unit != 2 {
		e.warn("only pixel source units are supported for images")
		return
	}
	var tl, tr, bl Point
	if typ == plusDrawImage {
		rs := e.plusRects(b, 24, 1, flags)
		if len(rs) != 1 {
			return
		}
		r := rs[0]
		tl, tr, bl = pt(r.Left, r.Top), pt(r.Right, r.Top), pt(r.Left, r.Bottom)
	} else {
		pts := e.plusPoints(b, 28, int(b.u32(24)), flags)
		if len(pts) < 3 {
			b.bad = true
			return
		}
		tl, tr, bl = pts[0], pts[1], pts[2]
	}
	wrap, clamp := WrapClamp, color.NRGBA{}
	if attr != 0xFFFFFFFF && attr < 256 {
		if a := ps.objs[attr]; a != nil && a.kind == plusObjAttrs {
			wrap, clamp = a.wrap, a.clamp
		}
	}
	if ob.image.meta != nil {
		e.plusPlayNested(ps, ob.image.meta, src, tl, tr, bl)
		return
	}
	e.plusSync(ps)
	e.emit(DrawImage{Base: Base{e.rec}, Bitmap: ob.image.img, Source: src, DestTopLeft: tl, DestTopRight: tr, DestBottomLeft: bl,
		Interpolation: ps.hints.Interpolation, Wrap: wrap, ClampColor: clamp, Opacity: 1})
}

// plusPlayNested draws a metafile held in an image: its picture rectangle
// maps onto the destination parallelogram and its commands run inside a save,
// clipped to the destination.
func (e *emfInterp) plusPlayNested(ps *plusState, doc *Document, src Rect, tl, tr, bl Point) {
	pr := doc.info.PictureRectangle
	if !(src.Width() > 0) || !(src.Height() > 0) {
		src = pr
	}
	if !(src.Width() > 0) || !(src.Height() > 0) {
		e.warn("a metafile inside an image has no size; it is skipped")
		return
	}
	// The source rectangle's part of the picture maps onto the destination.
	sx, sy := 1/src.Width(), 1/src.Height()
	ux, uy := pt((tr.X-tl.X)*sx, (tr.Y-tl.Y)*sx), pt((bl.X-tl.X)*sy, (bl.Y-tl.Y)*sy)
	toWorld := Matrix{ux.X, ux.Y, uy.X, uy.Y, tl.X - src.Left*ux.X - src.Top*uy.X, tl.Y - src.Left*ux.Y - src.Top*uy.Y}
	m := toWorld.Mul(ps.total())
	dest := plusPolygon([]Point{tl, tr, pt(tr.X+bl.X-tl.X, tr.Y+bl.Y-tl.Y), bl}, true).Transform(ps.total())
	e.save()
	e.emit(Clip{Base: Base{e.rec}, Mode: ClipIntersect, Path: dest, Rule: NonZero})
	e.emit(SetTransform{Base: Base{e.rec}, Transform: m})
	e.lastT, e.lastOnce = m, true
	for _, c := range doc.cmds {
		if len(e.out) >= e.lim.MaxCommands {
			e.fail(limitErr("commands", int64(len(e.out))+1, int64(e.lim.MaxCommands)))
			break
		}
		switch c := c.(type) {
		case BeginPicture, Clear:
		case SetTransform:
			c.Base = Base{e.rec}
			c.Transform = c.Transform.Mul(m)
			e.emit(c)
			e.lastT, e.lastOnce = c.Transform, true
		case Clip:
			c.Base = Base{e.rec}
			if c.Mode == ClipReset {
				c.Mode, c.Path, c.Rule = ClipReplace, dest, NonZero
			} else {
				c.Path = c.Path.Transform(m)
			}
			e.emit(c)
		case OffsetClip:
			c.Base = Base{e.rec}
			c.Delta = transformVec(m, c.Delta)
			e.emit(c)
		case Save:
			e.save()
		case Restore:
			e.restore()
		default:
			e.emit(rebase(c, e.rec))
		}
	}
	e.restore()
}

// rebase gives a command the record index of the record that drew it.
func rebase(c Command, rec int) Command {
	switch c := c.(type) {
	case FillPath:
		c.Base = Base{rec}
		return c
	case StrokePath:
		c.Base = Base{rec}
		return c
	case Blit:
		c.Base = Base{rec}
		return c
	case GradientFill:
		c.Base = Base{rec}
		return c
	case DrawText:
		c.Base = Base{rec}
		return c
	case Comment:
		c.Base = Base{rec}
		return c
	case RenderingHints:
		c.Base = Base{rec}
		return c
	case DrawString:
		c.Base = Base{rec}
		return c
	case DrawGlyphs:
		c.Base = Base{rec}
		return c
	case DrawImage:
		c.Base = Base{rec}
		return c
	case Diagnostic:
		c.Base = Base{rec}
		return c
	}
	return c
}

// ---------------------------------------------------------------- strings

func (e *emfInterp) plusDrawString(ps *plusState, flags int, b *plusBuf) {
	br, ok := e.plusBrushArg(ps, flags, b, 0)
	if !ok {
		return
	}
	fmtID, n := b.u32(4), int(b.u32(8))
	layout := Rect{b.f32(12), b.f32(16), b.f32(12) + b.f32(20), b.f32(16) + b.f32(24)}
	if n < 0 || n > e.lim.MaxTextCharacters {
		e.warn("text is longer than the text limit; it is skipped")
		return
	}
	text := b.slice(28, 2*n)
	if text == nil {
		return
	}
	fo := ps.objs[flags&0xFF]
	if fo == nil || fo.kind != plusObjFont {
		e.warn("EMF+ record names a font that is not defined; it is skipped")
		return
	}
	// Without a string format GDI+ leaves 1/6 em on both sides of the layout.
	format := StringFormatSpec{LeadingMargin: 1.0 / 6, TrailingMargin: 1.0 / 6}
	if fmtID < 256 && ps.objs[fmtID] != nil && ps.objs[fmtID].kind == plusObjFormat {
		format = ps.objs[fmtID].format
	}
	e.plusSync(ps)
	e.emit(DrawString{Base: Base{e.rec}, Text: plusUTF16(text), Font: fo.font, Layout: layout, Format: format, Paint: br})
}

func plusUTF16(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = le16(b, 2*i)
	}
	return decodeUTF16(u)
}

func (e *emfInterp) plusDrawDriverString(ps *plusState, flags int, b *plusBuf) {
	br, ok := e.plusBrushArg(ps, flags, b, 0)
	if !ok {
		return
	}
	options, hasMatrix, n := b.u32(4), b.u32(8), int(b.u32(12))
	if n < 0 || n > e.lim.MaxTextCharacters {
		e.warn("text is longer than the text limit; it is skipped")
		return
	}
	text := b.slice(16, 2*n)
	if text == nil {
		return
	}
	o := 16 + 2*n
	o += -o & 3
	np := n
	if options&4 != 0 { // RealizedAdvance: one position, the font's advances place the rest
		np = 1
	}
	if np == 0 || !b.has(o, 8*np) {
		b.bad = true
		return
	}
	pos := make([]Point, np)
	for i := range pos {
		pos[i] = pt(b.f32(o+8*i), b.f32(o+8*i+4))
	}
	o += 8 * np
	fo := ps.objs[flags&0xFF]
	if fo == nil || fo.kind != plusObjFont {
		e.warn("EMF+ record names a font that is not defined; it is skipped")
		return
	}
	cmd := DrawGlyphs{Base: Base{e.rec}, Text: plusUTF16(text), IsGlyphIndices: options&1 == 0, Origin: pos[0],
		Font: fo.font, Paint: br, Vertical: options&2 != 0}
	if options&4 == 0 {
		cmd.Positions = pos
	}
	if hasMatrix != 0 {
		m := b.matrix(o)
		cmd.Transform = &m
	}
	e.plusSync(ps)
	e.emit(cmd)
}

// ---------------------------------------------------------------- regions

const (
	rgnAnd = 1 + iota
	rgnOr
	rgnXor
	rgnExclude
	rgnComplement
	rgnRect
	rgnPath
	rgnEmpty
	rgnInfinite
)

type rgnNode struct {
	kind        int
	left, right int
	rect        Rect
	path        *plusPath
}

type plusRegion struct{ nodes []rgnNode }

// plusRegionObject reads an EmfPlusRegion ([MS-EMFPLUS] 2.2.1.5): version,
// node count, then the nodes in prefix order. The tree is built with an
// explicit stack, so a deep tree costs no recursion.
func (e *emfInterp) plusRegionObject(r *plusBuf) *plusRegion {
	reg := &plusRegion{}
	type open struct{ idx, filled int }
	var stack []open
	o := 8
	for !r.bad {
		if len(reg.nodes) > e.lim.MaxRegionRectangles || !e.addWork(1) {
			e.warn("region has more nodes than the region limit; it is skipped")
			r.bad = true
			return nil
		}
		t := r.u32(o)
		o += 4
		n := rgnNode{left: -1, right: -1}
		switch t {
		case 1, 2, 3, 4, 5:
			n.kind = int(t)
		case 0x10000000:
			n.kind = rgnRect
			n.rect = Rect{r.f32(o), r.f32(o + 4), r.f32(o) + r.f32(o+8), r.f32(o+4) + r.f32(o+12)}
			o += 16
		case 0x10000001:
			size := int(r.u32(o))
			sub := &plusBuf{b: r.slice(o+4, size)}
			if sub.b == nil {
				return nil
			}
			n.kind, n.path = rgnPath, e.plusPathObject(sub)
			if n.path == nil || sub.bad {
				r.bad = true
				return nil
			}
			o += 4 + size
		case 0x10000002:
			n.kind = rgnEmpty
		case 0x10000003:
			n.kind = rgnInfinite
		default:
			r.bad = true
			return nil
		}
		idx := len(reg.nodes)
		reg.nodes = append(reg.nodes, n)
		if k := len(stack); k > 0 {
			if stack[k-1].filled == 0 {
				reg.nodes[stack[k-1].idx].left = idx
			} else {
				reg.nodes[stack[k-1].idx].right = idx
			}
			stack[k-1].filled++
		}
		if n.kind >= rgnAnd && n.kind <= rgnComplement {
			stack = append(stack, open{idx, 0})
		}
		for len(stack) > 0 && stack[len(stack)-1].filled == 2 {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			return reg
		}
	}
	return nil
}

const plusInfinite = 4194304.0

// plusRegionPath evaluates a region to an outline in world units and the rule
// that reads it.
func (e *emfInterp) plusRegionPath(ps *plusState, id int) (Outline, FillRule, bool) {
	ob := ps.objs[id]
	if ob == nil || ob.kind != plusObjRegion || ob.region == nil || len(ob.region.nodes) == 0 {
		e.warn("EMF+ record names a region that is not defined; it is skipped")
		return Outline{}, NonZero, false
	}
	nodes := ob.region.nodes
	if nodes[0].kind == rgnPath {
		rule := EvenOdd
		if nodes[0].path.winding {
			rule = NonZero
		}
		return nodes[0].path.path, rule, true
	}
	hasPath := false
	for _, n := range nodes {
		if n.kind == rgnPath {
			hasPath = true
		}
	}
	if !hasPath {
		if p, ok := e.regionGrid(nodes); ok {
			return p, NonZero, true
		}
	}
	p, err := e.regionBoolean(nodes)
	if err != nil {
		if errorsIsLimit(err) {
			e.fail(err)
		} else {
			e.warn("this region could not be combined: " + err.Error())
		}
		return Outline{}, NonZero, false
	}
	return p, NonZero, true
}

// regionOrder lists node indexes children first (post-order), iteratively.
func regionOrder(nodes []rgnNode) []int {
	order := make([]int, 0, len(nodes))
	type fr struct{ idx, state int }
	st := []fr{{0, 0}}
	for len(st) > 0 {
		f := &st[len(st)-1]
		n := nodes[f.idx]
		if n.kind < rgnAnd || n.kind > rgnComplement {
			order = append(order, f.idx)
			st = st[:len(st)-1]
			continue
		}
		switch f.state {
		case 0:
			f.state = 1
			st = append(st, fr{n.left, 0})
		case 1:
			f.state = 2
			st = append(st, fr{n.right, 0})
		default:
			order = append(order, f.idx)
			st = st[:len(st)-1]
		}
	}
	return order
}

func rgnRectOf(n rgnNode) (Rect, bool) {
	switch n.kind {
	case rgnRect:
		return n.rect.Normalized(), true
	case rgnInfinite:
		return Rect{-plusInfinite, -plusInfinite, plusInfinite, plusInfinite}, true
	}
	return Rect{}, false
}

// regionGrid evaluates a tree of rectangles on the grid their edges make and
// returns the outline of the covered cells: one figure per boundary, holes
// included, with straight runs merged.
func (e *emfInterp) regionGrid(nodes []rgnNode) (Outline, bool) {
	var xs, ys []float64
	for _, n := range nodes {
		if r, ok := rgnRectOf(n); ok {
			xs, ys = append(xs, r.Left, r.Right), append(ys, r.Top, r.Bottom)
		}
	}
	xs, ys = sortedUnique(xs), sortedUnique(ys)
	if len(xs) < 2 || len(ys) < 2 {
		return Outline{}, true
	}
	nx, ny := len(xs)-1, len(ys)-1
	if int64(nx)*int64(ny) > 1<<22 || !e.addWork(int64(nx)*int64(ny)/16) {
		return Outline{}, false
	}
	cells := map[int][]bool{}
	for _, i := range regionOrder(nodes) {
		n := nodes[i]
		c := make([]bool, nx*ny)
		if r, ok := rgnRectOf(n); ok {
			x0, x1 := sort.SearchFloat64s(xs, r.Left), sort.SearchFloat64s(xs, r.Right)
			y0, y1 := sort.SearchFloat64s(ys, r.Top), sort.SearchFloat64s(ys, r.Bottom)
			for x := x0; x < x1; x++ {
				for y := y0; y < y1; y++ {
					c[y*nx+x] = true
				}
			}
		} else if n.kind >= rgnAnd && n.kind <= rgnComplement {
			a, b := cells[n.left], cells[n.right]
			for k := range c {
				switch n.kind {
				case rgnAnd:
					c[k] = a[k] && b[k]
				case rgnOr:
					c[k] = a[k] || b[k]
				case rgnXor:
					c[k] = a[k] != b[k]
				case rgnExclude:
					c[k] = a[k] && !b[k]
				case rgnComplement:
					c[k] = b[k] && !a[k]
				}
			}
			delete(cells, n.left)
			delete(cells, n.right)
		}
		cells[i] = c
	}
	return gridOutline(cells[0], xs, ys), true
}

func sortedUnique(v []float64) []float64 {
	sort.Float64s(v)
	out := v[:0]
	for i, x := range v {
		if i == 0 || x != v[i-1] {
			out = append(out, x)
		}
	}
	return out
}

// gridOutline walks the boundary of a set of grid cells. Edges run with the
// interior on the right; where two figures touch at a vertex the walk turns
// towards the interior so each stays its own figure.
func gridOutline(cells []bool, xs, ys []float64) Outline {
	nx, ny := len(xs)-1, len(ys)-1
	at := func(i, j int) bool { return i >= 0 && j >= 0 && i < nx && j < ny && cells[j*nx+i] }
	edges := map[Point][]Point{}
	add := func(a, b Point) { edges[a] = append(edges[a], b) }
	for j := 0; j < ny; j++ {
		for i := 0; i < nx; i++ {
			if !cells[j*nx+i] {
				continue
			}
			x0, x1, y0, y1 := xs[i], xs[i+1], ys[j], ys[j+1]
			if !at(i, j-1) {
				add(pt(x0, y0), pt(x1, y0))
			}
			if !at(i+1, j) {
				add(pt(x1, y0), pt(x1, y1))
			}
			if !at(i, j+1) {
				add(pt(x1, y1), pt(x0, y1))
			}
			if !at(i-1, j) {
				add(pt(x0, y1), pt(x0, y0))
			}
		}
	}
	keys := make([]Point, 0, len(edges))
	for k := range edges {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].X != keys[b].X {
			return keys[a].X < keys[b].X
		}
		return keys[a].Y < keys[b].Y
	})
	var figures [][]Point
	for _, start := range keys {
		for len(edges[start]) > 0 {
			cur, ring, have := start, []Point{start}, false
			var last Point
			for {
				outs := edges[cur]
				if len(outs) == 0 {
					break
				}
				if len(outs) > 1 && have {
					d := pt(cur.X-last.X, cur.Y-last.Y)
					c0 := cur
					sort.SliceStable(outs, func(a, b int) bool {
						ka := d.X*(outs[a].Y-c0.Y) - d.Y*(outs[a].X-c0.X)
						kb := d.X*(outs[b].Y-c0.Y) - d.Y*(outs[b].X-c0.X)
						return ka < kb
					})
				}
				nxt := outs[len(outs)-1]
				edges[cur] = outs[:len(outs)-1]
				if nxt == start {
					break
				}
				ring = append(ring, nxt)
				last, cur, have = cur, nxt, true
			}
			var keep []Point
			for k, q := range ring {
				a, c := ring[(k-1+len(ring))%len(ring)], ring[(k+1)%len(ring)]
				if (q.X-a.X)*(c.Y-q.Y) != (q.Y-a.Y)*(c.X-q.X) {
					keep = append(keep, q)
				}
			}
			figures = append(figures, keep)
		}
	}
	minOf := func(f []Point) (float64, float64) {
		mx, my := math.Inf(1), math.Inf(1)
		for _, q := range f {
			mx, my = math.Min(mx, q.X), math.Min(my, q.Y)
		}
		return my, mx
	}
	sort.SliceStable(figures, func(a, b int) bool {
		ay, ax := minOf(figures[a])
		by, bx := minOf(figures[b])
		if ay != by {
			return ay < by
		}
		return ax < bx
	})
	pb := newOutlineBuilder(len(keys)*2 + 8)
	for _, f := range figures {
		for i, q := range f {
			if i == 0 {
				pb.MoveTo(q)
			} else {
				pb.LineTo(q)
			}
		}
		if len(f) > 0 {
			pb.Close()
		}
	}
	p, _ := pb.Build()
	return p
}

// regionBoolean evaluates a tree that holds paths with the exact path
// booleans of the core.
func (e *emfInterp) regionBoolean(nodes []rgnNode) (Outline, error) {
	type val struct {
		p    oneimage.Path
		rule oneimage.FillRule
	}
	vals := map[int]val{}
	for _, i := range regionOrder(nodes) {
		n := nodes[i]
		if !e.addWork(16) {
			return Outline{}, e.err
		}
		switch n.kind {
		case rgnPath:
			p, err := n.path.path.Path()
			if err != nil {
				return Outline{}, err
			}
			rule := oneimage.FillEvenOdd
			if n.path.winding {
				rule = oneimage.FillNonZero
			}
			vals[i] = val{p, rule}
		case rgnEmpty:
			vals[i] = val{oneimage.Path{}, oneimage.FillNonZero}
		case rgnRect, rgnInfinite:
			r, _ := rgnRectOf(n)
			p, err := rectFigure(r).Path()
			if err != nil {
				return Outline{}, err
			}
			vals[i] = val{p, oneimage.FillNonZero}
		default:
			a, b := vals[n.left], vals[n.right]
			delete(vals, n.left)
			delete(vals, n.right)
			subject, clip, op := a, b, oneimage.BoolUnion
			switch n.kind {
			case rgnAnd:
				op = oneimage.BoolIntersection
			case rgnOr:
				op = oneimage.BoolUnion
			case rgnXor:
				op = oneimage.BoolXor
			case rgnExclude:
				op = oneimage.BoolDifference
			case rgnComplement:
				subject, clip, op = b, a, oneimage.BoolDifference
			}
			p, err := subject.p.Boolean(op, clip.p, oneimage.WithRule(subject.rule), oneimage.WithClipRule(clip.rule))
			if err != nil {
				return Outline{}, err
			}
			vals[i] = val{p, oneimage.FillNonZero}
		}
	}
	lines, err := vals[0].p.Flatten(oneimage.DefaultFlatnessTolerance)
	if err != nil {
		return Outline{}, err
	}
	pb := newOutlineBuilder(0)
	for _, pl := range lines {
		for i, q := range pl.Points {
			if i == 0 {
				pb.MoveTo(q)
			} else {
				pb.LineTo(q)
			}
		}
		if pl.Closed {
			pb.Close()
		}
	}
	return pb.Build()
}
