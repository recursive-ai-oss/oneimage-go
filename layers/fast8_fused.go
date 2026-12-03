package layers

import (
	"encoding/binary"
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
	x0     int    // byte offset of the tile's first column in a row
	y0     int    // layer row of the tile's first row
	k      int    // weight of the source, in 1<<fusedShift units
	w      uint64 // weight in the single weighted sum
}

// fusedPlanT is what fusedPlan works out for a stack: the layers, the alpha
// byte of the result and, when the weighted sum below is allowed, the sum's
// constants.
type fusedPlanT struct {
	ls  []fusedLayer
	qao uint8
	sum bool      // the single weighted sum applies
	c0  [3]uint64 // its starting value per colour channel: backdrop term plus rounding
}

// fusedPlan returns the layers of tile tr when the fused pass applies: at
// least two layers draw and each covers the whole tile. The result alpha
// byte is returned with them.
func (c *lctx) fusedPlan(tr image.Rectangle, bg [4]uint8) (fusedPlanT, bool) {
	sn := c.sn
	var ls []fusedLayer
	var kf []float64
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
			return fusedPlanT{}, false
		}
		pm := sn.doc.spill.pageIn(n.pix)
		if pm.Pix8 == nil || pm.Format.Channels() != 4 {
			return fusedPlanT{}, false
		}
		// The arithmetic of l8state.row for a source alpha byte of 255.
		var sa8 uint8 = 255
		sa := float32(sa8) * (1.0 / 255)
		sa = float32(sa * op) // rounded here so it is never fused into the sum below
		lab := float32(da8) * (1.0 / 255)
		ia := float32(lab * (1 - sa))
		ao := sa + ia
		if !(ao > 0) {
			return fusedPlanT{}, false
		}
		w := float64(sa) / float64(ao)
		if w < 1.0/16 {
			return fusedPlanT{}, false
		}
		ls = append(ls, fusedLayer{
			pix:    pm.Pix8,
			stride: pm.Stride,
			x0:     (tr.Min.X - n.x) * 4,
			y0:     tr.Min.Y - n.y,
			k:      int(float64(w*(1<<fusedShift)) + 0.5),
		})
		kf = append(kf, w)
		da8 = l8q(ao)
	}
	if len(ls) < 2 {
		return fusedPlanT{}, false
	}
	p := fusedPlanT{ls: ls, qao: da8}
	p.planSum(kf, bg)
	return p, true
}

// planSum decides whether the stack can be drawn as one weighted sum and
// sets the weights. Without rounding between layers the result is
// sum(s_i * w_i) + bg * prod(1-k_i), with w_i = k_i * prod(1-k_j), j > i. The
// float path rounds to a byte after every layer; each of those roundings is
// at most half a level and reaches the end scaled by the product of the later
// (1-k_j), so the sum differs from the exact value by at most half of
// sum_i prod(1-k_j) levels, and the final rounding adds half a level. The sum
// is used only when that total stays under two levels, so the result is
// within one level of the layer-by-layer path.
func (p *fusedPlanT) planSum(kf []float64, bg [4]uint8) {
	n := len(kf)
	suf := 1.0
	bound := 0.0
	var wi int64
	ws := make([]uint64, n)
	for i := n - 1; i >= 0; i-- {
		bound += float64(0.5 * suf)
		w := kf[i] * suf
		ws[i] = uint64(float64(w*(1<<fusedShift)) + 0.5)
		wi += int64(ws[i])
		suf *= 1 - kf[i]
	}
	if bound > 1.4 {
		return
	}
	pr := int64(1<<fusedShift) - wi
	if pr < 0 {
		pr = 0
	}
	for i := range p.ls {
		p.ls[i].w = ws[i]
	}
	for c := range p.c0 {
		p.c0[c] = (uint64(pr)*uint64(bg[c]) + fusedHalf) * fusedLanes
	}
	p.sum = true
}

// fusedTile draws the planned layers into buf (the tile's rows, stride bytes apart), which holds
// the background. A row with a translucent pixel is restored and handed to
// slow, which folds the layers one by one.
func (c *lctx) fusedTile(tr image.Rectangle, buf []uint8, stride int, bg [4]uint8, plan *fusedPlanT, slow func(y int)) {
	ls := plan.ls
	w := tr.Dx()
	st := c.fusedState(w/2 + 1)
	var sink uint8
	for y := 0; y < tr.Dy(); y++ {
		if w < fusedLongRow {
			sink += fusedTouch(ls, y+fusedAhead, w)
		}
		dst := buf[y*stride : y*stride+w*4 : y*stride+w*4]
		if !fusedRow(dst, st, bg, plan, y) {
			for i := 0; i < len(dst); i += 4 {
				dst[i], dst[i+1], dst[i+2], dst[i+3] = bg[0], bg[1], bg[2], bg[3]
			}
			slow(y)
		}
	}
	c.sink = sink
}

// fusedState returns the three colour state rows of a fused pass, each at
// least n words long, kept between calls.
func (c *lctx) fusedState(n int) *[3][]uint64 {
	if len(c.fst[0]) < n {
		for i := range c.fst {
			c.fst[i] = make([]uint64, n)
		}
	}
	return &c.fst
}

// fusedLongRow is the width from which rows are long enough for the
// hardware to stream them without help.
const fusedLongRow = 1024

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
func fusedRow(dst []uint8, st *[3][]uint64, bg [4]uint8, plan *fusedPlanT, y int) bool {
	ls, qao := plan.ls, plan.qao
	w := len(dst) / 4
	m := w / 2
	row := func(l *fusedLayer) []uint8 {
		o := (l.y0+y)*l.stride + l.x0
		return l.pix[o : o+w*4 : o+w*4]
	}
	s0, s1, s2 := st[0][:m], st[1][:m], st[2][:m]
	if plan.sum {
		return sumRow(dst, s0, s1, s2, plan, row)
	}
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

// fusedLoad reads eight bytes at i as a little-endian word.
func fusedLoad(b []uint8, i int) uint64 { return binary.LittleEndian.Uint64(b[i:]) }

// fusedStore writes v at i, little-endian.
func fusedStore(b []uint8, i int, v uint64) { binary.LittleEndian.PutUint64(b[i:], v) }

// sumRow draws row y as the plan's weighted sum: every colour channel of
// every pixel is sum(s_i * w_i) + c0, four layers a pass, the partial sums
// kept in the state words (two pixels each, 32 bits a channel: at most
// 255 * 2^20 plus the start term, below 2^29). The last pass shifts the sum
// down and writes the pixels. It reports whether every source pixel was
// opaque.
func sumRow(dst []uint8, s0, s1, s2 []uint64, plan *fusedPlanT, row func(*fusedLayer) []uint8) bool {
	ls, qao := plan.ls, plan.qao
	w := len(dst) / 4
	al := ^uint64(0)
	i := 0
	n := len(ls)
	for i < n {
		first, rest := i == 0, n-i
		switch {
		case rest <= 2:
			a := row(&ls[i])
			b, wb := a, uint64(0)
			if rest == 2 {
				b, wb = row(&ls[i+1]), ls[i+1].w
			}
			if first {
				al &= sum2Only(dst, a, b, ls[i].w, wb, &plan.c0, qao)
			} else {
				al &= sum2Last(dst, s0, s1, s2, a, b, ls[i].w, wb, qao)
			}
			i = n
		case rest <= 4:
			a, b, c := row(&ls[i]), row(&ls[i+1]), row(&ls[i+2])
			d, wc, wd := a, ls[i+2].w, uint64(0)
			if rest == 4 {
				d, wd = row(&ls[i+3]), ls[i+3].w
			}
			if first {
				al &= sum4Only(dst, a, b, c, d, ls[i].w, ls[i+1].w, wc, wd, &plan.c0, qao)
			} else {
				al &= sum4Last(dst, s0, s1, s2, a, b, c, d, ls[i].w, ls[i+1].w, wc, wd, qao)
			}
			i = n
		default:
			a, b, c, d := row(&ls[i]), row(&ls[i+1]), row(&ls[i+2]), row(&ls[i+3])
			if first {
				al &= sum4First(s0, s1, s2, a, b, c, d, ls[i].w, ls[i+1].w, ls[i+2].w, ls[i+3].w, &plan.c0)
			} else {
				al &= sum4Mid(s0, s1, s2, a, b, c, d, ls[i].w, ls[i+1].w, ls[i+2].w, ls[i+3].w)
			}
			i += 4
		}
	}
	ok := al&fusedAlpha == fusedAlpha
	if w&1 == 1 {
		x := w - 1
		d := [3]uint64{plan.c0[0] & 0xffffffff, plan.c0[1] & 0xffffffff, plan.c0[2] & 0xffffffff}
		for li := range ls {
			p := row(&ls[li])[4*x : 4*x+4]
			ok = ok && p[3] == 255
			for c := range d {
				d[c] += uint64(p[c]) * ls[li].w
			}
		}
		dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = uint8(d[0]>>fusedShift), uint8(d[1]>>fusedShift), uint8(d[2]>>fusedShift), qao
	}
	return ok
}

// The sum group functions below are one per shape (first pass, middle, last,
// only) so each loop carries just the registers it needs.

func sum4First(s0, s1, s2 []uint64, a, b, c, d []uint8, wa, wb, wc, wd uint64, c0 *[3]uint64) uint64 {
	m := len(s0)
	s1, s2 = s1[:m], s2[:m]
	a, b, c, d = a[:8*m], b[:8*m], c[:8*m], d[:8*m]
	c00, c01, c02 := c0[0], c0[1], c0[2]
	al := ^uint64(0)
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		pb := fusedLoad(b, 8*x)
		pc := fusedLoad(c, 8*x)
		pd := fusedLoad(d, 8*x)
		al &= pa & pb & pc & pd
		d0, d1, d2 := c00, c01, c02
		d0 += pa&fusedMask*wa + pb&fusedMask*wb + pc&fusedMask*wc + pd&fusedMask*wd
		d1 += pa>>8&fusedMask*wa + pb>>8&fusedMask*wb + pc>>8&fusedMask*wc + pd>>8&fusedMask*wd
		d2 += pa>>16&fusedMask*wa + pb>>16&fusedMask*wb + pc>>16&fusedMask*wc + pd>>16&fusedMask*wd
		s0[x], s1[x], s2[x] = d0, d1, d2
	}
	return al
}

func sum4Mid(s0, s1, s2 []uint64, a, b, c, d []uint8, wa, wb, wc, wd uint64) uint64 {
	m := len(s0)
	s1, s2 = s1[:m], s2[:m]
	a, b, c, d = a[:8*m], b[:8*m], c[:8*m], d[:8*m]
	al := ^uint64(0)
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		pb := fusedLoad(b, 8*x)
		pc := fusedLoad(c, 8*x)
		pd := fusedLoad(d, 8*x)
		al &= pa & pb & pc & pd
		d0, d1, d2 := s0[x], s1[x], s2[x]
		d0 += pa&fusedMask*wa + pb&fusedMask*wb + pc&fusedMask*wc + pd&fusedMask*wd
		d1 += pa>>8&fusedMask*wa + pb>>8&fusedMask*wb + pc>>8&fusedMask*wc + pd>>8&fusedMask*wd
		d2 += pa>>16&fusedMask*wa + pb>>16&fusedMask*wb + pc>>16&fusedMask*wc + pd>>16&fusedMask*wd
		s0[x], s1[x], s2[x] = d0, d1, d2
	}
	return al
}

func sum4Last(dst []uint8, s0, s1, s2 []uint64, a, b, c, d []uint8, wa, wb, wc, wd uint64, qao uint8) uint64 {
	m := len(s0)
	s1, s2 = s1[:m], s2[:m]
	a, b, c, d = a[:8*m], b[:8*m], c[:8*m], d[:8*m]
	q := uint64(qao)<<24 | uint64(qao)<<56
	al := ^uint64(0)
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		pb := fusedLoad(b, 8*x)
		pc := fusedLoad(c, 8*x)
		pd := fusedLoad(d, 8*x)
		al &= pa & pb & pc & pd
		d0, d1, d2 := s0[x], s1[x], s2[x]
		d0 += pa&fusedMask*wa + pb&fusedMask*wb + pc&fusedMask*wc + pd&fusedMask*wd
		d1 += pa>>8&fusedMask*wa + pb>>8&fusedMask*wb + pc>>8&fusedMask*wc + pd>>8&fusedMask*wd
		d2 += pa>>16&fusedMask*wa + pb>>16&fusedMask*wb + pc>>16&fusedMask*wc + pd>>16&fusedMask*wd
		fusedStore(dst, 8*x, d0>>fusedShift&fusedMask|d1>>fusedShift&fusedMask<<8|d2>>fusedShift&fusedMask<<16|q)
	}
	return al
}

func sum4Only(dst []uint8, a, b, c, d []uint8, wa, wb, wc, wd uint64, c0 *[3]uint64, qao uint8) uint64 {
	m := len(dst) / 8
	a, b, c, d = a[:8*m], b[:8*m], c[:8*m], d[:8*m]
	dst = dst[:8*m]
	c00, c01, c02 := c0[0], c0[1], c0[2]
	q := uint64(qao)<<24 | uint64(qao)<<56
	al := ^uint64(0)
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		pb := fusedLoad(b, 8*x)
		pc := fusedLoad(c, 8*x)
		pd := fusedLoad(d, 8*x)
		al &= pa & pb & pc & pd
		d0, d1, d2 := c00, c01, c02
		d0 += pa&fusedMask*wa + pb&fusedMask*wb + pc&fusedMask*wc + pd&fusedMask*wd
		d1 += pa>>8&fusedMask*wa + pb>>8&fusedMask*wb + pc>>8&fusedMask*wc + pd>>8&fusedMask*wd
		d2 += pa>>16&fusedMask*wa + pb>>16&fusedMask*wb + pc>>16&fusedMask*wc + pd>>16&fusedMask*wd
		fusedStore(dst, 8*x, d0>>fusedShift&fusedMask|d1>>fusedShift&fusedMask<<8|d2>>fusedShift&fusedMask<<16|q)
	}
	return al
}

func sum2Last(dst []uint8, s0, s1, s2 []uint64, a, b []uint8, wa, wb uint64, qao uint8) uint64 {
	m := len(s0)
	s1, s2 = s1[:m], s2[:m]
	a, b = a[:8*m], b[:8*m]
	q := uint64(qao)<<24 | uint64(qao)<<56
	al := ^uint64(0)
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		pb := fusedLoad(b, 8*x)
		al &= pa & pb
		d0, d1, d2 := s0[x], s1[x], s2[x]
		d0 += pa&fusedMask*wa + pb&fusedMask*wb
		d1 += pa>>8&fusedMask*wa + pb>>8&fusedMask*wb
		d2 += pa>>16&fusedMask*wa + pb>>16&fusedMask*wb
		fusedStore(dst, 8*x, d0>>fusedShift&fusedMask|d1>>fusedShift&fusedMask<<8|d2>>fusedShift&fusedMask<<16|q)
	}
	return al
}

func sum2Only(dst []uint8, a, b []uint8, wa, wb uint64, c0 *[3]uint64, qao uint8) uint64 {
	m := len(dst) / 8
	a, b = a[:8*m], b[:8*m]
	dst = dst[:8*m]
	c00, c01, c02 := c0[0], c0[1], c0[2]
	q := uint64(qao)<<24 | uint64(qao)<<56
	al := ^uint64(0)
	for x := 0; x < m; x++ {
		pa := fusedLoad(a, 8*x)
		pb := fusedLoad(b, 8*x)
		al &= pa & pb
		d0, d1, d2 := c00, c01, c02
		d0 += pa&fusedMask*wa + pb&fusedMask*wb
		d1 += pa>>8&fusedMask*wa + pb>>8&fusedMask*wb
		d2 += pa>>16&fusedMask*wa + pb>>16&fusedMask*wb
		fusedStore(dst, 8*x, d0>>fusedShift&fusedMask|d1>>fusedShift&fusedMask<<8|d2>>fusedShift&fusedMask<<16|q)
	}
	return al
}
