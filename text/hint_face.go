package text

import (
	"encoding/binary"
	"math"

	"recursiveai.org/go/onefont"
)

// Per-face and per-size state of the hinter, and glyph loading. The hinted
// outline of a glyph is computed by running the font's programs at the
// drawing size; sizes and outlines are cached per face.

const (
	hintMinPx       = 4
	hintMaxPx       = 400
	hintProgBudget  = 1 << 20 // fpgm and prep
	hintGlyphBudget = 1 << 18 // one glyph program
	hintTotalBudget = 1 << 20 // all programs of one top-level glyph
	hintMaxSizes    = 16
	hintMaxOutlines = 8192
	hintMaxPoints   = 1 << 14
	hintMaxParts    = 512
	hintMaxDepth    = 8
)

type hintFace struct {
	f          *onefont.Face
	ok         bool
	upem       int
	glyf, loca []byte
	longLoca   bool
	numGlyphs  int
	fpgm, prep []byte
	cvtFU      []int32
	nTwilight  int
	nStorage   int
	maxStack   int
	sizes      map[int64]*hintSize
	sizeCount  int
	hasProgram bool
}

type hintOut struct {
	segs []onefont.PathSegment
	ok   bool
}

type hintSize struct {
	bad      bool
	noGlyph  bool // the prep program switched glyph programs off
	scale    int64
	ppem     int32
	cvt      []int32
	storage  []int32
	twilight *hzone
	defGS    hgs
	funcs    []hintFunc
	idefs    map[int]hintFunc
	outs     map[onefont.GlyphID]hintOut
}

func parseHintFace(fc *face) *hintFace {
	f := fc.f
	hf := &hintFace{f: f}
	if f.OutlineFormat() != onefont.OutlineTrueType {
		return hf
	}
	head, maxp := f.Table(onefont.TagHead), f.Table(onefont.TagMaxp)
	hf.glyf, hf.loca = f.Table(onefont.TagGlyf), f.Table(onefont.TagLoca)
	hf.fpgm, hf.prep = f.Table(onefont.MakeTag("fpgm")), f.Table(onefont.MakeTag("prep"))
	if len(head) < 54 || len(maxp) < 32 || len(hf.glyf) == 0 || len(hf.loca) == 0 {
		return hf
	}
	hf.upem = int(binary.BigEndian.Uint16(head[18:]))
	hf.longLoca = binary.BigEndian.Uint16(head[50:]) != 0
	hf.numGlyphs = int(binary.BigEndian.Uint16(maxp[4:]))
	need := (hf.numGlyphs + 1) * 2
	if hf.longLoca {
		need *= 2
	}
	if hf.upem < 16 || hf.upem > 16384 || len(hf.loca) < need {
		return hf
	}
	hf.nTwilight = min(int(binary.BigEndian.Uint16(maxp[16:])), hintMaxTwilight) + 4
	hf.nStorage = min(int(binary.BigEndian.Uint16(maxp[18:])), hintMaxStore)
	hf.maxStack = min(int(binary.BigEndian.Uint16(maxp[24:])), hintMaxStack) + 32
	if cvt := f.Table(onefont.MakeTag("cvt ")); len(cvt) >= 2 {
		n := min(len(cvt)/2, hintMaxCVT)
		hf.cvtFU = make([]int32, n)
		for i := range hf.cvtFU {
			hf.cvtFU[i] = int32(int16(binary.BigEndian.Uint16(cvt[2*i:])))
		}
	}
	hf.hasProgram = len(hf.fpgm) > 0 || len(hf.prep) > 0
	hf.sizes = map[int64]*hintSize{}
	hf.ok = true
	return hf
}

// hintedOutline returns the grid-fitted outline of glyph g at px pixels per em
// in font units (y up), or false when the glyph is drawn unhinted: a font
// without instructions, a CFF font, a size outside 4 to 400 px, or any glyph
// or font program that fails.
func (fc *face) hintedOutline(g onefont.GlyphID, px float64) ([]onefont.PathSegment, bool) {
	if !(px >= hintMinPx && px <= hintMaxPx) {
		return nil, false
	}
	fc.hintMu.Lock()
	defer fc.hintMu.Unlock()
	if fc.hint == nil {
		fc.hint = parseHintFace(fc)
	}
	hf := fc.hint
	if !hf.ok {
		return nil, false
	}
	hs := hf.size(px)
	if hs.bad || hs.noGlyph {
		return nil, false
	}
	if o, ok := hs.outs[g]; ok {
		return o.segs, o.ok
	}
	segs, ok := hf.hintGlyph(hs, g, px)
	if len(hs.outs) >= hintMaxOutlines {
		clear(hs.outs)
	}
	hs.outs[g] = hintOut{segs, ok}
	return segs, ok
}

func (hf *hintFace) size(px float64) *hintSize {
	scale := int64(math.Round(px * 64 * 65536 / float64(hf.upem)))
	if hs, ok := hf.sizes[scale]; ok {
		return hs
	}
	if len(hf.sizes) >= hintMaxSizes {
		clear(hf.sizes)
	}
	hs := &hintSize{scale: scale, ppem: int32(math.Round(px)), outs: map[onefont.GlyphID]hintOut{}}
	hf.sizes[scale] = hs
	hf.setup(hs)
	return hs
}

func (hf *hintFace) newInterp(hs *hintSize, steps *int) *interp {
	return &interp{hf: hf, scale: hs.scale, ppem: hs.ppem, steps: steps, maxStack: hf.maxStack,
		stack: make([]int32, 0, 64)}
}

// setup runs the font and control-value programs for a size.
func (hf *hintFace) setup(hs *hintSize) {
	if !hf.hasProgram {
		hs.bad = true // nothing to hint with
		return
	}
	steps := hintProgBudget * 2
	it := hf.newInterp(hs, &steps)
	it.cvt = make([]int32, len(hf.cvtFU))
	for i, v := range hf.cvtFU {
		it.cvt[i] = it.scaleFU(v)
	}
	it.storage = make([]int32, hf.nStorage)
	it.twilight = newHZone(hf.nTwilight)
	it.glyph = newHZone(0)
	it.zones = [2]*hzone{it.twilight, it.glyph}
	it.progs = [3][]byte{hf.fpgm, hf.prep, nil}
	it.allowDef = true
	it.gs = hintDefaultGS()
	for _, p := range []int{0, 1} {
		if len(it.progs[p]) == 0 {
			continue
		}
		it.gs = hintDefaultGS()
		it.stack = it.stack[:0]
		it.iupX, it.iupY, it.bad = false, false, false
		if err := it.run(p, hintProgBudget); err != nil {
			hs.bad = true
			return
		}
	}
	gs := it.gs
	hs.noGlyph = gs.instruct&1 != 0
	// Glyph programs start from the state the control-value program left,
	// with the references and vectors reset.
	gs.rp0, gs.rp1, gs.rp2 = 0, 0, 0
	gs.zp0, gs.zp1, gs.zp2 = 1, 1, 1
	gs.loop = 1
	gs.pv, gs.fv, gs.dv = vec{0x4000, 0}, vec{0x4000, 0}, vec{0x4000, 0}
	if gs.instruct&2 != 0 {
		keep := gs.instruct
		gs = hintDefaultGS()
		gs.instruct = keep
	}
	hs.defGS = gs
	hs.cvt, hs.storage, hs.twilight = it.cvt, it.storage, it.twilight
	hs.funcs, hs.idefs = it.funcs, it.idefs
}

// hpoly is the points of a hinted glyph in 26.6 pixels: the contours' points
// (without phantom points), their on-curve flags and the contour ends.
type hpoly struct {
	pts  []vec
	on   []bool
	ends []int
}

// hintGlyph hints glyph g. It reports false when the glyph needs no hinting
// (no instructions anywhere) or anything fails.
func (hf *hintFace) hintGlyph(hs *hintSize, g onefont.GlyphID, px float64) ([]onefont.PathSegment, bool) {
	steps := hintTotalBudget
	parts := 0
	hinted := false
	hp, ok := hf.loadGlyph(hs, g, 0, &steps, &parts, &hinted)
	if !ok || !hinted || len(hp.pts) == 0 {
		return nil, false
	}
	k := float64(hf.upem) / (64 * px)
	return hintSegments(hp, k), true
}

func (hf *hintFace) glyphData(g onefont.GlyphID) ([]byte, bool) {
	if int(g) >= hf.numGlyphs {
		return nil, false
	}
	var a, b int
	if hf.longLoca {
		a = int(binary.BigEndian.Uint32(hf.loca[4*int(g):]))
		b = int(binary.BigEndian.Uint32(hf.loca[4*int(g)+4:]))
	} else {
		a = 2 * int(binary.BigEndian.Uint16(hf.loca[2*int(g):]))
		b = 2 * int(binary.BigEndian.Uint16(hf.loca[2*int(g)+2:]))
	}
	if a < 0 || b < a || b > len(hf.glyf) {
		return nil, false
	}
	return hf.glyf[a:b], true
}

func (hf *hintFace) scaleFU(hs *hintSize, v int32) int32 {
	it := interp{scale: hs.scale}
	return it.scaleFU(v)
}

// loadGlyph returns the hinted points of a glyph; composites are assembled
// from their hinted components.
func (hf *hintFace) loadGlyph(hs *hintSize, g onefont.GlyphID, depth int, steps, parts *int, hinted *bool) (hpoly, bool) {
	var out hpoly
	data, ok := hf.glyphData(g)
	if !ok {
		return out, false
	}
	if len(data) == 0 {
		return out, true
	}
	if len(data) < 10 {
		return out, false
	}
	nc := int(int16(binary.BigEndian.Uint16(data)))
	if nc >= 0 {
		return hf.loadSimple(hs, g, data, nc, steps, hinted)
	}
	if depth >= hintMaxDepth {
		return out, false
	}
	// Composite: each component hinted on its own; the composite's own
	// instructions do not run.
	p := 10
	for {
		if p+4 > len(data) {
			return out, false
		}
		flags := int(binary.BigEndian.Uint16(data[p:]))
		gi := onefont.GlyphID(binary.BigEndian.Uint16(data[p+2:]))
		p += 4
		var a1, a2 int32
		if flags&1 != 0 {
			if p+4 > len(data) {
				return out, false
			}
			a1, a2 = int32(int16(binary.BigEndian.Uint16(data[p:]))), int32(int16(binary.BigEndian.Uint16(data[p+2:])))
			p += 4
		} else {
			if p+2 > len(data) {
				return out, false
			}
			a1, a2 = int32(int8(data[p])), int32(int8(data[p+1]))
			p += 2
		}
		if flags&2 == 0 {
			return out, false // point matching is not hinted
		}
		xx, yy, xy, yx := int32(0x4000), int32(0x4000), int32(0), int32(0)
		rd := func() int32 {
			if p+2 > len(data) {
				return 0
			}
			v := int32(int16(binary.BigEndian.Uint16(data[p:])))
			p += 2
			return v
		}
		switch {
		case flags&0x8 != 0:
			xx = rd()
			yy = xx
		case flags&0x40 != 0:
			xx, yy = rd(), rd()
		case flags&0x80 != 0:
			xx, yx, xy, yy = rd(), rd(), rd(), rd()
		}
		if p > len(data) {
			return out, false
		}
		if *parts++; *parts > hintMaxParts {
			return out, false
		}
		child, ok := hf.loadGlyph(hs, gi, depth+1, steps, parts, hinted)
		if !ok {
			return out, false
		}
		dx, dy := hf.scaleFU(hs, a1), hf.scaleFU(hs, a2)
		if flags&4 != 0 {
			dy = (dy + 32) &^ 63
		}
		base := len(out.pts)
		if base+len(child.pts) > hintMaxPoints {
			return out, false
		}
		for i, v := range child.pts {
			x := int32((int64(xx)*int64(v.x) + int64(xy)*int64(v.y) + 0x2000) >> 14)
			y := int32((int64(yx)*int64(v.x) + int64(yy)*int64(v.y) + 0x2000) >> 14)
			out.pts = append(out.pts, vec{x + dx, y + dy})
			out.on = append(out.on, child.on[i])
		}
		for _, e := range child.ends {
			out.ends = append(out.ends, e+base)
		}
		if flags&0x20 == 0 {
			break
		}
	}
	return out, true
}

func (hf *hintFace) loadSimple(hs *hintSize, g onefont.GlyphID, data []byte, nc int, steps *int, hinted *bool) (hpoly, bool) {
	var out hpoly
	p := 10
	if nc == 0 {
		return out, true
	}
	if p+2*nc+2 > len(data) {
		return out, false
	}
	ends := make([]int, nc)
	prev := -1
	for i := range ends {
		e := int(binary.BigEndian.Uint16(data[p+2*i:]))
		if e <= prev {
			return out, false
		}
		ends[i], prev = e, e
	}
	n := prev + 1
	if n > hintMaxPoints {
		return out, false
	}
	p += 2 * nc
	il := int(binary.BigEndian.Uint16(data[p:]))
	p += 2
	if p+il > len(data) {
		return out, false
	}
	instr := data[p : p+il]
	p += il
	flags := make([]uint8, n)
	for i := 0; i < n; {
		if p >= len(data) {
			return out, false
		}
		f := data[p]
		p++
		flags[i] = f
		i++
		if f&8 != 0 {
			if p >= len(data) {
				return out, false
			}
			r := int(data[p])
			p++
			for ; r > 0 && i < n; r-- {
				flags[i] = f
				i++
			}
		}
	}
	xs, ys := make([]int32, n), make([]int32, n)
	coord := func(dst []int32, short, same uint8) bool {
		var v int32
		for i := 0; i < n; i++ {
			f := flags[i]
			switch {
			case f&short != 0:
				if p >= len(data) {
					return false
				}
				d := int32(data[p])
				p++
				if f&same == 0 {
					d = -d
				}
				v += d
			case f&same == 0:
				if p+2 > len(data) {
					return false
				}
				v += int32(int16(binary.BigEndian.Uint16(data[p:])))
				p += 2
			}
			dst[i] = v
		}
		return true
	}
	if !coord(xs, 2, 16) || !coord(ys, 4, 32) {
		return out, false
	}
	// Scale to 26.6 and add the four phantom points.
	it := interp{scale: hs.scale}
	z := newHZone(n + 4)
	z.ends = ends
	for i := 0; i < n; i++ {
		z.org[i] = vec{it.scaleFU(xs[i]), it.scaleFU(ys[i])}
		if flags[i]&1 != 0 {
			z.tags[i] = tagOn
		}
	}
	adv, lsb := hf.metrics(g)
	xmin := int32(int16(binary.BigEndian.Uint16(data[2:])))
	ymax := int32(int16(binary.BigEndian.Uint16(data[8:])))
	z.org[n] = vec{it.scaleFU(xmin - lsb), 0}
	z.org[n+1] = vec{it.scaleFU(xmin - lsb + adv), 0}
	z.org[n+2] = vec{0, it.scaleFU(ymax)}
	z.org[n+3] = vec{0, it.scaleFU(ymax - adv)}
	copy(z.cur, z.org)
	if len(instr) > 0 {
		*hinted = true
		if !hf.runGlyph(hs, z, instr, steps) {
			return out, false
		}
	}
	out.pts = z.cur[:n]
	out.on = make([]bool, n)
	for i := range out.on {
		out.on[i] = z.tags[i]&tagOn != 0
	}
	out.ends = ends
	return out, true
}

func (hf *hintFace) metrics(g onefont.GlyphID) (adv, lsb int32) {
	a, l := hf.f.HMetrics(g)
	return int32(a), int32(l)
}

func (hf *hintFace) runGlyph(hs *hintSize, z *hzone, instr []byte, steps *int) bool {
	it := hf.newInterp(hs, steps)
	it.cvt = append([]int32(nil), hs.cvt...)
	it.storage = append([]int32(nil), hs.storage...)
	it.twilight = hs.twilight.clone()
	it.glyph = z
	it.zones = [2]*hzone{it.twilight, z}
	it.progs = [3][]byte{hf.fpgm, hf.prep, instr}
	it.funcs, it.idefs = hs.funcs, hs.idefs
	it.gs = hs.defGS
	it.inGlyph = true
	return it.run(2, hintGlyphBudget) == nil
}

// hintSegments turns hinted points into outline segments in font units, y up,
// with the same contour shape as the plain outline: implied on-curve points
// between consecutive off-curve ones.
func hintSegments(hp hpoly, k float64) []onefont.PathSegment {
	type hp2 struct {
		x, y float64
		on   bool
	}
	var segs []onefont.PathSegment
	pt := func(x, y float64) onefont.Point { return onefont.Point{X: float32(x * k), Y: float32(y * k)} }
	first := 0
	for _, end := range hp.ends {
		a, b := first, end
		first = end + 1
		if b-a < 1 {
			continue
		}
		var q []hp2
		n := b - a + 1
		at := func(i int) hp2 {
			v := hp.pts[a+(i%n)]
			return hp2{float64(v.x), float64(v.y), hp.on[a+(i%n)]}
		}
		// Rotate to start on an on-curve point, or on the midpoint of two off ones.
		s := -1
		for i := 0; i < n; i++ {
			if at(i).on {
				s = i
				break
			}
		}
		if s < 0 {
			p0, p1 := at(0), at(n-1)
			q = append(q, hp2{(p0.x + p1.x) / 2, (p0.y + p1.y) / 2, true})
			s = 0
			for i := 0; i < n; i++ {
				q = append(q, at(i))
			}
		} else {
			for i := 0; i < n; i++ {
				q = append(q, at(s+i))
			}
		}
		// Insert the implied on-curve points.
		var r []hp2
		for i, c := range q {
			r = append(r, c)
			nx := q[(i+1)%len(q)]
			if !c.on && !nx.on {
				r = append(r, hp2{(c.x + nx.x) / 2, (c.y + nx.y) / 2, true})
			}
		}
		segs = append(segs, onefont.PathSegment{Kind: onefont.PathMove, Pts: [3]onefont.Point{pt(r[0].x, r[0].y)}})
		for i := 1; i < len(r); {
			if r[i].on {
				segs = append(segs, onefont.PathSegment{Kind: onefont.PathLine, Pts: [3]onefont.Point{pt(r[i].x, r[i].y)}})
				i++
				continue
			}
			end := r[0]
			if i+1 < len(r) {
				end = r[i+1]
			}
			segs = append(segs, onefont.PathSegment{Kind: onefont.PathQuad, Pts: [3]onefont.Point{pt(r[i].x, r[i].y), pt(end.x, end.y)}})
			i += 2
		}
		segs = append(segs, onefont.PathSegment{Kind: onefont.PathClose})
	}
	return segs
}
