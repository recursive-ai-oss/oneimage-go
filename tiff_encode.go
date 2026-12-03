package oneimage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"math"
	"sort"

	"recursiveai.org/go/oneimage/internal/flate"
	"recursiveai.org/go/oneimage/internal/lzw"
)

// tiffEncoder writes TIFF 6.0 and BigTIFF files, one page per frame; see
// [TIFFOptions].
//
// Gray, RGB and CMYK pixmaps of 8 or 16 bits and 32-bit floats are written as
// they are; straight alpha becomes an unassociated extra sample and
// premultiplied alpha an associated one, so the pixels read back exactly.
// Half-float pixmaps are widened to 32-bit floats. An *image.Paletted frame
// is written as a palette image. Other image types are converted to 8-bit
// RGBA. Lab pixmaps are an [ErrUnsupported] error.
//
// Samples are written in the byte order the options choose (little endian by
// default), in strips of the chosen height. The ICC profile and XMP packet of
// the image are written to the first page unless StripMetadata is set, and so
// is its Exif block (the main directory's descriptive tags, the Exif and GPS
// directories). A page's orientation is taken from the Exif block or from the
// [TIFFInfo] of a decoded TIFF, and its resolution from the latter.
type tiffEncoder struct{}

// tiffOut is the page layout the encoder chose for one frame.
type tiffOut struct {
	w, h      int
	bps       int
	spp       int
	photo     int
	sampleFmt int
	extra     int // ExtraSamples value, 0 for none
	pix8      []uint8
	pix16     []uint16
	pixF      []float32
	stride    int // samples
	cmap      []uint16
	orient    int
	xres      float64
	yres      float64
	runit     int
}

func tiffPagePixmap(fr image.Image) (*tiffOut, error) {
	if pal, ok := fr.(*image.Paletted); ok {
		o := &tiffOut{w: pal.Rect.Dx(), h: pal.Rect.Dy(), bps: 8, spp: 1, photo: 3, sampleFmt: 1,
			pix8: pal.Pix, stride: pal.Stride}
		if len(pal.Palette) <= 256 {
			o.cmap = make([]uint16, 3*256)
			for i, c := range pal.Palette {
				r, g, b, a := c.RGBA()
				if a != 0xffff {
					goto expand // a palette with transparency is written as RGBA
				}
				o.cmap[i], o.cmap[256+i], o.cmap[512+i] = uint16(r), uint16(g), uint16(b)
			}
			// Rows start at the rectangle's origin in Pix.
			o.pix8 = pal.Pix[pal.PixOffset(pal.Rect.Min.X, pal.Rect.Min.Y):]
			return o, nil
		}
	}
expand:
	var pm *Pixmap
	switch v := fr.(type) {
	case *Pixmap:
		pm = v
	default:
		pm = FromImage(fr)
	}
	if pm == nil {
		return nil, errNoPixels()
	}
	f := pm.Format
	if f.Model == Lab {
		return nil, tiffUnsupported("writing Lab pixels")
	}
	if f.Sample == Float16 {
		q, err := pm.Convert(PixelFormat{f.Model, Float32, f.Alpha})
		if err != nil {
			return nil, err
		}
		pm, f = q, q.Format
	}
	o := &tiffOut{w: pm.Rect.Dx(), h: pm.Rect.Dy(), pix8: pm.Pix8, pix16: pm.Pix16, pixF: pm.PixF, stride: pm.Stride}
	tiffFormatFields(o, f)
	return o, nil
}

// tiffFormatFields sets the sample layout of a page (TIFF 6.0 section 8:
// BitsPerSample, PhotometricInterpretation, SampleFormat, ExtraSamples) from
// a pixel format.
func tiffFormatFields(o *tiffOut, f PixelFormat) {
	o.spp, o.sampleFmt = f.Channels(), 1
	switch f.Sample {
	case Uint8:
		o.bps = 8
	case Uint16:
		o.bps = 16
	case Float32:
		o.bps, o.sampleFmt = 32, 3
	}
	switch f.Model {
	case Gray:
		o.photo = 1
	case RGB:
		o.photo = 2
	case CMYK:
		o.photo = 5
	}
	switch f.Alpha {
	case AlphaStraight:
		o.extra = 2
	case AlphaPremultiplied:
		o.extra = 1
	}
}

func (tiffEncoder) Encode(w io.Writer, img *Image, opts any, _ *EncodeRequest) error {
	var o TIFFOptions
	switch v := opts.(type) {
	case nil:
	case *TIFFOptions:
		if v != nil {
			o = *v
		}
	case TIFFOptions:
		o = v
	default:
		return errOptions(tiffName, opts)
	}
	if img == nil || len(img.Frames) == 0 {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	if err := tiffCheckOptions(&o); err != nil {
		return err
	}
	e := &tiffWriter{o: o, par: img.par}
	if o.Compression == TIFFCompressionNone || o.Compression == TIFFCompressionPackBits {
		// Room for the samples, so the buffer is not regrown while strips are appended.
		var n int64
		for _, fr := range img.Frames {
			if pm, ok := fr.Image.(*Pixmap); ok {
				n += int64(pm.Rect.Dx()) * int64(pm.Rect.Dy()) * int64(pm.Format.Channels()*pm.Format.BitDepth()/8)
			} else if fr.Image != nil {
				b := fr.Image.Bounds()
				n += int64(b.Dx()) * int64(b.Dy()) * 4
			}
		}
		if o.Compression == TIFFCompressionNone {
			n = 0 // eight-bit strips are written from the pixel slice itself
			for _, fr := range img.Frames {
				switch m := fr.Image.(type) {
				case *image.RGBA, *image.NRGBA, *image.Gray, *image.CMYK:
				case *Pixmap:
					if m.Pix8 == nil {
						n += int64(m.Rect.Dx()) * int64(m.Rect.Dy()) * int64(m.Format.Channels()*m.Format.BitDepth()/8)
					}
				default:
					if fr.Image != nil {
						b := fr.Image.Bounds()
						n += int64(b.Dx()) * int64(b.Dy()) * 8
					}
				}
			}
		}
		e.buf = make([]byte, 0, min(n, 1<<28)+4096)
	}
	if o.BigEndian {
		e.bo = binary.BigEndian
	} else {
		e.bo = binary.LittleEndian
	}
	var ti *TIFFInfo
	if v, ok := img.Details.(*TIFFInfo); ok {
		ti = v
	}
	if o.BigTIFF {
		e.buf = append(e.buf, e.hdr(43)...)
		e.buf = append(e.buf, make([]byte, 8)...) // first IFD offset, patched later
	} else {
		e.buf = append(e.buf, e.hdr(42)...)
		e.buf = append(e.buf, make([]byte, 4)...)
	}
	patch := 4 // where the pointer to the next directory lives
	if o.BigTIFF {
		patch = 8
	}
	for i, fr := range img.Frames {
		if fr.Image == nil {
			return errNoPixels()
		}
		p, err := tiffPagePixmap(fr.Image)
		if err != nil {
			return err
		}
		if p.w <= 0 || p.h <= 0 {
			return fmt.Errorf("%w: empty image", ErrOperation)
		}
		p.orient = 1
		if ti != nil && i < len(ti.Pages) {
			tp := ti.Pages[i]
			p.orient, p.xres, p.yres, p.runit = tp.Orientation, tp.XResolution, tp.YResolution, tp.ResolutionUnit
		} else if i == 0 {
			p.orient = img.Metadata.EffectiveOrientation()
		}
		off, next, err := e.page(p, i == 0, &img.Metadata)
		if err != nil {
			return err
		}
		e.putOffset(patch, off)
		patch = next
	}
	if !o.BigTIFF && e.pos() > math.MaxUint32 {
		return &LimitError{Format: tiffName, Limit: "classic TIFF file size (use BigTIFF)", Value: int64(e.pos()), Max: math.MaxUint32}
	}
	done := 0
	for _, sg := range e.segs {
		if sg.at > done {
			if _, err := w.Write(e.buf[done:sg.at]); err != nil {
				return err
			}
			done = sg.at
		}
		if _, err := w.Write(sg.data); err != nil {
			return err
		}
	}
	_, err := w.Write(e.buf[done:])
	return err
}

// tiffCheckOptions validates the encoder options and fills in the defaults.
func tiffCheckOptions(o *TIFFOptions) error {
	switch o.Compression {
	case 0, TIFFCompressionNone, TIFFCompressionLZW, TIFFCompressionDeflate, TIFFCompressionPackBits:
	default:
		return tiffUnsupported("writing " + o.Compression.String() + " compression")
	}
	if o.Compression == 0 {
		o.Compression = TIFFCompressionNone
	}
	if o.DeflateLevel < 0 || o.DeflateLevel > 9 {
		return fmt.Errorf("%w: Deflate level %d is outside 1..9", ErrOperation, o.DeflateLevel)
	}
	if o.DeflateLevel == 0 {
		o.DeflateLevel = 6
	}
	if o.RowsPerStrip < 0 {
		return fmt.Errorf("%w: rows per strip %d", ErrOperation, o.RowsPerStrip)
	}
	return nil
}

// tiffOrder is a byte order that can also append.
type tiffOrder interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

type tiffWriter struct {
	par int // goroutine cap for this encode
	o   TIFFOptions
	bo  tiffOrder
	buf []byte
	// segs are pixel runs written straight from the caller's slice instead of
	// being copied into buf: each goes out just before buf[at:]. ext is their
	// total length, so a file offset is len(buf)+ext.
	segs []tiffSeg
	ext  int
	// base is the file offset of buf[0]: zero when buf holds the whole file, and
	// the position of the first buffered byte when a streaming writer keeps only
	// the directory it is building.
	base int
}

type tiffSeg struct {
	at   int
	data []byte
}

// pos is the file offset of the next byte to be written.
func (e *tiffWriter) pos() int { return e.base + len(e.buf) + e.ext }

func (e *tiffWriter) hdr(version int) []byte {
	b := make([]byte, 4)
	if e.o.BigEndian {
		b[0], b[1] = 'M', 'M'
	} else {
		b[0], b[1] = 'I', 'I'
	}
	e.bo.PutUint16(b[2:], uint16(version))
	if version == 43 {
		b = append(b, 0, 0, 0, 0)
		e.bo.PutUint16(b[4:], 8)
	}
	return b
}

func (e *tiffWriter) putOffset(at int, off int) {
	if e.o.BigTIFF {
		e.bo.PutUint64(e.buf[at:], uint64(off))
	} else {
		e.bo.PutUint32(e.buf[at:], uint32(off))
	}
}

type tiffTag struct {
	tag, typ uint16
	count    int
	val      []byte // value bytes in the file's byte order
}

func (e *tiffWriter) short(tag uint16, vs ...int) tiffTag {
	b := make([]byte, 2*len(vs))
	for i, v := range vs {
		e.bo.PutUint16(b[2*i:], uint16(v))
	}
	return tiffTag{tag, tiffShort, len(vs), b}
}

func (e *tiffWriter) long(tag uint16, vs ...int) tiffTag {
	b := make([]byte, 4*len(vs))
	for i, v := range vs {
		e.bo.PutUint32(b[4*i:], uint32(v))
	}
	return tiffTag{tag, tiffLong, len(vs), b}
}

func (e *tiffWriter) offsets(tag uint16, vs []int) tiffTag {
	if e.o.BigTIFF {
		b := make([]byte, 8*len(vs))
		for i, v := range vs {
			e.bo.PutUint64(b[8*i:], uint64(v))
		}
		return tiffTag{tag, tiffLong8, len(vs), b}
	}
	return e.long(tag, vs...)
}

func (e *tiffWriter) rational(tag uint16, v float64) tiffTag {
	const den = 10000
	b := make([]byte, 8)
	e.bo.PutUint32(b, uint32(math.Min(math.Round(v*den), math.MaxUint32)))
	e.bo.PutUint32(b[4:], den)
	return tiffTag{tag, tiffRational, 1, b}
}

// page writes one page and returns the offset of its directory and the
// position of its next-directory pointer.
func (e *tiffWriter) page(p *tiffOut, first bool, md *Metadata) (ifdOff, nextAt int, err error) {
	o := e.o
	bytesPerRow := (p.w*p.spp*p.bps + 7) / 8
	rps := o.RowsPerStrip
	if rps == 0 {
		rps = max(1, (64<<10)/max(bytesPerRow, 1))
	}
	rps = min(rps, p.h)
	pred := 1
	if o.Predictor && (o.Compression == TIFFCompressionLZW || o.Compression == TIFFCompressionDeflate) {
		switch p.bps {
		case 8, 16:
			pred = 2
		case 32:
			pred = 3
		}
	}
	nStrips := (p.h + rps - 1) / rps
	offs := make([]int, nStrips)
	cnts := make([]int, nStrips)
	if o.Compression == TIFFCompressionNone {
		// Eight-bit rows that are contiguous in the source are written from it
		// as they are; anything else is converted into the file buffer.
		direct := p.bps == 8 && p.stride == bytesPerRow
		for s := 0; s < nStrips; s++ {
			y0 := s * rps
			y1 := min(y0+rps, p.h)
			offs[s] = e.pos()
			if direct {
				data := p.pix8[y0*p.stride : y0*p.stride+(y1-y0)*bytesPerRow : y0*p.stride+(y1-y0)*bytesPerRow]
				e.segs = append(e.segs, tiffSeg{len(e.buf), data})
				e.ext += len(data)
			} else {
				for y := y0; y < y1; y++ {
					e.buf = e.appendRow(e.buf, p, y, pred)
				}
			}
			cnts[s] = e.pos() - offs[s]
			if e.pos()&1 != 0 {
				e.buf = append(e.buf, 0)
			}
		}
	} else {
		// Strips are separate compressed streams, so they compress side by
		// side and are laid out in strip order afterwards.
		datas := make([][]byte, nStrips)
		errs := make([]error, nStrips)
		parallelRows(e.par, nStrips, int64(p.h)*int64(bytesPerRow)*8, func(lo, hi int) {
			var sc tiffStripCoder
			for s := lo; s < hi; s++ {
				y0 := s * rps
				datas[s], errs[s] = sc.code(e, p, y0, min(rps, p.h-y0), pred)
			}
		})
		for s, data := range datas {
			if errs[s] != nil {
				return 0, 0, errs[s]
			}
			offs[s], cnts[s] = e.pos(), len(data)
			e.buf = append(e.buf, data...)
			if e.pos()&1 != 0 {
				e.buf = append(e.buf, 0)
			}
		}
	}

	tags := e.pageTags(p, rps, pred, offs, cnts, first, md)
	return e.writeIFD(tags)
}

// pageTags builds the sorted directory entries of a page whose strips are
// laid out at offs with byte counts cnts. For the first page it also writes
// the Exif and GPS directories (into e.buf) that the entries point at.
func (e *tiffWriter) pageTags(p *tiffOut, rps, pred int, offs, cnts []int, first bool, md *Metadata) []tiffTag {
	o := e.o
	var tags []tiffTag
	tags = append(tags,
		e.long(tagImageWidth, p.w), e.long(tagImageLength, p.h),
		e.short(tagBitsPerSample, repeatInt(p.bps, p.spp)...),
		e.short(tagCompression, int(o.Compression)),
		e.short(tagPhotometric, p.photo),
		e.offsets(tagStripOffsets, offs),
	)
	if p.orient > 1 && p.orient <= 8 {
		tags = append(tags, e.short(tagOrientation, p.orient))
	}
	tags = append(tags, e.short(tagSamplesPerPixel, p.spp), e.long(tagRowsPerStrip, rps), e.offsets(tagStripByteCounts, cnts))
	if p.xres > 0 && p.yres > 0 {
		tags = append(tags, e.rational(tagXResolution, p.xres), e.rational(tagYResolution, p.yres))
		if p.runit >= 1 && p.runit <= 3 {
			tags = append(tags, e.short(tagResolutionUnit, p.runit))
		}
	}
	tags = append(tags, e.short(tagPlanarConfig, 1))
	if pred != 1 {
		tags = append(tags, e.short(tagPredictor, pred))
	}
	if p.cmap != nil {
		tags = append(tags, e.short(tagColorMap, intsOf(p.cmap)...))
	}
	if p.extra != 0 {
		tags = append(tags, e.short(tagExtraSamples, p.extra))
	}
	tags = append(tags, e.short(tagSampleFormat, repeatInt(p.sampleFmt, p.spp)...))
	if first && !o.StripMetadata {
		if len(md.XMP) > 0 {
			tags = append(tags, tiffTag{tagXMP, tiffByte, len(md.XMP), md.XMP})
		}
		if len(md.ICC) > 0 {
			tags = append(tags, tiffTag{tagICCProfile, tiffUndefined, len(md.ICC), md.ICC})
		}
		tags = append(tags, e.exifTags(md.Exif)...)
	}
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].tag < tags[j].tag })
	return tags
}

// tiffStripCoder holds the scratch buffers one goroutine reuses to compress
// strips.
type tiffStripCoder struct {
	raw, tmp []byte
	zw       *flate.Writer
	bb       bytes.Buffer
}

// code returns the file bytes of the strip made of rows y0..y0+rows of p:
// the rows with the predictor applied, then compressed as e.o chooses. The
// result is a fresh slice.
func (sc *tiffStripCoder) code(e *tiffWriter, p *tiffOut, y0, rows, pred int) ([]byte, error) {
	bytesPerRow := (p.w*p.spp*p.bps + 7) / 8
	sc.raw = sc.raw[:0]
	for y := y0; y < y0+rows; y++ {
		sc.raw = e.appendRow(sc.raw, p, y, pred)
	}
	switch e.o.Compression {
	case TIFFCompressionPackBits:
		sc.tmp = sc.tmp[:0]
		for y := 0; y < rows; y++ {
			sc.tmp = tiffPackBitsRow(sc.tmp, sc.raw[y*bytesPerRow:(y+1)*bytesPerRow])
		}
		return append([]byte(nil), sc.tmp...), nil
	case TIFFCompressionLZW:
		var err error
		sc.tmp, err = lzw.Append(sc.tmp[:0], sc.raw, lzw.Config{LitWidth: 8, Order: lzw.MSB, EarlyChange: true})
		return append([]byte(nil), sc.tmp...), err
	case TIFFCompressionDeflate:
		sc.bb.Reset()
		if sc.zw == nil {
			sc.zw = flate.NewZlibWriter(&sc.bb, e.o.DeflateLevel)
		} else {
			sc.zw.Reset(&sc.bb, e.o.DeflateLevel, true)
		}
		if _, err := sc.zw.Write(sc.raw); err != nil {
			return nil, err
		}
		if err := sc.zw.Close(); err != nil {
			return nil, err
		}
		return append([]byte(nil), sc.bb.Bytes()...), nil
	}
	return append([]byte(nil), sc.raw...), nil
}

func repeatInt(v, n int) []int {
	s := make([]int, n)
	for i := range s {
		s[i] = v
	}
	return s
}

func intsOf(v []uint16) []int {
	s := make([]int, len(v))
	for i, x := range v {
		s[i] = int(x)
	}
	return s
}

// writeIFD appends a directory (TIFF 6.0 section 2) with its out-of-line
// values and returns its offset and the position of its next pointer.
func (e *tiffWriter) writeIFD(tags []tiffTag) (off, nextAt int, err error) {
	big := e.o.BigTIFF
	inline, entSize := 4, 12
	if big {
		inline, entSize = 8, 20
	}
	if e.pos()&1 != 0 {
		e.buf = append(e.buf, 0)
	}
	off = len(e.buf)
	fileOff := e.pos()
	head := 2
	if big {
		head = 8
	}
	n := len(tags)
	e.buf = append(e.buf, make([]byte, head+entSize*n+inline)...)
	if big {
		e.bo.PutUint64(e.buf[off:], uint64(n))
	} else {
		e.bo.PutUint16(e.buf[off:], uint16(n))
	}
	nextAt = off + head + entSize*n
	for i, t := range tags {
		eo := off + head + entSize*i
		e.bo.PutUint16(e.buf[eo:], t.tag)
		e.bo.PutUint16(e.buf[eo+2:], t.typ)
		if big {
			e.bo.PutUint64(e.buf[eo+4:], uint64(t.count))
		} else {
			e.bo.PutUint32(e.buf[eo+4:], uint32(t.count))
		}
		vf := eo + 4 + inline
		if len(t.val) <= inline {
			copy(e.buf[vf:vf+inline], t.val)
			continue
		}
		if e.pos()&1 != 0 {
			e.buf = append(e.buf, 0)
		}
		if big {
			e.bo.PutUint64(e.buf[vf:], uint64(e.pos()))
		} else {
			if e.pos() > math.MaxUint32 {
				return 0, 0, &LimitError{Format: tiffName, Limit: "classic TIFF file size (use BigTIFF)", Value: int64(e.pos()), Max: math.MaxUint32}
			}
			e.bo.PutUint32(e.buf[vf:], uint32(e.pos()))
		}
		e.buf = append(e.buf, t.val...)
	}
	return fileOff, nextAt, nil
}

// appendRow appends the file bytes of row y, with the predictor applied.
func (e *tiffWriter) appendRow(dst []byte, p *tiffOut, y, pred int) []byte {
	n := p.w * p.spp
	start := len(dst)
	switch p.bps {
	case 8:
		dst = append(dst, p.pix8[y*p.stride:y*p.stride+n]...)
		if pred == 2 {
			row := dst[start:]
			for i := len(row) - 1; i >= p.spp; i-- {
				row[i] -= row[i-p.spp]
			}
		}
	case 16:
		src := p.pix16[y*p.stride : y*p.stride+n]
		if pred == 2 {
			for i := range src {
				v := src[i]
				if i >= p.spp {
					v -= src[i-p.spp]
				}
				dst = e.bo.AppendUint16(dst, v)
			}
		} else {
			for _, v := range src {
				dst = e.bo.AppendUint16(dst, v)
			}
		}
	default: // float32
		src := p.pixF[y*p.stride : y*p.stride+n]
		if pred == 3 {
			// Technical Note 3: the bytes of the row's floats are regrouped
			// into planes from the most significant down, then differenced
			// with a stride of one pixel.
			dst = append(dst, make([]byte, 4*n)...)
			row := dst[start:]
			for k, f := range src {
				b := math.Float32bits(f)
				row[k], row[n+k], row[2*n+k], row[3*n+k] = byte(b>>24), byte(b>>16), byte(b>>8), byte(b)
			}
			for i := len(row) - 1; i >= p.spp; i-- {
				row[i] -= row[i-p.spp]
			}
		} else {
			for _, f := range src {
				dst = e.bo.AppendUint32(dst, math.Float32bits(f))
			}
		}
	}
	return dst
}

// tiffPackBitsRow appends the PackBits coding of one row (TIFF 6.0 section
// 9): runs of three or more equal bytes as repeat codes, the rest as literal
// runs, none longer than 128 bytes.
func tiffPackBitsRow(dst, src []byte) []byte {
	i := 0
	for i < len(src) {
		run := 1
		for i+run < len(src) && src[i+run] == src[i] && run < 128 {
			run++
		}
		if run >= 3 {
			dst = append(dst, byte(int8(1-run)), src[i])
			i += run
			continue
		}
		j := i
		for j < len(src) && j-i < 128 {
			if j+2 < len(src) && src[j] == src[j+1] && src[j] == src[j+2] {
				break
			}
			j++
		}
		dst = append(dst, byte(j-i-1))
		dst = append(dst, src[i:j]...)
		i = j
	}
	return dst
}

// exifTags writes the Exif and GPS directories of an Exif block as separate
// directories and returns the main-directory tags that describe the image and
// point at them. The orientation is written by the caller from the block.
func (e *tiffWriter) exifTags(exif []byte) []tiffTag {
	if len(exif) < 8 {
		return nil
	}
	f, first, err := parseTIFFHeader(exif, DefaultLimits().Resolved(), 1)
	if err != nil || f.big {
		return nil
	}
	main, _, err := f.readIFD(first)
	if err != nil {
		return nil
	}
	be := e.o.BigEndian
	copyEntry := func(t *tiffEntry) (tiffTag, bool) {
		v := f.valueOrder(t, be)
		if v == nil {
			return tiffTag{}, false
		}
		return tiffTag{t.tag, t.typ, int(t.count), v}, true
	}
	var out []tiffTag
	for _, tag := range tiffExifMainTags {
		if tag == tagOrientation {
			continue
		}
		if t := main.find(tag); t != nil {
			if tt, ok := copyEntry(t); ok {
				out = append(out, tt)
			}
		}
	}
	for _, ptr := range []uint16{tagExifIFD, tagGPSIFD} {
		pe := main.find(ptr)
		if pe == nil {
			continue
		}
		sub := f.readSubIFD(pe)
		if sub == nil {
			continue
		}
		var tags []tiffTag
		for i := range sub.entries {
			t := &sub.entries[i]
			if t.tag == 40965 || t.tag == tagExifIFD || t.tag == tagGPSIFD {
				continue
			}
			if tt, ok := copyEntry(t); ok {
				tags = append(tags, tt)
			}
		}
		if len(tags) == 0 {
			continue
		}
		sort.SliceStable(tags, func(i, j int) bool { return tags[i].tag < tags[j].tag })
		off, _, err := e.writeIFD(tags)
		if err != nil {
			return out
		}
		if e.o.BigTIFF {
			b := make([]byte, 8)
			e.bo.PutUint64(b, uint64(off))
			out = append(out, tiffTag{ptr, tiffTIFD8, 1, b})
		} else {
			out = append(out, e.long(ptr, off))
		}
	}
	return out
}
