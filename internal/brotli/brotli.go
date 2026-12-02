// Package brotli decodes Brotli streams (RFC 7932). It only decodes, it
// reads from memory, and the output buffer is the window: back-references copy
// from what was already produced.
//
// The input is untrusted. Output grows with the data actually produced and
// never to a size the stream announces, and Decode stops at the caller's
// limit, so a few bytes cannot ask for gigabytes.
package brotli

import (
	_ "embed"
	"errors"
	"math/bits"
)

// ErrCorrupt reports a stream that breaks the format.
var ErrCorrupt = errors.New("brotli: corrupt stream")

// ErrLimit reports output that would pass the limit given to Decode.
var ErrLimit = errors.New("brotli: output limit exceeded")

//go:embed dict.bin
var dictData []byte

type transform struct {
	prefix string
	kind   uint8
	suffix string
}

// RFC 7932 section 8: bit depth of the number of dictionary words per length.
var dictBits = [25]uint8{0, 0, 0, 0, 10, 10, 11, 11, 10, 10, 10, 10, 10, 9, 9, 8, 7, 7, 8, 7, 7, 6, 6, 5, 5}

var dictOffset [26]int

func init() {
	for l := 0; l < 25; l++ {
		n := 0
		if l >= 4 {
			n = 1 << dictBits[l]
		}
		dictOffset[l+1] = dictOffset[l] + l*n
	}
}

// RFC 7932 section 5: insert length codes and copy length codes, as base and
// extra bit counts.
var insertBase = [24]uint32{0, 1, 2, 3, 4, 5, 6, 8, 10, 14, 18, 26, 34, 50, 66, 98, 130, 194, 322, 578, 1090, 2114, 6210, 22594}
var insertExtra = [24]uint8{0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 12, 14, 24}
var copyBase = [24]uint32{2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 14, 18, 22, 30, 38, 54, 70, 102, 134, 198, 326, 582, 1094, 2118}
var copyExtra = [24]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 24}

// RFC 7932 section 6: block count codes.
var blockBase = [26]uint32{1, 5, 9, 13, 17, 25, 33, 41, 49, 65, 81, 97, 113, 145, 177, 209, 241, 305, 369, 497, 753, 1265, 2289, 4337, 8433, 16625}
var blockExtra = [26]uint8{2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 7, 8, 9, 10, 11, 12, 13, 24}

// insertCopyRanges maps the cell of the table in section 5 (symbol>>6) to the
// first insert length code and first copy length code of the cell.
var insertCopyRanges = [11][2]uint8{
	{0, 0}, {0, 8}, {0, 0}, {0, 8}, {8, 0}, {8, 8}, {0, 16}, {16, 0}, {8, 16}, {16, 8}, {16, 16},
}

// bitReader reads bits least significant first. Reading past the end sets
// eof and yields zeros, so callers check eof where a decision depends on it.
type bitReader struct {
	data []byte
	pos  int
	acc  uint64
	n    uint
	eof  bool
}

func (b *bitReader) fill() {
	for b.n <= 56 {
		if b.pos >= len(b.data) {
			return
		}
		b.acc |= uint64(b.data[b.pos]) << b.n
		b.pos++
		b.n += 8
	}
}

// peek returns the next k (<= 32) bits without consuming them.
func (b *bitReader) peek(k uint) uint32 {
	if b.n < k {
		b.fill()
	}
	return uint32(b.acc & (1<<k - 1))
}

func (b *bitReader) skip(k uint) {
	if b.n < k {
		b.eof = true
		b.acc, b.n = 0, 0
		return
	}
	b.acc >>= k
	b.n -= k
}

func (b *bitReader) bits(k uint) uint32 {
	if k == 0 {
		return 0
	}
	v := b.peek(k)
	b.skip(k)
	return v
}

// alignByte drops the bits up to the next byte boundary and reports whether
// they were all zero, as the format requires.
func (b *bitReader) alignByte() bool {
	k := b.n & 7
	v := b.acc & (1<<k - 1)
	b.acc >>= k
	b.n -= k
	return v == 0
}

// readBytes returns the next n bytes of input; the reader must be byte aligned.
func (b *bitReader) readBytes(n int) ([]byte, bool) {
	// Hand back whole bytes held in the accumulator first.
	b.pos -= int(b.n / 8)
	b.acc, b.n = 0, 0
	if n > len(b.data)-b.pos {
		b.eof = true
		return nil, false
	}
	s := b.data[b.pos : b.pos+n]
	b.pos += n
	return s, true
}

// huff is a canonical prefix code. Codes up to fastBits long decode through
// one table lookup; longer ones fall back to a canonical walk.
const fastBits = 8

type huff struct {
	single  bool // one symbol, no bits
	sym     uint16
	fast    [1 << fastBits]uint16 // symbol<<4 | length, 0 when longer than fastBits
	counts  [16]uint16
	symbols []uint16 // symbols sorted by (length, value)
}

// build makes the code for the given lengths (0 = unused). It reports false
// when the lengths do not fill the code space exactly, except for a code of a
// single symbol.
func (h *huff) build(lengths []uint8) bool {
	*h = huff{}
	var counts [16]uint16
	used, last := 0, 0
	for s, l := range lengths {
		if l != 0 {
			counts[l]++
			used++
			last = s
		}
	}
	if used == 0 {
		return false
	}
	if used == 1 {
		h.single, h.sym = true, uint16(last)
		return true
	}
	space := 1 << 15
	for l := 1; l < 16; l++ {
		space -= int(counts[l]) << (15 - l)
	}
	if space != 0 {
		return false
	}
	h.counts = counts
	var offs [17]uint16
	for l := 1; l < 16; l++ {
		offs[l+1] = offs[l] + counts[l]
	}
	h.symbols = make([]uint16, used)
	next := offs
	for s, l := range lengths {
		if l != 0 {
			h.symbols[next[l]] = uint16(s)
			next[l]++
		}
	}
	// Fast table: walk the canonical code values.
	code := 0
	idx := 0
	for l := 1; l <= fastBits; l++ {
		for i := 0; i < int(counts[l]); i++ {
			rev := int(bits.Reverse16(uint16(code)) >> (16 - uint(l)))
			e := h.symbols[idx]<<4 | uint16(l)
			for k := rev; k < 1<<fastBits; k += 1 << uint(l) {
				h.fast[k] = e
			}
			code++
			idx++
		}
		code <<= 1
	}
	return true
}

func (h *huff) decode(b *bitReader) int {
	if h.single {
		return int(h.sym)
	}
	if e := h.fast[b.peek(fastBits)]; e != 0 {
		b.skip(uint(e & 15))
		return int(e >> 4)
	}
	code, first, index := 0, 0, 0
	for l := 1; l < 16; l++ {
		code |= int(b.bits(1))
		c := int(h.counts[l])
		if code-c < first {
			return int(h.symbols[index+code-first])
		}
		index += c
		first += c
		first <<= 1
		code <<= 1
	}
	b.eof = true
	return 0
}

var codeLengthOrder = [18]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// readPrefixCode reads one prefix code over an alphabet (section 3.4, 3.5).
func readPrefixCode(b *bitReader, size int, h *huff, scratch []uint8) error {
	lengths := scratch[:size]
	for i := range lengths {
		lengths[i] = 0
	}
	hskip := b.bits(2)
	if hskip == 1 {
		nsym := int(b.bits(2)) + 1
		abits := uint(bits.Len(uint(size - 1)))
		var syms [4]int
		for i := 0; i < nsym; i++ {
			s := int(b.bits(abits))
			if s >= size {
				return ErrCorrupt
			}
			for j := 0; j < i; j++ {
				if syms[j] == s {
					return ErrCorrupt
				}
			}
			syms[i] = s
		}
		switch nsym {
		case 1:
			lengths[syms[0]] = 1
		case 2:
			lengths[syms[0]], lengths[syms[1]] = 1, 1
		case 3:
			lengths[syms[0]], lengths[syms[1]], lengths[syms[2]] = 1, 2, 2
		case 4:
			if b.bits(1) == 0 {
				for i := 0; i < 4; i++ {
					lengths[syms[i]] = 2
				}
			} else {
				lengths[syms[0]], lengths[syms[1]], lengths[syms[2]], lengths[syms[3]] = 1, 2, 3, 3
			}
		}
		if b.eof {
			return ErrCorrupt
		}
		if !h.build(lengths) {
			return ErrCorrupt
		}
		return nil
	}
	// Complex code: first the lengths of the code length alphabet.
	var cl [18]uint8
	space := 32
	nz := 0
	for i := int(hskip); i < 18 && space > 0; i++ {
		var l uint8
		switch v := b.peek(4); v & 3 {
		case 0:
			b.skip(2)
			l = 0
		case 1:
			b.skip(2)
			l = 4
		case 2:
			b.skip(2)
			l = 3
		default:
			if v&4 == 0 {
				b.skip(3)
				l = 2
			} else if v&8 == 0 {
				b.skip(4)
				l = 1
			} else {
				b.skip(4)
				l = 5
			}
		}
		cl[codeLengthOrder[i]] = l
		if l != 0 {
			space -= 32 >> l
			nz++
		}
	}
	if b.eof || space < 0 || (nz != 1 && space != 0) || nz == 0 {
		return ErrCorrupt
	}
	var clh huff
	if !clh.build(cl[:]) {
		return ErrCorrupt
	}
	// Then the lengths of the alphabet, with repeat codes.
	prev := uint8(8)
	repeat, repeatLen := 0, uint8(0)
	space = 1 << 15
	i := 0
	for i < size && space > 0 {
		s := clh.decode(b)
		if b.eof {
			return ErrCorrupt
		}
		if s < 16 {
			repeat = 0
			lengths[i] = uint8(s)
			i++
			if s != 0 {
				prev = uint8(s)
				space -= 1 << (15 - uint(s))
			}
			continue
		}
		var extra uint
		var newLen uint8
		if s == 16 {
			extra, newLen = 2, prev
		} else {
			extra, newLen = 3, 0
		}
		if repeatLen != newLen {
			repeat = 0
			repeatLen = newLen
		}
		old := repeat
		if repeat > 0 {
			repeat -= 2
			repeat <<= extra
		}
		repeat += int(b.bits(extra)) + 3
		n := repeat - old
		if i+n > size {
			return ErrCorrupt
		}
		for k := 0; k < n; k++ {
			lengths[i] = newLen
			i++
		}
		if newLen != 0 {
			prev = newLen
			space -= n << (15 - uint(newLen))
		}
	}
	if b.eof || space != 0 {
		return ErrCorrupt
	}
	if !h.build(lengths) {
		return ErrCorrupt
	}
	return nil
}

// readVarLen reads the 1..256 variable-length count of section 9.2.
func readVarLen(b *bitReader) int {
	if b.bits(1) == 0 {
		return 1
	}
	n := uint(b.bits(3))
	if n == 0 {
		return 2
	}
	return 1<<n + 1 + int(b.bits(n))
}

// category is the state of one block-switch category (literal, command or
// distance).
type category struct {
	count    int // block types
	typ      int
	prev     int
	left     int // symbols left in the current block
	typeCode huff
	lenCode  huff
}

func (c *category) read(b *bitReader, scratch []uint8) error {
	c.count = readVarLen(b)
	c.typ, c.prev, c.left = 0, 1, 1<<28
	if c.count < 2 {
		return nil
	}
	if err := readPrefixCode(b, c.count+2, &c.typeCode, scratch); err != nil {
		return err
	}
	if err := readPrefixCode(b, 26, &c.lenCode, scratch); err != nil {
		return err
	}
	c.left = c.readLen(b)
	return nil
}

func (c *category) readLen(b *bitReader) int {
	s := c.lenCode.decode(b)
	return int(blockBase[s]) + int(b.bits(uint(blockExtra[s])))
}

// next switches to the next block (section 6).
func (c *category) next(b *bitReader) {
	s := c.typeCode.decode(b)
	t := 0
	switch s {
	case 0:
		t = c.prev
	case 1:
		t = c.typ + 1
		if t >= c.count {
			t = 0
		}
	default:
		t = s - 2
	}
	if t >= c.count {
		b.eof = true
		return
	}
	c.prev, c.typ = c.typ, t
	c.left = c.readLen(b)
}

// readContextMap reads a context map of the given size with ntrees trees
// (section 7.3).
func readContextMap(b *bitReader, size, ntrees int, scratch []uint8) ([]uint8, error) {
	m := make([]uint8, size)
	if ntrees < 2 {
		return m, nil
	}
	rlemax := 0
	if b.bits(1) != 0 {
		rlemax = int(b.bits(4)) + 1
	}
	var h huff
	if err := readPrefixCode(b, ntrees+rlemax, &h, scratch); err != nil {
		return nil, err
	}
	for i := 0; i < size; {
		s := h.decode(b)
		if b.eof {
			return nil, ErrCorrupt
		}
		switch {
		case s == 0:
			i++
		case s <= rlemax:
			n := 1<<uint(s) + int(b.bits(uint(s)))
			if i+n > size {
				return nil, ErrCorrupt
			}
			i += n
		default:
			m[i] = uint8(s - rlemax)
			i++
		}
	}
	if b.bits(1) != 0 {
		var mtf [256]uint8
		for i := range mtf {
			mtf[i] = uint8(i)
		}
		for i, idx := range m {
			v := mtf[idx]
			m[i] = v
			copy(mtf[1:idx+1], mtf[:idx])
			mtf[0] = v
		}
	}
	return m, nil
}

// Decode decompresses src. It fails with ErrLimit rather than produce more
// than limit bytes.
func Decode(src []byte, limit int) ([]byte, error) {
	b := &bitReader{data: src}
	// Section 9.1: window size.
	var wbits uint
	if b.bits(1) == 0 {
		wbits = 16
	} else if n := b.bits(3); n != 0 {
		wbits = 17 + uint(n)
	} else if m := b.bits(3); m == 0 {
		wbits = 17
	} else if m == 1 {
		return nil, ErrCorrupt
	} else {
		wbits = 8 + uint(m)
	}
	window := 1<<wbits - 16
	var out []byte
	dist := [4]int{4, 11, 15, 16} // last, second to last, ...
	scratch := make([]uint8, 704+16)
	for {
		last := b.bits(1) == 1
		if last && b.bits(1) == 1 {
			break
		}
		nib := b.bits(2)
		if nib == 3 { // metadata block
			if b.bits(1) != 0 {
				return nil, ErrCorrupt
			}
			nb := uint(b.bits(2))
			skip := 0
			for i := uint(0); i < nb; i++ {
				v := int(b.bits(8))
				if i == nb-1 && nb > 1 && v == 0 {
					return nil, ErrCorrupt
				}
				skip |= v << (8 * i)
			}
			if nb > 0 {
				skip++
			}
			if !b.alignByte() || b.eof {
				return nil, ErrCorrupt
			}
			if _, ok := b.readBytes(skip); !ok {
				return nil, ErrCorrupt
			}
			if last {
				break
			}
			continue
		}
		nn := uint(4 + nib)
		mlen := 0
		for i := uint(0); i < nn; i++ {
			v := int(b.bits(4))
			if i == nn-1 && nn > 4 && v == 0 {
				return nil, ErrCorrupt
			}
			mlen |= v << (4 * i)
		}
		mlen++
		if b.eof {
			return nil, ErrCorrupt
		}
		if len(out)+mlen > limit {
			return nil, ErrLimit
		}
		if !last && b.bits(1) == 1 { // uncompressed
			if !b.alignByte() {
				return nil, ErrCorrupt
			}
			raw, ok := b.readBytes(mlen)
			if !ok {
				return nil, ErrCorrupt
			}
			out = append(out, raw...)
			continue
		}
		var err error
		out, err = decodeMeta(b, out, mlen, window, &dist, scratch)
		if err != nil {
			return nil, err
		}
		if last {
			break
		}
	}
	if b.eof {
		return nil, ErrCorrupt
	}
	return out, nil
}

func decodeMeta(b *bitReader, out []byte, mlen, window int, dist *[4]int, scratch []uint8) ([]byte, error) {
	var lit, cmd, dst category
	for _, c := range []*category{&lit, &cmd, &dst} {
		if err := c.read(b, scratch); err != nil {
			return nil, err
		}
	}
	npostfix := uint(b.bits(2))
	ndirect := int(b.bits(4)) << npostfix
	modes := make([]uint8, lit.count)
	for i := range modes {
		modes[i] = uint8(b.bits(2))
	}
	ntreesL := readVarLen(b)
	cmapL, err := readContextMap(b, 64*lit.count, ntreesL, scratch)
	if err != nil {
		return nil, err
	}
	ntreesD := readVarLen(b)
	cmapD, err := readContextMap(b, 4*dst.count, ntreesD, scratch)
	if err != nil {
		return nil, err
	}
	litCodes := make([]huff, ntreesL)
	for i := range litCodes {
		if err := readPrefixCode(b, 256, &litCodes[i], scratch); err != nil {
			return nil, err
		}
	}
	cmdCodes := make([]huff, cmd.count)
	for i := range cmdCodes {
		if err := readPrefixCode(b, 704, &cmdCodes[i], scratch); err != nil {
			return nil, err
		}
	}
	distSize := 16 + ndirect + 48<<npostfix
	distCodes := make([]huff, ntreesD)
	for i := range distCodes {
		if err := readPrefixCode(b, distSize, &distCodes[i], scratch); err != nil {
			return nil, err
		}
	}
	if b.eof {
		return nil, ErrCorrupt
	}

	start := len(out)
	end := start + mlen
	for len(out) < end {
		if cmd.left == 0 {
			cmd.next(b)
		}
		cmd.left--
		sym := cmdCodes[cmd.typ].decode(b)
		cell := insertCopyRanges[sym>>6]
		ic := int(cell[0]) + (sym>>3)&7
		cc := int(cell[1]) + sym&7
		ins := int(insertBase[ic]) + int(b.bits(uint(insertExtra[ic])))
		cpy := int(copyBase[cc]) + int(b.bits(uint(copyExtra[cc])))
		if b.eof {
			return nil, ErrCorrupt
		}
		if ins > end-len(out) {
			return nil, ErrCorrupt
		}
		// Literals.
		for i := 0; i < ins; i++ {
			if lit.left == 0 {
				lit.next(b)
			}
			lit.left--
			var p1, p2 byte
			if n := len(out); n > 0 {
				p1 = out[n-1]
				if n > 1 {
					p2 = out[n-2]
				}
			}
			var ctx uint8
			switch modes[lit.typ] {
			case 0:
				ctx = p1 & 63
			case 1:
				ctx = p1 >> 2
			case 2:
				ctx = ctxLut0[p1] | ctxLut1[p2]
			default:
				ctx = ctxLut2[p1]<<3 | ctxLut2[p2]
			}
			c := &litCodes[cmapL[64*lit.typ+int(ctx)]]
			out = append(out, byte(c.decode(b)))
			if b.eof {
				return nil, ErrCorrupt
			}
		}
		if len(out) >= end {
			break
		}
		// Distance.
		var d int
		push := false
		useLast := sym < 128
		if useLast {
			d = dist[0]
		} else {
			if dst.left == 0 {
				dst.next(b)
			}
			dst.left--
			cid := cpy - 2
			if cid > 3 {
				cid = 3
			}
			dcode := distCodes[cmapD[4*dst.typ+cid]].decode(b)
			push = dcode != 0
			d = -1
			switch {
			case dcode < 16:
				d = shortDistance(dist, dcode)
			case dcode < 16+ndirect:
				d = dcode - 15
			default:
				nb := uint(1 + (dcode-ndirect-16)>>(npostfix+1))
				hcode := (dcode - ndirect - 16) >> npostfix
				lcode := (dcode - ndirect - 16) & (1<<npostfix - 1)
				off := (2+hcode&1)<<nb - 4
				d = (off+int(b.bits(nb)))<<npostfix + lcode + ndirect + 1
			}
			if b.eof || d <= 0 {
				return nil, ErrCorrupt
			}
		}
		maxd := window
		if len(out) < maxd {
			maxd = len(out)
		}
		if d <= maxd {
			if len(out)+cpy > end {
				return nil, ErrCorrupt
			}
			if push {
				dist[3], dist[2], dist[1], dist[0] = dist[2], dist[1], dist[0], d
			}
			if d >= cpy {
				out = append(out, out[len(out)-d:len(out)-d+cpy]...)
			} else {
				for i := 0; i < cpy; i++ {
					out = append(out, out[len(out)-d])
				}
			}
			continue
		}
		// Static dictionary reference (section 8).
		if cpy < 4 || cpy > 24 {
			return nil, ErrCorrupt
		}
		id := d - (maxd + 1)
		nw := 1 << dictBits[cpy]
		tid := id >> dictBits[cpy]
		if tid > 120 {
			return nil, ErrCorrupt
		}
		idx := id & (nw - 1)
		o := dictOffset[cpy] + idx*cpy
		w := applyTransform(dictData[o:o+cpy], &transforms[tid])
		if len(out)+len(w) > end {
			return nil, ErrCorrupt
		}
		out = append(out, w...)
	}
	return out, nil
}

// shortDistance resolves distance symbols 0..15 against the last distances.
func shortDistance(dist *[4]int, code int) int {
	switch code {
	case 0, 1, 2, 3:
		return dist[code]
	}
	base := dist[0]
	if code >= 10 {
		base = dist[1]
	}
	delta := [6]int{-1, 1, -2, 2, -3, 3}[(code-4)%6]
	return base + delta
}

func applyTransform(word []byte, t *transform) []byte {
	w := word
	switch k := t.kind; {
	case k >= 3 && k <= 11: // omit first
		n := int(k - 2)
		if n > len(w) {
			n = len(w)
		}
		w = w[n:]
	case k >= 12: // omit last
		n := int(k - 11)
		if n > len(w) {
			n = len(w)
		}
		w = w[:len(w)-n]
	}
	res := make([]byte, 0, len(t.prefix)+len(w)+len(t.suffix))
	res = append(res, t.prefix...)
	at := len(res)
	res = append(res, w...)
	switch t.kind {
	case 1:
		if len(w) > 0 {
			ferment(res[at:], 0)
		}
	case 2:
		for i := 0; i < len(w); {
			i += ferment(res[at:], i)
		}
	}
	return append(res, t.suffix...)
}

// ferment is the Ferment function of section 8.
func ferment(w []byte, pos int) int {
	switch c := w[pos]; {
	case c < 192:
		if c >= 97 && c <= 122 {
			w[pos] ^= 32
		}
		return 1
	case c < 224:
		if pos+1 < len(w) {
			w[pos+1] ^= 32
		}
		return 2
	default:
		if pos+2 < len(w) {
			w[pos+2] ^= 5
		}
		return 3
	}
}
