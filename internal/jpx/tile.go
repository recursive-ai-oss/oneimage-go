package jpx

import "math"

// Tile geometry (T.800 Annex B): components, resolutions, sub-bands,
// precincts and code-blocks of one tile.

// blockCap is the most code-blocks and precincts one tile may have: the
// configured bound, and never more than a short stream could plausibly fill.
func (cs *codestream) blockCap() int {
	return int(min(int64(cs.lim.MaxBlocksPerTile), 1<<16+256*int64(cs.inputLen), max(cs.structLeft, 0)))
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }

type tileComp struct {
	x0, y0, x1, y1 int
	cod            codParams
	q              quantParams
	roi            int
	depth          int
	res            []*resolution
}

type resolution struct {
	x0, y0, x1, y1 int
	ppx, ppy       int
	pw, ph         int
	bands          []*band
	prec           []precinct
	sent           []uint16 // layers already read, per precinct
	low            int      // every precinct has read at least this many layers
	full           int      // precincts that have read every layer
}

type band struct {
	orient         int // 0 LL, 1 HL, 2 LH, 3 HH
	x0, y0, x1, y1 int
	mb             int // magnitude bit-planes
	delta          float32
	offx, offy     int // position of the band in the tile-component buffer
}

type precinct struct {
	bands []precBand
}

type precBand struct {
	ncx, ncy int
	blocks   []codeBlock
	incl, zb *tagTree
}

type codeBlock struct {
	x0, y0, x1, y1 int
	included       bool
	zbp            int
	lblock         int
	passes         int
	segs           []segment
}

// tagTree is the quad-tree of B.10.2.
type tagTree struct {
	nodes []tagNode
	leafW int
}

type tagNode struct {
	low, val int32
	parent   int32
}

func newTagTree(w, h int) *tagTree {
	if w <= 0 || h <= 0 {
		return nil
	}
	type lv struct{ w, h, off int }
	var levels []lv
	total := 0
	for cw, ch := w, h; ; cw, ch = (cw+1)/2, (ch+1)/2 {
		levels = append(levels, lv{cw, ch, total})
		total += cw * ch
		if cw == 1 && ch == 1 {
			break
		}
	}
	t := &tagTree{nodes: make([]tagNode, total), leafW: w}
	for i := range t.nodes {
		t.nodes[i].val = math.MaxInt32
		t.nodes[i].parent = -1
	}
	for li := 0; li+1 < len(levels); li++ {
		l, up := levels[li], levels[li+1]
		for y := 0; y < l.h; y++ {
			for x := 0; x < l.w; x++ {
				t.nodes[l.off+y*l.w+x].parent = int32(up.off + (y/2)*up.w + x/2)
			}
		}
	}
	return t
}

// decode reports whether the value at leaf (x, y) is below thr, reading the
// bits needed to find out.
func (t *tagTree) decode(r *hdrBits, x, y int, thr int32) bool {
	var stack [34]int32
	n := 0
	for i := int32(y*t.leafW + x); i >= 0; i = t.nodes[i].parent {
		stack[n] = i
		n++
	}
	var low int32
	for k := n - 1; k >= 0; k-- {
		nd := &t.nodes[stack[k]]
		if nd.low < low {
			nd.low = low
		} else {
			low = nd.low
		}
		for low < thr && low < nd.val {
			if r.bit() == 1 {
				nd.val = low
			} else {
				low++
			}
		}
		nd.low = low
	}
	return t.nodes[stack[0]].val < thr
}

// hdrBits reads packet header bits with the bit stuffing of B.10.1: a byte
// after 0xFF carries seven bits.
type hdrBits struct {
	b    []byte
	pos  int
	cur  byte
	n    int
	prev byte
	over bool
}

func (r *hdrBits) bit() int {
	if r.n == 0 {
		if r.pos >= len(r.b) {
			r.over = true
			return 0
		}
		r.cur = r.b[r.pos]
		r.pos++
		if r.prev == 0xFF {
			r.n = 7
		} else {
			r.n = 8
		}
		r.prev = r.cur
	}
	r.n--
	return int(r.cur>>uint(r.n)) & 1
}

func (r *hdrBits) bits(n int) int {
	v := 0
	for ; n > 0; n-- {
		v = v<<1 | r.bit()
	}
	return v
}

// align ends the header: the rest of the byte is dropped, and a stuffed byte
// after a final 0xFF is consumed.
func (r *hdrBits) align() {
	r.n = 0
	if r.prev == 0xFF && r.pos < len(r.b) {
		r.pos++
	}
	r.prev = 0
}

func log2gain(orient int) int {
	switch orient {
	case 1, 2:
		return 1
	case 3:
		return 2
	}
	return 0
}

// buildTileComp lays out the resolutions, bands, precincts and code-blocks.
func (cs *codestream) buildTileComp(tc *tileComp, ci int, counter *int) error {
	cod := tc.cod
	nl := cod.levels
	comp := cs.siz.comps[ci]
	tc.res = make([]*resolution, nl+1)
	for r := 0; r <= nl; r++ {
		sc := uint(nl - r)
		res := &resolution{
			x0: ceilDiv(tc.x0, 1<<sc), y0: ceilDiv(tc.y0, 1<<sc),
			x1: ceilDiv(tc.x1, 1<<sc), y1: ceilDiv(tc.y1, 1<<sc),
			ppx: int(cod.ppx[r]), ppy: int(cod.ppy[r]),
		}
		tc.res[r] = res
		// Bands.
		orients := []int{0}
		if r > 0 {
			orients = []int{1, 2, 3}
		}
		for _, o := range orients {
			b := &band{orient: o}
			if r == 0 {
				b.x0, b.y0, b.x1, b.y1 = res.x0, res.y0, res.x1, res.y1
			} else {
				nb := uint(nl - r + 1)
				xob, yob := o&1, o>>1
				b.x0 = ceilDiv(tc.x0-(1<<(nb-1))*xob, 1<<nb)
				b.x1 = ceilDiv(tc.x1-(1<<(nb-1))*xob, 1<<nb)
				b.y0 = ceilDiv(tc.y0-(1<<(nb-1))*yob, 1<<nb)
				b.y1 = ceilDiv(tc.y1-(1<<(nb-1))*yob, 1<<nb)
			}
			// Quantization (E.1): exponent, mantissa and step size.
			idx := 0
			if r > 0 {
				idx = 3*(r-1) + o
			}
			var eps, mant int
			q := tc.q
			if q.style == 1 {
				nbl := nl
				if r > 0 {
					nbl = nl - r + 1
				}
				eps, mant = q.exps[0]-nl+nbl, q.mants[0]
			} else {
				if idx >= len(q.exps) {
					return formatErr("quantization has fewer sub-bands than the decomposition")
				}
				eps, mant = q.exps[idx], q.mants[idx]
			}
			if eps < 0 {
				return formatErr("negative quantization exponent")
			}
			b.mb = q.guard + eps - 1 + tc.roi
			if b.mb > cs.lim.MaxBitPlanes+tc.roi {
				return limitErr("too many magnitude bit-planes")
			}
			if !cod.reversible && q.style != 0 {
				rb := comp.depth + log2gain(o)
				b.delta = float32(math.Ldexp(1+float64(mant)/2048, rb-eps))
			} else {
				b.delta = 1
			}
			res.bands = append(res.bands, b)
		}
		// Precincts.
		if res.x1 > res.x0 && res.y1 > res.y0 {
			res.pw = ceilDiv(res.x1, 1<<uint(res.ppx)) - res.x0>>uint(res.ppx)
			res.ph = ceilDiv(res.y1, 1<<uint(res.ppy)) - res.y0>>uint(res.ppy)
		}
		np := int64(res.pw) * int64(res.ph)
		if np+int64(*counter) > int64(cs.blockCap()) {
			return limitErr("too many precincts in a tile")
		}
		*counter += int(np)
		res.prec = make([]precinct, np)
		for p := range res.prec {
			px, py := p%res.pw, p/res.pw
			prc := &res.prec[p]
			prc.bands = make([]precBand, len(res.bands))
			for bi, b := range res.bands {
				shift := uint(0)
				if r > 0 {
					shift = 1
				}
				sx, sy := uint(res.ppx)-shift, uint(res.ppy)-shift
				rx0 := (res.x0>>uint(res.ppx) + px) << sx
				ry0 := (res.y0>>uint(res.ppy) + py) << sy
				rx1, ry1 := rx0+1<<sx, ry0+1<<sy
				x0, y0 := max(b.x0, rx0), max(b.y0, ry0)
				x1, y1 := min(b.x1, rx1), min(b.y1, ry1)
				if x1 <= x0 || y1 <= y0 {
					continue
				}
				xcb, ycb := min(cod.xcb, int(sx)), min(cod.ycb, int(sy))
				cx0, cx1 := x0>>uint(xcb), ceilDiv(x1, 1<<uint(xcb))
				cy0, cy1 := y0>>uint(ycb), ceilDiv(y1, 1<<uint(ycb))
				pb := &prc.bands[bi]
				pb.ncx, pb.ncy = cx1-cx0, cy1-cy0
				n := pb.ncx * pb.ncy
				if n+*counter > cs.blockCap() {
					return limitErr("too many code-blocks in a tile")
				}
				*counter += n
				pb.blocks = make([]codeBlock, 0, n)
				for cy := cy0; cy < cy1; cy++ {
					for cx := cx0; cx < cx1; cx++ {
						pb.blocks = append(pb.blocks, codeBlock{
							x0: max(x0, cx<<uint(xcb)), y0: max(y0, cy<<uint(ycb)),
							x1: min(x1, (cx+1)<<uint(xcb)), y1: min(y1, (cy+1)<<uint(ycb)),
							lblock: 3,
						})
					}
				}
				pb.incl = newTagTree(pb.ncx, pb.ncy)
				pb.zb = newTagTree(pb.ncx, pb.ncy)
			}
		}
	}
	return nil
}

// segCap is how many passes a codeword segment starting at pass fp may hold.
func segCap(style, fp int) int {
	if style&styleTermAll != 0 {
		return 1
	}
	if style&styleBypass != 0 {
		if fp < 10 {
			return 10 - fp
		}
		if (fp+2)%3 == 0 {
			return 2
		}
		return 1
	}
	return 1 << 30
}

func floorLog2(n int) int {
	l := 0
	for n > 1 {
		n >>= 1
		l++
	}
	return l
}

// readPacketHeader parses one packet header (B.10) of a resolution's
// precinct and returns the body lengths to read, in order.
type bodyPart struct {
	blk  *codeBlock
	seg  int
	size int
}

// iter is advanced by the code-blocks visited, which the header need not pay
// for in bits when the tag trees already say nothing is new.
func readPacketHeader(r *hdrBits, res *resolution, p int, layer int, style int, parts []bodyPart, iter *int64) ([]bodyPart, bool) {
	parts = parts[:0]
	if r.bit() == 0 {
		return parts, !r.over
	}
	prc := &res.prec[p]
	for bi := range prc.bands {
		pb := &prc.bands[bi]
		*iter += int64(len(pb.blocks)) + 1
		for k := range pb.blocks {
			cb := &pb.blocks[k]
			x, y := k%pb.ncx, k/pb.ncx
			var inc bool
			if cb.included {
				inc = r.bit() == 1
			} else {
				inc = pb.incl.decode(r, x, y, int32(layer+1))
			}
			if !inc {
				continue
			}
			if !cb.included {
				cb.included = true
				i := int32(1)
				for !pb.zb.decode(r, x, y, i) {
					i++
					if r.over || i > 64 {
						return parts, false
					}
				}
				cb.zbp = int(i - 1)
			}
			// Number of coding passes (Table B.4).
			np := 1
			if r.bit() == 1 {
				np = 2
				if r.bit() == 1 {
					v := r.bits(2)
					np = 3 + v
					if v == 3 {
						v = r.bits(5)
						np = 6 + v
						if v == 31 {
							np = 37 + r.bits(7)
						}
					}
				}
			}
			for r.bit() == 1 {
				cb.lblock++
				if r.over || cb.lblock > 40 {
					return parts, false
				}
			}
			// Distribute the passes over codeword segments.
			for np > 0 {
				si := len(cb.segs) - 1
				first := cb.passes
				if si >= 0 {
					first = cb.passes - cb.segs[si].passes
					if cb.segs[si].passes >= segCap(style, first) {
						si = -1
						first = cb.passes
					}
				}
				if si < 0 {
					cb.segs = append(cb.segs, segment{})
					si = len(cb.segs) - 1
				}
				sg := &cb.segs[si]
				take := min(np, segCap(style, first)-sg.passes)
				bits := cb.lblock + floorLog2(take)
				if bits > 32 {
					return parts, false
				}
				ln := r.bits(bits)
				sg.passes += take
				cb.passes += take
				np -= take
				parts = append(parts, bodyPart{blk: cb, seg: si, size: ln})
				if r.over {
					return parts, false
				}
			}
		}
	}
	return parts, !r.over
}
