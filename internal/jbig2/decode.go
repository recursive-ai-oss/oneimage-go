// Package jbig2 decodes JBIG2 bilevel images (ITU-T T.88), the codec scanned
// PDF pages use.
//
// It is decode-only. Two entry points serve the two ways a stream is stored:
// [Decode] takes the embedded organisation a PDF /JBIG2Decode stream holds
// (segments only, no file header) with the optional /JBIG2Globals stream, and
// [DecodeFile] takes a standalone file in either of the sequential and
// random-access organisations. Both return a [Page] of raw bits, 1 = black.
//
// Everything T.88 defines for decoding is supported: generic regions (MMR and
// arithmetic, all four templates, adaptive pixels and typical prediction),
// refinement regions, symbol dictionaries (arithmetic and Huffman, with
// refinement and aggregate symbols, user tables and context retention), text
// regions (all corners, transposition, strips and combination operators),
// pattern dictionaries and halftone regions, page striping and pages of
// unknown height. Colour extensions are not part of what PDF uses and are
// skipped as extension segments.
//
// One thing is refused: a generic region that sets one of the upper four bits
// of its flags (bit 4 is the extended template with twelve adaptive pixels that
// Amendment 2 to T.88 added; bits 5 to 7 are reserved) fails with
// [ErrUnsupported]. The specification text this decoder was written from does
// not define what they mean, and a guess would paint wrong pages without notice.
//
// Entry points for a PDF /JBIG2Decode filter: [PageSize] gives the page size
// from the stream's page information segment for allocation and limit checks;
// [Decode] then returns the page, to which the PDF side applies /Decode and
// /ImageMask (the bits are raw JBIG2: 1 = black, rows padded to whole bytes).
// Pass the /JBIG2Globals stream as globals, nil when the image has none.
//
// Damaged data is an error ([ErrFormat]) rather than a partly painted page;
// a caller that wants a partial page can catch the error. Streams that ask for
// more than [Limits] allow fail with [ErrLimit] before the work is done.
package jbig2

// Decode decodes an embedded stream: the segments of globals (may be nil)
// followed by those of data.
func Decode(data, globals []byte, lim *Limits) (*Page, error) {
	d := newDecoder(lim, 0, true)
	var segs []*segment
	var err error
	if len(globals) > 0 {
		segs, err = readSegments(globals, &d.bd.lim, segs)
		if err != nil {
			return nil, err
		}
	}
	segs, err = readSegments(data, &d.bd.lim, segs)
	if err != nil {
		return nil, err
	}
	return d.run(segs)
}

// DecodeFile decodes page pageNumber (counting from 1) of a standalone file.
func DecodeFile(file []byte, pageNumber int, lim *Limits) (*Page, error) {
	d := newDecoder(lim, uint32(pageNumber), false)
	segs, err := readFileSegments(file, &d.bd.lim)
	if err != nil {
		return nil, err
	}
	return d.run(segs)
}

// PageSize reads the width and height from the page information segment of an
// embedded stream without decoding anything. A height of 0 means the page
// height is unknown until the stripes are decoded.
func PageSize(data, globals []byte, lim *Limits) (w, h int, err error) {
	l := DefaultLimits()
	if lim != nil {
		l = lim.withDefaults()
	}
	var segs []*segment
	if len(globals) > 0 {
		segs, _ = readSegments(globals, &l, segs)
	}
	segs, _ = readSegments(data, &l, segs)
	for _, s := range segs {
		if s.typ == segPageInfo && len(s.data) >= 8 {
			pw, ph := be32(s.data), be32(s.data[4:])
			if pw > uint32(l.MaxDimension) || (ph != unknownLength && ph > uint32(l.MaxDimension)) {
				return 0, 0, limitErr("page is too large")
			}
			if ph == unknownLength {
				ph = 0
			}
			return int(pw), int(ph), nil
		}
	}
	return 0, 0, formatErr("no page information segment")
}

type symbolDict struct {
	syms   []*bitmap
	gb, gr []uint8 // statistics retained for later dictionaries
}

type decoder struct {
	bd      budget
	pageNum uint32
	embed   bool

	dicts    map[uint32]*symbolDict
	patterns map[uint32]*patternDict
	tables   map[uint32]*huffTable
	regions  map[uint32]*bitmap
	page     *pageBuf
	done     bool
}

func newDecoder(lim *Limits, pageNum uint32, embedded bool) *decoder {
	l := DefaultLimits()
	if lim != nil {
		l = lim.withDefaults()
	}
	return &decoder{
		bd: budget{lim: l}, pageNum: pageNum, embed: embedded,
		dicts: map[uint32]*symbolDict{}, patterns: map[uint32]*patternDict{},
		tables: map[uint32]*huffTable{}, regions: map[uint32]*bitmap{},
	}
}

func (d *decoder) run(segs []*segment) (*Page, error) {
	for _, s := range segs {
		if d.done {
			break
		}
		if !d.embed && s.pageAssoc != 0 && s.pageAssoc != d.pageNum {
			continue
		}
		if err := d.bd.lim.cancelled(); err != nil {
			return nil, err
		}
		if err := d.segment(s); err != nil {
			return nil, err
		}
	}
	return d.finish()
}

func (d *decoder) finish() (*Page, error) {
	pg := d.page
	if pg == nil {
		return nil, formatErr("stream has no page information segment")
	}
	if pg.growable && pg.haveStripes {
		if pg.stripeEnd < pg.h {
			pg.h = pg.stripeEnd
			pg.bits = pg.bits[:pg.h*pg.stride]
		} else if err := pg.growTo(pg.stripeEnd, &d.bd.lim); err != nil {
			return nil, err
		}
	}
	if rem := pg.w & 7; rem != 0 {
		mask := byte(0xFF) << uint(8-rem)
		for y := 0; y < pg.h; y++ {
			pg.bits[y*pg.stride+pg.stride-1] &= mask
		}
	}
	return &Page{Width: pg.w, Height: pg.h, Stride: pg.stride, Data: pg.bits}, nil
}

type regionInfo struct {
	w, h, x, y int
	op         int
}

// parseRegionInfo reads the region segment information field (7.4.1).
func (d *decoder) parseRegionInfo(b []byte) (regionInfo, error) {
	if len(b) < 17 {
		return regionInfo{}, formatErr("region segment is cut short")
	}
	w, h := be32(b), be32(b[4:])
	x, y := int32(be32(b[8:])), int32(be32(b[12:]))
	if w > uint32(d.bd.lim.MaxDimension) || h > uint32(d.bd.lim.MaxDimension) {
		return regionInfo{}, limitErr("region is too large")
	}
	if int64(w)*int64(h) > d.bd.lim.MaxPagePixels {
		return regionInfo{}, limitErr("region is too large")
	}
	op := int(b[16] & 7)
	if op > 4 {
		return regionInfo{}, formatErr("bad region combination operator")
	}
	return regionInfo{w: int(w), h: int(h), x: int(x), y: int(y), op: op}, nil
}

// checkRatio refuses a region declaring far more pixels than its data could
// plausibly code.
func (d *decoder) checkRatio(ri regionInfo, dataLen int) error {
	if int64(ri.w)*int64(ri.h) > d.bd.lim.MaxPixelsPerByte*int64(dataLen+16) {
		return limitErr("region declares too many pixels for its data")
	}
	return nil
}

func (d *decoder) segment(s *segment) error {
	switch s.typ {
	case segSymbolDict:
		return d.symbolDict(s)
	case segIntermediateText, segImmText, segImmLosslessText:
		return d.textRegion(s)
	case segPatternDict:
		return d.patternDict(s)
	case segIntermediateHT, segImmHT, segImmLosslessHT:
		return d.halftoneRegion(s)
	case segIntermediateGen, segImmGen, segImmLosslessGen:
		return d.genericRegion(s)
	case segIntermediateRef, segImmRef, segImmLosslessRef:
		return d.refinementRegion(s)
	case segPageInfo:
		return d.pageInfo(s)
	case segEndOfStripe:
		if len(s.data) < 4 {
			return formatErr("end of stripe segment is cut short")
		}
		if d.page != nil {
			y := int64(be32(s.data)) + 1
			if y > int64(d.bd.lim.MaxDimension) {
				return limitErr("stripe ends beyond the page limit")
			}
			d.page.haveStripes = true
			d.page.stripeEnd = int(y)
			if d.page.growable {
				return d.page.growTo(int(y), &d.bd.lim)
			}
		}
	case segEndOfPage:
		if !d.embed {
			d.done = true
		}
	case segEndOfFile:
		// A globals stream may end with one; in an embedded stream it ends
		// nothing.
		if !d.embed {
			d.done = true
		}
	case segTables:
		t, err := parseCustomTable(s.data, d.bd.lim.MaxTableLines)
		if err != nil {
			return err
		}
		d.tables[s.num] = t
	}
	return nil
}

func (d *decoder) pageInfo(s *segment) error {
	if d.page != nil {
		if d.embed || !d.done {
			// A second page in an embedded stream replaces nothing: PDF
			// images hold one page, so later page information is ignored.
			return nil
		}
	}
	b := s.data
	if len(b) < 19 {
		return formatErr("page information segment is cut short")
	}
	w, h := be32(b), be32(b[4:])
	flags := b[16]
	striping := be16(b[17:])
	if w > uint32(d.bd.lim.MaxDimension) {
		return limitErr("page is too wide")
	}
	pg := &pageBuf{w: int(w), stride: (int(w) + 7) / 8, defPixel: flags >> 2 & 1}
	if h == unknownLength {
		pg.growable = true
		if striping&0x8000 == 0 {
			return formatErr("page of unknown height is not striped")
		}
	} else {
		if h > uint32(d.bd.lim.MaxDimension) || int64(w)*int64(h) > d.bd.lim.MaxPagePixels {
			return limitErr("page is too large")
		}
		pg.h = int(h)
		pg.bits = make([]byte, pg.stride*pg.h)
		if pg.defPixel != 0 {
			for i := range pg.bits {
				pg.bits[i] = 0xFF
			}
		}
	}
	d.page = pg
	return nil
}

// place draws a decoded immediate region on the page.
func (d *decoder) place(bm *bitmap, ri regionInfo) error {
	if d.page == nil {
		return formatErr("region before page information")
	}
	if d.page.growable {
		if err := d.page.growTo(ri.y+bm.h, &d.bd.lim); err != nil {
			return err
		}
	}
	d.page.compose(bm, ri.x, ri.y, ri.op)
	return nil
}

func (d *decoder) store(s *segment, bm *bitmap, ri regionInfo, intermediate bool) error {
	if intermediate {
		d.regions[s.num] = bm
		return nil
	}
	return d.place(bm, ri)
}

func isIntermediate(typ int) bool {
	return typ == segIntermediateText || typ == segIntermediateHT ||
		typ == segIntermediateGen || typ == segIntermediateRef
}

func (d *decoder) genericRegion(s *segment) error {
	ri, err := d.parseRegionInfo(s.data)
	if err != nil {
		return err
	}
	b := s.data[17:]
	if len(b) < 1 {
		return formatErr("generic region is cut short")
	}
	flags := b[0]
	mmr := flags&1 != 0
	p := &genericParams{template: int(flags >> 1 & 3), tpgd: flags&8 != 0}
	b = b[1:]
	if flags&16 != 0 {
		return unsupportedErr("extended generic region template")
	}
	// T.88 7.4.6.2: bits 5 to 7 are reserved and must be zero. A region that
	// sets one comes from an edition this decoder does not know, so it is
	// refused like the extended template rather than read by guesswork.
	if flags&0xe0 != 0 {
		return unsupportedErr("generic region sets a reserved flag bit")
	}
	if !mmr {
		n := 2
		if p.template == 0 {
			n = 8
		}
		if len(b) < n {
			return formatErr("generic region adaptive pixels are cut short")
		}
		for i := 0; i < n; i++ {
			p.at[i] = int8(b[i])
		}
		b = b[n:]
	}
	if s.unknownEnd {
		// The trailing row count says how many rows were coded.
		if len(b) < 4 {
			return formatErr("generic region is cut short")
		}
		rows := int(be32(b[len(b)-4:]))
		if rows < ri.h {
			ri.h = rows
		}
		b = b[:len(b)-4]
	}
	if err := d.checkRatio(ri, len(b)); err != nil {
		return err
	}
	var bm *bitmap
	if mmr {
		bm, _, err = d.bd.decodeMMR(b, ri.w, ri.h, false)
	} else {
		cx := make([]uint8, genericContexts(p.template))
		bm, err = d.bd.decodeGeneric(newMQ(b), cx, ri.w, ri.h, p, false)
	}
	if err != nil {
		return err
	}
	return d.store(s, bm, ri, isIntermediate(s.typ))
}

func (d *decoder) refinementRegion(s *segment) error {
	ri, err := d.parseRegionInfo(s.data)
	if err != nil {
		return err
	}
	b := s.data[17:]
	if len(b) < 1 {
		return formatErr("refinement region is cut short")
	}
	flags := b[0]
	rp := &refineParams{template: int(flags & 1), tpgr: flags&2 != 0}
	b = b[1:]
	if rp.template == 0 {
		if len(b) < 4 {
			return formatErr("refinement adaptive pixels are cut short")
		}
		for i := 0; i < 4; i++ {
			rp.at[i] = int8(b[i])
		}
		b = b[4:]
	}
	if err := d.checkRatio(ri, len(b)); err != nil {
		return err
	}
	var ref *bitmap
	dx, dy := 0, 0
	var refSeg uint32
	found := false
	for _, r := range s.refs {
		if _, ok := d.regions[r]; ok {
			refSeg, found = r, true
			break
		}
	}
	if found {
		ref = d.regions[refSeg]
		delete(d.regions, refSeg)
		if ref.w != ri.w || ref.h != ri.h {
			return formatErr("refinement region differs in size from its reference")
		}
	} else {
		if d.page == nil {
			return formatErr("refinement region before page information")
		}
		ref, err = d.page.extract(&d.bd, ri.x, ri.y, ri.w, ri.h)
		if err != nil {
			return err
		}
	}
	cx := make([]uint8, 1<<13)
	bm, err := d.bd.decodeRefinement(newMQ(b), cx, ri.w, ri.h, ref, dx, dy, rp)
	if err != nil {
		return err
	}
	return d.store(s, bm, ri, isIntermediate(s.typ))
}

// dictsAndTables splits the segments a segment refers to into the symbols of
// its dictionaries and its user tables, in reference order.
func (d *decoder) dictsAndTables(s *segment) (syms []*bitmap, tables []*huffTable, last *symbolDict, err error) {
	for _, r := range s.refs {
		if sd, ok := d.dicts[r]; ok {
			if len(syms)+len(sd.syms) > d.bd.lim.MaxSymbols {
				return nil, nil, nil, limitErr("too many imported symbols")
			}
			if err := d.bd.count(len(sd.syms)); err != nil {
				return nil, nil, nil, err
			}
			syms = append(syms, sd.syms...)
			last = sd
		} else if t, ok := d.tables[r]; ok {
			tables = append(tables, t)
		}
	}
	return
}

// tableChooser hands out user tables in reference order.
type tableChooser struct {
	tabs []*huffTable
	err  error
}

func (c *tableChooser) user() *huffTable {
	if len(c.tabs) == 0 {
		c.err = formatErr("segment selects more user tables than it refers to")
		return standardTable(1)
	}
	t := c.tabs[0]
	c.tabs = c.tabs[1:]
	return t
}

func (d *decoder) symbolDict(s *segment) error {
	b := s.data
	if len(b) < 2 {
		return formatErr("symbol dictionary is cut short")
	}
	flags := be16(b)
	b = b[2:]
	p := &dictParams{huff: flags&1 != 0, refAgg: flags&2 != 0}
	ctxUsed, ctxRetain := flags&0x100 != 0, flags&0x200 != 0
	p.template = int(flags >> 10 & 3)
	p.rTemplate = int(flags >> 12 & 1)
	if !p.huff {
		n := 2
		if p.template == 0 {
			n = 8
		}
		if len(b) < n {
			return formatErr("symbol dictionary adaptive pixels are cut short")
		}
		for i := 0; i < n; i++ {
			p.at[i] = int8(b[i])
		}
		b = b[n:]
	}
	if p.refAgg && p.rTemplate == 0 {
		if len(b) < 4 {
			return formatErr("symbol dictionary refinement pixels are cut short")
		}
		for i := 0; i < 4; i++ {
			p.rAT[i] = int8(b[i])
		}
		b = b[4:]
	}
	if len(b) < 8 {
		return formatErr("symbol dictionary is cut short")
	}
	numEx, numNew := be32(b), be32(b[4:])
	b = b[8:]
	if numNew > uint32(d.bd.lim.MaxSymbols) || numEx > uint32(d.bd.lim.MaxSymbols) {
		return limitErr("symbol dictionary declares too many symbols")
	}
	p.numEx, p.numNew = int(numEx), int(numNew)
	in, tabs, last, err := d.dictsAndTables(s)
	if err != nil {
		return err
	}
	if len(in)+p.numNew > d.bd.lim.MaxSymbols {
		return limitErr("symbol dictionary declares too many symbols")
	}
	p.inSyms = in
	if p.huff {
		c := &tableChooser{tabs: tabs}
		switch flags >> 2 & 3 {
		case 0:
			p.tDH = standardTable(4)
		case 1:
			p.tDH = standardTable(5)
		case 3:
			p.tDH = c.user()
		default:
			return formatErr("bad height table selection")
		}
		switch flags >> 4 & 3 {
		case 0:
			p.tDW = standardTable(2)
		case 1:
			p.tDW = standardTable(3)
		case 3:
			p.tDW = c.user()
		default:
			return formatErr("bad width table selection")
		}
		p.tBMSIZE = standardTable(1)
		if flags&0x40 != 0 {
			p.tBMSIZE = c.user()
		}
		p.tAGGINST = standardTable(1)
		if flags&0x80 != 0 {
			p.tAGGINST = c.user()
		}
		if c.err != nil {
			return c.err
		}
	}
	ac := newArithCtx()
	if ctxUsed {
		if last == nil || last.gb == nil && last.gr == nil {
			return formatErr("symbol dictionary reuses statistics that were not retained")
		}
		ac.gb = append([]uint8(nil), last.gb...)
		ac.gr = append([]uint8(nil), last.gr...)
		if len(ac.gb) == 0 {
			ac.gb = nil
		}
		if len(ac.gr) == 0 {
			ac.gr = nil
		}
	}
	syms, err := d.bd.decodeSymbolDict(p, b, ac)
	if err != nil {
		return err
	}
	sd := &symbolDict{syms: syms}
	if ctxRetain {
		sd.gb, sd.gr = ac.gb, ac.gr
	}
	d.dicts[s.num] = sd
	return nil
}

func (d *decoder) textRegion(s *segment) error {
	ri, err := d.parseRegionInfo(s.data)
	if err != nil {
		return err
	}
	b := s.data[17:]
	if len(b) < 2 {
		return formatErr("text region is cut short")
	}
	flags := be16(b)
	b = b[2:]
	p := &textParams{
		huff: flags&1 != 0, refine: flags&2 != 0, w: ri.w, h: ri.h,
		logStrips: int(flags >> 2 & 3), refCorner: int(flags >> 4 & 3),
		transposed: flags&0x40 != 0, combOp: int(flags >> 7 & 3), defPixel: byte(flags >> 9 & 1),
		rTemplate: int(flags >> 15 & 1),
	}
	ds := int(flags >> 10 & 31)
	if ds > 15 {
		ds -= 32
	}
	p.dsOffset = ds
	var hflags uint32
	if p.huff {
		if len(b) < 2 {
			return formatErr("text region is cut short")
		}
		hflags = be16(b)
		b = b[2:]
	}
	if p.refine && p.rTemplate == 0 {
		if len(b) < 4 {
			return formatErr("text region refinement pixels are cut short")
		}
		for i := 0; i < 4; i++ {
			p.rAT[i] = int8(b[i])
		}
		b = b[4:]
	}
	if len(b) < 4 {
		return formatErr("text region is cut short")
	}
	p.numInstances = int64(be32(b))
	b = b[4:]
	if err := d.checkRatio(ri, len(b)); err != nil {
		return err
	}
	syms, tabs, _, err := d.dictsAndTables(s)
	if err != nil {
		return err
	}
	p.syms = syms
	td := &textDecoder{ac: newArithCtx()}
	if p.huff {
		c := &tableChooser{tabs: tabs}
		sel := func(v uint32, std ...int) *huffTable {
			if v == 3 {
				return c.user()
			}
			if int(v) >= len(std) {
				c.err = formatErr("bad table selection")
				return standardTable(1)
			}
			return standardTable(std[v])
		}
		p.tFS = sel(hflags&3, 6, 7)
		p.tDS = sel(hflags>>2&3, 8, 9, 10)
		p.tDT = sel(hflags>>4&3, 11, 12, 13)
		p.tRDW = sel(hflags>>6&3, 14, 15)
		p.tRDH = sel(hflags>>8&3, 14, 15)
		p.tRDX = sel(hflags>>10&3, 14, 15)
		p.tRDY = sel(hflags>>12&3, 14, 15)
		p.tRSIZE = standardTable(1)
		if hflags>>14&1 != 0 {
			p.tRSIZE = c.user()
		}
		if c.err != nil {
			return c.err
		}
		hr := &bitReader{data: b}
		p.symCodes, err = readSymbolCodes(hr, len(syms))
		if err != nil {
			return err
		}
		td.hr = hr
	} else {
		p.codeLen = ceilLog2(len(syms))
		td.ac.ensureIAID(p.codeLen)
		td.mq = newMQ(b)
	}
	bm, err := d.bd.decodeText(p, td)
	if err != nil {
		return err
	}
	return d.store(s, bm, ri, isIntermediate(s.typ))
}

// readSymbolCodes decodes the symbol ID Huffman table of a text region
// (7.4.3.1.7).
func readSymbolCodes(hr *bitReader, numSyms int) (*huffTable, error) {
	runLines := make([]huffLine, 35)
	for i := range runLines {
		runLines[i] = huffLine{low: int64(i), prefLen: uint8(hr.bits(4))}
	}
	if hr.over {
		return nil, formatErr("symbol ID table is cut short")
	}
	runTab := newHuffTable(runLines)
	lens := make([]uint8, 0, numSyms)
	for len(lens) < numSyms {
		v, _, ok := runTab.decode(hr)
		if !ok {
			return nil, formatErr("bad symbol ID run code")
		}
		switch {
		case v < 32:
			lens = append(lens, uint8(v))
		case v == 32:
			if len(lens) == 0 {
				return nil, formatErr("symbol ID run repeats a missing length")
			}
			n := int(hr.bits(2)) + 3
			prev := lens[len(lens)-1]
			for ; n > 0 && len(lens) < numSyms; n-- {
				lens = append(lens, prev)
			}
		case v == 33:
			n := int(hr.bits(3)) + 3
			for ; n > 0 && len(lens) < numSyms; n-- {
				lens = append(lens, 0)
			}
		default:
			n := int(hr.bits(7)) + 11
			for ; n > 0 && len(lens) < numSyms; n-- {
				lens = append(lens, 0)
			}
		}
		if hr.over {
			return nil, formatErr("symbol ID table is cut short")
		}
	}
	hr.align()
	lines := make([]huffLine, numSyms)
	for i, l := range lens {
		lines[i] = huffLine{low: int64(i), prefLen: l}
	}
	return newHuffTable(lines), nil
}

func (d *decoder) patternDict(s *segment) error {
	b := s.data
	if len(b) < 7 {
		return formatErr("pattern dictionary is cut short")
	}
	flags := b[0]
	pd, err := d.bd.decodePatternDict(b[7:], flags&1 != 0, int(flags>>1&3), int(b[1]), int(b[2]), be32(b[3:]))
	if err != nil {
		return err
	}
	d.patterns[s.num] = pd
	return nil
}

func (d *decoder) halftoneRegion(s *segment) error {
	ri, err := d.parseRegionInfo(s.data)
	if err != nil {
		return err
	}
	b := s.data[17:]
	if len(b) < 21 {
		return formatErr("halftone region is cut short")
	}
	flags := b[0]
	p := &halftoneParams{
		w: ri.w, h: ri.h, mmr: flags&1 != 0, template: int(flags >> 1 & 3), enableSkip: flags&8 != 0,
		combOp: int(flags >> 4 & 7), defPixel: flags >> 7,
		gx: int64(int32(be32(b[9:]))), gy: int64(int32(be32(b[13:]))),
		rx: int64(be16(b[17:])), ry: int64(be16(b[19:])),
	}
	gw, gh := be32(b[1:]), be32(b[5:])
	if gw > 1<<24 || gh > 1<<24 {
		return limitErr("halftone grid is too large")
	}
	p.gw, p.gh = int(gw), int(gh)
	if p.combOp > 4 {
		return formatErr("bad halftone combination operator")
	}
	b = b[21:]
	if err := d.checkRatio(ri, len(b)); err != nil {
		return err
	}
	for _, r := range s.refs {
		if pd, ok := d.patterns[r]; ok {
			p.pats = pd
		}
	}
	if p.pats == nil {
		return formatErr("halftone region refers to no pattern dictionary")
	}
	bm, err := d.bd.decodeHalftone(b, p)
	if err != nil {
		return err
	}
	return d.store(s, bm, ri, isIntermediate(s.typ))
}
