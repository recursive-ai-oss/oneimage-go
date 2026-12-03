// Command pdfcorpus writes the PDF benchmark pages to a directory, so a run can
// be repeated with other renderers.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	pdfbench "recursiveai.org/go/oneimage/bench/pdf"
)

func main() {
	dir := flag.String("out", "pdf-out", "output directory")
	font := flag.String("font", "text/testdata/fonts/noto/NotoSans-Subset-Regular.ttf", "TrueType font to embed, relative to the repository root")
	root := flag.String("root", "../..", "repository root")
	flag.Parse()
	fail := func(err error) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	f, err := os.ReadFile(filepath.Join(*root, *font))
	if err != nil {
		fail(err)
	}
	text, err := pdfbench.Text(f)
	if err != nil {
		fail(err)
	}
	img, err := pdfbench.Image()
	if err != nil {
		fail(err)
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fail(err)
	}
	for name, data := range map[string][]byte{"vector.pdf": pdfbench.Vector(), "text.pdf": text, "image.pdf": img} {
		if err := os.WriteFile(filepath.Join(*dir, name), data, 0o644); err != nil {
			fail(err)
		}
	}
}
