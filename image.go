package oneimage

import (
	"context"
	"image"
	"image/color"
	"iter"
	"time"
)

// Frame is one image of a still or animated file: a complete raster of the
// canvas size, with the time to show it.
//
// Decoders return animated formats' frames already composited onto the canvas
// (after the format's disposal and blend rules), so every frame is a full
// picture and frames can be used independently.
type Frame struct {
	// Image holds the pixels: a *Pixmap, or an *image.Paletted when a decoder
	// was asked to keep indexed images ([DecodeRequest.KeepIndexed]).
	Image image.Image
	// Delay is how long to show the frame; zero for a still image.
	Delay time.Duration
}

// Pixmap returns the frame's pixels as a *[Pixmap]. A *Pixmap frame is
// returned as is (shared, not copied); an *image.Paletted or any other
// image.Image is converted as [FromImage] does, so the common case needs no
// type assertion. The result is never nil when the error is nil; a frame
// without an Image is an [ErrOperation].
func (f Frame) Pixmap() (*Pixmap, error) {
	pm := FromImage(f.Image)
	if pm == nil {
		return nil, errNoPixels()
	}
	return pm, nil
}

// Image is a decoded (or to-be-encoded) picture: one or more frames, metadata,
// and the facts of the source format.
//
// *Image implements [image.Image] by delegating to its first frame (its size
// is the first frame's even when later frames differ), so a still
// image can be passed straight to code that takes an image.Image.
//
// The fields are plain values: a caller may build an Image from them and edit
// them. Operations ([Apply]) never change their input, but they share the
// frames they leave alone with their result, so writing into a frame's pixels
// changes every Image that shares it; copy first (see [Pixmap.Clone]) when
// that matters.
type Image struct {
	// Format is the name of the format the image came from ("png", ...), or
	// empty for an image built in memory.
	Format string
	// Frames holds at least one frame in display order. Frames may differ in
	// size: the pages of a PDF or a multi-page TIFF are frames of their own
	// sizes, while the frames of an animation share the canvas. [Image.Bounds],
	// [Image.At] and [Image.ColorModel] describe the first frame only.
	Frames []Frame
	// LoopCount is the number of times an animation plays; 0 means forever.
	// A still image has 0.
	LoopCount int
	// Metadata carries the embedded profile and metadata blobs.
	Metadata Metadata
	// Details holds the source format's own facts: a *[PNGInfo] for PNG. It
	// is nil for images built in memory. Encoders use it to carry such facts
	// (for PNG, the colour chunks) over to the output.
	Details any

	// ctx is set only while ApplyContext runs an operation, so frame loops
	// can stop between frames.
	ctx context.Context

	// par is the goroutine cap of the encode this copy was prepared for (see
	// [WithParallelism]); 0 means the process-wide setting.
	par int
}

// NewImage returns a single-frame Image around img. If img is already an
// *Image it is returned as is, and a nil img gives nil, as [FromImage] does.
func NewImage(img image.Image) *Image {
	if img == nil {
		return nil
	}
	if m, ok := img.(*Image); ok {
		return m
	}
	return &Image{Frames: []Frame{{Image: img}}}
}

// Bounds implements image.Image: the bounds of the first frame.
func (m *Image) Bounds() image.Rectangle {
	if len(m.Frames) == 0 || m.Frames[0].Image == nil {
		return image.Rectangle{}
	}
	return m.Frames[0].Image.Bounds()
}

// ColorModel implements image.Image.
func (m *Image) ColorModel() color.Model {
	if len(m.Frames) == 0 || m.Frames[0].Image == nil {
		return color.RGBAModel
	}
	return m.Frames[0].Image.ColorModel()
}

// At implements image.Image.
func (m *Image) At(x, y int) color.Color {
	if len(m.Frames) == 0 || m.Frames[0].Image == nil {
		return color.RGBA{}
	}
	return m.Frames[0].Image.At(x, y)
}

// Width returns the canvas width.
func (m *Image) Width() int { return m.Bounds().Dx() }

// Height returns the canvas height.
func (m *Image) Height() int { return m.Bounds().Dy() }

// All iterates over the frames in display order with their indexes.
func (m *Image) All() iter.Seq2[int, Frame] {
	return func(yield func(int, Frame) bool) {
		for i, f := range m.Frames {
			if !yield(i, f) {
				return
			}
		}
	}
}

// Animated reports whether the image has more than one frame.
func (m *Image) Animated() bool { return len(m.Frames) > 1 }

// Metadata is what an image file carries besides pixels. Blobs are the bytes
// as stored, decompressed where the container compresses them, and are
// preserved through decode and encode.
type Metadata struct {
	// ICC is the embedded ICC profile, nil when none. Decoders carry the bytes
	// only; they never apply the profile to pixels.
	ICC []byte
	// Exif is the Exif block as a TIFF stream (starting "II" or "MM"), without
	// any container prefix such as JPEG's "Exif\0\0".
	Exif []byte
	// XMP is the XMP packet.
	XMP []byte
	// IPTC is the IPTC-NAA block (the data of Photoshop image resource 0x0404
	// in a JPEG's APP13 segment), nil when none. Only JPEG carries it.
	IPTC []byte
	// Orientation is the Exif orientation of the stored pixels, 1 to 8; 0 means
	// not stated, which reads as 1. Decoders may set it (TIFF stores it as a
	// tag of its own); otherwise [Decode] derives it from Exif. Applying the
	// orientation to the pixels (see [Open]) resets it to 1.
	Orientation int
	// Text holds textual chunks (PNG tEXt, zTXt and iTXt) in file order.
	Text []TextEntry
}

// TextEntry is one keyword and text pair of a container that stores them.
type TextEntry struct {
	// Keyword names the entry (1 to 79 Latin-1 characters in PNG).
	Keyword string
	// Text is the value, as UTF-8.
	Text string
	// Language and TranslatedKeyword are set by PNG iTXt entries.
	Language, TranslatedKeyword string
	// Compressed records that the entry was stored compressed (zTXt, or iTXt
	// with its flag set); encoders keep that choice.
	Compressed bool
	// International marks an iTXt entry (UTF-8 with language tag) as opposed
	// to Latin-1 tEXt or zTXt.
	International bool
}

// FrameInfo is what a file declares about one frame without decoding it.
type FrameInfo struct {
	// Width and Height are the size of the frame's picture: the canvas for
	// animations (frames are composited) and the entry's own size for ICO and
	// multi-page TIFF.
	Width, Height int
	// Delay is how long the frame shows; zero for a still image.
	Delay time.Duration
}

// Info is what Identify reports without decoding pixels.
type Info struct {
	// Format is the detected format name.
	Format string
	// Width and Height are the canvas size.
	Width, Height int
	// NumFrames is the number of frames the file declares (at least 1 once
	// [Identify] has normalised it).
	NumFrames int
	// LoopCount is the animation's play count, 0 for forever.
	LoopCount int
	// BitDepth is the sample depth decoding yields: 8, or 16 for 16-bit files.
	BitDepth int
	// HasAlpha reports whether the decoded pixels have an alpha channel.
	HasAlpha bool
	// HasICC, HasExif and HasXMP report which metadata blobs are present.
	HasICC, HasExif, HasXMP bool
	// Metadata holds the blobs themselves when the decoder's Identify read
	// them; [Identify] fills the rest from the Has flags it cannot see.
	Metadata Metadata
	// FrameInfo lists every frame's size and delay in file order. When a
	// decoder leaves it empty, [Identify] reports NumFrames frames of the canvas
	// size with no delay.
	FrameInfo []FrameInfo
	// Details holds the format's own facts, a pointer to the format's info
	// type: *[PNGInfo], *[JPEGInfo], *[GIFInfo], *[WebPInfo], *[TIFFInfo],
	// *[BMPInfo] or *[ICOInfo] for the built-in formats, a type of the
	// registering package for the others, nil when the format has none. Use a
	// type switch or assertion; an open registry has no closed set of types.
	Details any
}
