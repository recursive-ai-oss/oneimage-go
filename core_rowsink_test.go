package oneimage

import (
	"errors"
	"image"
	"testing"
)

// rowsDecoder is a plug-in decoder that streams a w x h gray image and can
// misbehave while doing it.
type rowsDecoder struct {
	w, h int
	mode string // "", "order", "overrun", "width", "empty"
}

func (d *rowsDecoder) Capabilities() Capabilities { return 0 }
func (d *rowsDecoder) Identify(data []byte, lim Limits) (Info, error) {
	return Info{Format: "rows", Width: d.w, Height: d.h, NumFrames: 1, BitDepth: 8,
		FrameInfo: []FrameInfo{{Width: d.w, Height: d.h}}}, nil
}
func (d *rowsDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	return nil, &UnsupportedError{Format: "rows", Feature: "whole-frame decode"}
}

func (d *rowsDecoder) DecodeRows(data []byte, req *DecodeRequest, frame, rows int, yield func(*Pixmap) error) (bool, error) {
	r := req.Region
	if r.Empty() {
		r = image.Rect(0, 0, d.w, d.h)
	}
	band := func(y0, y1, w int) *Pixmap {
		pm := NewPixmap(image.Rect(0, 0, w, y1-y0), Gray8)
		pm.Rect = pm.Rect.Add(image.Pt(0, y0))
		return pm
	}
	for y := 0; y < r.Dy(); y += 4 {
		y1 := min(y+4, r.Dy())
		var b *Pixmap
		switch {
		case d.mode == "order" && y == 8:
			b = band(y+1, y1+1, r.Dx()) // skips a row
		case d.mode == "overrun" && y1 == r.Dy():
			b = band(y, y1+3, r.Dx())
		case d.mode == "width":
			b = band(y, y1, r.Dx()+1)
		case d.mode == "empty" && y == 4:
			b = band(y, y, r.Dx())
		default:
			b = band(y, y1, r.Dx())
		}
		if err := yield(b); err != nil {
			return true, err
		}
	}
	return true, nil
}

// The core refuses bands a plug-in decoder delivers out of order, past the end
// of the region, at the wrong width or empty, on both routes that use them.
func TestRowDecoderBandsAreChecked(t *testing.T) {
	data := []byte("RWS1")
	for _, mode := range []string{"order", "overrun", "width", "empty"} {
		dec := &rowsDecoder{w: 20, h: 30, mode: mode}
		reg := testRegistry(Format{Name: "rows", Sniff: func(h []byte) bool { return len(h) >= 4 && string(h[:4]) == "RWS1" }, Decoder: dec})
		_, err := DecodeBytes(data, WithRegistry(reg), WithRegion(image.Rect(0, 0, 20, 30)))
		if !errors.Is(err, ErrOperation) {
			t.Errorf("%s through a region decode: err = %v, want ErrOperation", mode, err)
		}
		s, err := Open(data, WithRegistry(reg))
		if err != nil {
			t.Fatal(err)
		}
		var got error
		for _, e := range s.Bands(0, image.Rectangle{}, 4) {
			if e != nil {
				got = e
			}
		}
		if !errors.Is(got, ErrOperation) {
			t.Errorf("%s through Source.Bands: err = %v, want ErrOperation", mode, got)
		}
	}
	// A well-behaved decoder still works, for the whole frame and a region.
	dec := &rowsDecoder{w: 20, h: 30}
	reg := testRegistry(Format{Name: "rows", Sniff: func(h []byte) bool { return len(h) >= 4 && string(h[:4]) == "RWS1" }, Decoder: dec})
	img, err := DecodeBytes(data, WithRegistry(reg), WithRegion(image.Rect(2, 3, 12, 25)))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 10 || b.Dy() != 22 {
		t.Errorf("region decode is %v", b)
	}
}
