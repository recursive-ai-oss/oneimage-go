package psd

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/flate"
)

// reader walks a byte slice; the first overrun sets err and every later read
// returns zeros, so parsers check err once per structure.
type reader struct {
	d   []byte
	p   int
	err error
}

func (r *reader) fail() {
	if r.err == nil {
		r.err = fmtErr("the data ends inside a field")
	}
}

func (r *reader) take(n int64) []byte {
	if n < 0 || n > int64(len(r.d)-r.p) {
		r.fail()
		r.p = len(r.d)
		return nil
	}
	b := r.d[r.p : r.p+int(n)]
	r.p += int(n)
	return b
}

func (r *reader) left() int { return len(r.d) - r.p }
func (r *reader) u8() uint8 {
	b := r.take(1)
	if b == nil {
		return 0
	}
	return b[0]
}
func (r *reader) u16() uint16 {
	b := r.take(2)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint16(b)
}
func (r *reader) u32() uint32 {
	b := r.take(4)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint32(b)
}
func (r *reader) i32() int32 { return int32(r.u32()) }
func (r *reader) u64() uint64 {
	b := r.take(8)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint64(b)
}
func (r *reader) f64() float64 { return math.Float64frombits(r.u64()) }

// length reads a 4-byte length, or an 8-byte one when large.
func (r *reader) length(large bool) int64 {
	if large {
		v := r.u64()
		if v > math.MaxInt64 {
			r.fail()
			return -1
		}
		return int64(v)
	}
	return int64(r.u32())
}

// largeKeys are the tagged blocks whose length is 8 bytes in a PSB
// (the specification's list under "Additional Layer Information").
var largeKeys = map[string]bool{"LMsk": true, "Lr16": true, "Lr32": true, "Layr": true, "Mt16": true, "Mt32": true,
	"Mtrn": true, "Alph": true, "FMsk": true, "lnk2": true, "FEid": true, "FXid": true, "PxSD": true}

// budget counts the bytes of blocks and resources against the limits.
type budget struct {
	lim   Limits
	total int64
}

func (b *budget) add(n int64) error {
	if n > b.lim.MaxBlobBytes {
		return limitErr("block bytes", n, b.lim.MaxBlobBytes)
	}
	b.total += n
	if b.total > b.lim.MaxTotalBlobBytes {
		return limitErr("total block bytes", b.total, b.lim.MaxTotalBlobBytes)
	}
	return nil
}

func isSig(b []byte) bool { return bytes.Equal(b, []byte("8BIM")) || bytes.Equal(b, []byte("8B64")) }

// parseBlocks reads tagged blocks until the data ends or no signature follows.
// Writers pad block data to 2 or 4 bytes (the specification says even); the
// padding is the one that puts the next signature in place.
func parseBlocks(d []byte, large bool, bud *budget) (blocks []Block, tail []byte, err error) {
	r := &reader{d: d}
	for r.left() >= 12 {
		start := r.p
		sig := r.take(4)
		if !isSig(sig) {
			r.p = start
			break
		}
		key := string(r.take(4))
		isLarge := sig[2] == '6'
		n := r.length(isLarge || (large && largeKeys[key]))
		if r.err != nil || n > int64(r.left()) {
			return blocks, nil, fmtErr("a tagged block runs past its section")
		}
		if err := bud.add(n); err != nil {
			return nil, nil, err
		}
		body := r.take(n)
		pad := 0
		for _, p := range [...]int{4, 2, 1} {
			q := r.p + int((int64(p)-n%int64(p))%int64(p))
			if q == len(d) || (q+4 <= len(d) && isSig(d[q:q+4])) {
				r.p = min(q, len(d))
				if p != 1 {
					pad = p
				}
				break
			}
			if p == 1 {
				pad = 1
			}
		}
		blocks = append(blocks, Block{Key: key, Data: body, Large: isLarge, pad: pad, sig: string(sig)})
	}
	if r.p < len(d) {
		tail = d[r.p:]
	}
	return blocks, tail, nil
}

// rawChan is a layer channel as stored: its id and the bytes after the
// compression code's position (the whole channel, code included).
type rawChan struct {
	id   int
	data []byte
}

// rawLayer is a layer record with its channel data, before interpretation.
type rawLayer struct {
	top, left, bottom, right int
	chans                    []rawChan
	blendKey                 string
	opacity, clip, flags     uint8
	maskData                 []byte
	ranges                   []byte
	name                     []byte
	blocks                   []Block
}

func (l *rawLayer) w() int { return max(l.right-l.left, 0) }
func (l *rawLayer) h() int { return max(l.bottom-l.top, 0) }
func (l *rawLayer) block(key string) *Block {
	for i := range l.blocks {
		if l.blocks[i].Key == key {
			return &l.blocks[i]
		}
	}
	return nil
}

// header is the file header.
type header struct {
	large       bool
	channels    int
	w, h, depth int
	mode        ColorMode
}

// parsed is the container of a document, with every section located.
type parsed struct {
	par        int // goroutines for plane decoding; 0 means the process default
	hdr        header
	colorData  []byte
	resources  []Resource
	resTail    []byte
	layers     []rawLayer
	alphaFirst bool  // negative layer count: the first extra channel is transparency
	size       int   // the bytes of the file
	pixels     int64 // the pixels of the layers and masks, against MaxTotalPixels
	layerInfo  bool  // the document has a layer info section
	infoBlock  string
	globalMask []byte
	docBlocks  []Block
	docTail    []byte
	image      []byte // the image data section, compression code included
}

var resSigs = map[string]bool{"8BIM": true, "MeSa": true, "PHUT": true, "AgHg": true, "DCSR": true}

// parseContainer reads everything but pixel data. Layer channel data stays
// as slices of d.
func parseContainer(d []byte, lim Limits, ilim oneimage.Limits, wantLayers bool) (*parsed, error) {
	r := &reader{d: d}
	if string(r.take(4)) != "8BPS" {
		return nil, fmtErr("not a Photoshop document: the signature is not 8BPS")
	}
	p := &parsed{size: len(d)}
	version := r.u16()
	if r.err == nil && version != 1 && version != 2 {
		return nil, fmtErr("version %d is neither 1 (PSD) nor 2 (PSB)", version)
	}
	p.hdr.large = version == 2
	r.take(6)
	p.hdr.channels = int(r.u16())
	hh, ww := r.u32(), r.u32()
	p.hdr.depth = int(r.u16())
	p.hdr.mode = ColorMode(r.u16())
	if r.err != nil {
		return nil, r.err
	}
	maxSide := uint32(30000)
	if p.hdr.large {
		maxSide = 300000
	}
	if p.hdr.channels < 1 || p.hdr.channels > 56 || ww < 1 || hh < 1 || ww > maxSide || hh > maxSide {
		return nil, fmtErr("the header's channel count or size is outside the specification's ranges")
	}
	switch p.hdr.depth {
	case 1, 8, 16, 32:
	default:
		return nil, fmtErr("bit depth %d is not 1, 8, 16 or 32", p.hdr.depth)
	}
	switch p.hdr.mode {
	case ModeBitmap, ModeGrayscale, ModeIndexed, ModeRGB, ModeCMYK, ModeMultichannel, ModeDuotone, ModeLab:
	default:
		return nil, fmtErr("colour mode %d is not one the specification lists", int(p.hdr.mode))
	}
	if p.hdr.mode == ModeMultichannel {
		return nil, unsupportedErr("multichannel documents")
	}
	if (p.hdr.mode == ModeBitmap) != (p.hdr.depth == 1) {
		return nil, fmtErr("bit depth %d does not fit colour mode %s", p.hdr.depth, p.hdr.mode)
	}
	p.hdr.w, p.hdr.h = int(ww), int(hh)
	if err := ilim.CheckFrame(Name, p.hdr.w, p.hdr.h); err != nil {
		return nil, err
	}

	bud := &budget{lim: lim}
	n := r.u32()
	p.colorData = r.take(int64(n))
	rs := &reader{d: r.take(int64(r.u32()))}
	if r.err != nil {
		return nil, r.err
	}
	for rs.left() >= 12 {
		start := rs.p
		sig := string(rs.take(4))
		if !resSigs[sig] {
			rs.p = start
			break
		}
		id := rs.u16()
		nl := int(rs.u8())
		name := rs.take(int64(nl))
		rs.take(int64((nl + 1) % 2))
		size := int64(rs.u32())
		if rs.err != nil || size > int64(rs.left()) {
			return nil, fmtErr("an image resource runs past its section")
		}
		if err := bud.add(size); err != nil {
			return nil, err
		}
		body := rs.take(size)
		rs.take(size % 2)
		p.resources = append(p.resources, Resource{ID: int(id), Name: latin1(name), Data: body, sig: sig})
		if rs.err != nil { // a missing final pad byte is tolerated
			rs.err = nil
			rs.p = len(rs.d)
		}
	}
	if rs.p < len(rs.d) {
		p.resTail = rs.d[rs.p:]
	}

	lmLen := r.length(p.hdr.large)
	if r.err != nil || lmLen > int64(r.left()) {
		return nil, fmtErr("the layer and mask section runs past the end of the file")
	}
	lm := &reader{d: r.take(lmLen)}
	p.image = d[r.p:]
	if lm.left() > 0 {
		if err := p.parseLayerSection(lm, lim, ilim, bud, wantLayers); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func latin1(b []byte) string {
	rs := make([]rune, len(b))
	for i, c := range b {
		rs[i] = rune(c)
	}
	return string(rs)
}

func (p *parsed) parseLayerSection(lm *reader, lim Limits, ilim oneimage.Limits, bud *budget, wantLayers bool) error {
	large := p.hdr.large
	infoLen := lm.length(large)
	if lm.err != nil || infoLen > int64(lm.left()) {
		return fmtErr("the layer info runs past its section")
	}
	info := lm.take(infoLen)
	if lm.left() >= 4 {
		gl := int64(lm.u32())
		p.globalMask = lm.take(gl)
		if lm.err != nil {
			return fmtErr("the global layer mask info runs past its section")
		}
	}
	var err error
	p.docBlocks, p.docTail, err = parseBlocks(lm.d[lm.p:], large, bud)
	if err != nil {
		return err
	}
	if len(info) == 0 {
		// 16- and 32-bit files keep the layer info in a tagged block of the same layout.
		for _, b := range p.docBlocks {
			if b.Key == "Lr16" || b.Key == "Lr32" || b.Key == "Layr" {
				info, p.infoBlock = b.Data, b.Key
				break
			}
		}
	}
	if len(info) >= 2 {
		p.alphaFirst = int16(binary.BigEndian.Uint16(info)) < 0
	}
	if len(info) == 0 || !wantLayers {
		p.layerInfo = len(info) != 0
		return nil
	}
	p.layerInfo = true
	ir := &reader{d: info}
	cnt := int(int16(ir.u16()))
	if cnt < 0 {
		cnt = -cnt
	}
	if cnt > lim.MaxLayers {
		return limitErr("layers", int64(cnt), int64(lim.MaxLayers))
	}
	if ir.err != nil {
		return ir.err
	}
	p.layers = make([]rawLayer, 0, min(cnt, 1024))
	var totalPix int64
	var zipBytes int64
	type chlen struct {
		id    int
		len   int64
		bytes int64 // what the channel decodes to
	}
	var lens [][]chlen
	var decoded int64
	for i := 0; i < cnt; i++ {
		var l rawLayer
		l.top, l.left, l.bottom, l.right = int(ir.i32()), int(ir.i32()), int(ir.i32()), int(ir.i32())
		nch := int(ir.u16())
		cls := make([]chlen, 0, min(nch, 64))
		for c := 0; c < nch && ir.err == nil; c++ {
			id := int(int16(ir.u16()))
			cls = append(cls, chlen{id, ir.length(large), 0})
		}
		if string(ir.take(4)) != "8BIM" && ir.err == nil {
			return fmtErr("a layer record lacks the 8BIM blend signature")
		}
		l.blendKey = string(ir.take(4))
		l.opacity, l.clip, l.flags = ir.u8(), ir.u8(), ir.u8()
		ir.take(1)
		ex := &reader{d: ir.take(int64(ir.u32()))}
		if ir.err != nil {
			return ir.err
		}
		l.maskData = ex.take(int64(ex.u32()))
		l.ranges = ex.take(int64(ex.u32()))
		nl := int(ex.u8())
		l.name = ex.take(int64(nl))
		ex.take(int64((4 - (nl+1)%4) % 4))
		if ex.err != nil {
			// a record whose extra data is cut short keeps what was read
			ex.err = nil
		}
		if ex.p <= len(ex.d) {
			var blocks []Block
			blocks, _, err = parseBlocks(ex.d[min(ex.p, len(ex.d)):], large, bud)
			if err != nil {
				return err
			}
			l.blocks = blocks
		}
		w, h := l.w(), l.h()
		if w > 0 && h > 0 {
			if err := ilim.CheckFrame(Name, w, h); err != nil {
				return err
			}
			totalPix += int64(w) * int64(h)
			if totalPix > ilim.MaxTotalPixels {
				return limitErr("total layer pixels", totalPix, ilim.MaxTotalPixels)
			}
		}
		l.chans = make([]rawChan, len(cls))
		for c := range cls {
			l.chans[c].id = cls[c].id
			if cls[c].len < 0 {
				return fmtErr("a channel length is out of range")
			}
		}
		// Decoded sizes are checked before any channel is decoded.
		var mh maskHeader
		mok := false
		if len(l.maskData) >= 18 {
			mh, mok = parseMaskHeader(l.maskData)
		}
		for c, ch := range l.chans {
			cw, chh := l.w(), l.h()
			if ch.id == -2 && mok {
				cw, chh = mh.rect.Dx(), mh.rect.Dy()
			} else if ch.id == -3 && mok && mh.hasReal {
				cw, chh = mh.realRect.Dx(), mh.realRect.Dy()
			}
			if cw <= 0 || chh <= 0 {
				continue
			}
			if err := ilim.CheckFrame(Name, cw, chh); err != nil {
				return err
			}
			if ch.id == -2 || ch.id == -3 {
				totalPix += int64(cw) * int64(chh)
				if totalPix > ilim.MaxTotalPixels {
					return limitErr("total layer pixels", totalPix, ilim.MaxTotalPixels)
				}
			}
			n := int64(rowBytes(cw, p.hdr.depth)) * int64(chh)
			if n > lim.MaxChannelBytes {
				return limitErr("channel bytes", n, lim.MaxChannelBytes)
			}
			cls[c].bytes = n
			decoded += n
			if decoded > lim.MaxDecodedChannelBytes {
				return limitErr("decoded channel bytes", decoded, lim.MaxDecodedChannelBytes)
			}
		}
		lens = append(lens, cls)
		p.layers = append(p.layers, l)
	}
	// The channel data of every layer follows all the records.
	for i := range p.layers {
		for c, cl := range lens[i] {
			if cl.len > int64(ir.left()) {
				return fmtErr("channel data runs past the layer info")
			}
			data := ir.take(cl.len)
			p.layers[i].chans[c].data = data
			if len(data) >= 2 && data[0] == 0 && (data[1] == 2 || data[1] == 3) {
				zipBytes += cl.bytes
			}
		}
	}
	// Deflate can expand a thousandfold, so a small file may ask for any amount.
	if zipBytes > lim.MaxZIPLayerBytes && zipBytes/100 >= int64(p.size) {
		return limitErr("ZIP layer bytes", zipBytes, max(lim.MaxZIPLayerBytes, 100*int64(p.size)))
	}
	p.pixels = totalPix
	return nil
}

// ---- channel decoding

func rowBytes(w, depth int) int {
	if depth == 1 {
		return (w + 7) / 8
	}
	return w * depth / 8
}

// unpackBits expands PackBits data to exactly want bytes.
func unpackBits(dst, src []byte) error {
	o := 0
	for i := 0; o < len(dst); {
		if i >= len(src) {
			return fmtErr("a run-length row ends early")
		}
		n := int(int8(src[i]))
		i++
		switch {
		case n >= 0:
			c := n + 1
			if i+c > len(src) || o+c > len(dst) {
				return fmtErr("a run-length literal overruns its row")
			}
			copy(dst[o:], src[i:i+c])
			i += c
			o += c
		case n != -128:
			c := 1 - n
			if i >= len(src) || o+c > len(dst) {
				return fmtErr("a run-length run overruns its row")
			}
			b := src[i]
			i++
			r := dst[o : o+c]
			r[0] = b
			// Fill by doubling: copy what is already written over what is not.
			for n := 1; n < len(r); n *= 2 {
				copy(r[n:], r[:n])
			}
			o += c
		}
	}
	return nil
}

// undoPrediction reverses ZIP-with-prediction in place: rows hold differences
// between neighbouring samples (bytes at 8 bits, big-endian words at 16 bits,
// and at 32 bits the row's bytes grouped by significance after the byte
// differences).
func undoPrediction(plane []byte, w, h, depth int) {
	rb := rowBytes(w, depth)
	var tmp []byte
	if depth == 32 {
		tmp = make([]byte, rb)
	}
	for y := 0; y < h; y++ {
		row := plane[y*rb : (y+1)*rb]
		switch depth {
		case 16:
			for i := 2; i+1 < rb; i += 2 {
				v := binary.BigEndian.Uint16(row[i:]) + binary.BigEndian.Uint16(row[i-2:])
				binary.BigEndian.PutUint16(row[i:], v)
			}
		default:
			for i := 1; i < rb; i++ {
				row[i] += row[i-1]
			}
		}
		if depth == 32 {
			for x := 0; x < w; x++ {
				for b := 0; b < 4; b++ {
					tmp[x*4+b] = row[b*w+x]
				}
			}
			copy(row, tmp)
		}
	}
}

// inflateExact inflates a zlib stream into dst, which it must fill exactly.
// Extra bytes after the stream are ignored; a bomb stops at the expansion
// ratio.
func inflateExact(dst, src []byte, ratio float64) error {
	z := flate.NewZlibReader(bytes.NewReader(src))
	z.SetLimits(int64(len(dst))+1, ratio)
	if _, err := io.ReadFull(z, dst); err != nil {
		if errors.Is(err, flate.ErrLimit) {
			return limitErr("expansion ratio", 0, int64(ratio))
		}
		return fmtErr("a ZIP channel does not inflate to the channel's size")
	}
	return nil
}

// decodePlane decodes one channel's samples (big-endian rows) from data, the
// bytes after the compression code. It checks the stored and decoded sizes
// before allocating.
func decodePlane(code int, data []byte, w, h, depth int, large bool, lim Limits, ilim oneimage.Limits) ([]byte, error) {
	rb := rowBytes(w, depth)
	total := int64(rb) * int64(h)
	if total > ilim.MaxFrameBytes {
		return nil, limitErr("channel bytes", total, ilim.MaxFrameBytes)
	}
	if total == 0 {
		return nil, nil
	}
	switch code {
	case 0:
		if int64(len(data)) < total {
			return nil, fmtErr("a raw channel is shorter than its size")
		}
		return data[:total:total], nil
	case 1:
		cs := 2
		if large {
			cs = 4
		}
		if int64(len(data)) < int64(cs)*int64(h) {
			return nil, fmtErr("a run-length channel ends inside its row counts")
		}
		out := make([]byte, total)
		pos := cs * h
		for y := 0; y < h; y++ {
			var n int
			if large {
				n = int(binary.BigEndian.Uint32(data[y*4:]))
			} else {
				n = int(binary.BigEndian.Uint16(data[y*2:]))
			}
			if n > len(data)-pos {
				return nil, fmtErr("a run-length row runs past the channel")
			}
			if err := unpackBits(out[y*rb:(y+1)*rb], data[pos:pos+n]); err != nil {
				return nil, err
			}
			pos += n
		}
		return out, nil
	case 2, 3:
		out := make([]byte, total)
		if err := inflateExact(out, data, ilim.MaxExpansionRatio); err != nil {
			return nil, err
		}
		if code == 3 {
			undoPrediction(out, w, h, depth)
		}
		return out, nil
	}
	return nil, fmtErr("unknown compression code %d", code)
}

// channelPlane decodes a stored layer channel (compression code first).
func channelPlane(c rawChan, w, h, depth int, large bool, lim Limits, ilim oneimage.Limits) ([]byte, error) {
	if len(c.data) < 2 {
		return nil, fmtErr("a channel has no compression code")
	}
	if w <= 0 || h <= 0 {
		return nil, nil
	}
	return decodePlane(int(binary.BigEndian.Uint16(c.data)), c.data[2:], w, h, depth, large, lim, ilim)
}
