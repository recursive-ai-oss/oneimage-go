package vp8l

import (
	"errors"

	"recursiveai.org/go/oneimage/internal/par"
)

// Transform types (RFC 9649 section 4).
const (
	predictorTransform     = 0
	crossColorTransform    = 1
	subtractGreenTransform = 2
	colorIndexingTransform = 3
)

const (
	numLiteralCodes  = 256
	numLengthCodes   = 24
	numDistanceCodes = 40
	maxCacheBits     = 11
)

// Header is the information at the start of a lossless bitstream.
type Header struct {
	Width, Height int
	// HasAlpha is the stream's alpha_is_used hint. It does not change decoding.
	HasAlpha bool
}

// ReadHeader parses the five-byte header (section 3.3).
func ReadHeader(data []byte) (Header, error) {
	if len(data) < 5 {
		return Header{}, invalid("stream shorter than its header")
	}
	if data[0] != 0x2f {
		return Header{}, invalid("bad signature byte %#x", data[0])
	}
	b := uint32(data[1]) | uint32(data[2])<<8 | uint32(data[3])<<16 | uint32(data[4])<<24
	h := Header{
		Width:    int(b&0x3fff) + 1,
		Height:   int(b>>14&0x3fff) + 1,
		HasAlpha: b>>28&1 != 0,
	}
	if b>>29 != 0 {
		return Header{}, invalid("unknown version %d", b>>29)
	}
	return h, nil
}

type transform struct {
	kind  int
	bits  uint
	xsize int // width the transform operates on
	data  []uint32
}

type decoder struct {
	// workers caps the goroutines the inverse transforms use (0 means GOMAXPROCS).
	workers int
	br      *bitReader
	// budget bounds the pixels of the main image. A stream whose prefix codes
	// cost no bits can declare any size, so an image larger than the budget
	// fails with ErrBudget once it has decoded that many pixels, which keeps a
	// truncated stream a plain format error.
	budget int64
}

// ErrBudget reports a stream that would decode to more pixels than the
// caller budget allows.
var ErrBudget = errors.New("VP8L pixel budget exceeded")

// Decode decodes a complete lossless stream (header included) into ARGB
// pixels, one uint32 per pixel (alpha in the top byte). The pixel buffer
// grows with the data actually decoded, so a small file that declares a huge
// image fails before it allocates much.
func Decode(data []byte, budget int64, workers int) (Header, []uint32, error) {
	h, err := ReadHeader(data)
	if err != nil {
		return h, nil, err
	}
	d := &decoder{br: newBitReader(data[5:]), budget: budget, workers: workers}
	pix, err := d.decodeStream(h.Width, h.Height)
	return h, pix, err
}

// DecodeAlpha decodes the lossless stream of an ALPH chunk (no header; the
// size comes from the image) and returns the green channel of each pixel.
func DecodeAlpha(data []byte, w, h int, budget int64, workers int) ([]byte, error) {
	d := &decoder{br: newBitReader(data), budget: budget, workers: workers}
	pix, err := d.decodeStream(w, h)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(pix))
	for i, p := range pix {
		out[i] = byte(p >> 8)
	}
	return out, nil
}

// decodeStream reads the transforms and the entropy-coded image of a level-0
// stream and returns the final w*h pixels.
func (d *decoder) decodeStream(w, h int) ([]uint32, error) {
	br := d.br
	var tfs []transform
	var seen [4]bool
	xsize := w
	for br.bit() {
		kind := int(br.bits(2))
		if seen[kind] {
			return nil, invalid("transform %d used twice", kind)
		}
		seen[kind] = true
		t := transform{kind: kind, xsize: xsize}
		switch kind {
		case predictorTransform, crossColorTransform:
			t.bits = uint(br.bits(3)) + 2
			bw, bh := subSize(xsize, t.bits), subSize(h, t.bits)
			sub, err := d.decodeSub(bw, bh)
			if err != nil {
				return nil, err
			}
			t.data = sub
		case colorIndexingTransform:
			n := int(br.bits(8)) + 1
			pal, err := d.decodeSub(n, 1)
			if err != nil {
				return nil, err
			}
			// The palette is stored as differences from the previous entry.
			for i := 1; i < len(pal); i++ {
				pal[i] = addPixels(pal[i], pal[i-1])
			}
			var wb uint
			switch {
			case n <= 2:
				wb = 3
			case n <= 4:
				wb = 2
			case n <= 16:
				wb = 1
			}
			t.bits = wb
			size := 1 << (8 >> wb) // index range after unpacking
			if n < size {
				pal = append(pal, make([]uint32, size-n)...)
			}
			t.data = pal
			xsize = subSize(xsize, wb)
		}
		if br.eos() {
			return nil, invalid("stream truncated in the transforms")
		}
		tfs = append(tfs, t)
	}
	pix, err := d.decodeImage(xsize, h, true, true)
	if err != nil {
		return nil, err
	}
	for i := len(tfs) - 1; i >= 0; i-- {
		t := &tfs[i]
		switch t.kind {
		case predictorTransform:
			inversePredictor(pix, t.xsize, h, t.bits, t.data)
		case crossColorTransform:
			inverseCrossColor(d.workers, pix, t.xsize, h, t.bits, t.data)
		case subtractGreenTransform:
			par.Rows(d.workers, len(pix), int64(len(pix)), func(lo, hi int) {
				for i, p := range pix[lo:hi] {
					g := p >> 8 & 0xff
					rb := (p&0xff00ff + (g<<16 | g)) & 0xff00ff
					pix[lo+i] = p&0xff00ff00 | rb
				}
			})
		case colorIndexingTransform:
			pix = inversePalette(d.workers, pix, t.xsize, h, t.bits, t.data)
		}
	}
	return pix, nil
}

func subSize(n int, bits uint) int { return (n + 1<<bits - 1) >> bits }

func (d *decoder) decodeSub(w, h int) ([]uint32, error) {
	pix, err := d.decodeImage(w, h, false, false)
	if err != nil {
		return nil, err
	}
	return pix, nil
}

func addPixels(a, b uint32) uint32 {
	return (a&0xff00ff00+b&0xff00ff00)&0xff00ff00 | (a&0x00ff00ff+b&0x00ff00ff)&0x00ff00ff
}

// huffGroup is the five prefix codes used together (section 3.7.2.2).
type huffGroup struct {
	green, red, blue, alpha, dist huffCode
}

// decodeImage reads one entropy-coded image of w x h pixels: the colour
// cache, (for the main image) the meta prefix image, the prefix codes and the
// pixel data.
func (d *decoder) decodeImage(w, h int, main, budgeted bool) ([]uint32, error) {
	br := d.br
	cacheBits := uint(0)
	if br.bit() {
		cacheBits = uint(br.bits(4))
		if cacheBits < 1 || cacheBits > maxCacheBits {
			return nil, invalid("colour cache size %d", cacheBits)
		}
	}
	var meta []uint32
	var metaBits uint
	numGroups := 1
	var used []bool
	if main && br.bit() {
		metaBits = uint(br.bits(3)) + 2
		mw, mh := subSize(w, metaBits), subSize(h, metaBits)
		var err error
		meta, err = d.decodeImage(mw, mh, false, false)
		if err != nil {
			return nil, err
		}
		numGroups = 0
		for i, p := range meta {
			idx := int(p >> 8 & 0xffff)
			meta[i] = uint32(idx)
			if idx+1 > numGroups {
				numGroups = idx + 1
			}
		}
		used = make([]bool, numGroups)
		for _, idx := range meta {
			used[idx] = true
		}
	}
	greenSize := numLiteralCodes + numLengthCodes
	if cacheBits > 0 {
		greenSize += 1 << cacheBits
	}
	groups := make([]huffGroup, numGroups)
	lens := make([]uint8, greenSize)
	sizes := [5]int{greenSize, numLiteralCodes, numLiteralCodes, numLiteralCodes, numDistanceCodes}
	for g := range groups {
		build := used == nil || used[g]
		var codes [5]huffCode
		for k, n := range sizes {
			if err := d.readCodeLengths(lens[:n]); err != nil {
				return nil, err
			}
			if br.eos() {
				return nil, invalid("stream truncated in the prefix codes")
			}
			if !build {
				continue
			}
			c, err := buildCode(lens[:n])
			if err != nil {
				return nil, err
			}
			codes[k] = c
		}
		groups[g] = huffGroup{codes[0], codes[1], codes[2], codes[3], codes[4]}
	}
	limit := w * h
	if budgeted && int64(limit) > d.budget {
		limit = int(d.budget)
	}
	return d.readPixels(w, h, limit, groups, meta, metaBits, cacheBits)
}

var codeLengthOrder = [19]int{17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// readCodeLengths reads one prefix code's lengths (section 3.7.2.1).
func (d *decoder) readCodeLengths(lens []uint8) error {
	br := d.br
	for i := range lens {
		lens[i] = 0
	}
	if br.bit() { // simple code
		n := int(br.bits(1)) + 1
		first := 1
		if br.bit() {
			first = 8
		}
		s := int(br.bits(uint(first)))
		if s >= len(lens) {
			return invalid("symbol %d outside the alphabet", s)
		}
		lens[s] = 1
		if n == 2 {
			s2 := int(br.bits(8))
			if s2 >= len(lens) {
				return invalid("symbol %d outside the alphabet", s2)
			}
			lens[s2] = 1
		}
		return nil
	}
	var cl [19]uint8
	num := int(br.bits(4)) + 4
	for i := 0; i < num; i++ {
		cl[codeLengthOrder[i]] = uint8(br.bits(3))
	}
	clc, err := buildCode(cl[:])
	if err != nil {
		return err
	}
	maxSym := len(lens)
	if br.bit() {
		nb := 2 + 2*uint(br.bits(3))
		maxSym = 2 + int(br.bits(nb))
		if maxSym > len(lens) {
			return invalid("max_symbol %d beyond the alphabet", maxSym)
		}
	}
	prev := uint8(8)
	for sym := 0; sym < len(lens) && maxSym > 0; maxSym-- {
		if br.eos() {
			return invalid("stream truncated in code lengths")
		}
		c := clc.read(br)
		if c < 16 {
			lens[sym] = uint8(c)
			sym++
			if c != 0 {
				prev = uint8(c)
			}
			continue
		}
		var rep int
		var val uint8
		switch c {
		case 16:
			rep, val = 3+int(br.bits(2)), prev
		case 17:
			rep = 3 + int(br.bits(3))
		default:
			rep = 11 + int(br.bits(7))
		}
		if sym+rep > len(lens) {
			return invalid("code length repeat past the alphabet")
		}
		for ; rep > 0; rep-- {
			lens[sym] = val
			sym++
		}
	}
	return nil
}

// grow extends pix to at least n pixels (at most total), doubling so the
// cost stays linear in the data actually decoded.
func grow(pix []uint32, n, total int) []uint32 {
	if n <= len(pix) {
		return pix
	}
	c := len(pix) * 2
	if c < 1<<14 {
		c = 1 << 14
	}
	if c < n {
		c = n
	}
	if c > total {
		c = total
	}
	if c <= cap(pix) {
		return pix[:c]
	}
	np := make([]uint32, c)
	copy(np, pix)
	return np
}

func prefixValue(br *bitReader, prefix int) int {
	if prefix < 4 {
		return prefix + 1
	}
	extra := uint((prefix - 2) >> 1)
	off := (2 + prefix&1) << extra
	return off + int(br.bits(extra)) + 1
}

func (d *decoder) readPixels(w, h, limit int, groups []huffGroup, meta []uint32, metaBits, cacheBits uint) ([]uint32, error) {
	br := d.br
	total := w * h
	var pix []uint32
	// Reserve what the input can plausibly expand to (up to 256 pixels a byte,
	// 16 Mpx) in one allocation, so an ordinary image is not copied by every
	// doubling; a stream that declares more than that still grows with the
	// data it actually decodes.
	if n := min(total, len(br.buf)*256, 1<<24); n > 1<<14 {
		pix = make([]uint32, n)
	}
	var cache []uint32
	cacheShift := 32 - cacheBits
	if cacheBits > 0 {
		cache = make([]uint32, 1<<cacheBits)
	}
	metaW := 0
	var metaMask int
	if meta != nil {
		metaW = subSize(w, metaBits)
		metaMask = 1<<metaBits - 1
	}
	group := &groups[0]
	pos, x, y := 0, 0, 0
	cached := 0
	flush := func() {
		for ; cached < pos; cached++ {
			p := pix[cached]
			cache[(p*0x1e35a7bd)>>cacheShift] = p
		}
	}
	for pos < total {
		if pos >= limit {
			return nil, ErrBudget
		}
		if pos >= len(pix) {
			pix = grow(pix, pos+1, total)
		}
		if meta != nil && x&metaMask == 0 {
			group = &groups[meta[(y>>metaBits)*metaW+x>>metaBits]]
		}
		if br.eos() {
			return nil, invalid("pixel data truncated")
		}
		s := group.green.read(br)
		switch {
		case s < numLiteralCodes:
			r := group.red.read(br)
			b := group.blue.read(br)
			a := group.alpha.read(br)
			pix[pos] = uint32(a)<<24 | uint32(r)<<16 | uint32(s)<<8 | uint32(b)
			pos++
			x++
			if x == w {
				x = 0
				y++
			}
		case s < numLiteralCodes+numLengthCodes:
			length := prefixValue(br, s-numLiteralCodes)
			dcode := prefixValue(br, group.dist.read(br))
			dist := dcode
			if dcode <= len(distanceMap) {
				m := distanceMap[dcode-1]
				dist = int(m[0]) + int(m[1])*w
				if dist < 1 {
					dist = 1
				}
			} else {
				dist = dcode - len(distanceMap)
			}
			if dist > pos {
				return nil, invalid("backward reference before the start of the image")
			}
			if pos+length > total {
				return nil, invalid("backward reference past the end of the image")
			}
			pix = grow(pix, pos+length, total)
			if dist >= length {
				copy(pix[pos:pos+length], pix[pos-dist:])
			} else {
				for i := 0; i < length; i++ {
					pix[pos+i] = pix[pos+i-dist]
				}
			}
			pos += length
			x += length
			if x >= w {
				y += x / w
				x %= w
			}
			if pos < total && meta != nil && x&metaMask != 0 {
				group = &groups[meta[(y>>metaBits)*metaW+x>>metaBits]]
			}
		default:
			idx := s - numLiteralCodes - numLengthCodes
			if idx >= len(cache) {
				return nil, invalid("colour cache index out of range")
			}
			flush()
			pix[pos] = cache[idx]
			pos++
			x++
			if x == w {
				x = 0
				y++
			}
		}
	}
	if br.eos() {
		return nil, invalid("pixel data truncated")
	}
	return pix[:total], nil
}

// ---- inverse transforms ----

func avg2(a, b uint32) uint32 {
	return (a^b)&0xfefefefe>>1 + a&b
}

func clamp8(v int) uint32 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint32(v)
}

func selectPred(l, t, tl uint32) uint32 {
	pl := abs(int(t&0xff)-int(tl&0xff)) + abs(int(t>>8&0xff)-int(tl>>8&0xff)) +
		abs(int(t>>16&0xff)-int(tl>>16&0xff)) + abs(int(t>>24)-int(tl>>24))
	pt := abs(int(l&0xff)-int(tl&0xff)) + abs(int(l>>8&0xff)-int(tl>>8&0xff)) +
		abs(int(l>>16&0xff)-int(tl>>16&0xff)) + abs(int(l>>24)-int(tl>>24))
	if pl < pt {
		return l
	}
	return t
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func clampAddSubFull(a, b, c uint32) uint32 {
	return clamp8(int(a&0xff)+int(b&0xff)-int(c&0xff)) |
		clamp8(int(a>>8&0xff)+int(b>>8&0xff)-int(c>>8&0xff))<<8 |
		clamp8(int(a>>16&0xff)+int(b>>16&0xff)-int(c>>16&0xff))<<16 |
		clamp8(int(a>>24)+int(b>>24)-int(c>>24))<<24
}

func clampAddSubHalf(a, b uint32) uint32 {
	h := func(x, y int) uint32 { return clamp8(x + (x-y)/2) }
	return h(int(a&0xff), int(b&0xff)) |
		h(int(a>>8&0xff), int(b>>8&0xff))<<8 |
		h(int(a>>16&0xff), int(b>>16&0xff))<<16 |
		h(int(a>>24), int(b>>24))<<24
}

// predict returns the predictor of the given mode (section 4.1) for the
// neighbours l, t, tr and tl.
func predict(mode uint32, l, t, tr, tl uint32) uint32 {
	switch mode {
	case 1:
		return l
	case 2:
		return t
	case 3:
		return tr
	case 4:
		return tl
	case 5:
		return avg2(avg2(l, tr), t)
	case 6:
		return avg2(l, tl)
	case 7:
		return avg2(l, t)
	case 8:
		return avg2(tl, t)
	case 9:
		return avg2(t, tr)
	case 10:
		return avg2(avg2(l, tl), avg2(t, tr))
	case 11:
		return selectPred(l, t, tl)
	case 12:
		return clampAddSubFull(l, t, tl)
	case 13:
		return clampAddSubHalf(avg2(l, t), tl)
	}
	return 0xff000000
}

func inversePredictor(pix []uint32, w, h int, bits uint, data []uint32) {
	if len(pix) < w*h {
		return
	}
	pix[0] = addPixels(pix[0], 0xff000000)
	for x := 1; x < w; x++ {
		pix[x] = addPixels(pix[x], pix[x-1])
	}
	tw := subSize(w, bits)
	for y := 1; y < h; y++ {
		row := pix[y*w : (y+1)*w]
		up := pix[(y-1)*w : y*w+1]
		row[0] = addPixels(row[0], up[0])
		for tx := 0; tx*(1<<bits) < w; tx++ {
			mode := data[(y>>bits)*tw+tx] >> 8 & 0xf
			x0 := tx << bits
			x1 := x0 + 1<<bits
			if x1 > w {
				x1 = w
			}
			if x0 == 0 {
				x0 = 1
			}
			switch mode {
			case 0:
				for x := x0; x < x1; x++ {
					row[x] = addPixels(row[x], 0xff000000)
				}
			case 1:
				for x := x0; x < x1; x++ {
					row[x] = addPixels(row[x], row[x-1])
				}
			case 2:
				for x := x0; x < x1; x++ {
					row[x] = addPixels(row[x], up[x])
				}
			case 3:
				for x := x0; x < x1; x++ {
					row[x] = addPixels(row[x], up[x+1])
				}
			case 4:
				for x := x0; x < x1; x++ {
					row[x] = addPixels(row[x], up[x-1])
				}
			case 5:
				l := row[x0-1]
				for x := x0; x < x1; x++ {
					l = addPixels(row[x], avg2(avg2(l, up[x+1]), up[x]))
					row[x] = l
				}
			case 6:
				l := row[x0-1]
				for x := x0; x < x1; x++ {
					l = addPixels(row[x], avg2(l, up[x-1]))
					row[x] = l
				}
			case 7:
				l := row[x0-1]
				for x := x0; x < x1; x++ {
					l = addPixels(row[x], avg2(l, up[x]))
					row[x] = l
				}
			case 8:
				for x := x0; x < x1; x++ {
					row[x] = addPixels(row[x], avg2(up[x-1], up[x]))
				}
			case 9:
				for x := x0; x < x1; x++ {
					row[x] = addPixels(row[x], avg2(up[x], up[x+1]))
				}
			case 10:
				l := row[x0-1]
				for x := x0; x < x1; x++ {
					l = addPixels(row[x], avg2(avg2(l, up[x-1]), avg2(up[x], up[x+1])))
					row[x] = l
				}
			case 11:
				l := row[x0-1]
				for x := x0; x < x1; x++ {
					l = addPixels(row[x], selectPred(l, up[x], up[x-1]))
					row[x] = l
				}
			case 12:
				l := row[x0-1]
				for x := x0; x < x1; x++ {
					l = addPixels(row[x], clampAddSubFull(l, up[x], up[x-1]))
					row[x] = l
				}
			case 13:
				l := row[x0-1]
				for x := x0; x < x1; x++ {
					l = addPixels(row[x], clampAddSubHalf(avg2(l, up[x]), up[x-1]))
					row[x] = l
				}
			default:
				// Modes 14 and 15 predict opaque black.
				for x := x0; x < x1; x++ {
					row[x] = addPixels(row[x], 0xff000000)
				}
			}
		}
	}
}

func inverseCrossColor(workers int, pix []uint32, w, h int, bits uint, data []uint32) {
	tw := subSize(w, bits)
	par.Rows(workers, h, int64(w)*int64(h), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			row := pix[y*w : (y+1)*w]
			for tx := 0; tx*(1<<bits) < w; tx++ {
				e := data[(y>>bits)*tw+tx]
				g2r, g2b, r2b := int8(e), int8(e>>8), int8(e>>16)
				x0 := tx << bits
				x1 := x0 + 1<<bits
				if x1 > w {
					x1 = w
				}
				for x := x0; x < x1; x++ {
					p := row[x]
					g := int8(p >> 8)
					r := int(p>>16&0xff) + (int(g2r)*int(g))>>5
					b := int(p&0xff) + (int(g2b)*int(g))>>5
					b += (int(r2b) * int(int8(r))) >> 5
					row[x] = p&0xff00ff00 | uint32(r&0xff)<<16 | uint32(b&0xff)
				}
			}
		}
	})
}

// inversePalette expands palette indices (bundled 1<<wbits to a pixel) to
// colours; an index outside the table gives transparent black because the
// palette was padded with zeros to the full index range.
func inversePalette(workers int, pix []uint32, w, h int, wbits uint, pal []uint32) []uint32 {
	out := make([]uint32, w*h)
	if wbits == 0 {
		par.Rows(workers, w*h, int64(w*h), func(lo, hi int) {
			for i, p := range pix[lo:hi] {
				out[lo+i] = pal[p>>8&0xff]
			}
		})
		return out
	}
	pw := subSize(w, wbits)
	per := 1 << wbits
	bpp := uint(8) >> wbits
	mask := uint32(1)<<bpp - 1
	par.Rows(workers, h, int64(w)*int64(h), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			src := pix[y*pw : (y+1)*pw]
			dst := out[y*w : (y+1)*w]
			for x := range dst {
				v := src[x>>wbits] >> 8 & 0xff
				dst[x] = pal[v>>(bpp*uint(x&(per-1)))&mask]
			}
		}
	})
	return out
}
