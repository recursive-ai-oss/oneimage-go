package oneimage

import (
	"encoding/binary"
	"fmt"
	"image"
	"io"
)

// BMPOptions configures the BMP encoder. The zero value is the default.
type BMPOptions struct {
	// BitsPerPixel is 0 (24 for an opaque image, 32 when any pixel has
	// alpha), 24 (alpha is dropped) or 32.
	BitsPerPixel int
	// StripMetadata leaves out the ICC profile that would otherwise be
	// embedded.
	StripMetadata bool
}

// bmpEncoder writes uncompressed bottom-up BMP.
//
// Only the first frame is written. An opaque image is 24 bits per pixel with
// a 40-byte header. An image with any alpha below 255 is 32 bits per pixel
// with a version 4 header and BI_BITFIELDS masks (straight, not premultiplied,
// alpha). When the image carries an ICC profile the header is version 5 and the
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
	return bmpEncoder{}.Encode(w, NewImage(img), opts)
}

func (bmpEncoder) Encode(w io.Writer, img *Image, opts any) error {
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
	pix, width, height, err := straightRGBA(img.Frames[0].Image)
	if err != nil {
		return err
	}
	if width < 1 || height < 1 || width > 1<<31-1 || height > 1<<31-1 {
		return fmt.Errorf("%w: BMP size %dx%d is out of range", ErrOperation, width, height)
	}
	bpp := o.BitsPerPixel
	if bpp == 0 {
		bpp = 24
		for i := 3; i < len(pix); i += 4 {
			if pix[i] != 255 {
				bpp = 32
				break
			}
		}
	}
	var icc []byte
	if !o.StripMetadata {
		icc = img.Metadata.ICC
	}
	hs := 40
	switch {
	case len(icc) > 0:
		hs = 124
	case bpp == 32:
		hs = 108
	}
	stride := (int64(width)*int64(bpp) + 31) / 32 * 4
	dataSize := stride * int64(height)
	off := int64(14 + hs)
	total := off + dataSize + int64(len(icc))
	if total > 1<<32-1 {
		return &LimitError{Format: bmpName, Limit: "file size", Value: total, Max: 1<<32 - 1}
	}
	b := make([]byte, 0, total)
	b = append(b, 'B', 'M')
	b = binary.LittleEndian.AppendUint32(b, uint32(total))
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint32(b, uint32(off))
	b = binary.LittleEndian.AppendUint32(b, uint32(hs))
	b = binary.LittleEndian.AppendUint32(b, uint32(width))
	b = binary.LittleEndian.AppendUint32(b, uint32(height))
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
	pad := int(stride) - width*bpp/8
	for y := height - 1; y >= 0; y-- {
		row := pix[4*width*y : 4*width*(y+1)]
		if bpp == 24 {
			for x := 0; x < width; x++ {
				b = append(b, row[4*x+2], row[4*x+1], row[4*x])
			}
		} else {
			for x := 0; x < width; x++ {
				b = append(b, row[4*x+2], row[4*x+1], row[4*x], row[4*x+3])
			}
		}
		for i := 0; i < pad; i++ {
			b = append(b, 0)
		}
	}
	b = append(b, icc...)
	_, err = w.Write(b)
	return err
}
