package jbig2

import "recursiveai.org/go/oneimage/internal/ccitt"

// Generic region decoding (T.88 6.2) and generic refinement region decoding
// (6.3).
//
// A context is gathered in reading order, top row first and left to right,
// with the adaptive pixels at the place of their nominal positions. The
// standard leaves the order free, but the contexts it prescribes for the
// typical-prediction bit (Figures 8 to 11, 14, 15) then read as the constants
// below.
const (
	sltpTemplate0 = 0x9B25
	sltpTemplate1 = 0x0795
	sltpTemplate2 = 0x00E5
	sltpTemplate3 = 0x0195
)

// genericContexts is the number of contexts a template needs.
func genericContexts(template int) int {
	switch template {
	case 0:
		return 1 << 16
	case 1:
		return 1 << 13
	}
	return 1 << 10
}

// genericParams are the inputs of the generic region decoding procedure
// that vary between callers.
type genericParams struct {
	template int
	tpgd     bool
	skip     *bitmap
	at       [8]int8 // x1 y1 x2 y2 x3 y3 x4 y4
}

// decodeGeneric decodes a w by h bitmap with the arithmetic decoder mq and
// the statistics cx, which persist across calls.
func (bd *budget) decodeGeneric(mq *mqDecoder, cx []uint8, w, h int, p *genericParams, symbol bool) (*bitmap, error) {
	bm, err := bd.alloc(w, h, symbol)
	if err != nil {
		return nil, err
	}
	zero := make([]byte, w+4)
	ltp := 0
	for y := 0; y < h; y++ {
		if y&15 == 0 {
			if err := bd.lim.cancelled(); err != nil {
				return nil, err
			}
		}
		if p.tpgd {
			sl := [4]int{sltpTemplate0, sltpTemplate1, sltpTemplate2, sltpTemplate3}[p.template]
			ltp ^= mq.decode(&cx[sl])
			if ltp == 1 {
				if y > 0 {
					copy(bm.pix[y*w:(y+1)*w], bm.pix[(y-1)*w:y*w])
				}
				continue
			}
		}
		row := bm.pix[y*w : (y+1)*w]
		r1, r2 := zero, zero
		if y >= 1 {
			r1 = bm.pix[(y-1)*w : y*w]
		}
		if y >= 2 {
			r2 = bm.pix[(y-2)*w : (y-1)*w]
		}
		var skipRow []byte
		if p.skip != nil && y < p.skip.h {
			skipRow = p.skip.pix[y*p.skip.w : (y+1)*p.skip.w]
		}
		bd.genericRow(mq, cx, bm, row, r1, r2, skipRow, y, p)
	}
	return bm, nil
}

// px returns r[x], or 0 past the end of the row.
func px(r []byte, x int) uint32 {
	if x < len(r) {
		return uint32(r[x])
	}
	return 0
}

func (bd *budget) genericRow(mq *mqDecoder, cx []uint8, bm *bitmap, row, r1, r2, skipRow []byte, y int, p *genericParams) {
	w := bm.w
	atx := func(i int) (int, int) { return int(p.at[2*i]), int(p.at[2*i+1]) }
	var ax, ay [4]int
	nat := 1
	if p.template == 0 {
		nat = 4
	}
	for i := 0; i < nat; i++ {
		ax[i], ay[i] = atx(i)
	}
	get := func(i, x int) uint32 {
		xx, yy := x+ax[i], y+ay[i]
		if uint(xx) < uint(w) && uint(yy) < uint(bm.h) && (yy < y || xx < x) {
			return uint32(bm.pix[yy*w+xx])
		}
		return 0
	}
	switch p.template {
	case 0:
		l2 := px(r2, 0)<<1 | px(r2, 1)
		l1 := px(r1, 0)<<2 | px(r1, 1)<<1 | px(r1, 2)
		var l0 uint32
		for x := 0; x < w; x++ {
			var b uint32
			if skipRow == nil || skipRow[x] == 0 {
				c := get(3, x)<<15 | l2<<12 | get(2, x)<<11 | get(1, x)<<10 | l1<<5 | get(0, x)<<4 | l0
				b = uint32(mq.decode(&cx[c]))
				row[x] = byte(b)
			}
			l2 = (l2<<1 | px(r2, x+2)) & 7
			l1 = (l1<<1 | px(r1, x+3)) & 31
			l0 = (l0<<1 | b) & 15
		}
	case 1:
		l2 := px(r2, 0)<<2 | px(r2, 1)<<1 | px(r2, 2)
		l1 := px(r1, 0)<<2 | px(r1, 1)<<1 | px(r1, 2)
		var l0 uint32
		for x := 0; x < w; x++ {
			var b uint32
			if skipRow == nil || skipRow[x] == 0 {
				c := l2<<9 | l1<<4 | get(0, x)<<3 | l0
				b = uint32(mq.decode(&cx[c]))
				row[x] = byte(b)
			}
			l2 = (l2<<1 | px(r2, x+3)) & 15
			l1 = (l1<<1 | px(r1, x+3)) & 31
			l0 = (l0<<1 | b) & 7
		}
	case 2:
		l2 := px(r2, 0)<<1 | px(r2, 1)
		l1 := px(r1, 0)<<1 | px(r1, 1)
		var l0 uint32
		for x := 0; x < w; x++ {
			var b uint32
			if skipRow == nil || skipRow[x] == 0 {
				c := l2<<7 | l1<<3 | get(0, x)<<2 | l0
				b = uint32(mq.decode(&cx[c]))
				row[x] = byte(b)
			}
			l2 = (l2<<1 | px(r2, x+2)) & 7
			l1 = (l1<<1 | px(r1, x+2)) & 15
			l0 = (l0<<1 | b) & 3
		}
	default:
		l1 := px(r1, 0)<<1 | px(r1, 1)
		var l0 uint32
		for x := 0; x < w; x++ {
			var b uint32
			if skipRow == nil || skipRow[x] == 0 {
				c := l1<<5 | get(0, x)<<4 | l0
				b = uint32(mq.decode(&cx[c]))
				row[x] = byte(b)
			}
			l1 = (l1<<1 | px(r1, x+2)) & 31
			l0 = (l0<<1 | b) & 15
		}
	}
}

// decodeMMR decodes a w by h bitmap of Group 4 data (6.2.6) and reports the
// bytes it used, counting an end-of-block code when present.
func (bd *budget) decodeMMR(data []byte, w, h int, symbol bool) (*bitmap, int, error) {
	bm, err := bd.alloc(w, h, symbol)
	if err != nil {
		return nil, 0, err
	}
	if w == 0 || h == 0 {
		return bm, 0, nil
	}
	packed := make([]byte, ccitt.RowBytes(w)*h)
	used, err := ccitt.DecodeG4Used(packed, data, w, h)
	if err != nil {
		return nil, 0, formatErr("MMR data: " + err.Error())
	}
	rb := ccitt.RowBytes(w)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			bm.pix[y*w+x] = packed[y*rb+x>>3] >> (7 - uint(x&7)) & 1
		}
	}
	return bm, used, nil
}

// refineParams are the inputs of the generic refinement procedure.
type refineParams struct {
	template int
	tpgr     bool
	at       [4]int8 // x1 y1 x2 y2
}

// decodeRefinement decodes a w by h bitmap as a refinement of ref, whose
// pixel (x-dx, y-dy) lines up with pixel (x, y) of the result.
func (bd *budget) decodeRefinement(mq *mqDecoder, cx []uint8, w, h int, ref *bitmap, dx, dy int, p *refineParams) (*bitmap, error) {
	bm, err := bd.alloc(w, h, true)
	if err != nil {
		return nil, err
	}
	ltp := 0
	a1x, a1y := int(p.at[0]), int(p.at[1])
	a2x, a2y := int(p.at[2]), int(p.at[3])
	for y := 0; y < h; y++ {
		if y&15 == 0 {
			if err := bd.lim.cancelled(); err != nil {
				return nil, err
			}
		}
		if p.tpgr {
			sl := 0x0010
			if p.template == 1 {
				sl = 0x0008
			}
			ltp ^= mq.decode(&cx[sl])
		}
		ry := y - dy
		for x := 0; x < w; x++ {
			rx := x - dx
			if ltp == 1 {
				v := ref.get(rx, ry)
				same := true
				for j := -1; j <= 1 && same; j++ {
					for i := -1; i <= 1; i++ {
						if ref.get(rx+i, ry+j) != v {
							same = false
							break
						}
					}
				}
				if same {
					bm.pix[y*w+x] = v
					continue
				}
			}
			var c uint32
			if p.template == 0 {
				c = uint32(bm.get(x+a1x, y+a1y))<<12 | uint32(bm.get(x, y-1))<<11 |
					uint32(bm.get(x+1, y-1))<<10 | uint32(bm.get(x-1, y))<<9 |
					uint32(ref.get(rx+a2x, ry+a2y))<<8 |
					uint32(ref.get(rx, ry-1))<<7 | uint32(ref.get(rx+1, ry-1))<<6 |
					uint32(ref.get(rx-1, ry))<<5 | uint32(ref.get(rx, ry))<<4 | uint32(ref.get(rx+1, ry))<<3 |
					uint32(ref.get(rx-1, ry+1))<<2 | uint32(ref.get(rx, ry+1))<<1 | uint32(ref.get(rx+1, ry+1))
			} else {
				c = uint32(bm.get(x-1, y-1))<<9 | uint32(bm.get(x, y-1))<<8 |
					uint32(bm.get(x+1, y-1))<<7 | uint32(bm.get(x-1, y))<<6 |
					uint32(ref.get(rx, ry-1))<<5 |
					uint32(ref.get(rx-1, ry))<<4 | uint32(ref.get(rx, ry))<<3 | uint32(ref.get(rx+1, ry))<<2 |
					uint32(ref.get(rx, ry+1))<<1 | uint32(ref.get(rx+1, ry+1))
			}
			bm.pix[y*w+x] = byte(mq.decode(&cx[c]))
		}
	}
	return bm, nil
}
