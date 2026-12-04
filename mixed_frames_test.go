package oneimage_test

import (
	"bytes"
	"errors"
	"image"
	"testing"

	"recursiveai.org/go/oneimage"
)

// An image whose frames differ in size (the pages of a PDF are the obvious
// source) is written by the formats that can hold such frames and refused with
// a clear error by those that cannot; no encoder panics or writes garbage.
func TestEncodeMixedSizeFrames(t *testing.T) {
	mk := func(w, h int, v uint8) oneimage.Frame {
		p := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.NRGBA8)
		for i := range p.Pix8 {
			p.Pix8[i] = v + uint8(i)
		}
		return oneimage.Frame{Image: p}
	}
	img := &oneimage.Image{Frames: []oneimage.Frame{mk(8, 6, 10), mk(5, 9, 90), mk(3, 3, 170)}}
	// Animations share one canvas, so they refuse frames of other sizes; TIFF pages and ICO
	// entries are independent; single-frame formats write the first frame only
	// (see Encode).
	want := map[string]string{"png": "refuse", "gif": "refuse", "webp": "refuse", "tiff": "all", "bmp": "first", "jpeg": "first", "ico": "all"}
	for _, f := range []string{"png", "gif", "webp", "tiff", "bmp", "jpeg", "ico"} {
		t.Run(f, func(t *testing.T) {
			var buf bytes.Buffer
			err := oneimage.Encode(&buf, img, f, nil)
			if err != nil && want[f] != "refuse" {
				t.Fatalf("refused: %v", err)
			}
			if err == nil && want[f] == "refuse" {
				t.Fatal("wrote frames of different sizes")
			}
			if err != nil {
				if !errors.Is(err, oneimage.ErrUnsupported) && !errors.Is(err, oneimage.ErrOperation) {
					t.Fatalf("error %v matches neither ErrUnsupported nor ErrOperation", err)
				}
				t.Logf("refused: %v", err)
				return
			}
			got, err := oneimage.DecodeBytes(buf.Bytes())
			if err != nil {
				t.Fatalf("wrote %d bytes that do not decode: %v", buf.Len(), err)
			}
			if n := map[string]int{"all": 3, "first": 1}[want[f]]; len(got.Frames) != n {
				t.Fatalf("wrote %d frames, want %d", len(got.Frames), n)
			}
			if want[f] == "all" {
				for i := range got.Frames {
					if got.Frames[i].Image.Bounds().Size() != img.Frames[i].Image.Bounds().Size() {
						t.Errorf("page %d is %v, want %v", i, got.Frames[i].Image.Bounds().Size(), img.Frames[i].Image.Bounds().Size())
					}
				}
			}
		})
	}
}
