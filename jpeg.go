package oneimage

import (
	"fmt"
	"image"
	"io"
)

// JPEGInfo holds the facts a JPEG file states about itself. Decoding fills it
// in [Image.Details] and [Info.Details]. Colour profiles and the Adobe and
// JFIF markers are reported and never applied to pixels; the decoder only
// follows the transform flag of the Adobe marker to turn the stored
// components into colour.
type JPEGInfo struct {
	// SOF is the frame type marker code minus 0xC0: 0 baseline, 1 extended
	// sequential, 2 progressive, 9 and 10 their arithmetic-coded forms.
	SOF uint8
	// Precision is the bits per sample of the file: 8 or 12.
	Precision int
	// Progressive and Arithmetic report the coding process.
	Progressive, Arithmetic bool
	// Components lists the frame's components in file order.
	Components []JPEGComponent
	// Scans is the number of scans the file holds (read by Decode; Identify
	// stops at the first one and reports 0).
	Scans int
	// RestartInterval is the DRI value in effect, in MCUs; 0 for none.
	RestartInterval int
	// JFIF is the JFIF APP0 segment, nil when absent.
	JFIF *JPEGJFIF
	// AdobeTransform is the transform flag of the Adobe APP14 segment (0, 1
	// or 2), nil when the file has none.
	AdobeTransform *uint8
	// Orientation is the Exif orientation, 1 to 8; 1 when the file has none.
	// Decoding never applies it; see [Orient].
	Orientation int
}

// JPEGComponent is one component of a JPEG frame.
type JPEGComponent struct {
	// ID is the component identifier.
	ID uint8
	// H and V are the sampling factors, 1 to 4.
	H, V int
}

// JPEGJFIF holds the fields of the JFIF APP0 segment (JFIF 1.02).
type JPEGJFIF struct {
	// MajorVersion and MinorVersion are the JFIF version.
	MajorVersion, MinorVersion uint8
	// Units is 0 for an aspect ratio only, 1 for dots per inch, 2 for dots
	// per centimetre.
	Units uint8
	// XDensity and YDensity are the pixel densities.
	XDensity, YDensity uint16
}

// JPEGSubsampling is the chroma subsampling of a JPEG encoder. The zero value
// is 4:2:0, which is what libjpeg-based tools choose by default.
type JPEGSubsampling uint8

// Chroma subsampling schemes of [JPEGOptions].
const (
	// JPEGSubsample420 halves the chroma resolution both ways (the
	// default).
	JPEGSubsample420 JPEGSubsampling = iota
	// JPEGSubsample422 halves it horizontally.
	JPEGSubsample422
	// JPEGSubsample440 halves it vertically.
	JPEGSubsample440
	// JPEGSubsample444 keeps full chroma resolution.
	JPEGSubsample444
)

// String returns the name of the JPEGSubsampling, spelled as its text form and Parse function read it.
func (s JPEGSubsampling) String() string {
	switch s {
	case JPEGSubsample420:
		return "4:2:0"
	case JPEGSubsample422:
		return "4:2:2"
	case JPEGSubsample440:
		return "4:4:0"
	case JPEGSubsample444:
		return "4:4:4"
	}
	return fmt.Sprintf("JPEGSubsampling(%d)", uint8(s))
}

// JPEGOptions configures the JPEG encoder. The zero value gives a baseline
// file of quality 75, 4:2:0 subsampling and optimised Huffman tables.
type JPEGOptions struct {
	// Quality is 1 to 100 on the libjpeg scale (the standard quantisation
	// tables of T.81 Annex K scaled by 5000/q below 50 and 200-2q above);
	// 0 means 75. Other values are an error.
	Quality int
	// Subsampling is the chroma subsampling of colour images. Gray and CMYK
	// images ignore it.
	Subsampling JPEGSubsampling
	// Progressive writes a progressive file in ten scans (six for gray),
	// using the usual spectral selection and successive approximation
	// script. Progressive files always use optimised Huffman tables.
	Progressive bool
	// StandardTables writes the sample Huffman tables of T.81 Annex K
	// instead of tables built from the image. It is ignored when Progressive
	// is set, because those tables have no end-of-band codes.
	StandardTables bool
	// RestartInterval writes a restart marker every this many MCUs; 0 for
	// none. At most 65535.
	RestartInterval int
	// StripMetadata leaves out the ICC profile, Exif and XMP that would
	// otherwise be carried over from the image.
	StripMetadata bool
}

const jpegName = "jpeg"

func jpegFormatErr(msg string, args ...any) error { return formatErr(jpegName, msg, args...) }

func jpegUnsupported(feature string) error {
	return &UnsupportedError{Format: jpegName, Feature: feature}
}

func init() {
	RegisterFormat(Format{
		Name:       jpegName,
		MIMEType:   "image/jpeg",
		Extensions: []string{".jpg", ".jpeg", ".jpe", ".jfif"},
		Sniff: func(head []byte) bool {
			return len(head) >= 3 && head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF
		},
		Decoder:    jpegDecoder{},
		Encoder:    jpegEncoder{},
		NewOptions: func() any { return new(JPEGOptions) },
	})
}

// EncodeJPEG writes img as JPEG. opts may be nil for the defaults. It is
// [Encode] with the "jpeg" format.
func EncodeJPEG(w io.Writer, img image.Image, opts *JPEGOptions) error {
	if img == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	return Encode(w, img, jpegName, opts)
}

// jpegDecoder reads baseline, extended sequential (8 and 12 bit), progressive
// and arithmetic-coded JPEG: Huffman and QM coding, restart intervals, any
// sampling factors that divide evenly, one to four components.
//
// Three-component files are YCbCr unless the markers say otherwise (JFIF
// means YCbCr; an Adobe marker's transform flag 0 means RGB; the component
// identifiers "R", "G", "B" without markers mean RGB). Four-component files
// are CMYK, or YCCK when the Adobe transform flag is 2; with an Adobe marker
// the stored values are inverted ink and the decoder returns ink coverage,
// 0 meaning no ink, as a [CMYK8] pixmap. Gray gives [Gray8], colour [RGB8],
// and 12-bit files [Gray16] and [RGB16] with samples widened as v*16+v/256.
//
// Chroma is upsampled with the triangle ("fancy") filter of libjpeg for 2:1
// ratios and by replication otherwise, and the inverse DCT is the accurate
// integer transform, so results stay within one level of other decoders.
// Scaled decoding (CapScale) applies reduced-size inverse transforms and
// region decoding (CapRegion) skips the inverse transform of blocks outside
// the region; the result equals the same rectangle of the full decode.
//
// A file that ends inside a scan, has an invalid Huffman code or a table it
// refers to missing is an error; the decoder does not recover partial images.
// Lossless (SOF3), hierarchical and 16-bit JPEG are [ErrUnsupported].
type jpegDecoder struct{}

func (jpegDecoder) Capabilities() Capabilities { return CapRegion | CapScale }

func (jpegDecoder) Identify(data []byte, lim Limits) (Info, error) {
	d := newJPEGDec(data, lim.Resolved(), 1, nil)
	if err := d.parseHeader(); err != nil {
		return Info{}, err
	}
	info := Info{
		Format: jpegName, Width: d.width, Height: d.height, NumFrames: 1, BitDepth: 8,
		HasICC: d.icc.complete(), HasExif: d.exif != nil, HasXMP: d.xmp != nil,
		Metadata: Metadata{ICC: d.icc.assemble(), Exif: d.exif, XMP: d.xmp, IPTC: d.iptc},
	}
	if d.prec > 8 {
		info.BitDepth = 16
	}
	details := d.info()
	info.Details = &details
	return info, nil
}

func (jpegDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	d := newJPEGDec(data, req.Limits.Resolved(), req.Parallelism, req)
	pm, err := d.decode()
	if err != nil {
		return nil, err
	}
	details := d.info()
	img := &Image{
		Format:   jpegName,
		Frames:   []Frame{{Image: pm}},
		Details:  &details,
		Metadata: Metadata{ICC: d.icc.assemble(), Exif: d.exif, XMP: d.xmp, IPTC: d.iptc},
	}
	return img, nil
}

// jpegEncoder writes baseline and progressive Huffman-coded JPEG; see
// [JPEGOptions].
type jpegEncoder struct{}
