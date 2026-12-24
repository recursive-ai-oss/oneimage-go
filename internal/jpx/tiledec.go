package jpx

import (
	"math"
	"runtime"
	"sync"
)

// plane is one component's decoded samples at the chosen reduction, covering
// [x0, x1) x [y0, y1) of the component grid at that resolution.
type plane struct {
	x0, y0, x1, y1     int // extent held in data
	fx0, fy0, fx1, fy1 int // full component extent at this reduction
	data               []int32
}

type tileDecoder struct {
	cs           *codestream
	ti           *tileInfo
	idx          int
	tx0, ty0     int
	tx1, ty1     int
	comps        []*tileComp
	prog, layers int
	mct          int
	sop, eph     bool
	poc          []pocEntry
	reduce       int
	damaged      bool
	strict       bool
	// packetSpan, when set, is told where each packet's header lies (EPH
	// included) in the tile's data when the headers are not packed; tests
	// use it to move headers into PPT and PPM segments.
	packetSpan func(hdrStart, hdrEnd int)
}

func (cs *codestream) resolveCod(ti *tileInfo, c int) codParams {
	if v, ok := ti.set.coc[c]; ok {
		return v
	}
	if ti.set.hasCOD {
		return ti.set.cod
	}
	if v, ok := cs.main.coc[c]; ok {
		return v
	}
	return cs.main.cod
}

func (cs *codestream) resolveQuant(ti *tileInfo, c int) quantParams {
	if v, ok := ti.set.qcc[c]; ok {
		return v
	}
	if ti.set.hasQCD {
		return ti.set.qcd
	}
	if v, ok := cs.main.qcc[c]; ok {
		return v
	}
	return cs.main.qcd
}

func (cs *codestream) resolveROI(ti *tileInfo, c int) int {
	if v, ok := ti.set.roi[c]; ok {
		return v
	}
	return cs.main.roi[c]
}

func (cs *codestream) newTileDecoder(idx int, ti *tileInfo, reduce int, strict bool) (*tileDecoder, error) {
	return cs.newTileDecoderIf(idx, ti, reduce, strict, nil)
}

// newTileDecoderIf lays out a tile unless skip, asked once the tile's extent
// is known, says it is not needed; it then returns nil.
func (cs *codestream) newTileDecoderIf(idx int, ti *tileInfo, reduce int, strict bool, skip func(*tileDecoder) bool) (*tileDecoder, error) {
	if !cs.budgeted {
		cs.initBudgets()
	}
	s := &cs.siz
	p, q := idx%s.ntx, idx/s.ntx
	td := &tileDecoder{cs: cs, ti: ti, idx: idx, reduce: reduce, strict: strict}
	td.tx0 = max(s.tx0+p*s.tw, s.x0)
	td.ty0 = max(s.ty0+q*s.th, s.y0)
	td.tx1 = min(s.tx0+(p+1)*s.tw, s.x1)
	td.ty1 = min(s.ty0+(q+1)*s.th, s.y1)
	g := cs.main
	if ti.set.hasCOD {
		g = ti.set
	}
	td.prog, td.layers, td.mct, td.sop, td.eph = g.prog, g.layers, g.mct, g.sop, g.eph
	td.poc = cs.main.poc
	if len(ti.set.poc) > 0 {
		td.poc = ti.set.poc
	}
	if skip != nil && skip(td) {
		return nil, nil
	}
	counter := 0
	for ci, comp := range s.comps {
		tc := &tileComp{
			x0: ceilDiv(td.tx0, comp.dx), y0: ceilDiv(td.ty0, comp.dy),
			x1: ceilDiv(td.tx1, comp.dx), y1: ceilDiv(td.ty1, comp.dy),
			cod: cs.resolveCod(ti, ci), q: cs.resolveQuant(ti, ci), roi: cs.resolveROI(ti, ci), depth: comp.depth,
		}
		if tc.cod.levels < reduce {
			return nil, unsupportedErr("tile has fewer decomposition levels than the reduction")
		}
		if err := cs.buildTileComp(tc, ci, &counter); err != nil {
			return nil, err
		}
		td.comps = append(td.comps, tc)
	}
	cs.structLeft -= int64(counter)
	// A resolution without a precinct holds nothing but still takes setting
	// up, and a few bytes can declare thousands of them in every tile.
	empty := int64(0)
	for _, tc := range td.comps {
		for _, res := range tc.res {
			if res.pw*res.ph == 0 {
				empty++
			}
		}
	}
	if empty > cs.structLeft {
		return nil, limitErr("too many empty resolutions in the tiles")
	}
	cs.structLeft -= empty
	return td, nil
}

// readPackets walks the progression and gathers every code-block's data.
func (td *tileDecoder) readPackets() error {
	ti := td.ti
	var data, hdrs []byte
	for _, p := range ti.parts {
		data = append(data, p.data...)
		hdrs = append(hdrs, p.ppt...)
	}
	packed := len(hdrs) > 0
	pos := 0
	hpos := 0
	var parts []bodyPart
	err := td.packets(func(c, r, p, l int) (bool, error) {
		if td.sop && pos+6 <= len(data) && data[pos] == 0xFF && data[pos+1] == 0x91 {
			pos += 6
		}
		var hr *hdrBits
		hdrStart := pos
		if packed {
			hr = &hdrBits{b: hdrs[hpos:]}
		} else {
			hr = &hdrBits{b: data[pos:]}
		}
		res := td.comps[c].res[r]
		var ok bool
		var iter int64
		parts, ok = readPacketHeader(hr, res, p, l, td.comps[c].cod.style, parts, &iter)
		hr.align()
		if td.cs.walkLeft -= iter; td.cs.walkLeft < 0 {
			return false, limitErr("packet headers ask for too much work")
		}
		if !ok {
			td.damaged = true
			return false, nil
		}
		if packed {
			hpos += hr.pos
			if hpos+2 <= len(hdrs) && hdrs[hpos] == 0xFF && hdrs[hpos+1] == 0x92 {
				hpos += 2
			}
		} else {
			pos += hr.pos
			if pos+2 <= len(data) && data[pos] == 0xFF && data[pos+1] == 0x92 {
				pos += 2
			}
			if td.packetSpan != nil {
				td.packetSpan(hdrStart, pos)
			}
		}
		for _, bp := range parts {
			n := bp.size
			if pos+n > len(data) {
				n = len(data) - pos
				td.damaged = true
			}
			sg := &bp.blk.segs[bp.seg]
			sg.data = append(sg.data, data[pos:pos+n]...)
			pos += n
			if td.damaged {
				return false, nil
			}
		}
		return true, nil
	})
	return err
}

type blockJob struct {
	tc     *tileComp
	b      *band
	cb     *codeBlock
	buf32  []int32
	bufF   []float32
	stride int
}

// decode decodes the tile into the component planes.
func (td *tileDecoder) decode(planes []*plane) error {
	if err := td.readPackets(); err != nil {
		return err
	}
	if td.damaged && td.strict {
		return formatErr("tile data is damaged or cut short")
	}
	cs := td.cs
	// Buffers at the target resolution.
	bufs32 := make([][]int32, len(td.comps))
	bufsF := make([][]float32, len(td.comps))
	strides := make([]int, len(td.comps))
	var work int64
	for ci, tc := range td.comps {
		rt := tc.cod.levels - td.reduce
		top := tc.res[rt]
		w, h := top.x1-top.x0, top.y1-top.y0
		strides[ci] = w
		work += int64(w) * int64(h) * 4
		if work > cs.lim.MaxWorkingBytes {
			return limitErr("tile needs too much working memory")
		}
		if tc.cod.reversible {
			bufs32[ci] = make([]int32, w*h)
		} else {
			bufsF[ci] = make([]float32, w*h)
		}
		// Band positions inside the buffer.
		for r := 0; r <= rt; r++ {
			res := tc.res[r]
			for _, b := range res.bands {
				if r > 0 {
					lw, lh := tc.res[r-1].x1-tc.res[r-1].x0, tc.res[r-1].y1-tc.res[r-1].y0
					if b.orient&1 != 0 {
						b.offx = lw
					}
					if b.orient&2 != 0 {
						b.offy = lh
					}
				}
			}
		}
	}
	// Collect the blocks to decode.
	var jobs []blockJob
	for ci, tc := range td.comps {
		rt := tc.cod.levels - td.reduce
		for r := 0; r <= rt; r++ {
			res := tc.res[r]
			for p := range res.prec {
				for bi := range res.prec[p].bands {
					pb := &res.prec[p].bands[bi]
					for k := range pb.blocks {
						cb := &pb.blocks[k]
						if cb.passes == 0 {
							continue
						}
						jobs = append(jobs, blockJob{tc: tc, b: res.bands[bi], cb: cb,
							buf32: bufs32[ci], bufF: bufsF[ci], stride: strides[ci]})
					}
				}
			}
		}
	}
	// A component without a coded block is all zero in the wavelet domain, and
	// so after the inverse transforms: they are skipped.
	active := make([]bool, len(td.comps))
	anyActive := false
	for i := range jobs {
		for ci, tc := range td.comps {
			if jobs[i].tc == tc {
				active[ci] = true
				anyActive = true
			}
		}
	}
	ok := td.runBlocks(jobs)
	if err := td.cs.cancelled(); err != nil {
		return err
	}
	if !ok {
		return limitErr("coding passes ask for too much work")
	}
	// Inverse wavelet transform.
	var sc dwtScratch
	for ci, tc := range td.comps {
		if !active[ci] {
			continue
		}
		if err := td.cs.cancelled(); err != nil {
			return err
		}
		rt := tc.cod.levels - td.reduce
		var levels []resLevel
		for r := 1; r <= rt; r++ {
			res, lo := tc.res[r], tc.res[r-1]
			levels = append(levels, resLevel{w: res.x1 - res.x0, h: res.y1 - res.y0,
				lw: lo.x1 - lo.x0, lh: lo.y1 - lo.y0, px: res.x0 & 1, py: res.y0 & 1})
		}
		if tc.cod.reversible {
			idwt53(bufs32[ci], strides[ci], levels, &sc)
		} else {
			idwt97(bufsF[ci], strides[ci], levels, &sc)
		}
	}
	// Component transform.
	if td.mct != 0 && len(td.comps) >= 3 && anyActive {
		if err := td.inverseMCT(bufs32, bufsF, strides); err != nil {
			return err
		}
	}
	// Level shift, clamp, copy out.
	for ci, tc := range td.comps {
		rt := tc.cod.levels - td.reduce
		top := tc.res[rt]
		w, h := top.x1-top.x0, top.y1-top.y0
		pl := planes[ci]
		comp := cs.siz.comps[ci]
		lo, hi := int32(0), int32(1)<<uint(comp.depth)-1
		shift := int32(0)
		if comp.signed {
			lo, hi = -(1 << uint(comp.depth-1)), 1<<uint(comp.depth-1)-1
		} else {
			shift = 1 << uint(comp.depth-1)
		}
		for y := 0; y < h; y++ {
			py := top.y0 + y
			if py < pl.y0 || py >= pl.y1 {
				continue
			}
			for x := 0; x < w; x++ {
				px := top.x0 + x
				if px < pl.x0 || px >= pl.x1 {
					continue
				}
				var v int32
				if bufs32[ci] != nil {
					v = bufs32[ci][y*strides[ci]+x]
				} else {
					v = int32(math.Floor(float64(bufsF[ci][y*strides[ci]+x]) + 0.5))
				}
				v += shift
				if v < lo {
					v = lo
				} else if v > hi {
					v = hi
				}
				pl.data[(py-pl.y0)*(pl.x1-pl.x0)+px-pl.x0] = v
			}
		}
	}
	return nil
}

func (td *tileDecoder) inverseMCT(b32 [][]int32, bf [][]float32, strides []int) error {
	t0, t1, t2 := td.comps[0], td.comps[1], td.comps[2]
	rt := func(tc *tileComp) *resolution { return tc.res[tc.cod.levels-td.reduce] }
	a, b, c := rt(t0), rt(t1), rt(t2)
	n := (a.x1 - a.x0) * (a.y1 - a.y0)
	if (b.x1-b.x0)*(b.y1-b.y0) != n || (c.x1-c.x0)*(c.y1-c.y0) != n || a.x1-a.x0 != b.x1-b.x0 || a.x1-a.x0 != c.x1-c.x0 {
		return formatErr("component transform needs three components of equal size")
	}
	switch {
	case b32[0] != nil && b32[1] != nil && b32[2] != nil:
		// Reversible component transform (G.2).
		for i := 0; i < n; i++ {
			y0, y1, y2 := b32[0][i], b32[1][i], b32[2][i]
			g := y0 - (y2+y1)>>2
			b32[0][i], b32[1][i], b32[2][i] = y2+g, g, y1+g
		}
	case bf[0] != nil && bf[1] != nil && bf[2] != nil:
		// Irreversible component transform (G.3).
		for i := 0; i < n; i++ {
			y0, y1, y2 := bf[0][i], bf[1][i], bf[2][i]
			bf[0][i] = float32(y0 + float32(1.402*y2))
			bf[1][i] = float32(y0 - float32(0.34413*y1) - float32(0.71414*y2))
			bf[2][i] = float32(y0 + float32(1.772*y1))
		}
	default:
		return formatErr("component transform over components with different wavelet filters")
	}
	return nil
}

// runBlocks decodes the code-blocks, spreading them over a few goroutines;
// blocks write disjoint parts of the buffers, so the result never depends on
// scheduling. It reports false when the blocks used more than the decode's
// work allowance. The allowance is charged as each block finishes and blocks
// not yet started are skipped once it is gone, so the answer is the same
// whatever the interleaving.
func (td *tileDecoder) runBlocks(jobs []blockJob) bool {
	workers := min(runtime.GOMAXPROCS(0), 4)
	if len(jobs) < 8 {
		workers = 1
	}
	left := &td.cs.workLeft
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			var t t1
			for i := w; i < len(jobs); i += workers {
				if left.Load() < 0 || td.cs.cancelled() != nil {
					return
				}
				decodeJob(&t, &jobs[i])
				left.Add(-t.work)
			}
		}(w)
	}
	wg.Wait()
	return left.Load() >= 0
}

func decodeJob(t *t1, j *blockJob) {
	cb, b, tc := j.cb, j.b, j.tc
	w, h := cb.x1-cb.x0, cb.y1-cb.y0
	class := 0
	switch b.orient {
	case 1:
		class = 1
	case 3:
		class = 2
	}
	t.setup(w, h, class, tc.cod.style)
	bp0 := b.mb - 1 - cb.zbp
	if bp0 < 0 {
		return
	}
	t.decodeBlock(cb.segs, bp0, tc.cod.style)
	ox, oy := b.offx+cb.x0-b.x0, b.offy+cb.y0-b.y0
	roi := tc.roi
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			u := t.data[y*w+x]
			if u == 0 {
				continue
			}
			neg := t.flags[(y+1)*t.stride+x+1]&fOwnNeg != 0
			if roi > 0 && u >= 2<<uint(roi) {
				u >>= uint(roi)
			}
			di := (oy+y)*j.stride + ox + x
			if j.buf32 != nil {
				v := u >> 1
				if neg {
					v = -v
				}
				j.buf32[di] = v
			} else {
				v := float32(u) * float32(0.5*float64(b.delta))
				if neg {
					v = -v
				}
				j.bufF[di] = v
			}
		}
	}
}
