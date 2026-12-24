package oneimage

import (
	"fmt"
	"image"
	"math/bits"
	"sync"
)

// setup fixes the geometry once the frame header is known: block grids, the
// size each component's inverse DCT produces for the requested scale, the
// region of output the caller wants, and the component planes.
func (d *jpegDec) setup() error {
	n := len(d.comps)
	switch n {
	case 2:
		return jpegUnsupported("two-component JPEG")
	case 4:
		if d.prec > 8 {
			return jpegUnsupported("12-bit four-component JPEG")
		}
	}
	scale := 1
	if d.req != nil && d.req.ScaleDenominator > 1 {
		scale = d.req.ScaleDenominator
		switch scale {
		case 2, 4, 8:
		default:
			return fmt.Errorf("%w: scale denominator %d is not 1, 2, 4 or 8", ErrOperation, scale)
		}
	}
	m := 8 / scale
	d.scale = scale
	d.outW = (d.width + scale - 1) / scale
	d.outH = (d.height + scale - 1) / scale
	d.region = image.Rect(0, 0, d.outW, d.outH)
	if d.req != nil && !d.req.Region.Empty() {
		r := d.req.Region.Canon()
		if r.Min.X < 0 || r.Min.Y < 0 || r.Max.X > d.width || r.Max.Y > d.height {
			return fmt.Errorf("%w: region %v lies outside the %dx%d image", ErrOperation, r, d.width, d.height)
		}
		d.region = image.Rect(r.Min.X/scale, r.Min.Y/scale, (r.Max.X+scale-1)/scale, (r.Max.Y+scale-1)/scale)
	}
	d.mcusX = (d.width + 8*d.hmax - 1) / (8 * d.hmax)
	d.mcusY = (d.height + 8*d.vmax - 1) / (8 * d.vmax)
	var work int64
	for i := range d.comps {
		c := &d.comps[i]
		cw := (d.width*c.h + d.hmax - 1) / d.hmax
		chh := (d.height*c.v + d.vmax - 1) / d.vmax
		c.bw, c.bh = (cw+7)/8, (chh+7)/8
		c.pbw, c.pbh = d.mcusX*c.h, d.mcusY*c.v
		s := m
		for s < 8 && c.h*s*2 <= d.hmax*m && c.v*s*2 <= d.vmax*m {
			s *= 2
		}
		c.ssize = s
		if (d.hmax*m)%(c.h*s) != 0 || (d.vmax*m)%(c.v*s) != 0 {
			return jpegUnsupported("fractional chroma subsampling ratio")
		}
		c.hf = d.hmax * m / (c.h * s)
		c.vf = d.vmax * m / (c.v * s)
		c.cw = (d.width*c.h*s + d.hmax*8 - 1) / (d.hmax * 8)
		c.ch = (d.height*c.v*s + d.vmax*8 - 1) / (d.vmax * 8)
		c.pstride = c.pbw * s
		samples := int64(c.pbw*s) * int64(c.pbh*s)
		bytes := samples
		if d.prec > 8 {
			bytes *= 2
		}
		work += bytes
		if d.prog {
			work += int64(c.pbw) * int64(c.pbh) * 128
		}
	}
	// The planes (and progressive coefficients) are one frame's memory.
	if work > d.lim.MaxFrameBytes {
		return &LimitError{Format: jpegName, Limit: "frame bytes", Value: work, Max: d.lim.MaxFrameBytes}
	}
	// A hostile header can declare far more data than the file could hold;
	// check the working memory against the input size before allocating.
	if ratio := d.lim.MaxExpansionRatio; ratio < noRatioCap {
		if allowed := int64(ratio*float64(len(d.data))) + 1<<16; work > allowed {
			return &LimitError{Format: jpegName, Limit: "expansion ratio", Value: work, Max: allowed}
		}
	}
	for i := range d.comps {
		c := &d.comps[i]
		total := c.pstride * c.pbh * c.ssize
		if d.prec > 8 {
			c.p16 = make([]uint16, total)
		} else {
			c.p8 = make([]uint8, total)
		}
		if d.prog {
			c.coef = make([]int16, c.pbw*c.pbh*64)
			c.nz = make([]uint64, c.pbw*c.pbh)
		}
		sx0 := max(0, d.region.Min.X/c.hf-1)
		sx1 := min(c.cw, (d.region.Max.X-1)/c.hf+2)
		sy0 := max(0, d.region.Min.Y/c.vf-1)
		sy1 := min(c.ch, (d.region.Max.Y-1)/c.vf+2)
		c.nbx0, c.nbx1 = sx0/c.ssize, (sx1+c.ssize-1)/c.ssize
		c.nby0, c.nby1 = sy0/c.ssize, (sy1+c.ssize-1)/c.ssize
	}
	d.ready = true
	return nil
}

// scanCtx is the state of the scan being decoded.
type jpegScan struct {
	comps          []*jpegComp
	dcT, acT       []int
	ss, se, ah, al int
	bits           jpegBits
	ar             jpegArith
	eobrun         int
	blk            [64]int16
	block          func(d *jpegDec, sc *jpegScan, si int, c *jpegComp, bx, by int) error
}

func (d *jpegDec) scan(b []byte) error {
	if !d.ready {
		if err := d.setup(); err != nil {
			return err
		}
	}
	if len(b) < 1 {
		return jpegFormatErr("short scan header")
	}
	ns := int(b[0])
	if ns < 1 || ns > 4 || len(b) != 1+2*ns+3 {
		return jpegFormatErr("bad scan header")
	}
	sc := &jpegScan{}
	blocksPerMCU := 0
	for i := 0; i < ns; i++ {
		id := b[1+2*i]
		var c *jpegComp
		for j := range d.comps {
			if d.comps[j].id == id {
				c = &d.comps[j]
			}
		}
		if c == nil {
			return jpegFormatErr("scan names unknown component %d", id)
		}
		for _, o := range sc.comps {
			if o == c {
				return jpegFormatErr("component %d twice in one scan", id)
			}
		}
		td, ta := int(b[2+2*i]>>4), int(b[2+2*i]&15)
		if td > 3 || ta > 3 {
			return jpegFormatErr("table selector out of range")
		}
		sc.comps = append(sc.comps, c)
		sc.dcT = append(sc.dcT, td)
		sc.acT = append(sc.acT, ta)
		blocksPerMCU += c.h * c.v
	}
	if ns > 1 && blocksPerMCU > 10 {
		return jpegFormatErr("scan MCU holds %d blocks", blocksPerMCU)
	}
	sc.ss, sc.se = int(b[1+2*ns]), int(b[2+2*ns])
	sc.ah, sc.al = int(b[3+2*ns]>>4), int(b[3+2*ns]&15)
	if d.prog {
		if sc.ss > sc.se || sc.se > 63 || (sc.ss == 0 && sc.se != 0) || (sc.ss > 0 && ns != 1) ||
			sc.al > 13 || (sc.ah != 0 && sc.ah != sc.al+1) {
			return jpegFormatErr("bad progressive scan parameters")
		}
	} else {
		sc.ss, sc.se, sc.ah, sc.al = 0, 63, 0, 0
	}
	for _, c := range sc.comps {
		if d.prog && c.haveQuant {
			continue
		}
		if !d.hasQ[c.tq] {
			return jpegFormatErr("quantisation table %d is not defined", c.tq)
		}
		c.quant = d.quant[c.tq]
		c.haveQuant = true
	}
	// Choose the block decoder.
	needDC := sc.ss == 0 && sc.ah == 0
	needAC := sc.ss > 0 || !d.prog
	if !d.arith {
		for i := range sc.comps {
			if needDC && !d.dcHuff[sc.dcT[i]].ok {
				return jpegFormatErr("Huffman DC table %d is not defined", sc.dcT[i])
			}
			if needAC && !d.acHuff[sc.acT[i]].ok {
				return jpegFormatErr("Huffman AC table %d is not defined", sc.acT[i])
			}
		}
	}
	switch {
	case !d.prog && !d.arith:
		sc.block = (*jpegDec).blkSeqHuff
	case !d.prog && d.arith:
		sc.block = (*jpegDec).blkSeqArith
	case !d.arith && sc.ss == 0 && sc.ah == 0:
		sc.block = (*jpegDec).blkDCFirstHuff
	case !d.arith && sc.ss == 0:
		sc.block = (*jpegDec).blkDCRefineHuff
	case !d.arith && sc.ah == 0:
		sc.block = (*jpegDec).blkACFirstHuff
	case !d.arith:
		sc.block = (*jpegDec).blkACRefineHuff
	case sc.ss == 0 && sc.ah == 0:
		sc.block = (*jpegDec).blkDCFirstArith
	case sc.ss == 0:
		sc.block = (*jpegDec).blkDCRefineArith
	case sc.ah == 0:
		sc.block = (*jpegDec).blkACFirstArith
	default:
		sc.block = (*jpegDec).blkACRefineArith
	}
	if d.arith {
		sc.ar.start(d.data, d.pos)
	} else {
		sc.bits = jpegBits{data: d.data, pos: d.pos}
	}
	for _, c := range sc.comps {
		c.pred, c.dcCtx = 0, 0
	}

	mcuW, mcuH := d.mcusX, d.mcusY
	single := ns == 1
	if single {
		mcuW, mcuH = sc.comps[0].bw, sc.comps[0].bh
	}
	ri := d.restart
	rst := 0
	total := mcuW * mcuH
	if err := d.countScan(int64(total), int64(blocksPerMCU), single); err != nil {
		return err
	}
	if !d.prog && !d.arith && ri > 0 && d.par > 1 && d.scanRestartParallel(sc, mcuW, mcuH, single) {
		return nil
	}
	if !d.prog && total >= 1024 && d.par > 1 {
		d.def = newJPEGDefer(d)
		// Every transform queued below must finish before the planes are
		// read, also when the scan stops on an error.
		defer func() {
			d.def.finish()
			d.def = nil
		}()
	}
	// An end-of-band run (G.1.2.2) covers up to 32767 blocks with a few bits.
	// The blocks in it that have nothing to refine are passed over together.
	bands := d.prog && !d.arith && sc.ss > 0
	for mcu := 0; mcu < total; mcu++ {
		if bands && sc.eobrun > 0 {
			if mcu = sc.skipRun(mcu, total, ri, mcuW); mcu == total {
				break
			}
		}
		if ri > 0 && mcu > 0 && mcu%ri == 0 {
			if err := d.restartScan(sc, rst&7); err != nil {
				return err
			}
			rst++
		}
		my, mx := mcu/mcuW, mcu%mcuW
		if mx == 0 {
			if err := d.cancelled(); err != nil {
				return err
			}
		}
		if single {
			if err := sc.block(d, sc, 0, sc.comps[0], mx, my); err != nil {
				return err
			}
		} else {
			for si, c := range sc.comps {
				for v := 0; v < c.v; v++ {
					for h := 0; h < c.h; h++ {
						if err := sc.block(d, sc, si, c, mx*c.h+h, my*c.v+v); err != nil {
							return err
						}
					}
				}
			}
		}
		if d.arith {
			if sc.ar.overrun() {
				return jpegFormatErr("scan data ends early")
			}
		} else if sc.bits.overrun() {
			return jpegFormatErr("scan data ends early")
		}
		if d.def != nil && mx == mcuW-1 {
			d.def.flush()
		}
	}
	if d.arith {
		d.pos = sc.ar.pos
	} else {
		d.pos = sc.bits.pos
	}
	for _, c := range sc.comps {
		c.scanID++
	}
	d.scans++
	return nil
}

// jpegFreeScanBlocks is the number of blocks the scans of any file may go over
// whatever its size: extreme scripts of scans stay valid for small pictures,
// where they cost little.
const jpegFreeScanBlocks = 1 << 22

// countScan adds the blocks a scan is about to go over, total MCUs of
// blocksPerMCU blocks (one block when the scan has a single component), and
// refuses the scan when all scans together would pass Limits.MaxJPEGScanPasses.
func (d *jpegDec) countScan(total, blocksPerMCU int64, single bool) error {
	if single {
		blocksPerMCU = 1
	}
	var own int64
	for i := range d.comps {
		own += int64(d.comps[i].pbw) * int64(d.comps[i].pbh)
	}
	d.scanned += total * blocksPerMCU
	// The strips of a TIFF share the free blocks: what one goes over beyond
	// its own passes counts against all of them.
	if d.excessPool != nil {
		if over := d.scanned - int64(d.lim.MaxJPEGScanPasses)*own; over > d.excess {
			if d.excessPool.Add(over-d.excess) > jpegFreeScanBlocks {
				return &LimitError{Format: jpegName, Limit: "scan passes", Max: int64(d.lim.MaxJPEGScanPasses)}
			}
			d.excess = over
		}
	}
	if limit := int64(d.lim.MaxJPEGScanPasses); d.scanned > limit*own && d.scanned > jpegFreeScanBlocks {
		return &LimitError{Format: jpegName, Limit: "scan passes", Value: (d.scanned + own - 1) / own, Max: limit}
	}
	return nil
}

// skipRun passes over the blocks from mcu on that the end-of-band run covers
// and that read no bits, stopping at a restart boundary, and returns the first
// block still to decode.
func (sc *jpegScan) skipRun(mcu, total, ri, width int) int {
	end := min(total, mcu+sc.eobrun)
	if ri > 0 {
		// The block that starts an interval is left to the caller, which
		// reads the marker first.
		if mcu%ri == 0 {
			return mcu
		}
		end = min(end, mcu-mcu%ri+ri)
	}
	from := mcu
	if sc.ah == 0 {
		mcu = end
	} else {
		c := sc.comps[0]
		band := jpegBand(^uint64(0), sc.ss, sc.se)
		for mcu < end && c.nz[mcu/width*c.pbw+mcu%width]&band == 0 {
			mcu++
		}
	}
	sc.eobrun -= mcu - from
	return mcu
}

// restartScan consumes the restart marker RSTm and resets the entropy decoder
// state (T.81 F.2.1.3.1).
func (d *jpegDec) restartScan(sc *jpegScan, m int) error {
	if d.arith {
		p := sc.ar.pos
		for p+1 < len(d.data) && !(d.data[p] == 0xFF && d.data[p+1] >= 0xD0 && d.data[p+1] <= 0xD7) {
			if d.data[p] == 0xFF && d.data[p+1] != 0 && d.data[p+1] != 0xFF {
				return jpegFormatErr("missing restart marker")
			}
			p++
		}
		if p+1 >= len(d.data) || int(d.data[p+1]-0xD0) != m {
			return jpegFormatErr("restart marker out of sequence")
		}
		sc.ar.restart(p + 2)
	} else if !sc.bits.restartMarker(m) {
		return jpegFormatErr("missing or misnumbered restart marker")
	}
	for _, c := range sc.comps {
		c.pred, c.dcCtx = 0, 0
	}
	sc.eobrun = 0
	return nil
}

// finishScans turns the coefficients of a progressive file into samples.
func (d *jpegDec) finishScans() error {
	if !d.prog {
		for i := range d.comps {
			if d.comps[i].scanID == 0 {
				return jpegFormatErr("component %d has no scan", d.comps[i].id)
			}
		}
		return nil
	}
	for i := range d.comps {
		c := &d.comps[i]
		if !c.haveQuant {
			continue
		}
		// Block rows are independent: each writes its own rows of the plane.
		rows := c.nby1 - c.nby0
		parallelRows(d.par, rows, int64(rows)*int64(c.nbx1-c.nbx0)*64, func(lo, hi int) {
			var blk [64]int16
			for by := c.nby0 + lo; by < c.nby0+hi; by++ {
				for bx := c.nbx0; bx < c.nbx1; bx++ {
					copy(blk[:], c.coef[(by*c.pbw+bx)*64:])
					last := 0
					for k := 1; k < 64; k++ {
						if blk[k] != 0 {
							last = k
							break
						}
					}
					d.transform(c, bx, by, &blk, last)
				}
			}
		})
	}
	return nil
}

// store runs the inverse DCT of one block into its component plane.
func (d *jpegDec) store(c *jpegComp, bx, by int, blk *[64]int16, last int) {
	if bx < c.nbx0 || bx >= c.nbx1 || by < c.nby0 || by >= c.nby1 {
		return
	}
	if d.def != nil {
		d.def.add(c, bx, by, blk, last)
		return
	}
	d.transform(c, bx, by, blk, last)
}

// transform runs the inverse DCT of one block into its component plane.
func (d *jpegDec) transform(c *jpegComp, bx, by int, blk *[64]int16, last int) {
	n := c.ssize
	off := by*n*c.pstride + bx*n
	if c.p8 != nil {
		idctInto(blk, &c.quant, c.p8[off:], c.pstride, n, last, 8)
	} else {
		idctInto(blk, &c.quant, c.p16[off:], c.pstride, n, last, 12)
	}
}

func idctInto[T jpegSample](blk *[64]int16, q *[64]int32, dst []T, stride, n, last int, bits uint) {
	switch {
	case n == 1 || last == 0:
		jpegIDCTDC(int32(blk[0]), q[0], dst, stride, n, bits)
	case n == 8:
		jpegIDCT(blk, q, dst, stride, bits)
	default:
		jpegIDCTReduced(blk, q, dst, stride, n, bits)
	}
}

func (c *jpegComp) coefBlock(bx, by int) *[64]int16 {
	return (*[64]int16)(c.coef[(by*c.pbw+bx)*64 : (by*c.pbw+bx)*64+64])
}

// --- Huffman block decoders ------------------------------------------------

func (d *jpegDec) blkSeqHuff(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	r := &sc.bits
	blk := &sc.blk
	*blk = [64]int16{}
	t, ok := r.decode(&d.dcHuff[sc.dcT[si]])
	if !ok || t > 15 {
		return jpegFormatErr("invalid Huffman code")
	}
	if t != 0 {
		c.pred += jpegExtend(r.bits(t), t)
	}
	blk[0] = int16(c.pred)
	ac := &d.acHuff[sc.acT[si]]
	last := 0
	for k := 1; k < 64; {
		rs, ok := r.decode(ac)
		if !ok {
			return jpegFormatErr("invalid Huffman code")
		}
		s, run := rs&15, rs>>4
		if s == 0 {
			if run != 15 {
				break
			}
			k += 16
			continue
		}
		k += run
		if k > 63 {
			return jpegFormatErr("coefficient run leaves the block")
		}
		blk[jpegNatural[k]] = int16(jpegExtend(r.bits(s), s))
		last = k
		k++
	}
	d.store(c, bx, by, blk, last)
	return nil
}

func (d *jpegDec) blkDCFirstHuff(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	r := &sc.bits
	t, ok := r.decode(&d.dcHuff[sc.dcT[si]])
	if !ok || t > 15 {
		return jpegFormatErr("invalid Huffman code")
	}
	if t != 0 {
		c.pred += jpegExtend(r.bits(t), t)
	}
	c.coefBlock(bx, by)[0] = int16(c.pred << uint(sc.al))
	return nil
}

func (d *jpegDec) blkDCRefineHuff(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	if sc.bits.bit() != 0 {
		c.coefBlock(bx, by)[0] |= int16(1) << uint(sc.al)
	}
	return nil
}

func (d *jpegDec) blkACFirstHuff(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	if sc.eobrun > 0 {
		sc.eobrun--
		return nil
	}
	r := &sc.bits
	blk := c.coefBlock(bx, by)
	nz := &c.nz[by*c.pbw+bx]
	ac := &d.acHuff[sc.acT[si]]
	for k := sc.ss; k <= sc.se; k++ {
		rs, ok := r.decode(ac)
		if !ok {
			return jpegFormatErr("invalid Huffman code")
		}
		s, run := rs&15, rs>>4
		if s != 0 {
			k += run
			if k > sc.se {
				return jpegFormatErr("coefficient run leaves the band")
			}
			jpegPut(blk, nz, k, int16(jpegExtend(r.bits(s), s)<<uint(sc.al)))
			continue
		}
		if run == 15 {
			k += 15
			continue
		}
		// End of band run (G.1.2.2): this block and the next EOBRUN-1.
		sc.eobrun = 1<<uint(run) - 1
		if run > 0 {
			sc.eobrun += r.bits(run)
		}
		break
	}
	return nil
}

func (d *jpegDec) blkACRefineHuff(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	r := &sc.bits
	blk := c.coefBlock(bx, by)
	nz := &c.nz[by*c.pbw+bx]
	ac := &d.acHuff[sc.acT[si]]
	p1 := int16(1) << uint(sc.al)
	m1 := int16(-1) << uint(sc.al)
	k := sc.ss
	if sc.eobrun == 0 {
		for ; k <= sc.se; k++ {
			rs, ok := r.decode(ac)
			if !ok {
				return jpegFormatErr("invalid Huffman code")
			}
			s, run := rs&15, rs>>4
			var nv int16
			if s != 0 {
				if s != 1 {
					return jpegFormatErr("bad successive approximation symbol")
				}
				if r.bit() != 0 {
					nv = p1
				} else {
					nv = m1
				}
			} else if run != 15 {
				sc.eobrun = 1 << uint(run)
				if run > 0 {
					sc.eobrun += r.bits(run)
				}
				break
			}
			// Skip run zero-history coefficients, refining the non-zero
			// ones passed on the way.
			for ; k <= sc.se; k++ {
				p := &blk[jpegNatural[k]]
				if *p != 0 {
					if r.bit() != 0 && *p&p1 == 0 {
						if *p >= 0 {
							*p += p1
						} else {
							*p += m1
						}
					}
				} else {
					run--
					if run < 0 {
						break
					}
				}
			}
			if nv != 0 {
				if k > sc.se {
					return jpegFormatErr("coefficient run leaves the band")
				}
				jpegPut(blk, nz, k, nv)
			}
		}
	}
	if sc.eobrun > 0 {
		// Only the coefficients already non-zero take a correction bit, so a
		// block in an end-of-band run costs no more than those.
		for m := jpegBand(*nz, k, sc.se); m != 0; m &= m - 1 {
			p := &blk[jpegNatural[bits.TrailingZeros64(m)&63]]
			if r.bit() != 0 && *p&p1 == 0 {
				if *p >= 0 {
					*p += p1
				} else {
					*p += m1
				}
			}
		}
		sc.eobrun--
	}
	return nil
}

// jpegPut stores a coefficient and keeps the block's mask of non-zero ones.
func jpegPut(blk *[64]int16, nz *uint64, k int, v int16) {
	blk[jpegNatural[k]] = v
	if v != 0 {
		*nz |= 1 << uint(k&63)
	} else {
		*nz &^= 1 << uint(k&63)
	}
}

// jpegBand keeps the bits of m for positions ss to se.
func jpegBand(m uint64, ss, se int) uint64 {
	if ss > se {
		return 0
	}
	return m >> uint(ss) << uint(ss) & (^uint64(0) >> uint(63-se))
}

// --- Arithmetic block decoders ---------------------------------------------

func (d *jpegDec) blkSeqArith(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	blk := &sc.blk
	*blk = [64]int16{}
	ar := &sc.ar
	t := sc.dcT[si]
	diff, ok := ar.dcDiff(&ar.dcStat[t], &c.dcCtx, d.dcL[t], d.dcU[t])
	if !ok {
		return jpegFormatErr("invalid arithmetic-coded value")
	}
	c.pred += diff
	blk[0] = int16(c.pred)
	last, err := d.arithAC(sc, si, blk, 1, 63, 0)
	if err != nil {
		return err
	}
	d.store(c, bx, by, blk, last)
	return nil
}

// arithAC decodes the AC coefficients ss..se of a block (F.2.4.2 and the
// first-pass procedure of G.1.3.2), scaling them by 2^al.
func (d *jpegDec) arithAC(sc *jpegScan, si int, blk *[64]int16, ss, se, al int) (int, error) {
	ar := &sc.ar
	st := &ar.acStat[sc.acT[si]]
	kx := int(d.acKx[sc.acT[si]])
	last := 0
	for k := ss; k <= se; {
		if ar.decode(&st[3*(k-1)]) != 0 {
			break // end of block
		}
		for ar.decode(&st[3*(k-1)+1]) == 0 {
			k++
			if k > se {
				return 0, jpegFormatErr("coefficient run leaves the band")
			}
		}
		v, ok := ar.acValue(st, k, kx)
		if !ok {
			return 0, jpegFormatErr("invalid arithmetic-coded value")
		}
		blk[jpegNatural[k]] = int16(v << uint(al))
		last = k
		k++
	}
	return last, nil
}

func (d *jpegDec) blkDCFirstArith(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	ar := &sc.ar
	t := sc.dcT[si]
	diff, ok := ar.dcDiff(&ar.dcStat[t], &c.dcCtx, d.dcL[t], d.dcU[t])
	if !ok {
		return jpegFormatErr("invalid arithmetic-coded value")
	}
	c.pred += diff
	c.coefBlock(bx, by)[0] = int16(c.pred << uint(sc.al))
	return nil
}

func (d *jpegDec) blkDCRefineArith(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	if sc.ar.fixed() != 0 {
		c.coefBlock(bx, by)[0] |= int16(1) << uint(sc.al)
	}
	return nil
}

func (d *jpegDec) blkACFirstArith(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	blk := c.coefBlock(bx, by)
	last, err := d.arithAC(sc, si, blk, sc.ss, sc.se, sc.al)
	for k := sc.ss; k <= last; k++ {
		jpegPut(blk, &c.nz[by*c.pbw+bx], k, blk[jpegNatural[k]])
	}
	return err
}

func (d *jpegDec) blkACRefineArith(sc *jpegScan, si int, c *jpegComp, bx, by int) error {
	ar := &sc.ar
	blk := c.coefBlock(bx, by)
	st := &ar.acStat[sc.acT[si]]
	p1 := int16(1) << uint(sc.al)
	m1 := int16(-1) << uint(sc.al)
	// The end of band of the previous stage: nothing past it was coded as
	// non-zero, so the end-of-band decision is only coded beyond it (G.1.3.3).
	nz := &c.nz[by*c.pbw+bx]
	// The DC position stands in when no AC coefficient up to se is non-zero.
	kex := max(0, bits.Len64(jpegBand(*nz, 1, sc.se))-1)
	for k := sc.ss; k <= sc.se; k++ {
		base := 3 * (k - 1)
		if k > kex && ar.decode(&st[base]) != 0 {
			break
		}
		for {
			p := &blk[jpegNatural[k]]
			if *p != 0 {
				// A coefficient already non-zero gets one correction bit.
				if ar.decode(&st[base+2]) != 0 {
					v := *p + p1
					if *p < 0 {
						v = *p + m1
					}
					// Repeated scans can wrap a coefficient round to zero.
					jpegPut(blk, nz, k, v)
				}
				break
			}
			if ar.decode(&st[base+1]) != 0 {
				// A newly non-zero coefficient: sign, then magnitude 1.
				v := p1
				if ar.fixed() != 0 {
					v = m1
				}
				jpegPut(blk, nz, k, v)
				break
			}
			base += 3
			k++
			if k > sc.se {
				return jpegFormatErr("coefficient run leaves the band")
			}
		}
	}
	return nil
}

// jpegBlock is one decoded block waiting for its inverse DCT.
type jpegBlock struct {
	c      *jpegComp
	bx, by int32
	last   int32
	coef   [64]int16
}

// jpegDefer moves the inverse DCT of a sequential scan off the entropy
// decoder's goroutine: finished MCU rows go to workers while the decoder
// carries on. Blocks write disjoint parts of the planes, so the pixels are
// the same as with inline transforms.
type jpegDefer struct {
	d   *jpegDec
	cur []jpegBlock
	wg  sync.WaitGroup
	sem chan struct{}
}

var jpegBlockPool sync.Pool

func newJPEGDefer(d *jpegDec) *jpegDefer {
	return &jpegDefer{d: d, sem: make(chan struct{}, max(1, d.par))}
}

func (q *jpegDefer) add(c *jpegComp, bx, by int, blk *[64]int16, last int) {
	if q.cur == nil {
		if v, ok := jpegBlockPool.Get().(*[]jpegBlock); ok {
			q.cur = (*v)[:0]
		}
	}
	q.cur = append(q.cur, jpegBlock{c: c, bx: int32(bx), by: int32(by), last: int32(last), coef: *blk})
}

// flush hands the queued blocks to a worker, waiting while all are busy.
func (q *jpegDefer) flush() {
	if len(q.cur) == 0 {
		return
	}
	batch := q.cur
	q.cur = nil
	q.sem <- struct{}{}
	q.wg.Add(1)
	go func() {
		for i := range batch {
			b := &batch[i]
			q.d.transform(b.c, int(b.bx), int(b.by), &b.coef, int(b.last))
		}
		jpegBlockPool.Put(&batch)
		<-q.sem
		q.wg.Done()
	}()
}

// finish transforms what is queued and waits for every worker.
func (q *jpegDefer) finish() {
	q.flush()
	q.wg.Wait()
}

// parallelRows runs fn over [0, n) split into contiguous ranges on several
// goroutines; cost estimates the work so small jobs stay on one.
func parallelRows(par int, n int, cost int64, fn func(lo, hi int)) {
	workers := resizeWorkers(par, n, cost)
	if workers <= 1 {
		fn(0, n)
		return
	}
	resizeParallel(n, workers, fn)
}
