package oneimage_test

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"

	"recursiveai.org/go/oneimage"
)

// A TIFF with two pages, each written a few rows at a time. The destination
// must be seekable, here a file.
func ExampleTIFFWriter() {
	dir, err := os.MkdirTemp("", "tiffwriter")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	f, err := os.Create(filepath.Join(dir, "pages.tif"))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()

	opts := &oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionLZW}
	tw, err := oneimage.NewTIFFWriter(f, 64, 40, oneimage.Gray8, opts, oneimage.Metadata{})
	if err != nil {
		fmt.Println(err)
		return
	}
	page := oneimage.NewPixmap(image.Rect(0, 0, 64, 10), oneimage.Gray8)
	for y := 0; y < 40; y += 10 { // four bands of ten rows
		if err := tw.WriteRows(page); err != nil {
			fmt.Println(err)
			return
		}
	}
	if err := tw.NextPage(16, 8, oneimage.RGB8); err != nil {
		fmt.Println(err)
		return
	}
	if err := tw.WriteRows(oneimage.NewPixmap(image.Rect(0, 0, 16, 8), oneimage.RGB8)); err != nil {
		fmt.Println(err)
		return
	}
	if err := tw.Close(); err != nil {
		fmt.Println(err)
		return
	}
	info, err := os.ReadFile(f.Name())
	if err != nil {
		fmt.Println(err)
		return
	}
	img, err := oneimage.DecodeBytes(info)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, fr := range img.Frames {
		fmt.Println(fr.Image.Bounds().Dx(), fr.Image.Bounds().Dy())
	}
	// Output:
	// 64 40
	// 16 8
}

// A top-down BMP written a band at a time to any writer. Bands always come
// from the top of the image; the default bottom-up file needs an
// io.WriteSeeker instead.
func ExampleBMPWriter() {
	var buf bytes.Buffer
	bw, err := oneimage.NewBMPWriter(&buf, 8, 6, oneimage.RGB8, &oneimage.BMPOptions{BitsPerPixel: 24, TopDown: true}, oneimage.Metadata{})
	if err != nil {
		fmt.Println(err)
		return
	}
	band := oneimage.NewPixmap(image.Rect(0, 0, 8, 3), oneimage.RGB8)
	for range 2 {
		if err := bw.WriteRows(band); err != nil {
			fmt.Println(err)
			return
		}
	}
	if err := bw.Close(); err != nil {
		fmt.Println(err)
		return
	}
	img, err := oneimage.DecodeBytes(buf.Bytes())
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(img.Bounds().Dx(), img.Bounds().Dy(), buf.Len())
	// Output: 8 6 198
}

// One call can be held to a number of goroutines; the result does not change.
func ExampleWithParallelism() {
	var src bytes.Buffer
	if err := oneimage.EncodePNG(&src, oneimage.NewPixmap(image.Rect(0, 0, 32, 32), oneimage.RGB8), nil); err != nil {
		fmt.Println(err)
		return
	}
	one, err := oneimage.DecodeBytes(src.Bytes(), oneimage.WithParallelism(1))
	if err != nil {
		fmt.Println(err)
		return
	}
	many, err := oneimage.DecodeBytes(src.Bytes(), oneimage.WithParallelism(8))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(one.Bounds() == many.Bounds())
	// Output: true
}

// Resizing on at most two goroutines.
func ExampleWithParallelism_resize() {
	img := oneimage.NewImage(oneimage.NewPixmap(image.Rect(0, 0, 400, 300), oneimage.RGB8))
	out, err := img.Apply(oneimage.Resize(100, 75, oneimage.WithParallelism(2)))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out.Bounds().Dx(), out.Bounds().Dy())
	// Output: 100 75
}
