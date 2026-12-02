package vp8

// Prediction modes of a macroblock (section 11.2) and of a 4x4 subblock.
const (
	dcPred = iota
	vPred
	hPred
	tmPred
	bPred
)

const (
	bDC = iota
	bTM
	bVE
	bHE
	bLD
	bRD
	bVR
	bVL
	bHD
	bHU
)

var (
	kfYModeTree  = [...]int8{-bPred, 2, 4, 6, -dcPred, -vPred, -hPred, -tmPred}
	kfYModeProbs = [...]uint8{145, 156, 163, 128}
	uvModeTree   = [...]int8{-dcPred, 2, -vPred, 4, -hPred, -tmPred}
	kfUVProbs    = [...]uint8{142, 114, 183}
	bModeTree    = [...]int8{-bDC, 2, -bTM, 4, -bVE, 6, 8, 12, -bHE, 10, -bRD, -bVR, -bLD, 14, -bVL, 16, -bHD, -bHU}
	segmentTree  = [...]int8{2, 4, -0, -1, -2, -3}

	zigzag  = [16]uint8{0, 1, 4, 8, 5, 2, 3, 6, 9, 12, 13, 10, 7, 11, 14, 15}
	coefBnd = [17]uint8{0, 1, 2, 3, 6, 4, 5, 6, 6, 6, 6, 6, 6, 6, 6, 7, 0}

	// impliedBMode is the subblock mode a whole-macroblock mode stands for
	// when neighbours use it as context (section 11.3).
	impliedBMode = [4]uint8{bDC, bVE, bHE, bTM}

	catProbs = [6][]uint8{
		{159}, {165, 145}, {173, 148, 140}, {176, 155, 140, 135},
		{180, 157, 141, 134, 130}, {254, 254, 243, 230, 196, 177, 153, 140, 133, 130, 129},
	}
	catBase = [6]int{5, 7, 11, 19, 35, 67}
)

// Frame is a decoded key frame: planar YUV 4:2:0 whose planes are padded to
// whole macroblocks.
type Frame struct {
	Width, Height int
	Y, U, V       []byte
	YStride       int
	UVStride      int

	workers int // goroutine cap for ToRGB (0 means GOMAXPROCS)
}

// Header holds what the first ten bytes of a frame say.
type Header struct {
	Width, Height int
	// FirstPartition is the size of the first partition in bytes.
	FirstPartition int
}

// ParseHeader reads the frame tag and the key frame start code and size
// (section 9.1).
func ParseHeader(data []byte) (Header, error) {
	if len(data) < 10 {
		return Header{}, invalid("frame header truncated")
	}
	tag := uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16
	if tag&1 != 0 {
		return Header{}, invalid("not a key frame")
	}
	if tag>>1&7 > 3 {
		return Header{}, invalid("unknown profile %d", tag>>1&7)
	}
	if tag>>4&1 == 0 {
		return Header{}, invalid("frame is not for display")
	}
	if data[3] != 0x9d || data[4] != 0x01 || data[5] != 0x2a {
		return Header{}, invalid("bad start code")
	}
	h := Header{
		Width:          int(data[6]) | int(data[7]&0x3f)<<8,
		Height:         int(data[8]) | int(data[9]&0x3f)<<8,
		FirstPartition: int(tag >> 5),
	}
	if h.Width == 0 || h.Height == 0 {
		return Header{}, invalid("zero frame size")
	}
	return h, nil
}

type segmentQuant struct {
	y1, y2, uv [2]int32 // dc, ac
}

type mbInfo struct {
	ymode   uint8
	uvmode  uint8
	segment uint8
	skip    bool
	bmodes  [16]uint8
}

// mbFilter is the loop filter setting of one macroblock.
type mbFilter struct {
	limit  uint8 // 2*level + interior
	ilevel uint8
	hev    uint8
	inner  bool
}

type decoder struct {
	maxBytes       int64 // cap on the planes, 0 for none
	w, h, mbw, mbh int
	br             boolReader
	parts          []boolReader

	segEnabled, segUpdateMap bool
	segAbs                   bool
	segQuant, segLF          [4]int
	segProbs                 [3]uint8

	simpleFilter bool
	lfLevel      int
	sharpness    int
	lfDelta      bool
	refDelta     [4]int
	modeDelta    [4]int

	quant    [4]segmentQuant
	coef     [1056]uint8
	useSkip  bool
	skipProb uint8

	// contexts across macroblocks
	aboveNz    [][9]uint8
	aboveModes [][4]uint8
	leftNz     [9]uint8
	leftModes  [4]uint8

	work
	filters []mbFilter
	filtOK  bool
	lfTable [4][2]mbFilter // per segment and i4x4
}

// Decode decodes one key frame. The planes grow with the macroblock rows
// actually decoded (and stop with [ErrOverLimit] when they would pass maxBytes,
// if that is positive), so a short stream that declares a huge frame fails before
// it allocates in proportion to the declaration.
func Decode(data []byte, workers int, maxBytes int64) (*Frame, error) {
	hdr, err := ParseHeader(data)
	if err != nil {
		return nil, err
	}
	d := &decoder{w: hdr.Width, h: hdr.Height, maxBytes: maxBytes}
	d.mbw, d.mbh = (d.w+15)>>4, (d.h+15)>>4
	pos := 10
	if hdr.FirstPartition > len(data)-pos {
		return nil, invalid("first partition truncated")
	}
	d.br = newBoolReader(data[pos : pos+hdr.FirstPartition])
	pos += hdr.FirstPartition
	if err := d.parseHeader(); err != nil {
		return nil, err
	}
	if err := d.setupPartitions(data[pos:]); err != nil {
		return nil, err
	}
	d.f = &Frame{Width: d.w, Height: d.h, YStride: d.mbw * 16, UVStride: d.mbw * 8, workers: workers}
	d.work.mbw = d.mbw
	d.aboveNz = make([][9]uint8, d.mbw)
	d.aboveModes = make([][4]uint8, d.mbw)
	for i := range d.aboveModes {
		d.aboveModes[i] = [4]uint8{bDC, bDC, bDC, bDC}
	}
	d.filtOK = d.lfLevel != 0
	for my := 0; my < d.mbh; my++ {
		if err := d.decodeRow(my); err != nil {
			return nil, err
		}
	}
	if d.filtOK {
		applyLoopFilter(workers, d.f, d.mbw, d.mbh, d.filters, d.simpleFilter)
	}
	return d.f, nil
}

func (d *decoder) parseHeader() error {
	br := &d.br
	br.literal(2) // colour space and clamping type do not change decoding
	d.segEnabled = br.flag()
	d.segProbs = [3]uint8{255, 255, 255}
	if d.segEnabled {
		d.segUpdateMap = br.flag()
		if br.flag() { // segment feature data
			d.segAbs = br.flag()
			for i := range d.segQuant {
				d.segQuant[i] = br.optSigned(7)
			}
			for i := range d.segLF {
				d.segLF[i] = br.optSigned(6)
			}
		}
		if d.segUpdateMap {
			for i := range d.segProbs {
				if br.flag() {
					d.segProbs[i] = uint8(br.literal(8))
				}
			}
		}
	}
	d.simpleFilter = br.flag()
	d.lfLevel = br.literal(6)
	d.sharpness = br.literal(3)
	d.lfDelta = br.flag()
	if d.lfDelta && br.flag() {
		for i := range d.refDelta {
			if br.flag() {
				d.refDelta[i] = br.signed(6)
			}
		}
		for i := range d.modeDelta {
			if br.flag() {
				d.modeDelta[i] = br.signed(6)
			}
		}
	}
	nparts := 1 << br.literal(2)
	d.parts = make([]boolReader, nparts)
	base := br.literal(7)
	var dq [5]int
	for i := range dq {
		dq[i] = br.optSigned(4)
	}
	br.flag() // refresh_entropy_probs matters only for later frames
	d.coef = defaultCoeffProbs
	for i := range d.coef {
		if br.bit(coeffUpdateProbs[i]) != 0 {
			d.coef[i] = uint8(br.literal(8))
		}
	}
	d.useSkip = br.flag()
	if d.useSkip {
		d.skipProb = uint8(br.literal(8))
	}
	if br.eof {
		return invalid("first partition truncated")
	}
	for s := 0; s < 4; s++ {
		q := base
		if d.segEnabled {
			q = d.segQuant[s]
			if !d.segAbs {
				q += base
			}
		}
		q = clampQ(q)
		y2ac := int32(acQLookup[clampQ(q+dq[2])]) * 155 / 100
		if y2ac < 8 {
			y2ac = 8
		}
		uvdc := dcQLookup[clampQ(q+dq[3])]
		if uvdc > 132 {
			uvdc = 132
		}
		d.quant[s] = segmentQuant{
			y1: [2]int32{dcQLookup[clampQ(q+dq[0])], acQLookup[q]},
			y2: [2]int32{dcQLookup[clampQ(q+dq[1])] * 2, y2ac},
			uv: [2]int32{uvdc, acQLookup[clampQ(q+dq[4])]},
		}
	}
	d.precomputeFilters()
	return nil
}

func clampQ(q int) int {
	if q < 0 {
		return 0
	}
	if q > 127 {
		return 127
	}
	return q
}

// precomputeFilters derives the loop filter strength of every segment, for
// whole-macroblock and subblock prediction (sections 9.3, 9.6 and 15.2).
func (d *decoder) precomputeFilters() {
	for s := 0; s < 4; s++ {
		base := d.lfLevel
		if d.segEnabled {
			base = d.segLF[s]
			if !d.segAbs {
				base += d.lfLevel
			}
		}
		for i4 := 0; i4 < 2; i4++ {
			level := base
			if d.lfDelta {
				level += d.refDelta[0]
				if i4 == 1 {
					level += d.modeDelta[0]
				}
			}
			if level < 0 {
				level = 0
			}
			if level > 63 {
				level = 63
			}
			f := makeFilter(level, d.sharpness, false)
			d.lfTable[s][i4] = f
		}
	}
}

// setupPartitions locates the token partitions that follow the first
// partition (section 9.5).
func (d *decoder) setupPartitions(rest []byte) error {
	n := len(d.parts)
	table := 3 * (n - 1)
	if len(rest) < table {
		return invalid("partition table truncated")
	}
	data := rest[table:]
	for i := 0; i < n-1; i++ {
		sz := int(rest[3*i]) | int(rest[3*i+1])<<8 | int(rest[3*i+2])<<16
		if sz > len(data) {
			sz = len(data)
		}
		d.parts[i] = newBoolReader(data[:sz])
		data = data[sz:]
	}
	if len(data) == 0 {
		return invalid("token partition truncated")
	}
	d.parts[n-1] = newBoolReader(data)
	return nil
}

func (d *decoder) decodeRow(my int) error {
	f := d.f
	if d.maxBytes > 0 && int64(len(f.Y)+len(f.U)+len(f.V))+int64(16*f.YStride+16*f.UVStride) > d.maxBytes {
		return ErrOverLimit
	}
	f.Y = append(f.Y, make([]byte, 16*f.YStride)...)
	f.U = append(f.U, make([]byte, 8*f.UVStride)...)
	f.V = append(f.V, make([]byte, 8*f.UVStride)...)
	d.leftNz = [9]uint8{}
	d.leftModes = [4]uint8{bDC, bDC, bDC, bDC}
	tp := &d.parts[my&(len(d.parts)-1)]
	var mb mbInfo
	for mx := 0; mx < d.mbw; mx++ {
		d.parseModes(&mb, mx)
		if d.br.eof {
			return invalid("first partition truncated")
		}
		q := &d.quant[mb.segment]
		hasY2 := mb.ymode != bPred
		an, ln := &d.aboveNz[mx], &d.leftNz
		nonzero := false
		d.clearBlocks()
		if mb.skip {
			for k := 0; k < 8; k++ {
				an[k], ln[k] = 0, 0
			}
			if hasY2 {
				an[8], ln[8] = 0, 0
			}
		} else {
			first := 0
			if hasY2 {
				end := d.readBlock(tp, 1, 0, an[8]+ln[8], q.y2, &d.blk[24])
				v := uint8(0)
				if end > 0 {
					v = 1
				}
				an[8], ln[8] = v, v
				if end > 0 {
					iwht(&d.blk[24], &d.blk)
				}
				first = 1
			}
			btype := 3
			if hasY2 {
				btype = 0
			}
			for j := 0; j < 16; j++ {
				bx, by := j&3, j>>2
				end := d.readBlock(tp, btype, first, an[bx]+ln[by], q.y1, &d.blk[j])
				v := uint8(0)
				if end > first {
					v = 1
				}
				an[bx], ln[by] = v, v
				d.ends[j] = uint8(end)
			}
			for pl := 0; pl < 2; pl++ {
				for j := 0; j < 4; j++ {
					bx, by := j&1, j>>1
					ai, li := 4+pl*2+bx, 4+pl*2+by
					end := d.readBlock(tp, 2, 0, an[ai]+ln[li], q.uv, &d.blk[16+pl*4+j])
					v := uint8(0)
					if end > 0 {
						v = 1
					}
					an[ai], ln[li] = v, v
					d.ends[16+pl*4+j] = uint8(end)
				}
			}
			if tp.eof {
				return invalid("token partition truncated")
			}
			for i := 0; i < 24; i++ {
				if d.ends[i] > 1 || d.blk[i][0] != 0 {
					nonzero = true
					break
				}
			}
		}
		d.reconstruct(&mb, mx, my)
		i4 := 0
		if mb.ymode == bPred {
			i4 = 1
		}
		flt := d.lfTable[mb.segment][i4]
		flt.inner = mb.ymode == bPred || nonzero
		d.filters = append(d.filters, flt)
	}
	return nil
}

func (k *work) clearBlocks() {
	for i := range k.blk {
		k.blk[i] = [16]int16{}
	}
	k.ends = [25]uint8{}
}

// parseModes reads the per-macroblock header of a key frame (section 19.3).
func (d *decoder) parseModes(mb *mbInfo, mx int) {
	br := &d.br
	mb.segment = 0
	if d.segUpdateMap {
		mb.segment = uint8(br.tree(segmentTree[:], d.segProbs[:]))
	}
	mb.skip = false
	if d.useSkip {
		mb.skip = br.bit(d.skipProb) != 0
	}
	mb.ymode = uint8(br.tree(kfYModeTree[:], kfYModeProbs[:]))
	if mb.ymode == bPred {
		above := &d.aboveModes[mx]
		left := &d.leftModes
		for j := 0; j < 16; j++ {
			var a, l uint8
			if j < 4 {
				a = above[j]
			} else {
				a = mb.bmodes[j-4]
			}
			if j&3 == 0 {
				l = left[j>>2]
			} else {
				l = mb.bmodes[j-1]
			}
			p := kfBModeProbs[(int(a)*10+int(l))*9:][:9]
			mb.bmodes[j] = uint8(br.tree(bModeTree[:], p))
		}
		copy(above[:], mb.bmodes[12:16])
		left[0], left[1], left[2], left[3] = mb.bmodes[3], mb.bmodes[7], mb.bmodes[11], mb.bmodes[15]
	} else {
		m := impliedBMode[mb.ymode]
		d.aboveModes[mx] = [4]uint8{m, m, m, m}
		d.leftModes = [4]uint8{m, m, m, m}
	}
	mb.uvmode = uint8(br.tree(uvModeTree[:], kfUVProbs[:]))
}

// readBlock reads the tokens of one block (section 13), dequantizes them
// into out and returns the position after the last token.
func (d *decoder) readBlock(tp *boolReader, btype, first int, ctx uint8, dq [2]int32, out *[16]int16) int {
	i := first
	p := d.coef[((btype*8+int(coefBnd[i]))*3+int(ctx))*11:][:11]
	for i < 16 {
		if tp.bit(p[0]) == 0 {
			return i
		}
		for tp.bit(p[1]) == 0 {
			i++
			if i == 16 {
				return 16
			}
			p = d.coef[((btype*8+int(coefBnd[i]))*3)*11:][:11]
		}
		var v, nctx int
		if tp.bit(p[2]) == 0 {
			v, nctx = 1, 1
		} else {
			nctx = 2
			if tp.bit(p[3]) == 0 {
				if tp.bit(p[4]) == 0 {
					v = 2
				} else {
					v = 3 + tp.bit(p[5])
				}
			} else if tp.bit(p[6]) == 0 {
				if tp.bit(p[7]) == 0 {
					v = 5 + tp.bit(159)
				} else {
					v = 7 + 2*tp.bit(165)
					v += tp.bit(145)
				}
			} else {
				b1 := tp.bit(p[8])
				b0 := tp.bit(p[9+b1])
				cat := 2 + 2*b1 + b0
				extra := 0
				for _, pr := range catProbs[cat] {
					extra = extra<<1 | tp.bit(pr)
				}
				v = catBase[cat] + extra
			}
		}
		if tp.bit(128) != 0 {
			v = -v
		}
		q := dq[1]
		if i == 0 {
			q = dq[0]
		}
		out[zigzag[i]] = int16(int32(v) * q)
		i++
		p = d.coef[((btype*8+int(coefBnd[i]))*3+nctx)*11:][:11]
	}
	return 16
}

// work holds the state shared by the decoder and the encoder when they
// reconstruct a macroblock: the frame, borders and the blocks' coefficients.
type work struct {
	f    *Frame
	mbw  int
	yw   [17 * 32]uint8 // luma work block with a one-pixel border (stride 32)
	uw   [9 * 16]uint8  // chroma work blocks (stride 16)
	vw   [9 * 16]uint8
	blk  [25][16]int16 // dequantized coefficients in raster order
	ends [25]uint8     // end position of each block's tokens
}

// makeFilter derives the loop filter setting of a macroblock from its level
// and the frame's sharpness (section 15.2).
func makeFilter(level, sharpness int, inner bool) mbFilter {
	f := mbFilter{inner: inner}
	if level <= 0 {
		return f
	}
	if level > 63 {
		level = 63
	}
	il := level
	if sharpness > 0 {
		if sharpness > 4 {
			il >>= 2
		} else {
			il >>= 1
		}
		if il > 9-sharpness {
			il = 9 - sharpness
		}
	}
	if il < 1 {
		il = 1
	}
	f.ilevel = uint8(il)
	f.limit = uint8(2*level + il)
	switch {
	case level >= 40:
		f.hev = 2
	case level >= 15:
		f.hev = 1
	}
	return f
}
