// Package woff unpacks WOFF 1.0 and WOFF 2.0 web fonts into the plain sfnt (or
// TrueType Collection) bytes a font parser reads.
//
// Font files are untrusted. Every length, offset and count is checked before
// use, table sizes are bounded by Limits, decompression stops at the sizes the
// directory declares, and a file cannot make the output grow beyond them.
package woff

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"

	"recursiveai.org/go/oneimage/internal/brotli"
	"recursiveai.org/go/oneimage/internal/flate"
)

// ErrFormat reports a damaged or inconsistent web font.
var ErrFormat = errors.New("woff: invalid web font")

// ErrLimit reports a web font that asks for more memory than Limits allow.
var ErrLimit = errors.New("woff: size limit exceeded")

// Limits bounds what an unpacked font may take.
type Limits struct {
	// MaxTable is the largest size of one table, original or reconstructed.
	MaxTable int
	// MaxTotal is the largest sum of the table sizes.
	MaxTotal int
}

// DefaultLimits are 128 MiB per table and 256 MiB in all.
var DefaultLimits = Limits{MaxTable: 128 << 20, MaxTotal: 256 << 20}

// maxRatio is the most output bytes one input byte of a WOFF2 stream may make,
// plus 64 KiB so that tiny fonts never trip the ratio.
const maxRatio = 2048

const (
	sigWOFF  = 0x774F4646
	sigWOFF2 = 0x774F4632
	tagTTCF  = 0x74746366
	tagGlyf  = 0x676c7966
	tagLoca  = 0x6c6f6361
	tagHmtx  = 0x686d7478
	tagHead  = 0x68656164
	tagHhea  = 0x68686561
)

// Is reports whether data starts with a WOFF or WOFF2 signature.
func Is(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	s := binary.BigEndian.Uint32(data)
	return s == sigWOFF || s == sigWOFF2
}

func errf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrFormat, fmt.Sprintf(format, a...))
}

// Unpack converts a WOFF or WOFF2 file to sfnt bytes. A WOFF2 collection
// becomes a TrueType Collection.
func Unpack(data []byte, lim Limits) ([]byte, error) {
	if lim.MaxTable <= 0 {
		lim.MaxTable = DefaultLimits.MaxTable
	}
	if lim.MaxTotal <= 0 {
		lim.MaxTotal = DefaultLimits.MaxTotal
	}
	if len(data) < 4 {
		return nil, errf("file too short")
	}
	switch binary.BigEndian.Uint32(data) {
	case sigWOFF:
		return unpackWOFF1(data, lim)
	case sigWOFF2:
		return unpackWOFF2(data, lim)
	}
	return nil, errf("not a web font")
}

type outTable struct {
	tag  uint32
	data []byte
}

func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }
func be16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }

func tableChecksum(b []byte) uint32 {
	var sum uint32
	n := len(b) &^ 3
	for i := 0; i < n; i += 4 {
		sum += be32(b[i:])
	}
	if n < len(b) {
		var t [4]byte
		copy(t[:], b[n:])
		sum += be32(t[:])
	}
	return sum
}

func pad4(n int) int { return (n + 3) &^ 3 }

// unpackWOFF1 follows WOFF 1.0 section 5 (header) and 6 (table directory).
func unpackWOFF1(data []byte, lim Limits) ([]byte, error) {
	if len(data) < 44 {
		return nil, errf("header truncated")
	}
	flavor := be32(data[4:])
	n := int(be16(data[12:]))
	if n == 0 || len(data) < 44+20*n {
		return nil, errf("table directory truncated")
	}
	tables := make([]outTable, 0, n)
	total := 0
	for i := 0; i < n; i++ {
		e := data[44+20*i:]
		tag, off, comp, orig := be32(e), int(be32(e[4:])), int(be32(e[8:])), int(be32(e[12:]))
		if orig > lim.MaxTable {
			return nil, fmt.Errorf("%w: table %d is %d bytes", ErrLimit, i, orig)
		}
		total += orig
		if total > lim.MaxTotal {
			return nil, fmt.Errorf("%w: tables total over %d bytes", ErrLimit, lim.MaxTotal)
		}
		if off < 0 || comp < 0 || off > len(data) || comp > len(data)-off {
			return nil, errf("table %d lies outside the file", i)
		}
		src := data[off : off+comp]
		switch {
		case comp > orig:
			return nil, errf("table %d is larger compressed than original", i)
		case comp == orig:
			tables = append(tables, outTable{tag, src})
		default:
			zr := flate.NewZlibReader(bytes.NewReader(src))
			zr.SetLimits(int64(orig), 0)
			buf, err := io.ReadAll(io.LimitReader(zr, int64(orig)+1))
			if err != nil || len(buf) != orig {
				return nil, errf("table %d does not inflate to its length", i)
			}
			tables = append(tables, outTable{tag, buf})
		}
	}
	sort.SliceStable(tables, func(a, b int) bool { return tables[a].tag < tables[b].tag })
	return writeSfnt(flavor, tables, false), nil
}

// writeSfnt lays out a single font: offset table, directory sorted by tag,
// then the tables padded to four bytes.
func writeSfnt(flavor uint32, tables []outTable, fixHead bool) []byte {
	n := len(tables)
	size := 12 + 16*n
	for _, t := range tables {
		size += pad4(len(t.data))
	}
	out := make([]byte, 12+16*n, size)
	binary.BigEndian.PutUint32(out, flavor)
	sel := 0
	for 1<<(sel+1) <= n {
		sel++
	}
	binary.BigEndian.PutUint16(out[4:], uint16(n))
	binary.BigEndian.PutUint16(out[6:], uint16(16<<sel))
	binary.BigEndian.PutUint16(out[8:], uint16(sel))
	binary.BigEndian.PutUint16(out[10:], uint16(16*n-16<<sel))
	off := 12 + 16*n
	headAt := -1
	for i, t := range tables {
		e := out[12+16*i:]
		binary.BigEndian.PutUint32(e, t.tag)
		binary.BigEndian.PutUint32(e[4:], tableChecksum(t.data))
		binary.BigEndian.PutUint32(e[8:], uint32(off))
		binary.BigEndian.PutUint32(e[12:], uint32(len(t.data)))
		if t.tag == tagHead {
			headAt = len(out) + 8
		}
		out = append(out, t.data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		off = len(out)
	}
	// head.checkSumAdjustment (OpenType head table): 0xB7B1AFBA minus the
	// checksum of the whole file with the field zeroed.
	if fixHead && headAt >= 0 && headAt+4 <= len(out) && len(tables) > 0 {
		binary.BigEndian.PutUint32(out[headAt:], 0)
		binary.BigEndian.PutUint32(out[headAt:], 0xB1B0AFBA-tableChecksum(out))
	}
	return out
}

var knownTags = [63]string{
	"cmap", "head", "hhea", "hmtx", "maxp", "name", "OS/2", "post", "cvt ", "fpgm", "glyf", "loca", "prep", "CFF ", "VORG", "EBDT",
	"EBLC", "gasp", "hdmx", "kern", "LTSH", "PCLT", "VDMX", "vhea", "vmtx", "BASE", "GDEF", "GPOS", "GSUB", "EBSC", "JSTF", "MATH",
	"CBDT", "CBLC", "COLR", "CPAL", "SVG ", "sbix", "acnt", "avar", "bdat", "bloc", "bsln", "cvar", "fdsc", "feat", "fmtx", "fvar",
	"gvar", "hsty", "just", "lcar", "mort", "morx", "opbd", "prop", "trak", "Zapf", "Silf", "Glat", "Gloc", "Feat", "Sill",
}

type dirEntry struct {
	tag         uint32
	xform       bool
	origLen     int
	xformLen    int
	declaredLen int // bytes in the decompressed block
	data        []byte
}

type reader struct {
	b   []byte
	pos int
	err bool
}

func (r *reader) u8() byte {
	if r.pos >= len(r.b) {
		r.err = true
		return 0
	}
	v := r.b[r.pos]
	r.pos++
	return v
}

func (r *reader) u16() int {
	if len(r.b)-r.pos < 2 {
		r.err = true
		r.pos = len(r.b)
		return 0
	}
	v := int(be16(r.b[r.pos:]))
	r.pos += 2
	return v
}

func (r *reader) u32() uint32 {
	if len(r.b)-r.pos < 4 {
		r.err = true
		r.pos = len(r.b)
		return 0
	}
	v := be32(r.b[r.pos:])
	r.pos += 4
	return v
}

// base128 reads UIntBase128 (WOFF2 section 3.1): at most five bytes, no
// leading zero byte, no overflow of 32 bits.
func (r *reader) base128() uint32 {
	var acc uint32
	for i := 0; i < 5; i++ {
		c := r.u8()
		if r.err || (i == 0 && c == 0x80) || acc&0xFE000000 != 0 {
			r.err = true
			return 0
		}
		acc = acc<<7 | uint32(c&0x7F)
		if c&0x80 == 0 {
			return acc
		}
	}
	r.err = true
	return 0
}

// u255 reads 255UInt16 (WOFF2 section 3.1).
func (r *reader) u255() int {
	switch c := r.u8(); c {
	case 253:
		return r.u16()
	case 255:
		return int(r.u8()) + 253
	case 254:
		return int(r.u8()) + 506
	default:
		return int(c)
	}
}

func (r *reader) bytes(n int) []byte {
	if n < 0 || n > len(r.b)-r.pos {
		r.err = true
		r.pos = len(r.b)
		return nil
	}
	s := r.b[r.pos : r.pos+n]
	r.pos += n
	return s
}

func unpackWOFF2(data []byte, lim Limits) ([]byte, error) {
	if len(data) < 48 {
		return nil, errf("header truncated")
	}
	flavor := be32(data[4:])
	numTables := int(be16(data[12:]))
	compSize := int(be32(data[20:]))
	if numTables == 0 {
		return nil, errf("no tables")
	}
	r := &reader{b: data, pos: 48}
	dir := make([]dirEntry, numTables)
	var total uint64
	for i := range dir {
		flags := r.u8()
		idx := int(flags & 63)
		var tag uint32
		if idx == 63 {
			tag = r.u32()
		} else {
			tag = be32([]byte(knownTags[idx]))
		}
		e := &dir[i]
		e.tag = tag
		ver := flags >> 6
		switch tag {
		case tagGlyf, tagLoca:
			e.xform = ver == 0
			if ver == 1 || ver == 2 {
				return nil, errf("unknown transform %d of table %08x", ver, tag)
			}
		case tagHmtx:
			e.xform = ver == 1
			if ver > 1 {
				return nil, errf("unknown transform %d of table %08x", ver, tag)
			}
		default:
			if ver != 0 {
				return nil, errf("unknown transform %d of table %08x", ver, tag)
			}
		}
		orig := r.base128()
		xl := uint32(0)
		if e.xform {
			xl = r.base128()
		}
		if r.err {
			return nil, errf("table directory truncated")
		}
		if orig > uint32(lim.MaxTable) || xl > uint32(lim.MaxTable) {
			return nil, fmt.Errorf("%w: table %08x is over %d bytes", ErrLimit, tag, lim.MaxTable)
		}
		e.origLen, e.xformLen = int(orig), int(xl)
		e.declaredLen = e.origLen
		if e.xform {
			e.declaredLen = e.xformLen
		}
		total += uint64(e.declaredLen)
		if total > uint64(lim.MaxTotal) {
			return nil, fmt.Errorf("%w: tables total over %d bytes", ErrLimit, lim.MaxTotal)
		}
	}
	type fontEntry struct {
		flavor  uint32
		indices []int
	}
	var fonts []fontEntry
	var ttcVersion uint32
	isTTC := flavor == tagTTCF
	if isTTC {
		ttcVersion = r.u32()
		nf := r.u255()
		if r.err || nf == 0 {
			return nil, errf("collection directory damaged")
		}
		for i := 0; i < nf; i++ {
			nt := r.u255()
			fl := r.u32()
			if r.err || nt > numTables {
				return nil, errf("collection directory damaged")
			}
			idx := make([]int, nt)
			for k := range idx {
				idx[k] = r.u255()
				if idx[k] >= numTables {
					return nil, errf("collection table index out of range")
				}
			}
			fonts = append(fonts, fontEntry{fl, idx})
		}
		if r.err {
			return nil, errf("collection directory truncated")
		}
	} else {
		idx := make([]int, numTables)
		for i := range idx {
			idx[i] = i
		}
		fonts = []fontEntry{{flavor, idx}}
	}
	if r.pos > len(data) || compSize > len(data)-r.pos {
		return nil, errf("compressed data lies outside the file")
	}
	if total > uint64(maxRatio)*uint64(compSize)+65536 {
		return nil, fmt.Errorf("%w: expansion ratio", ErrLimit)
	}
	block, err := brotli.Decode(data[r.pos:r.pos+compSize], int(total))
	if err != nil {
		if errors.Is(err, brotli.ErrLimit) {
			return nil, fmt.Errorf("%w: %v", ErrLimit, err)
		}
		return nil, errf("%v", err)
	}
	if uint64(len(block)) != total {
		return nil, errf("decompressed size %d does not match the directory (%d)", len(block), total)
	}
	pos := 0
	for i := range dir {
		dir[i].data = block[pos : pos+dir[i].declaredLen : pos+dir[i].declaredLen]
		pos += dir[i].declaredLen
	}

	// Reconstruct glyf/loca pairs, then hmtx.
	type glyfInfo struct {
		loca  []byte
		xMin  []int16
		index int
	}
	glyfs := map[int]*glyfInfo{}
	var budget = lim.MaxTotal
	for _, f := range fonts {
		for k, di := range f.indices {
			e := &dir[di]
			if e.tag != tagGlyf || !e.xform || glyfs[di] != nil {
				continue
			}
			if k+1 >= len(f.indices) || dir[f.indices[k+1]].tag != tagLoca || !dir[f.indices[k+1]].xform {
				// The transformed glyf must be followed by its loca in the font's list.
				if !isTTC {
					// Individually encoded fonts may put other tables between them.
					ok := false
					for _, dj := range f.indices {
						if dir[dj].tag == tagLoca && dir[dj].xform {
							ok = true
						}
					}
					if !ok {
						return nil, errf("transformed glyf without its loca")
					}
				} else {
					return nil, errf("collection glyf and loca are not paired")
				}
			}
			g, loca, xmin, idxFmt, err := reconstructGlyf(e.data, lim.MaxTable)
			if err != nil {
				return nil, err
			}
			budget -= len(g)
			if budget < 0 {
				return nil, fmt.Errorf("%w: reconstructed glyphs", ErrLimit)
			}
			e.data = g
			glyfs[di] = &glyfInfo{loca: loca, xMin: xmin, index: idxFmt}
		}
	}
	// Each transformed loca takes the reconstructed one of the glyf of its font.
	locaOf := map[int][]byte{}
	for _, f := range fonts {
		var cur *glyfInfo
		for _, di := range f.indices {
			if dir[di].tag == tagGlyf {
				cur = glyfs[di]
			}
		}
		for _, di := range f.indices {
			if dir[di].tag == tagLoca && dir[di].xform {
				if cur == nil {
					return nil, errf("transformed loca without its glyf")
				}
				if old, ok := locaOf[di]; ok && !bytes.Equal(old, cur.loca) {
					return nil, errf("shared loca of different glyf tables")
				}
				if dir[di].xformLen != 0 {
					return nil, errf("transformed loca has a length")
				}
				locaOf[di] = cur.loca
			}
		}
	}
	for di, l := range locaOf {
		dir[di].data = l
	}
	for _, f := range fonts {
		var cur *glyfInfo
		hheaAt, hmtxAt := -1, -1
		for _, di := range f.indices {
			switch dir[di].tag {
			case tagGlyf:
				cur = glyfs[di]
			case tagHhea:
				hheaAt = di
			case tagHmtx:
				hmtxAt = di
			}
		}
		if hmtxAt < 0 || !dir[hmtxAt].xform || dir[hmtxAt].origLen < 0 {
			continue
		}
		if cur == nil || hheaAt < 0 {
			return nil, errf("transformed hmtx needs glyf and hhea")
		}
		if len(dir[hheaAt].data) < 36 {
			return nil, errf("hhea truncated")
		}
		nh := int(be16(dir[hheaAt].data[34:]))
		out, err := rebuildHmtx(dir[hmtxAt].data, nh, cur.xMin)
		if err != nil {
			return nil, err
		}
		dir[hmtxAt].data = out
		dir[hmtxAt].xform = false
	}

	// Lay the fonts out. head.indexToLocFormat must agree with the loca
	// reconstructed for the font.
	blobs := make([][]byte, 0, len(dir))
	blobOf := make([]int, len(dir))
	for i := range dir {
		blobOf[i] = len(blobs)
		blobs = append(blobs, dir[i].data)
	}
	var layouts []fontLayout
	for _, f := range fonts {
		fl := fontLayout{flavor: f.flavor}
		for _, di := range f.indices {
			fl.tabs = append(fl.tabs, tabRef{dir[di].tag, blobOf[di]})
		}
		sort.SliceStable(fl.tabs, func(a, b int) bool { return fl.tabs[a].tag < fl.tabs[b].tag })
		layouts = append(layouts, fl)
	}
	// Patch head per font.
	for fi, f := range fonts {
		glyfDi := -1
		for _, di := range f.indices {
			if dir[di].tag == tagGlyf && glyfs[di] != nil {
				glyfDi = di
			}
		}
		if glyfDi < 0 {
			continue
		}
		want := glyfs[glyfDi].index
		for ti, t := range layouts[fi].tabs {
			if t.tag != tagHead {
				continue
			}
			h := blobs[t.blob]
			if len(h) >= 54 && int(be16(h[50:])) != want {
				hc := append([]byte(nil), h...)
				binary.BigEndian.PutUint16(hc[50:], uint16(want))
				blobs = append(blobs, hc)
				layouts[fi].tabs[ti].blob = len(blobs) - 1
			}
		}
	}
	if !isTTC {
		tabs := make([]outTable, len(layouts[0].tabs))
		for i, t := range layouts[0].tabs {
			tabs[i] = outTable{t.tag, blobs[t.blob]}
		}
		return writeSfnt(layouts[0].flavor, tabs, true), nil
	}
	return writeTTC(ttcVersion, layouts, blobs), nil
}

type tabRef struct {
	tag  uint32
	blob int
}

type fontLayout struct {
	flavor uint32
	tabs   []tabRef
}

// writeTTC writes a TrueType Collection whose fonts share table blobs.
func writeTTC(version uint32, fonts []fontLayout, blobs [][]byte) []byte {
	hdr := 12 + 4*len(fonts)
	if version >= 0x00020000 {
		hdr += 12
	}
	pos := hdr
	offs := make([]int, len(fonts))
	for i, f := range fonts {
		offs[i] = pos
		pos += 12 + 16*len(f.tabs)
	}
	blobAt := map[int]int{}
	order := []int{}
	for _, f := range fonts {
		for _, t := range f.tabs {
			if _, ok := blobAt[t.blob]; !ok {
				blobAt[t.blob] = pos
				order = append(order, t.blob)
				pos += pad4(len(blobs[t.blob]))
			}
		}
	}
	out := make([]byte, pos)
	binary.BigEndian.PutUint32(out, tagTTCF)
	binary.BigEndian.PutUint32(out[4:], version)
	binary.BigEndian.PutUint32(out[8:], uint32(len(fonts)))
	for i, o := range offs {
		binary.BigEndian.PutUint32(out[12+4*i:], uint32(o))
	}
	for i, f := range fonts {
		o := out[offs[i]:]
		n := len(f.tabs)
		sel := 0
		for 1<<(sel+1) <= n {
			sel++
		}
		binary.BigEndian.PutUint32(o, f.flavor)
		binary.BigEndian.PutUint16(o[4:], uint16(n))
		binary.BigEndian.PutUint16(o[6:], uint16(16<<sel))
		binary.BigEndian.PutUint16(o[8:], uint16(sel))
		binary.BigEndian.PutUint16(o[10:], uint16(16*n-16<<sel))
		for k, t := range f.tabs {
			e := o[12+16*k:]
			binary.BigEndian.PutUint32(e, t.tag)
			binary.BigEndian.PutUint32(e[4:], tableChecksum(blobs[t.blob]))
			binary.BigEndian.PutUint32(e[8:], uint32(blobAt[t.blob]))
			binary.BigEndian.PutUint32(e[12:], uint32(len(blobs[t.blob])))
		}
	}
	for _, b := range order {
		copy(out[blobAt[b]:], blobs[b])
	}
	return out
}

// rebuildHmtx follows WOFF2 section 5.4: the side bearings that equal the
// glyphs' xMin were left out.
func rebuildHmtx(d []byte, numH int, xMin []int16) ([]byte, error) {
	if len(d) < 1 {
		return nil, errf("hmtx transform truncated")
	}
	flags := d[0]
	if flags&3 == 0 || flags&^3 != 0 {
		return nil, errf("hmtx transform flags %#x invalid", flags)
	}
	ng := len(xMin)
	if numH == 0 || numH > ng {
		return nil, errf("hmtx has %d metrics for %d glyphs", numH, ng)
	}
	r := &reader{b: d, pos: 1}
	adv := r.bytes(2 * numH)
	var lsb, rest []byte
	if flags&1 == 0 {
		lsb = r.bytes(2 * numH)
	}
	if flags&2 == 0 {
		rest = r.bytes(2 * (ng - numH))
	}
	if r.err {
		return nil, errf("hmtx transform truncated")
	}
	out := make([]byte, 4*numH+2*(ng-numH))
	for i := 0; i < numH; i++ {
		copy(out[4*i:], adv[2*i:2*i+2])
		if lsb != nil {
			copy(out[4*i+2:], lsb[2*i:2*i+2])
		} else {
			binary.BigEndian.PutUint16(out[4*i+2:], uint16(xMin[i]))
		}
	}
	base := 4 * numH
	for i := numH; i < ng; i++ {
		o := base + 2*(i-numH)
		if rest != nil {
			copy(out[o:], rest[2*(i-numH):2*(i-numH)+2])
		} else {
			binary.BigEndian.PutUint16(out[o:], uint16(xMin[i]))
		}
	}
	return out, nil
}
