# Benchmark results

Speed bar: every row at or ahead of the fastest pure-Go competitor, and rows with no
pure-Go competitor at or under the published C# package at the same degree of parallelism.
Verdict: **ahead** is a ratio under 0.95, **tie** is 0.95 to 1.05, **BEHIND** is over 1.05
(ratio = oneimage time / comparison time, medians).

**Status: two rows are behind in this run** and are listed as such: lossless WebP decode of the
`lossless-ui` image against x/image (1.09, details below) and CMYK ICC conversion against the C# floor at
8 and 16 threads (1.18 and 1.15). Every other row is ahead or tied.

## Machine and method

- AMD Ryzen 9 7950X3D, 16 cores / 32 threads, Linux, Go 1.26.8 (module `go 1.24`), .NET 10.0.14,
  `RecursiveAI.OneImage` and `.Metafile` 1.11.2 from nuget.org. Run on 2026-12-03 on an otherwise idle machine
  reserved for timing (no other jobs of ours; the one-minute load average still shows background activity of the host,
  recorded below).
- Competitors (`bench/go.mod`): standard library image/*, compress/*; golang.org/x/image v0.24.0;
  github.com/disintegration/imaging v1.6.2; github.com/HugoSmits86/nativewebp v1.3.0; github.com/fogleman/gg v1.3.0;
  github.com/go-text/typesetting v0.3.5; github.com/mandykoh/prism v0.35.3; github.com/oov/psd (a5d50ec0acac);
  github.com/srwiley/oksvg (7226c6c68bde).
- Correctness first: every row checks that both sides produce the same result (identical pixels for lossless
  work, a bounded error for lossy) before timing; the run aborts on a mismatch and none occurred.
- Paired rows: `go test -bench . -benchtime 300ms -count 5` with GOMAXPROCS 8; median of the 5 runs.
- Floor rows (no pure-Go competitor): Go with GOMAXPROCS 4, 8 and 16 (`-count 5`; layer flatten 8 iterations x 3)
  against the C# package at degree 4, 8 and 16 (3 runs each, same machine, same window), median of each side.
  The C# floors are the published package called through its public API on the inputs `bench/cmd/corpus` writes.
- Loads (one-minute average, before / during / after):
  paired group started 08:40Z: 2.87 before, 6.85 after (host background, no other jobs of ours);
  floors group started 08:45Z: 5.95 before; Go GOMAXPROCS 4 / 8 / 16 sections 5.95, 5.81, 6.08;
  C# degree 4 / 8 / 16 sections 7.47, 6.11, 7.69; 7.35 after.
- The first attempt at both groups overlapped CI work on the same physical machine and was discarded; this file carries
  the second run only. In that run lossless-ui measured 1.00 (a tie) and CMYK at 8 threads took 25.39 ms in the paired group; the
  floors group was not run in it. These margins are small and sensitive to the machine's state.

## Floor rows: oneimage against C# 1.11.2 at the same degree

| Row | GOMAXPROCS / C# degree | oneimage | C# floor | ratio | verdict |
|---|---:|---:|---:|---:|---|
| webp-lossy-400x300 | 4 | 3.43 ms | 3.70 ms | 0.93 | ahead |
| webp-lossy-400x300 | 8 | 3.02 ms | 3.80 ms | 0.79 | ahead |
| webp-lossy-400x300 | 16 | 2.98 ms | 4.92 ms | 0.61 | ahead |
| webp-lossy-2000x1500 | 4 | 64.14 ms | 76.86 ms | 0.83 | ahead |
| webp-lossy-2000x1500 | 8 | 46.99 ms | 54.62 ms | 0.86 | ahead |
| webp-lossy-2000x1500 | 16 | 35.88 ms | 45.62 ms | 0.79 | ahead |
| icc-cmyk | 4 | 30.97 ms | 35.92 ms | 0.86 | ahead |
| icc-cmyk | 8 | 22.28 ms | 18.95 ms | 1.18 | BEHIND |
| icc-cmyk | 16 | 18.11 ms | 15.81 ms | 1.15 | BEHIND |
| metafile | 4 | 9.47 ms | 9.62 ms | 0.98 | tie |
| metafile | 8 | 6.38 ms | 6.91 ms | 0.92 | ahead |
| metafile | 16 | 5.90 ms | 6.21 ms | 0.95 | tie |
| layers10 | 4 | 52.77 ms | 77.22 ms | 0.68 | ahead |
| layers10 | 8 | 36.39 ms | 41.96 ms | 0.87 | ahead |
| layers10 | 16 | 32.41 ms | 32.79 ms | 0.99 | tie |

CMYK ICC conversion is the behind row: at 4 threads it is ahead, at 8 and 16 it is 15-18% over. In the paired
group (GOMAXPROCS 8, after warm-up through other rows) the same benchmark measured 17.48 ms against C#'s 18.95, so
the figure varies by 25% between the two groups on the same machine; the floors group is the one the bar is judged on.

## Paired rows and absolute rows (GOMAXPROCS 8)

Comparison is the fastest competitor, or for rows with no pure-Go competitor the C# floor at degree 8 (above).
The deflate rows use the parallel writer that the library's encoders use on large data. `xfont` is a font drawer
with no shaping and no bidi, shown for information with no bar. B/op and allocs/op are oneimage's, medians.

| Row | oneimage | B/op | allocs/op | Compared with | Time | Ratio | Verdict |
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
| ICCCMYK | 17.48 ms | 12.00 MiB | 13 | C# 1.11.2, degree 8 | 18.95 ms | 0.92 | ahead |
| JPEGDecode/img=3mp-420 | 14.34 ms | 13.93 MiB | 271 | stdlib | 22.05 ms | 0.65 | ahead |
| JPEGDecode/img=3mp-420ri | 4.68 ms | 13.68 MiB | 81 | stdlib | 22.46 ms | 0.21 | ahead |
| JPEGDecode/img=3mp-444 | 17.78 ms | 18.44 MiB | 464 | stdlib | 38.46 ms | 0.46 | ahead |
| JPEGDecode/img=24mp-420 | 100.37 ms | 107.30 MiB | 618 | stdlib | 173.78 ms | 0.58 | ahead |
| JPEGDecode/img=24mp-420ri | 35.35 ms | 103.49 MiB | 81 | stdlib | 171.50 ms | 0.21 | ahead |
| JPEGDecode/img=24mp-444 | 147.74 ms | 142.49 MiB | 1130 | stdlib | 295.74 ms | 0.50 | ahead |
| JPEGEncode/img=3mp-420 | 9.36 ms | 24.72 MiB | 313 | stdlib | 43.78 ms | 0.21 | ahead |
| JPEGEncode/img=3mp-420-opt | 11.41 ms | 24.64 MiB | 338 | none | - | - | no competitor or floor; absolute |
| JPEGEncode/img=3mp-444 | 14.56 ms | 39.21 MiB | 328 | none | - | - | no competitor or floor; absolute |
| JPEGEncode/img=24mp-420 | 69.58 ms | 187.16 MiB | 377 | stdlib | 338.51 ms | 0.21 | ahead |
| JPEGEncode/img=24mp-420-opt | 75.15 ms | 187.40 MiB | 404 | none | - | - | no competitor or floor; absolute |
| JPEGEncode/img=24mp-444 | 102.85 ms | 300.17 MiB | 395 | none | - | - | no competitor or floor; absolute |
| MetafileRender | 6.34 ms | 10.04 MiB | 37281 | C# 1.11.2, degree 8 | 6.91 ms | 0.92 | ahead |
| Ops/case=blur4 | 38.17 ms | 39.96 MiB | 57 | imaging | 45.86 ms | 0.83 | ahead |
| Ops/case=rotate90 | 3.33 ms | 16.00 MiB | 15 | imaging | 3.25 ms | 1.02 | tie |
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
| TextWrap | 3.54 ms | 3.00 MiB | 53 | xfont (no shaping) | 0.64 ms | 5.54 | informational |
| TextDraw | 2.84 ms | 4.96 MiB | 152 | xfont (no shaping) | 1.01 ms | 2.82 | informational |
| Thumbnail/case=3mp | 13.18 ms | 2.72 MiB | 467 | imaging | 31.89 ms | 0.41 | ahead |
| Thumbnail/case=24mp | 70.91 ms | 8.82 MiB | 828 | imaging | 221.74 ms | 0.32 | ahead |
| WebPEncodeLossless/case=photo | 261.18 ms | 491.00 MiB | 1713 | nativewebp | 465.45 ms | 0.56 | ahead |
| WebPEncodeLossless/case=ui | 111.22 ms | 94.50 MiB | 1502 | nativewebp | 317.36 ms | 0.35 | ahead |
| WebPEncodeLossless/case=alpha | 106.70 ms | 205.70 MiB | 1518 | nativewebp | 188.67 ms | 0.57 | ahead |
| WebPEncodeLossy/case=400x300 | 2.77 ms | 1.33 MiB | 284 | C# 1.11.2, degree 8 | 3.80 ms | 0.73 | ahead |
| WebPEncodeLossy/case=2000x1500 | 39.30 ms | 22.70 MiB | 420 | C# 1.11.2, degree 8 | 54.62 ms | 0.72 | ahead |
| BMPDecode | 3.73 ms | 9.00 MiB | 9 | ximage | 4.02 ms | 0.93 | ahead |
| BMPEncode | 2.66 ms | 1.24 MiB | 128 | ximage | 4.03 ms | 0.66 | ahead |
| TIFFDecode/comp=none | 1.37 ms | 12.27 MiB | 52 | ximage | 2.49 ms | 0.55 | ahead |
| TIFFDecode/comp=lzw | 7.88 ms | 12.77 MiB | 60 | ximage | 65.09 ms | 0.12 | ahead |
| TIFFDecode/comp=deflate | 6.96 ms | 14.09 MiB | 121 | ximage | 64.53 ms | 0.11 | ahead |
| TIFFDecode/comp=packbits | 1.36 ms | 12.76 MiB | 59 | ximage | 8.20 ms | 0.17 | ahead |
| TIFFEncode/comp=none | 0.31 ms | 62.4 KiB | 34 | ximage | 0.47 ms | 0.67 | ahead |
| TIFFEncode/comp=deflate | 69.13 ms | 44.62 MiB | 652 | ximage | 167.52 ms | 0.41 | ahead |
| TIFFEncode/comp=lzw | 15.62 ms | 35.57 MiB | 459 | none | - | - | no competitor or floor; absolute |
| WebPDecode/img=lossless-photo | 66.54 ms | 37.00 MiB | 97 | ximage | 78.33 ms | 0.85 | ahead |
| WebPDecode/img=lossless-ui | 20.68 ms | 21.86 MiB | 103 | ximage | 18.96 ms | 1.09 | BEHIND |
| WebPDecode/img=lossy-photo | 27.50 ms | 34.65 MiB | 119 | ximage | 34.63 ms | 0.79 | ahead |

Behind: `WebPDecode/img=lossless-ui`, 20.68 ms against x/image 18.96 ms (ratio 1.09; the five runs of each overlap:
oneimage 19.7-22.6 ms, x/image 18.6-20.3 ms). It allocates 21.9 MiB per decode against x/image's 8.0 MiB.
`JPEGEncode` optimised-table and 4:4:4 rows and `TIFFEncode/comp=lzw` have no Go competitor (the standard library
encodes only 4:2:0 with fixed tables; x/image writes no LZW) and no C# floor row; they are absolute figures.
