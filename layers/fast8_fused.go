package layers

import (
	"image"
)

// The fused byte pass. When a tile is covered by a stack of layers whose
// pixels are all opaque, every layer meets the same backdrop alpha at every
// pixel, so the normal blend of one layer is d' = round(d + (s-d)*a) with
// a = sa/(sa+ia) the same for the whole layer (the colour weights sa/ao and
// ia/ao add up to one). The pass takes the layers four at a time with the
// weight in fixed point: a pixel's three colour bytes stay in registers
// across the group and the tile is written once per group instead of once
// per layer, with no table lookups and no float arithmetic. The result is
// rounded to a byte after every layer like the float path's, but the weight
// has 20 fractional bits where the float path has the noise of float32, so a
// result whose exact value sits on a rounding boundary can fall on the other
// side: one level at most, because a one-level difference reaches the next
// layer scaled by ia/ao, below one (layers whose weight is under 1/16 are
// left to the general path to keep that margin). The alpha byte is the same
// as the general path's. A row with a translucent source pixel is drawn
// again by the general path.

const (
	fusedShift = 20
	fusedHalf  = 1 << (fusedShift - 1)
)

// fusedLayer is one layer of a fused tile: where its rows start and its
// weight.
type fusedLayer struct {
	pix    []uint8
	stride int
	x0     int // byte offset of the tile's first column in a row
	y0     int // layer row of the tile's first row
	k      int // weight of the source, in 1<<fusedShift units
}

// fusedPlan returns the layers of tile tr when the fused pass applies: at
// least two layers draw and each covers the whole tile. The result alpha
// byte is returned with them.
func (c *lctx) fusedPlan(tr image.Rectangle, bg [4]uint8) ([]fusedLayer, uint8, bool) {
	sn := c.sn
	var ls []fusedLayer
	da8 := bg[3]
	for _, n := range sn.nodes {
		if !n.visible || n.opacity <= 0 || !c.reaches(n) {
			continue
		}
		op := n.eff()
		if op <= 0 {
			continue
		}
		if tr.Intersect(image.Rect(n.x, n.y, n.x+n.w, n.y+n.h)) != tr {
			return nil, 0, false
		}
		pm := sn.doc.spill.pageIn(n.pix)
		if pm.Pix8 == nil || pm.Format.Channels() != 4 {
			return nil, 0, false
		}
		// The arithmetic of l8state.row for a source alpha byte of 255.
		var sa8 uint8 = 255
		sa := float32(sa8) * (1.0 / 255)
		sa *= op
		lab := float32(da8) * (1.0 / 255)
		ia := lab * (1 - sa)
		ao := sa + ia
		if !(ao > 0) {
			return nil, 0, false
		}
		w := float64(sa) / float64(ao)
		if w < 1.0/16 {
			return nil, 0, false
		}
		ls = append(ls, fusedLayer{
			pix:    pm.Pix8,
			stride: pm.Stride,
			x0:     (tr.Min.X - n.x) * 4,
			y0:     tr.Min.Y - n.y,
			k:      int(w*(1<<fusedShift) + 0.5),
		})
		da8 = l8q(ao)
	}
	if len(ls) < 2 {
		return nil, 0, false
	}
	return ls, da8, true
}

// fusedTile draws the planned layers into buf (the tile's rows, stride bytes apart), which holds
// the background. A row with a translucent pixel is restored and handed to
// slow, which folds the layers one by one.
func (c *lctx) fusedTile(tr image.Rectangle, buf []uint8, stride int, bg [4]uint8, ls []fusedLayer, qao uint8, slow func(y int)) {
	w := tr.Dx()
	var st [3][layerTile / 2]uint64
	var sink uint8
	for y := 0; y < tr.Dy(); y++ {
		sink += fusedTouch(ls, y+fusedAhead, w)
		dst := buf[y*stride : y*stride+w*4 : y*stride+w*4]
		if !fusedRow(dst, &st, bg, ls, y, qao) {
			for i := 0; i < len(dst); i += 4 {
				dst[i], dst[i+1], dst[i+2], dst[i+3] = bg[0], bg[1], bg[2], bg[3]
			}
			slow(y)
		}
	}
	c.sink = sink
}

// fusedAhead is how many rows ahead of the row being drawn the sources are
// read once: the rows of a layer are a whole layer-row apart in memory, so
// the hardware does not fetch them ahead, and one load per cache line puts
// all the misses of a row in flight together instead of one after another.
const fusedAhead = 2

// fusedTouch loads one byte per cache line of row y of every layer and
// returns their sum so the loads stay.
func fusedTouch(ls []fusedLayer, y, w int) uint8 {
	var sum uint8
	for i := range ls {
		l := &ls[i]
		o := (l.y0+y)*l.stride + l.x0
		if o < 0 || o+w*4 > len(l.pix) {
			continue
		}
		row := l.pix[o : o+w*4]
		for j := 0; j < len(row); j += 64 {
			sum += row[j]
		}
	}
	return sum
}

// fusedRow draws row y of the tile and reports whether every source pixel
// was opaque. Two pixels share a 64-bit word, a colour byte in the low
// byte of each 32-bit half, so each step works on two pixels at once.
func fusedRow(dst []uint8, st *[3][layerTile / 2]uint64, bg [4]uint8, ls []fusedLayer, y int, qao uint8) bool {
	w := len(dst) / 4
	m := w / 2
	row := func(l *fusedLayer) []uint8 {
		o := (l.y0+y)*l.stride + l.x0
		return l.pix[o : o+w*4 : o+w*4]
	}
	s0, s1, s2 := st[0][:m], st[1][:m], st[2][:m]
	for x := range s0 {
		s0[x] = uint64(bg[0]) * fusedLanes
		s1[x] = uint64(bg[1]) * fusedLanes
		s2[x] = uint64(bg[2]) * fusedLanes
	}
	al := ^uint64(0)
	i := 0
	for ; i+4 < len(ls); i += 4 {
		al &= fusedGroup4(nil, s0, s1, s2, row(&ls[i]), row(&ls[i+1]), row(&ls[i+2]), row(&ls[i+3]),
			uint64(ls[i].k), uint64(ls[i+1].k), uint64(ls[i+2].k), uint64(ls[i+3].k), 0)
	}
	// one to four layers are left; the last group writes the tile
	switch len(ls) - i {
	case 4:
		al &= fusedGroup4(dst, s0, s1, s2, row(&ls[i]), row(&ls[i+1]), row(&ls[i+2]), row(&ls[i+3]),
			uint64(ls[i].k), uint64(ls[i+1].k), uint64(ls[i+2].k), uint64(ls[i+3].k), qao)
	case 3:
		al &= fusedGroup3(dst, s0, s1, s2, row(&ls[i]), row(&ls[i+1]), row(&ls[i+2]),
			uint64(ls[i].k), uint64(ls[i+1].k), uint64(ls[i+2].k), qao)
	case 2:
		al &= fusedGroup2(dst, s0, s1, s2, row(&ls[i]), row(&ls[i+1]), uint64(ls[i].k), uint64(ls[i+1].k), qao)
	case 1:
		al &= fusedGroup1(dst, s0, s1, s2, row(&ls[i]), uint64(ls[i].k), qao)
	}
	ok := al&fusedAlpha == fusedAlpha
	if w&1 == 1 {
		// the odd last pixel, layer by layer with the same arithmetic
		x := w - 1
		d := [3]int{int(bg[0]), int(bg[1]), int(bg[2])}
		for li := range ls {
			p := row(&ls[li])[4*x : 4*x+4]
			ok = ok && p[3] == 255
			for c := range d {
				d[c] += ((int(p[c])-d[c])*ls[li].k + fusedHalf) >> fusedShift
			}
		}
		dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = uint8(d[0]), uint8(d[1]), uint8(d[2]), qao
	}
	return ok
}

const (
	fusedOne   = 1 << fusedShift
	fusedMask  = 0x000000ff000000ff
	fusedLanes = 0x0000000100000001
	fusedHalf2 = fusedHalf * fusedLanes
	fusedAlpha = 0xff000000ff000000
)

// The group functions apply their layers to the state words s0..s2 (one per
// colour channel, two pixels each) or, when dst is not nil, write the
// finished pixels with alpha qao. They return the AND of the source words,
// whose alpha bytes are 255 only if every source alpha was.

func fusedGroup4(dst []uint8, s0, s1, s2 []uint64, a, b, c, d []uint8, ka, kb, kc, kd uint64, qao uint8) uint64 {
	m := len(s0)
	s1, s2 = s1[:m], s2[:m]
	a, b, c, d = a[:8*m], b[:8*m], c[:8*m], d[:8*m]
	var al uint64 = ^uint64(0)
	ba := fusedOne - ka
	bb := fusedOne - kb
	bc := fusedOne - kc
	bd := fusedOne - kd
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		pb := fusedLoad(b, 8*x)
		pc := fusedLoad(c, 8*x)
		pd := fusedLoad(d, 8*x)
		al &= pa & pb & pc & pd
		d0, d1, d2 := s0[x], s1[x], s2[x]
		d0 = (pa&fusedMask*ka + d0*ba + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pa>>8&fusedMask*ka + d1*ba + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pa>>16&fusedMask*ka + d2*ba + fusedHalf2) >> fusedShift & fusedMask
		d0 = (pb&fusedMask*kb + d0*bb + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pb>>8&fusedMask*kb + d1*bb + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pb>>16&fusedMask*kb + d2*bb + fusedHalf2) >> fusedShift & fusedMask
		d0 = (pc&fusedMask*kc + d0*bc + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pc>>8&fusedMask*kc + d1*bc + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pc>>16&fusedMask*kc + d2*bc + fusedHalf2) >> fusedShift & fusedMask
		d0 = (pd&fusedMask*kd + d0*bd + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pd>>8&fusedMask*kd + d1*bd + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pd>>16&fusedMask*kd + d2*bd + fusedHalf2) >> fusedShift & fusedMask
		if dst != nil {
			fusedStore(dst, 8*x, d0|d1<<8|d2<<16|uint64(qao)<<24|uint64(qao)<<56)
		} else {
			s0[x], s1[x], s2[x] = d0, d1, d2
		}
	}
	return al
}

func fusedGroup3(dst []uint8, s0, s1, s2 []uint64, a, b, c []uint8, ka, kb, kc uint64, qao uint8) uint64 {
	m := len(s0)
	s1, s2 = s1[:m], s2[:m]
	a, b, c = a[:8*m], b[:8*m], c[:8*m]
	var al uint64 = ^uint64(0)
	ba := fusedOne - ka
	bb := fusedOne - kb
	bc := fusedOne - kc
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		pb := fusedLoad(b, 8*x)
		pc := fusedLoad(c, 8*x)
		al &= pa & pb & pc
		d0, d1, d2 := s0[x], s1[x], s2[x]
		d0 = (pa&fusedMask*ka + d0*ba + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pa>>8&fusedMask*ka + d1*ba + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pa>>16&fusedMask*ka + d2*ba + fusedHalf2) >> fusedShift & fusedMask
		d0 = (pb&fusedMask*kb + d0*bb + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pb>>8&fusedMask*kb + d1*bb + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pb>>16&fusedMask*kb + d2*bb + fusedHalf2) >> fusedShift & fusedMask
		d0 = (pc&fusedMask*kc + d0*bc + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pc>>8&fusedMask*kc + d1*bc + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pc>>16&fusedMask*kc + d2*bc + fusedHalf2) >> fusedShift & fusedMask
		if dst != nil {
			fusedStore(dst, 8*x, d0|d1<<8|d2<<16|uint64(qao)<<24|uint64(qao)<<56)
		} else {
			s0[x], s1[x], s2[x] = d0, d1, d2
		}
	}
	return al
}

func fusedGroup2(dst []uint8, s0, s1, s2 []uint64, a, b []uint8, ka, kb uint64, qao uint8) uint64 {
	m := len(s0)
	s1, s2 = s1[:m], s2[:m]
	a, b = a[:8*m], b[:8*m]
	var al uint64 = ^uint64(0)
	ba := fusedOne - ka
	bb := fusedOne - kb
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		pb := fusedLoad(b, 8*x)
		al &= pa & pb
		d0, d1, d2 := s0[x], s1[x], s2[x]
		d0 = (pa&fusedMask*ka + d0*ba + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pa>>8&fusedMask*ka + d1*ba + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pa>>16&fusedMask*ka + d2*ba + fusedHalf2) >> fusedShift & fusedMask
		d0 = (pb&fusedMask*kb + d0*bb + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pb>>8&fusedMask*kb + d1*bb + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pb>>16&fusedMask*kb + d2*bb + fusedHalf2) >> fusedShift & fusedMask
		if dst != nil {
			fusedStore(dst, 8*x, d0|d1<<8|d2<<16|uint64(qao)<<24|uint64(qao)<<56)
		} else {
			s0[x], s1[x], s2[x] = d0, d1, d2
		}
	}
	return al
}

func fusedGroup1(dst []uint8, s0, s1, s2 []uint64, a []uint8, ka uint64, qao uint8) uint64 {
	m := len(s0)
	s1, s2 = s1[:m], s2[:m]
	a = a[:8*m]
	var al uint64 = ^uint64(0)
	ba := fusedOne - ka
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		al &= pa
		d0, d1, d2 := s0[x], s1[x], s2[x]
		d0 = (pa&fusedMask*ka + d0*ba + fusedHalf2) >> fusedShift & fusedMask
		d1 = (pa>>8&fusedMask*ka + d1*ba + fusedHalf2) >> fusedShift & fusedMask
		d2 = (pa>>16&fusedMask*ka + d2*ba + fusedHalf2) >> fusedShift & fusedMask
		if dst != nil {
			fusedStore(dst, 8*x, d0|d1<<8|d2<<16|uint64(qao)<<24|uint64(qao)<<56)
		} else {
			s0[x], s1[x], s2[x] = d0, d1, d2
		}
	}
	return al
}

// fusedLoad reads eight bytes at i as a little-endian word. The bounds check
// comes first, so the loads fold into one.
func fusedLoad(b []uint8, i int) uint64 {
	_ = b[i+7]
	return uint64(b[i]) | uint64(b[i+1])<<8 | uint64(b[i+2])<<16 | uint64(b[i+3])<<24 |
		uint64(b[i+4])<<32 | uint64(b[i+5])<<40 | uint64(b[i+6])<<48 | uint64(b[i+7])<<56
}

// fusedStore writes v at i, little-endian.
func fusedStore(b []uint8, i int, v uint64) {
	_ = b[i+7]
	b[i], b[i+1], b[i+2], b[i+3] = uint8(v), uint8(v>>8), uint8(v>>16), uint8(v>>24)
	b[i+4], b[i+5], b[i+6], b[i+7] = uint8(v>>32), uint8(v>>40), uint8(v>>48), uint8(v>>56)
}
