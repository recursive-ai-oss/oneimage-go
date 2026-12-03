package oneimage

import (
	"encoding/binary"
	"fmt"
	"image"
	"io"
)

// BMPOptions configures the BMP encoder. The zero value is the default.
type BMPOptions struct {
	// BitsPerPixel is 0, 24 (alpha is dropped) or 32. Zero follows the pixel
	// format, in [EncodeBMP] and [NewBMPWriter] alike: 32 for a format with
	// an alpha channel, whether or not any pixel is transparent, and 24 for
	// one without.
	BitsPerPixel int
	// StripMetadata leaves out the ICC profile that would otherwise be
	// embedded.
	StripMetadata bool
	// TopDown stores the rows from the top and writes the height as a negative
	// number. The default is the usual bottom-up order. Every common reader
	// handles both. [BMPWriter] honours it too: a top-down file can be
	// streamed to any io.Writer, a bottom-up one needs an io.WriteSeeker.
	TopDown bool
}

// bmpEncoder writes uncompressed BMP, bottom-up unless [BMPOptions.TopDown].
//
// Only the first frame is written. A pixel format without alpha is 24 bits per
// pixel with a 40-byte header. One with an alpha channel is 32 bits per pixel
// with a version 4 header and BI_BITFIELDS masks (straight, not premultiplied,
// alpha), even if every pixel is opaque; BitsPerPixel 24 drops the alpha. When the image carries an ICC profile the header is version 5 and the
// profile follows the pixels. Pixel data, not the file size field, is trusted
// by readers, but both are written correctly. Output depends only on the image
// and options.
type bmpEncoder struct{}

// EncodeBMP writes img as BMP. opts may be nil for the defaults. It is Encode
// with the "bmp" format.
func EncodeBMP(w io.Writer, img image.Image, opts *BMPOptions) error {
	if img == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	return Encode(w, img, bmpName, opts)
}

// bmpDepth is the bit depth a BMP is written at: the one asked for, or for 0
// the one the pixel format calls for, 32 with alpha and 24 without, whatever
// the pixels hold. It is the rule of both [EncodeBMP] and [NewBMPWriter].
func bmpDepth(asked int, format PixelFormat) int {
	switch {
	case asked != 0:
		return asked
	case format.HasAlpha():
		return 32
	}
	return 24
}

// bmpHeader builds the file header and DIB header of a BMP of width x height
// pixels at bpp (24 or 32) bits, with an ICC profile of len(icc) bytes after the
// pixels. topDown stores the rows from the top and writes the height negative
// (BITMAPINFOHEADER, [MS-WMF] 2.2.2.3 / the Windows bitmap structures).
// It returns the header, the row stride in bytes and the whole file size.
func bmpHeader(width, height, bpp int, icc []byte, topDown bool) (b []byte, stride, total int64, err error) {
	hs := 40
	switch {
	case len(icc) > 0:
		hs = 124
	case bpp == 32:
		hs = 108
	}
	hdrHeight := height
	if topDown {
		hdrHeight = -height
	}
	stride = (int64(width)*int64(bpp) + 31) / 32 * 4
	dataSize := stride * int64(height)
	off := int64(14 + hs)
	total = off + dataSize + int64(len(icc))
	if total > 1<<32-1 {
		return nil, 0, 0, &LimitError{Format: bmpName, Limit: "file size", Value: total, Max: 1<<32 - 1}
	}
	b = make([]byte, 0, off)
	b = append(b, 'B', 'M')
	b = binary.LittleEndian.AppendUint32(b, uint32(total))
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint32(b, uint32(off))
	b = binary.LittleEndian.AppendUint32(b, uint32(hs))
	b = binary.LittleEndian.AppendUint32(b, uint32(width))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(hdrHeight)))
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, uint16(bpp))
	comp := uint32(bmpRGB)
	if bpp == 32 && hs > 40 {
		comp = bmpBitfields
	}
	b = binary.LittleEndian.AppendUint32(b, comp)
	b = binary.LittleEndian.AppendUint32(b, uint32(dataSize))
	b = binary.LittleEndian.AppendUint32(b, 0) // pixels per metre
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint32(b, 0) // colours used
	b = binary.LittleEndian.AppendUint32(b, 0)
	if hs > 40 {
		masks := [4]uint32{0xFF0000, 0xFF00, 0xFF, 0xFF000000}
		if bpp == 24 {
			masks = [4]uint32{}
		}
		for _, m := range masks {
			b = binary.LittleEndian.AppendUint32(b, m)
		}
		b = binary.LittleEndian.AppendUint32(b, 0x73524742) // LCS_sRGB, 'sRGB'
		for len(b) < 14+hs {
			b = append(b, 0)
		}
		if hs == 124 {
			// Version 5: intent LCS_GM_IMAGES, profile embedded after the pixels.
			binary.LittleEndian.PutUint32(b[14+56:], 0x4D424544) // LCS_PROFILE_EMBEDDED, 'MBED'
			binary.LittleEndian.PutUint32(b[14+108:], 4)
			binary.LittleEndian.PutUint32(b[14+112:], uint32(int64(hs)+dataSize))
			binary.LittleEndian.PutUint32(b[14+116:], uint32(len(icc)))
		}
	}
	return b, stride, total, nil
}

func (bmpEncoder) Encode(w io.Writer, img *Image, opts any, _ *EncodeRequest) error {
	var o BMPOptions
	switch v := opts.(type) {
	case nil:
	case *BMPOptions:
		if v != nil {
			o = *v
		}
	case BMPOptions:
		o = v
	default:
		return errOptions(bmpName, opts)
	}
	if o.BitsPerPixel != 0 && o.BitsPerPixel != 24 && o.BitsPerPixel != 32 {
		return fmt.Errorf("%w: BMP BitsPerPixel %d is not 0, 24 or 32", ErrOperation, o.BitsPerPixel)
	}
	if len(img.Frames) == 0 || img.Frames[0].Image == nil {
		return fmt.Errorf("%w: image has no frames", ErrOperation)
	}
	src := FromImage(img.Frames[0].Image)
	if src == nil {
		return errNoPixels()
	}
	pix, width, height, err := straightRGBA(src)
	if err != nil {
		return err
	}
	if width < 1 || height < 1 || width > 1<<31-1 || height > 1<<31-1 {
		return fmt.Errorf("%w: BMP size %dx%d is out of range", ErrOperation, width, height)
	}
	bpp := bmpDepth(o.BitsPerPixel, src.Format)
	var icc []byte
	if !o.StripMetadata {
		icc = img.Metadata.ICC
	}
	b, stride, _, err := bmpHeader(width, height, bpp, icc, o.TopDown)
	if err != nil {
		return err
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	pad := int(stride) - width*bpp/8
	// Rows are independent of one another, so each band of rows is built on
	// several goroutines and written in order; the whole file is never held in
	// memory twice. Bottom-up files start with the last image row.
	bandRows := max(1, min(height, (1<<20)/int(stride)))
	band := make([]byte, bandRows*int(stride))
	for done := 0; done < height; done += bandRows {
		n := min(bandRows, height-done)
		parallelRows(img.par, n, int64(n)*int64(width), func(a, z int) {
			for k := a; k < z; k++ {
				y := done + k
				if !o.TopDown {
					y = height - 1 - done - k
				}
				bmpPackRow(band[k*int(stride):][:int(stride)], pix[4*width*y:4*width*(y+1)], width, bpp, pad)
			}
		})
		if _, err := w.Write(band[:n*int(stride)]); err != nil {
			return err
		}
	}
	if len(icc) > 0 {
		_, err = w.Write(icc)
	}
	return err
}

// bmpPackRow writes one row of NRGBA pixels as BGR (24 bits) or BGRA
// (32 bits) into out, which is a whole stride long, and zeroes the padding.
func bmpPackRow(out, row []byte, width, bpp, pad int) {
	if bpp == 24 {
		for x, o := 0, 0; x < width; x, o = x+1, o+3 {
			px := row[4*x : 4*x+4 : 4*x+4]
			d := out[o : o+3 : o+3]
			d[0], d[1], d[2] = px[2], px[1], px[0]
		}
	} else {
		for x := 0; x < width; x++ {
			px := row[4*x : 4*x+4 : 4*x+4]
			d := out[4*x : 4*x+4 : 4*x+4]
			d[0], d[1], d[2], d[3] = px[2], px[1], px[0], px[3]
		}
	}
	clear(out[len(out)-pad:])
}
