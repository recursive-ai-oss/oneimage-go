package psd

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
)

// The fused run-length reader must give the bytes of the general path, with
// and without the white matte removed, and refuse a truncated row the same way.
func TestMergedRLEFastMatchesGeneral(t *testing.T) {
	const w, h = 640, 480 // above the size where the fused path applies
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: uint8(x*7 + y), G: uint8(y * 3), B: uint8(x ^ y), A: uint8((x*255)/w + (y/60)*3)})
		}
	}
	doc, err := newTestDoc(w, h, src)
	if err != nil {
		t.Fatal(err)
	}
	data, err := FromDocument(doc).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	lim, ilim := Limits{}.Resolved(), oneimage.Limits{}.Resolved()
	p, err := parseContainer(data, lim, ilim, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, unmatte := range []bool{true, false} {
		fast, ok, err := p.mergedRLEFast(lim, ilim, unmatte)
		if err != nil || !ok {
			t.Fatalf("fast path: ok=%v err=%v", ok, err)
		}
		s, err := p.mergedSamples(lim, ilim)
		if err != nil {
			t.Fatal(err)
		}
		slow, err := s.pixmap(false, unmatte)
		if err != nil {
			t.Fatal(err)
		}
		if fast.Format != oneimage.NRGBA8 {
			t.Fatalf("format %v: the test needs a transparency channel", fast.Format)
		}
		if fast.Format != slow.Format || !bytes.Equal(fast.Pix8, slow.Pix8) {
			t.Fatalf("unmatte=%v: fused read differs from the general path", unmatte)
		}
	}
	// Cut the data inside the pixel rows: both paths fail.
	bad := *p
	bad.image = p.image[:len(p.image)-len(p.image)/3]
	if _, _, err := bad.mergedRLEFast(lim, ilim, true); err == nil {
		t.Fatal("a truncated image data section was read")
	}
}

func newTestDoc(w, h int, src *image.NRGBA) (*layers.Document, error) {
	doc, err := layers.NewDocument(w, h, layers.DocumentOptions{})
	if err != nil {
		return nil, err
	}
	l, err := doc.NewPixelLayerFromImage("photo", src, 0, 0)
	if err != nil {
		return nil, err
	}
	return doc, doc.Root().Add(l)
}
