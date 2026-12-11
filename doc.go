// Package oneimage is a pure-Go image library: it decodes and encodes PNG,
// JPEG, GIF, WebP, BMP, ICO and TIFF, manages colour with ICC profiles,
// resizes, draws and composites, and renders SVG, rich text, Photoshop files,
// Windows metafiles and PDF pages to pixels, with no cgo. Every codec and the
// compression underneath it is the library's own, so it replaces the standard
// library's partial format support and the extra dependencies SVG and PDF
// rendering usually bring, and on the measured tasks it is faster than the
// standard library, golang.org/x/image and the other pure-Go libraries it was
// compared with. Files are treated as hostile and output is deterministic. Only
// the standard library's image, image/color, image/draw and io types are used
// for interop.
//
// # Two layers
//
// The happy path is a few functions on io.Reader and io.Writer:
//
//	img, err := oneimage.Decode(r)               // any registered format, upright
//	info, err := oneimage.Identify(r)            // size and metadata, no pixels
//	err = oneimage.EncodePNG(w, img, nil)        // PNG, APNG for several frames
//	th, err := oneimage.Thumbnail(r, 200, 200)   // decode small, scale, strip private metadata
//	err = oneimage.Convert(w, "webp", r, oneimage.ThumbnailOp(200, 200))
//
// A blank import of oneimage/stdreg makes the standard library's image.Decode
// read every format this package does.
//
// The low layer is the registry: a [Format] bundles a name, a signature test, a
// [Decoder] and an [Encoder]. Decoders take the whole file as []byte plus a
// [DecodeRequest] (limits, region, scale and render-size hints, palette
// handling) and return an [*Image]; encoders take an [*Image] and a
// format-specific options value. Packages register their formats from init
// with [RegisterFormat], which is how SVG, PSD, metafile and a PDF bridge join
// without touching the core. A decoder declares which hints it honours itself
// through [Capabilities]; the core crops regions for the rest and refuses
// scaled decoding they cannot do.
//
// Calls that can take long have a Context twin ([DecodeContext], [OpenContext],
// [EncodeContext], [ThumbnailContext], [ApplyContext]): the context stops them
// with its error, and is handed to decoders as [DecodeRequest.Context].
// Per-call settings are options: [WithLimits] and [WithParallelism] are
// accepted by every call that takes options, and change nothing else.
//
// The layered-document model (layers, masks, styles, on-demand rendering) is
// in the subpackage oneimage/layers, SVG in oneimage/svg, rich text in
// oneimage/text, Photoshop files in oneimage/psd, Windows metafiles in
// oneimage/metafile and PDF pages in oneimage/pdf (importing it registers the
// "pdf" format, so [Decode] reads PDF files too). oneimage/web serves resized
// images over HTTP and oneimage/stdreg registers the decoders with the
// standard library's image package.
//
// # Opening files
//
// [Open] reads only the header facts of an image and decodes pixels when they
// are first asked for, frame by frame ([Source.Frame]), or a rectangle at a time
// ([Source.Region]). [Decode], [Open] and [Thumbnail] all turn the pixels
// upright by the Exif orientation (and set it to 1); [WithAutoOrient](false)
// keeps the stored pixels. [WithValidate] decodes everything up front, and a
// [Registry] restricts a call to chosen formats.
//
// # Pixels
//
// [Pixmap] is the concrete raster: a rectangle of interleaved samples in one
// [PixelFormat] (colour model, 8-bit, 16-bit, half or 32-bit float samples,
// alpha none, straight or premultiplied). It implements [image.Image] and
// [draw.Image]. [FromImage] turns any image.Image into a Pixmap, sharing the
// samples of the common standard-library types, and [Pixmap.Convert] changes
// format. An [Image] holds frames (each a full-canvas picture with a delay),
// a loop count, [Metadata] (ICC profile, Exif, XMP and text blobs, carried
// through decode and encode) and the source format's own facts in Details.
//
// Alpha follows the standard library's names. Pixel formats called NRGBA
// ([NRGBA8], [NRGBA16], [NRGBAF32]) hold straight (non-premultiplied) colour,
// like [image.NRGBA]; formats called RGBA ([RGBA8], [RGBA16], [RGBAF32]) hold
// premultiplied colour, like [image.RGBA]. Gray with alpha has one straight
// form per depth ([GrayAlpha8], [GrayAlpha16]).
//
// # Geometry
//
// Pixel coordinates have the origin at the top-left corner of the top-left
// pixel, x to the right and y down (a pixel centre is at +0.5), so positive
// angles turn clockwise on screen. [Vec2] is the one float point type. The one
// affine map is [Matrix3x2], written in SVG's order matrix(a b c d e f), applied
// to a point as x' = a*x + c*y + e, y' = b*x + d*y + f; build it with
// [TranslationMatrix], [ScaleMatrix], [RotationMatrix] and [SkewMatrix], chain
// it with [Matrix3x2.Mul], [Matrix3x2.Rotate] and friends (each step happens
// after the ones before it) and move its fixed point with [Matrix3x2.Around].
// [Affine] applies one to an image. The 3x3 [Matrix] is for perspective only
// ([Perspective], [MatrixBuilder]) and converts to and from [Matrix3x2].
//
// # Operations
//
// An [Op] is an immutable value with a language-neutral name and parameters
// that applies to every frame of an [Image]: [Resize], [Crop], [Pad],
// [Rotate], [Flip], [AutoOrient], [Affine], [Perspective] and the others.
// [Apply] runs a chain, [Describe] lists its graph, and an operation whose
// parameters change nothing returns its input itself. [Thumbnail] is the happy
// path: decode (at reduced size where the format allows), turn upright, scale,
// keep only the colour profile; [ThumbnailOp] carries the same rule into a
// chain, and [Convert] runs decode, ops and encode in one call.
//
// Resampling is separable float32 on premultiplied alpha, in linear light unless
// [WithLinear](false), with pixel-centre mapping and replicated edges; results
// do not depend on how many goroutines did the work.
//
// # Colour management
//
// [ParseProfile] reads ICC v2 and v4 profiles (matrix/TRC, gray, and lut8,
// lut16, lutAToB and lutBToA tables for RGB, CMYK and Lab) and the built-ins
// ([SRGB], [DisplayP3], [GenericCMYK], ...) need no files. [Pixmap.ConvertColor]
// and [Image.ConvertColor] convert between profiles under any of the four
// [RenderingIntent] values, with black point compensation on by default;
// [NewColorTransform] is the reusable low-level form, cached in a byte-bounded
// cache. [ToSRGB] is the happy path. Eight- and sixteen-bit images of 262,144
// pixels or more convert table-based profiles through a precomputed grid,
// smaller ones and all float data use the exact arithmetic. CMYK and Lab
// pixmaps convert to other pixel formats ([Pixmap.Convert]) through the default
// profiles.
//
// # Options
//
// Four idioms are used, each where it fits. A format with many independent
// settings takes a struct whose zero value is the default ([PNGOptions],
// [JPEGOptions], [WebPOptions]); a field whose zero would be a real value
// says so in its first sentence (a sentinel such as [PNGNoCompression]).
// Calls that vary per use take functional options: [DecodeOption],
// [EncodeOption], [OpOption] and [ColorOption] are sealed interfaces, so
// [WithLimits] and [WithParallelism] are one function each, accepted by all of
// them, while an option an operation does not read is ignored ([Describe]
// reports it). Things built up in steps use a builder ([PathBuilder],
// [MatrixBuilder]). Entities that change over time have setters
// ([layers.Document] layers). The same names mean the same everywhere:
// WithLimits bounds a call's resources, WithParallelism its goroutines (both
// default to the settings of the registry or [SetParallelism]), and
// Limits fields follow one rule, zero for the default and negative for off.
//
// # Streaming writers
//
// [NewPNGWriter], [NewJPEGWriter], [NewTIFFWriter] and [NewBMPWriter] take the
// destination, the size and a [PixelFormat], then rows or bands from the top
// of the image down.
// WriteBands does not close the writer; Close finishes the file, can be called
// again (it returns its first result) and never closes the destination. None of
// them is safe for concurrent use. The TIFF writer needs an io.WriteSeeker
// because the format puts the first directory's offset in the header. So does
// the BMP writer for the default bottom-up file, which stores the last row
// first; with BMPOptions.TopDown any io.Writer will do.
//
// # Errors and limits
//
// Failures fall in the categories [ErrFormat] (damaged or unrecognised data),
// [ErrLimit] (a resource bound), [ErrUnsupported] (valid but not handled) and
// [ErrOperation] (an impossible request), matched with errors.Is; the typed
// errors [FormatError], [LimitError] and [UnsupportedError] carry details.
// [Limits] bound dimensions, pixels, frames, metadata and expansion, and are
// checked against headers before memory is allocated. All input is treated as
// hostile.
//
// # Determinism
//
// The same bytes and options always give the same pixels and, for encoders, the
// same output bytes. Lossless decoders are bit-exact.
package oneimage
