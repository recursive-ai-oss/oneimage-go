# Benchmark results

Speed bar: every row at or ahead of the fastest pure-Go competitor; rows with no pure-Go competitor at or under
the published C# package (`RecursiveAI.OneImage` 1.11.2) at the same degree of parallelism, judged at degrees 4
and 8 (degree 16 is shown for information). Ratio is oneimage time over the comparison's, medians: under 0.95
is **ahead**, 0.95 to 1.05 a **tie** (it passes), over 1.05 **BEHIND**.

**Every row is ahead or tied** in this run.

## Machine and method

- AMD Ryzen 9 7950X3D, 16 cores / 32 threads, Linux; Go and .NET versions in the run records below;
  `RecursiveAI.OneImage` and `.Metafile` 1.11.2 from nuget.org.
- Competitors (`bench/go.mod`): the standard library; golang.org/x/image v0.24.0; github.com/disintegration/imaging v1.6.2;
  github.com/HugoSmits86/nativewebp v1.3.0; github.com/fogleman/gg v1.3.0; github.com/go-text/typesetting v0.3.5;
  github.com/mandykoh/prism v0.35.3; github.com/oov/psd; github.com/srwiley/oksvg.
  The PDF rows are in their own module, `bench/pdf` (the competitor needs Go 1.26): github.com/richardwilkes/pdfview v0.5.0.
  pdfview renders a page on one thread, while oneimage uses up to 8 workers per page (queued shapes are painted in
  parallel bands; the pixels do not depend on the count). The PDF rows are judged at GOMAXPROCS 8 as the other
  paired rows are; oneimage at GOMAXPROCS=1 is shown beside them as information.
- Every row first checks that both sides produce the same result (identical pixels for lossless work, a bounded
  error for lossy) and only then times them; a mismatch aborts the run.
- Paired rows: `go test -bench -benchtime 300ms -count 5` at GOMAXPROCS 8, median of the five. Floor rows: Go at
  GOMAXPROCS 4 and 8 (`-count 5`; layer flatten 8 iterations x 3) against C# at degree 4 and 8 (3 runs each)
  on the same machine in the same window. Timing runs reserve the whole machine.
- A group starts only once the one-minute load average is 2 or less (the script waits for it); the loads before,
  during and after each group are in the run records below. Other work of ours is not run during a group.
- Raw outputs are in `results/`; this file is rebuilt from them by `results_md.py`.

## Floor rows: oneimage against C# at the same degree

| Row | GOMAXPROCS / C# degree | oneimage | B/op | C# 1.11.2 | ratio | verdict |
|---|---:|---:|---:|---:|---:|---|
| webp-lossy-400x300 | 4 | 3.14 ms | 1.10 MiB | 3.43 ms | 0.92 | ahead |
| webp-lossy-400x300 | 8 | 2.69 ms | 1.33 MiB | 4.76 ms | 0.57 | ahead |
| webp-lossy-2000x1500 | 4 | 58.66 ms | 21.69 MiB | 72.33 ms | 0.81 | ahead |
| webp-lossy-2000x1500 | 8 | 39.43 ms | 22.70 MiB | 49.10 ms | 0.80 | ahead |
| icc-cmyk | 4 | 12.64 ms | 12.00 MiB | 34.17 ms | 0.37 | ahead |
| icc-cmyk | 8 | 7.10 ms | 12.00 MiB | 17.81 ms | 0.40 | ahead |
| metafile | 4 | 8.86 ms | 9.94 MiB | 8.99 ms | 0.99 | tie |
| metafile | 8 | 5.99 ms | 9.91 MiB | 6.95 ms | 0.86 | ahead |
| layers10 | 4 | 53.32 ms | 94.11 MiB | 74.63 ms | 0.71 | ahead |
| layers10 | 8 | 34.61 ms | 94.40 MiB | 40.85 ms | 0.85 | ahead |
| pdf-vector | 4 | 50.30 ms | 89.71 MiB | 34.63 ms | 1.45 | information (behind) |
| pdf-vector | 8 | 49.98 ms | 90.04 MiB | 24.85 ms | 2.01 | information (behind) |
| pdf-vector | 16 | 50.74 ms | 89.77 MiB | 18.90 ms | 2.68 | information (behind) |
| pdf-text | 4 | 14.47 ms | 54.29 MiB | 29.47 ms | 0.49 | information (ahead) |
| pdf-text | 8 | 13.99 ms | 54.41 MiB | 20.56 ms | 0.68 | information (ahead) |
| pdf-text | 16 | 15.03 ms | 54.38 MiB | 15.21 ms | 0.99 | information (tie) |
| pdf-image | 4 | 78.11 ms | 105.71 MiB | 175.06 ms | 0.45 | information (ahead) |
| pdf-image | 8 | 76.66 ms | 105.98 MiB | 99.70 ms | 0.77 | information (ahead) |
| pdf-image | 16 | 76.54 ms | 105.71 MiB | 98.49 ms | 0.78 | information (ahead) |

## Paired rows (GOMAXPROCS 8)

The comparison is the fastest competitor; rows with no pure-Go competitor use the C# floor at degree 8 from above.
The deflate rows use the parallel writer the library's encoders use on large data. `xfont` draws text with no
shaping or bidi and is shown for information. B/op and allocs/op are oneimage's, medians.

| Row | oneimage | B/op | allocs/op | compared with | time | ratio | verdict |
|---|---:|---:|---:|---|---:|---:|---|
| DrawFillPolygon | 0.76 ms | 67.2 KiB | 20 | gg | 7.68 ms | 0.10 | ahead |
| DrawFillCircles | 10.06 ms | 1.96 MiB | 6194 | gg | 19.67 ms | 0.51 | ahead |
| DrawStrokeDashed | 0.92 ms | 1.20 MiB | 6319 | gg | 1.31 ms | 0.70 | ahead |
| Composite | 10.09 ms | 91.56 MiB | 40 | stdlib | 14.72 ms | 0.69 | ahead |
| Deflate/data=mixed/level=1 | 17.28 ms | 28.06 MiB | 406 | stdlib | 24.68 ms | 0.70 | ahead |
| Deflate/data=mixed/level=6 | 18.96 ms | 28.04 MiB | 404 | stdlib | 101.12 ms | 0.19 | ahead |
| Deflate/data=mixed/level=9 | 19.02 ms | 28.13 MiB | 406 | stdlib | 101.72 ms | 0.19 | ahead |
| Deflate/data=filtered/level=1 | 10.25 ms | 17.95 MiB | 369 | stdlib | 49.68 ms | 0.21 | ahead |
| Deflate/data=filtered/level=6 | 46.57 ms | 17.92 MiB | 376 | stdlib | 354.94 ms | 0.13 | ahead |
| Deflate/data=filtered/level=9 | 48.26 ms | 17.71 MiB | 369 | stdlib | 353.66 ms | 0.14 | ahead |
| Inflate/data=mixed | 31.39 ms | 3.1 KiB | 1 | stdlib | 37.56 ms | 0.84 | ahead |
| Inflate/data=filtered | 19.70 ms | 0.7 KiB | 1 | stdlib | 32.51 ms | 0.61 | ahead |
| GIFDecode | 4.56 ms | 13.62 MiB | 193 | stdlib | 8.68 ms | 0.53 | ahead |
| GIFEncode | 8.50 ms | 23.62 MiB | 3556 | stdlib | 12.60 ms | 0.68 | ahead |
| ICCConvert | 2.12 ms | 4.00 MiB | 14 | prism | 9.54 ms | 0.22 | ahead |
| ICCCMYK | 7.10 ms | 12.00 MiB | 14 | C# 1.11.2, degree 8 | 17.81 ms | 0.40 | ahead |
| JPEGDecode/img=3mp-420 | 12.67 ms | 13.91 MiB | 270 | stdlib | 21.66 ms | 0.58 | ahead |
| JPEGDecode/img=3mp-420ri | 4.80 ms | 13.68 MiB | 81 | stdlib | 21.35 ms | 0.22 | ahead |
| JPEGDecode/img=3mp-444 | 16.03 ms | 18.47 MiB | 465 | stdlib | 37.95 ms | 0.42 | ahead |
| JPEGDecode/img=24mp-420 | 89.54 ms | 107.30 MiB | 617 | stdlib | 168.14 ms | 0.53 | ahead |
| JPEGDecode/img=24mp-420ri | 35.21 ms | 103.49 MiB | 81 | stdlib | 160.94 ms | 0.22 | ahead |
| JPEGDecode/img=24mp-444 | 122.09 ms | 142.49 MiB | 1130 | stdlib | 281.84 ms | 0.43 | ahead |
| JPEGEncode/img=3mp-420 | 8.56 ms | 24.72 MiB | 313 | stdlib | 41.80 ms | 0.20 | ahead |
| JPEGEncode/img=3mp-420-opt | 9.75 ms | 24.64 MiB | 338 | none | - | - | absolute figure (no competitor, no floor) |
| JPEGEncode/img=3mp-444 | 13.44 ms | 39.20 MiB | 328 | none | - | - | absolute figure (no competitor, no floor) |
| JPEGEncode/img=24mp-420 | 68.41 ms | 187.16 MiB | 377 | stdlib | 322.02 ms | 0.21 | ahead |
| JPEGEncode/img=24mp-420-opt | 72.72 ms | 187.32 MiB | 404 | none | - | - | absolute figure (no competitor, no floor) |
| JPEGEncode/img=24mp-444 | 101.06 ms | 299.97 MiB | 396 | none | - | - | absolute figure (no competitor, no floor) |
| MetafileRender | 5.99 ms | 9.91 MiB | 33647 | C# 1.11.2, degree 8 | 6.95 ms | 0.86 | ahead |
| Ops/case=blur4 | 39.36 ms | 39.96 MiB | 57 | imaging | 40.12 ms | 0.98 | tie |
| Ops/case=rotate90 | 2.05 ms | 16.00 MiB | 15 | imaging | 3.10 ms | 0.66 | ahead |
| Ops/case=fliph | 1.89 ms | 16.00 MiB | 15 | imaging | 2.18 ms | 0.87 | ahead |
| Ops/case=invert | 2.07 ms | 16.00 MiB | 43 | imaging | 2.22 ms | 0.93 | ahead |
| PNGDecode/img=photo | 27.35 ms | 9.70 MiB | 44 | stdlib | 53.44 ms | 0.51 | ahead |
| PNGDecode/img=ui | 8.81 ms | 6.63 MiB | 37 | stdlib | 11.71 ms | 0.75 | ahead |
| PNGDecode/img=alpha | 9.45 ms | 3.69 MiB | 43 | stdlib | 16.51 ms | 0.57 | ahead |
| PNGDecode/img=deep | 20.54 ms | 5.20 MiB | 43 | stdlib | 44.74 ms | 0.46 | ahead |
| PNGDecode/img=palette | 2.03 ms | 2.92 MiB | 38 | stdlib | 2.28 ms | 0.89 | ahead |
| PNGDecode/img=gray | 12.09 ms | 3.68 MiB | 44 | stdlib | 22.99 ms | 0.53 | ahead |
| PNGEncode/img=photo | 114.52 ms | 42.55 MiB | 913 | stdlib | 422.65 ms | 0.27 | ahead |
| PNGEncode/img=ui | 10.69 ms | 10.03 MiB | 573 | stdlib | 41.23 ms | 0.26 | ahead |
| PNGEncode/img=alpha | 22.72 ms | 7.56 MiB | 269 | stdlib | 155.31 ms | 0.15 | ahead |
| PNGEncode/img=deep | 32.70 ms | 30.16 MiB | 466 | stdlib | 137.03 ms | 0.24 | ahead |
| PNGEncode/img=palette | 23.05 ms | 7.51 MiB | 378 | stdlib | 34.91 ms | 0.66 | ahead |
| PNGEncode/img=gray | 16.21 ms | 7.32 MiB | 247 | stdlib | 123.79 ms | 0.13 | ahead |
| PSDMerged | 3.04 ms | 23.05 MiB | 36 | oovpsd | 4.49 ms | 0.68 | ahead |
| Resize | 19.49 ms | 2.75 MiB | 238 | imaging | 39.10 ms | 0.50 | ahead |
| SVGRender/case=icon | 0.04 ms | 31.5 KiB | 122 | oksvg | 0.04 ms | 0.95 | ahead |
| SVGRender/case=scene | 5.80 ms | 23.01 MiB | 67889 | oksvg | 43.54 ms | 0.13 | ahead |
| TextWrapShaped | 3.29 ms | 2.99 MiB | 52 | gotext | 3.68 ms | 0.89 | ahead |
| TextWrap | 3.34 ms | 2.99 MiB | 52 | xfont (no shaping) | 0.61 ms | 5.49 | information |
| TextDraw | 2.72 ms | 4.93 MiB | 137 | xfont (no shaping) | 0.93 ms | 2.94 | information |
| Thumbnail/case=3mp | 11.72 ms | 2.69 MiB | 465 | imaging | 30.56 ms | 0.38 | ahead |
| Thumbnail/case=24mp | 66.74 ms | 8.57 MiB | 825 | imaging | 215.97 ms | 0.31 | ahead |
| WebPEncodeLossless/case=photo | 247.50 ms | 491.00 MiB | 1713 | nativewebp | 447.31 ms | 0.55 | ahead |
| WebPEncodeLossless/case=ui | 100.92 ms | 94.50 MiB | 1502 | nativewebp | 303.32 ms | 0.33 | ahead |
| WebPEncodeLossless/case=alpha | 95.46 ms | 205.70 MiB | 1518 | nativewebp | 180.69 ms | 0.53 | ahead |
| WebPEncodeLossy/case=400x300 | 2.69 ms | 1.33 MiB | 284 | C# 1.11.2, degree 8 | 4.76 ms | 0.57 | ahead |
| WebPEncodeLossy/case=2000x1500 | 39.43 ms | 22.70 MiB | 420 | C# 1.11.2, degree 8 | 49.10 ms | 0.80 | ahead |
| BMPDecode | 3.68 ms | 9.00 MiB | 9 | ximage | 3.89 ms | 0.95 | ahead |
| BMPEncode | 2.50 ms | 1.23 MiB | 128 | ximage | 3.74 ms | 0.67 | ahead |
| TIFFDecode/comp=none | 1.36 ms | 12.27 MiB | 52 | ximage | 2.32 ms | 0.58 | ahead |
| TIFFDecode/comp=lzw | 7.37 ms | 12.77 MiB | 60 | ximage | 63.67 ms | 0.12 | ahead |
| TIFFDecode/comp=deflate | 6.38 ms | 14.09 MiB | 121 | ximage | 64.66 ms | 0.10 | ahead |
| TIFFDecode/comp=packbits | 1.36 ms | 12.77 MiB | 60 | ximage | 7.77 ms | 0.18 | ahead |
| TIFFEncode/comp=none | 0.28 ms | 59.4 KiB | 34 | ximage | 0.47 ms | 0.61 | ahead |
| TIFFEncode/comp=deflate | 68.23 ms | 44.62 MiB | 652 | ximage | 162.07 ms | 0.42 | ahead |
| TIFFEncode/comp=lzw | 13.79 ms | 35.52 MiB | 459 | none | - | - | absolute figure (no competitor, no floor) |
| WebPDecode/img=lossless-photo | 51.30 ms | 21.07 MiB | 110 | ximage | 77.53 ms | 0.66 | ahead |
| WebPDecode/img=lossless-ui | 12.06 ms | 13.92 MiB | 117 | ximage | 18.64 ms | 0.65 | ahead |
| WebPDecode/img=lossy-photo | 25.14 ms | 34.65 MiB | 119 | ximage | 32.56 ms | 0.77 | ahead |
| PDFRender/page=vector | 48.30 ms | 89.34 MiB | 227759 | pdfview | 69.99 ms | 0.69 | ahead |
| PDFRender/page=text | 13.94 ms | 54.34 MiB | 9209 | pdfview | 40.61 ms | 0.34 | ahead |
| PDFRender/page=image | 74.52 ms | 105.71 MiB | 783 | pdfview | 105.62 ms | 0.71 | ahead |

## PDF pages on one thread (information)

pdfview renders on one thread; oneimage uses up to 8 workers per page. The same pages with GOMAXPROCS=1, so the
comparison is honest about where the time goes (medians; the pdfview column is the paired run above).

| Page | oneimage, 1 thread | oneimage, 8 threads | pdfview | ratio, 1 thread |
|---|---:|---:|---:|---:|
| PDFRender/page=vector | 169.79 ms | 48.30 ms | 69.99 ms | 2.43 |
| PDFRender/page=text | 36.84 ms | 13.94 ms | 40.61 ms | 0.91 |
| PDFRender/page=image | 132.78 ms | 74.52 ms | 105.62 ms | 1.26 |

## Run records


`main.txt` (paired group):

    # 2026-12-03T14:30:40Z go version go1.26.8 linux/amd64 cpu: AMD Ryzen 9 7950X3D 16-Core Processor threads: 32
    # load before: 1.98 3.56 4.45
    # load after: 2.26 2.91 3.92

`pdf.txt` (paired group):

    # 2026-12-03T23:42:19Z go version go1.26.8 linux/amd64 cpu: AMD Ryzen 9 7950X3D 16-Core Processor threads: 32
    # load before: 1.60 4.65 7.23
    # 2026-12-03T23:42:19Z go version go1.26.8 linux/amd64 cpu:  AMD Ryzen 9 7950X3D 16-Core Processor cores: 32 load: 1.60 4.65 7.23
    # load after: 2.96 4.77 7.21
    # load after: 2.96 4.77 7.21

`floors.txt` (floors group):

    # 2026-12-03T14:28:04Z go version go1.26.8 linux/amd64 cpu: AMD Ryzen 9 7950X3D 16-Core Processor threads: 32
    # load before: 1.55 3.99 4.70
    # GOMAXPROCS=4 load: 1.55 3.99 4.70
    # GOMAXPROCS=8 load: 2.50 4.09 4.72
    # C# degree 4 load: 2.78 4.10 4.71
    # degree 4, 32 logical cores, .NET 10.0.14
    # degree 4, 32 logical cores, .NET 10.0.14
    # degree 4, 32 logical cores, .NET 10.0.14
    # C# degree 8 load: 2.87 3.93 4.63
    # degree 8, 32 logical cores, .NET 10.0.14
    # degree 8, 32 logical cores, .NET 10.0.14
    # degree 8, 32 logical cores, .NET 10.0.14
    # load after: 4.23 4.17 4.68

`floors-pdf.txt` (floors group):

    # 2026-12-03T23:43:31Z go version go1.26.8 linux/amd64 cpu: AMD Ryzen 9 7950X3D 16-Core Processor threads: 32
    # load before: 1.82 4.17 6.88
    # GOMAXPROCS=4 load: 1.82 4.17 6.88
    # 2026-12-03T23:43:33Z go version go1.26.8 linux/amd64 cpu:  AMD Ryzen 9 7950X3D 16-Core Processor cores: 32 load: 1.82 4.17 6.88
    # load after: 2.26 4.18 6.85
    # GOMAXPROCS=8 load: 2.26 4.18 6.85
    # 2026-12-03T23:43:43Z go version go1.26.8 linux/amd64 cpu:  AMD Ryzen 9 7950X3D 16-Core Processor cores: 32 load: 2.32 4.16 6.83
    # load after: 2.35 4.11 6.78
    # GOMAXPROCS=16 load: 2.35 4.11 6.78
    # 2026-12-03T23:43:54Z go version go1.26.8 linux/amd64 cpu:  AMD Ryzen 9 7950X3D 16-Core Processor cores: 32 load: 2.35 4.11 6.78
    # load after: 2.15 4.01 6.72
    # C# degree 4 load: 2.15 4.01 6.72
    # degree 4, 32 logical cores, .NET 10.0.14
    # degree 4, 32 logical cores, .NET 10.0.14
    # degree 4, 32 logical cores, .NET 10.0.14
    # C# degree 8 load: 2.18 3.83 6.58
    # degree 8, 32 logical cores, .NET 10.0.14
    # degree 8, 32 logical cores, .NET 10.0.14
    # degree 8, 32 logical cores, .NET 10.0.14
    # C# degree 16 load: 3.05 3.89 6.52
    # degree 16, 32 logical cores, .NET 10.0.14
    # degree 16, 32 logical cores, .NET 10.0.14
    # degree 16, 32 logical cores, .NET 10.0.14
    # load after: 2.63 3.73 6.40

`pdf-1thread.txt` (one thread group):

    # 2026-12-03T23:43:13Z go version go1.26.8 linux/amd64 cpu: AMD Ryzen 9 7950X3D 16-Core Processor threads: 32
    # load before: 1.97 4.36 7.00
    # 2026-12-03T23:43:13Z go version go1.26.8 linux/amd64 cpu:  AMD Ryzen 9 7950X3D 16-Core Processor cores: 32 load: 1.97 4.36 7.00
    # load after: 1.98 4.24 6.91
    # load after: 1.98 4.24 6.91
