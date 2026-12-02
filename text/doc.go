// Package text draws and measures rich text: fonts, shaping, layout and
// painting, with the pixel and path types of package oneimage.
//
// Fonts are TrueType, OpenType with CFF outlines, TrueType collections and
// the web containers WOFF and WOFF2; load them from bytes or a reader into a
// [FontCollection] (the package opens no files). A [FontFamily] gives a
// [Font] at a size in points, and [Options] say how a string is laid out. The
// functions most programs need are:
//
//   - [Measure] and its shorthands: size, ink bounds, lines and the box of
//     each character, without drawing;
//   - [Draw] and [DrawImage]: fill and outline the glyphs on a pixmap or image;
//   - [Outline]: the glyphs as one path, to fill, stroke or clip with.
//
// Text is UTF-8 and every offset in the results is a byte offset. Sizes and
// positions are pixels, y down, unrounded: pixels = points x DPI / 72, with 72
// DPI by default, so a size in points is the em height in pixels.
//
// # Layout
//
// Text is split into paragraphs at line breaks, shaped per script and
// direction (OpenType GSUB and GPOS, bidirectional order by UAX #9), broken
// into lines at UAX #14 opportunities when a wrapping length is set, then
// aligned and optionally justified. Characters a font cannot map fall back,
// per grapheme cluster, to the families in [Options].Fallback. A [Run] gives a
// byte range its own font, paint, decorations and super- or subscript. Vertical
// modes lay lines out as columns, with upright or rotated characters decided
// by UAX #50. Text can follow a path; decorations bend with it.
//
// # Colour and hinting
//
// Colour glyphs (COLR version 0 and 1 with CPAL palettes) are painted in
// their own colours by default; the glyph's foreground takes the brush. A
// version 1 glyph is painted into a group the size of its ink and the group
// is filled onto the target, so the draw options (opacity, blend mode,
// composition) apply to it whole. Paint graphs are limited to 4096 nodes and
// 64 levels; a graph over that, or a cycle, draws the plain outline.
// [Options].ColorFonts switches colour off.
//
// [HintingStandard] grid-fits TrueType glyphs at the drawing size by running
// the font's own instructions, in the backward-compatible mode of interpreter
// version 40: only y positions move, so advances, line breaks and measuring
// never change. Fonts without instructions, CFF fonts, text on a path,
// vertical text, super- and subscript runs and sizes under 4 or over 400
// pixels are drawn unhinted, as is any glyph whose programs fail.
//
// # Untrusted input
//
// Font files, strings and options are untrusted. Font files are bounded by
// [MaxFontFileBytes] (after unpacking a web font), texts by [MaxTextBytes],
// runs and fallback families by [MaxRuns] and [MaxFallbackFamilies]. Damaged
// fonts fail with [ErrFormat], limits with [ErrLimit]. Layout never panics and
// does not depend on map order or timing.
//
// # Placing glyphs yourself
//
// [ShapeRun] shapes one run and returns its [Cluster]s, each with its advance
// and outline, so a caller that places characters itself (SVG text, for
// instance) can position, rotate or stretch them. [BidiLevels], [VisualOrder]
// and [IsUpright] expose the pieces of layout it needs.
package text
