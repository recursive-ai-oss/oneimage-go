// Package metafile reads Windows metafiles: EMF ([MS-EMF]), EMF+ ([MS-EMFPLUS],
// both dual files and EMF+ only) and WMF ([MS-WMF]), including placeable WMF and
// an EMF embedded in a WMF.
//
// A file is read in two steps. [Parse] (or [Read], [Identify]) turns the bytes
// into a [Document]: a list of drawing [Command] values (fills, strokes,
// blits, gradient fills, text, clips, state changes) in logical units under
// the transform in force, plus [Diagnostic] values for what was skipped. The
// stream is the same for all three formats; a WMF is translated record by
// record to the equivalent EMF records and played by the same interpreter. A
// program that draws on its own (a PDF writer, an SVG exporter) walks the
// commands with [Document.All] or [Document.Play].
//
// [Document.Render] draws the commands into an NRGBA8 pixmap at any size on
// the oneimage drawing engine. Importing this package also registers the
// "emf" and "wmf" formats with oneimage, so [oneimage.Decode] reads them at
// their natural size; [EMFFormat] and [WMFFormat] register a configured
// decoder (size, anti-aliasing, background, fonts).
//
// Text needs faces: the package opens no files, so the caller supplies them in
// a [WithFonts] value (a collection, face-name substitutions and a last-resort
// family). Text for which no face is found draws nothing.
//
// Files are untrusted. [Limits] bounds the file size, records, commands,
// objects, path points, bitmaps, nesting, saves and the interpreter's total
// work; a limit that is reached fails with an error for which
// errors.Is(err, [oneimage.ErrLimit]) holds (errors.As finds a
// *[oneimage.LimitError]), malformed input with one matching
// [oneimage.ErrFormat] (a *[oneimage.FormatError]). Nothing recurses on the file's depth and no input
// panics.
package metafile
