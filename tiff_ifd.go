package oneimage

import (
	"encoding/binary"
	"math"
	"sync/atomic"
)

// TIFF container parsing: the header (TIFF 6.0 section 2, BigTIFF version 43),
// image file directories and their entries (section 2, "Image File
// Directory"), and the tags of the baseline and extension sets that decoding
// needs.

// TIFF field types (TIFF 6.0 section 2 and the BigTIFF additions).
const (
	tiffByte      = 1
	tiffASCII     = 2
	tiffShort     = 3
	tiffLong      = 4
	tiffRational  = 5
	tiffSByte     = 6
	tiffUndefined = 7
	tiffSShort    = 8
	tiffSLong     = 9
	tiffSRational = 10
	tiffFloat     = 11
	tiffDouble    = 12
	tiffTIFD      = 13
	tiffLong8     = 16
	tiffSLong8    = 17
	tiffTIFD8     = 18
)

func tiffTypeSize(t uint16) int {
	switch t {
	case tiffByte, tiffASCII, tiffSByte, tiffUndefined:
		return 1
	case tiffShort, tiffSShort:
		return 2
	case tiffLong, tiffSLong, tiffFloat, tiffTIFD:
		return 4
	case tiffRational, tiffSRational, tiffDouble, tiffLong8, tiffSLong8, tiffTIFD8:
		return 8
	}
	return 0
}

// Tags the decoder reads.
const (
	tagNewSubfileType    = 254
	tagImageWidth        = 256
	tagImageLength       = 257
	tagBitsPerSample     = 258
	tagCompression       = 259
	tagPhotometric       = 262
	tagFillOrder         = 266
	tagOrientation       = 274
	tagSamplesPerPixel   = 277
	tagRowsPerStrip      = 278
	tagStripOffsets      = 273
	tagStripByteCounts   = 279
	tagXResolution       = 282
	tagYResolution       = 283
	tagPlanarConfig      = 284
	tagT4Options         = 292
	tagT6Options         = 293
	tagResolutionUnit    = 296
	tagPredictor         = 317
	tagColorMap          = 320
	tagTileWidth         = 322
	tagTileLength        = 323
	tagTileOffsets       = 324
	tagTileByteCounts    = 325
	tagExtraSamples      = 338
	tagSampleFormat      = 339
	tagJPEGTables        = 347
	tagXMP               = 700
	tagICCProfile        = 34675
	tagExifIFD           = 34665
	tagInkSet            = 332
	tagJPEGProc          = 512
	tagJPEGInterchange   = 513
	tagJPEGInterchangeLn = 514
)

type tiffEntry struct {
	tag, typ uint16
	count    uint64
	raw      []byte // the value bytes; nil when they lie outside the file
}

type tiffFile struct {
	data []byte
	bo   binary.ByteOrder
	be   bool
	big  bool
	lim  Limits
	par  int // goroutine cap of the call

	// stripBytes adds up the encoded bytes of the strips and tiles this call
	// decodes, and jpegExcess the blocks their JPEG scans go over beyond what
	// each may by itself.
	stripBytes int64
	jpegExcess atomic.Int64
}

type tiffIFD struct {
	entries []tiffEntry
	offset  uint64
}

func (f *tiffFile) u16(b []byte) int { return int(f.bo.Uint16(b)) }
func (f *tiffFile) u32(b []byte) uint64 {
	return uint64(f.bo.Uint32(b))
}

// parseTIFFHeader checks the header and returns the file and the offset of
// the first directory.
func parseTIFFHeader(data []byte, lim Limits, par int) (*tiffFile, uint64, error) {
	if len(data) < 8 {
		return nil, 0, tiffFormatErr("file shorter than the header")
	}
	f := &tiffFile{data: data, lim: lim, par: par}
	switch {
	case data[0] == 'I' && data[1] == 'I':
		f.bo = binary.LittleEndian
	case data[0] == 'M' && data[1] == 'M':
		f.bo, f.be = binary.BigEndian, true
	default:
		return nil, 0, tiffFormatErr("bad byte order mark")
	}
	switch v := f.u16(data[2:]); v {
	case 42:
		return f, f.u32(data[4:]), nil
	case 43:
		if len(data) < 16 {
			return nil, 0, tiffFormatErr("BigTIFF header is cut short")
		}
		if f.u16(data[4:]) != 8 || f.u16(data[6:]) != 0 {
			return nil, 0, tiffFormatErr("BigTIFF header states an offset size other than 8")
		}
		f.big = true
		return f, f.bo.Uint64(data[8:]), nil
	default:
		return nil, 0, tiffFormatErr("version %d is not 42 or 43", v)
	}
}

// readIFD reads the directory at off and returns it with the offset of the
// next one.
func (f *tiffFile) readIFD(off uint64) (ifd tiffIFD, next uint64, err error) {
	size := uint64(len(f.data))
	if off < 8 || off >= size {
		return ifd, 0, tiffFormatErr("directory offset %d lies outside the file", off)
	}
	var n, entSize, countSize, inline uint64
	pos := off
	if f.big {
		if pos+8 > size {
			return ifd, 0, tiffFormatErr("directory is cut short")
		}
		n = f.bo.Uint64(f.data[pos:])
		pos += 8
		entSize, countSize, inline = 20, 8, 8
	} else {
		if pos+2 > size {
			return ifd, 0, tiffFormatErr("directory is cut short")
		}
		n = uint64(f.u16(f.data[pos:]))
		pos += 2
		entSize, countSize, inline = 12, 4, 4
	}
	if n > (size-pos)/entSize {
		return ifd, 0, tiffFormatErr("directory of %d entries does not fit the file", n)
	}
	ifd.offset = off
	ifd.entries = make([]tiffEntry, 0, n)
	for i := uint64(0); i < n; i++ {
		b := f.data[pos : pos+entSize]
		pos += entSize
		e := tiffEntry{tag: uint16(f.u16(b)), typ: uint16(f.u16(b[2:]))}
		if f.big {
			e.count = f.bo.Uint64(b[4:])
		} else {
			e.count = f.u32(b[4:])
		}
		ts := uint64(tiffTypeSize(e.typ))
		if ts == 0 {
			continue // an unknown field type: the entry cannot be read
		}
		if e.count > math.MaxInt64/ts {
			continue
		}
		total := ts * e.count
		valField := b[4+countSize : 4+countSize+inline]
		if total <= inline {
			e.raw = valField[:total]
		} else {
			var vo uint64
			if f.big {
				vo = f.bo.Uint64(valField)
			} else {
				vo = f.u32(valField)
			}
			if vo <= size && total <= size-vo {
				e.raw = f.data[vo : vo+total]
			}
		}
		ifd.entries = append(ifd.entries, e)
	}
	if pos+countSize <= size {
		if f.big {
			next = f.bo.Uint64(f.data[pos:])
		} else {
			next = f.u32(f.data[pos:])
		}
	}
	return ifd, next, nil
}

// tiffFreeEntries is the number of directory entries any file may hold.
const tiffFreeEntries = 1 << 20

// readIFDs walks the chain of directories. A chain that revisits a directory
// is damaged; more than limit directories is a limit error.
func (f *tiffFile) readIFDs(first uint64, limit int) ([]tiffIFD, error) {
	var out []tiffIFD
	seen := map[uint64]struct{}{}
	off := first
	// Directories of a sound file do not overlap, so all their entries fit the
	// file; ones that do can declare a great many from a few bytes.
	entries, maxEntries := 0, max(tiffFreeEntries, len(f.data)/6)
	for off != 0 {
		if _, dup := seen[off]; dup {
			return nil, tiffFormatErr("the directory chain loops back to offset %d", off)
		}
		seen[off] = struct{}{}
		if len(out) >= limit {
			return nil, &LimitError{Format: tiffName, Limit: "frames", Value: int64(len(out) + 1), Max: int64(limit)}
		}
		ifd, next, err := f.readIFD(off)
		if err != nil {
			return nil, err
		}
		if entries += cap(ifd.entries); entries > maxEntries {
			return nil, &LimitError{Format: tiffName, Limit: "directory entries", Value: int64(entries), Max: int64(maxEntries)}
		}
		out = append(out, ifd)
		off = next
	}
	if len(out) == 0 {
		return nil, tiffFormatErr("the file has no image directory")
	}
	return out, nil
}

func (ifd *tiffIFD) find(tag uint16) *tiffEntry {
	for i := range ifd.entries {
		if ifd.entries[i].tag == tag {
			return &ifd.entries[i]
		}
	}
	return nil
}

// uint returns value i of an integer-typed entry.
func (f *tiffFile) uint(e *tiffEntry, i uint64) (uint64, bool) {
	if e == nil || e.raw == nil || i >= e.count {
		return 0, false
	}
	switch e.typ {
	case tiffByte, tiffUndefined:
		return uint64(e.raw[i]), true
	case tiffShort:
		return uint64(f.bo.Uint16(e.raw[2*i:])), true
	case tiffLong, tiffTIFD:
		return uint64(f.bo.Uint32(e.raw[4*i:])), true
	case tiffLong8, tiffTIFD8:
		return f.bo.Uint64(e.raw[8*i:]), true
	}
	return 0, false
}

// scalar returns the first value of an entry, or def when it is absent.
func (f *tiffFile) scalar(ifd *tiffIFD, tag uint16, def uint64) uint64 {
	if v, ok := f.uint(ifd.find(tag), 0); ok {
		return v
	}
	return def
}

// rational reads a RATIONAL entry as a float64, 0 when absent or invalid.
func (f *tiffFile) rational(e *tiffEntry) float64 {
	if e == nil || e.raw == nil || e.count < 1 {
		return 0
	}
	switch e.typ {
	case tiffRational:
		num, den := f.bo.Uint32(e.raw), f.bo.Uint32(e.raw[4:])
		if den == 0 {
			return 0
		}
		return float64(num) / float64(den)
	case tiffShort, tiffLong:
		v, _ := f.uint(e, 0)
		return float64(v)
	}
	return 0
}
