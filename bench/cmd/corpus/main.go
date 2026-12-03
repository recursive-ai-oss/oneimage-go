// Command corpus writes the benchmark images to a directory, as PNG and JPEG
// written by the standard library, so a run can be reproduced with other tools.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"

	"recursiveai.org/go/oneimage/bench/corpus"
)

func main() {
	dir := flag.String("out", "corpus-out", "output directory")
	flag.Parse()
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	pngs := map[string]image.Image{
		"photo":   corpus.Photo(2048, 1536, 1),
		"ui":      corpus.UI(1920, 1080, 2),
		"alpha":   corpus.Alpha(1024, 768, 3),
		"deep":    corpus.Deep(1024, 768, 4),
		"palette": corpus.Paletted(1024, 768, 5),
	}
	for name, img := range pngs {
		write(filepath.Join(*dir, name+".png"), func(f *os.File) error { return png.Encode(f, img) })
	}
	for _, sz := range [][2]int{{400, 300}, {2000, 1500}} {
		img := corpus.Photo(sz[0], sz[1], 31)
		write(filepath.Join(*dir, fmt.Sprintf("photo%d.png", sz[0])), func(f *os.File) error { return png.Encode(f, img) })
	}
	write(filepath.Join(*dir, "drawing.emf"), func(f *os.File) error { _, err := f.Write(corpus.EMFDrawing(2000)); return err })
	write(filepath.Join(*dir, "photo3mp.jpg"), func(f *os.File) error {
		return jpeg.Encode(f, corpus.Photo(2048, 1536, 1), &jpeg.Options{Quality: 90})
	})
}

func write(path string, fn func(*os.File) error) {
	f, err := os.Create(path)
	if err == nil {
		err = fn(f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
