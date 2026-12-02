package oneimage

import (
	"fmt"
	"strings"
	"time"
)

// GPS is a position read from the GPS IFD of an Exif block.
type GPS struct {
	// Latitude and Longitude are in decimal degrees, south and west negative.
	Latitude, Longitude float64
	// Altitude is in metres above sea level, negative below; it is meaningful
	// only when HasAltitude is set.
	Altitude    float64
	HasAltitude bool
}

// ExifFields are the commonly used tags of an Exif block. A tag that is
// missing, has an unexpected type or holds an invalid value is left at its
// zero value, so a damaged tag never hides the others.
type ExifFields struct {
	// Orientation is 1 to 8, or 0 when the tag is absent or not a SHORT in
	// that range.
	Orientation int
	// PixelWidth and PixelHeight come from PixelXDimension and PixelYDimension
	// in the Exif IFD, falling back to ImageWidth and ImageLength of the first
	// IFD; 0 when absent.
	PixelWidth, PixelHeight int
	// Make, Model and Software are the ASCII tags of the first IFD, up to the
	// first NUL, with trailing spaces trimmed.
	Make, Model, Software string
	// CaptureTime is DateTimeOriginal, else DateTimeDigitized, else DateTime,
	// as a wall-clock time with no zone (reported in UTC); zero when absent
	// or unparsable.
	CaptureTime time.Time
	// GPS is the position, nil unless latitude and longitude are both present
	// and valid.
	GPS *GPS
}

const (
	exifTagImageWidth  = 0x0100
	exifTagImageLength = 0x0101
	exifTagMake        = 0x010F
	exifTagModel       = 0x0110
	exifTagOrientation = 0x0112
	exifTagSoftware    = 0x0131
	exifTagDateTime    = 0x0132
	exifTagExifIFD     = 0x8769
	exifTagGPSIFD      = 0x8825
	exifTagDTOriginal  = 0x9003
	exifTagDTDigitized = 0x9004
	exifTagPixelX      = 0xA002
	exifTagPixelY      = 0xA003
)

// exifMaxEntries bounds the entries read from one IFD (the 16-bit count field
// allows 65535; real blocks have a few dozen).
const exifMaxEntries = 4096

type exifBlock struct {
	b  []byte
	le bool
}

type exifEntry struct {
	tag, typ int
	count    uint32
	valOff   int // offset of the 4-byte value field in the block
}

func (x *exifBlock) u16(o int) int {
	if o < 0 || o+2 > len(x.b) {
		return 0
	}
	if x.le {
		return int(x.b[o]) | int(x.b[o+1])<<8
	}
	return int(x.b[o])<<8 | int(x.b[o+1])
}

func (x *exifBlock) u32(o int) uint32 {
	if o < 0 || o+4 > len(x.b) {
		return 0
	}
	if x.le {
		return uint32(x.b[o]) | uint32(x.b[o+1])<<8 | uint32(x.b[o+2])<<16 | uint32(x.b[o+3])<<24
	}
	return uint32(x.b[o])<<24 | uint32(x.b[o+1])<<16 | uint32(x.b[o+2])<<8 | uint32(x.b[o+3])
}

// exifOpen checks the TIFF header of an Exif block (TIFF 6.0 section 2; the
// "Exif\0\0" prefix some containers keep is skipped) and returns the reader
// and the offset of the first IFD.
func exifOpen(data []byte) (*exifBlock, int, error) {
	if len(data) >= 6 && string(data[:6]) == "Exif\x00\x00" {
		data = data[6:]
	}
	if len(data) < 8 {
		return nil, 0, formatErr("exif", "block shorter than a TIFF header")
	}
	x := &exifBlock{b: data}
	switch string(data[:2]) {
	case "II":
		x.le = true
	case "MM":
	default:
		return nil, 0, formatErr("exif", "no byte order mark")
	}
	if x.u16(2) != 42 {
		return nil, 0, formatErr("exif", "bad TIFF magic number")
	}
	off := int(x.u32(4))
	if off < 8 || off+2 > len(data) {
		return nil, 0, formatErr("exif", "first IFD lies outside the block")
	}
	return x, off, nil
}

// ifd lists the entries of the IFD at off that lie inside the block.
func (x *exifBlock) ifd(off int) []exifEntry {
	if off < 8 || off+2 > len(x.b) {
		return nil
	}
	n := x.u16(off)
	if n > exifMaxEntries {
		n = exifMaxEntries
	}
	var out []exifEntry
	for i := 0; i < n; i++ {
		e := off + 2 + i*12
		if e+12 > len(x.b) {
			break
		}
		out = append(out, exifEntry{tag: x.u16(e), typ: x.u16(e + 2), count: x.u32(e + 4), valOff: e + 8})
	}
	return out
}

func exifFind(es []exifEntry, tag int) (exifEntry, bool) {
	for _, e := range es {
		if e.tag == tag {
			return e, true
		}
	}
	return exifEntry{}, false
}

// dataOff returns the offset of an entry's value: inline when it fits in four
// bytes, else where the field points. -1 when it lies outside the block.
func (x *exifBlock) dataOff(e exifEntry, unit int) int {
	size := uint64(e.count) * uint64(unit)
	if size == 0 || size > uint64(len(x.b)) {
		return -1
	}
	o := e.valOff
	if size > 4 {
		o = int(x.u32(e.valOff))
	}
	if o < 0 || o+int(size) > len(x.b) {
		return -1
	}
	return o
}

// data returns the bytes of an entry's value, nil when they lie outside.
func (x *exifBlock) data(e exifEntry, unit int) []byte {
	o := x.dataOff(e, unit)
	if o < 0 {
		return nil
	}
	return x.b[o : o+int(e.count)*unit]
}

// uint reads a SHORT or LONG entry holding one value.
func (x *exifBlock) uint(e exifEntry) (int, bool) {
	if e.count != 1 {
		return 0, false
	}
	switch e.typ {
	case 3:
		return x.u16(e.valOff), true
	case 4:
		v := x.u32(e.valOff)
		if v > 1<<31-1 {
			return 0, false
		}
		return int(v), true
	}
	return 0, false
}

func (x *exifBlock) ascii(e exifEntry) (string, bool) {
	if e.typ != 2 {
		return "", false
	}
	d := x.data(e, 1)
	if d == nil {
		return "", false
	}
	if i := strings.IndexByte(string(d), 0); i >= 0 {
		d = d[:i]
	}
	return strings.TrimRight(string(d), " "), true
}

// rationals reads n RATIONAL values as float64; ok is false when one has a
// zero denominator.
func (x *exifBlock) rationals(e exifEntry, n int) ([]float64, bool) {
	if e.typ != 5 || int(e.count) < n {
		return nil, false
	}
	o := x.dataOff(e, 8)
	if o < 0 {
		return nil, false
	}
	out := make([]float64, n)
	for i := range out {
		num, den := x.u32(o+i*8), x.u32(o+i*8+4)
		if den == 0 {
			return nil, false
		}
		out[i] = float64(num) / float64(den)
	}
	return out, true
}

// ParseExif reads the common tags of an Exif block: a TIFF stream as found in
// [Metadata.Exif], with or without a leading "Exif\0\0". Both byte orders are
// read. Only the first IFD, the Exif IFD and the GPS IFD are visited, each
// once, so a block whose IFD chain loops cannot hang the reader. A block that
// is not a TIFF stream, or whose first IFD lies outside it, is a
// [FormatError]; damaged individual tags are skipped (see [ExifFields]).
func ParseExif(exif []byte) (ExifFields, error) {
	var f ExifFields
	x, off, err := exifOpen(exif)
	if err != nil {
		return f, err
	}
	ifd0 := x.ifd(off)
	if e, ok := exifFind(ifd0, exifTagOrientation); ok && e.typ == 3 {
		if v, ok := x.uint(e); ok && v >= 1 && v <= 8 {
			f.Orientation = v
		}
	}
	f.Make, _ = x.asciiTag(ifd0, exifTagMake)
	f.Model, _ = x.asciiTag(ifd0, exifTagModel)
	f.Software, _ = x.asciiTag(ifd0, exifTagSoftware)

	var exifIFD []exifEntry
	if e, ok := exifFind(ifd0, exifTagExifIFD); ok && e.typ == 4 {
		if o, ok := x.uint(e); ok {
			exifIFD = x.ifd(o)
		}
	}
	f.PixelWidth = x.uintTag(exifIFD, exifTagPixelX)
	f.PixelHeight = x.uintTag(exifIFD, exifTagPixelY)
	if f.PixelWidth == 0 {
		f.PixelWidth = x.uintTag(ifd0, exifTagImageWidth)
	}
	if f.PixelHeight == 0 {
		f.PixelHeight = x.uintTag(ifd0, exifTagImageLength)
	}
	for _, c := range []struct {
		ifd []exifEntry
		tag int
	}{{exifIFD, exifTagDTOriginal}, {exifIFD, exifTagDTDigitized}, {ifd0, exifTagDateTime}} {
		if s, ok := x.asciiTag(c.ifd, c.tag); ok {
			if t, err := time.Parse("2006:01:02 15:04:05", s); err == nil {
				f.CaptureTime = t
				break
			}
		}
	}
	if e, ok := exifFind(ifd0, exifTagGPSIFD); ok && e.typ == 4 {
		if o, ok := x.uint(e); ok {
			f.GPS = x.gps(x.ifd(o))
		}
	}
	return f, nil
}

func (x *exifBlock) asciiTag(es []exifEntry, tag int) (string, bool) {
	if e, ok := exifFind(es, tag); ok {
		return x.ascii(e)
	}
	return "", false
}

func (x *exifBlock) uintTag(es []exifEntry, tag int) int {
	if e, ok := exifFind(es, tag); ok {
		v, _ := x.uint(e)
		return v
	}
	return 0
}

// gps reads the position tags (Exif 2.32 section 4.6.6): latitude and
// longitude are degrees, minutes and seconds as three rationals with a
// hemisphere letter; altitude is one rational with a reference byte (1 means
// below sea level).
func (x *exifBlock) gps(es []exifEntry) *GPS {
	dms := func(valTag, refTag int, neg byte) (float64, bool) {
		e, ok := exifFind(es, valTag)
		if !ok {
			return 0, false
		}
		v, ok := x.rationals(e, 3)
		if !ok {
			return 0, false
		}
		deg := v[0] + v[1]/60 + v[2]/3600
		if r, ok := x.asciiTag(es, refTag); ok && len(r) > 0 && r[0] == neg {
			deg = -deg
		}
		return deg, true
	}
	lat, ok1 := dms(2, 1, 'S')
	lon, ok2 := dms(4, 3, 'W')
	if !ok1 || !ok2 {
		return nil
	}
	g := &GPS{Latitude: lat, Longitude: lon}
	if e, ok := exifFind(es, 6); ok {
		if v, ok := x.rationals(e, 1); ok {
			g.Altitude, g.HasAltitude = v[0], true
			if r, ok := exifFind(es, 5); ok && r.typ == 1 && r.count == 1 && x.b[r.valOff] == 1 {
				g.Altitude = -g.Altitude
			}
		}
	}
	return g
}

// TryParseExif is [ParseExif] reporting failure as ok == false.
func TryParseExif(exif []byte) (f ExifFields, ok bool) {
	f, err := ParseExif(exif)
	return f, err == nil
}

// ExifForOutput returns a copy of an Exif block with its size and orientation
// tags set for an image of the given size and orientation: Orientation in the
// first IFD and PixelXDimension and PixelYDimension in the Exif IFD, each
// rewritten in place when present (absent tags are not added), so every other
// tag and offset is untouched. The result never carries the "Exif\0\0"
// prefix. An empty block gives nil. A block that cannot be parsed is a
// [FormatError]; an orientation outside 1 to 8 is an [ErrOperation].
func ExifForOutput(exif []byte, width, height, orientation int) ([]byte, error) {
	if orientation < 1 || orientation > 8 {
		return nil, fmt.Errorf("%w: orientation %d is not 1 to 8", ErrOperation, orientation)
	}
	if len(exif) == 0 {
		return nil, nil
	}
	x, off, err := exifOpen(exif)
	if err != nil {
		return nil, err
	}
	out := append([]byte(nil), x.b...)
	w := &exifBlock{b: out, le: x.le}
	put16 := func(o, v int) {
		if w.le {
			out[o], out[o+1] = byte(v), byte(v>>8)
		} else {
			out[o], out[o+1] = byte(v>>8), byte(v)
		}
	}
	put32 := func(o, v int) {
		if w.le {
			out[o], out[o+1], out[o+2], out[o+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
		} else {
			out[o], out[o+1], out[o+2], out[o+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
		}
	}
	// A dimension is written in the entry's own type when it fits; a SHORT
	// that cannot hold it becomes a LONG, which the four-byte value field has
	// room for.
	setDim := func(e exifEntry, v int) {
		if e.count != 1 || (e.typ != 3 && e.typ != 4) {
			return
		}
		if e.typ == 3 && v <= 0xFFFF {
			put16(e.valOff, v)
			put16(e.valOff+2, 0)
			return
		}
		put16(e.valOff-6, 4)
		put32(e.valOff, v)
	}
	ifd0 := w.ifd(off)
	if e, ok := exifFind(ifd0, exifTagOrientation); ok && e.typ == 3 && e.count == 1 {
		put16(e.valOff, orientation)
		put16(e.valOff+2, 0)
	}
	if e, ok := exifFind(ifd0, exifTagExifIFD); ok && e.typ == 4 {
		if o, ok := w.uint(e); ok {
			ex := w.ifd(o)
			if e, ok := exifFind(ex, exifTagPixelX); ok {
				setDim(e, width)
			}
			if e, ok := exifFind(ex, exifTagPixelY); ok {
				setDim(e, height)
			}
		}
	}
	return out, nil
}
