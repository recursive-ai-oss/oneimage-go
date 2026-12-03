package psd

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
)

// parsePatterns reads the patterns of a Patt, Pat2 or Pat3 block (the
// specification's pattern structure: a version, an image mode, a Unicode
// name, the Pascal-string id and a virtual memory array list), RGB or gray at
// 8 or 16 bits with raw or run-length channels.
func parsePatterns(d []byte, out map[string]*layers.EffectPattern) {
	r := &reader{d: d}
	for r.left() >= 4 && r.err == nil {
		n := int64(r.u32())
		body := r.take(n)
		if r.err != nil {
			return
		}
		if n%4 != 0 {
			r.take(4 - n%4)
			r.err = nil
		}
		if id, pat := parsePattern(body); pat != nil {
			if _, dup := out[id]; !dup {
				out[id] = pat
			}
		}
	}
}

func parsePattern(d []byte) (string, *layers.EffectPattern) {
	r := &reader{d: d}
	if r.u32() != 1 {
		return "", nil
	}
	mode := ColorMode(r.u32())
	r.take(4) // the point
	nm := int64(r.u32())
	r.take(nm * 2)
	idn := int(r.u8())
	id := string(r.take(int64(idn)))
	if r.err != nil || (mode != ModeRGB && mode != ModeGrayscale) {
		return "", nil
	}
	if r.u32() != 3 {
		return "", nil
	}
	vlen := int64(r.u32())
	vm := &reader{d: r.take(vlen)}
	if r.err != nil {
		return "", nil
	}
	top, left, bottom, right := int(vm.i32()), int(vm.i32()), int(vm.i32()), int(vm.i32())
	nch := int(vm.u32())
	w, h := right-left, bottom-top
	if w <= 0 || h <= 0 || int64(w)*int64(h) > 1<<24 || nch > 64 {
		return "", nil
	}
	want := 3
	if mode == ModeGrayscale {
		want = 1
	}
	var planes [][]uint8
	for c := 0; c < nch && vm.err == nil; c++ {
		if vm.u32() == 0 {
			continue
		}
		cl := int64(vm.u32())
		cb := &reader{d: vm.take(cl)}
		depth := int(cb.u32())
		cb.take(16)
		cb.u16()
		comp := cb.u8()
		if cb.err != nil || (depth != 8 && depth != 16) {
			return "", nil
		}
		rb := w * depth / 8
		plane := make([]byte, rb*h)
		switch comp {
		case 0:
			copy(plane, cb.take(int64(len(plane))))
		case 1:
			counts := make([]int, h)
			for y := range counts {
				counts[y] = int(cb.u16())
			}
			for y := 0; y < h && cb.err == nil; y++ {
				if unpackBits(plane[y*rb:(y+1)*rb], cb.take(int64(counts[y]))) != nil {
					return "", nil
				}
			}
		default:
			return "", nil
		}
		if cb.err != nil {
			return "", nil
		}
		p8 := make([]uint8, w*h)
		for i := range p8 {
			if depth == 8 {
				p8[i] = plane[i]
			} else {
				p8[i] = plane[i*2]
			}
		}
		planes = append(planes, p8)
		if len(planes) == want {
			break
		}
	}
	if len(planes) < want {
		return "", nil
	}
	pat := &layers.EffectPattern{ID: id, Width: w, Height: h, NRGBA: make([]uint8, w*h*4)}
	for i := 0; i < w*h; i++ {
		if want == 3 {
			pat.NRGBA[i*4], pat.NRGBA[i*4+1], pat.NRGBA[i*4+2] = planes[0][i], planes[1][i], planes[2][i]
		} else {
			pat.NRGBA[i*4], pat.NRGBA[i*4+1], pat.NRGBA[i*4+2] = planes[0][i], planes[0][i], planes[0][i]
		}
		pat.NRGBA[i*4+3] = 255
	}
	return id, pat
}

func (f *File) loadPatterns(p *parsed, c *readConfig) {
	m := map[string]*layers.EffectPattern{}
	scan := func(bs []Block) {
		for _, b := range bs {
			if b.Key == "Patt" || b.Key == "Pat2" || b.Key == "Pat3" {
				parsePatterns(b.Data, m)
			}
		}
	}
	scan(p.docBlocks)
	for i := range p.layers {
		scan(p.layers[i].blocks)
	}
	f.patterns = m
}

func (f *File) patternMap() map[string]*layers.EffectPattern { return f.patterns }

// gradientFill draws a GdFl or PtFl layer from its settings; nil falls back
// to the stored pixels.
func (f *File) gradientFill(rec *rawLayer, p *parsed, c *readConfig, prof *oneimage.Profile) *layers.FillLayer {
	b := rec.block("GdFl")
	if b == nil {
		b = rec.block("PtFl")
	}
	if b == nil || len(b.Data) < 4 {
		return nil
	}
	n, _, err := parseDescriptor(b.Data[4:], c.lim.MaxDescriptorDepth, c.lim.MaxDescriptorItems)
	if err != nil {
		return nil
	}
	doc := f.doc.Bounds()
	area := image.Rect(rec.left, rec.top, max(rec.right, rec.left), max(rec.bottom, rec.top))
	box := area
	shape := false
	if vm := rec.block("vsms"); vm != nil {
		box, shape = vectorBounds(vm.Data, doc.Dx(), doc.Dy()), true
	} else if vm := rec.block("vmsk"); vm != nil {
		box, shape = vectorBounds(vm.Data, doc.Dx(), doc.Dy()), true
	}
	if box.Empty() {
		if mh, ok := parseMaskHeader(rec.maskData); ok && !mh.rect.Empty() {
			box = mh.rect
		} else {
			box = doc
		}
	}
	var brush oneimage.Brush
	if rec.block("GdFl") != nil {
		gf, ok := readGradientFill(n)
		if !ok || (gf.AlignWithLayer && min(box.Dx(), box.Dy()) < 16) {
			return nil
		}
		if !gf.AlignWithLayer {
			box = doc
		}
		brush = &layers.GradientFillBrush{Fill: *gf, Box: box}
	} else {
		sr := &styleReader{patterns: f.patterns}
		pf := sr.readPatternFill(n)
		if pf == nil || pf.Scale != 1 || pf.PhaseX != 0 || pf.PhaseY != 0 {
			return nil
		}
		origin := image.Pt(0, 0)
		pf.LinkWithLayer = false
		if shape {
			pf.LinkWithLayer, origin = true, image.Pt(box.Min.X+1, box.Min.Y)
		}
		brush = &layers.PatternFillBrush{Fill: *pf, Origin: origin}
	}
	brush = f.storedColours(rec, p, c, prof, brush)
	fl, err := f.doc.NewFillLayer(f.layerName(rec), brush)
	if err != nil {
		return nil
	}
	return fl
}

// storedColours lets the raster Photoshop stored with a fill layer supply
// the colours, so the common case matches what Photoshop drew and the
// settings only supply what the raster does not cover: the alpha, and any
// area beyond the stored rectangle.
func (f *File) storedColours(rec *rawLayer, p *parsed, c *readConfig, prof *oneimage.Profile, inner oneimage.Brush) oneimage.Brush {
	if rec.w() <= 0 || rec.h() <= 0 || p.hdr.mode == ModeBitmap {
		return inner
	}
	has := false
	for _, ch := range rec.chans {
		if ch.id == 0 && len(ch.data) > 2 {
			has = true
		}
	}
	if !has {
		return inner
	}
	s, err := f.layerSamples(rec, p, c, prof)
	if err != nil {
		return inner
	}
	pm, err := s.pixmap(false, false)
	if err != nil {
		return inner
	}
	return &storedColourBrush{inner: inner, pm: pm, at: image.Pt(rec.left, rec.top)}
}

// storedColourBrush paints inner's alpha with the colours of a stored raster
// wherever the raster lies.
type storedColourBrush struct {
	inner oneimage.Brush
	pm    *oneimage.Pixmap
	at    image.Point
}

// FillRow implements [oneimage.Brush].
func (b *storedColourBrush) FillRow(x, y int, rgba []float32) {
	b.inner.FillRow(x, y, rgba)
	r := b.pm.Bounds()
	py := y - b.at.Y + r.Min.Y
	if py < r.Min.Y || py >= r.Max.Y {
		return
	}
	for i := 0; i+3 < len(rgba); i += 4 {
		px := x + i/4 - b.at.X + r.Min.X
		if px < r.Min.X || px >= r.Max.X {
			continue
		}
		c := color.NRGBA64Model.Convert(b.pm.At(px, py)).(color.NRGBA64)
		rgba[i], rgba[i+1], rgba[i+2] = float32(c.R)/65535, float32(c.G)/65535, float32(c.B)/65535
	}
}

// patternItem registers a pattern to be written and adds the descriptor
// items that name it.
func (f *File) patternItem(pf *layers.PatternFill, l *itemList) (*dnode, error) {
	id := patternID(&pf.Pattern)
	name := "Pattern"
	if f.newPatterns == nil {
		f.newPatterns = map[string]*layers.EffectPattern{}
	}
	if _, ok := f.newPatterns[id]; !ok {
		f.newPatterns[id] = &pf.Pattern
		f.newOrder = append(f.newOrder, id)
	}
	l.add("Ptrn", dObjc("Ptrn", "Nm  ", dText(name), "Idnt", dText(id)))
	l.add("Scl ", pct(pf.Scale))
	l.add("Algn", dBool(pf.LinkWithLayer))
	l.add("phase", dObjc("Pnt ", "Hrzn", dDoub(pf.PhaseX), "Vrtc", dDoub(pf.PhaseY)))
	return nil, nil
}

// patternID names a pattern by its ID, or when it has none by its pixels, in the UUID layout Photoshop uses.
func patternID(p *layers.EffectPattern) string {
	if p.ID != "" {
		return p.ID
	}
	h := sha256.New()
	_ = binary.Write(h, binary.BigEndian, [2]uint32{uint32(p.Width), uint32(p.Height)})
	h.Write(p.NRGBA)
	s := h.Sum(nil)
	return fmt.Sprintf("%x-%x-%x-%x-%x", s[0:4], s[4:6], s[6:8], s[8:10], s[10:16])
}

// patternBlock encodes patterns as one Patt block.
func patternBlock(ids []string, pats map[string]*layers.EffectPattern) []byte {
	be := binary.BigEndian
	var out []byte
	for _, id := range ids {
		p := pats[id]
		w, h := p.Width, p.Height
		var chans []byte
		for c := 0; c < 3; c++ {
			data := make([]byte, w*h)
			for i := range data {
				data[i] = p.NRGBA[i*4+c]
			}
			body := be.AppendUint32(nil, 8)
			body = append(body, rectBytes(0, 0, h, w)...)
			body = be.AppendUint16(body, 8)
			body = append(body, 0)
			body = append(body, data...)
			chans = be.AppendUint32(chans, 1)
			chans = be.AppendUint32(chans, uint32(len(body)))
			chans = append(chans, body...)
		}
		chans = be.AppendUint32(chans, 0)
		chans = be.AppendUint32(chans, 0)
		vma := rectBytes(0, 0, h, w)
		vma = be.AppendUint32(vma, 3)
		vma = append(vma, chans...)
		vm := be.AppendUint32(nil, 3)
		vm = be.AppendUint32(vm, uint32(len(vma)))
		vm = append(vm, vma...)
		var body []byte
		body = be.AppendUint32(body, 1)
		body = be.AppendUint32(body, 3)
		body = be.AppendUint16(body, 0)
		body = be.AppendUint16(body, 0)
		var w2 dwriter
		w2.unicode("Pattern")
		body = append(body, w2.b...)
		body = append(body, byte(len(id)))
		body = append(body, id...)
		body = append(body, vm...)
		out = be.AppendUint32(out, uint32(len(body)))
		out = append(out, body...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

func rectBytes(t, l, b, r int) []byte {
	var o []byte
	for _, v := range [...]int{t, l, b, r} {
		o = binary.BigEndian.AppendUint32(o, uint32(int32(v)))
	}
	return o
}

// fillBlocks writes a fill layer's settings block when its brush is not the
// one read from the file.
func (f *File) fillBlocks(l *layers.FillLayer, st *layerState) ([]override, error) {
	if st != nil && st.fillBrush != nil && st.fillBrush == l.Brush() {
		return nil, nil
	}
	enc := func(d *dnode) []byte {
		var w dwriter
		w.u32(16)
		d.encode(&w)
		return w.b
	}
	drop := func(keep string) []override {
		var o []override
		for _, k := range []string{"SoCo", "GdFl", "PtFl"} {
			if k != keep {
				o = append(o, override{key: k, drop: true})
			}
		}
		return o
	}
	switch b := l.Brush().(type) {
	case oneimage.SolidColorBrush:
		c, _ := b.SolidColor()
		d := dObjc("null", "Clr ", dColor255(c))
		return append(drop("SoCo"), override{key: "SoCo", data: enc(d)}), nil
	case *layers.GradientFillBrush:
		var il itemList
		dGradientFill(b.Fill, &il)
		il.add("Dthr", dBool(false))
		return append(drop("GdFl"), override{key: "GdFl", data: enc(dObjc("null", il.kv...))}), nil
	case *layers.PatternFillBrush:
		var il itemList
		pf := b.Fill
		if _, err := f.patternItem(&pf, &il); err != nil {
			return nil, err
		}
		return append(drop("PtFl"), override{key: "PtFl", data: enc(dObjc("null", il.kv...))}), nil
	}
	return drop(""), nil
}

func dColor255(c [4]float32) *dnode {
	return dObjc("RGBC", "Rd  ", dDoub(float64(c[0])*255), "Grn ", dDoub(float64(c[1])*255), "Bl  ", dDoub(float64(c[2])*255))
}
