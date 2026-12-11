# Performance

Medians of five runs on one machine (AMD Ryzen 9 7950X3D, Linux, Go 1.26.8, 8 threads), every row checked for
the same result before it is timed. The comparison is the fastest pure-Go competitor for the task; where there is
none, the C# library at the same degree of parallelism. A ratio under 1 means oneimage-go took less time. Method,
machine records and every row, with allocations: [bench/RESULTS.md](../bench/RESULTS.md).

| Task | oneimage-go | compared with | time | ratio |
|---|---:|---|---:|---:|
| PNG decode, photo | 27.35 ms | standard library | 53.44 ms | 0.51 |
| PNG encode, photo | 114.52 ms | standard library | 422.65 ms | 0.27 |
| JPEG decode, 24 MP 4:2:0 | 89.54 ms | standard library | 168.14 ms | 0.53 |
| JPEG encode, 24 MP 4:2:0 | 68.41 ms | standard library | 322.02 ms | 0.21 |
| GIF decode | 4.56 ms | standard library | 8.68 ms | 0.53 |
| GIF encode | 8.50 ms | standard library | 12.60 ms | 0.68 |
| WebP decode, lossy photo | 25.14 ms | golang.org/x/image | 32.56 ms | 0.77 |
| WebP encode, lossless photo | 247.50 ms | nativewebp | 447.31 ms | 0.55 |
| WebP encode, lossy 2000×1500 | 39.43 ms | C# library | 49.10 ms | 0.80 |
| BMP decode | 3.68 ms | golang.org/x/image | 3.89 ms | 0.95 |
| TIFF decode, LZW | 7.37 ms | golang.org/x/image | 63.67 ms | 0.12 |
| Thumbnail from a 24 MP JPEG | 66.74 ms | disintegration/imaging | 215.97 ms | 0.31 |
| Resize 6000×4000 to 400 wide, Lanczos3 | 19.49 ms | disintegration/imaging | 39.10 ms | 0.50 |
| Inflate, mixed data | 31.39 ms | standard library | 37.56 ms | 0.84 |
| Deflate level 6, mixed data | 18.96 ms | standard library | 101.12 ms | 0.19 |
| ICC conversion, sRGB to Display P3, 1 MP | 2.12 ms | mandykoh/prism | 9.54 ms | 0.22 |
| ICC conversion, CMYK to sRGB, 4 MP | 7.10 ms | C# library | 17.81 ms | 0.40 |
| SVG render, scene | 5.80 ms | oksvg | 43.54 ms | 0.13 |
| Fill a 1000-point polygon, 2000×2000 | 0.76 ms | fogleman/gg | 7.68 ms | 0.10 |
| Shaped text wrap, 24,000 characters | 3.29 ms | go-text/typesetting | 3.68 ms | 0.89 |
| PSD merged image, 3000×2000 | 3.04 ms | oov/psd | 4.49 ms | 0.68 |
| Metafile render | 5.99 ms | C# library | 6.95 ms | 0.86 |
| Flatten ten 24 MP layers | 34.61 ms | C# library | 40.85 ms | 0.85 |
| PDF vector page, 150 dpi | 48.30 ms | pdfview | 69.99 ms | 0.69 |
| PDF text page, 150 dpi | 13.94 ms | pdfview | 40.61 ms | 0.34 |
| PDF image page, 150 dpi | 74.52 ms | pdfview | 105.62 ms | 0.71 |

The PDF rows time bytes to pixels for page 1 against github.com/richardwilkes/pdfview, which renders a page on
one thread; oneimage-go uses up to 8 workers per page. On one thread (`GOMAXPROCS=1`) the same pages take 169.79 ms,
36.84 ms and 132.78 ms (vector, text, image), so the vector and image pages are slower than pdfview there; the
table in [bench/RESULTS.md](../bench/RESULTS.md) shows both.
