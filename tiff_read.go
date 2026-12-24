package oneimage

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// tiffDecoder reads TIFF 6.0 and BigTIFF files.
//
// Every image file directory is a frame, in file order, with its own size,
// so frames of one TIFF may differ in size and sample type (unlike other
// formats' frames, which share the canvas size). Decoding returns samples as
// stored: Orientation is reported in [TIFFInfo] and never applied, and no
// colour profile, gamma or other conversion is applied.
//
// Strips and tiles, chunky and planar layouts and both byte orders are read,
// in classic and BigTIFF containers, with these compressions: none, CCITT
// modified Huffman, Group 3 (one- and two-dimensional, with fill bits) and
// Group 4 (FillOrder 2 included), LZW (the TIFF 6.0 form and the older least
// significant bit first form), Deflate under codes 8 and 32946, PackBits, and
// JPEG (new style, with JPEGTables; old-style JPEG only where the file holds
// whole JPEG streams). The horizontal predictor (8 and 16 bits) and the
// floating-point predictor are undone for LZW and Deflate.
//
// Samples of 1 to 8 bits give 8-bit pixmaps and 9 to 16 bits give 16-bit
// ones, scaled to the full range by v*max/(2^n-1), rounded to nearest;
// WhiteIsZero images are inverted. Palette images are expanded to 8-bit RGB
// (or kept as *image.Paletted with [DecodeRequest.KeepIndexed]); their
// 16-bit colour map entries are reduced by v*255/65535. Separated images are
// [CMYK8] or 16-bit CMYK ink amounts, 0 meaning no ink. 32-bit floating point
// samples are kept as Float32 pixmaps, unclamped.
//
// The first extra sample is alpha when ExtraSamples says so (1 associated, 2
// unassociated); associated colour is divided by alpha, rounded to nearest,
// and the pixmap holds straight alpha. Other extra samples, and extra samples
// marked unspecified, are dropped.
//
// Files with signed or 32-bit integer samples, half- or double-precision
// floats, plain (not JPEG-compressed) YCbCr or CIELab are [ErrUnsupported].
// Damaged containers, strips that lie outside the file or hold too little
// data, and directory chains that loop are [ErrFormat]. Region decoding
// (CapRegion) decodes only the strips or tiles the region touches.
type tiffDecoder struct{}

func (tiffDecoder) Capabilities() Capabilities { return CapRegion }

// tiffOpen parses the container and validates every directory.
func tiffOpen(data []byte, lim Limits, par int, keepIndexed bool) (*tiffFile, []*tiffPage, error) {
	f, first, err := parseTIFFHeader(data, lim, par)
	if err != nil {
		return nil, nil, err
	}
	ifds, err := f.readIFDs(first, lim.MaxFrames)
	if err != nil {
		return nil, nil, err
	}
	pages := make([]*tiffPage, len(ifds))
	var total int64
	for i := range ifds {
		p, err := parseTIFFPage(f, &ifds[i], lim, keepIndexed)
		if err != nil {
			return nil, nil, err
		}
		total += int64(p.Width) * int64(p.Height)
		if total > lim.MaxTotalPixels {
			return nil, nil, &LimitError{Format: tiffName, Limit: "total pixels", Value: total, Max: lim.MaxTotalPixels}
		}
		pages[i] = p
	}
	return f, pages, nil
}

func tiffInfoOf(f *tiffFile, pages []*tiffPage) *TIFFInfo {
	ti := &TIFFInfo{BigTIFF: f.big, BigEndian: f.be, Orientation: pages[0].Orientation}
	for _, p := range pages {
		ti.Pages = append(ti.Pages, p.TIFFPage)
	}
	return ti
}

func (tiffDecoder) Identify(data []byte, lim Limits) (Info, error) {
	lim = lim.Resolved()
	f, pages, err := tiffOpen(data, lim, 1, false)
	if err != nil {
		return Info{}, err
	}
	p := pages[0]
	info := Info{
		Format: tiffName, Width: p.Width, Height: p.Height, NumFrames: len(pages),
		BitDepth: p.fmt.BitDepth(), HasAlpha: p.fmt.HasAlpha(), Details: tiffInfoOf(f, pages),
	}
	for _, pg := range pages {
		info.FrameInfo = append(info.FrameInfo, FrameInfo{Width: pg.Width, Height: pg.Height})
	}
	info.Metadata.Orientation = p.Orientation
	info.HasICC = f.ifdBlob(p.ifd, tagICCProfile) != nil
	info.HasXMP = f.ifdBlob(p.ifd, tagXMP) != nil
	info.HasExif = p.ifd.find(tagExifIFD) != nil
	return info, nil
}

func (tiffDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	lim := req.Limits.Resolved()
	f, pages, err := tiffOpen(data, lim, workersFor(req.Parallelism), req.KeepIndexed)
	if err != nil {
		return nil, err
	}
	img := &Image{Format: tiffName, Details: tiffInfoOf(f, pages)}
	region := req.Region.Canon()
	if req.FrameLimit > 0 && req.FrameLimit < len(pages) {
		pages = pages[:req.FrameLimit]
	}
	// The pages are summed before the first is decoded.
	var size int64
	for _, p := range pages {
		r := p.bounds()
		if !region.Empty() {
			r = region.Intersect(r)
		}
		size += int64(r.Dx()) * int64(r.Dy()) * int64(p.fmt.BytesPerPixel())
	}
	if len(pages) > 1 {
		if err := lim.checkFramesBytes(tiffName, size, len(data)); err != nil {
			return nil, err
		}
	}
	var total int64
	for _, p := range pages {
		r := p.bounds()
		if !region.Empty() {
			if !region.In(r) {
				return nil, fmt.Errorf("%w: region %v lies outside the %v page", ErrOperation, region, r)
			}
			r = region
		}
		total += int64(r.Dx()) * int64(r.Dy())
		if total > lim.MaxTotalPixels {
			return nil, &LimitError{Format: tiffName, Limit: "total pixels", Value: total, Max: lim.MaxTotalPixels}
		}
		if err := req.cancelled(); err != nil {
			return nil, err
		}
		fr, err := p.decode(r)
		if err != nil {
			return nil, err
		}
		img.Frames = append(img.Frames, Frame{Image: fr})
	}
	md, err := f.metadata(pages[0].ifd, lim)
	if err != nil {
		return nil, err
	}
	md.Orientation = pages[0].Orientation
	img.Metadata = md
	return img, nil
}

// ifdBlob returns the bytes of a BYTE or UNDEFINED entry, nil when absent.
func (f *tiffFile) ifdBlob(ifd *tiffIFD, tag uint16) []byte {
	e := ifd.find(tag)
	if e == nil || e.raw == nil || e.count == 0 || tiffTypeSize(e.typ) != 1 {
		return nil
	}
	return e.raw
}

func (f *tiffFile) metadata(ifd *tiffIFD, lim Limits) (Metadata, error) {
	var md Metadata
	var size int64
	take := func(b []byte) ([]byte, error) {
		if b == nil {
			return nil, nil
		}
		size += int64(len(b))
		if size > lim.MaxMetadataBytes {
			return nil, &LimitError{Format: tiffName, Limit: "metadata bytes", Value: size, Max: lim.MaxMetadataBytes}
		}
		return append([]byte(nil), b...), nil
	}
	var err error
	if md.ICC, err = take(f.ifdBlob(ifd, tagICCProfile)); err != nil {
		return md, err
	}
	if md.XMP, err = take(f.ifdBlob(ifd, tagXMP)); err != nil {
		return md, err
	}
	if ifd.find(tagExifIFD) != nil || ifd.find(tagGPSIFD) != nil {
		ex := f.buildExif(ifd)
		if md.Exif, err = take(ex); err != nil {
			return md, err
		}
	}
	return md, nil
}

const tagGPSIFD = 34853

// Tags of the main directory copied into the synthesised Exif block.
var tiffExifMainTags = []uint16{270, 271, 272, 274, 305, 306, 315, 33432}

type tiffOutEntry struct {
	tag, typ uint16
	count    uint32
	val      []byte // little-endian value bytes
	sub      int    // when > 0: an index into the sub-IFD list (the value is its offset)
}

// valueOrder returns the entry's value bytes in big-endian (be) or
// little-endian order, nil when the type cannot be written in a TIFF.
func (f *tiffFile) valueOrder(e *tiffEntry, be bool) []byte {
	ts := tiffTypeSize(e.typ)
	if e.raw == nil || ts == 0 || e.typ >= tiffLong8 || e.count > 1<<24 {
		return nil
	}
	out := append([]byte(nil), e.raw...)
	if f.be != be {
		w := ts
		if e.typ == tiffRational || e.typ == tiffSRational {
			w = 4
		}
		for i := 0; i+w <= len(out); i += w {
			for a, b := i, i+w-1; a < b; a, b = a+1, b-1 {
				out[a], out[b] = out[b], out[a]
			}
		}
	}
	return out
}

// readSubIFD reads the directory a pointer entry names.
func (f *tiffFile) readSubIFD(ptr *tiffEntry) *tiffIFD {
	off, ok := f.uint(ptr, 0)
	if !ok {
		return nil
	}
	ifd, _, err := f.readIFD(off)
	if err != nil {
		return nil
	}
	return &ifd
}

// buildExif assembles a little-endian TIFF stream holding the descriptive
// tags of the first directory, the Exif directory and the GPS directory, the
// form [Metadata.Exif] has. It returns nil when nothing could be copied.
func (f *tiffFile) buildExif(main *tiffIFD) []byte {
	var subs [][]tiffOutEntry
	collect := func(ifd *tiffIFD, skip func(uint16) bool) []tiffOutEntry {
		var out []tiffOutEntry
		for i := range ifd.entries {
			e := &ifd.entries[i]
			if skip(e.tag) {
				continue
			}
			if v := f.valueOrder(e, false); v != nil {
				out = append(out, tiffOutEntry{tag: e.tag, typ: e.typ, count: uint32(e.count), val: v})
			}
		}
		return out
	}
	var top []tiffOutEntry
	for _, t := range tiffExifMainTags {
		if e := main.find(t); e != nil {
			if v := f.valueOrder(e, false); v != nil {
				top = append(top, tiffOutEntry{tag: t, typ: e.typ, count: uint32(e.count), val: v})
			}
		}
	}
	for _, t := range []uint16{tagExifIFD, tagGPSIFD} {
		if e := main.find(t); e != nil {
			if sub := f.readSubIFD(e); sub != nil {
				ents := collect(sub, func(tag uint16) bool { return tag == 40965 || tag == tagExifIFD || tag == tagGPSIFD })
				subs = append(subs, ents)
				top = append(top, tiffOutEntry{tag: t, typ: tiffLong, count: 1, sub: len(subs)})
			}
		}
	}
	if len(top) == 0 {
		return nil
	}
	buf := []byte{'I', 'I', 42, 0, 0, 0, 0, 0}
	subOff := make([]int, len(subs)+1)
	write := func(ents []tiffOutEntry) int {
		sort.SliceStable(ents, func(i, j int) bool { return ents[i].tag < ents[j].tag })
		if len(buf)&1 != 0 {
			buf = append(buf, 0)
		}
		off := len(buf)
		n := len(ents)
		buf = append(buf, make([]byte, 2+12*n+4)...)
		binary.LittleEndian.PutUint16(buf[off:], uint16(n))
		for i, e := range ents {
			eo := off + 2 + 12*i
			binary.LittleEndian.PutUint16(buf[eo:], e.tag)
			binary.LittleEndian.PutUint16(buf[eo+2:], e.typ)
			binary.LittleEndian.PutUint32(buf[eo+4:], e.count)
			switch {
			case e.sub > 0:
				binary.LittleEndian.PutUint32(buf[eo+8:], uint32(subOff[e.sub]))
			case len(e.val) <= 4:
				copy(buf[eo+8:eo+12], e.val)
			default:
				if len(buf)&1 != 0 {
					buf = append(buf, 0)
				}
				binary.LittleEndian.PutUint32(buf[eo+8:], uint32(len(buf)))
				buf = append(buf, e.val...)
			}
		}
		return off
	}
	for i, s := range subs {
		subOff[i+1] = write(s)
	}
	first := write(top)
	binary.LittleEndian.PutUint32(buf[4:], uint32(first))
	return buf
}
