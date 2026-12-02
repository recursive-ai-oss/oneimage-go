package oneimage

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"iter"
)

// JPEGWriter writes one baseline JPEG a band of rows at a time, holding about
// 64 rows, so an image taller than memory allows can be written as it is
// produced (see [PNGWriter] for the same idea in PNG).
//
// Every band is coded on its own with the standard Huffman tables of T.81
// Annex K (the tables cannot be built from pixels not yet seen) and joined to
// the next at a restart marker, so the file is an ordinary baseline JPEG with
// a restart interval of one band. The pixels decoded from it equal those of
// [EncodeJPEG] with StandardTables and that restart interval. Progressive
// output and optimised tables need the whole image and are refused.
type JPEGWriter struct {
	w        io.Writer
	width    int
	height   int
	format   PixelFormat
	opts     JPEGOptions
	meta     Metadata
	bandRows int
	mcuRows  int // MCU rows per band
	pending  *Pixmap
	filled   int
	rows     int
	bands    int
	err      error
	closed   bool
}

// NewJPEGWriter starts a JPEG of width x height pixels of the given pixel
// format. Only its colour model counts (Gray, RGB or CMYK): pixels written
// later are converted to 8-bit samples of that model and alpha is dropped. opts may be nil; Quality and
// Subsampling apply, StripMetadata leaves out meta, and Progressive, a
// RestartInterval or StandardTables set to false are refused. meta supplies
// the ICC profile and Exif (written as given, see [ExifForOutput]) and XMP.
func NewJPEGWriter(w io.Writer, width, height int, format PixelFormat, opts *JPEGOptions, meta Metadata) (*JPEGWriter, error) {
	var o JPEGOptions
	if opts != nil {
		o = *opts
	}
	if o.Progressive || o.RestartInterval != 0 {
		return nil, fmt.Errorf("%w: JPEGWriter writes baseline files and sets the restart interval itself", ErrOperation)
	}
	o.StandardTables = true
	if width < 1 || height < 1 || width > 65535 || height > 65535 {
		return nil, fmt.Errorf("%w: JPEG size %dx%d (1..65535 per side)", ErrOperation, width, height)
	}
	if !format.Valid() {
		return nil, fmt.Errorf("%w: invalid pixel format for a JPEG", ErrOperation)
	}
	model := format.Model
	var f PixelFormat
	mcuH := 8
	switch model {
	case Gray:
		f = Gray8
	case RGB:
		f = RGB8
		if o.Subsampling == JPEGSubsample420 || o.Subsampling == JPEGSubsample440 {
			mcuH = 16
		}
	case CMYK:
		f = CMYK8
	default:
		return nil, &UnsupportedError{Format: jpegName, Feature: "streaming " + model.String() + " pixels"}
	}
	if o.Quality < 0 || o.Quality > 100 || o.Subsampling > JPEGSubsample444 {
		return nil, fmt.Errorf("%w: bad JPEG option", ErrOperation)
	}
	rows := 64 / mcuH * mcuH
	return &JPEGWriter{w: w, width: width, height: height, format: f, opts: o, meta: meta,
		bandRows: rows, mcuRows: rows / mcuH}, nil
}

// WriteRows appends the rows of img, which must be exactly the writer's width
// wide. It is an error to write more rows than the declared height.
func (j *JPEGWriter) WriteRows(img image.Image) error {
	if j.err != nil {
		return j.err
	}
	if j.closed {
		return fmt.Errorf("%w: JPEGWriter is closed", ErrOperation)
	}
	pm := FromImage(img)
	if pm == nil {
		return errNoPixels()
	}
	if pm.Rect.Dx() != j.width {
		return fmt.Errorf("%w: band is %d pixels wide, the JPEG is %d", ErrOperation, pm.Rect.Dx(), j.width)
	}
	if j.rows+pm.Rect.Dy() > j.height {
		return fmt.Errorf("%w: more rows than the declared height %d", ErrOperation, j.height)
	}
	if pm.Format != j.format {
		c, err := pm.Convert(j.format)
		if err != nil {
			return err
		}
		pm = c
	}
	if j.pending == nil {
		j.pending = NewPixmap(image.Rect(0, 0, j.width, j.bandRows), j.format)
	}
	for y := 0; y < pm.Rect.Dy(); y++ {
		copy(j.pending.Pix8[j.filled*j.pending.Stride:(j.filled+1)*j.pending.Stride], pm.Pix8[y*pm.Stride:y*pm.Stride+j.pending.Stride])
		j.filled++
		j.rows++
		if j.filled == j.bandRows {
			if j.err = j.flush(); j.err != nil {
				return j.err
			}
		}
	}
	return nil
}

// flush codes the pending rows as one band.
func (j *JPEGWriter) flush() error {
	if j.filled == 0 {
		return nil
	}
	band := j.pending.SubImage(image.Rect(0, 0, j.width, j.filled)).(*Pixmap)
	img := &Image{Frames: []Frame{{Image: band}}, Metadata: j.meta}
	var buf bytes.Buffer
	if err := (jpegEncoder{}).Encode(&buf, img, &j.opts, nil); err != nil {
		return err
	}
	data := buf.Bytes()
	sos, sof := jpegWriterMarkers(data)
	if sos < 0 || data[len(data)-2] != 0xFF || data[len(data)-1] != 0xD9 {
		return fmt.Errorf("%w: unexpected encoder output", ErrOperation)
	}
	sosLen := 2 + (int(data[sos+2])<<8 | int(data[sos+3]))
	if j.bands == 0 {
		head := append([]byte(nil), data[:sos]...)
		// Patch the frame header's height to the whole image's and add the
		// restart interval of one band (T.81 B.2.2, B.2.4.4).
		if sof < 0 {
			return fmt.Errorf("%w: unexpected encoder output", ErrOperation)
		}
		head[sof+5], head[sof+6] = byte(j.height>>8), byte(j.height)
		ri := j.mcusAcross() * j.mcuRows
		head = append(head, 0xFF, 0xDD, 0, 4, byte(ri>>8), byte(ri))
		head = append(head, data[sos:sos+sosLen]...)
		if _, err := j.w.Write(head); err != nil {
			return err
		}
	} else if _, err := j.w.Write([]byte{0xFF, byte(0xD0 + (j.bands-1)%8)}); err != nil {
		return err
	}
	if _, err := j.w.Write(data[sos+sosLen : len(data)-2]); err != nil {
		return err
	}
	j.bands++
	j.filled = 0
	return nil
}

// jpegWriterMarkers walks the marker segments of an encoder's output and
// returns the offsets of the scan header and of the frame header (-1 when
// missing). Walking, not searching, because an ICC profile or Exif block may
// contain the bytes FF DA.
func jpegWriterMarkers(data []byte) (sos, sof int) {
	sos, sof = -1, -1
	for i := 2; i+4 <= len(data) && data[i] == 0xFF; {
		m := data[i+1]
		if m == 0xDA {
			return i, sof
		}
		if m == 0xC0 || m == 0xC1 {
			sof = i
		}
		i += 2 + (int(data[i+2])<<8 | int(data[i+3]))
	}
	return -1, sof
}

// mcusAcross returns the MCUs in one row of the image.
func (j *JPEGWriter) mcusAcross() int {
	mcuW := 8
	if j.format.Model == RGB && (j.opts.Subsampling == JPEGSubsample420 || j.opts.Subsampling == JPEGSubsample422) {
		mcuW = 16
	}
	return (j.width + mcuW - 1) / mcuW
}

// WriteBands writes every band of seq with [JPEGWriter.WriteRows]; it does not
// close the writer.
func (j *JPEGWriter) WriteBands(seq iter.Seq2[*Pixmap, error]) error {
	for b, err := range seq {
		if err != nil {
			return err
		}
		if err := j.WriteRows(b); err != nil {
			return err
		}
	}
	return nil
}

// Close writes the last band and the end-of-image marker. Fewer rows than the
// declared height is an error. It does not close the destination, and calling
// it again returns the first call's result.
func (j *JPEGWriter) Close() error {
	if j.closed {
		return j.err
	}
	j.closed = true
	if j.err != nil {
		return j.err
	}
	if j.rows != j.height {
		j.err = fmt.Errorf("%w: wrote %d of %d rows", ErrOperation, j.rows, j.height)
		return j.err
	}
	if j.err = j.flush(); j.err != nil {
		return j.err
	}
	_, j.err = j.w.Write([]byte{0xFF, 0xD9})
	return j.err
}
