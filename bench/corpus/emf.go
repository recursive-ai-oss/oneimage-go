package corpus

import "encoding/binary"

// EMFDrawing builds an EMF of n drawing records (filled rectangles, ellipses
// and line segments with a pen) in a 1000 x 750 logical frame.
func EMFDrawing(n int) []byte {
	le := binary.LittleEndian
	rec := func(typ uint32, body ...uint32) []byte {
		b := make([]byte, 8+4*len(body))
		le.PutUint32(b, typ)
		le.PutUint32(b[4:], uint32(len(b)))
		for i, v := range body {
			le.PutUint32(b[8+4*i:], v)
		}
		return b
	}
	var recs [][]byte
	for i := 0; i < 8; i++ {
		recs = append(recs,
			rec(39, uint32(1+i), 0, uint32(i*30)|uint32(255-i*20)<<8|uint32(90+i*10)<<16, 0), // CREATEBRUSHINDIRECT
			rec(38, uint32(9+i), 0, uint32(1+i%3), 0, uint32(i*20)<<8|0xff),                  // CREATEPEN: solid
		)
	}
	for i := 0; i < n; i++ {
		x, y := uint32(i*53%900), uint32(i*97%650)
		recs = append(recs, rec(37, uint32(1+i%8)), rec(37, uint32(9+i%8)))
		switch i % 3 {
		case 0:
			recs = append(recs, rec(43, x, y, x+40+uint32(i%50), y+30))
		case 1:
			recs = append(recs, rec(42, x, y, x+60, y+40+uint32(i%30)))
		default:
			recs = append(recs, rec(27, x, y), rec(54, x+80, y+50), rec(54, x+10, y+90))
		}
	}
	recs = append(recs, rec(14, 0, 16, 20))
	hdr := make([]byte, 88)
	le.PutUint32(hdr, 1)
	le.PutUint32(hdr[4:], 88)
	le.PutUint32(hdr[16:], 999)
	le.PutUint32(hdr[20:], 749)
	le.PutUint32(hdr[32:], 9990)
	le.PutUint32(hdr[36:], 7490)
	le.PutUint32(hdr[40:], 0x464D4520)
	le.PutUint32(hdr[44:], 0x10000)
	total := 88
	for _, r := range recs {
		total += len(r)
	}
	le.PutUint32(hdr[48:], uint32(total))
	le.PutUint32(hdr[52:], uint32(len(recs)+1))
	le.PutUint16(hdr[56:], 20)
	le.PutUint32(hdr[72:], 1024)
	le.PutUint32(hdr[76:], 768)
	le.PutUint32(hdr[80:], 320)
	le.PutUint32(hdr[84:], 240)
	out := hdr
	for _, r := range recs {
		out = append(out, r...)
	}
	return out
}
