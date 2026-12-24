# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Security

- A JBIG2 picture in a PDF of a few hundred bytes no longer takes minutes: the patterns and symbols drawn in one picture are at most 2^32 pixels, however they overlap, and the symbols a segment takes over from dictionaries count toward the limit on symbol instances.
- A metafile of a few kilobytes whose records each cover the whole picture no longer takes minutes to render: one render paints at most `metafile.Limits.MaxPaintPasses` times the pixels of the picture (default 1,000, never below 1<<29 pixels).
- A PSD of a few kilobytes no longer takes gigabytes or minutes: a vector mask is only as large as its path, mask pixels count against `MaxTotalPixels`, flattening the layers of a file without a merged image paints at most `psd.Limits.MaxPaintPasses` canvases (default 1,000, never below 1<<29 pixels), and ZIP-compressed layers past `psd.Limits.MaxZIPLayerBytes` (default 1 GiB) that are also 100 times the file are refused.
- A small TIFF whose strips or tiles name the same bytes thousands of times, whose progressive JPEG strips each hold very many scans, or whose directories lie over each other no longer takes minutes of CPU or gigabytes. One call reads at most 64 MiB of compressed strip data, or four times the file (off with a negative `MaxExpansionRatio`); JPEG strips share the free blocks of `MaxJPEGScanPasses`; and all directories together hold at most 1,048,576 entries, or a sixth of the file size.
- An icon or cursor whose many entries name one PNG picture no longer decodes it, and its colour profile, once per entry.
- **A small animation, multi-page TIFF or icon can no longer take gigabytes.** All frames, pages or entries of one
  file are added up from their headers before any is decoded: an animation counts the full canvas for every frame,
  a TIFF every page, an icon every entry at its picture's size even when entries share data, against
  `MaxTotalPixels`.
- **Calls that return all frames now refuse some files that decoded before:** `Decode`, `DecodeContext`,
  `DecodeBytes`, `DecodeBytesContext`, `Source.Image` and `Source.Frame` hold every frame in memory, so past 1 GiB
  the frames must also stay within `MaxExpansionRatio` times the file size. A user sees a `LimitError` named
  "expansion ratio", for example for a 12 KB GIF of 500 frames on a 1000x1000 canvas. `WithFrameLimit` decodes the
  first frames of such a file; raising `MaxExpansionRatio` decodes all of it.
- **A JPEG with very many scans is refused.** Every scan costs a pass over the blocks it covers however little data
  it holds, so a file of 190 KB could take a minute of CPU. All scans together may now go over at most 100 times
  the picture's blocks (ordinary progressive files need fewer than ten), or 4,194,304 blocks for small pictures;
  beyond that decoding fails with a `LimitError`. The new `Limits.MaxJPEGScanPasses` (default 100) raises or lifts
  the bound.
- SVG: a small document can no longer paint without end through copies. What one render paints in all is bounded by
  the new `svg.Limits.MaxPaintPasses` (default 1,000 times the pixels of the picture, and never below 1<<29
  pixels; dense maps and charts need about a hundred times); beyond it rendering fails with a `LimitError`, and a
  cancelled context stops a long render.
- SVG: a kilobyte of groups that each use the next twice, with a gradient, pattern, mask, clip path or filter on
  them, can no longer run for hours while being measured: elements measured through `use` are held to twice
  `MaxInstances`. Filters and patterns full of ignored elements, chains of mask links and very small mask, clip and
  filter buffers referred to thousands of times are also counted against the existing limits.
- SVG: a long attribute, or a long run of skipped elements, behind thousands of references is no longer read
  without bound. What `use`, markers, patterns, masks, clip paths, gradients, filters and text paths make a render
  read again is bounded by the new `svg.Limits.MaxInstancedContent` (default 268,435,456); beyond it rendering fails
  with a `LimitError`.
- SVG: the pictures embedded in one document can no longer add up to gigabytes of decoded pixels. Each distinct
  picture counts once against the new `svg.Limits.MaxTotalImagePixels` (default 268,435,456), checked from its
  header; only the first frame of an embedded animation is decoded.
- A stroked path that runs over itself again and again no longer takes seconds and gigabytes: past 262,144
  self-crossings (and four per edge) its outline is filled without merging the overlaps, so anti-aliased edges
  there can come out slightly darker. This applies to SVG and to the drawing calls.
- SVG: many shapes painted by one gradient or pattern, and many nested viewports or markers, no longer take seconds
  and gigabytes: stops and pattern tiles are made once a render, and a viewport clip is as large as the viewport.
- SVG: `feMorphology` with a large radius no longer takes time in proportion to the radius (a file under 2 KB took
  half a minute of CPU), with the same pixels.
- PDF: a JPEG 2000 image of 1 KB could take from seconds to minutes. Its progression order changes now go only over
  what has precincts and has not been read, and resolutions without a precinct count against the same allowance as
  precincts and code-blocks (65,536 plus 8 for every byte of the image).
- A cancelled context now stops the decoding of an animation, a multi-page TIFF or an icon between frames.

### Changed

- JPEG: progressive scans that only end bands, and refinement scans over sparse blocks, decode several times faster,
  with the same pixels.
- Requires onepdf 1.0.3.

## [1.2.0] - 2026-12-24

### Added

- **SVG: `Document.ApplyFilter`.** Runs a filter element of a document over a picture from elsewhere, as the
  `filter` property's `url()` form does for HTML content, with `WithFilterScale`, `WithFilterBox` and
  `WithFilterOrigin`, `WithFilterRegion`; the `Context` twin stops when its context is done. `WithFilterOrigin` names
  where the filtered element's user space origin lies in the picture, so `userSpaceOnUse` regions land on it.
- **SVG: `shape()` in `clip-path`** (CSS Shapes 1 section 3.1.1): `from`, `move`, `line`, `hline`, `vline`, `curve`,
  `smooth`, `arc` and `close`, with `to` and `by` coordinates, positions and relative control points.
- **SVG: `stroke-linejoin: miter-clip`** cuts a miter past the limit at half the limit times the width from the vertex
  instead of bevelling it (SVG 2 section 13.5).
- **SVG: `mask-image`.** Gradient (linear, radial, conic and repeating), `data:` picture and mask-element layers, with
  `mask-mode`, `mask-composite`, `mask-size`, `mask-position`, `mask-repeat`, `mask-origin` and `mask-clip` on SVG
  elements (CSS Masking 1 section 7).
- **SVG: the `translate`, `rotate` and `scale` properties,** applied before `transform` and resolved against the
  `transform-box` (the nearest viewport by default), so percentages in `translate` are right.

### Changed

- **Drawing: translucent fills over opaque 8-bit pixels round per layer.** A translucent colour that fully covers an
  opaque NRGBA8 pixel composites as 8-bit premultiplied source-over (source and attenuated backdrop each rounded to a
  byte), so stacked translucent layers, such as overlapping box shadows, land on the bytes browsers paint. Edge pixels
  and other formats are unchanged.
- **SVG: `baseline-shift: top`, `center` and `bottom`** align a `tspan`'s box with the text element's line box (CSS
  Inline 3), instead of being ignored. No new exported identifiers.

- **Drawing: `Pixmap.FillPath` allocates nothing in steady state** for small shapes: the options, the job, the
  flattened outline and the rasteriser are kept between calls (1,000 small fills: 143,016 B and 704 allocations
  became 0). A fill that uses the pixel-centre test no longer allocates its crossing buffer either.

- **Drawing: large fills allocate nothing either.** A shape painted by several goroutines no longer allocates per
  fill: the helper goroutines are kept and the band work is passed to them as a reused value (300 large circles:
  120,053 B and 2,653 allocations became 0).

### Fixed

- **SVG: a `display: contents` element declares no text decoration.** Its `text-decoration` reached the text inside it
  as if it were a box (and replaced the decoration of the `text` element); decorations now pass over it, as they
  travel down the box tree (CSS Text Decoration 3, section 2).
- **Strokes join on the exact tangents of curves.** A line join after a quadratic, cubic or arc segment takes the
  direction of the curve at its end instead of the direction of the last flattened chord, so a miter's angle, its limit
  and the ends of bevel and round joins are those of the path itself (SVG 2 section 13.5). Open figures, closed
  figures, dashes and reversed sides use them alike; straight segments are unchanged.
- **SVG: the exact blur kernel is computed and summed in double precision** and normalised before it is applied, so
  a flat area keeps its value and the taps are the correctly rounded Gaussian (it was single precision, one level
  off in places).
- **SVG: a document with no width, height or viewBox and nothing to measure** (only filters or gradients, say) parses
  at the 300 x 150 default of a replaced element instead of failing with "the document has no size".
- **SVG: `ApplyFilter` blurs as CSS `blur()` does.** A picture filtered through `feGaussianBlur` or a blur function is
  convolved with the exact Gaussian up to a deviation of 6 pixels and three box blurs beyond it, so it matches a page's
  `blur()` with the same deviation (it used box blurs from 2 and came out up to 23 levels away). Documents drawn by
  `Render` keep the change-over at 2.
- **SVG: tainted filter inputs.** An `feFlood` with `currentcolor` taints its result and everything made from it;
  an `feDisplacementMap` whose map is tainted passes its input through (Filter Effects 1 sections 15.1 and 15.2).
- **SVG: `feConvolveMatrix` with `divisor="0"`** uses the default divisor instead of producing nothing
  (Filter Effects 1 section 9.9).

### Known issues

- A page of a scanned PDF can lose rows when its image is Group 3 fax data with byte-aligned rows and no end-of-line codes,
  and a row starts with 1,792 or more white pixels. Earlier versions do the same. The fault is in onepdf up to 1.0.3; a
  later onepdf release will fix it, and updating that module will be enough.

## [1.1.0] - 2026-12-09

### Added

- **SVG: CSS geometry properties.** `x`, `y`, `rx`, `ry`, `r`, `cx`, `cy`, and `width`/`height` on rect, image
  and the outermost svg, set from `style` or a style sheet. They override the attributes (SVG 2 chapter 7, CSS Cascade).
- **SVG: `clip-path` with CSS shapes and boxes.** `inset()`, `circle()`, `ellipse()`, `polygon()`, `path()`, `rect()`
  and `xywh()` work on shapes and containers, alone or with a reference box (`fill-box`, `stroke-box`, `view-box` and
  the CSS boxes). The default box is the stroke box (CSS Masking 1 section 5.1).

### Fixed

- **SVG: filters on elements that are not rendered.** A filter on a rect, circle or ellipse with a zero size, a path
  with no segments, an empty polygon or polyline, or an image with a zero side now draws nothing (SVG 2 section 11.2,
  Filter Effects 1 section 4.1).

### Changed

- **Documentation.** The install steps run `go mod tidy` after `go get`, and the README describes the conformance
  suite and the dependencies plainly (as in 1.0.1, which changed only documentation).

## [1.0.1] - 2026-12-06

Documentation only: install steps and wording in the README and changelog.

## [1.0.0] - 2026-12-05

The first release. No cgo and no third-party dependencies: it depends only on the Go standard library and Recursive AI's own
pure-Go modules (`onefont` v1.2.0, `onepdf` v1.0.1 and `onepdf/fonts` v1.0.1), with no cgo, and builds from the
module proxy with no workspace.

### Added

- **Pixel model.** `Pixmap`, a rectangle of interleaved samples in one `PixelFormat`: gray, RGB, CMYK, Lab and
  indexed colour; 8-bit, 16-bit, half-float and 32-bit float samples; no, straight or premultiplied alpha. It
  implements `image.Image` and `draw.Image`; `FromImage` shares the samples of the standard types. `Image` holds
  frames with delays, a loop count and metadata (ICC profile, Exif, XMP, text), carried through decode and encode.
- **Formats.** Decoders and encoders, all written for this library, for PNG and APNG (every colour type and depth,
  Adam7, palette quantizer, compression levels and filters), JPEG (baseline, progressive, arithmetic-coded, 12-bit,
  CMYK and YCCK, restart markers, decoding at reduced size, optimised Huffman tables), GIF (animation, disposal,
  transparency, Wu and octree quantizers, sixteen dithers), WebP (lossy, lossless, alpha, animation), BMP, ICO and
  CUR, and TIFF (classic and BigTIFF, strips and tiles, none, LZW, Deflate, PackBits, JPEG and CCITT fax
  compression, predictors, 1 to 32-bit samples, multi-page). Our own deflate, inflate, LZW, Huffman and arithmetic
  coders sit underneath them.
- **API in two layers.** The happy path is `Decode`, `Identify`, `Open`, `Thumbnail`, `Convert` and the `Encode…`
  functions on `io.Reader` and `io.Writer`, with `Context` twins. Below it, a format registry (`RegisterFormat`)
  with decoders and encoders that take region, scale and render-size hints, limits and parallelism; frames and
  layers as iterators; immutable operation values with names and parameters (`Op`, `Apply`, `Describe`). Errors
  are values matching `ErrFormat`, `ErrLimit`, `ErrUnsupported` and `ErrOperation`.
- **Colour management.** ICC v2 and v4 profiles (matrix/TRC, gray, and lut8, lut16, lutAToB and lutBToA tables),
  the four rendering intents, black point compensation, a reusable cached `ColorTransform`, built-in sRGB,
  Display P3, Adobe RGB-compatible, ProPhoto, Rec. 2020, gray and generic CMYK profiles.
- **Operations.** Resize with seven filters and fit modes, crop, pad, trim, rotate, flip, orientation, affine
  and perspective transforms; tone (levels, curves, gamma, exposure, hue and saturation, channel mixer, colour
  matrices, grayscale, posterize, threshold); Gaussian, box, median, sharpen, convolution, edge detection and
  other filters and effects; dithering and quantizers; histogram, statistics and equalisation; boolean path
  operations.
- **Drawing and compositing.** Paths, strokes with caps, joins and dashes, solid, gradient, pattern and image
  brushes, 24 blend modes and the Porter-Duff operators, clipping.
- **`oneimage/layers`.** Layered documents with pixel, group, fill and adjustment layers, masks, clipping and layer
  styles, rendered on demand tile by tile.
- **`oneimage/svg`.** An SVG renderer with a bounded XML parser and CSS subset, paint servers, clips, masks, markers,
  filters and text, drawing at any size and region; nothing outside the document is opened.
- **`oneimage/text`.** Rich text on onefont: OpenType shaping, bidi, line breaking, fallback, decorations, text on
  a path, vertical layout, hinting and colour glyphs.
- **`oneimage/psd`.** Photoshop PSD and PSB reading and writing: merged image, layers, masks, layer styles, fill and
  adjustment layers.
- **`oneimage/metafile`.** EMF, EMF+ and WMF: a drawing-command stream and a raster renderer.
- **`oneimage/pdf`.** PDF pages drawn as rasters on onepdf: paths, text, images with JPEG, JPEG 2000 and JBIG2
  decoders of our own, shadings, patterns, transparency groups, soft masks, blend modes, annotations and forms;
  registered as the `pdf` format.
- **`oneimage/web`.** A `net/http` middleware that serves resized and converted images from URL commands, with
  HMAC-signed URLs, presets, source limits and a disk cache with ETag and single-flight processing.
- **`oneimage/stdreg`.** A blank import that makes the standard library's `image.Decode` read every format.
- **Safety.** Limits on pixels, dimensions, frames, metadata, expansion ratio and allocation, checked before
  allocating and settable per call; explicit stacks instead of recursion; no `unsafe`, no `net` or `os/exec`
  outside `oneimage/web`, no file access. Fuzz targets for every decoder and parser.
- **Determinism.** Identical input and options give identical pixels and encoded bytes at any parallelism.
- **Conformance and benchmarks.** The library passes an internal conformance suite as recorded in the README, and
  `bench/` holds the speed rows against the standard library, golang.org/x/image, disintegration/imaging and the
  other Go libraries, with the C# library as the floor where no Go library does the task.
