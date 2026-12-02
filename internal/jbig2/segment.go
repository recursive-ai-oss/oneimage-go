package jbig2

// Segment headers (7.2) and the two standalone file organisations (Annex D).

const (
	segSymbolDict       = 0
	segIntermediateText = 4
	segImmText          = 6
	segImmLosslessText  = 7
	segPatternDict      = 16
	segIntermediateHT   = 20
	segImmHT            = 22
	segImmLosslessHT    = 23
	segIntermediateGen  = 36
	segImmGen           = 38
	segImmLosslessGen   = 39
	segIntermediateRef  = 40
	segImmRef           = 42
	segImmLosslessRef   = 43
	segPageInfo         = 48
	segEndOfPage        = 49
	segEndOfStripe      = 50
	segEndOfFile        = 51
	segProfiles         = 52
	segTables           = 53
	segExtension        = 62
)

type segment struct {
	num        uint32
	typ        int
	pageAssoc  uint32
	refs       []uint32
	dataLen    uint32 // 0xFFFFFFFF when unknown
	unknownEnd bool   // the length was found through the end marker
	data       []byte
}

const unknownLength = 0xFFFFFFFF

// parseSegmentHeader reads the header at b[pos:] and returns the segment
// (without data) and the position after the header.
func parseSegmentHeader(b []byte, pos int, lim *Limits) (*segment, int, error) {
	need := func(n int) error {
		if pos+n > len(b) {
			return formatErr("segment header is cut short")
		}
		return nil
	}
	if err := need(6); err != nil {
		return nil, 0, err
	}
	s := &segment{num: be32(b[pos:])}
	flags := b[pos+4]
	s.typ = int(flags & 0x3F)
	bigPage := flags&0x40 != 0
	pos += 5
	cnt := int(b[pos] >> 5)
	var retainBytes int
	if cnt == 7 {
		if err := need(4); err != nil {
			return nil, 0, err
		}
		cnt = int(be32(b[pos:]) & 0x1FFFFFFF)
		if cnt > lim.MaxReferred {
			return nil, 0, limitErr("segment refers to too many segments")
		}
		retainBytes = 4 + (cnt+8)/8
	} else if cnt > 4 {
		return nil, 0, formatErr("bad referred-to segment count")
	} else {
		retainBytes = 1
	}
	if err := need(retainBytes); err != nil {
		return nil, 0, err
	}
	pos += retainBytes
	size := 1
	if s.num > 65536 {
		size = 4
	} else if s.num > 256 {
		size = 2
	}
	if err := need(cnt * size); err != nil {
		return nil, 0, err
	}
	s.refs = make([]uint32, cnt)
	for i := range s.refs {
		switch size {
		case 1:
			s.refs[i] = uint32(b[pos])
		case 2:
			s.refs[i] = be16(b[pos:])
		default:
			s.refs[i] = be32(b[pos:])
		}
		pos += size
		if s.refs[i] >= s.num {
			return nil, 0, formatErr("segment refers to a later segment")
		}
	}
	pa := 1
	if bigPage {
		pa = 4
	}
	if err := need(pa + 4); err != nil {
		return nil, 0, err
	}
	if bigPage {
		s.pageAssoc = be32(b[pos:])
	} else {
		s.pageAssoc = uint32(b[pos])
	}
	pos += pa
	s.dataLen = be32(b[pos:])
	pos += 4
	return s, pos, nil
}

// unknownLengthEnd finds the end of an immediate generic region segment whose
// length is unknown (7.2.7): the data ends with a two-byte marker (0x00 0x00
// for MMR, 0xFF 0xAC for arithmetic coding) and a four-byte row count. It
// returns the data length including both.
func unknownLengthEnd(data []byte) (int, error) {
	if len(data) < 18 {
		return 0, formatErr("generic region is cut short")
	}
	mmr := data[17]&1 != 0
	m0, m1 := byte(0xFF), byte(0xAC)
	if mmr {
		m0, m1 = 0, 0
	}
	for i := 18; i+6 <= len(data); i++ {
		if data[i] == m0 && data[i+1] == m1 {
			return i + 6, nil
		}
	}
	return 0, formatErr("generic region has no end marker")
}

// readSegments splits an embedded stream (segment header then data, back to
// back) into segments.
func readSegments(b []byte, lim *Limits, out []*segment) ([]*segment, error) {
	pos := 0
	for pos < len(b) {
		s, p, err := parseSegmentHeader(b, pos, lim)
		if err != nil {
			return out, err
		}
		n := int64(s.dataLen)
		if s.dataLen == unknownLength {
			if s.typ != segImmGen && s.typ != segImmLosslessGen {
				return out, formatErr("unknown data length on a segment that cannot have one")
			}
			l, err := unknownLengthEnd(b[p:])
			if err != nil {
				return out, err
			}
			n = int64(l)
			s.dataLen = uint32(l)
			s.unknownEnd = true
		}
		if int64(p)+n > int64(len(b)) {
			return out, formatErr("segment data is cut short")
		}
		s.data = b[p : p+int(n)]
		pos = p + int(n)
		if len(out) >= lim.MaxSegments {
			return out, limitErr("too many segments")
		}
		out = append(out, s)
	}
	return out, nil
}

var fileID = []byte{0x97, 0x4A, 0x42, 0x32, 0x0D, 0x0A, 0x1A, 0x0A}

// readFileSegments splits a standalone file (Annex D) into segments.
func readFileSegments(b []byte, lim *Limits) ([]*segment, error) {
	if len(b) < 9 || string(b[:8]) != string(fileID) {
		return nil, formatErr("not a JBIG2 file")
	}
	flags := b[8]
	pos := 9
	if flags&2 == 0 {
		if len(b) < 13 {
			return nil, formatErr("file header is cut short")
		}
		pos = 13
	}
	if flags&1 != 0 {
		return readSegments(b[pos:], lim, nil)
	}
	// Random access: every header first, then the data in the same order.
	var segs []*segment
	for {
		s, p, err := parseSegmentHeader(b, pos, lim)
		if err != nil {
			return nil, err
		}
		pos = p
		if len(segs) >= lim.MaxSegments {
			return nil, limitErr("too many segments")
		}
		segs = append(segs, s)
		if s.typ == segEndOfFile {
			break
		}
	}
	for _, s := range segs {
		n := int64(s.dataLen)
		if s.dataLen == unknownLength {
			l, err := unknownLengthEnd(b[pos:])
			if err != nil {
				return nil, err
			}
			n = int64(l)
			s.unknownEnd = true
		}
		if int64(pos)+n > int64(len(b)) {
			return nil, formatErr("segment data is cut short")
		}
		s.data = b[pos : pos+int(n)]
		pos += int(n)
	}
	return segs, nil
}
