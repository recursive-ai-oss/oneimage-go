package jbig2

import "math/bits"

// arithCtx holds the adaptive statistics of one segment: those of the
// generic and refinement procedures and of every integer decoding procedure
// of Annex A.
type arithCtx struct {
	gb, gr                       []uint8
	iadh, iadw, iaex, iaai       []uint8
	iadt, iafs, iads, iait, iari []uint8
	iardw, iardh, iardx, iardy   []uint8
	iaid                         []uint8
	iaidLen                      int
}

func newArithCtx() *arithCtx {
	mk := func() []uint8 { return make([]uint8, 512) }
	return &arithCtx{
		iadh: mk(), iadw: mk(), iaex: mk(), iaai: mk(),
		iadt: mk(), iafs: mk(), iads: mk(), iait: mk(), iari: mk(),
		iardw: mk(), iardh: mk(), iardx: mk(), iardy: mk(),
	}
}

// ensureGB and ensureGR allocate the generic and refinement statistics when
// the segment did not inherit them.
func (a *arithCtx) ensureGB(template int) {
	if a.gb == nil {
		a.gb = make([]uint8, genericContexts(template))
	}
}

func (a *arithCtx) ensureGR() {
	if a.gr == nil {
		a.gr = make([]uint8, 1<<13)
	}
}

func (a *arithCtx) ensureIAID(codeLen int) {
	if a.iaid == nil || a.iaidLen != codeLen {
		a.iaid = make([]uint8, 1<<(uint(codeLen)+1))
		a.iaidLen = codeLen
	}
}

// ceilLog2 returns the smallest k with 1<<k >= n (0 for n <= 1).
func ceilLog2(n int) int {
	if n <= 1 {
		return 0
	}
	return bits.Len(uint(n - 1))
}

// Reference corners of a symbol instance (7.4.3.1.1).
const (
	cornerBottomLeft = iota
	cornerTopLeft
	cornerBottomRight
	cornerTopRight
)

// textParams are the inputs of the text region decoding procedure (6.4).
type textParams struct {
	huff, refine                                  bool
	w, h                                          int
	numInstances                                  int64
	logStrips                                     int
	syms                                          []*bitmap
	codeLen                                       int        // symbol ID length for the arithmetic variant
	symCodes                                      *huffTable // symbol ID codes for the Huffman variant
	defPixel                                      byte
	combOp                                        int
	transposed                                    bool
	refCorner                                     int
	dsOffset                                      int
	tFS, tDS, tDT, tRDW, tRDH, tRDX, tRDY, tRSIZE *huffTable
	rTemplate                                     int
	rAT                                           [4]int8
}

// textDecoder carries the entropy decoding state shared by the text region
// decoding procedure: either an arithmetic decoder with its statistics or a
// bit reader.
type textDecoder struct {
	mq *mqDecoder
	ac *arithCtx
	hr *bitReader
}

func (t *textDecoder) readInt(cx []uint8, tab *huffTable) (int64, bool, error) {
	if t.hr != nil {
		v, oob, ok := tab.decode(t.hr)
		if !ok {
			return 0, false, formatErr("bad Huffman code")
		}
		return v, oob, nil
	}
	v, oob := t.mq.decodeInt(cx)
	return v, oob, nil
}

// decodeText runs the text region decoding procedure.
func (bd *budget) decodeText(p *textParams, td *textDecoder) (*bitmap, error) {
	reg, err := bd.alloc(p.w, p.h, false)
	if err != nil {
		return nil, err
	}
	if p.defPixel != 0 {
		for i := range reg.pix {
			reg.pix[i] = 1
		}
	}
	strips := int64(1) << uint(p.logStrips)
	dt, _, err := td.readInt(td.ac.iadt, p.tDT)
	if err != nil {
		return nil, err
	}
	stripT := -dt * strips
	var firstS int64
	var n int64
	for n < p.numInstances {
		dt, _, err := td.readInt(td.ac.iadt, p.tDT)
		if err != nil {
			return nil, err
		}
		stripT += dt * strips
		first := true
		var curS int64
		for {
			if first {
				dfs, _, err := td.readInt(td.ac.iafs, p.tFS)
				if err != nil {
					return nil, err
				}
				firstS += dfs
				curS = firstS
				first = false
			} else {
				ids, oob, err := td.readInt(td.ac.iads, p.tDS)
				if err != nil {
					return nil, err
				}
				if oob {
					break
				}
				curS += ids + int64(p.dsOffset)
			}
			if n >= p.numInstances {
				return nil, formatErr("text region has more symbol instances than declared")
			}
			if err := bd.count(1); err != nil {
				return nil, err
			}
			if curS > 1<<40 || curS < -(1<<40) || stripT > 1<<40 || stripT < -(1<<40) {
				return nil, formatErr("symbol instance coordinate out of range")
			}
			var curT int64
			if strips > 1 {
				if p.huff {
					curT = int64(td.hr.bits(p.logStrips))
				} else {
					curT, _ = td.mq.decodeInt(td.ac.iait)
				}
			}
			ti := stripT + curT
			var id int
			if p.huff {
				v, _, ok := p.symCodes.decode(td.hr)
				if !ok {
					return nil, formatErr("bad symbol ID code")
				}
				id = int(v)
			} else {
				id = td.mq.decodeIAID(td.ac.iaid, p.codeLen)
			}
			if id < 0 || id >= len(p.syms) || p.syms[id] == nil {
				return nil, formatErr("symbol ID out of range")
			}
			ib := p.syms[id]
			if p.refine {
				var ri int64
				if p.huff {
					ri = int64(td.hr.bit())
				} else {
					ri, _ = td.mq.decodeInt(td.ac.iari)
				}
				if ri != 0 {
					ib, err = bd.refineInstance(p, td, ib)
					if err != nil {
						return nil, err
					}
				}
			}
			w, h := int64(ib.w), int64(ib.h)
			if !p.transposed && (p.refCorner == cornerTopRight || p.refCorner == cornerBottomRight) {
				curS += w - 1
			} else if p.transposed && (p.refCorner == cornerBottomLeft || p.refCorner == cornerBottomRight) {
				curS += h - 1
			}
			si := curS
			var x, y int64
			if !p.transposed {
				x, y = si, ti
			} else {
				x, y = ti, si
			}
			switch p.refCorner {
			case cornerTopRight:
				x -= w - 1
			case cornerBottomLeft:
				y -= h - 1
			case cornerBottomRight:
				x -= w - 1
				y -= h - 1
			}
			if x > -int64(1<<31) && x < 1<<31 && y > -int64(1<<31) && y < 1<<31 {
				if err := bd.place(1, int64(ib.w)*int64(ib.h)); err != nil {
					return nil, err
				}
				combine(reg, ib, int(x), int(y), p.combOp)
			}
			if !p.transposed && (p.refCorner == cornerTopLeft || p.refCorner == cornerBottomLeft) {
				curS += w - 1
			} else if p.transposed && (p.refCorner == cornerTopLeft || p.refCorner == cornerTopRight) {
				curS += h - 1
			}
			n++
		}
	}
	return reg, nil
}

// refineInstance decodes the refinement of a symbol instance (6.4.11).
func (bd *budget) refineInstance(p *textParams, td *textDecoder, ibo *bitmap) (*bitmap, error) {
	ac := td.ac
	rdw, _, err := td.readInt(ac.iardw, p.tRDW)
	if err != nil {
		return nil, err
	}
	rdh, _, err := td.readInt(ac.iardh, p.tRDH)
	if err != nil {
		return nil, err
	}
	rdx, _, err := td.readInt(ac.iardx, p.tRDX)
	if err != nil {
		return nil, err
	}
	rdy, _, err := td.readInt(ac.iardy, p.tRDY)
	if err != nil {
		return nil, err
	}
	var rsize int64
	if p.huff {
		rsize, _, err = td.readInt(nil, p.tRSIZE)
		if err != nil {
			return nil, err
		}
		td.hr.align()
	}
	gw, gh := int64(ibo.w)+rdw, int64(ibo.h)+rdh
	if gw < 0 || gh < 0 || gw > 1<<24 || gh > 1<<24 || rdx > 1<<30 || rdx < -(1<<30) || rdy > 1<<30 || rdy < -(1<<30) {
		return nil, formatErr("refined symbol size out of range")
	}
	ac.ensureGR()
	rp := &refineParams{template: p.rTemplate, at: p.rAT}
	dx, dy := int(rdw>>1+rdx), int(rdh>>1+rdy)
	if !p.huff {
		return bd.decodeRefinement(td.mq, ac.gr, int(gw), int(gh), ibo, dx, dy, rp)
	}
	start := td.hr.bytePos()
	if rsize < 0 || int64(start)+rsize > int64(len(td.hr.data)) {
		return nil, formatErr("refinement data size exceeds the segment")
	}
	mq := newMQ(td.hr.data[start : start+int(rsize)])
	bm, err := bd.decodeRefinement(mq, ac.gr, int(gw), int(gh), ibo, dx, dy, rp)
	if err != nil {
		return nil, err
	}
	td.hr.pos = (start + int(rsize)) * 8
	return bm, nil
}
