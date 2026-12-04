// Package pdf draws PDF pages as oneimage rasters.
//
// A page is an ordinary frame: [Render] reads a file and draws the selected
// pages (every page by default), [RenderPage] is the one-line way to a single
// page, and [Open] gives a [Document] to draw several pages, regions of pages
// ([Document.RenderRegion]) or one page at a time ([Document.Frames]) from.
// The resolution is [WithDPI]. Importing the package registers the "pdf"
// format, so [oneimage.Decode] and [oneimage.Identify] read PDF files like any
// other format:
//
//	pm, err := pdf.RenderPage(file, 0, pdf.WithDPI(150)) // page 1 at 150 dpi
//
// Pages are [oneimage.NRGBA8] pixmaps: 8-bit RGBA with straight alpha. The
// frames of a multi-page file have the sizes of their pages, so they may
// differ; [oneimage.Image.Bounds] and [oneimage.Image.At] describe the first.
//
// Package [oneimage] holds the pixel model, the other formats and the
// operations a page can go through; [oneimage.Thumbnail] and [oneimage.Convert]
// draw a page at its final size instead of drawing it large and reducing it.
//
// The file is read and interpreted by [recursiveai.org/go/onepdf] and drawn on
// oneimage's rasteriser: fills and strokes with every line parameter, dashes
// and both fill rules, path clips, images (decoded samples, stencil masks,
// colour-key and soft masks, the Interpolate flag), and colours in Gray,
// RGB, CMYK, ICC-based and the CIE-based spaces (CalGray, CalRGB, Lab) through
// oneimage's colour engine.
// JPEG, JPEG 2000 and JBIG2 images are decoded by this library's own
// decoders and handed to the reader per document, so the codec switches
// ([WithJPX], [WithJBIG2]) never reach another document or the reader's
// process-wide set.
//
// # Text
//
// Text is drawn from glyph outlines in every render mode, text clips included,
// and Type 3 glyphs as the content they are. Fonts the document embeds are
// drawn as they are. A font it does not embed (Arial, Times New
// Roman, the standard 14) is drawn with a substitute from onepdf's fonts module
// (Liberation Sans, Serif and Mono plus symbol and maths faces), used by
// default with no extra import or setup. The substitute is chosen per
// document, so nothing process-wide changes; [WithFontProvider] supplies another
// provider, or nil for none, in which case such text keeps its widths and takes
// its place on the page but draws nothing.
//
// The substitute faces are compiled into every binary that imports this
// package, about 5.6 MB of font data, whether or not [WithFontProvider] is used.
//
// # Forms
//
// A field without an appearance stream is drawn from its value, and under the
// form's NeedAppearances flag the appearances of text and choice fields are
// built again from their values. Check boxes, radio buttons and push buttons
// keep the appearance stored in the file: their artwork cannot be rebuilt from
// the field dictionary, so ISO 32000-2 12.7.2, which asks for every field to be
// regenerated, is followed for text and choice fields only.
//
// # Options
//
// [WithDPI] sets the resolution (default [DefaultDPI]); a page is its box in
// points times dpi/72 pixels wide and high, rounded to the nearest pixel, and
// a page's /UserUnit and /Rotate are applied. [WithBox] chooses the crop, media,
// bleed, trim or art box, [WithPages] the frames, [WithBackground] the colour
// the page is drawn on (opaque white by default; a transparent background
// gives the content alone as straight-alpha pixels), [WithAnnotations] and
// [WithGeneratedAppearances] the annotations, and [WithPassword] the password
// of an encrypted file. [WithRenderSize] draws a page at an exact pixel size
// instead (the decoder uses it for render-at-size requests).
//
// An [Option] is also any [oneimage.CommonOption]: [oneimage.WithParallelism]
// bounds the goroutines of a call (the painting of one page, and how many pages
// [Document.Render] draws at once; the pixels do not depend on it) and
// [oneimage.WithLimits] sets the limits on the rasters produced. The options of
// this package in turn work in [oneimage.Decode] and the other root calls, which
// pass them to the registered format.
//
// # Limits and errors
//
// The file is hostile input. [Limits] bound what one page may cost to draw
// (file bytes, image pixels, nesting, clip depth, pattern tiles and copies,
// cached and decoded pixels; [WithRenderLimits]), [oneimage.WithLimits] the
// rasters produced and [WithDocumentLimits] what the reader may parse, decode
// and run. Errors match [oneimage.ErrFormat] (a file that cannot be opened, even
// by repair, or whose password is missing or wrong: [ErrPassword] tells those
// apart), [oneimage.ErrLimit] and [oneimage.ErrUnsupported]; a page or region
// that does not exist is an [oneimage.ErrOperation]. The reader's own error
// stays in the chain, but only the errors named here are this package's
// contract.
//
// # Untrusted input and the registry
//
// Opening a PDF runs an interpreter and several image decoders over the file.
// Because importing this package registers the format, a program that reads
// uploads with [oneimage.Decode] will draw PDFs too. A service that does not
// want that builds its own [oneimage.Registry] without the format, or with
// [Format] and options (limits, [WithJBIG2], [WithJPX]) that suit it.
//
// # Colour
//
// Gray and RGB are used as they are. CMYK goes through the library's generic
// CMYK profile, ICC-based spaces through their own profile, with relative
// colorimetric intent and no black point compensation. CalGray, CalRGB and Lab
// follow the formulas of ISO 32000-2 8.6.5.2 to 8.6.5.4 (Lab ranges included),
// and their white point is adapted to the D50 of the profile connection space
// with the Bradford matrix of ICC.1 Annex E, the adaptation used for ICC
// colorants; the black point is not used. An ICC profile that cannot serve its colour space falls
// back to the device space with the same number of components.
package pdf
