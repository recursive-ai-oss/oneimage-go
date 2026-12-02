package woff

import (
	"encoding/binary"
	"fmt"
)

// reconstructGlyf rebuilds the glyf and loca tables from the transformed glyf
// table of WOFF2 section 5.1. It also returns every glyph's xMin, which the
// transformed hmtx needs, and the loca index format used (head.indexToLocFormat).
func reconstructGlyf(d []byte, maxOut int) (glyf, loca []byte, xMin []int16, indexFormat int, err error) {
	if len(d) < 36 {
		return nil, nil, nil, 0, errf("glyf transform header truncated")
	}
	opt := int(be16(d[2:]))
	ng := int(be16(d[4:]))
	indexFormat = int(be16(d[6:]))
	if indexFormat > 1 {
		return nil, nil, nil, 0, errf("glyf transform index format %d", indexFormat)
	}
	var sz [7]int
	pos := 36
	for i := range sz {
		v := be32(d[8+4*i:])
		if int64(v) > int64(len(d)-pos) {
			return nil, nil, nil, 0, errf("glyf substream %d outside the table", i)
		}
		sz[i] = int(v)
		pos += sz[i]
	}
	at := 36
	next := func(n int) []byte {
		s := d[at : at+n]
		at += n
		return s
	}
	nContour := &reader{b: next(sz[0])}
	nPoints := &reader{b: next(sz[1])}
	flagS := &reader{b: next(sz[2])}
	glyphS := &reader{b: next(sz[3])}
	compS := &reader{b: next(sz[4])}
	bboxAll := next(sz[5])
	instr := &reader{b: next(sz[6])}
	var overlap []byte
	if opt&1 != 0 {
		n := (ng + 7) / 8
		if len(d)-at < n {
			return nil, nil, nil, 0, errf("overlap bitmap truncated")
		}
		overlap = d[at : at+n]
	}
	bmLen := 4 * ((ng + 31) / 32)
	if len(bboxAll) < bmLen || len(nContour.b) < 2*ng {
		return nil, nil, nil, 0, errf("glyf streams too short for %d glyphs", ng)
	}
	bitmap := bboxAll[:bmLen]
	bboxS := &reader{b: bboxAll[bmLen:]}

	offsets := make([]uint32, 0, ng+1)
	xMin = make([]int16, ng)
	out := make([]byte, 0, 1024)
	var pts []point
	var ends []int
	for g := 0; g < ng; g++ {
		offsets = append(offsets, uint32(len(out)))
		nc := int16(be16(nContour.b[2*g:]))
		hasBox := bitmap[g>>3]&(0x80>>(uint(g)&7)) != 0
		switch {
		case nc == 0:
			if hasBox {
				return nil, nil, nil, 0, errf("empty glyph %d has a bounding box", g)
			}
			continue
		case nc > 0:
			ends = ends[:0]
			total := 0
			for c := 0; c < int(nc); c++ {
				n := nPoints.u255()
				if nPoints.err {
					return nil, nil, nil, 0, errf("point counts truncated")
				}
				total += n
				if total > 0xFFFF {
					return nil, nil, nil, 0, errf("glyph %d has too many points", g)
				}
				ends = append(ends, total-1)
			}
			flags := flagS.bytes(total)
			if flagS.err {
				return nil, nil, nil, 0, errf("flag stream truncated")
			}
			pts = pts[:0]
			var x, y int32
			for _, f := range flags {
				on := f&0x80 == 0
				dx, dy, ok := triplet(f&0x7f, glyphS)
				if !ok {
					return nil, nil, nil, 0, errf("coordinate stream truncated")
				}
				if dx < -32768 || dx > 32767 || dy < -32768 || dy > 32767 {
					return nil, nil, nil, 0, errf("glyph %d coordinate step out of range", g)
				}
				x += dx
				y += dy
				if x < -32768 || x > 32767 || y < -32768 || y > 32767 {
					return nil, nil, nil, 0, errf("glyph %d coordinate out of range", g)
				}
				pts = append(pts, point{x, y, on})
			}
			ilen := glyphS.u255()
			ins := instr.bytes(ilen)
			if glyphS.err || instr.err {
				return nil, nil, nil, 0, errf("instruction data truncated")
			}
			var box [4]int16
			if hasBox {
				for i := range box {
					box[i] = int16(bboxS.u16())
				}
				if bboxS.err {
					return nil, nil, nil, 0, errf("bbox stream truncated")
				}
			} else {
				box = pointsBox(pts)
			}
			xMin[g] = box[0]
			ov := overlap != nil && overlap[g>>3]&(0x80>>(uint(g)&7)) != 0
			out = appendSimple(out, nc, box, ends, ins, pts, ov)
		case nc == -1:
			if !hasBox {
				return nil, nil, nil, 0, errf("composite glyph %d has no bounding box", g)
			}
			var box [4]int16
			for i := range box {
				box[i] = int16(bboxS.u16())
			}
			if bboxS.err {
				return nil, nil, nil, 0, errf("bbox stream truncated")
			}
			xMin[g] = box[0]
			start := compS.pos
			haveInstr := false
			for {
				fl := compS.u16()
				compS.u16() // glyph index
				n := 2
				if fl&0x1 != 0 {
					n = 4
				}
				switch {
				case fl&0x8 != 0:
					n += 2
				case fl&0x40 != 0:
					n += 4
				case fl&0x80 != 0:
					n += 8
				}
				compS.bytes(n)
				if fl&0x100 != 0 {
					haveInstr = true
				}
				if compS.err {
					return nil, nil, nil, 0, errf("composite stream truncated")
				}
				if fl&0x20 == 0 {
					break
				}
			}
			comp := compS.b[start:compS.pos]
			var ins []byte
			if haveInstr {
				ilen := glyphS.u255()
				ins = instr.bytes(ilen)
				if glyphS.err || instr.err {
					return nil, nil, nil, 0, errf("instruction data truncated")
				}
			}
			out = binary.BigEndian.AppendUint16(out, 0xFFFF)
			for _, v := range box {
				out = binary.BigEndian.AppendUint16(out, uint16(v))
			}
			out = append(out, comp...)
			if haveInstr {
				out = binary.BigEndian.AppendUint16(out, uint16(len(ins)))
				out = append(out, ins...)
			}
		default:
			return nil, nil, nil, 0, errf("glyph %d has %d contours", g, nc)
		}
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		if len(out) > maxOut {
			return nil, nil, nil, 0, fmt.Errorf("%w: glyf table", ErrLimit)
		}
	}
	offsets = append(offsets, uint32(len(out)))
	if indexFormat == 0 && len(out)/2 > 0xFFFF {
		indexFormat = 1
	}
	if indexFormat == 0 {
		loca = make([]byte, 2*len(offsets))
		for i, o := range offsets {
			binary.BigEndian.PutUint16(loca[2*i:], uint16(o/2))
		}
	} else {
		loca = make([]byte, 4*len(offsets))
		for i, o := range offsets {
			binary.BigEndian.PutUint32(loca[4*i:], o)
		}
	}
	return out, loca, xMin, indexFormat, nil
}

type point struct {
	x, y int32
	on   bool
}

func pointsBox(p []point) [4]int16 {
	if len(p) == 0 {
		return [4]int16{}
	}
	b := [4]int32{p[0].x, p[0].y, p[0].x, p[0].y}
	for _, q := range p[1:] {
		b[0], b[1] = min(b[0], q.x), min(b[1], q.y)
		b[2], b[3] = max(b[2], q.x), max(b[3], q.y)
	}
	return [4]int16{int16(b[0]), int16(b[1]), int16(b[2]), int16(b[3])}
}

// triplet decodes one point's coordinate bytes (WOFF2 section 5.2).
func triplet(flag byte, r *reader) (dx, dy int32, ok bool) {
	sign := func(f byte, v int32) int32 {
		if f&1 != 0 {
			return v
		}
		return -v
	}
	f := int32(flag)
	switch {
	case flag < 10:
		b := r.bytes(1)
		if r.err {
			return
		}
		return 0, sign(flag, (f&14)<<7+int32(b[0])), true
	case flag < 20:
		b := r.bytes(1)
		if r.err {
			return
		}
		return sign(flag, ((f-10)&14)<<7+int32(b[0])), 0, true
	case flag < 84:
		b := r.bytes(1)
		if r.err {
			return
		}
		b0 := f - 20
		b1 := int32(b[0])
		return sign(flag, 1+b0&0x30+b1>>4), sign(flag>>1, 1+(b0&0x0c)<<2+b1&0x0f), true
	case flag < 120:
		b := r.bytes(2)
		if r.err {
			return
		}
		b0 := f - 84
		return sign(flag, 1+(b0/12)<<8+int32(b[0])), sign(flag>>1, 1+((b0%12)>>2)<<8+int32(b[1])), true
	case flag < 124:
		b := r.bytes(3)
		if r.err {
			return
		}
		return sign(flag, int32(b[0])<<4+int32(b[1])>>4), sign(flag>>1, (int32(b[1])&0x0f)<<8+int32(b[2])), true
	default:
		b := r.bytes(4)
		if r.err {
			return
		}
		return sign(flag, int32(b[0])<<8+int32(b[1])), sign(flag>>1, int32(b[2])<<8+int32(b[3])), true
	}
}

// appendSimple writes a simple glyph record (OpenType glyf table).
func appendSimple(out []byte, nc int16, box [4]int16, ends []int, ins []byte, pts []point, overlap bool) []byte {
	out = binary.BigEndian.AppendUint16(out, uint16(nc))
	for _, v := range box {
		out = binary.BigEndian.AppendUint16(out, uint16(v))
	}
	for _, e := range ends {
		out = binary.BigEndian.AppendUint16(out, uint16(e))
	}
	out = binary.BigEndian.AppendUint16(out, uint16(len(ins)))
	out = append(out, ins...)
	flags := make([]byte, len(pts))
	var px, py int32
	for i, p := range pts {
		var f byte
		if p.on {
			f |= 0x01
		}
		dx, dy := p.x-px, p.y-py
		switch {
		case dx == 0:
			f |= 0x10
		case dx >= -255 && dx <= 255:
			f |= 0x02
			if dx > 0 {
				f |= 0x10
			}
		}
		switch {
		case dy == 0:
			f |= 0x20
		case dy >= -255 && dy <= 255:
			f |= 0x04
			if dy > 0 {
				f |= 0x20
			}
		}
		if i == 0 && overlap {
			f |= 0x40
		}
		flags[i] = f
		px, py = p.x, p.y
	}
	out = append(out, flags...)
	px = 0
	for i, p := range pts {
		dx := p.x - px
		px = p.x
		switch f := flags[i]; {
		case f&0x02 != 0:
			if dx < 0 {
				dx = -dx
			}
			out = append(out, byte(dx))
		case f&0x10 == 0:
			out = binary.BigEndian.AppendUint16(out, uint16(int16(dx)))
		}
	}
	py = 0
	for i, p := range pts {
		dy := p.y - py
		py = p.y
		switch f := flags[i]; {
		case f&0x04 != 0:
			if dy < 0 {
				dy = -dy
			}
			out = append(out, byte(dy))
		case f&0x20 == 0:
			out = binary.BigEndian.AppendUint16(out, uint16(int16(dy)))
		}
	}
	return out
}
