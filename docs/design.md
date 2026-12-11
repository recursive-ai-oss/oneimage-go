# Design: layers, safety and determinism

## Two layers, one engine

The happy path is a few calls on `io.Reader` and `io.Writer`: `Decode`, `Identify`, `Thumbnail`, `Convert` and the
`Encode…` functions. Under it is the low layer: a registry of formats with decoders and encoders that take
configurations, region and scale hints, limits and contexts; frames, layers and records as iterators; and operations
as immutable values with names and parameters you can list and serialise. Decoded images implement `image.Image`,
and every encoder and operation accepts any `image.Image`, with fast paths for the standard types.

## Safe on hostile input

Files, SVG documents, fonts and PDFs are treated as untrusted. Dimensions, pixel counts, frame counts, metadata,
expansion ratios and total allocation are limited by defaults you can change, and checked before anything is
allocated; decompression bombs stop at their budget with an error. Parsers never recurse on input depth. The
library imports no `net` or `os/exec` (only `oneimage/web` serves HTTP) and opens no files: input and output are
readers and writers you hand it. Every decoder and parser has fuzz targets.

## Deterministic

The same bytes and options give the same pixels and the same encoded bytes, on any number of goroutines. Lossless
decoders are bit-exact; lossy decoders and float operations stay within one level at 8 bits.
