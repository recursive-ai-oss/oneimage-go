package oneimage

import (
	"image"
	"sync/atomic"
)

// The JPEG decoder: marker parsing (T.81 Annex B), scan decoding for the
// sequential and progressive processes (Annexes F and G), and conversion of
// the decoded component planes to pixels.

// jpegComp is one component of the frame being decoded.
type jpegComp struct {
	id   uint8
	h, v int
	tq   uint8

	bw, bh   int // blocks covering the component's own extent
	pbw, pbh int // blocks including the padding of whole MCUs
	ssize    int // size of the inverse DCT output: 1, 2, 4 or 8
	cw, ch   int // valid samples at the output scale
	hf, vf   int // upsampling factors to the output grid

	p8      []uint8
	p16     []uint16
	pstride int
	coef    []int16 // progressive files: all coefficients of the component
	// nz marks, for each block of coef, the AC coefficients that are not zero
	// (bit k is zig-zag position k), so that a refinement scan visits only
	// those.
	nz []uint64

	quant     [64]int32
	haveQuant bool

	// Block range the output reads (including upsampling context); blocks
	// outside are decoded for the entropy stream but not transformed.
	nbx0, nbx1, nby0, nby1 int

	pred   int // DC predictor
	dcCtx  int // arithmetic DC conditioning class
	scanID int
}

type jpegICCSeg struct {
	seq, count uint8
	data       []byte
}

type jpegICC struct{ segs []jpegICCSeg }

// complete reports whether the profile segments form a full, consistent set.
func (p *jpegICC) complete() bool {
	if len(p.segs) == 0 {
		return false
	}
	n := int(p.segs[0].count)
	if n == 0 || len(p.segs) != n {
		return false
	}
	seen := make([]bool, n+1)
	for _, s := range p.segs {
		if int(s.count) != n || s.seq == 0 || int(s.seq) > n || seen[s.seq] {
			return false
		}
		seen[s.seq] = true
	}
	return true
}

// assemble joins the segments in sequence order, or returns nil when the set
// is damaged (a damaged profile is dropped, not an error).
func (p *jpegICC) assemble() []byte {
	if !p.complete() {
		return nil
	}
	total := 0
	for _, s := range p.segs {
		total += len(s.data)
	}
	out := make([]byte, 0, total)
	for i := 1; i <= len(p.segs); i++ {
		for _, s := range p.segs {
			if int(s.seq) == i {
				out = append(out, s.data...)
			}
		}
	}
	return out
}

type jpegDec struct {
	// scanned counts the blocks the scans so far have gone over.
	scanned int64
	// excess is what scanned goes over MaxJPEGScanPasses passes; the strips
	// of one TIFF add theirs up in excessPool.
	excess     int64
	excessPool *atomic.Int64

	data []byte
	lim  Limits
	par  int // goroutine cap of the call
	req  *DecodeRequest
	pos  int

	quant   [4][64]int32
	hasQ    [4]bool
	dcHuff  [4]jpegHuff
	acHuff  [4]jpegHuff
	dcL     [4]uint8
	dcU     [4]uint8
	acKx    [4]uint8
	restart int

	haveFrame   bool
	sof         byte
	arith, prog bool
	prec        int
	width       int
	height      int
	comps       []jpegComp
	hmax, vmax  int
	mcusX       int
	mcusY       int
	ready       bool // geometry and planes set up
	scale       int
	outW, outH  int
	region      image.Rectangle // output-scale region, in output coordinates

	jfif     *JPEGJFIF
	adobe    bool
	adobeTfm uint8
	icc      jpegICC
	exif     []byte
	xmp      []byte
	iptc     []byte
	meta     int64
	scans    int

	// tiffMode is set when the stream is JPEG data inside a TIFF file: the
	// colour space then comes from the TIFF directory, not from markers.
	// tiffRGB says three components are RGB rather than YCbCr; four are
	// returned as stored.
	tiffMode, tiffRGB bool

	// def, while a sequential scan runs, queues blocks for parallel transforms.
	def *jpegDefer
}

func newJPEGDec(data []byte, lim Limits, par int, req *DecodeRequest) *jpegDec {
	d := &jpegDec{data: data, lim: lim, par: workersFor(par), req: req}
	for i := range d.dcU {
		d.dcU[i] = 1
		d.acKx[i] = 5
	}
	return d
}

func (d *jpegDec) info() JPEGInfo {
	ji := JPEGInfo{
		SOF: d.sof - 0xC0, Precision: d.prec, Progressive: d.prog, Arithmetic: d.arith,
		Scans: d.scans, RestartInterval: d.restart, JFIF: d.jfif, Orientation: exifOrientation(d.exif),
	}
	if d.adobe {
		t := d.adobeTfm
		ji.AdobeTransform = &t
	}
	for _, c := range d.comps {
		ji.Components = append(ji.Components, JPEGComponent{ID: c.id, H: c.h, V: c.v})
	}
	return ji
}

// nextMarker returns the code of the next marker, skipping any bytes before
// it and fill bytes (0xFF) within it.
func (d *jpegDec) nextMarker() (byte, bool) {
	for {
		for d.pos < len(d.data) && d.data[d.pos] != 0xFF {
			d.pos++
		}
		for d.pos < len(d.data) && d.data[d.pos] == 0xFF {
			d.pos++
		}
		if d.pos >= len(d.data) {
			return 0, false
		}
		m := d.data[d.pos]
		d.pos++
		if m != 0 {
			return m, true
		}
	}
}

// segment returns the body of the marker segment at pos (after the marker).
func (d *jpegDec) segment() ([]byte, error) {
	if d.pos+2 > len(d.data) {
		return nil, jpegFormatErr("truncated segment")
	}
	n := int(d.data[d.pos])<<8 | int(d.data[d.pos+1])
	if n < 2 || d.pos+n > len(d.data) {
		return nil, jpegFormatErr("segment length %d overruns the file", n)
	}
	body := d.data[d.pos+2 : d.pos+n]
	d.pos += n
	return body, nil
}

// parseHeader reads markers up to the first scan (or the end), for Identify.
func (d *jpegDec) parseHeader() error { return d.parse(true) }

// cancelled returns the caller's context error once it is done: a long scan
// stops within an MCU row of the cancellation.
func (d *jpegDec) cancelled() error {
	if d.req == nil || d.req.Context == nil {
		return nil
	}
	return d.req.Context.Err()
}

// decode parses the whole file, decoding scans as they come, and returns the
// pixels.
func (d *jpegDec) decode() (*Pixmap, error) {
	if err := d.parse(false); err != nil {
		return nil, err
	}
	if d.scans == 0 {
		return nil, jpegFormatErr("no image data")
	}
	if err := d.finishScans(); err != nil {
		return nil, err
	}
	return d.output()
}

func (d *jpegDec) addMeta(n int) error {
	d.meta += int64(n)
	if d.meta > d.lim.MaxMetadataBytes {
		return &LimitError{Format: jpegName, Limit: "metadata bytes", Value: d.meta, Max: d.lim.MaxMetadataBytes}
	}
	return nil
}

func (d *jpegDec) parse(headerOnly bool) error {
	if len(d.data) < 2 || d.data[0] != 0xFF || d.data[1] != 0xD8 {
		return jpegFormatErr("missing start-of-image marker")
	}
	d.pos = 2
	for {
		m, ok := d.nextMarker()
		if !ok {
			if d.scans > 0 {
				return nil // a missing EOI after complete scans is tolerated
			}
			if headerOnly && d.haveFrame {
				return nil
			}
			return jpegFormatErr("file ends before any image data")
		}
		switch {
		case m == 0xD9:
			if d.haveFrame {
				return nil
			}
			return jpegFormatErr("end of image before the frame header")
		case m == 0xD8:
			return jpegFormatErr("unexpected start-of-image marker")
		case m == 0x01 || (m >= 0xD0 && m <= 0xD7):
			continue
		}
		body, err := d.segment()
		if err != nil {
			return err
		}
		switch {
		case m == 0xC0 || m == 0xC1 || m == 0xC2 || m == 0xC9 || m == 0xCA:
			if err := d.sofSegment(m, body); err != nil {
				return err
			}
		case m == 0xC3 || m == 0xCB:
			return jpegUnsupported("lossless JPEG")
		case m == 0xC5 || m == 0xC6 || m == 0xC7 || m == 0xCD || m == 0xCE || m == 0xCF || m == 0xDE:
			return jpegUnsupported("hierarchical JPEG")
		case m == 0xC4:
			if err := d.dht(body); err != nil {
				return err
			}
		case m == 0xCC:
			if err := d.dac(body); err != nil {
				return err
			}
		case m == 0xDB:
			if err := d.dqt(body); err != nil {
				return err
			}
		case m == 0xDD:
			if len(body) != 2 {
				return jpegFormatErr("bad restart interval segment")
			}
			d.restart = int(body[0])<<8 | int(body[1])
		case m >= 0xE0 && m <= 0xEF:
			if err := d.app(m, body); err != nil {
				return err
			}
		case m == 0xDA:
			if !d.haveFrame {
				return jpegFormatErr("scan before the frame header")
			}
			if headerOnly {
				return nil
			}
			if err := d.scan(body); err != nil {
				return err
			}
		}
	}
}

func (d *jpegDec) sofSegment(m byte, b []byte) error {
	if d.haveFrame {
		return jpegFormatErr("more than one frame header")
	}
	if len(b) < 6 {
		return jpegFormatErr("short frame header")
	}
	prec := int(b[0])
	h := int(b[1])<<8 | int(b[2])
	w := int(b[3])<<8 | int(b[4])
	n := int(b[5])
	if len(b) != 6+3*n {
		return jpegFormatErr("frame header length does not match its component count")
	}
	arith := m >= 0xC9
	base := m
	if arith {
		base = m - 8
	}
	switch {
	case prec == 8:
	case prec == 12 && base != 0xC0:
	case prec == 12:
		return jpegFormatErr("baseline frame with 12-bit samples")
	case prec == 16:
		return jpegUnsupported("16-bit JPEG")
	default:
		return jpegFormatErr("sample precision %d", prec)
	}
	if n < 1 {
		return jpegFormatErr("frame without components")
	}
	if n > 4 {
		// T.81 B.2.2 allows up to 255 components in a frame; no colour model
		// has more than four, so the count is a bound, not a feature.
		return &LimitError{Format: jpegName, Limit: "components", Value: int64(n), Max: 4}
	}
	if h == 0 || w == 0 {
		return jpegFormatErr("empty image")
	}
	if err := d.lim.CheckFrame(jpegName, w, h); err != nil {
		return err
	}
	d.comps = make([]jpegComp, n)
	for i := range d.comps {
		c := &d.comps[i]
		c.id = b[6+3*i]
		hv := b[7+3*i]
		c.h, c.v = int(hv>>4), int(hv&15)
		c.tq = b[8+3*i]
		if c.h < 1 || c.h > 4 || c.v < 1 || c.v > 4 {
			return jpegFormatErr("sampling factor %dx%d", c.h, c.v)
		}
		if c.tq > 3 {
			return jpegFormatErr("quantisation table selector %d", c.tq)
		}
		for j := 0; j < i; j++ {
			if d.comps[j].id == c.id {
				return jpegFormatErr("duplicate component identifier %d", c.id)
			}
		}
		if c.h > d.hmax {
			d.hmax = c.h
		}
		if c.v > d.vmax {
			d.vmax = c.v
		}
	}
	d.haveFrame = true
	d.sof = m
	d.arith = arith
	d.prog = base == 0xC2
	d.prec = prec
	d.width, d.height = w, h
	return nil
}

func (d *jpegDec) dqt(b []byte) error {
	for len(b) > 0 {
		pq, tq := b[0]>>4, b[0]&15
		if tq > 3 || pq > 1 {
			return jpegFormatErr("bad quantisation table header")
		}
		sz := 64 * (1 + int(pq))
		if len(b) < 1+sz {
			return jpegFormatErr("short quantisation table")
		}
		q := &d.quant[tq]
		for k := 0; k < 64; k++ {
			if pq == 0 {
				q[jpegNatural[k]] = int32(b[1+k])
			} else {
				q[jpegNatural[k]] = int32(b[1+2*k])<<8 | int32(b[2+2*k])
			}
		}
		d.hasQ[tq] = true
		b = b[1+sz:]
	}
	return nil
}

func (d *jpegDec) dht(b []byte) error {
	for len(b) > 0 {
		if len(b) < 17 {
			return jpegFormatErr("short Huffman table")
		}
		tc, th := b[0]>>4, b[0]&15
		if tc > 1 || th > 3 {
			return jpegFormatErr("bad Huffman table header")
		}
		var counts [16]uint8
		copy(counts[:], b[1:17])
		total := 0
		for _, c := range counts {
			total += int(c)
		}
		if total > 256 || len(b) < 17+total {
			return jpegFormatErr("Huffman table symbol count")
		}
		t := &d.dcHuff[th]
		if tc == 1 {
			t = &d.acHuff[th]
		}
		if !t.build(&counts, b[17:17+total]) {
			return jpegFormatErr("over-subscribed Huffman table")
		}
		b = b[17+total:]
	}
	return nil
}

func (d *jpegDec) dac(b []byte) error {
	if len(b)%2 != 0 {
		return jpegFormatErr("bad arithmetic conditioning segment")
	}
	for i := 0; i < len(b); i += 2 {
		tc, tb := b[i]>>4, b[i]&15
		if tb > 3 || tc > 1 {
			return jpegFormatErr("bad arithmetic conditioning selector")
		}
		if tc == 0 {
			l, u := b[i+1]&15, b[i+1]>>4
			if l > u {
				return jpegFormatErr("arithmetic DC conditioning bounds")
			}
			d.dcL[tb], d.dcU[tb] = l, u
		} else {
			if b[i+1] < 1 || b[i+1] > 63 {
				return jpegFormatErr("arithmetic AC conditioning value")
			}
			d.acKx[tb] = b[i+1]
		}
	}
	return nil
}

func hasPrefix(b []byte, p string) bool {
	if len(b) < len(p) {
		return false
	}
	for i := 0; i < len(p); i++ {
		if b[i] != p[i] {
			return false
		}
	}
	return true
}

func (d *jpegDec) app(m byte, b []byte) error {
	switch m {
	case 0xE0:
		if hasPrefix(b, "JFIF\x00") && len(b) >= 14 && d.jfif == nil {
			d.jfif = &JPEGJFIF{
				MajorVersion: b[5], MinorVersion: b[6], Units: b[7],
				XDensity: uint16(b[8])<<8 | uint16(b[9]), YDensity: uint16(b[10])<<8 | uint16(b[11]),
			}
		}
	case 0xE1:
		switch {
		case hasPrefix(b, "Exif\x00\x00") && d.exif == nil:
			if err := d.addMeta(len(b)); err != nil {
				return err
			}
			d.exif = append([]byte(nil), b[6:]...)
		case hasPrefix(b, "http://ns.adobe.com/xap/1.0/\x00") && d.xmp == nil:
			if err := d.addMeta(len(b)); err != nil {
				return err
			}
			d.xmp = append([]byte(nil), b[29:]...)
		}
	case 0xE2:
		if hasPrefix(b, "ICC_PROFILE\x00") && len(b) >= 14 {
			if err := d.addMeta(len(b)); err != nil {
				return err
			}
			d.icc.segs = append(d.icc.segs, jpegICCSeg{seq: b[12], count: b[13], data: append([]byte(nil), b[14:]...)})
		}
	case 0xED:
		if d.iptc == nil && hasPrefix(b, "Photoshop 3.0\x00") {
			if ip := jpegIPTC(b[14:]); ip != nil {
				if err := d.addMeta(len(ip)); err != nil {
					return err
				}
				d.iptc = ip
			}
		}
	case 0xEE:
		if hasPrefix(b, "Adobe") && len(b) >= 12 && !d.adobe {
			d.adobe = true
			d.adobeTfm = b[11]
		}
	}
	return nil
}

// exifOrientation reads the orientation tag (0x0112) of the first IFD of a
// TIFF-structured Exif block; 1 when it is absent or malformed.
func exifOrientation(ex []byte) int {
	if len(ex) < 8 {
		return 1
	}
	var u16 func([]byte) int
	var u32 func([]byte) int
	switch {
	case ex[0] == 'I' && ex[1] == 'I':
		u16 = func(b []byte) int { return int(b[0]) | int(b[1])<<8 }
		u32 = func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 | int(b[3])<<24 }
	case ex[0] == 'M' && ex[1] == 'M':
		u16 = func(b []byte) int { return int(b[0])<<8 | int(b[1]) }
		u32 = func(b []byte) int { return int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3]) }
	default:
		return 1
	}
	if u16(ex[2:]) != 42 {
		return 1
	}
	off := u32(ex[4:])
	if off < 8 || off > len(ex)-2 {
		return 1
	}
	n := u16(ex[off:])
	off += 2
	for i := 0; i < n && off+12 <= len(ex); i++ {
		e := ex[off : off+12]
		off += 12
		if u16(e) != 0x0112 {
			continue
		}
		if u16(e[2:]) != 3 || u32(e[4:]) != 1 {
			return 1
		}
		v := u16(e[8:])
		if v < 1 || v > 8 {
			return 1
		}
		return v
	}
	return 1
}
