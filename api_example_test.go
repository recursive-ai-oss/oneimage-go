package oneimage_test

import (
	"bytes"
	"fmt"
	"image"

	"recursiveai.org/go/oneimage"
)

// Convert decodes, applies the operations and encodes in one call. With a
// thumbnail operation the private metadata blocks are dropped.
func ExampleConvert() {
	src := oneimage.NewPixmap(image.Rect(0, 0, 40, 20), oneimage.NRGBA8)
	png, _ := oneimage.EncodeBytes(src, "png", nil)
	var out bytes.Buffer
	err := oneimage.Convert(&out, "jpg", bytes.NewReader(png), oneimage.ThumbnailOp(10, 10))
	img, _ := oneimage.DecodeBytes(out.Bytes())
	fmt.Println(err, img.Format, img.Width(), img.Height())
	// Output: <nil> jpeg 10 5
}

// ThumbnailOp is the one thumbnail rule inside an operation chain: upright,
// scaled down, Exif and XMP dropped unless WithKeepMetadata(true).
func ExampleThumbnailOp() {
	img := oneimage.NewImage(oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8))
	img.Metadata.XMP = []byte("<x:xmpmeta/>")
	out, _ := oneimage.Apply(img, oneimage.ThumbnailOp(4, 4))
	kept, _ := oneimage.Apply(img, oneimage.ThumbnailOp(4, 4, oneimage.WithKeepMetadata(true)))
	fmt.Println(out.Width(), len(out.Metadata.XMP), len(kept.Metadata.XMP))
	// Output: 4 0 12
}

// Describe names the options an operation was given but does not read.
func ExampleDescribe_ignoredOptions() {
	img := oneimage.NewImage(oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8))
	lines, _ := oneimage.Describe(img, oneimage.Resize(4, 4, oneimage.WithDither(oneimage.DitherNone)))
	fmt.Println(lines[0])
	// Output: resize(width=4, height=4, fit=contain, anchor=center, upscale=True, filter=auto, linear=True, background=[0, 0, 0, 0]) -> 4x4 [ignored: WithDither]
}

// A Frame hands out its pixels as a Pixmap whatever image type it holds.
func ExampleFrame_Pixmap() {
	f := oneimage.Frame{Image: image.NewGray(image.Rect(0, 0, 3, 2))}
	pm, err := f.Pixmap()
	fmt.Println(err, pm.Rect.Dx(), pm.Rect.Dy())
	// Output: <nil> 3 2
}

// The registry reports every format it refuses.
func ExampleNewRegistry_error() {
	_, err := oneimage.NewRegistry(oneimage.Format{Name: "nosniff"})
	fmt.Println(err != nil)
	// Output: true
}

// LookupFormat finds a format by name or by file extension.
func ExampleLookupFormat() {
	f, ok := oneimage.LookupFormat("jpg")
	fmt.Println(f.Name, ok)
	// Output: jpeg true
}

// The streaming writers share one shape: WriteBands leaves the file open and
// Close finishes it, as often as it is called.
func ExampleNewPNGWriter() {
	var buf bytes.Buffer
	w, _ := oneimage.NewPNGWriter(&buf, 4, 4, oneimage.NRGBA8, nil, oneimage.Metadata{})
	band := oneimage.NewPixmap(image.Rect(0, 0, 4, 4), oneimage.NRGBA8)
	_ = w.WriteBands(func(yield func(*oneimage.Pixmap, error) bool) { yield(band, nil) })
	fmt.Println(w.Close(), w.Close())
	img, err := oneimage.DecodeBytes(buf.Bytes())
	fmt.Println(err, img.Width())
	// Output:
	// <nil> <nil>
	// <nil> 4
}
