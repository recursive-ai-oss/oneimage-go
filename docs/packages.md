# Packages

| Package | What it does |
|---|---|
| `oneimage` | The pixel model (8-bit, 16-bit and float samples; gray, RGB, CMYK, Lab, indexed; straight or premultiplied alpha), the format registry, PNG and APNG, JPEG, GIF, WebP (lossy, lossless, animated), BMP, ICO and CUR, TIFF (classic and BigTIFF); metadata (ICC, Exif, XMP) carried through decode and encode; ICC v2 and v4 colour management; resize, crop, rotate, affine and perspective transforms, tone, filters, effects, dithering and quantizers; drawing with paths, strokes, brushes and blend modes; compositing |
| `oneimage/layers` | Layered documents: pixel, group, fill and adjustment layers with masks, clipping, blend modes and layer styles, rendered tile by tile on demand |
| `oneimage/svg` | SVG: shapes, paths, gradients, patterns, clips, masks, markers, filters, a CSS subset and text, rendered at any output size and for any region |
| `oneimage/text` | Rich text on onefont: shaping, bidi, line breaking, fallback, decorations, text on a path, colour glyphs |
| `oneimage/psd` | Photoshop PSD and PSB: merged image, layers, masks and layer styles, read and written |
| `oneimage/metafile` | Windows EMF, EMF+ and WMF: a command stream and a raster renderer |
| `oneimage/pdf` | PDF pages drawn as rasters on onepdf: vector art, text, images (with JPEG, JPEG 2000 and JBIG2 decoded here), shadings, patterns, transparency, forms |
| `oneimage/web` | A `net/http` middleware that serves resized and converted images from URL commands, with signed URLs, presets, limits and a disk cache with ETag and single-flight |
| `oneimage/stdreg` | A blank import that lets the standard library's `image.Decode` read every format above |
