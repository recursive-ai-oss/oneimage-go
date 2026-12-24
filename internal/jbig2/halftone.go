package jbig2

// Pattern dictionaries (6.7) and halftone regions (6.6, with the gray-scale
// image decoding of Annex C).

type patternDict struct {
	pats []*bitmap
}

// decodePatternDict decodes the data after the 7-byte pattern dictionary
// header.
func (bd *budget) decodePatternDict(data []byte, mmr bool, template, pw, ph int, grayMax uint32) (*patternDict, error) {
	if pw < 1 || ph < 1 {
		return nil, formatErr("pattern size is zero")
	}
	n := int64(grayMax) + 1
	if n > int64(bd.lim.MaxPatterns) {
		return nil, limitErr("too many patterns")
	}
	w := n * int64(pw)
	if w*int64(ph) > bd.lim.MaxSymbolPixels*4 || w > 1<<30 {
		return nil, limitErr("pattern dictionary is too large")
	}
	var coll *bitmap
	var err error
	if mmr {
		coll, _, err = bd.decodeMMR(data, int(w), ph, false)
	} else {
		gp := &genericParams{template: template}
		gp.at = [8]int8{int8(-pw), 0, -3, -1, 2, -2, -2, -2}
		if pw > 128 {
			// The adaptive pixel is confined to the field of Figure 7.
			gp.at[0] = -128
		}
		cx := make([]uint8, genericContexts(template))
		coll, err = bd.decodeGeneric(newMQ(data), cx, int(w), ph, gp, false)
	}
	if err != nil {
		return nil, err
	}
	pd := &patternDict{pats: make([]*bitmap, n)}
	for i := range pd.pats {
		bm := &bitmap{w: pw, h: ph, pix: make([]byte, pw*ph)}
		for y := 0; y < ph; y++ {
			copy(bm.pix[y*pw:(y+1)*pw], coll.pix[y*int(w)+i*pw:y*int(w)+(i+1)*pw])
		}
		if err := bd.retain(bm); err != nil {
			return nil, err
		}
		pd.pats[i] = bm
	}
	return pd, nil
}

// halftoneParams are the inputs of the halftone region decoding procedure.
type halftoneParams struct {
	w, h       int
	mmr        bool
	template   int
	enableSkip bool
	combOp     int
	defPixel   byte
	gw, gh     int
	gx, gy     int64
	rx, ry     int64
	pats       *patternDict
}

func (bd *budget) decodeHalftone(data []byte, p *halftoneParams) (*bitmap, error) {
	reg, err := bd.alloc(p.w, p.h, false)
	if err != nil {
		return nil, err
	}
	if p.defPixel != 0 {
		for i := range reg.pix {
			reg.pix[i] = 1
		}
	}
	cells := int64(p.gw) * int64(p.gh)
	if cells > bd.lim.MaxHalftoneCells {
		return nil, limitErr("halftone grid is too large")
	}
	np := len(p.pats.pats)
	if np == 0 {
		return nil, formatErr("halftone region without patterns")
	}
	pw, ph := p.pats.pats[0].w, p.pats.pats[0].h
	if err := bd.place(cells, int64(pw)*int64(ph)); err != nil {
		return nil, err
	}
	gridPos := func(mg, ng int) (int, int) {
		x := (p.gx + int64(mg)*p.ry + int64(ng)*p.rx) >> 8
		y := (p.gy + int64(mg)*p.rx - int64(ng)*p.ry) >> 8
		if x > 1<<30 {
			x = 1 << 30
		} else if x < -(1 << 30) {
			x = -(1 << 30)
		}
		if y > 1<<30 {
			y = 1 << 30
		} else if y < -(1 << 30) {
			y = -(1 << 30)
		}
		return int(x), int(y)
	}
	var skip *bitmap
	if p.enableSkip {
		skip, err = bd.alloc(p.gw, p.gh, false)
		if err != nil {
			return nil, err
		}
		for mg := 0; mg < p.gh; mg++ {
			for ng := 0; ng < p.gw; ng++ {
				x, y := gridPos(mg, ng)
				if x+pw <= 0 || x >= p.w || y+ph <= 0 || y >= p.h {
					skip.pix[mg*p.gw+ng] = 1
				}
			}
		}
	}
	bpp := ceilLog2(np)
	gi := make([]uint32, cells)
	if bpp > 0 {
		// Annex C: Gray-coded bit planes, most significant first.
		var mq *mqDecoder
		var cx []uint8
		gp := &genericParams{template: p.template, skip: skip}
		a1 := int8(3)
		if p.template >= 2 {
			a1 = 2
		}
		gp.at = [8]int8{a1, -1, -3, -1, 2, -2, -2, -2}
		if !p.mmr {
			mq = newMQ(data)
			cx = make([]uint8, genericContexts(p.template))
		}
		pos := 0
		var prev []byte
		for j := bpp - 1; j >= 0; j-- {
			var plane *bitmap
			if p.mmr {
				var used int
				plane, used, err = bd.decodeMMR(data[pos:], p.gw, p.gh, false)
				if err != nil {
					return nil, err
				}
				pos += used
			} else {
				plane, err = bd.decodeGeneric(mq, cx, p.gw, p.gh, gp, false)
				if err != nil {
					return nil, err
				}
			}
			if prev != nil {
				for i := range plane.pix {
					plane.pix[i] ^= prev[i]
				}
			}
			for i, v := range plane.pix {
				gi[i] |= uint32(v) << uint(j)
			}
			prev = plane.pix
		}
	}
	for mg := 0; mg < p.gh; mg++ {
		for ng := 0; ng < p.gw; ng++ {
			idx := int(gi[mg*p.gw+ng])
			if idx >= np {
				idx = np - 1
			}
			x, y := gridPos(mg, ng)
			combine(reg, p.pats.pats[idx], x, y, p.combOp)
		}
	}
	return reg, nil
}
