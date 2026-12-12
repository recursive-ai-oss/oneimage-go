package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"os"
)

// WithPassword opens a protected file; without it, or with a wrong one, the
// error matches ErrPassword.
func ExampleWithPassword() {
	data := encryptedDocFor("secret", "boss")
	_, err := Render(bytes.NewReader(data))
	fmt.Println(errors.Is(err, ErrPassword))
	img, err := Render(bytes.NewReader(data), WithPassword("secret"))
	fmt.Println(len(img.Frames), err)
	// Output:
	// true
	// 1 <nil>
}

// inkOf counts the pixels of a page that are not opaque white.
func inkOf(data []byte, opts ...Option) int {
	pm, err := RenderPage(bytes.NewReader(data), 0, append([]Option{WithDPI(72)}, opts...)...)
	if err != nil {
		return -1
	}
	n := 0
	for i := 0; i < len(pm.Pix8); i += 4 {
		if pm.Pix8[i] != 255 || pm.Pix8[i+1] != 255 || pm.Pix8[i+2] != 255 {
			n++
		}
	}
	return n
}

// WithJPX(false) leaves JPEG 2000 images out, for a policy that does not trust
// that decoder: the rest of the page is still drawn.
func ExampleWithJPX() {
	jp2, err := os.ReadFile("../internal/jpx/testdata/gen/rgb8.j2k")
	if err != nil {
		fmt.Println(err)
		return
	}
	var b docBuilder
	im := b.stream("/Type /XObject /Subtype /Image /Width 96 /Height 96 /BitsPerComponent 8 /Filter /JPXDecode", jp2)
	b.page("[0 0 96 96]", "96 0 0 96 0 0 cm /Im Do", fmt.Sprintf("/XObject << /Im %d 0 R >>", im), "")
	doc := b.bytes()
	fmt.Println(inkOf(doc) > 0, inkOf(doc, WithJPX(false)))
	// Output: true 0
}

// WithJBIG2(false) leaves JBIG2 images out; see [WithJPX].
func ExampleWithJBIG2() {
	jb2, err := os.ReadFile("../internal/jbig2/testdata/streams/jbig2-generic-9x3.jb2e")
	if err != nil {
		fmt.Println(err)
		return
	}
	var b docBuilder
	im := b.stream("/Type /XObject /Subtype /Image /Width 9 /Height 3 /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /JBIG2Decode", jb2)
	b.page("[0 0 9 3]", "9 0 0 3 0 0 cm /Im Do", fmt.Sprintf("/XObject << /Im %d 0 R >>", im), "")
	doc := b.bytes()
	fmt.Println(inkOf(doc) > 0, inkOf(doc, WithJBIG2(false)))
	// Output: true 0
}
