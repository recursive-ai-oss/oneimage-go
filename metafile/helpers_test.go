package metafile

import (
	"encoding/binary"
)

// testEMF assembles a small enhanced metafile: a header for a bounds box,
// a solid red brush selected, a rectangle filling the box and the end record.
// extra records (already encoded, 4-byte aligned) go before the end record.
func testEMF(w, h int32, extra ...[]byte) []byte {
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
	recs = append(recs,
		rec(39, 1, 0, 0x0000ff, 0), // CREATEBRUSHINDIRECT: handle 1, solid, red (COLORREF is BGR)
		rec(37, 1),                 // SELECTOBJECT 1
		rec(43, 0, 0, uint32(w), uint32(h)),
	)
	recs = append(recs, extra...)
	recs = append(recs, rec(14, 0, 16, 20)) // EOF
	hdr := make([]byte, 88)
	le.PutUint32(hdr, 1)
	le.PutUint32(hdr[4:], 88)
	// Bounds and frame (0.01 mm): the same box.
	le.PutUint32(hdr[8:], 0)
	le.PutUint32(hdr[12:], 0)
	le.PutUint32(hdr[16:], uint32(w-1))
	le.PutUint32(hdr[20:], uint32(h-1))
	le.PutUint32(hdr[24:], 0)
	le.PutUint32(hdr[28:], 0)
	le.PutUint32(hdr[32:], uint32(w*10))
	le.PutUint32(hdr[36:], uint32(h*10))
	le.PutUint32(hdr[40:], 0x464D4520) // " EMF"
	le.PutUint32(hdr[44:], 0x10000)
	total := 88
	for _, r := range recs {
		total += len(r)
	}
	le.PutUint32(hdr[48:], uint32(total))
	le.PutUint32(hdr[52:], uint32(len(recs)+1))
	le.PutUint16(hdr[56:], 2) // handles
	// nDescription, offDescription, nPalEntries stay zero.
	le.PutUint32(hdr[72:], 1024) // device pixels
	le.PutUint32(hdr[76:], 768)
	le.PutUint32(hdr[80:], 320) // device millimetres
	le.PutUint32(hdr[84:], 240)
	out := hdr
	for _, r := range recs {
		out = append(out, r...)
	}
	return out
}

// testWMFEmbedding wraps an EMF in a placeable WMF whose only records are
// META_ESCAPE records of the ENHANCED_METAFILE kind ([MS-WMF] 2.3.6.25),
// chunk bytes of the EMF in each, followed by META_EOF.
func testWMFEmbedding(emf []byte, chunk int) []byte {
	le := binary.LittleEndian
	var recs []byte
	count := (len(emf) + chunk - 1) / chunk
	for off := 0; off < len(emf); off += chunk {
		part := emf[off:min(off+chunk, len(emf))]
		size := 6 + 2 + 2 + 34 + len(part) // header, escape function, byte count, data
		if size%2 == 1 {
			size++
		}
		r := make([]byte, size)
		le.PutUint32(r, uint32(size/2))
		le.PutUint16(r[4:], 0x0626)                          // META_ESCAPE
		le.PutUint16(r[6:], 0x000F)                          // META_ESCAPE_ENHANCED_METAFILE
		le.PutUint16(r[8:], uint16(34+len(part)))            // ByteCount
		le.PutUint32(r[10:], 0x43464D57)                     // CommentIdentifier
		le.PutUint32(r[14:], 1)                              // CommentType
		le.PutUint32(r[18:], 0x10000)                        // Version
		le.PutUint16(r[22:], 0)                              // Checksum (not checked)
		le.PutUint32(r[24:], 0)                              // Flags
		le.PutUint32(r[28:], uint32(count))                  // CommentRecordCount
		le.PutUint32(r[32:], uint32(len(part)))              // CurrentRecordSize
		le.PutUint32(r[36:], uint32(len(emf)-off-len(part))) // RemainingBytes
		le.PutUint32(r[40:], uint32(len(emf)))               // EnhancedMetafileDataSize
		copy(r[44:], part)
		recs = append(recs, r...)
	}
	eof := []byte{3, 0, 0, 0, 0, 0}
	recs = append(recs, eof...)
	hdr := make([]byte, 18)
	le.PutUint16(hdr, 1) // memory metafile
	le.PutUint16(hdr[2:], 9)
	le.PutUint16(hdr[4:], 0x0300)
	le.PutUint32(hdr[6:], uint32((18+len(recs))/2))
	le.PutUint32(hdr[12:], uint32(len(recs)/2)) // MaxRecord: a bound is enough here
	pl := make([]byte, 22)
	le.PutUint32(pl, 0x9AC6CDD7)
	le.PutUint16(pl[10:], 100)
	le.PutUint16(pl[12:], 100)
	le.PutUint16(pl[14:], 96)
	var cs uint16
	for i := 0; i < 20; i += 2 {
		cs ^= le.Uint16(pl[i:])
	}
	le.PutUint16(pl[20:], cs)
	out := append(pl, hdr...)
	return append(out, recs...)
}
