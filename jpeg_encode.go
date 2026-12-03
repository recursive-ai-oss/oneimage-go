package oneimage

import (
	"fmt"
	"io"
	"math"
)

// The JPEG encoder: baseline and progressive Huffman coding of T.81 Annex F
// and G, with the standard or per-scan optimised tables of Annex K.

// jpegEncHuff is a Huffman table for writing: the DHT description and the
// code and length of each symbol.
type jpegEncHuff struct {
	bits [16]uint8
	vals []uint8
	code [256]uint16
	size [256]uint8
}

// set derives the codes from the DHT form (T.81 Annex C).
func (h *jpegEncHuff) set(bits [16]uint8, vals []uint8) {
	*h = jpegEncHuff{bits: bits, vals: append([]uint8(nil), vals...)}
	code, k := 0, 0
	for l := 1; l <= 16; l++ {
		for i := 0; i < int(bits[l-1]); i++ {
			h.code[vals[k]] = uint16(code)
			h.size[vals[k]] = uint8(l)
			code++
			k++
		}
		code <<= 1
	}
}

// jpegOptimalTable builds the table of T.81 K.2 for the symbol frequencies
// freq (index 256 is the pseudo symbol that reserves the all-ones code).
func jpegOptimalTable(freq *[257]int64) (bits [16]uint8, vals []uint8) {
	var f [257]int64
	copy(f[:], freq[:])
	f[256] = 1
	var codesize [257]int
	var others [257]int
	for i := range others {
		others[i] = -1
	}
	for {
		c1, c2 := -1, -1
		v := int64(math.MaxInt64)
		for i := 0; i <= 256; i++ {
			if f[i] != 0 && f[i] <= v {
				v, c1 = f[i], i
			}
		}
		v = math.MaxInt64
		for i := 0; i <= 256; i++ {
			if f[i] != 0 && f[i] <= v && i != c1 {
				v, c2 = f[i], i
			}
		}
		if c2 < 0 {
			break
		}
		f[c1] += f[c2]
		f[c2] = 0
		codesize[c1]++
		for others[c1] >= 0 {
			c1 = others[c1]
			codesize[c1]++
		}
		others[c1] = c2
		codesize[c2]++
		for others[c2] >= 0 {
			c2 = others[c2]
			codesize[c2]++
		}
	}
	var count [65]int
	seen := false
	for i := 0; i < 256; i++ {
		seen = seen || freq[i] != 0
	}
	if !seen {
		return
	}
	for i := 0; i <= 256; i++ {
		if codesize[i] > 0 {
			count[min(codesize[i], 64)]++
		}
	}
	// K.2 Figure K.3: limit the code length to 16 bits.
	for i := 64; i > 16; i-- {
		for count[i] > 0 {
			j := i - 2
			for count[j] == 0 {
				j--
			}
			count[i] -= 2
			count[i-1]++
			count[j+1] += 2
			count[j]--
		}
	}
	i := 16
	for count[i] == 0 {
		i--
	}
	count[i]-- // the reserved all-ones code
	for l := 1; l <= 16; l++ {
		bits[l-1] = uint8(count[l])
	}
	for l := 1; l <= 64; l++ {
		for s := 0; s < 256; s++ {
			if codesize[s] == l {
				vals = append(vals, uint8(s))
			}
		}
	}
	return
}

type jpegEncComp struct {
	id, h, v   int
	tq         int
	bw, bh     int // blocks of the component's own extent
	pbw, pbh   int // blocks including MCU padding
	coef       []int16
	dcSlot     int
	acSlot     int
	pred       int
	cw, ch     int
	subH, subV int
}

type jpegEnc struct {
	par    int // goroutine cap for this encode
	opts   JPEGOptions
	width  int
	height int
	n      int
	comps  [4]jpegEncComp
	hmax   int
	vmax   int
	mcusX  int
	mcusY  int
	qt     [2][64]uint8 // natural order
	out    []byte

	// Huffman state.
	dc, ac  [4]jpegEncHuff
	count   bool
	raw     bool          // bytes are kept unstuffed, to be joined to another stream
	freq    [8][257]int64 // [0..3] DC tables, [4..7] AC tables
	acc     uint64
	nb      uint
	eobrun  int
	be      []uint8 // buffered correction bits of the pending end-of-band run
	restart int
	cur     *jpegEncComp
}

func (jpegEncoder) Encode(w io.Writer, img *Image, opts any, _ *EncodeRequest) error {
	var o JPEGOptions
	switch v := opts.(type) {
	case nil:
	case *JPEGOptions:
		if v != nil {
			o = *v
		}
	case JPEGOptions:
		o = v
	default:
		return errOptions(jpegName, opts)
	}
	if o.Quality < 0 || o.Quality > 100 {
		return fmt.Errorf("%w: JPEG quality %d is outside 1..100", ErrOperation, o.Quality)
	}
	if o.Quality == 0 {
		o.Quality = 75
	}
	if o.RestartInterval < 0 || o.RestartInterval > 65535 {
		return fmt.Errorf("%w: JPEG restart interval %d is outside 0..65535", ErrOperation, o.RestartInterval)
	}
	if o.Subsampling > JPEGSubsample444 {
		return fmt.Errorf("%w: unknown JPEG subsampling", ErrOperation)
	}
	if img == nil || len(img.Frames) == 0 || img.Frames[0].Image == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	pm := FromImage(img.Frames[0].Image)
	if pm == nil || pm.Rect.Empty() {
		return fmt.Errorf("%w: empty image", ErrOperation)
	}
	if pm.Rect.Dx() > 65535 || pm.Rect.Dy() > 65535 {
		return fmt.Errorf("%w: JPEG holds at most 65535 pixels per side", ErrOperation)
	}
	e := &jpegEnc{par: img.par, opts: o, width: pm.Rect.Dx(), height: pm.Rect.Dy(), restart: o.RestartInterval}
	planes, err := e.samples(pm)
	if err != nil {
		return err
	}
	e.layout()
	e.makeTables()
	e.transform(planes)
	e.write(img)
	_, err = w.Write(e.out)
	return err
}

// samples reads the image as 8-bit planes: one for gray, three for colour
// (alpha is dropped, as JPEG has none) and four for CMYK.
func (e *jpegEnc) samples(pm *Pixmap) ([][]uint8, error) {
	f := pm.Format
	switch {
	case f.Model == CMYK:
		if f.Sample != Uint8 {
			return nil, &UnsupportedError{Format: jpegName, Feature: "encoding CMYK other than 8 bits"}
		}
	case f.Model != Gray && f.Model != RGB, f.Sample == Float16, f.Sample == Float32:
		model := RGB8
		if f.Model == Gray {
			model = Gray8
		}
		q, err := pm.Convert(model)
		if err != nil {
			return nil, err
		}
		pm = q
		f = pm.Format
	}
	nc := f.Model.colorChannels()
	ch := f.Channels()
	w, h := e.width, e.height
	e.n = nc
	planes := make([][]uint8, nc)
	for i := range planes {
		planes[i] = make([]uint8, w*h)
	}
	parallelRows(e.par, h, int64(w)*int64(h)*int64(nc), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			o := y * pm.Stride
			if pm.Pix8 != nil {
				row := pm.Pix8[o : o+w*ch]
				switch nc {
				case 1:
					for x := 0; x < w; x++ {
						planes[0][y*w+x] = row[x*ch]
					}
				case 3:
					p0, p1, p2 := planes[0][y*w:y*w+w], planes[1][y*w:y*w+w], planes[2][y*w:y*w+w]
					for x := 0; x < w; x++ {
						px := row[x*ch : x*ch+3 : x*ch+3]
						p0[x], p1[x], p2[x] = px[0], px[1], px[2]
					}
				default:
					for x := 0; x < w; x++ {
						for c := 0; c < nc; c++ {
							planes[c][y*w+x] = row[x*ch+c]
						}
					}
				}
				continue
			}
			row := pm.Pix16[o : o+w*ch]
			for x := 0; x < w; x++ {
				for c := 0; c < nc; c++ {
					planes[c][y*w+x] = uint8((uint32(row[x*ch+c]) + 128) / 257)
				}
			}
		}
	})
	return planes, nil
}

// layout fixes the components, sampling factors and block grids.
func (e *jpegEnc) layout() {
	hs, vs := 1, 1
	if e.n == 3 {
		switch e.opts.Subsampling {
		case JPEGSubsample420:
			hs, vs = 2, 2
		case JPEGSubsample422:
			hs, vs = 2, 1
		case JPEGSubsample440:
			hs, vs = 1, 2
		}
	}
	for i := 0; i < e.n; i++ {
		c := &e.comps[i]
		c.id = i + 1
		c.h, c.v = 1, 1
		if i == 0 {
			c.h, c.v = hs, vs
		}
		if e.n == 3 && i > 0 {
			c.tq, c.dcSlot, c.acSlot = 1, 1, 1
		}
	}
	e.hmax, e.vmax = hs, vs
	e.mcusX = (e.width + 8*hs - 1) / (8 * hs)
	e.mcusY = (e.height + 8*vs - 1) / (8 * vs)
	for i := 0; i < e.n; i++ {
		c := &e.comps[i]
		c.subH, c.subV = e.hmax/c.h, e.vmax/c.v
		c.cw = (e.width + c.subH - 1) / c.subH
		c.ch = (e.height + c.subV - 1) / c.subV
		c.bw, c.bh = (c.cw+7)/8, (c.ch+7)/8
		c.pbw, c.pbh = e.mcusX*c.h, e.mcusY*c.v
		c.coef = make([]int16, c.pbw*c.pbh*64)
	}
}

// makeTables scales the Annex K quantisation tables by the libjpeg quality
// rule.
func (e *jpegEnc) makeTables() {
	q := e.opts.Quality
	scale := 200 - 2*q
	if q < 50 {
		scale = 5000 / q
	}
	for t, base := range [2]*[64]uint8{&jpegStdLumQuant, &jpegStdChromQuant} {
		for i, b := range base {
			v := (int(b)*scale + 50) / 100
			e.qt[t][i] = uint8(min(max(v, 1), 255))
		}
	}
}

// transform converts colour, downsamples chroma, and runs the forward DCT and
// quantisation over every block.
func (e *jpegEnc) transform(planes [][]uint8) {
	w, h := e.width, e.height
	if e.n == 3 {
		r, g, b := planes[0], planes[1], planes[2]
		parallelRows(e.par, len(r), int64(len(r))*3, func(lo, hi int) {
			r, g, b := r[lo:hi], g[lo:hi:hi], b[lo:hi:hi]
			g, b = g[:len(r)], b[:len(r)]
			for i := range r {
				R, G, B := int32(r[i]), int32(g[i]), int32(b[i])
				r[i] = uint8((19595*R + 38470*G + 7471*B + 32768) >> 16)
				g[i] = uint8((-11059*R - 21709*G + 32768*B + 128<<16 + 32767) >> 16)
				b[i] = uint8((32768*R - 27439*G - 5329*B + 128<<16 + 32767) >> 16)
			}
		})
	}
	if e.n == 4 {
		// CMYK is stored inverted (255 is no ink), as Adobe writes it.
		for _, p := range planes {
			for i := range p {
				p[i] = 255 - p[i]
			}
		}
	}
	for ci := 0; ci < e.n; ci++ {
		c := &e.comps[ci]
		pw, ph := c.pbw*8, c.pbh*8
		plane := make([]uint8, pw*ph)
		downsample(e.par, plane, pw, ph, planes[ci], w, h, c)
		q := &e.qt[c.tq]
		if e.n == 4 {
			q = &e.qt[0]
		}
		// Dividing by q*8 uses a reciprocal that is exact for every numerator
		// a transformed block can produce (below 2^29).
		var recip [64]int64
		var half [64]int32
		for i := range recip {
			d := int64(q[i]) * 8
			recip[i] = (1<<40 + d - 1) / d
			half[i] = int32(d / 2)
		}
		parallelRows(e.par, c.pbh, int64(c.pbh)*int64(c.pbw)*64, func(lo, hi int) {
			var blk [64]int32
			for by := lo; by < hi; by++ {
				for bx := 0; bx < c.pbw; bx++ {
					for r := 0; r < 8; r++ {
						row := plane[(by*8+r)*pw+bx*8:][:8]
						for k := 0; k < 8; k++ {
							blk[r*8+k] = int32(row[k]) - 128
						}
					}
					jpegFDCT(&blk)
					out := c.coef[(by*c.pbw+bx)*64:][:64]
					for i := 0; i < 64; i++ {
						v := blk[i]
						if v < 0 {
							out[i] = int16(-(int64(-v+half[i]) * recip[i] >> 40))
						} else {
							out[i] = int16(int64(v+half[i]) * recip[i] >> 40)
						}
					}
				}
			}
		})
	}
}

// downsample reduces the w by h plane src to the component's size (libjpeg's
// box filter with an alternating rounding bias, since T.81 leaves the filter
// open) and writes it, padded to pw by ph by replicating the last column and
// row, into dst.
func downsample(par int, dst []uint8, pw, ph int, src []uint8, w, h int, c *jpegEncComp) {
	parallelRows(par, c.ch, int64(c.ch)*int64(pw), func(y0, y1 int) {
		downsampleRows(dst, pw, src, w, h, c, y0, y1)
	})
	for y := c.ch; y < ph; y++ {
		copy(dst[y*pw:y*pw+pw], dst[(c.ch-1)*pw:c.ch*pw])
	}
}

// downsampleRows does rows y0 to y1 of downsample (each row depends only on
// the source).
func downsampleRows(dst []uint8, pw int, src []uint8, w, h int, c *jpegEncComp, y0, y1 int) {
	for y := y0; y < y1; y++ {
		d := dst[y*pw : y*pw+pw]
		switch {
		case c.subH == 1 && c.subV == 1:
			copy(d[:c.cw], src[y*w:y*w+w])
		case c.subV == 1:
			s := src[y*w : y*w+w]
			for x := 0; x < c.cw; x++ {
				x1 := min(2*x+1, w-1)
				d[x] = uint8((int32(s[2*x]) + int32(s[x1]) + int32(x&1)) >> 1)
			}
		case c.subH == 1:
			s0 := src[2*y*w : 2*y*w+w]
			s1 := s0
			if 2*y+1 < h {
				s1 = src[(2*y+1)*w : (2*y+2)*w]
			}
			bias := int32(y & 1)
			for x := 0; x < c.cw; x++ {
				d[x] = uint8((int32(s0[x]) + int32(s1[x]) + bias) >> 1)
			}
		default:
			s0 := src[2*y*w : 2*y*w+w]
			s1 := s0
			if 2*y+1 < h {
				s1 = src[(2*y+1)*w : (2*y+2)*w]
			}
			for x := 0; x < c.cw; x++ {
				x1 := min(2*x+1, w-1)
				d[x] = uint8((int32(s0[2*x]) + int32(s0[x1]) + int32(s1[2*x]) + int32(s1[x1]) + 1 + int32(x&1)) >> 2)
			}
		}
		for x := c.cw; x < pw; x++ {
			d[x] = d[c.cw-1]
		}
	}
}

// --- output -----------------------------------------------------------------

func (e *jpegEnc) u8(b ...byte) { e.out = append(e.out, b...) }
func (e *jpegEnc) u16(v int)    { e.out = append(e.out, byte(v>>8), byte(v)) }

func (e *jpegEnc) segment(marker byte, body []byte) {
	e.u8(0xFF, marker)
	e.u16(len(body) + 2)
	e.out = append(e.out, body...)
}

func (e *jpegEnc) write(img *Image) {
	e.u8(0xFF, 0xD8)
	e.header(img)
	if e.opts.Progressive {
		e.writeProgressive()
	} else {
		e.writeBaseline()
	}
	e.u8(0xFF, 0xD9)
}

func (e *jpegEnc) header(img *Image) {
	// JFIF (T.871) for gray and YCbCr, Adobe (Technical Note 5116) for CMYK.
	if e.n != 4 {
		jf := []byte{'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0}
		if ji, ok := img.Details.(*JPEGInfo); ok && ji.JFIF != nil {
			jf[7] = ji.JFIF.Units
			jf[8], jf[9] = byte(ji.JFIF.XDensity>>8), byte(ji.JFIF.XDensity)
			jf[10], jf[11] = byte(ji.JFIF.YDensity>>8), byte(ji.JFIF.YDensity)
		}
		e.segment(0xE0, jf)
	}
	if !e.opts.StripMetadata {
		md := &img.Metadata
		if len(md.Exif) > 0 && len(md.Exif) <= 65535-2-6 {
			e.segment(0xE1, append([]byte("Exif\x00\x00"), md.Exif...))
		}
		const xmpNS = "http://ns.adobe.com/xap/1.0/\x00"
		if len(md.XMP) > 0 && len(md.XMP) <= 65535-2-len(xmpNS) {
			e.segment(0xE1, append([]byte(xmpNS), md.XMP...))
		}
		if len(md.IPTC) > 0 && len(md.IPTC) <= 65535-2-32 {
			e.segment(0xED, jpegIPTCSegment(md.IPTC))
		}
		if icc := md.ICC; len(icc) > 0 {
			const per = 65535 - 2 - 14
			count := (len(icc) + per - 1) / per
			if count <= 255 {
				for i := 0; i < count; i++ {
					part := icc[i*per : min((i+1)*per, len(icc))]
					body := append([]byte("ICC_PROFILE\x00"), byte(i+1), byte(count))
					e.segment(0xE2, append(body, part...))
				}
			}
		}
	}
	if e.n == 4 {
		e.segment(0xEE, []byte{'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, 0})
	}
	nq := 1
	if e.n == 3 {
		nq = 2
	}
	for t := 0; t < nq; t++ {
		body := make([]byte, 65)
		body[0] = byte(t)
		for k := 0; k < 64; k++ {
			body[1+k] = e.qt[t][jpegNatural[k]]
		}
		e.segment(0xDB, body)
	}
	sof := byte(0xC0)
	if e.opts.Progressive {
		sof = 0xC2
	}
	body := []byte{8, byte(e.height >> 8), byte(e.height), byte(e.width >> 8), byte(e.width), byte(e.n)}
	for i := 0; i < e.n; i++ {
		c := &e.comps[i]
		body = append(body, byte(c.id), byte(c.h<<4|c.v), byte(c.tq))
		if e.n == 4 {
			body[len(body)-1] = 0
		}
	}
	e.segment(sof, body)
	if e.restart > 0 {
		e.segment(0xDD, []byte{byte(e.restart >> 8), byte(e.restart)})
	}
}

func (e *jpegEnc) dht(class, slot int, h *jpegEncHuff) {
	body := []byte{byte(class<<4 | slot)}
	body = append(body, h.bits[:]...)
	body = append(body, h.vals...)
	e.segment(0xC4, body)
}

// scanSpec describes one scan: its components and spectral selection.
type jpegScanSpec struct {
	comps          []int
	ss, se, ah, al int
}

func (e *jpegEnc) writeBaseline() {
	all := make([]int, e.n)
	for i := range all {
		all[i] = i
	}
	e.scan(jpegScanSpec{comps: all, ss: 0, se: 63}, !e.opts.StandardTables)
}

// writeProgressive follows libjpeg's standard progression: DC first with one
// bit of point transform, the first low frequencies of luma, the chroma bands,
// then refinement scans down to full precision.
func (e *jpegEnc) writeProgressive() {
	all := make([]int, e.n)
	for i := range all {
		all[i] = i
	}
	var specs []jpegScanSpec
	switch e.n {
	case 3:
		specs = []jpegScanSpec{
			{all, 0, 0, 0, 1},
			{[]int{0}, 1, 5, 0, 2},
			{[]int{2}, 1, 63, 0, 1},
			{[]int{1}, 1, 63, 0, 1},
			{[]int{0}, 6, 63, 0, 2},
			{[]int{0}, 1, 63, 2, 1},
			{all, 0, 0, 1, 0},
			{[]int{2}, 1, 63, 1, 0},
			{[]int{1}, 1, 63, 1, 0},
			{[]int{0}, 1, 63, 1, 0},
		}
	default:
		specs = []jpegScanSpec{{all, 0, 0, 0, 0}}
		for i := 0; i < e.n; i++ {
			specs = append(specs, jpegScanSpec{[]int{i}, 1, 63, 0, 0})
		}
	}
	for _, s := range specs {
		e.scan(s, true)
	}
}

// scan writes one scan. With optimise set, the Huffman tables are built from
// a counting pass over the same coding procedure; otherwise the standard
// tables are used.
func (e *jpegEnc) scan(s jpegScanSpec, optimise bool) {
	progressive := e.opts.Progressive
	needDC := s.ss == 0 && s.ah == 0
	needAC := s.ss > 0 || !progressive
	if optimise {
		e.freq = [8][257]int64{}
		e.count = true
		e.scanData(s)
		e.count = false
		for t := 0; t < 4; t++ {
			if needDC {
				if bits, vals := jpegOptimalTable(&e.freq[t]); len(vals) > 0 {
					e.dc[t].set(bits, vals)
				} else {
					e.dc[t] = jpegEncHuff{}
				}
			}
			if needAC {
				if bits, vals := jpegOptimalTable(&e.freq[4+t]); len(vals) > 0 {
					e.ac[t].set(bits, vals)
				} else {
					e.ac[t] = jpegEncHuff{}
				}
			}
		}
	} else {
		e.dc[0].set(stdDCLumBits, stdDCVals[:])
		e.dc[1].set(stdDCChromBits, stdDCVals[:])
		e.ac[0].set(stdACLumBits, stdACLumVals[:])
		e.ac[1].set(stdACChromBits, stdACChromVals[:])
	}
	// Define the tables this scan uses.
	var usedDC, usedAC [4]bool
	for _, ci := range s.comps {
		if needDC {
			usedDC[e.comps[ci].dcSlot] = true
		}
		if needAC {
			usedAC[e.comps[ci].acSlot] = true
		}
	}
	for t := 0; t < 4; t++ {
		if usedDC[t] {
			e.dht(0, t, &e.dc[t])
		}
		if usedAC[t] {
			e.dht(1, t, &e.ac[t])
		}
	}
	sos := []byte{byte(len(s.comps))}
	for _, ci := range s.comps {
		c := &e.comps[ci]
		sos = append(sos, byte(c.id), byte(c.dcSlot<<4|c.acSlot))
	}
	ss, se := s.ss, s.se
	sos = append(sos, byte(ss), byte(se), byte(s.ah<<4|s.al))
	e.segment(0xDA, sos)
	e.scanData(s)
}

// scanData runs the coding procedure over all MCUs of the scan, writing
// entropy-coded data, or only counting symbols when e.count is set.
func (e *jpegEnc) scanData(s jpegScanSpec) {
	e.acc, e.nb, e.eobrun = 0, 0, 0
	e.be = e.be[:0]
	for _, ci := range s.comps {
		e.comps[ci].pred = 0
	}
	single := len(s.comps) == 1
	mcuW, mcuH := e.mcusX, e.mcusY
	if single {
		c := &e.comps[s.comps[0]]
		mcuW, mcuH = c.bw, c.bh
	}
	if e.scanDataParallel(s, single, mcuW, mcuH) {
		return
	}
	rst := 0
	total := mcuW * mcuH
	for mcu := 0; mcu < total; mcu++ {
		if e.restart > 0 && mcu > 0 && mcu%e.restart == 0 {
			e.flushEOBRun()
			e.flushBits()
			if !e.count {
				e.u8(0xFF, byte(0xD0+rst&7))
			}
			rst++
			for _, ci := range s.comps {
				e.comps[ci].pred = 0
			}
		}
		my, mx := mcu/mcuW, mcu%mcuW
		if single {
			c := &e.comps[s.comps[0]]
			e.block(s, c, c.coef[(my*c.pbw+mx)*64:][:64])
			continue
		}
		for _, ci := range s.comps {
			c := &e.comps[ci]
			for v := 0; v < c.v; v++ {
				for h := 0; h < c.h; h++ {
					bx, by := mx*c.h+h, my*c.v+v
					e.block(s, c, c.coef[(by*c.pbw+bx)*64:][:64])
				}
			}
		}
	}
	e.flushEOBRun()
	e.flushBits()
}

func (e *jpegEnc) block(s jpegScanSpec, c *jpegEncComp, blk []int16) {
	switch {
	case !e.opts.Progressive:
		e.blockSeq(c, blk)
	case s.ss == 0 && s.ah == 0:
		e.blockDCFirst(c, blk, s.al)
	case s.ss == 0:
		e.putBits(uint32(blk[0]>>uint(s.al))&1, 1)
	case s.ah == 0:
		e.blockACFirst(c, blk, s.ss, s.se, s.al)
	default:
		e.blockACRefine(c, blk, s.ss, s.se, s.al)
	}
}

// --- bit and symbol output ---------------------------------------------------

func (e *jpegEnc) putBits(v uint32, n uint) {
	if e.count || n == 0 {
		return
	}
	e.acc = e.acc<<n | uint64(v)&(1<<n-1)
	e.nb += n
	for e.nb >= 8 {
		b := byte(e.acc >> (e.nb - 8))
		e.out = append(e.out, b)
		if b == 0xFF && !e.raw {
			e.out = append(e.out, 0) // byte stuffing, T.81 B.1.1.5
		}
		e.nb -= 8
	}
	e.acc &= 1<<e.nb - 1
}

// flushBits pads the last byte with one bits (T.81 F.1.2.3).
func (e *jpegEnc) flushBits() {
	if e.nb > 0 {
		e.putBits(0x7F, 8-e.nb)
	}
	e.acc, e.nb = 0, 0
}

func (e *jpegEnc) symDC(c *jpegEncComp, s int) {
	if e.count {
		e.freq[c.dcSlot][s]++
		return
	}
	h := &e.dc[c.dcSlot]
	e.putBits(uint32(h.code[s]), uint(h.size[s]))
}

func (e *jpegEnc) symAC(c *jpegEncComp, s int) {
	if e.count {
		e.freq[4+c.acSlot][s]++
		return
	}
	h := &e.ac[c.acSlot]
	e.putBits(uint32(h.code[s]), uint(h.size[s]))
}

func bitLen(v int) uint {
	n := uint(0)
	for v != 0 {
		n++
		v >>= 1
	}
	return n
}

// --- block coders -------------------------------------------------------------

func (e *jpegEnc) blockSeq(c *jpegEncComp, blk []int16) {
	diff := int(blk[0]) - c.pred
	c.pred = int(blk[0])
	e.dcDiff(c, diff)
	run := 0
	for k := 1; k < 64; k++ {
		v := int(blk[jpegNatural[k]])
		if v == 0 {
			run++
			continue
		}
		for run > 15 {
			e.symAC(c, 0xF0)
			run -= 16
		}
		a := v
		if v < 0 {
			a = -v
			v--
		}
		n := bitLen(a)
		e.symAC(c, run<<4|int(n))
		e.putBits(uint32(v), n)
		run = 0
	}
	if run > 0 {
		e.symAC(c, 0)
	}
}

func (e *jpegEnc) dcDiff(c *jpegEncComp, diff int) {
	a, v := diff, diff
	if diff < 0 {
		a = -diff
		v--
	}
	n := bitLen(a)
	e.symDC(c, int(n))
	e.putBits(uint32(v), n)
}

func (e *jpegEnc) blockDCFirst(c *jpegEncComp, blk []int16, al int) {
	v := int(blk[0]) >> uint(al)
	diff := v - c.pred
	c.pred = v
	e.dcDiff(c, diff)
}

// flushEOBRun writes the pending end-of-band run and the correction bits
// buffered with it (T.81 G.1.2.2 and G.1.2.3).
func (e *jpegEnc) flushEOBRun() {
	if e.eobrun > 0 {
		n := bitLen(e.eobrun) - 1
		e.eobSym(int(n) << 4)
		e.putBits(uint32(e.eobrun), n)
		e.eobrun = 0
	}
	for _, b := range e.be {
		e.putBits(uint32(b), 1)
	}
	e.be = e.be[:0]
}

// eobSym counts or writes an AC symbol of the component being coded.
func (e *jpegEnc) eobSym(s int) { e.symAC(e.cur, s) }

func (e *jpegEnc) blockACFirst(c *jpegEncComp, blk []int16, ss, se, al int) {
	e.cur = c
	r := 0
	for k := ss; k <= se; k++ {
		v := int(blk[jpegNatural[k]])
		var t, bits int
		if v < 0 {
			t = -v >> uint(al)
			bits = ^t
		} else {
			t = v >> uint(al)
			bits = t
		}
		if t == 0 {
			r++
			continue
		}
		e.flushEOBRun()
		for r > 15 {
			e.symAC(c, 0xF0)
			r -= 16
		}
		n := bitLen(t)
		e.symAC(c, r<<4|int(n))
		e.putBits(uint32(bits), n)
		r = 0
	}
	if r > 0 {
		e.eobrun++
		if e.eobrun == 0x7FFF {
			e.flushEOBRun()
		}
	}
}

func (e *jpegEnc) blockACRefine(c *jpegEncComp, blk []int16, ss, se, al int) {
	e.cur = c
	var absv [64]int
	eob := 0
	for k := ss; k <= se; k++ {
		v := int(blk[jpegNatural[k]])
		if v < 0 {
			v = -v
		}
		v >>= uint(al)
		absv[k] = v
		if v == 1 {
			eob = k
		}
	}
	r := 0
	var br []uint8
	for k := ss; k <= se; k++ {
		t := absv[k]
		if t == 0 {
			r++
			continue
		}
		for r > 15 && k <= eob {
			e.flushEOBRun()
			e.symAC(c, 0xF0)
			r -= 16
			for _, b := range br {
				e.putBits(uint32(b), 1)
			}
			br = br[:0]
		}
		if t > 1 {
			br = append(br, uint8(t&1))
			continue
		}
		e.flushEOBRun()
		e.symAC(c, r<<4|1)
		if blk[jpegNatural[k]] < 0 {
			e.putBits(0, 1)
		} else {
			e.putBits(1, 1)
		}
		for _, b := range br {
			e.putBits(uint32(b), 1)
		}
		br = br[:0]
		r = 0
	}
	if r > 0 || len(br) > 0 {
		e.eobrun++
		e.be = append(e.be, br...)
		if e.eobrun == 0x7FFF || len(e.be) > 900 {
			e.flushEOBRun()
		}
	}
}

// scanDataParallel codes a sequential scan without restart markers in bands
// of MCU rows on several goroutines and joins the bit streams, which gives
// exactly the bytes of the serial coder. A band's Huffman codes depend only
// on its coefficients and the DC value just before it, which is known from
// the coefficients of the row above. It reports whether it handled the scan.
func (e *jpegEnc) scanDataParallel(s jpegScanSpec, single bool, mcuW, mcuH int) bool {
	if e.opts.Progressive || e.restart > 0 || single || mcuH < 8 {
		return false
	}
	workers := min(workersFor(e.par), mcuH/4)
	if workers < 2 || mcuW*mcuH < 1024 {
		return false
	}
	segs := make([]*jpegEnc, workers)
	resizeParallel(workers, workers, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			r0, r1 := mcuH*i/workers, mcuH*(i+1)/workers
			se := *e
			se.out, se.acc, se.nb, se.raw = nil, 0, 0, true
			se.freq = [8][257]int64{}
			for _, ci := range s.comps {
				c := &se.comps[ci]
				c.pred = 0
				if r0 > 0 {
					// The last block of the previous MCU row in scan order.
					by, bx := r0*c.v-1, mcuW*c.h-1
					c.pred = int(c.coef[(by*c.pbw+bx)*64])
				}
			}
			for my := r0; my < r1; my++ {
				for mx := 0; mx < mcuW; mx++ {
					for _, ci := range s.comps {
						c := &se.comps[ci]
						for v := 0; v < c.v; v++ {
							for h := 0; h < c.h; h++ {
								bx, by := mx*c.h+h, my*c.v+v
								se.block(s, c, c.coef[(by*c.pbw+bx)*64:][:64])
							}
						}
					}
				}
			}
			segs[i] = &se
		}
	})
	for _, se := range segs {
		if e.count {
			for t := range e.freq {
				for k, v := range se.freq[t] {
					e.freq[t][k] += v
				}
			}
			continue
		}
		for _, b := range se.out {
			e.putBits(uint32(b), 8)
		}
		e.putBits(uint32(se.acc), se.nb)
	}
	e.flushEOBRun()
	e.flushBits()
	return true
}
