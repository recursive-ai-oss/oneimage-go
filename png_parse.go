package oneimage

import (
	"errors"
	"hash/crc32"

	"recursiveai.org/go/oneimage/internal/flate"
)

type pngHeader struct {
	w, h       int
	depth, ct  uint8
	interlaced bool
}

type pngFrameCtl struct {
	w, h, x, y         int
	delayNum, delayDen uint16
	dispose, blend     uint8
}

// pngFrame is one APNG frame: its control chunk and the compressed data
// segments (IDAT payloads or fdAT payloads without the sequence number).
type pngFrame struct {
	ctl  pngFrameCtl
	data [][]byte
	size int
}

// pngFile is a parsed PNG: validated chunk structure, metadata, and the
// compressed pixel data still in place.
type pngFile struct {
	hdr     pngHeader
	plte    []byte // palette entries, 3 bytes each
	trns    []byte // as stored: 2 bytes gray key, 6 bytes RGB key, or per-entry alphas
	hasPLTE bool
	hasTRNS bool
	info    PNGInfo
	meta    Metadata
	// Presence of metadata blobs when parsed lightly (Identify).
	hasICC, hasEXIF, hasXMP bool

	idat     [][]byte
	idatSize int

	hasACTL            bool
	numFrames, numPlay uint32
	// frames holds one entry per fcTL, in order. defaultIsFrame is true when
	// the first fcTL precedes IDAT, so IDAT is frame 0's data.
	frames         []pngFrame
	defaultIsFrame bool
}

// pngParseOpts selects how much of the file is interpreted.
type pngParseOpts struct {
	light bool // do not decompress metadata (presence only)
}

func isCritical(t uint32) bool { return t&(0x20<<24) == 0 }

// parsePNG validates the chunk structure of data (PNG 3rd ed. sections 5 and
// 11, APNG section 4.7) and collects metadata. It does not decompress pixels.
func parsePNG(data []byte, lim Limits, o pngParseOpts) (res *pngFile, err error) {
	// A structural error reports where the chunk it concerns starts.
	chunkPos := 0
	defer func() {
		var fe *FormatError
		if err != nil && errors.As(err, &fe) && fe.Offset == 0 {
			fe.Offset = int64(chunkPos)
		}
	}()
	if len(data) < 8 || string(data[:8]) != string(pngSignature) {
		return nil, pngFormatErr("bad signature")
	}
	f := &pngFile{}
	pos := 8
	first := true
	seen := map[uint32]bool{}
	var metaBytes int64
	idatStarted, idatEnded := false, false
	haveIEND := false
	var seq uint32 // next expected APNG sequence number
	curFrame := -1

	for pos < len(data) {
		chunkPos = pos
		if len(data)-pos < 12 {
			return nil, pngFormatErr("truncated chunk header")
		}
		n := be32(data[pos:])
		if n > 0x7fffffff {
			return nil, pngFormatErr("chunk length over 2^31-1")
		}
		typ := be32(data[pos+4:])
		tb := data[pos+4 : pos+8]
		for _, c := range tb {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
				return nil, pngFormatErr("chunk type is not letters")
			}
		}
		if int64(len(data)-pos-12) < int64(n) {
			return nil, pngFormatErr("truncated %s chunk", string(tb))
		}
		body := data[pos+8 : pos+8+int(n)]
		want := be32(data[pos+8+int(n):])
		if crc32.Update(crc32.Update(0, crcTable, tb), crcTable, body) != want {
			return nil, pngFormatErr("CRC error in %s", string(tb))
		}
		pos += 12 + int(n)

		if first {
			if typ != ctIHDR {
				return nil, pngFormatErr("IHDR is not first")
			}
			if err := f.parseIHDR(body, lim); err != nil {
				return nil, err
			}
			first = false
			seen[typ] = true
			continue
		}
		if typ == ctIHDR {
			return nil, pngFormatErr("second IHDR")
		}
		switch typ {
		case ctPLTE, ctGAMA, ctCHRM, ctSRGB, ctICCP, ctCICP, ctTRNS, ctBKGD, ctHIST, ctPHYS, ctSBIT, ctMDCV, ctCLLI, ctACTL:
			if seen[typ] {
				return nil, pngFormatErr("duplicate %s chunk", string(tb))
			}
		}
		if typ != ctIDAT && idatStarted {
			idatEnded = true
		}
		// Metadata budget: counts the stored size of every ancillary chunk
		// that is not pixel data, before any of it is decompressed.
		switch typ {
		case ctIDAT, ctFDAT, ctFCTL, ctACTL, ctPLTE, ctTRNS, ctIEND:
		default:
			if !isCritical(typ) {
				metaBytes += int64(n)
				if metaBytes > lim.MaxMetadataBytes {
					return nil, &LimitError{Format: pngName, Limit: "metadata bytes", Value: metaBytes, Max: lim.MaxMetadataBytes}
				}
			}
		}

		switch typ {
		case ctIDAT:
			if idatEnded {
				return nil, pngFormatErr("IDAT chunks not consecutive")
			}
			idatStarted = true
			f.idat = append(f.idat, body)
			f.idatSize += len(body)
		case ctPLTE:
			if idatStarted {
				return nil, pngFormatErr("PLTE after IDAT")
			}
			if err := f.parsePLTE(body); err != nil {
				return nil, err
			}
		case ctTRNS:
			if idatStarted {
				return nil, pngFormatErr("tRNS after IDAT")
			}
			if err := f.parseTRNS(body); err != nil {
				return nil, err
			}
		case ctGAMA, ctCHRM, ctSRGB, ctICCP, ctCICP, ctSBIT:
			if idatStarted {
				return nil, pngFormatErr("%s after IDAT", string(tb))
			}
			if seen[ctPLTE] {
				return nil, pngFormatErr("%s after PLTE", string(tb))
			}
			if err := f.parseColorChunk(typ, body, lim, o, &metaBytes); err != nil {
				return nil, err
			}
		case ctBKGD, ctHIST:
			if idatStarted {
				return nil, pngFormatErr("%s after IDAT", string(tb))
			}
		case ctACTL:
			if idatStarted {
				return nil, pngFormatErr("acTL after IDAT")
			}
			if len(body) != 8 {
				return nil, pngFormatErr("acTL length")
			}
			f.hasACTL = true
			f.info.Animated = true
			f.numFrames, f.numPlay = be32(body), be32(body[4:])
		case ctFCTL:
			if len(body) != 26 {
				return nil, pngFormatErr("fcTL length")
			}
			if be32(body) != seq {
				return nil, pngFormatErr("APNG sequence number out of order")
			}
			seq++
			var c pngFrameCtl
			fw, fh, fx, fy := be32(body[4:]), be32(body[8:]), be32(body[12:]), be32(body[16:])
			if fw == 0 || fh == 0 || uint64(fx)+uint64(fw) > uint64(f.hdr.w) || uint64(fy)+uint64(fh) > uint64(f.hdr.h) {
				return nil, pngFormatErr("fcTL frame outside the canvas")
			}
			c.w, c.h, c.x, c.y = int(fw), int(fh), int(fx), int(fy)
			c.delayNum = uint16(body[20])<<8 | uint16(body[21])
			c.delayDen = uint16(body[22])<<8 | uint16(body[23])
			c.dispose, c.blend = body[24], body[25]
			if c.dispose > 2 || c.blend > 1 {
				return nil, pngFormatErr("fcTL dispose or blend op")
			}
			if len(f.frames) >= lim.MaxFrames {
				return nil, &LimitError{Format: pngName, Limit: "frames", Value: int64(len(f.frames) + 1), Max: int64(lim.MaxFrames)}
			}
			if !idatStarted {
				if len(f.frames) != 0 {
					return nil, pngFormatErr("a second fcTL before IDAT")
				}
				f.defaultIsFrame = true
			}
			f.frames = append(f.frames, pngFrame{ctl: c})
			curFrame = len(f.frames) - 1
		case ctFDAT:
			if len(body) < 4 {
				return nil, pngFormatErr("fdAT length")
			}
			if be32(body) != seq {
				return nil, pngFormatErr("APNG sequence number out of order")
			}
			seq++
			if curFrame < 0 {
				return nil, pngFormatErr("fdAT before fcTL")
			}
			if curFrame == 0 && f.defaultIsFrame {
				return nil, pngFormatErr("fdAT for the frame stored in IDAT")
			}
			fr := &f.frames[curFrame]
			fr.data = append(fr.data, body[4:])
			fr.size += len(body) - 4
		case ctEXIF:
			f.hasEXIF = true
			if !o.light {
				f.meta.Exif = append([]byte(nil), body...)
			}
		case ctTEXT, ctZTXT, ctITXT:
			if err := f.parseText(typ, body, lim, o, &metaBytes); err != nil {
				return nil, err
			}
		case ctIEND:
			if len(body) != 0 {
				return nil, pngFormatErr("IEND length")
			}
			haveIEND = true
		default:
			if isCritical(typ) {
				return nil, pngFormatErr("unknown critical chunk %s", string(tb))
			}
		}
		seen[typ] = true
		if haveIEND {
			break
		}
	}
	if !haveIEND {
		return nil, pngFormatErr("IEND missing")
	}
	if pos != len(data) {
		return nil, pngFormatErr("data after IEND")
	}
	if f.idatSize == 0 && len(f.idat) == 0 {
		return nil, pngFormatErr("no IDAT")
	}
	if f.hdr.ct == 3 && !f.hasPLTE {
		return nil, pngFormatErr("palette image without PLTE")
	}
	if f.hasACTL {
		if f.numFrames == 0 || uint64(f.numFrames) != uint64(len(f.frames)) {
			return nil, pngFormatErr("acTL frame count differs from the fcTL chunks")
		}
		for i := range f.frames {
			if i == 0 && f.defaultIsFrame {
				c := f.frames[0].ctl
				if c.x != 0 || c.y != 0 || c.w != f.hdr.w || c.h != f.hdr.h {
					return nil, pngFormatErr("the frame stored in IDAT must cover the canvas")
				}
				continue
			}
			if f.frames[i].size == 0 {
				return nil, pngFormatErr("frame without fdAT data")
			}
		}
	} else if len(f.frames) > 0 {
		return nil, pngFormatErr("fcTL without acTL")
	}
	return f, nil
}

func (f *pngFile) parseIHDR(b []byte, lim Limits) error {
	if len(b) != 13 {
		return pngFormatErr("IHDR length")
	}
	w, h := be32(b), be32(b[4:])
	depth, ct, comp, filt, inter := b[8], b[9], b[10], b[11], b[12]
	if w == 0 || h == 0 || w > 0x7fffffff || h > 0x7fffffff {
		return pngFormatErr("zero or huge dimension")
	}
	if !validPNGDepth(ct, depth) {
		return pngFormatErr("colour type %d with bit depth %d", ct, depth)
	}
	if comp != 0 || filt != 0 || inter > 1 {
		return pngFormatErr("unknown compression, filter or interlace method")
	}
	// Limits come after the structural checks, so a malformed header is a
	// format error rather than a limit error.
	if w > uint32(lim.MaxDimension) {
		return &LimitError{Format: pngName, Limit: "width", Value: int64(w), Max: int64(lim.MaxDimension)}
	}
	if h > uint32(lim.MaxDimension) {
		return &LimitError{Format: pngName, Limit: "height", Value: int64(h), Max: int64(lim.MaxDimension)}
	}
	if int64(w)*int64(h) > lim.MaxPixels {
		return &LimitError{Format: pngName, Limit: "pixels per frame", Value: int64(w) * int64(h), Max: lim.MaxPixels}
	}
	f.hdr = pngHeader{w: int(w), h: int(h), depth: depth, ct: ct, interlaced: inter == 1}
	f.info.ColorType, f.info.BitDepth, f.info.Interlaced = ct, depth, inter == 1
	return nil
}

func (f *pngFile) parsePLTE(b []byte) error {
	if f.hdr.ct == 0 || f.hdr.ct == 4 {
		return pngFormatErr("PLTE in a gray image")
	}
	if len(b) == 0 || len(b)%3 != 0 || len(b)/3 > 256 {
		return pngFormatErr("PLTE length")
	}
	if f.hdr.ct == 3 && len(b)/3 > 1<<f.hdr.depth {
		return pngFormatErr("PLTE has more entries than the bit depth allows")
	}
	f.plte = b
	f.hasPLTE = true
	return nil
}

func (f *pngFile) parseTRNS(b []byte) error {
	switch f.hdr.ct {
	case 0:
		if len(b) != 2 {
			return pngFormatErr("tRNS length")
		}
		if f.hdr.depth < 16 && be16(b) >= 1<<f.hdr.depth {
			return pngFormatErr("tRNS sample out of range")
		}
	case 2:
		if len(b) != 6 {
			return pngFormatErr("tRNS length")
		}
	case 3:
		if !f.hasPLTE {
			return pngFormatErr("tRNS before PLTE")
		}
		if len(b) > len(f.plte)/3 {
			return pngFormatErr("tRNS longer than PLTE")
		}
	default:
		return pngFormatErr("tRNS with an alpha channel")
	}
	f.trns = b
	f.hasTRNS = true
	return nil
}

func be16(b []byte) uint32 { return uint32(b[0])<<8 | uint32(b[1]) }

func (f *pngFile) parseColorChunk(typ uint32, b []byte, lim Limits, o pngParseOpts, metaBytes *int64) error {
	switch typ {
	case ctGAMA:
		if len(b) != 4 {
			return pngFormatErr("gAMA length")
		}
		v := be32(b)
		f.info.Gamma = &v
	case ctCHRM:
		if len(b) != 32 {
			return pngFormatErr("cHRM length")
		}
		var c [8]uint32
		for i := range c {
			c[i] = be32(b[4*i:])
		}
		f.info.Chromaticities = &c
	case ctSRGB:
		if len(b) != 1 {
			return pngFormatErr("sRGB length")
		}
		v := b[0]
		f.info.SRGBIntent = &v
	case ctCICP:
		if len(b) != 4 {
			return pngFormatErr("cICP length")
		}
		c := [4]uint8{b[0], b[1], b[2], b[3]}
		f.info.CICP = &c
	case ctICCP:
		// Profile name (1 to 79 bytes), NUL, compression method 0, zlib data
		// (PNG 3rd ed. section 11.3.3.3).
		nul := indexByte(b, 0)
		if nul < 1 || nul > 79 || len(b) < nul+3 || b[nul+1] != 0 {
			return pngFormatErr("iCCP layout")
		}
		f.hasICC = true
		if o.light {
			return nil
		}
		out, err := pngInflate(b[nul+2:], lim.MaxMetadataBytes-*metaBytes, lim.MaxExpansionRatio)
		switch {
		case err == nil:
			f.meta.ICC = out
			*metaBytes += int64(len(out))
		case errors.Is(err, flate.ErrLimit):
			return &LimitError{Format: pngName, Limit: "metadata bytes", Max: lim.MaxMetadataBytes}
		case errors.Is(err, flate.ErrChecksum):
			// A profile whose checksum fails is not trusted: drop it.
			f.hasICC = false
		default:
			return pngFormatErr("iCCP profile is not a zlib stream")
		}
	}
	return nil
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

// xmpKeyword is the iTXt keyword that carries XMP (XMP specification part 3).
const xmpKeyword = "XML:com.adobe.xmp"

func (f *pngFile) parseText(typ uint32, b []byte, lim Limits, o pngParseOpts, metaBytes *int64) error {
	nul := indexByte(b, 0)
	if nul < 1 || nul > 79 {
		return nil // a malformed text chunk is ignored, as it is only a note
	}
	key := b[:nul]
	rest := b[nul+1:]
	var e TextEntry
	switch typ {
	case ctTEXT:
		e = TextEntry{Keyword: latin1ToUTF8(key), Text: latin1ToUTF8(rest)}
	case ctZTXT:
		if len(rest) < 1 || rest[0] != 0 {
			return nil
		}
		if o.light {
			return nil
		}
		out, err := pngInflate(rest[1:], lim.MaxMetadataBytes-*metaBytes, lim.MaxExpansionRatio)
		if errors.Is(err, flate.ErrLimit) {
			return &LimitError{Format: pngName, Limit: "metadata bytes", Max: lim.MaxMetadataBytes}
		}
		if err != nil {
			return nil
		}
		*metaBytes += int64(len(out))
		e = TextEntry{Keyword: latin1ToUTF8(key), Text: latin1ToUTF8(out), Compressed: true}
	default: // iTXt: flag, method, language tag, translated keyword, text
		if len(rest) < 2 {
			return nil
		}
		flag, method := rest[0], rest[1]
		rest = rest[2:]
		l1 := indexByte(rest, 0)
		if l1 < 0 {
			return nil
		}
		lang := rest[:l1]
		rest = rest[l1+1:]
		l2 := indexByte(rest, 0)
		if l2 < 0 {
			return nil
		}
		trans := rest[:l2]
		text := rest[l2+1:]
		isXMP := string(key) == xmpKeyword
		if isXMP {
			f.hasXMP = true
		}
		if o.light {
			return nil
		}
		if flag == 1 {
			if method != 0 {
				return nil
			}
			out, err := pngInflate(text, lim.MaxMetadataBytes-*metaBytes, lim.MaxExpansionRatio)
			if errors.Is(err, flate.ErrLimit) {
				return &LimitError{Format: pngName, Limit: "metadata bytes", Max: lim.MaxMetadataBytes}
			}
			if err != nil {
				return nil
			}
			*metaBytes += int64(len(out))
			text = out
		}
		if isXMP {
			f.meta.XMP = append([]byte(nil), text...)
			return nil
		}
		e = TextEntry{Keyword: latin1ToUTF8(key), Text: string(text), Language: string(lang),
			TranslatedKeyword: string(trans), Compressed: flag == 1, International: true}
	}
	if !o.light {
		f.meta.Text = append(f.meta.Text, e)
	}
	return nil
}
