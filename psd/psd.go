// Package psd reads and writes Photoshop documents (PSD, and PSB with its
// 8-byte lengths).
//
// It has two entry points on one parser. Importing the package registers a
// "psd" format with the oneimage registry, so [oneimage.Decode] and the other
// happy-path functions read the merged image of .psd and .psb files, and
// saving an image as "psd" writes a flat document. [Parse] returns a [File]
// whose [File.Document] is a layered [layers.Document] (pixel, group, fill
// and adjustment layers with masks, blend modes, clipping and layer styles);
// [File.Save] writes it back.
//
// Everything the layer model cannot express stays in the file as opaque
// blocks and is written back unchanged: text and smart-object data, effects
// that are not drawn, vector strokes, image resources and unknown blocks.
// Reading and saving a file twice gives the same bytes.
//
// Multichannel documents are refused with an [oneimage.ErrUnsupported] error.
// All input is untrusted: every length is checked against the data before it
// is used, and the [Limits] and [oneimage.Limits] bound allocation.
package psd

import (
	"fmt"
	"math"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
)

// Name is the registered format name.
const Name = "psd"

// ColorMode is the colour mode of a document's merged image.
type ColorMode int

// The colour modes of the specification's file header.
const (
	ModeBitmap       ColorMode = 0
	ModeGrayscale    ColorMode = 1
	ModeIndexed      ColorMode = 2
	ModeRGB          ColorMode = 3
	ModeCMYK         ColorMode = 4
	ModeMultichannel ColorMode = 7
	ModeDuotone      ColorMode = 8
	ModeLab          ColorMode = 9
)

// String returns the lower-case name: "bitmap", "grayscale", "indexed",
// "rgb", "cmyk", "multichannel", "duotone" or "lab".
func (m ColorMode) String() string {
	switch m {
	case ModeBitmap:
		return "bitmap"
	case ModeGrayscale:
		return "grayscale"
	case ModeIndexed:
		return "indexed"
	case ModeRGB:
		return "rgb"
	case ModeCMYK:
		return "cmyk"
	case ModeMultichannel:
		return "multichannel"
	case ModeDuotone:
		return "duotone"
	case ModeLab:
		return "lab"
	}
	return fmt.Sprintf("ColorMode(%d)", int(m))
}

// Compression is how channel data is stored. The zero value is
// [CompressionDefault], so an options value that does not mention compression
// stores channels run-length encoded, as Photoshop does by default.
type Compression uint8

// The compression methods. The numbers are the library's own and differ from
// the codes of the file format (0 to 3), which the encoder writes; do not
// convert between them.
const (
	// CompressionDefault lets the writer choose; it stores [RLE].
	CompressionDefault Compression = iota
	// Raw stores samples as they are.
	Raw
	// RLE is PackBits per row.
	RLE
	// ZIP is a zlib stream.
	ZIP
	// ZIPPrediction is a zlib stream of rows stored as differences between
	// neighbouring samples.
	ZIPPrediction
)

// resolved turns CompressionDefault into the method it stands for.
func (c Compression) resolved() Compression {
	if c == CompressionDefault {
		return RLE
	}
	return c
}

// code is the compression code of the file format (Adobe PSD format,
// "Image Data Section").
func (c Compression) code() uint16 {
	switch c.resolved() {
	case RLE:
		return 1
	case ZIP:
		return 2
	case ZIPPrediction:
		return 3
	}
	return 0
}

// String returns "default", "raw", "rle", "zip" or "zip-prediction".
func (c Compression) String() string {
	switch c {
	case CompressionDefault:
		return "default"
	case Raw:
		return "raw"
	case RLE:
		return "rle"
	case ZIP:
		return "zip"
	case ZIPPrediction:
		return "zip-prediction"
	}
	return fmt.Sprintf("Compression(%d)", int(c))
}

// Limits bound what a reader allocates and how much structure it accepts. A
// zero field means its default; a negative field switches that bound off.
// Sizes are checked against the declared values before memory is allocated.
type Limits struct {
	// MaxLayers is the most layer records a document may hold (default 20000).
	MaxLayers int
	// MaxNesting is the deepest group nesting (default 64).
	MaxNesting int
	// MaxBlobBytes is the most bytes one tagged block or image resource may
	// carry (default 64 MiB).
	MaxBlobBytes int64
	// MaxTotalBlobBytes is the most bytes all tagged blocks and image
	// resources of a document may carry together (default 256 MiB).
	MaxTotalBlobBytes int64
	// MaxChannelBytes is the most stored (compressed) bytes of one channel
	// (default 1 GiB).
	MaxChannelBytes int64
	// MaxDecodedChannelBytes is the most bytes one channel may decode to
	// (default 16 GiB; the pixel limits of [oneimage.Limits] also apply).
	MaxDecodedChannelBytes int64
	// MaxDescriptorDepth is the deepest nesting inside one descriptor
	// (default 32). A deeper descriptor is skipped and its effects count as
	// not drawn.
	MaxDescriptorDepth int
	// MaxDescriptorItems is the most items one descriptor may hold in total
	// (default 65536); more are treated like excess depth.
	MaxDescriptorItems int
	// MaxEffectsPerLayer is the most layer effects read from one layer
	// (default 32). Further effects are kept in the file but not drawn.
	MaxEffectsPerLayer int
	// MaxPaintPasses bounds what decoding a file without a merged image may
	// paint while flattening its layers (default 1000). Each visible layer
	// counts its area on the canvas (a fill or adjustment layer the whole
	// canvas, a group the union of its members), and that area again for each
	// of its effects. The sum may not exceed this many canvases, or 1<<29
	// pixels if that is more. [Parse] and the renders of a document are not
	// bounded by it.
	MaxPaintPasses int
	// MaxZIPLayerBytes is what the ZIP-compressed channels of all layers and
	// masks may decode to whatever the file's size (default 1 GiB). A file
	// past it is refused when they also decode to more than 100 times the
	// size of the file.
	MaxZIPLayerBytes int64
}

// UnrestrictedLimits returns limits that are all off (negative), for files you
// trust: a crafted file can then use as much memory and time as it declares.
func UnrestrictedLimits() Limits {
	return Limits{MaxLayers: -1, MaxNesting: -1, MaxBlobBytes: -1, MaxTotalBlobBytes: -1,
		MaxChannelBytes: -1, MaxDecodedChannelBytes: -1, MaxDescriptorDepth: -1,
		MaxDescriptorItems: -1, MaxEffectsPerLayer: -1,
		MaxPaintPasses: -1, MaxZIPLayerBytes: -1}
}

// DefaultLimits returns the limits a zero [Limits] stands for.
func DefaultLimits() Limits {
	return Limits{MaxLayers: 20000, MaxNesting: 64, MaxBlobBytes: 64 << 20, MaxTotalBlobBytes: 256 << 20,
		MaxChannelBytes: 1 << 30, MaxDecodedChannelBytes: 16 << 30, MaxDescriptorDepth: 32,
		MaxDescriptorItems: 65536, MaxEffectsPerLayer: 32,
		MaxPaintPasses: 1000, MaxZIPLayerBytes: 1 << 30}
}

// Resolved returns l with defaults filled in and negative fields turned into
// "no bound".
func (l Limits) Resolved() Limits {
	d := DefaultLimits()
	ri := func(v *int, def int) {
		if *v == 0 {
			*v = def
		} else if *v < 0 {
			*v = math.MaxInt32
		}
	}
	rl := func(v *int64, def int64) {
		if *v == 0 {
			*v = def
		} else if *v < 0 {
			*v = math.MaxInt64
		}
	}
	ri(&l.MaxLayers, d.MaxLayers)
	ri(&l.MaxNesting, d.MaxNesting)
	rl(&l.MaxBlobBytes, d.MaxBlobBytes)
	rl(&l.MaxTotalBlobBytes, d.MaxTotalBlobBytes)
	rl(&l.MaxChannelBytes, d.MaxChannelBytes)
	rl(&l.MaxDecodedChannelBytes, d.MaxDecodedChannelBytes)
	ri(&l.MaxDescriptorDepth, d.MaxDescriptorDepth)
	ri(&l.MaxDescriptorItems, d.MaxDescriptorItems)
	ri(&l.MaxEffectsPerLayer, d.MaxEffectsPerLayer)
	ri(&l.MaxPaintPasses, d.MaxPaintPasses)
	rl(&l.MaxZIPLayerBytes, d.MaxZIPLayerBytes)
	return l
}

// Resource is one image resource of the document (a "8BIM" block of the
// image resources section): thumbnails, resolution, the ICC profile, and so
// on. Resources are kept and written back as they were read.
type Resource struct {
	// ID is the resource identifier.
	ID int
	// Name is the Pascal-string name, usually empty.
	Name string
	// Data is the resource data without its padding byte.
	Data []byte

	sig string
}

// Block is a tagged block of additional layer information: a four-character
// key and its data, without padding.
type Block struct {
	// Key is the four-character key ("luni", "lsct", "TySh", ...).
	Key string
	// Data is the block's data as stored, without padding.
	Data []byte
	// Large reports that the block was stored with the 8B64 signature or with
	// an 8-byte length (PSB documents do that for some keys).
	Large bool

	pad int    // padding multiple the block was stored with (0 when new)
	sig string // "8BIM" or "8B64" as stored (empty when new)
}

// Kind classifies a layer by the blocks it carries, in the specification's
// terms. It is [layers.LayerKind]: the kinds the layer model has keep its
// values, and the PSD-only ones are added here.
type Kind = layers.LayerKind

// The layer kinds. KindPixel, KindGroup and KindAdjustment are those of the
// layer model; the others refine its fill kind or name layers the model draws
// from stored pixels.
const (
	KindPixel      = layers.KindPixel
	KindGroup      = layers.KindGroup
	KindAdjustment = layers.KindAdjustment

	KindText                  Kind = "text"
	KindSmartObject           Kind = "smart-object"
	KindSolidColorFill        Kind = "solid-color-fill"
	KindGradientOrPatternFill Kind = "gradient-or-pattern-fill"
	KindShape                 Kind = "shape"
	KindUnsupportedAdjustment Kind = "unsupported-adjustment"
)

// LayerInfo is what a document says about a layer beyond the layer model.
type LayerInfo struct {
	// Kind is the layer's kind by its blocks. Text, smart object, shape and
	// unsupported-adjustment layers are drawn from their stored pixels.
	Kind Kind
	// SourceBlendKey is the four-character blend key the file stored when the
	// layer model has no mode for it ("diss", "dkCl", "lgCl"); empty
	// otherwise. The layer renders as Normal, Darken or Lighten and the key
	// is written back.
	SourceBlendKey string
	// GroupOpen is the open/closed state of a group.
	GroupOpen bool
	// LayerID is the layer identifier the file stored ("lyid"), valid when
	// HasLayerID is set.
	LayerID int
	// HasLayerID reports that the file stored a layer identifier.
	HasLayerID bool
	// EffectsApproximated counts effects drawn only approximately (grain or
	// noise in a shadow or glow). EffectsNotDrawn counts effects the file
	// stores that are not drawn (dissolve blend modes, noise gradients, a
	// descriptor beyond the limits, effects past MaxEffectsPerLayer).
	EffectsApproximated, EffectsNotDrawn int
	// Blocks lists the layer's tagged blocks in file order.
	Blocks []Block
}

func fmtErr(msg string, args ...any) error {
	return &oneimage.FormatError{Format: Name, Msg: fmt.Sprintf(msg, args...)}
}

func limitErr(what string, value, max int64) error {
	return &oneimage.LimitError{Format: Name, Limit: what, Value: value, Max: max}
}

func unsupportedErr(feature string) error {
	return &oneimage.UnsupportedError{Format: Name, Feature: feature}
}
