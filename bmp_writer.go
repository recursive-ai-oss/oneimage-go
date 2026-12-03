package oneimage

import (
	"fmt"
	"image"
	"io"
	"iter"
	"math"
)

// BMPWriter writes one BMP image a band of rows at a time, holding only the
// band being converted, so an image taller than memory allows can be written as
// it is produced.
//
// A BMP is written in file order, and the writer takes its bands in that
// order. With [BMPOptions.TopDown] set the file is the top-down form (a
// negative height in the header) and the bands arrive from the top of the
// image down. Without it, the default, the file is the usual bottom-up form,
// which stores the bottom row first, so the bands arrive from the bottom of
// the image up; the rows inside each band stay in their own order and the
// writer reverses them. Either way the bytes are those [EncodeBMP] writes for
// the same pixels and options, and the writer needs no seeking, so any
// [io.Writer] will do. A source that delivers top-down bands, such as a
// decoder's row stream, is written with TopDown set. The file size and pixel
// data size fields are written correctly in the header, which is possible
// because the size is declared up front.
type BMPWriter struct {
	w      io.Writer
	width  int
	height int
	bpp    int
	down   bool // top-down file: bands arrive from the top
	stride int
	pad    int
	icc    []byte
	rows   int
	band   []byte
	closed bool
	// closeErr is what the first Close returned.
	closeErr error
}

// NewBMPWriter starts a BMP of width x height pixels of the given pixel format
// and writes the headers. Bands written later are converted to straight 8-bit
// RGBA first; the format says whether they carry alpha. opts may be nil.
// BitsPerPixel 0 means 32 when format has alpha and 24 when it does not, as in
// [EncodeBMP]; 32 bits are written as straight alpha with the version 4
// header. TopDown chooses the form of the file and with it the order of the
// bands (see [BMPWriter]). meta supplies the ICC profile (embedded after
// the pixels, with the version 5 header) unless opts.StripMetadata. Files of
// 4 GiB or more are a [LimitError]. Bands are converted to straight 8-bit
// RGBA first (premultiplied alpha is divided out).
func NewBMPWriter(w io.Writer, width, height int, format PixelFormat, opts *BMPOptions, meta Metadata) (*BMPWriter, error) {
	var o BMPOptions
	if opts != nil {
		o = *opts
	}
	if o.BitsPerPixel != 0 && o.BitsPerPixel != 24 && o.BitsPerPixel != 32 {
		return nil, fmt.Errorf("%w: BMP BitsPerPixel %d is not 0, 24 or 32", ErrOperation, o.BitsPerPixel)
	}
	if width < 1 || height < 1 || width > math.MaxInt32 || height > math.MaxInt32 {
		return nil, fmt.Errorf("%w: BMP size %dx%d is out of range", ErrOperation, width, height)
	}
	if !format.Valid() {
		return nil, fmt.Errorf("%w: invalid pixel format for a BMP", ErrOperation)
	}
	bpp := bmpDepth(o.BitsPerPixel, format)
	var icc []byte
	if !o.StripMetadata {
		icc = meta.ICC
	}
	hdr, stride, _, err := bmpHeader(width, height, bpp, icc, o.TopDown)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(hdr); err != nil {
		return nil, err
	}
	return &BMPWriter{w: w, width: width, height: height, bpp: bpp, down: o.TopDown, stride: int(stride),
		pad: int(stride) - width*bpp/8, icc: icc}, nil
}

// WriteRows appends the rows of img, which must be exactly the writer's width
// wide. It is an error to write more rows than the height given to
// [NewBMPWriter].
func (b *BMPWriter) WriteRows(img image.Image) error {
	if b.closed {
		return fmt.Errorf("%w: BMPWriter is closed", ErrOperation)
	}
	pix, w, h, err := straightRGBA(img)
	if err != nil {
		return err
	}
	if w != b.width {
		return fmt.Errorf("%w: band is %d pixels wide, the BMP is %d", ErrOperation, w, b.width)
	}
	if b.rows+h > b.height {
		return fmt.Errorf("%w: more rows than the declared height %d", ErrOperation, b.height)
	}
	// A band is written in pieces of about a megabyte, so one tall band does
	// not double its own size.
	piece := max(1, min(h, (1<<20)/b.stride))
	if len(b.band) < piece*b.stride {
		b.band = make([]byte, piece*b.stride)
	}
	for y0 := 0; y0 < h; y0 += piece {
		n := min(piece, h-y0)
		parallelRows(0, n, int64(n)*int64(w), func(lo, hi int) {
			for k := lo; k < hi; k++ {
				y := y0 + k
				if !b.down {
					y = h - 1 - y
				}
				bmpPackRow(b.band[k*b.stride:][:b.stride], pix[4*w*y:4*w*(y+1)], w, b.bpp, b.pad)
			}
		})
		if _, err := b.w.Write(b.band[:n*b.stride]); err != nil {
			return err
		}
	}
	b.rows += h
	return nil
}

// WriteBands writes every band of seq with [BMPWriter.WriteRows]. It does not
// close the writer: call [BMPWriter.Close] afterwards. It stops at the first
// error, which is returned (a band error from the sequence included).
func (b *BMPWriter) WriteBands(seq iter.Seq2[*Pixmap, error]) error {
	for band, err := range seq {
		if err != nil {
			return err
		}
		if err := b.WriteRows(band); err != nil {
			return err
		}
	}
	return nil
}

// Close finishes the image: fewer rows than the declared height is an error;
// otherwise the ICC profile, if any, is written after the pixels. It does not
// close the destination. Calling it again returns the first call's result.
func (b *BMPWriter) Close() error {
	if b.closed {
		return b.closeErr
	}
	b.closed = true
	switch {
	case b.rows != b.height:
		b.closeErr = fmt.Errorf("%w: wrote %d of %d rows", ErrOperation, b.rows, b.height)
	case len(b.icc) > 0:
		_, b.closeErr = b.w.Write(b.icc)
	}
	return b.closeErr
}
