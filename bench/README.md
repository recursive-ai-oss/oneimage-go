# Benchmarks

Paired rows of oneimage against the fastest pure-Go competitor for each task,
and floor rows for tasks that have none. This is a separate module so that the
library itself keeps no dependencies besides its own family; it reaches the
library through a `replace` to the parent directory. The published numbers are
in [RESULTS.md](RESULTS.md).

Every row first checks that both sides produce the same result (identical
pixels for lossless formats, a bounded error for lossy ones) and only then
times them. Inputs are generated, not read: `corpus` builds photo-like, flat
user-interface, alpha, 16-bit, paletted and gray images, animations, an EMF
and the C# floor inputs from fixed seeds, and `go run ./cmd/corpus -out dir`
writes them to disk.

```sh
./run.sh 'PNG|JPEG' 6 1s out.txt      # regexp, repetitions, time per run, results file
python3 results.py out.txt            # the results table (-floors floors.json for floor rows)
benchstat -col /impl out.txt          # one column per implementation
```

Sub-benchmark names carry `impl=...`. `GOMAXPROCS` defaults to 8 in `run.sh`.
The encoders and many decoders and ops use several goroutines (their output
does not depend on the count), so compare at the core count you care about.
The standard library's JPEG decoder returns YCbCr without converting to RGB,
which oneimage's decoder always does; `impl=stdlib+rgba` adds that conversion.

## Competitors

| Task | Competitor (module in `go.mod`) |
|---|---|
| PNG, JPEG, GIF decode and encode, inflate, deflate | the standard library |
| BMP, TIFF, WebP decode | `golang.org/x/image` |
| WebP lossless encode | `github.com/HugoSmits86/nativewebp` |
| Resize, thumbnails, blur, flip, rotate, invert | `github.com/disintegration/imaging` (thumbnails also `x/image/draw`) |
| Fills, strokes, compositing | `github.com/fogleman/gg`, `x/image/vector`, `image/draw` |
| SVG render | `github.com/srwiley/oksvg` with `rasterx` |
| ICC conversion | `github.com/mandykoh/prism` (no ICC profile reader: the sRGB to Display P3 conversion is the one both can do) |
| PSD merged image | `github.com/oov/psd` (its decode keeps planar channels and does not interleave them, which flatters it) |
| Text layout and shaping | `github.com/go-text/typesetting` (HarfBuzz port and line wrapper) |
| Text layout without shaping | `golang.org/x/image/font` and `opentype`: informational rows, no bar |

## Floors

Some tasks have no pure-Go competitor: lossy WebP encode, CMYK to sRGB through
a LUT profile, metafile rendering and flattening ten 24 MP layers. For these
the floor is the published C# package (`RecursiveAI.OneImage` 1.11.2 and
`.Metafile`) doing the same task on the same machine through its public API:
`floors/run.sh <degree>` builds and runs `floors/csharp` (it needs the .NET SDK
and nuget.org) on the inputs `cmd/corpus` writes. C# parallelism per call
defaults to four threads; the floors are measured at degrees 4, 8 and 16 and
compared with oneimage at the same `GOMAXPROCS`. The layer row lives in the
library module: `go test -bench LayerFlatten10 ./layers`.

The library requires the onefont and onepdf modules, which are not published
yet, so every run goes through a Go workspace that holds both next to this
repository and the bench module: `run.sh` writes one from `ONEFONT_GO` and
`ONEPDF_GO` (or uses the `GOWORK` you set), and `floors/nodeenv.sh` sets the Go
environment for a remote run that has both checked out beside this repository.
