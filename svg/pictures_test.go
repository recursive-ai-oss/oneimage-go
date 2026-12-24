package svg_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/svg"
)

// Embedded pictures are added up, each distinct one once, however often it is
// drawn.
func TestTotalImagePixelsIsBounded(t *testing.T) {
	picture := func(shade byte) string {
		img := image.NewGray(image.Rect(0, 0, 100, 100))
		img.SetGray(0, 0, color.Gray{shade})
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return `<image width="8" height="8" href="data:image/png;base64,` + base64.StdEncoding.EncodeToString(b.Bytes()) + `"/>`
	}
	render := func(body string) error {
		d, err := svg.Parse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8">`+body+`</svg>`),
			svg.WithLimits(svg.Limits{MaxTotalImagePixels: 25_000}))
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.Render(0, 0)
		return err
	}
	if err := render(picture(1) + picture(2) + strings.Repeat(picture(1), 20)); err != nil {
		t.Errorf("two pictures, one drawn often: %v", err)
	}
	var le *oneimage.LimitError
	if err := render(picture(1) + picture(2) + picture(3)); !errors.As(err, &le) || le.Limit != "total image pixels" {
		t.Errorf("three pictures: got %v, want the total image pixels limit", err)
	}
}
