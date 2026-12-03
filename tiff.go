package oneimage

import (
	"fmt"
	"image"
	"io"
)

// TIFF compression codes (tag 259) as the decoder reports them in
// [TIFFPage.Compression] and the encoder takes them in [TIFFOptions].
type TIFFCompression uint16

// The compression schemes the library reads. The encoder writes the first
// four.
const (
	TIFFCompressionNone TIFFCompression = 1
	// TIFFCompressionCCITTRLE is CCITT modified Huffman run-length coding
	// (read only).
	TIFFCompressionCCITTRLE TIFFCompression = 2
	// TIFFCompressionGroup3 and TIFFCompressionGroup4 are CCITT T.4 and T.6
	// fax coding (read only).
	TIFFCompressionGroup3 TIFFCompression = 3
	TIFFCompressionGroup4 TIFFCompression = 4
	TIFFCompressionLZW    TIFFCompression = 5
	// TIFFCompressionOldJPEG is the withdrawn TIFF 6.0 JPEG scheme, read on a
	// best-effort basis.
	TIFFCompressionOldJPEG TIFFCompression = 6
	TIFFCompressionJPEG    TIFFCompression = 7
	// TIFFCompressionDeflate is zlib data under the Adobe code 8;
	// TIFFCompressionDeflateOld is the same data under the older code 32946.
	// The encoder writes code 8.
	TIFFCompressionDeflate    TIFFCompression = 8
	TIFFCompressionDeflateOld TIFFCompression = 32946
	TIFFCompressionPackBits   TIFFCompression = 32773
)

// String returns the name of the TIFFCompression, spelled as its text form and Parse function read it.
func (c TIFFCompression) String() string {
	switch c {
	case TIFFCompressionNone:
		return "none"
	case TIFFCompressionCCITTRLE:
		return "ccitt-rle"
	case TIFFCompressionGroup3:
		return "group3"
	case TIFFCompressionGroup4:
		return "group4"
	case TIFFCompressionLZW:
		return "lzw"
	case TIFFCompressionOldJPEG:
		return "jpeg-old"
	case TIFFCompressionJPEG:
		return "jpeg"
	case TIFFCompressionDeflate, TIFFCompressionDeflateOld:
		return "deflate"
	case TIFFCompressionPackBits:
		return "packbits"
	}
	return fmt.Sprintf("TIFFCompression(%d)", uint16(c))
}

// TIFFPage holds what one image file directory states about its image.
// Decoding fills one per frame in [TIFFInfo.Pages].
type TIFFPage struct {
	// Width and Height are the size in pixels.
	Width, Height int
	// Compression is the scheme tag 259 names.
	Compression TIFFCompression
	// Photometric is tag 262: 0 WhiteIsZero, 1 BlackIsZero, 2 RGB, 3
	// palette, 5 separated (CMYK), 6 YCbCr.
	Photometric int
	// BitsPerSample and SamplesPerPixel are tags 258 and 277; a file whose
	// samples differ in size is not read.
	BitsPerSample, SamplesPerPixel int
	// SampleFormat is tag 339: 1 unsigned integer, 3 floating point.
	SampleFormat int
	// Planar reports PlanarConfiguration 2: one plane per sample.
	Planar bool
	// Tiled reports tiles instead of strips; TileWidth and TileLength are
	// then set, otherwise RowsPerStrip is (clamped to Height).
	Tiled bool
	// TileWidth and TileLength are the tile size in pixels when Tiled.
	TileWidth, TileLength int
	// RowsPerStrip is the strip height in pixels when not Tiled.
	RowsPerStrip int
	// Predictor is tag 317: 1 none, 2 horizontal differencing, 3
	// floating-point differencing.
	Predictor int
	// Orientation is tag 274, 1 to 8; 1 when absent. Decoding never applies
	// it; see [Orient].
	Orientation int
	// ExtraSamples is the first value of tag 338 when the file has one: 0
	// unspecified, 1 associated alpha, 2 unassociated alpha; -1 when absent.
	ExtraSamples int
	// XResolution and YResolution are tags 282 and 283, ResolutionUnit tag
	// 296 (1 none, 2 inch, 3 centimetre; 2 when absent). Zero when the file
	// has none.
	XResolution, YResolution float64
	// ResolutionUnit is the unit of the resolutions: 1 none, 2 inch, 3
	// centimetre.
	ResolutionUnit int
}

// TIFFInfo holds the facts a TIFF file states about itself, in
// [Image.Details] and [Info.Details].
type TIFFInfo struct {
	// BigTIFF reports the 64-bit container (version 43).
	BigTIFF bool
	// BigEndian reports byte order "MM".
	BigEndian bool
	// Pages has one entry per image file directory, in file order. Decode
	// returns one frame per page.
	Pages []TIFFPage
	// Orientation is the first page's orientation.
	Orientation int
}

// TIFFOptions configures the TIFF encoder. The zero value writes classic
// TIFF, uncompressed, one strip of about 8 KiB or more per page.
type TIFFOptions struct {
	// Compression is [TIFFCompressionNone] (the zero value is also none),
	// [TIFFCompressionLZW], [TIFFCompressionDeflate] or
	// [TIFFCompressionPackBits]. Others are an [ErrUnsupported] error.
	Compression TIFFCompression
	// Predictor turns on differencing before LZW and Deflate: horizontal
	// (predictor 2) for 8- and 16-bit samples, floating-point (3) for
	// float32. It has no effect on other compressions and is not written
	// for them.
	Predictor bool
	// DeflateLevel is the zlib level 1 to 9 for Deflate; 0 means 6.
	DeflateLevel int
	// RowsPerStrip is the number of rows in each strip. 0 chooses strips of
	// roughly 64 KiB of raw data (at least one row). A value at or over the
	// image height gives one strip.
	RowsPerStrip int
	// BigTIFF writes the 64-bit container instead of classic TIFF.
	BigTIFF bool
	// BigEndian writes byte order "MM" instead of "II".
	BigEndian bool
	// StripMetadata leaves out the ICC profile and XMP packet that would
	// otherwise be carried over from the image.
	StripMetadata bool
}

const tiffName = "tiff"

func tiffFormatErr(msg string, args ...any) error { return formatErr(tiffName, msg, args...) }

func tiffUnsupported(feature string) error {
	return &UnsupportedError{Format: tiffName, Feature: feature}
}

func init() {
	RegisterFormat(Format{
		Name:       tiffName,
		MIMEType:   "image/tiff",
		Extensions: []string{".tif", ".tiff"},
		Sniff:      tiffSniff,
		Decoder:    tiffDecoder{},
		Encoder:    tiffEncoder{},
		NewOptions: func() any { return new(TIFFOptions) },
	})
}

// tiffSniff accepts the header of classic TIFF (version 42) and BigTIFF
// (version 43) in either byte order.
func tiffSniff(head []byte) bool {
	if len(head) < 4 {
		return false
	}
	switch {
	case head[0] == 'I' && head[1] == 'I':
		return (head[2] == 42 || head[2] == 43) && head[3] == 0
	case head[0] == 'M' && head[1] == 'M':
		return head[2] == 0 && (head[3] == 42 || head[3] == 43)
	}
	return false
}

// EncodeTIFF writes img as TIFF, one page per frame. opts may be nil for the
// defaults. It is [Encode] with the "tiff" format.
func EncodeTIFF(w io.Writer, img image.Image, opts *TIFFOptions) error {
	if img == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	return tiffEncoder{}.Encode(w, NewImage(img), opts, nil)
}
