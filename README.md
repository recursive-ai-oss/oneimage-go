# oneimage-go

[Website](https://recursiveai.org/oneimage/) · [Docs](https://recursiveai.org/oneimage/go/docs/) · [Cookbook](https://recursiveai.org/oneimage/go/cookbook/)

**A pure-Go image library: decode and encode PNG, JPEG, GIF, WebP, BMP, ICO and TIFF, manage colour with ICC profiles, resize, draw and composite, and render SVG, rich text, Photoshop files, Windows metafiles and PDF pages to pixels, with no cgo and nothing outside the standard library and our own pure-Go modules.**

The standard library decodes a few formats, `golang.org/x/image` adds some more, and rendering SVG or PDF means another dependency each, often one that wraps C. oneimage-go puts every codec and the compression under it in one pure-Go module. On the measured tasks it takes about half the standard library's time to decode PNG, JPEG and GIF, about a quarter to encode PNG and a fifth to encode JPEG, makes a thumbnail from a 24 MP JPEG in a third of the time of `disintegration/imaging`, and renders an SVG scene in about an eighth of the time of oksvg ([every row and the method](docs/performance.md)). Files are treated as hostile: limits are checked before anything is allocated, and the same bytes and options give the same pixels on every machine.

## See it work

A thumbnail to WebP, and page 1 of a PDF at 150 dpi to PNG:

```go
package main

import (
	"log"
	"os"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/pdf"
)

func main() {
	photo, err := os.Open("photo.jpg")
	if err != nil {
		log.Fatal(err)
	}
	defer photo.Close()
	thumb, err := oneimage.Thumbnail(photo, 400, 400) // decoded small, fitted, upright
	if err != nil {
		log.Fatal(err)
	}
	out, err := os.Create("thumb.webp")
	if err != nil {
		log.Fatal(err)
	}
	defer out.Close()
	if err := oneimage.EncodeWebP(out, thumb, &oneimage.WebPOptions{Quality: 80}); err != nil {
		log.Fatal(err)
	}

	report, err := os.Open("report.pdf")
	if err != nil {
		log.Fatal(err)
	}
	defer report.Close()
	page, err := pdf.RenderPage(report, 0, pdf.WithDPI(150)) // page 1 at 150 dpi
	if err != nil {
		log.Fatal(err)
	}
	png, err := os.Create("page1.png")
	if err != nil {
		log.Fatal(err)
	}
	defer png.Close()
	if err := oneimage.EncodePNG(png, page, nil); err != nil {
		log.Fatal(err)
	}
}
```

That program is run by the tests (`Example_readme` in `readme_test.go`), and a test keeps it identical to this one.

## Install

```
go get recursiveai.org/go/oneimage
go mod tidy
```

Run `go mod tidy` after `go get` so that `go.sum` also lists the modules the PDF support needs; without it the build stops with "missing go.sum entry".

Go 1.24 or newer. It builds from the module proxy alone, with no workspace or replace directives; the only modules it requires are our own: `recursiveai.org/go/onefont` v1.2.0 and `recursiveai.org/go/onepdf` v1.0.1 (with its `fonts` module).

## Where to go

- [Packages](docs/packages.md): formats and operations in the core, and `layers`, `svg`, `text`, `psd`, `metafile`, `pdf`, `web` and `stdreg`.
- [Design](docs/design.md): the happy path and the registry beneath it, safety on hostile input, determinism.
- [Performance](docs/performance.md) and [conformance](docs/conformance.md).
- [Changelog](CHANGELOG.md) and the API reference: `go doc recursiveai.org/go/oneimage`, or [pkg.go.dev](https://pkg.go.dev/recursiveai.org/go/oneimage). Every exported identifier states its defaults and edge behaviour, and the public features have runnable `Example` functions.

## Licence

MIT OR Apache-2.0, © Recursive AI, LLC.
