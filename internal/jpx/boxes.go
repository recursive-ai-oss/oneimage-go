package jpx

// The JP2 file format (T.800 Annex I): boxes around a codestream.

type jp2Info struct {
	codestream []byte
	enumCS     int // 0 when unspecified
	icc        []byte
	hasColr    bool
	palette    *palette
	cmap       []cmapEntry
	cdef       []cdefEntry
}

type palette struct {
	entries int
	cols    int
	depths  []int
	signed  []bool
	values  []int32 // entries x cols
}

type cmapEntry struct {
	comp, mtyp, pcol int
}

type cdefEntry struct {
	chan_, typ, assoc int
}

const (
	boxJP2C = 0x6A703263
	boxJP2H = 0x6A703268
	boxCOLR = 0x636F6C72
	boxPCLR = 0x70636C72
	boxCMAP = 0x636D6170
	boxCDEF = 0x63646566
	boxJP   = 0x6A502020
)

// nextBox reads the box at b[pos:] and returns its type, content and the
// position after it.
func nextBox(b []byte, pos int) (typ uint32, content []byte, next int, err error) {
	if pos+8 > len(b) {
		return 0, nil, 0, formatErr("box header is cut short")
	}
	l := uint64(be32(b[pos:]))
	typ = be32(b[pos+4:])
	hdr := 8
	if l == 1 {
		if pos+16 > len(b) {
			return 0, nil, 0, formatErr("box header is cut short")
		}
		l = uint64(be32(b[pos+8:]))<<32 | uint64(be32(b[pos+12:]))
		hdr = 16
	} else if l == 0 {
		l = uint64(len(b) - pos)
	}
	if l < uint64(hdr) || uint64(pos)+l > uint64(len(b)) {
		// A codestream box may be cut short; keep what is there.
		if typ == boxJP2C && l >= uint64(hdr) {
			return typ, b[pos+hdr:], len(b), nil
		}
		return 0, nil, 0, formatErr("box length is out of range")
	}
	return typ, b[pos+hdr : pos+int(l)], pos + int(l), nil
}

// parseJP2 finds the codestream and the colour boxes. A raw codestream
// (starting with SOC) is accepted as it is.
func parseJP2(b []byte, lim *Limits) (*jp2Info, error) {
	info := &jp2Info{}
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0x4F {
		info.codestream = b
		return info, nil
	}
	pos := 0
	boxes := 0
	for pos < len(b) {
		boxes++
		if boxes > 4096 {
			return nil, limitErr("too many boxes")
		}
		typ, content, next, err := nextBox(b, pos)
		if err != nil {
			if info.codestream != nil {
				break
			}
			return nil, err
		}
		switch typ {
		case boxJP2H:
			if err := parseJP2H(content, info, lim); err != nil {
				return nil, err
			}
		case boxJP2C:
			if info.codestream == nil {
				info.codestream = content
			}
		}
		pos = next
	}
	if info.codestream == nil {
		return nil, formatErr("no codestream box")
	}
	return info, nil
}

func parseJP2H(b []byte, info *jp2Info, lim *Limits) error {
	pos := 0
	boxes := 0
	for pos < len(b) {
		boxes++
		if boxes > 4096 {
			return limitErr("too many boxes")
		}
		typ, c, next, err := nextBox(b, pos)
		if err != nil {
			return err
		}
		pos = next
		switch typ {
		case boxCOLR:
			if info.hasColr || len(c) < 3 {
				continue // the first colour specification wins
			}
			switch c[0] {
			case 1:
				if len(c) >= 7 {
					info.enumCS = int(be32(c[3:]))
					info.hasColr = true
				}
			case 2:
				info.icc = c[3:]
				info.hasColr = true
			}
		case boxPCLR:
			if len(c) < 3 {
				return formatErr("palette box is cut short")
			}
			ne, npc := be16(c), int(c[2])
			if ne < 1 || ne > 1024 || npc < 1 || len(c) < 3+npc {
				return formatErr("bad palette dimensions")
			}
			p := &palette{entries: ne, cols: npc}
			off := 3
			for i := 0; i < npc; i++ {
				p.depths = append(p.depths, int(c[off+i]&0x7F)+1)
				p.signed = append(p.signed, c[off+i]&0x80 != 0)
			}
			off += npc
			p.values = make([]int32, 0, ne*npc)
			for e := 0; e < ne; e++ {
				for i := 0; i < npc; i++ {
					nb := (p.depths[i] + 7) / 8
					if off+nb > len(c) {
						return formatErr("palette is cut short")
					}
					var v int32
					for k := 0; k < nb; k++ {
						v = v<<8 | int32(c[off+k])
					}
					off += nb
					p.values = append(p.values, v)
				}
			}
			info.palette = p
		case boxCMAP:
			for i := 0; i+4 <= len(c) && len(info.cmap) < lim.MaxComponents; i += 4 {
				info.cmap = append(info.cmap, cmapEntry{comp: be16(c[i:]), mtyp: int(c[i+2]), pcol: int(c[i+3])})
			}
		case boxCDEF:
			if len(c) < 2 {
				continue
			}
			n := be16(c)
			for i := 0; i < n && 2+6*i+6 <= len(c) && len(info.cdef) < lim.MaxComponents; i++ {
				o := 2 + 6*i
				info.cdef = append(info.cdef, cdefEntry{chan_: be16(c[o:]), typ: be16(c[o+2:]), assoc: be16(c[o+4:])})
			}
		}
	}
	return nil
}
