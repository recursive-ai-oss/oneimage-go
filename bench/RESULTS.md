# Benchmark results

Speed bar: every row at or ahead of the fastest pure-Go competitor; rows with no pure-Go competitor at or under
the published C# package (`RecursiveAI.OneImage` 1.11.2) at the same degree of parallelism, judged at degrees 4
and 8 (degree 16 is shown for information). Ratio is oneimage time over the comparison's, medians: under 0.95
is **ahead**, 0.95 to 1.05 a **tie** (it passes), over 1.05 **BEHIND**.

**Behind in this run:**
- Ops/case=rotate90: 3.74 ms against imaging 3.41 ms (ratio 1.10)

## Machine and method

- AMD Ryzen 9 7950X3D, 16 cores / 32 threads, Linux; Go and .NET versions in the run records below;
  `RecursiveAI.OneImage` and `.Metafile` 1.11.2 from nuget.org.
- Competitors (`bench/go.mod`): the standard library; golang.org/x/image v0.24.0; github.com/disintegration/imaging v1.6.2;
  github.com/HugoSmits86/nativewebp v1.3.0; github.com/fogleman/gg v1.3.0; github.com/go-text/typesetting v0.3.5;
  github.com/mandykoh/prism v0.35.3; github.com/oov/psd; github.com/srwiley/oksvg.
- Every row first checks that both sides produce the same result (identical pixels for lossless work, a bounded
  error for lossy) and only then times them; a mismatch aborts the run.
- Paired rows: `go test -bench -benchtime 300ms -count 5` at GOMAXPROCS 8, median of the five. Floor rows: Go at
  GOMAXPROCS 4, 8 and 16 (`-count 5`; layer flatten 8 iterations x 3) against C# at degree 4, 8 and 16 (3 runs each)
  on the same machine in the same window. Timing runs reserve the whole machine.
- Raw outputs are in `results/`; this file is rebuilt from them by `results_md.py`.

## Floor rows: oneimage against C# at the same degree

| Row | GOMAXPROCS / C# degree | oneimage | B/op | C# 1.11.2 | ratio | verdict |
|---|---:|---:|---:|---:|---:|---|
| webp-lossy-400x300 | 4 | 3.43 ms | 1.10 MiB | 3.70 ms | 0.93 | ahead |
| webp-lossy-400x300 | 8 | 3.02 ms | 1.33 MiB | 3.80 ms | 0.79 | ahead |
| webp-lossy-400x300 | 16 | 2.98 ms | 1.70 MiB | 4.92 ms | 0.61 | information (ahead) |
| webp-lossy-2000x1500 | 4 | 64.14 ms | 21.69 MiB | 76.86 ms | 0.83 | ahead |
| webp-lossy-2000x1500 | 8 | 46.99 ms | 22.70 MiB | 54.62 ms | 0.86 | ahead |
| webp-lossy-2000x1500 | 16 | 35.88 ms | 24.52 MiB | 45.62 ms | 0.79 | information (ahead) |
| icc-cmyk | 4 | 13.40 ms | 12.00 MiB | 36.74 ms | 0.36 | ahead |
| icc-cmyk | 8 | 7.65 ms | 12.00 MiB | 18.18 ms | 0.42 | ahead |
| metafile | 4 | 9.65 ms | 10.04 MiB | 10.85 ms | 0.89 | ahead |
| metafile | 8 | 7.03 ms | 10.05 MiB | 7.35 ms | 0.96 | tie |
| layers10 | 4 | 52.77 ms | 94.11 MiB | 77.22 ms | 0.68 | ahead |
| layers10 | 8 | 36.39 ms | 94.40 MiB | 41.96 ms | 0.87 | ahead |
| layers10 | 16 | 32.41 ms | 94.96 MiB | 32.79 ms | 0.99 | information (tie) |

## Paired rows (GOMAXPROCS 8)

The comparison is the fastest competitor; rows with no pure-Go competitor use the C# floor at degree 8 from above.
The deflate rows use the parallel writer the library's encoders use on large data. `xfont` draws text with no
shaping or bidi and is shown for information. B/op and allocs/op are oneimage's, medians.

| Row | oneimage | B/op | allocs/op | compared with | time | ratio | verdict |
|---|---:|---:|---:|---|---:|---:|---|
| DrawFillPolygon | 0.88 ms | 54.1 KiB | 49 | gg | 8.00 ms | 0.11 | ahead |
| DrawFillCircles | 11.79 ms | 1.90 MiB | 8422 | gg | 21.42 ms | 0.55 | ahead |
| DrawStrokeDashed | 1.13 ms | 1.20 MiB | 6329 | gg | 1.39 ms | 0.81 | ahead |
| Composite | 10.51 ms | 91.56 MiB | 40 | stdlib | 14.57 ms | 0.72 | ahead |
| Deflate/data=mixed/level=1 | 19.96 ms | 28.18 MiB | 406 | stdlib | 25.97 ms | 0.77 | ahead |
| Deflate/data=mixed/level=6 | 20.60 ms | 27.91 MiB | 398 | stdlib | 102.67 ms | 0.20 | ahead |
| Deflate/data=mixed/level=9 | 20.55 ms | 28.30 MiB | 410 | stdlib | 103.61 ms | 0.20 | ahead |
| Deflate/data=filtered/level=1 | 11.21 ms | 17.84 MiB | 365 | stdlib | 51.57 ms | 0.22 | ahead |
| Deflate/data=filtered/level=6 | 49.07 ms | 17.92 MiB | 376 | stdlib | 362.85 ms | 0.14 | ahead |
| Deflate/data=filtered/level=9 | 53.15 ms | 17.71 MiB | 369 | stdlib | 365.85 ms | 0.15 | ahead |
| Inflate/data=mixed | 32.31 ms | 3.1 KiB | 1 | stdlib | 39.21 ms | 0.82 | ahead |
| Inflate/data=filtered | 20.62 ms | 0.8 KiB | 1 | stdlib | 33.29 ms | 0.62 | ahead |
| GIFDecode | 4.91 ms | 13.62 MiB | 193 | stdlib | 8.87 ms | 0.55 | ahead |
| GIFEncode | 8.86 ms | 23.62 MiB | 3556 | stdlib | 12.72 ms | 0.70 | ahead |
| ICCConvert | 2.20 ms | 4.00 MiB | 13 | prism | 10.45 ms | 0.21 | ahead |
| ICCCMYK | 7.65 ms | 12.00 MiB | 13 | C# 1.11.2, degree 8 | 18.18 ms | 0.42 | ahead |
| JPEGDecode/img=3mp-420 | 14.34 ms | 13.93 MiB | 271 | stdlib | 22.05 ms | 0.65 | ahead |
| JPEGDecode/img=3mp-420ri | 4.68 ms | 13.68 MiB | 81 | stdlib | 22.46 ms | 0.21 | ahead |
| JPEGDecode/img=3mp-444 | 17.78 ms | 18.44 MiB | 464 | stdlib | 38.46 ms | 0.46 | ahead |
| JPEGDecode/img=24mp-420 | 100.37 ms | 107.30 MiB | 618 | stdlib | 173.78 ms | 0.58 | ahead |
| JPEGDecode/img=24mp-420ri | 35.35 ms | 103.49 MiB | 81 | stdlib | 171.50 ms | 0.21 | ahead |
| JPEGDecode/img=24mp-444 | 147.74 ms | 142.49 MiB | 1130 | stdlib | 295.74 ms | 0.50 | ahead |
| JPEGEncode/img=3mp-420 | 9.36 ms | 24.72 MiB | 313 | stdlib | 43.78 ms | 0.21 | ahead |
| JPEGEncode/img=3mp-420-opt | 11.41 ms | 24.64 MiB | 338 | none | - | - | absolute figure (no competitor, no floor) |
| JPEGEncode/img=3mp-444 | 14.56 ms | 39.21 MiB | 328 | none | - | - | absolute figure (no competitor, no floor) |
| JPEGEncode/img=24mp-420 | 69.58 ms | 187.16 MiB | 377 | stdlib | 338.51 ms | 0.21 | ahead |
| JPEGEncode/img=24mp-420-opt | 75.15 ms | 187.40 MiB | 404 | none | - | - | absolute figure (no competitor, no floor) |
| JPEGEncode/img=24mp-444 | 102.85 ms | 300.17 MiB | 395 | none | - | - | absolute figure (no competitor, no floor) |
| MetafileRender | 7.03 ms | 10.04 MiB | 37281 | C# 1.11.2, degree 8 | 7.35 ms | 0.96 | tie |
| Ops/case=blur4 | 38.17 ms | 39.96 MiB | 57 | imaging | 45.86 ms | 0.83 | ahead |
| Ops/case=rotate90 | 3.74 ms | 16.00 MiB | 15 | imaging | 3.41 ms | 1.10 | BEHIND |
| Ops/case=fliph | 2.17 ms | 16.00 MiB | 15 | imaging | 2.32 ms | 0.94 | ahead |
| Ops/case=invert | 2.09 ms | 16.00 MiB | 43 | imaging | 2.43 ms | 0.86 | ahead |
| PNGDecode/img=photo | 28.54 ms | 9.70 MiB | 44 | stdlib | 54.29 ms | 0.53 | ahead |
| PNGDecode/img=ui | 9.25 ms | 6.63 MiB | 37 | stdlib | 12.74 ms | 0.73 | ahead |
| PNGDecode/img=alpha | 9.73 ms | 3.69 MiB | 43 | stdlib | 17.11 ms | 0.57 | ahead |
| PNGDecode/img=deep | 21.38 ms | 5.20 MiB | 43 | stdlib | 46.60 ms | 0.46 | ahead |
| PNGDecode/img=palette | 2.18 ms | 2.92 MiB | 38 | stdlib | 2.39 ms | 0.91 | ahead |
| PNGDecode/img=gray | 12.45 ms | 3.68 MiB | 44 | stdlib | 23.64 ms | 0.53 | ahead |
| PNGEncode/img=photo | 119.76 ms | 42.55 MiB | 914 | stdlib | 439.34 ms | 0.27 | ahead |
| PNGEncode/img=ui | 10.17 ms | 10.03 MiB | 573 | stdlib | 43.08 ms | 0.24 | ahead |
| PNGEncode/img=alpha | 23.16 ms | 7.51 MiB | 266 | stdlib | 159.57 ms | 0.15 | ahead |
| PNGEncode/img=deep | 34.22 ms | 30.13 MiB | 461 | stdlib | 141.44 ms | 0.24 | ahead |
| PNGEncode/img=palette | 25.24 ms | 7.45 MiB | 377 | stdlib | 36.15 ms | 0.70 | ahead |
| PNGEncode/img=gray | 16.88 ms | 7.32 MiB | 247 | stdlib | 126.95 ms | 0.13 | ahead |
| PSDMerged | 3.53 ms | 23.05 MiB | 36 | oovpsd | 4.18 ms | 0.84 | ahead |
| Resize | 18.90 ms | 2.75 MiB | 238 | imaging | 41.23 ms | 0.46 | ahead |
| SVGRender/case=icon | 0.04 ms | 31.4 KiB | 122 | oksvg | 0.04 ms | 0.93 | ahead |
| SVGRender/case=scene | 6.26 ms | 22.88 MiB | 68096 | oksvg | 46.80 ms | 0.13 | ahead |
| TextWrapShaped | 3.42 ms | 2.99 MiB | 52 | gotext | 3.91 ms | 0.87 | ahead |
| TextWrap | 3.54 ms | 3.00 MiB | 53 | xfont (no shaping) | 0.64 ms | 5.54 | information |
| TextDraw | 2.84 ms | 4.96 MiB | 152 | xfont (no shaping) | 1.01 ms | 2.82 | information |
| Thumbnail/case=3mp | 13.18 ms | 2.72 MiB | 467 | imaging | 31.89 ms | 0.41 | ahead |
| Thumbnail/case=24mp | 70.91 ms | 8.82 MiB | 828 | imaging | 221.74 ms | 0.32 | ahead |
| WebPEncodeLossless/case=photo | 261.18 ms | 491.00 MiB | 1713 | nativewebp | 465.45 ms | 0.56 | ahead |
| WebPEncodeLossless/case=ui | 111.22 ms | 94.50 MiB | 1502 | nativewebp | 317.36 ms | 0.35 | ahead |
| WebPEncodeLossless/case=alpha | 106.70 ms | 205.70 MiB | 1518 | nativewebp | 188.67 ms | 0.57 | ahead |
| WebPEncodeLossy/case=400x300 | 3.02 ms | 1.33 MiB | 284 | C# 1.11.2, degree 8 | 3.80 ms | 0.79 | ahead |
| WebPEncodeLossy/case=2000x1500 | 46.99 ms | 22.70 MiB | 420 | C# 1.11.2, degree 8 | 54.62 ms | 0.86 | ahead |
| BMPDecode | 3.73 ms | 9.00 MiB | 9 | ximage | 4.02 ms | 0.93 | ahead |
| BMPEncode | 2.66 ms | 1.24 MiB | 128 | ximage | 4.03 ms | 0.66 | ahead |
| TIFFDecode/comp=none | 1.37 ms | 12.27 MiB | 52 | ximage | 2.49 ms | 0.55 | ahead |
| TIFFDecode/comp=lzw | 7.88 ms | 12.77 MiB | 60 | ximage | 65.09 ms | 0.12 | ahead |
| TIFFDecode/comp=deflate | 6.96 ms | 14.09 MiB | 121 | ximage | 64.53 ms | 0.11 | ahead |
| TIFFDecode/comp=packbits | 1.36 ms | 12.76 MiB | 59 | ximage | 8.20 ms | 0.17 | ahead |
| TIFFEncode/comp=none | 0.31 ms | 62.4 KiB | 34 | ximage | 0.47 ms | 0.67 | ahead |
| TIFFEncode/comp=deflate | 69.13 ms | 44.62 MiB | 652 | ximage | 167.52 ms | 0.41 | ahead |
| TIFFEncode/comp=lzw | 15.62 ms | 35.57 MiB | 459 | none | - | - | absolute figure (no competitor, no floor) |
| WebPDecode/img=lossless-photo | 59.76 ms | 21.07 MiB | 110 | ximage | 80.20 ms | 0.75 | ahead |
| WebPDecode/img=lossless-ui | 15.49 ms | 13.92 MiB | 117 | ximage | 19.53 ms | 0.79 | ahead |
| WebPDecode/img=lossy-photo | 27.50 ms | 34.65 MiB | 119 | ximage | 34.63 ms | 0.79 | ahead |

## Run records


`main.txt` (paired group):

    # 2026-12-03T08:40:39Z go version go1.26.8 linux/amd64 cpu: AMD Ryzen 9 7950X3D 16-Core Processor threads: 32
    # load before: 2.87 3.26 4.71
    # load after: 6.85 5.05 5.05

`rerun-main.txt` (paired group):

    # 2026-12-03T10:38:59Z go version go1.26.8 linux/amd64 cpu: AMD Ryzen 9 7950X3D 16-Core Processor threads: 32
    # load before: 4.94 5.64 7.58
    # load after: 6.17 5.89 7.63

`floors.txt` (floors group):

    # 2026-12-03T08:45:52Z go version go1.26.8 linux/amd64 cpu: AMD Ryzen 9 7950X3D 16-Core Processor threads: 32
    # load before: 5.95 4.92 5.01
    # GOMAXPROCS=4 load: 5.95 4.92 5.01
    # GOMAXPROCS=8 load: 5.81 4.94 5.02
    # GOMAXPROCS=16 load: 6.08 5.02 5.04
    # C# degree 4 load: 7.47 5.35 5.15
    # degree 4, 32 logical cores, .NET 10.0.14
    # degree 4, 32 logical cores, .NET 10.0.14
    # degree 4, 32 logical cores, .NET 10.0.14
    # C# degree 8 load: 6.11 5.25 5.12
    # degree 8, 32 logical cores, .NET 10.0.14
    # degree 8, 32 logical cores, .NET 10.0.14
    # degree 8, 32 logical cores, .NET 10.0.14
    # C# degree 16 load: 7.69 5.72 5.28
    # degree 16, 32 logical cores, .NET 10.0.14
    # degree 16, 32 logical cores, .NET 10.0.14
    # degree 16, 32 logical cores, .NET 10.0.14
    # load after: 7.35 5.83 5.33

`rerun-floors.txt` (floors group):

    # 2026-12-03T10:39:18Z go version go1.26.8 linux/amd64 cpu: AMD Ryzen 9 7950X3D 16-Core Processor threads: 32
    # load before: 6.17 5.89 7.63
    # GOMAXPROCS=4 load: 6.17 5.89 7.63
    # GOMAXPROCS=8 load: 6.39 5.94 7.64
    # C# degree 4 load: 6.68 6.01 7.65
    # degree 4, 32 logical cores, .NET 10.0.14
    # degree 4, 32 logical cores, .NET 10.0.14
    # degree 4, 32 logical cores, .NET 10.0.14
    # C# degree 8 load: 7.75 6.30 7.70
    # degree 8, 32 logical cores, .NET 10.0.14
    # degree 8, 32 logical cores, .NET 10.0.14
    # degree 8, 32 logical cores, .NET 10.0.14
    # load after: 8.41 6.51 7.75
Measured again in a later run (the later figures are the ones above): paired rows Ops/case=rotate90, WebPDecode/img=lossless-photo, WebPDecode/img=lossless-ui; floor rows icc-cmyk at degree 4, icc-cmyk at degree 8, metafile at degree 4, metafile at degree 8.
All other rows are from the first full run, which was made before those changes.

