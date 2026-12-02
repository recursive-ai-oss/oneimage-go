package text

import (
	"encoding/binary"
	"math"
	"sort"

	"recursiveai.org/go/onefont"
)

// COLR and CPAL tables. Version 0 glyphs are stacks of layer glyphs; version 1
// glyphs are paint graphs, compiled here into a flat tree under budgets (the
// node count, the depth and reference cycles) before anything is drawn.
// Tables are untrusted: every offset and count is checked where it is read, and
// a table that fails its header checks makes the font a font without colour
// glyphs.

const (
	// colrMaxNodes is the most paint nodes one glyph may expand to, counting
	// shared subgraphs once per use.
	colrMaxNodes = 4096
	// colrMaxDepth is the deepest paint nesting.
	colrMaxDepth = 64
	// colrMaxStops bounds one colour line.
	colrMaxStops = 1024
	// colrMaxGroupPixels bounds the offscreen group one glyph is painted in.
	colrMaxGroupPixels = 1 << 24
	// colrMaxWork bounds the pixels all nodes of one glyph process together.
	colrMaxWork = 1 << 29
)

type colrTable struct {
	numPalettes int
	colr, cpal  []byte

	// version 0
	nBase, baseOff   int
	nLayer, layerOff int
	// version 1
	nBase1, base1Off  int
	nLayers1, layers1 int // LayerList start and count
	clipOff           int // ClipList start, 0 when absent
	numEntries        int // palette entries per palette
	numColors, colOff int
	palIdxOff         int
	hasV1             bool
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

func be24(b []byte, o int) (int, bool) {
	if o < 0 || o+3 > len(b) {
		return 0, false
	}
	return int(b[o])<<16 | int(b[o+1])<<8 | int(b[o+2]), true
}

func s16(b []byte, o int) float64 {
	if o < 0 || o+2 > len(b) {
		return 0
	}
	return float64(int16(binary.BigEndian.Uint16(b[o:])))
}

func f2dot14(b []byte, o int) float64 { return s16(b, o) / 16384 }

func fixed16(b []byte, o int) float64 {
	if o < 0 || o+4 > len(b) {
		return 0
	}
	return float64(int32(binary.BigEndian.Uint32(b[o:]))) / 65536
}

// colorTable returns the parsed COLR and CPAL tables of the face, or nil when
// it has none or they are damaged.
func (fc *face) colorTable() *colrTable {
	fc.colrOnce.Do(func() { fc.colr = parseColr(fc.f.Table(onefont.MakeTag("COLR")), fc.f.Table(onefont.MakeTag("CPAL"))) })
	return fc.colr
}

func parseColr(colr, cpal []byte) *colrTable {
	if len(colr) < 14 || len(cpal) < 12 {
		return nil
	}
	t := &colrTable{colr: colr, cpal: cpal}
	var ok bool
	ver, _ := be16(colr, 0)
	if ver > 1 {
		return nil
	}
	if t.nBase, ok = be16(colr, 2); !ok {
		return nil
	}
	if t.baseOff, ok = be32(colr, 4); !ok {
		return nil
	}
	if t.layerOff, ok = be32(colr, 8); !ok {
		return nil
	}
	if t.nLayer, ok = be16(colr, 12); !ok {
		return nil
	}
	if t.nBase > 0 && t.baseOff+6*t.nBase > len(colr) {
		return nil
	}
	if t.nLayer > 0 && t.layerOff+4*t.nLayer > len(colr) {
		return nil
	}
	if ver == 1 && len(colr) >= 34 {
		bl, _ := be32(colr, 14)
		ll, _ := be32(colr, 18)
		cl, _ := be32(colr, 22)
		if bl != 0 {
			if n, ok := be32(colr, bl); ok && bl+4+6*n <= len(colr) {
				t.nBase1, t.base1Off, t.hasV1 = n, bl+4, true
			}
		}
		if ll != 0 {
			if n, ok := be32(colr, ll); ok && ll+4+4*n <= len(colr) {
				t.nLayers1, t.layers1 = n, ll
			}
		}
		if cl != 0 && cl < len(colr) {
			t.clipOff = cl
		}
	}
	// CPAL (versions 0 and 1 share this header).
	t.numEntries, _ = be16(cpal, 2)
	t.numPalettes, _ = be16(cpal, 4)
	t.numColors, _ = be16(cpal, 6)
	t.colOff, ok = be32(cpal, 8)
	t.palIdxOff = 12
	if !ok || t.numPalettes == 0 || t.palIdxOff+2*t.numPalettes > len(cpal) || t.colOff+4*t.numColors > len(cpal) {
		return nil
	}
	return t
}

// has reports whether g has layers or a paint graph.
func (t *colrTable) has(g onefont.GlyphID) bool {
	if t == nil {
		return false
	}
	if _, ok := t.findPaint(g); ok {
		return true
	}
	_, n := t.v0Layers(g)
	return n > 0
}

func (t *colrTable) findPaint(g onefont.GlyphID) (int, bool) {
	if !t.hasV1 {
		return 0, false
	}
	i := sort.Search(t.nBase1, func(i int) bool {
		id, _ := be16(t.colr, t.base1Off+6*i)
		return id >= int(g)
	})
	if i >= t.nBase1 {
		return 0, false
	}
	if id, _ := be16(t.colr, t.base1Off+6*i); id != int(g) {
		return 0, false
	}
	off, ok := be32(t.colr, t.base1Off+6*i+2)
	if !ok {
		return 0, false
	}
	// Offset from the start of the BaseGlyphList, which is 4 bytes before the records.
	off += t.base1Off - 4
	if off <= 0 || off >= len(t.colr) {
		return 0, false
	}
	return off, true
}

// v0Layers returns the first layer record index and the layer count of g.
func (t *colrTable) v0Layers(g onefont.GlyphID) (first, n int) {
	i := sort.Search(t.nBase, func(i int) bool {
		id, _ := be16(t.colr, t.baseOff+6*i)
		return id >= int(g)
	})
	if i >= t.nBase {
		return 0, 0
	}
	if id, _ := be16(t.colr, t.baseOff+6*i); id != int(g) {
		return 0, 0
	}
	first, _ = be16(t.colr, t.baseOff+6*i+2)
	n, _ = be16(t.colr, t.baseOff+6*i+4)
	if first+n > t.nLayer {
		return 0, 0
	}
	return first, n
}

func (t *colrTable) v0Layer(i int) (g onefont.GlyphID, pal int) {
	a, _ := be16(t.colr, t.layerOff+4*i)
	p, _ := be16(t.colr, t.layerOff+4*i+2)
	return onefont.GlyphID(a), p
}

// colour returns palette entry e of palette p (straight RGBA, 0..1). A palette
// past the last one is palette 0; an entry the palette lacks is not found.
func (t *colrTable) colour(p, e int) ([4]float32, bool) {
	if p < 0 || p >= t.numPalettes {
		p = 0
	}
	if e < 0 || e >= t.numEntries {
		return [4]float32{}, false
	}
	first, ok := be16(t.cpal, t.palIdxOff+2*p)
	if !ok || first+e >= t.numColors {
		return [4]float32{}, false
	}
	o := t.colOff + 4*(first+e)
	if o+4 > len(t.cpal) {
		return [4]float32{}, false
	}
	b := t.cpal[o : o+4] // BGRA
	return [4]float32{float32(b[2]) / 255, float32(b[1]) / 255, float32(b[0]) / 255, float32(b[3]) / 255}, true
}

// clipBox returns the clip box of base glyph g in font units.
func (t *colrTable) clipBox(g onefont.GlyphID) (x0, y0, x1, y1 float64, ok bool) {
	if t.clipOff == 0 {
		return
	}
	b := t.colr
	if b[t.clipOff] != 1 {
		return
	}
	n, ok2 := be32(b, t.clipOff+1)
	if !ok2 || t.clipOff+5+7*n > len(b) {
		return
	}
	for i := 0; i < n; i++ {
		o := t.clipOff + 5 + 7*i
		s, _ := be16(b, o)
		e, _ := be16(b, o+2)
		if int(g) < s || int(g) > e {
			continue
		}
		bo, _ := be24(b, o+4)
		bo += t.clipOff
		if bo+9 > len(b) || (b[bo] != 1 && b[bo] != 2) {
			return
		}
		return s16(b, bo+1), s16(b, bo+3), s16(b, bo+5), s16(b, bo+7), true
	}
	return
}

// Paint node kinds of a compiled graph.
const (
	pkLayers uint8 = iota
	pkSolid
	pkLinear
	pkRadial
	pkSweep
	pkGlyph
	pkTransform
	pkComposite
)

type colorStop struct {
	off  float64
	pal  int
	alph float64
}

type paintNode struct {
	kind   uint8
	parent int32
	depth  int16
	cgid   int32 // base glyph this subtree stands for, or -1
	ch     []int32
	gid    onefont.GlyphID // outline of a pkGlyph
	m      affine64        // pkTransform
	mode   uint8           // pkComposite
	// solid
	pal  int
	alph float64
	// gradients: p holds the geometry, ext the extend mode.
	p     [6]float64
	ext   uint8
	stops []colorStop
}

// colrGraph is a compiled paint graph for one base glyph.
type colrGraph struct {
	nodes []paintNode
	clip  [4]float64
	hasCl bool
}

type paintItem struct {
	off    int
	parent int32
}

// compile expands the paint graph of base glyph g. It fails on a cycle, on a
// graph over the node or depth budget and on damaged data.
func (t *colrTable) compile(g onefont.GlyphID) (*colrGraph, bool) {
	root, ok := t.findPaint(g)
	if !ok {
		return nil, false
	}
	cg := &colrGraph{}
	if x0, y0, x1, y1, ok := t.clipBox(g); ok {
		cg.clip, cg.hasCl = [4]float64{x0, y0, x1, y1}, true
	}
	cg.nodes = append(cg.nodes, paintNode{kind: pkLayers, parent: -1, cgid: int32(g)})
	stack := []paintItem{{off: root, parent: 0}}
	b := t.colr
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(cg.nodes) >= colrMaxNodes {
			return nil, false
		}
		par := &cg.nodes[it.parent]
		depth := par.depth + 1
		if depth > colrMaxDepth {
			return nil, false
		}
		idx := int32(len(cg.nodes))
		n := paintNode{parent: it.parent, depth: depth, cgid: -1}
		o := it.off
		if o < 0 || o >= len(b) {
			return nil, false
		}
		format := int(b[o])
		var kids []int // offsets of the children, in paint order
		sub := func(at int) (int, bool) {
			v, ok := be24(b, o+at)
			if !ok || v == 0 {
				return 0, false
			}
			return o + v, true
		}
		switch format {
		case 1: // PaintColrLayers
			if o+6 > len(b) {
				return nil, false
			}
			cnt := int(b[o+1])
			first, _ := be32(b, o+2)
			if first < 0 || first+cnt > t.nLayers1 {
				return nil, false
			}
			n.kind = pkLayers
			for i := 0; i < cnt; i++ {
				v, ok := be32(b, t.layers1+4+4*(first+i))
				if !ok {
					return nil, false
				}
				kids = append(kids, t.layers1+v)
			}
		case 2, 3: // PaintSolid
			pal, ok := be16(b, o+1)
			if !ok || o+5 > len(b) {
				return nil, false
			}
			n.kind, n.pal, n.alph = pkSolid, pal, f2dot14(b, o+3)
		case 4, 5, 6, 7, 8, 9:
			cl, ok := sub(1)
			if !ok {
				return nil, false
			}
			variable := format&1 == 1
			stops, ext, ok := t.colourLine(cl, variable)
			if !ok {
				return nil, false
			}
			n.stops, n.ext = stops, ext
			switch format {
			case 4, 5:
				n.kind = pkLinear
				for i := 0; i < 6; i++ {
					n.p[i] = s16(b, o+4+2*i)
				}
				if o+16 > len(b) {
					return nil, false
				}
			case 6, 7:
				n.kind = pkRadial
				// x0, y0, r0, x1, y1, r1; the radii are unsigned.
				n.p[0], n.p[1] = s16(b, o+4), s16(b, o+6)
				r0, _ := be16(b, o+8)
				n.p[2] = float64(r0)
				n.p[3], n.p[4] = s16(b, o+10), s16(b, o+12)
				r1, _ := be16(b, o+14)
				n.p[5] = float64(r1)
				if o+16 > len(b) {
					return nil, false
				}
			default:
				n.kind = pkSweep
				n.p[0], n.p[1] = s16(b, o+4), s16(b, o+6)
				n.p[2], n.p[3] = f2dot14(b, o+8)*180, f2dot14(b, o+10)*180
				if o+12 > len(b) {
					return nil, false
				}
			}
		case 10: // PaintGlyph
			c, ok := sub(1)
			gid, ok2 := be16(b, o+4)
			if !ok || !ok2 {
				return nil, false
			}
			n.kind, n.gid = pkGlyph, onefont.GlyphID(gid)
			kids = []int{c}
		case 11: // PaintColrGlyph
			gid, ok := be16(b, o+1)
			if !ok {
				return nil, false
			}
			po, ok := t.findPaint(onefont.GlyphID(gid))
			if !ok {
				return nil, false
			}
			// A glyph that is its own ancestor is a cycle.
			for a := it.parent; a >= 0; a = cg.nodes[a].parent {
				if cg.nodes[a].cgid == int32(gid) {
					return nil, false
				}
			}
			n.kind, n.cgid = pkLayers, int32(gid)
			kids = []int{po}
		case 12, 13: // PaintTransform
			c, ok := sub(1)
			to, ok2 := sub(4)
			if !ok || !ok2 || to+24 > len(b) {
				return nil, false
			}
			n.kind = pkTransform
			n.m = affine64{a: fixed16(b, to), b: fixed16(b, to+4), c: fixed16(b, to+8), d: fixed16(b, to+12), e: fixed16(b, to+16), f: fixed16(b, to+20)}
			kids = []int{c}
		case 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31:
			c, ok := sub(1)
			if !ok {
				return nil, false
			}
			n.kind = pkTransform
			n.m, ok = colrSimpleTransform(b, o, format)
			if !ok {
				return nil, false
			}
			kids = []int{c}
		case 32: // PaintComposite
			src, ok := sub(1)
			bd, ok2 := sub(5)
			if !ok || !ok2 || o+5 > len(b) {
				return nil, false
			}
			n.kind, n.mode = pkComposite, b[o+4]
			if n.mode > 27 {
				return nil, false
			}
			kids = []int{src, bd}
		default:
			return nil, false
		}
		cg.nodes = append(cg.nodes, n)
		cg.nodes[it.parent].ch = append(cg.nodes[it.parent].ch, idx)
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, paintItem{off: kids[i], parent: idx})
		}
		if len(stack) > colrMaxNodes*2 {
			return nil, false
		}
	}
	return cg, true
}

// colrSimpleTransform builds the matrix of the translate, scale, rotate and
// skew paints (formats 14..31); the variable forms use their default values.
func colrSimpleTransform(b []byte, o, format int) (affine64, bool) {
	data := o + 4 // after the format byte and the paint offset
	id := affine64{a: 1, d: 1}
	around := func(m affine64, cx, cy float64) affine64 {
		return compose(affine64{a: 1, d: 1, e: cx, f: cy}, compose(m, affine64{a: 1, d: 1, e: -cx, f: -cy}))
	}
	last := func(n int) bool { return data+n <= len(b) }
	switch format &^ 1 { // the variable forms add an index at the end only
	case 14: // translate dx, dy
		if !last(4) {
			return id, false
		}
		return affine64{a: 1, d: 1, e: s16(b, data), f: s16(b, data+2)}, true
	case 16: // scale x, y
		if !last(4) {
			return id, false
		}
		return affine64{a: f2dot14(b, data), d: f2dot14(b, data+2)}, true
	case 18: // scale around centre
		if !last(8) {
			return id, false
		}
		return around(affine64{a: f2dot14(b, data), d: f2dot14(b, data+2)}, s16(b, data+4), s16(b, data+6)), true
	case 20: // uniform scale
		if !last(2) {
			return id, false
		}
		s := f2dot14(b, data)
		return affine64{a: s, d: s}, true
	case 22:
		if !last(6) {
			return id, false
		}
		s := f2dot14(b, data)
		return around(affine64{a: s, d: s}, s16(b, data+2), s16(b, data+4)), true
	case 24, 26: // rotate; a quarter turn is 0.5, counter-clockwise
		need := 2
		if format&^1 == 26 {
			need = 6
		}
		if !last(need) {
			return id, false
		}
		a := f2dot14(b, data) * math.Pi
		sn, cs := math.Sincos(a)
		m := affine64{a: cs, b: sn, c: -sn, d: cs}
		if need == 6 {
			return around(m, s16(b, data+2), s16(b, data+4)), true
		}
		return m, true
	case 28, 30: // skew
		need := 4
		if format&^1 == 30 {
			need = 8
		}
		if !last(need) {
			return id, false
		}
		// The x angle tilts the y axis counter-clockwise, the y angle the x axis.
		m := affine64{a: 1, d: 1, c: -math.Tan(f2dot14(b, data) * math.Pi), b: math.Tan(f2dot14(b, data+2) * math.Pi)}
		if need == 8 {
			return around(m, s16(b, data+4), s16(b, data+6)), true
		}
		return m, true
	}
	return id, false
}

// colourLine reads a ColorLine (or VarColorLine) at offset o.
func (t *colrTable) colourLine(o int, variable bool) ([]colorStop, uint8, bool) {
	b := t.colr
	if o+3 > len(b) {
		return nil, 0, false
	}
	ext := b[o]
	if ext > 2 {
		ext = 0
	}
	n, _ := be16(b, o+1)
	size := 6
	if variable {
		size = 10
	}
	if n == 0 || n > colrMaxStops || o+3+size*n > len(b) {
		return nil, 0, false
	}
	stops := make([]colorStop, n)
	for i := range stops {
		so := o + 3 + size*i
		pal, _ := be16(b, so+2)
		stops[i] = colorStop{off: f2dot14(b, so), pal: pal, alph: f2dot14(b, so+4)}
	}
	sort.SliceStable(stops, func(i, j int) bool { return stops[i].off < stops[j].off })
	return stops, ext, true
}
