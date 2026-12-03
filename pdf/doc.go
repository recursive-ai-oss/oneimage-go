// Package pdf draws PDF pages as oneimage rasters.
//
// A page is an ordinary frame: [Render] opens a document and draws the
// selected pages (every page by default) at a resolution, [RenderPage] is the
// one-line way to a single page, and importing the package registers the
// "pdf" format, so [oneimage.Decode] and [oneimage.Identify] read PDF files
// like any other format:
//
//	pm, err := pdf.RenderPage(file, 0, 150) // page 1 at 150 dpi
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
// (Liberation Sans, Serif and Mono plus symbol and maths faces), compiled in and
// used by default with no extra import or setup. The substitute is chosen per
// document, so nothing process-wide changes; [WithFontProvider] supplies another
// provider, or nil for none, in which case such text keeps its widths and takes
// its place on the page but draws nothing.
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
// # Limits and errors
//
// The file is hostile input. [Limits] bound what one page may cost to draw
// (file bytes, image pixels, nesting, clip depth, pattern tiles and copies,
// cached and decoded pixels), [WithFrameLimits] the rasters produced and
// [WithDocumentLimits] what the reader may parse, decode and run. Errors
// match [oneimage.ErrFormat] (a file that cannot be opened, even by repair, or
// whose password is missing or wrong), [oneimage.ErrLimit] and
// [oneimage.ErrUnsupported]; the reader's own error stays in the chain, so
// errors.Is(err, onepdf.ErrPassword) tells a password problem apart.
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
// back to the device space with the same number of components. Pages are
// 8-bit RGBA with straight alpha.
package pdf
