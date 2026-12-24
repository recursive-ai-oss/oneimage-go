package jbig2

// dictParams are the inputs of the symbol dictionary decoding procedure (6.5).
type dictParams struct {
	huff, refAgg                bool
	inSyms                      []*bitmap
	numNew, numEx               int
	tDH, tDW, tBMSIZE, tAGGINST *huffTable
	template                    int
	at                          [8]int8
	rTemplate                   int
	rAT                         [4]int8
}

// decodeSymbolDict decodes the data of a symbol dictionary segment with the
// statistics in ac (which the caller may have inherited, and which it keeps
// to retain them).
func (bd *budget) decodeSymbolDict(p *dictParams, data []byte, ac *arithCtx) ([]*bitmap, error) {
	var mq *mqDecoder
	var hr *bitReader
	if p.huff {
		hr = &bitReader{data: data}
	} else {
		mq = newMQ(data)
		ac.ensureGB(p.template)
	}
	if p.refAgg {
		ac.ensureGR()
	}
	numIn := len(p.inSyms)
	total := numIn + p.numNew
	all := make([]*bitmap, numIn, total)
	copy(all, p.inSyms)
	codeLen := ceilLog2(total)
	if p.huff && codeLen < 1 {
		codeLen = 1
	}
	if p.refAgg && !p.huff {
		ac.ensureIAID(codeLen)
	}
	var widths []int
	if p.huff && !p.refAgg {
		widths = make([]int, 0, p.numNew)
	}
	gp := &genericParams{template: p.template, at: p.at}
	hcHeight := int64(0)
	nDecoded := 0
	for nDecoded < p.numNew {
		var dh int64
		var err error
		if p.huff {
			var ok bool
			dh, _, ok = p.tDH.decode(hr)
			if !ok {
				return nil, formatErr("bad height class delta")
			}
		} else {
			dh, _ = mq.decodeInt(ac.iadh)
		}
		hcHeight += dh
		if hcHeight < 0 || hcHeight > 1<<24 {
			return nil, formatErr("symbol height out of range")
		}
		var symWidth, totWidth int64
		hcFirst := nDecoded
		for {
			var dw int64
			var oob bool
			if p.huff {
				var ok bool
				dw, oob, ok = p.tDW.decode(hr)
				if !ok {
					return nil, formatErr("bad symbol width delta")
				}
			} else {
				dw, oob = mq.decodeInt(ac.iadw)
			}
			if oob {
				break
			}
			if nDecoded >= p.numNew {
				return nil, formatErr("symbol dictionary defines more symbols than declared")
			}
			symWidth += dw
			if symWidth < 0 || symWidth > 1<<24 {
				return nil, formatErr("symbol width out of range")
			}
			totWidth += symWidth
			if totWidth > 1<<28 {
				return nil, limitErr("height class is too wide")
			}
			if !p.huff || p.refAgg {
				var bm *bitmap
				if !p.refAgg {
					bm, err = bd.decodeGeneric(mq, ac.gb, int(symWidth), int(hcHeight), gp, true)
				} else {
					bm, err = bd.decodeAggregate(p, ac, mq, hr, all, int(symWidth), int(hcHeight), total, codeLen)
				}
				if err != nil {
					return nil, err
				}
				if err := bd.retain(bm); err != nil {
					return nil, err
				}
				all = append(all, bm)
			} else {
				widths = append(widths, int(symWidth))
				all = append(all, nil)
			}
			nDecoded++
		}
		if p.huff && !p.refAgg {
			if err := bd.collectiveBitmap(p, hr, all[numIn+hcFirst:numIn+nDecoded], widths[hcFirst:nDecoded], int(totWidth), int(hcHeight)); err != nil {
				return nil, err
			}
		}
	}
	// Export flags (6.5.10).
	flags := make([]bool, total)
	idx, cur, iters := 0, false, 0
	for idx < total {
		iters++
		if iters > 2*total+4 {
			return nil, formatErr("export flag runs do not advance")
		}
		var run int64
		if p.huff {
			var ok bool
			run, _, ok = standardTable(1).decode(hr)
			if !ok {
				return nil, formatErr("bad export run")
			}
		} else {
			run, _ = mq.decodeInt(ac.iaex)
		}
		if run < 0 || run > int64(total-idx) {
			return nil, formatErr("export run exceeds the symbol count")
		}
		if cur {
			for i := 0; i < int(run); i++ {
				flags[idx+i] = true
			}
		}
		idx += int(run)
		cur = !cur
	}
	out := make([]*bitmap, 0, p.numEx)
	for i, f := range flags {
		if f {
			out = append(out, all[i])
		}
	}
	if len(out) != p.numEx {
		return nil, formatErr("exported symbol count differs from the declared count")
	}
	return out, nil
}

// retain accounts for a bitmap kept for later segments.
func (bd *budget) retain(bm *bitmap) error {
	bd.retained += int64(len(bm.pix)) + 32
	if bd.retained > bd.lim.MaxRetainedBytes {
		return limitErr("retained symbol bitmaps exceed the limit")
	}
	return nil
}

// decodeAggregate decodes a refinement/aggregate-coded symbol (6.5.8.2).
func (bd *budget) decodeAggregate(p *dictParams, ac *arithCtx, mq *mqDecoder, hr *bitReader,
	syms []*bitmap, w, h, total, codeLen int) (*bitmap, error) {
	var ninst int64
	if p.huff {
		v, _, ok := p.tAGGINST.decode(hr)
		if !ok {
			return nil, formatErr("bad aggregate instance count")
		}
		ninst = v
	} else {
		ninst, _ = mq.decodeInt(ac.iaai)
	}
	if ninst < 1 {
		return nil, formatErr("aggregate with no instances")
	}
	if ninst > 1 {
		tp := &textParams{
			huff: p.huff, refine: true, w: w, h: h, numInstances: ninst, logStrips: 0,
			syms: syms, codeLen: codeLen, combOp: 0, refCorner: cornerTopLeft,
			rTemplate: p.rTemplate, rAT: p.rAT,
		}
		td := &textDecoder{mq: mq, ac: ac, hr: hr}
		if p.huff {
			tp.tFS, tp.tDS, tp.tDT = standardTable(6), standardTable(8), standardTable(11)
			tp.tRDW, tp.tRDH = standardTable(15), standardTable(15)
			tp.tRDX, tp.tRDY = standardTable(15), standardTable(15)
			tp.tRSIZE = standardTable(1)
			// The code table is built anew for every such symbol.
			if err := bd.count(total); err != nil {
				return nil, err
			}
			lines := make([]huffLine, total)
			for i := range lines {
				lines[i] = huffLine{low: int64(i), prefLen: uint8(codeLen)}
			}
			tp.symCodes = newHuffTable(lines)
		}
		return bd.decodeText(tp, td)
	}
	// One instance: the symbol ID and refinement offsets are coded directly.
	var id, rdx, rdy int64
	if p.huff {
		id = int64(hr.bits(codeLen))
		var ok bool
		rdx, _, ok = standardTable(15).decode(hr)
		if ok {
			rdy, _, ok = standardTable(15).decode(hr)
		}
		if !ok {
			return nil, formatErr("bad refinement offset")
		}
	} else {
		id = int64(mq.decodeIAID(ac.iaid, codeLen))
		rdx, _ = mq.decodeInt(ac.iardx)
		rdy, _ = mq.decodeInt(ac.iardy)
	}
	if id < 0 || id >= int64(len(syms)) || syms[id] == nil {
		return nil, formatErr("aggregate symbol ID out of range")
	}
	if rdx > 1<<30 || rdx < -(1<<30) || rdy > 1<<30 || rdy < -(1<<30) {
		return nil, formatErr("refinement offset out of range")
	}
	rp := &refineParams{template: p.rTemplate, at: p.rAT}
	if !p.huff {
		return bd.decodeRefinement(mq, ac.gr, w, h, syms[id], int(rdx), int(rdy), rp)
	}
	rsize, _, ok := standardTable(1).decode(hr)
	if !ok {
		return nil, formatErr("bad refinement data size")
	}
	hr.align()
	start := hr.bytePos()
	if rsize < 0 || int64(start)+rsize > int64(len(hr.data)) {
		return nil, formatErr("refinement data size exceeds the segment")
	}
	bm, err := bd.decodeRefinement(newMQ(hr.data[start:start+int(rsize)]), ac.gr, w, h, syms[id], int(rdx), int(rdy), rp)
	if err != nil {
		return nil, err
	}
	hr.pos = (start + int(rsize)) * 8
	return bm, nil
}

// collectiveBitmap reads the height class bitmap of a Huffman dictionary
// without refinement (6.5.9) and cuts it into the class's symbols.
func (bd *budget) collectiveBitmap(p *dictParams, hr *bitReader, dst []*bitmap, widths []int, totW, h int) error {
	size, _, ok := p.tBMSIZE.decode(hr)
	if !ok || size < 0 {
		return formatErr("bad collective bitmap size")
	}
	hr.align()
	start := hr.bytePos()
	var coll *bitmap
	if size == 0 {
		rb := (totW + 7) / 8
		need := int64(rb) * int64(h)
		if int64(start)+need > int64(len(hr.data)) {
			return formatErr("uncompressed collective bitmap exceeds the segment")
		}
		var err error
		coll, err = bd.alloc(totW, h, false)
		if err != nil {
			return err
		}
		for y := 0; y < h; y++ {
			for x := 0; x < totW; x++ {
				coll.pix[y*totW+x] = hr.data[start+y*rb+x>>3] >> (7 - uint(x&7)) & 1
			}
		}
		hr.pos = (start + int(need)) * 8
	} else {
		if int64(start)+size > int64(len(hr.data)) {
			return formatErr("collective bitmap size exceeds the segment")
		}
		var err error
		coll, _, err = bd.decodeMMR(hr.data[start:start+int(size)], totW, h, false)
		if err != nil {
			return err
		}
		hr.pos = (start + int(size)) * 8
	}
	x0 := 0
	for i, w := range widths {
		bm, err := bd.alloc(w, h, true)
		if err != nil {
			return err
		}
		for y := 0; y < h; y++ {
			copy(bm.pix[y*w:(y+1)*w], coll.pix[y*totW+x0:y*totW+x0+w])
		}
		if err := bd.retain(bm); err != nil {
			return err
		}
		dst[i] = bm
		x0 += w
	}
	return nil
}
