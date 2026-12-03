package oneimage

import (
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"iter"

	"recursiveai.org/go/oneimage/internal/flate"
)

// PNGWriter writes one PNG image a band of rows at a time, holding only the
// row being compressed, so an image taller than memory allows can be written
// as it is produced (for example from [Source.Bands] through a per-band
// operation).
//
// It writes a still, non-interlaced image in the pixel format given to
// [NewPNGWriter]: gray or RGB, 8 or 16 bits, with or without straight alpha.
// Palette output and the choice of the smallest colour type need every pixel
// first, so [PNGColorIndexed] is refused and [PNGColorAuto] means truecolor
// (the colour type the format names). Apart from that the bytes are those
// [EncodePNG] writes with [PNGColorTruecolor] for the same pixels and options.
type PNGWriter struct {
	e      *pngEnc
	cw     *pngChunkWriter
	zw     *flate.Writer
	sink   *dataSink
	cur    []byte
	prev   []byte
	cand   [5][]byte
	bpp    int
	rows   int // rows written
	closed bool
	// closeErr is what the first Close returned.
	closeErr error
}

// NewPNGWriter starts a PNG of width x height pixels in the given pixel
// format and writes everything that precedes the pixel data. opts may be nil.
// meta supplies the ICC profile, Exif, XMP and text entries (unless
// opts.StripMetadata); it is written as given, so pass a block corrected with
// [ExifForOutput] when the size or orientation changed.
func NewPNGWriter(w io.Writer, width, height int, format PixelFormat, opts *PNGOptions, meta Metadata) (*PNGWriter, error) {
	var o PNGOptions
	if opts != nil {
		o = *opts
	}
	if o.Compression < PNGNoCompression || o.Compression > PNGBestCompression {
		return nil, fmt.Errorf("%w: PNG compression level %d is outside -1..9", ErrOperation, o.Compression)
	}
	if o.Color == PNGColorIndexed || o.Color > PNGColorIndexed || o.Filter > PNGFilterPaeth {
		return nil, fmt.Errorf("%w: PNGWriter does not write palettes or unknown option values", ErrOperation)
	}
	if width < 1 || height < 1 || width > 0x7fffffff || height > 0x7fffffff {
		return nil, fmt.Errorf("%w: PNG size %dx%d", ErrOperation, width, height)
	}
	if !format.Valid() || (format.Model != Gray && format.Model != RGB) || format.Sample == Float32 || format.Sample == Float16 {
		return nil, &UnsupportedError{Format: pngName, Feature: "streaming " + format.String() + " pixels (use gray or RGB, 8 or 16 bits)"}
	}
	if format.Alpha == AlphaPremultiplied {
		format.Alpha = AlphaStraight
	}
	e := &pngEnc{opts: o, img: &Image{Metadata: meta}, w: width, h: height, format: format}
	e.depth = uint8(format.Sample.Bits())
	switch {
	case format.Model == Gray && !format.HasAlpha():
		e.colorType = 0
	case format.Model == Gray:
		e.colorType = 4
	case !format.HasAlpha():
		e.colorType = 2
	default:
		e.colorType = 6
	}
	e.pxBytes = format.Channels() * format.Sample.Bits() / 8

	p := &PNGWriter{e: e, cw: &pngChunkWriter{w: w}}
	if _, err := w.Write(pngSignature); err != nil {
		return nil, err
	}
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(height))
	ihdr[8], ihdr[9] = e.depth, e.colorType
	p.cw.chunk("IHDR", ihdr[:])
	e.writeMetadataBefore(p.cw)
	e.writeMetadataText(p.cw)

	level := o.Compression
	switch level {
	case PNGNoCompression:
		level = flate.NoCompression
	case PNGDefaultCompression:
		level = flate.DefaultCompression
	}
	p.sink = &dataSink{c: p.cw, typ: "IDAT"}
	p.zw = flate.NewZlibWriter(p.sink, level)
	rowBytes := width * e.pxBytes
	p.cur, p.prev = make([]byte, rowBytes), make([]byte, rowBytes)
	for i := range p.cand {
		p.cand[i] = make([]byte, rowBytes+1)
	}
	p.bpp = max(1, e.pxBytes)
	return p, p.cw.err
}

// WriteRows appends the rows of img, which must be exactly the writer's
// width wide; pixels are converted to the writer's pixel format. It is an
// error to write more rows than the height given to [NewPNGWriter].
func (p *PNGWriter) WriteRows(img image.Image) error {
	if p.closed {
		return fmt.Errorf("%w: PNGWriter is closed", ErrOperation)
	}
	pm := FromImage(img)
	if pm == nil {
		return errNoPixels()
	}
	e := p.e
	if pm.Rect.Dx() != e.w {
		return fmt.Errorf("%w: band is %d pixels wide, the PNG is %d", ErrOperation, pm.Rect.Dx(), e.w)
	}
	if p.rows+pm.Rect.Dy() > e.h {
		return fmt.Errorf("%w: more rows than the declared height %d", ErrOperation, e.h)
	}
	if pm.Format != e.format {
		c, err := pm.Convert(e.format)
		if err != nil {
			return err
		}
		pm = c
	}
	rowSamples := e.w * e.format.Channels()
	for y := 0; y < pm.Rect.Dy(); y++ {
		if pm.Pix8 != nil {
			copy(p.cur, pm.Pix8[y*pm.Stride:y*pm.Stride+rowSamples])
		} else {
			for i, v := range pm.Pix16[y*pm.Stride : y*pm.Stride+rowSamples] {
				p.cur[2*i], p.cur[2*i+1] = byte(v>>8), byte(v)
			}
		}
		out := e.filterRow(p.cur, p.prev, p.bpp, &p.cand)
		if _, err := p.zw.Write(out); err != nil {
			return err
		}
		if p.cw.err != nil {
			return p.cw.err
		}
		p.cur, p.prev = p.prev, p.cur
	}
	p.rows += pm.Rect.Dy()
	return nil
}

// WriteBands writes every band of seq with [PNGWriter.WriteRows]; it does not
// close the writer, so `w.WriteBands(src.Bands(0, image.Rectangle{}, 0))`
// followed by [PNGWriter.Close] copies a frame. It stops at the first error, which is returned (a band error from
// the sequence included).
func (p *PNGWriter) WriteBands(seq iter.Seq2[*Pixmap, error]) error {
	for b, err := range seq {
		if err != nil {
			return err
		}
		if err := p.WriteRows(b); err != nil {
			return err
		}
	}
	return nil
}

// Close finishes the image. Fewer rows than the declared height is an error
// and leaves the output unfinished. It does not close the destination, and
// calling it again returns the first call's result.
func (p *PNGWriter) Close() error {
	if p.closed {
		return p.closeErr
	}
	p.closed = true
	if p.rows != p.e.h {
		p.closeErr = fmt.Errorf("%w: wrote %d of %d rows", ErrOperation, p.rows, p.e.h)
		return p.closeErr
	}
	if err := p.zw.Close(); err != nil && p.cw.err == nil {
		p.cw.err = err
	}
	p.sink.flush()
	p.cw.chunk("IEND")
	p.closeErr = p.cw.err
	return p.closeErr
}
