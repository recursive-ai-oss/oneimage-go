package oneimage

import (
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"iter"
	"math"
)

// TIFFWriter writes a TIFF file a band of rows at a time, one page after
// another, holding only the strip being filled (and the compressed strips of
// one batch), so an image taller than memory allows can be written as it is
// produced (for example from [Source.Bands] through a per-band operation).
//
// Strips go to the destination as they complete; the directory of a page
// follows its strips (TIFF 6.0 section 2 lets directories sit anywhere), so the
// writer must go back and fill in the offset of each directory in the header
// or in the previous directory. That is why the destination is an
// [io.WriteSeeker] (an *os.File, for one): TIFF's first-directory offset sits
// at the start of the file and is not known until the first page's strips have
// been compressed. The destination must be positioned where the TIFF starts;
// offsets are relative to that point.
//
// The pixel formats are those [NewTIFFWriter] lists. For the same pixels,
// options and metadata the bytes are exactly those [EncodeTIFF] writes for a
// [Pixmap] of the page's pixel format (or, for several pages, for an [Image]
// of such frames): the two share the strip, predictor, compression and
// directory code. Palette images and per-page resolution are not written
// (EncodeTIFF writes them for *image.Paletted frames and for [TIFFInfo]
// details).
type TIFFWriter struct {
	ws     io.WriteSeeker
	e      *tiffWriter
	md     Metadata
	origin int64 // where the file starts in ws
	end    int   // file offset of the next byte (relative to origin)
	patch  int   // file offset of the pointer to the next directory
	pages  int
	closed bool

	// The current page.
	page    *tiffOut
	format  PixelFormat
	rps     int
	pred    int
	nStrips int
	offs    []int
	cnts    []int
	rows    int // rows received
	pending *Pixmap
	pendN   int       // rows in pending
	raws    []*Pixmap // full strips waiting to be compressed
	sc      tiffStripCoder
	coders  []*tiffStripCoder
	err     error
}

// NewTIFFWriter starts a TIFF file whose first page is width x height pixels
// of the given pixel format, and writes the file header. opts may be nil; it is
// read like [TIFFOptions] for [EncodeTIFF]. meta supplies the ICC profile, XMP
// packet and Exif block (written with the first page unless opts.StripMetadata)
// and the first page's orientation; it is written as given, so pass a block
// corrected with [ExifForOutput] when the size or orientation changed.
//
// Formats: gray, RGB or CMYK with 8 or 16 bits or float32 samples (float16
// is widened to float32), with or without alpha; straight alpha is written as an
// unassociated extra sample and premultiplied alpha as an associated one. Lab
// is an [ErrUnsupported] error. A strip holds RowsPerStrip rows (about 64 KiB
// by default), which is what the writer buffers; a RowsPerStrip as tall as the
// image makes the writer hold a whole page.
//
// A [LimitError] is returned as soon as a classic (non-BigTIFF) file would
// pass 4 GiB: set opts.BigTIFF for larger files.
func NewTIFFWriter(w io.WriteSeeker, width, height int, format PixelFormat, opts *TIFFOptions, meta Metadata) (*TIFFWriter, error) {
	var o TIFFOptions
	if opts != nil {
		o = *opts
	}
	if err := tiffCheckOptions(&o); err != nil {
		return nil, err
	}
	origin, err := w.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	t := &TIFFWriter{ws: w, md: meta, origin: origin, e: &tiffWriter{o: o}}
	if o.BigEndian {
		t.e.bo = binary.BigEndian
	} else {
		t.e.bo = binary.LittleEndian
	}
	var hdr []byte
	if o.BigTIFF {
		hdr = append(t.e.hdr(43), make([]byte, 8)...)
		t.patch = 8
	} else {
		hdr = append(t.e.hdr(42), make([]byte, 4)...)
		t.patch = 4
	}
	if _, err := w.Write(hdr); err != nil {
		return nil, err
	}
	t.end = len(hdr)
	if err := t.startPage(width, height, format); err != nil {
		return nil, err
	}
	return t, nil
}

// NextPage finishes the current page, which must have all its rows, and starts
// another of width x height pixels in the given pixel format. Pages may differ
// in size and format. The strip layout options apply to every page; metadata
// is written with the first page only.
func (t *TIFFWriter) NextPage(width, height int, format PixelFormat) error {
	if t.closed {
		return fmt.Errorf("%w: TIFFWriter is closed", ErrOperation)
	}
	if t.err != nil {
		return t.err
	}
	if err := t.finishPage(); err != nil {
		t.err = err
		return err
	}
	if err := t.startPage(width, height, format); err != nil {
		t.err = err
		return err
	}
	return nil
}

func (t *TIFFWriter) startPage(width, height int, format PixelFormat) error {
	if width < 1 || height < 1 || width > math.MaxInt32 || height > math.MaxInt32 {
		return fmt.Errorf("%w: TIFF size %dx%d", ErrOperation, width, height)
	}
	if !format.Valid() {
		return fmt.Errorf("%w: invalid pixel format", ErrOperation)
	}
	if format.Model == Lab {
		return tiffUnsupported("writing Lab pixels")
	}
	if format.Sample == Float16 {
		format.Sample = Float32
	}
	o := t.e.o
	p := &tiffOut{w: width, h: height, orient: 1}
	tiffFormatFields(p, format)
	if t.pages == 0 {
		p.orient = t.md.EffectiveOrientation()
	}
	bytesPerRow := (width*p.spp*p.bps + 7) / 8
	rps := o.RowsPerStrip
	if rps == 0 {
		rps = max(1, (64<<10)/max(bytesPerRow, 1))
	}
	rps = min(rps, height)
	pred := 1
	if o.Predictor && (o.Compression == TIFFCompressionLZW || o.Compression == TIFFCompressionDeflate) {
		switch p.bps {
		case 8, 16:
			pred = 2
		case 32:
			pred = 3
		}
	}
	t.page, t.format, t.rps, t.pred = p, format, rps, pred
	t.nStrips = (height + rps - 1) / rps
	// The strip tables are two ints per strip: small next to the pixels.
	t.offs, t.cnts = make([]int, 0, min(t.nStrips, 1<<16)), make([]int, 0, min(t.nStrips, 1<<16))
	t.rows, t.pendN = 0, 0
	t.pending = nil
	t.raws = t.raws[:0]
	return nil
}

// stripBatch is how many full strips are compressed together on several
// goroutines. It bounds the memory of the writer at a few hundred KiB with the
// default strip size.
func (t *TIFFWriter) stripBatch() int {
	if t.e.o.Compression == TIFFCompressionNone {
		return 1
	}
	return min(max(2, workersFor(t.e.par)), 8)
}

// WriteRows appends the rows of img, which must be exactly the page's width
// wide; pixels are converted to the page's pixel format. It is an error to write
// more rows than the page's height.
func (t *TIFFWriter) WriteRows(img image.Image) error {
	if t.closed {
		return fmt.Errorf("%w: TIFFWriter is closed", ErrOperation)
	}
	if t.err != nil {
		return t.err
	}
	pm := FromImage(img)
	if pm == nil {
		return errNoPixels()
	}
	p := t.page
	if pm.Rect.Dx() != p.w {
		return fmt.Errorf("%w: band is %d pixels wide, the TIFF page is %d", ErrOperation, pm.Rect.Dx(), p.w)
	}
	if t.rows+pm.Rect.Dy() > p.h {
		return fmt.Errorf("%w: more rows than the declared height %d", ErrOperation, p.h)
	}
	if pm.Format != t.format {
		c, err := pm.Convert(t.format)
		if err != nil {
			return err
		}
		pm = c
	}
	n := p.w * t.format.Channels()
	for y := 0; y < pm.Rect.Dy(); {
		if t.pending == nil {
			rows := min(t.rps, p.h-t.rows)
			t.pending = NewPixmap(image.Rect(0, 0, p.w, rows), t.format)
			t.pendN = 0
		}
		k := min(pm.Rect.Dy()-y, t.pending.Rect.Dy()-t.pendN)
		for r := 0; r < k; r++ {
			so, do := (y+r)*pm.Stride, (t.pendN+r)*t.pending.Stride
			switch {
			case pm.Pix8 != nil:
				copy(t.pending.Pix8[do:do+n], pm.Pix8[so:so+n])
			case pm.Pix16 != nil:
				copy(t.pending.Pix16[do:do+n], pm.Pix16[so:so+n])
			default:
				copy(t.pending.PixF[do:do+n], pm.PixF[so:so+n])
			}
		}
		y += k
		t.pendN += k
		t.rows += k
		if t.pendN == t.pending.Rect.Dy() {
			t.raws = append(t.raws, t.pending)
			t.pending = nil
			if len(t.raws) >= t.stripBatch() {
				if err := t.flushStrips(); err != nil {
					t.err = err
					return err
				}
			}
		}
	}
	return nil
}

// flushStrips compresses the queued strips (side by side when there are
// several) and writes them in order.
func (t *TIFFWriter) flushStrips() error {
	raws := t.raws
	if len(raws) == 0 {
		return nil
	}
	e := t.e
	datas := make([][]byte, len(raws))
	errs := make([]error, len(raws))
	code := func(sc *tiffStripCoder, i int) {
		r := raws[i]
		o := &tiffOut{w: t.page.w, h: r.Rect.Dy(), bps: t.page.bps, spp: t.page.spp, stride: r.Stride,
			pix8: r.Pix8, pix16: r.Pix16, pixF: r.PixF}
		datas[i], errs[i] = sc.code(e, o, 0, r.Rect.Dy(), t.pred)
	}
	for len(t.coders) < len(raws) {
		t.coders = append(t.coders, new(tiffStripCoder))
	}
	if len(raws) == 1 {
		code(&t.sc, 0)
	} else {
		parallelRows(e.par, len(raws), int64(len(raws))*int64(t.page.w)*int64(t.rps)*int64(t.page.spp)*8, func(lo, hi int) {
			// Ranges start at distinct strips, so each has its own coder; they
			// are kept between batches because a compressor's tables are large.
			sc := t.coders[lo]
			for i := lo; i < hi; i++ {
				code(sc, i)
			}
		})
	}
	t.raws = t.raws[:0]
	for i, d := range datas {
		if errs[i] != nil {
			return errs[i]
		}
		t.offs = append(t.offs, t.end)
		t.cnts = append(t.cnts, len(d))
		if _, err := t.ws.Write(d); err != nil {
			return err
		}
		t.end += len(d)
		if t.end&1 != 0 {
			if _, err := t.ws.Write([]byte{0}); err != nil {
				return err
			}
			t.end++
		}
		if !t.e.o.BigTIFF && t.end > math.MaxUint32 {
			return &LimitError{Format: tiffName, Limit: "classic TIFF file size (use BigTIFF)", Value: int64(t.end), Max: math.MaxUint32}
		}
	}
	return nil
}

// finishPage writes the directory of the current page after its strips and
// links it into the chain.
func (t *TIFFWriter) finishPage() error {
	if t.rows != t.page.h {
		return fmt.Errorf("%w: wrote %d of %d rows", ErrOperation, t.rows, t.page.h)
	}
	if err := t.flushStrips(); err != nil {
		return err
	}
	e := t.e
	e.buf, e.base, e.segs, e.ext = e.buf[:0], t.end, nil, 0
	tags := e.pageTags(t.page, t.rps, t.pred, t.offs, t.cnts, t.pages == 0, &t.md)
	off, nextAt, err := e.writeIFD(tags)
	if err != nil {
		return err
	}
	if !e.o.BigTIFF && e.pos() > math.MaxUint32 {
		return &LimitError{Format: tiffName, Limit: "classic TIFF file size (use BigTIFF)", Value: int64(e.pos()), Max: math.MaxUint32}
	}
	if _, err := t.ws.Write(e.buf); err != nil {
		return err
	}
	t.end = e.pos()
	// Point the header, or the previous directory, at this one.
	if err := t.putOffset(t.patch, off); err != nil {
		return err
	}
	t.patch = t.end - len(e.buf) + nextAt
	t.pages++
	e.buf = e.buf[:0]
	return nil
}

// putOffset overwrites the pointer at file offset at and returns to the end.
func (t *TIFFWriter) putOffset(at, off int) error {
	var b [8]byte
	n := 4
	if t.e.o.BigTIFF {
		n = 8
		t.e.bo.PutUint64(b[:], uint64(off))
	} else {
		t.e.bo.PutUint32(b[:], uint32(off))
	}
	if _, err := t.ws.Seek(t.origin+int64(at), io.SeekStart); err != nil {
		return err
	}
	if _, err := t.ws.Write(b[:n]); err != nil {
		return err
	}
	_, err := t.ws.Seek(t.origin+int64(t.end), io.SeekStart)
	return err
}

// WriteBands writes every band of seq into the current page with
// [TIFFWriter.WriteRows]; it does not close the writer, so
// `w.WriteBands(src.Bands(0, image.Rectangle{}, 0))` followed by
// [TIFFWriter.Close] copies a frame. For a file of several pages call
// WriteRows and NextPage between pages. It stops at the
// first error, which is returned (a band error from the sequence included).
func (t *TIFFWriter) WriteBands(seq iter.Seq2[*Pixmap, error]) error {
	for b, err := range seq {
		if err != nil {
			return err
		}
		if err := t.WriteRows(b); err != nil {
			return err
		}
	}
	return nil
}

// Close finishes the last page and the file. Fewer rows than a page's declared
// height is an error and leaves the output unfinished. It does not close the
// destination, and calling it again returns the first call's result.
func (t *TIFFWriter) Close() error {
	if t.closed {
		return t.err
	}
	t.closed = true
	if t.err != nil {
		return t.err
	}
	t.err = t.finishPage()
	return t.err
}
