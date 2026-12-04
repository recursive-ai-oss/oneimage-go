package oneimage_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"log"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/pdf"
)

// readmeMain is the program the README opens with, line for line (a test
// compares them): a JPEG becomes a WebP thumbnail and page 1 of a PDF becomes
// a PNG.
func readmeMain() {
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

const readmePDF = "%PDF-1.4\n" +
	"1 0 obj\n<< /Length 30 >>\nstream\n1 0 0 rg 0 0 8 8 re f 0 0 1 rg 8 0 4 4 re f\nendstream\nendobj\n" +
	"2 0 obj\n<< /Type /Page /Parent 3 0 R /MediaBox [0 0 612 792] /Contents 1 0 R >>\nendobj\n" +
	"3 0 obj\n<< /Type /Pages /Kids [2 0 R] /Count 1 >>\nendobj\n" +
	"4 0 obj\n<< /Type /Catalog /Pages 3 0 R >>\nendobj\n" +
	"trailer\n<< /Size 5 /Root 4 0 R >>\n%%EOF\n"

// The README's opening program, run on a 1200 x 900 photograph and a Letter
// page in a scratch directory.
func Example_readme() {
	dir, err := os.MkdirTemp("", "readme")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		log.Fatal(err)
	}
	defer os.Chdir(wd)

	src := image.NewNRGBA(image.Rect(0, 0, 1200, 900))
	for y := 0; y < 900; y++ {
		for x := 0; x < 1200; x++ {
			src.SetNRGBA(x, y, color.NRGBA{uint8(x / 5), uint8(y / 4), uint8(x + y), 255})
		}
	}
	var jpg bytes.Buffer
	if err := oneimage.EncodeJPEG(&jpg, src, nil); err != nil {
		log.Fatal(err)
	}
	os.WriteFile("photo.jpg", jpg.Bytes(), 0o644)
	os.WriteFile("report.pdf", []byte(readmePDF), 0o644)

	readmeMain()

	for _, name := range []string{"thumb.webp", "page1.png"} {
		f, err := os.Open(name)
		if err != nil {
			log.Fatal(err)
		}
		info, err := oneimage.Identify(f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(name, info.Format, info.Width, info.Height)
	}
	// Output:
	// thumb.webp webp 400 300
	// page1.png png 1275 1650
}

// TestReadmeProgram keeps the README's first program identical to readmeMain,
// the one the example above runs.
func TestReadmeProgram(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	test, err := os.ReadFile("readme_test.go")
	if err != nil {
		t.Fatal(err)
	}
	body := func(src, open string) string {
		i := strings.Index(src, open)
		if i < 0 {
			t.Fatalf("no %q found", open)
		}
		rest := src[i+len(open):]
		j := strings.Index(rest, "\n}\n")
		if j < 0 {
			t.Fatalf("%q is not closed", open)
		}
		return rest[:j]
	}
	if a, b := body(string(readme), "func main() {"), body(string(test), "func readmeMain() {"); a != b {
		t.Errorf("the README program differs from readmeMain:\n--- README\n%s\n--- test\n%s", a, b)
	}
}
