# oneimage-go

A pure-Go image library: PNG and APNG today, with the registry, pixel model and
limits that JPEG, GIF, WebP, BMP, ICO, TIFF, colour management, image
operations, SVG, text, PSD and metafile support plug into. No cgo, no
`unsafe`, no dependencies: the codecs and the deflate compression underneath
them are the library's own, and only the standard library's `image`,
`image/color`, `image/draw` and `io` types are used for interop.

```go
img, err := oneimage.Decode(r)              // any registered format
err = oneimage.EncodePNG(w, img, &oneimage.PNGOptions{Compression: 9})
info, err := oneimage.Identify(r)           // size, frames, metadata; no pixels
```

See the package documentation (`doc.go`) for the shape of the API: the format
registry, `Image`, `Frame`, `Pixmap` and `PixelFormat`, `Limits`, and the error
categories.

## Status

- PNG: every colour type and depth, Adam7, tRNS, colour chunks, text, Exif, XMP,
  ICC (carried, not applied), APNG; encoder with levels, filters, palette
  quantizer and APNG output.
- GIF: GIF87a and GIF89a, animation with disposal, transparency and loop count, interlace; encoder with global and local palettes, frame differencing, Wu and octree quantizers, fixed palettes, and sixteen dithers. BMP: 1 to 32 bits, RLE, bit fields, version 4 and 5 headers, top-down; encoder at 24 and 32 bits. ICO and CUR: bitmap and PNG entries, AND mask; encoder.
- TIFF: classic and BigTIFF, both byte orders, strips and tiles, chunky and planar, every page as a frame; none, LZW (both bit orders), Deflate, PackBits, JPEG and CCITT fax (modified Huffman, Group 3, Group 4) compression; predictors; 1 to 16-bit and 32-bit float samples; gray, RGB, palette and CMYK with associated or unassociated alpha; ICC, XMP and Exif; region decoding. Encoder: none, LZW, Deflate and PackBits, 8, 16 and 32-bit float, multi-page, BigTIFF.
- Safety: input is untrusted. Dimensions, pixel counts, frame counts, metadata
  and expansion are bounded by `Limits` and checked before allocating; decoders
  have fuzz targets.

## Licence

MIT OR Apache-2.0, (c) Recursive AI, LLC.
