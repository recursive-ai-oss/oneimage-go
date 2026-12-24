package jpx

import (
	"context"
	"sync/atomic"
)

// Codestream syntax (T.800 Annex A): the main header, tile-part headers and
// the parameters they set.

const (
	mSOC = 0xFF4F
	mSIZ = 0xFF51
	mCOD = 0xFF52
	mCOC = 0xFF53
	mRGN = 0xFF5E
	mQCD = 0xFF5C
	mQCC = 0xFF5D
	mPOC = 0xFF5F
	mTLM = 0xFF55
	mPLM = 0xFF57
	mPLT = 0xFF58
	mPPM = 0xFF60
	mPPT = 0xFF61
	mSOP = 0xFF91
	mEPH = 0xFF92
	mCRG = 0xFF63
	mCOM = 0xFF64
	mSOT = 0xFF90
	mSOD = 0xFF93
	mEOC = 0xFFD9
)

type compInfo struct {
	depth  int
	signed bool
	dx, dy int
}

type sizParams struct {
	x1, y1, x0, y0   int // Xsiz, Ysiz, XOsiz, YOsiz
	tw, th, tx0, ty0 int
	comps            []compInfo
	ntx, nty         int
}

// codParams is the coding style of one component (A.6.1, A.6.2).
type codParams struct {
	levels     int
	xcb, ycb   int // code-block size exponents
	style      int
	reversible bool
	ppx, ppy   [33]uint8 // precinct size exponents per resolution
}

// quantParams is A.6.4.
type quantParams struct {
	style int // 0 none, 1 derived, 2 expounded
	guard int
	exps  []int
	mants []int
}

type pocEntry struct {
	rs, cs, lye, re, ce, prog int
}

// style holds the default and per-component overrides of one header level.
type codingSet struct {
	hasCOD bool
	cod    codParams
	prog   int
	layers int
	mct    int
	sop    bool
	eph    bool
	coc    map[int]codParams
	hasQCD bool
	qcd    quantParams
	qcc    map[int]quantParams
	roi    map[int]int
	poc    []pocEntry
}

func newCodingSet() *codingSet {
	return &codingSet{coc: map[int]codParams{}, qcc: map[int]quantParams{}, roi: map[int]int{}}
}

// tilePart is one tile-part's packet data.
type tilePart struct {
	data []byte
	ppt  []byte // packed packet headers from PPT segments, in order
}

type tileInfo struct {
	set   *codingSet
	parts []tilePart
}

type codestream struct {
	siz      sizParams
	main     *codingSet
	tiles    map[int]*tileInfo
	order    []int // tile indexes in order of first appearance
	ppmParts [][]byte
	damaged  bool
	ctx      context.Context // from Options.Context; nil when none
	lim      Limits
	inputLen int
	// workLeft is what the coding passes of all tiles may still spend; see
	// Limits.MaxPassWork.
	workLeft atomic.Int64
	// walkLeft is what the packet progression and the packet headers of all
	// tiles may still spend, and structLeft the precincts, code-blocks and empty
	// resolutions
	// all tiles may still lay out. Both grow with the codestream's length, so
	// a short stream cannot ask for work that only a long one could feed.
	walkLeft, structLeft int64
	budgeted             bool
	// steps counts the turns of the progression loops, for tests.
	steps int64
}

// Work allowances beyond the per-byte rates: what any stream may spend.
const (
	passWorkBase  = 1 << 21
	walkBase      = 1 << 20
	walkPerByte   = 512
	structBase    = 1 << 16
	structPerByte = 8
)

// initBudgets sets the work allowances of one decode from the stream length.
func (cs *codestream) initBudgets() {
	cs.budgeted = true
	cs.workLeft.Store(passWorkBase + cs.lim.MaxPassWork*int64(cs.inputLen))
	cs.walkLeft = walkBase + walkPerByte*int64(cs.inputLen)
	cs.structLeft = structBase + structPerByte*int64(cs.inputLen)
}

func (cs *codestream) parse(b []byte, strict bool) error {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0x4F {
		return formatErr("missing SOC marker")
	}
	pos := 2
	cs.inputLen = len(b)
	cs.main = newCodingSet()
	cs.tiles = map[int]*tileInfo{}
	haveSIZ := false
	var ppmSegs = map[int][]byte{}
	// Main header.
	for {
		if pos+2 > len(b) {
			return formatErr("codestream ends in the main header")
		}
		m := be16(b[pos:])
		if m == mSOT {
			break
		}
		if m == mEOC {
			return formatErr("codestream has no tiles")
		}
		if m >= 0xFF30 && m <= 0xFF3F {
			// A.1.1: markers FF30 to FF3F are reserved and carry no segment.
			pos += 2
			continue
		}
		if pos+4 > len(b) {
			return formatErr("marker segment is cut short")
		}
		l := be16(b[pos+2:])
		if l < 2 || pos+2+l > len(b) {
			return formatErr("marker segment length is out of range")
		}
		seg := b[pos+4 : pos+2+l]
		switch m {
		case mSIZ:
			if haveSIZ {
				return formatErr("second SIZ marker")
			}
			if err := cs.parseSIZ(seg); err != nil {
				return err
			}
			haveSIZ = true
		case mCOD, mCOC, mQCD, mQCC, mRGN, mPOC:
			if !haveSIZ {
				return formatErr("marker before SIZ")
			}
			if err := cs.parseParam(m, seg, cs.main); err != nil {
				return err
			}
		case mPPM:
			if len(seg) < 1 {
				return formatErr("PPM segment is empty")
			}
			ppmSegs[int(seg[0])] = append(ppmSegs[int(seg[0])], seg[1:]...)
		}
		pos += 2 + l
	}
	if !haveSIZ || !cs.main.hasCOD || !cs.main.hasQCD {
		return formatErr("main header lacks SIZ, COD or QCD")
	}
	if len(ppmSegs) > 0 {
		var all []byte
		for z := 0; z < 256; z++ {
			all = append(all, ppmSegs[z]...)
		}
		// Each tile-part's packed headers are preceded by a 4-byte length.
		for len(all) >= 4 {
			n := int(be32(all))
			all = all[4:]
			if n > len(all) {
				n = len(all)
			}
			cs.ppmParts = append(cs.ppmParts, all[:n])
			all = all[n:]
		}
	}
	// Tile-parts.
	nparts := 0
	for pos+2 <= len(b) {
		m := be16(b[pos:])
		if m == mEOC {
			return nil
		}
		if m != mSOT {
			if strict {
				return formatErr("expected a tile-part")
			}
			cs.damaged = true
			return nil
		}
		nparts++
		if nparts > cs.lim.MaxTileParts {
			return limitErr("too many tile-parts")
		}
		if pos+12 > len(b) || be16(b[pos+2:]) != 10 {
			if strict {
				return formatErr("SOT marker is cut short")
			}
			cs.damaged = true
			return nil
		}
		tIdx := be16(b[pos+4:])
		psot := int(be32(b[pos+6:]))
		tpsot := int(b[pos+10])
		start := pos
		end := len(b)
		if psot != 0 {
			if psot < 14 || start+psot > len(b) {
				if strict {
					return formatErr("tile-part length is out of range")
				}
				cs.damaged = true
				psot = 0
			} else {
				end = start + psot
			}
		}
		if tIdx >= cs.siz.ntx*cs.siz.nty {
			return formatErr("tile index out of range")
		}
		t := cs.tiles[tIdx]
		if t == nil {
			t = &tileInfo{set: newCodingSet()}
			cs.tiles[tIdx] = t
			cs.order = append(cs.order, tIdx)
		}
		p := pos + 12
		var ppt = map[int][]byte{}
		for {
			if p+2 > end {
				return formatErr("tile-part header is cut short")
			}
			m := be16(b[p:])
			if m == mSOD {
				p += 2
				break
			}
			if m >= 0xFF30 && m <= 0xFF3F {
				p += 2
				continue
			}
			if p+4 > end {
				return formatErr("tile-part marker segment is cut short")
			}
			l := be16(b[p+2:])
			if l < 2 || p+2+l > end {
				return formatErr("tile-part marker segment length is out of range")
			}
			seg := b[p+4 : p+2+l]
			switch m {
			case mCOD, mCOC, mQCD, mQCC, mRGN, mPOC:
				if err := cs.parseParam(m, seg, t.set); err != nil {
					return err
				}
				if tpsot != 0 && m != mPOC {
					// Only the first tile-part may carry style changes.
				}
			case mPPT:
				if len(seg) < 1 {
					return formatErr("PPT segment is empty")
				}
				ppt[int(seg[0])] = append(ppt[int(seg[0])], seg[1:]...)
			}
			p += 2 + l
		}
		part := tilePart{data: b[p:end]}
		for z := 0; z < 256; z++ {
			part.ppt = append(part.ppt, ppt[z]...)
		}
		if len(cs.ppmParts) > 0 {
			idx := nparts - 1
			if idx < len(cs.ppmParts) {
				part.ppt = cs.ppmParts[idx]
			}
		}
		t.parts = append(t.parts, part)
		pos = end
	}
	if strict {
		return formatErr("codestream has no EOC marker")
	}
	return nil
}

func (cs *codestream) parseSIZ(b []byte) error {
	if len(b) < 38 {
		return formatErr("SIZ is too short")
	}
	s := &cs.siz
	s.x1, s.y1 = int(be32(b[2:])), int(be32(b[6:]))
	s.x0, s.y0 = int(be32(b[10:])), int(be32(b[14:]))
	s.tw, s.th = int(be32(b[18:])), int(be32(b[22:]))
	s.tx0, s.ty0 = int(be32(b[26:])), int(be32(b[30:]))
	n := be16(b[34:])
	if n < 1 {
		return formatErr("no components")
	}
	if n > cs.lim.MaxComponents {
		return limitErr("too many components")
	}
	if len(b) < 36+3*n {
		return formatErr("SIZ is too short for its components")
	}
	if s.x1 <= s.x0 || s.y1 <= s.y0 || s.tw <= 0 || s.th <= 0 || s.x0 < 0 || s.y0 < 0 || s.tx0 < 0 || s.ty0 < 0 ||
		s.x1 < 0 || s.y1 < 0 {
		return formatErr("invalid image or tile size")
	}
	if s.tx0 > s.x0 || s.ty0 > s.y0 || s.tx0+s.tw <= s.x0 || s.ty0+s.th <= s.y0 {
		return formatErr("tile grid does not cover the image origin")
	}
	if s.x1-s.x0 > cs.lim.MaxDimension || s.y1-s.y0 > cs.lim.MaxDimension {
		return limitErr("image is too large")
	}
	if int64(s.x1-s.x0)*int64(s.y1-s.y0) > cs.lim.MaxPixels {
		return limitErr("image has too many pixels")
	}
	s.ntx = (s.x1 - s.tx0 + s.tw - 1) / s.tw
	s.nty = (s.y1 - s.ty0 + s.th - 1) / s.th
	if int64(s.ntx)*int64(s.nty) > int64(cs.lim.MaxTiles) {
		return limitErr("too many tiles")
	}
	for i := 0; i < n; i++ {
		d := b[36+3*i]
		c := compInfo{depth: int(d&0x7F) + 1, signed: d&0x80 != 0, dx: int(b[37+3*i]), dy: int(b[38+3*i])}
		if c.dx == 0 || c.dy == 0 {
			return formatErr("component sampling is zero")
		}
		if c.depth > 16 {
			return unsupportedErr("more than 16 bits per sample")
		}
		s.comps = append(s.comps, c)
	}
	return nil
}

func (cs *codestream) compIndex(b []byte) (int, []byte, error) {
	if len(cs.siz.comps) < 257 {
		if len(b) < 1 {
			return 0, nil, formatErr("marker segment is too short")
		}
		return int(b[0]), b[1:], nil
	}
	if len(b) < 2 {
		return 0, nil, formatErr("marker segment is too short")
	}
	return be16(b), b[2:], nil
}

func parseSPcod(b []byte, precincts bool) (codParams, error) {
	var c codParams
	if len(b) < 5 {
		return c, formatErr("coding style is too short")
	}
	c.levels = int(b[0])
	if c.levels > 32 {
		return c, formatErr("too many decomposition levels")
	}
	c.xcb, c.ycb = int(b[1]&15)+2, int(b[2]&15)+2
	if c.xcb > 10 || c.ycb > 10 || c.xcb+c.ycb > 12 {
		return c, formatErr("code-block size out of range")
	}
	c.style = int(b[3])
	if c.style&0xC0 != 0 {
		return c, unsupportedErr("code-block style bits reserved by Part 1")
	}
	switch b[4] {
	case 0:
		c.reversible = false
	case 1:
		c.reversible = true
	default:
		return c, unsupportedErr("wavelet transform other than 9-7 and 5-3")
	}
	for r := 0; r <= c.levels; r++ {
		c.ppx[r], c.ppy[r] = 15, 15
	}
	if precincts {
		if len(b) < 5+c.levels+1 {
			return c, formatErr("precinct sizes are cut short")
		}
		for r := 0; r <= c.levels; r++ {
			v := b[5+r]
			c.ppx[r], c.ppy[r] = v&15, v>>4
			if r > 0 && (c.ppx[r] == 0 || c.ppy[r] == 0) {
				return c, formatErr("precinct size of zero")
			}
		}
	}
	return c, nil
}

func (cs *codestream) parseParam(m int, b []byte, set *codingSet) error {
	switch m {
	case mCOD:
		if len(b) < 5 {
			return formatErr("COD is too short")
		}
		scod := b[0]
		set.prog = int(b[1])
		set.layers = be16(b[2:])
		set.mct = int(b[4])
		set.sop, set.eph = scod&2 != 0, scod&4 != 0
		if set.prog > 4 {
			return formatErr("unknown progression order")
		}
		if set.layers < 1 {
			return formatErr("zero layers")
		}
		c, err := parseSPcod(b[5:], scod&1 != 0)
		if err != nil {
			return err
		}
		set.cod, set.hasCOD = c, true
	case mCOC:
		ci, rest, err := cs.compIndex(b)
		if err != nil {
			return err
		}
		if ci >= len(cs.siz.comps) || len(rest) < 1 {
			return formatErr("COC names a missing component")
		}
		c, err := parseSPcod(rest[1:], rest[0]&1 != 0)
		if err != nil {
			return err
		}
		set.coc[ci] = c
	case mQCD, mQCC:
		ci := -1
		rest := b
		if m == mQCC {
			var err error
			ci, rest, err = cs.compIndex(b)
			if err != nil {
				return err
			}
			if ci >= len(cs.siz.comps) {
				return formatErr("QCC names a missing component")
			}
		}
		if len(rest) < 1 {
			return formatErr("quantization marker is too short")
		}
		q := quantParams{style: int(rest[0] & 31), guard: int(rest[0] >> 5)}
		rest = rest[1:]
		switch q.style {
		case 0:
			for _, v := range rest {
				q.exps = append(q.exps, int(v>>3))
				q.mants = append(q.mants, 0)
			}
		case 1, 2:
			for len(rest) >= 2 {
				v := be16(rest)
				q.exps = append(q.exps, v>>11)
				q.mants = append(q.mants, v&0x7FF)
				rest = rest[2:]
			}
		default:
			return formatErr("unknown quantization style")
		}
		if len(q.exps) == 0 || (q.style == 1 && len(q.exps) < 1) {
			return formatErr("quantization marker has no values")
		}
		if m == mQCD {
			set.qcd, set.hasQCD = q, true
		} else {
			set.qcc[ci] = q
		}
	case mRGN:
		ci, rest, err := cs.compIndex(b)
		if err != nil {
			return err
		}
		if ci >= len(cs.siz.comps) || len(rest) < 2 {
			return formatErr("bad RGN marker")
		}
		if rest[1] > 37 {
			return formatErr("ROI shift is too large")
		}
		set.roi[ci] = int(rest[1])
	case mPOC:
		csz := 1
		if len(cs.siz.comps) >= 257 {
			csz = 2
		}
		esz := 5 + 2*csz
		for len(b) >= esz {
			var e pocEntry
			e.rs = int(b[0])
			if csz == 1 {
				e.cs = int(b[1])
			} else {
				e.cs = be16(b[1:])
			}
			e.lye = be16(b[1+csz:])
			e.re = int(b[3+csz])
			if csz == 1 {
				e.ce = int(b[4+csz])
			} else {
				e.ce = be16(b[4+csz:])
			}
			e.prog = int(b[4+2*csz])
			if e.ce == 0 {
				e.ce = 256 << (8 * (csz - 1)) // 0 means the maximum
			}
			if e.prog > 4 {
				return formatErr("unknown progression order in POC")
			}
			set.poc = append(set.poc, e)
			if len(set.poc) > cs.lim.MaxPOC {
				return limitErr("too many progression order changes")
			}
			b = b[esz:]
		}
	}
	return nil
}

// cancelled returns the context's error once it is done.
func (cs *codestream) cancelled() error {
	if cs.ctx == nil {
		return nil
	}
	return cs.ctx.Err()
}
