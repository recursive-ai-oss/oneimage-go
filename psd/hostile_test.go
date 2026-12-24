package psd_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/psd"
)

var be = binary.BigEndian

type testLayer struct {
	w, h   int // the layer's rectangle, at the canvas's corner
	alpha  []byte
	blocks []byte
}

// layeredPSD is a w x h RGB document with the layers and no merged image.
func layeredPSD(w, h int, layers []testLayer) []byte {
	var records, channels []byte
	for _, l := range layers {
		for _, v := range []int{0, 0, l.h, l.w} {
			records = be.AppendUint32(records, uint32(v))
		}
		if l.alpha == nil {
			records = be.AppendUint16(records, 0)
		} else {
			records = be.AppendUint16(records, 1)
			records = be.AppendUint16(records, 0xffff)
			records = be.AppendUint32(records, uint32(len(l.alpha)))
			channels = append(channels, l.alpha...)
		}
		extra := append(make([]byte, 8), 1, 'L', 0, 0)
		extra = append(extra, l.blocks...)
		records = append(records, "8BIMnorm\xff\x00\x00\x00"...)
		records = be.AppendUint32(records, uint32(len(extra)))
		records = append(records, extra...)
	}
	info := be.AppendUint16(nil, uint16(len(layers)))
	info = append(append(info, records...), channels...)
	if len(info)%2 != 0 {
		info = append(info, 0)
	}
	section := be.AppendUint32(nil, uint32(len(info)))
	section = append(append(section, info...), 0, 0, 0, 0)

	out := []byte("8BPS\x00\x01\x00\x00\x00\x00\x00\x00\x00\x03")
	out = be.AppendUint32(out, uint32(h))
	out = be.AppendUint32(out, uint32(w))
	out = append(out, 0, 8, 0, 3, 0, 0, 0, 0, 0, 0, 0, 0)
	out = be.AppendUint32(out, uint32(len(section)))
	return append(out, section...)
}

func taggedBlock(key string, data []byte) []byte {
	if len(data)%2 != 0 {
		data = append(data, 0)
	}
	b := append([]byte("8BIM"), key...)
	b = be.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

// squareMask is a vector mask of one square from the corner to side, a
// fraction of the document.
func squareMask(side float64) []byte {
	d := be.AppendUint32(be.AppendUint32(nil, 3), 0)
	d = append(be.AppendUint16(d, 0), make([]byte, 24)...)
	d[11] = 4 // the number of knots
	for _, p := range [][2]float64{{0, 0}, {side, 0}, {side, side}, {0, side}} {
		d = be.AppendUint16(d, 1)
		for range 3 {
			d = be.AppendUint32(d, uint32(p[1]*(1<<24)))
			d = be.AppendUint32(d, uint32(p[0]*(1<<24)))
		}
	}
	return taggedBlock("vmsk", d)
}

func decodeWith(data []byte, lim psd.Limits, opts ...oneimage.DecodeOption) error {
	r, err := oneimage.NewRegistry(psd.NewFormat(psd.WithLimits(lim)))
	if err != nil {
		return err
	}
	_, err = oneimage.DecodeBytes(data, append(opts, oneimage.WithRegistry(r))...)
	return err
}

func wantLimit(t *testing.T, err error, name string) {
	t.Helper()
	var le *oneimage.LimitError
	if !errors.As(err, &le) || le.Limit != name {
		t.Errorf("error %v, want the %q limit", err, name)
	}
}

// A vector mask is as large as its path, not as the document.
func TestVectorMaskSize(t *testing.T) {
	data := layeredPSD(4000, 4000, []testLayer{{blocks: append(taggedBlock("nvrt", nil), squareMask(0.01)...)}})
	f, err := psd.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	m := f.Document().Root().Layers()[0].Mask()
	if m == nil {
		t.Fatal("no mask")
	}
	r, pm := m.Offset(), m.Pixels()
	if pm.Rect.Dx() > 50 || pm.Rect.Dy() > 50 {
		t.Errorf("mask of %v at %v", pm.Rect, r)
	}
	at := func(x, y int) byte { return pm.Pix8[(y-r.Y)*pm.Stride+x-r.X] }
	if at(20, 20) != 255 || at(40, 40) != 0 {
		t.Errorf("mask values %d inside, %d outside", at(20, 20), at(40, 40))
	}
}

// Many masks over the whole canvas count against the total pixel limit.
func TestMaskPixelsCounted(t *testing.T) {
	var ls []testLayer
	for range 8 {
		ls = append(ls, testLayer{blocks: append(taggedBlock("nvrt", nil), squareMask(1)...)})
	}
	_, err := psd.Parse(layeredPSD(500, 500, ls), psd.WithImageLimits(oneimage.Limits{MaxTotalPixels: 1 << 20}))
	wantLimit(t, err, "total layer pixels")
}

// Layers that each cover a large canvas are refused before they are painted.
func TestPaintPasses(t *testing.T) {
	ls := make([]testLayer, 10)
	for i := range ls {
		ls[i].blocks = taggedBlock("nvrt", nil)
	}
	wantLimit(t, decodeWith(layeredPSD(8000, 8000, ls), psd.Limits{MaxPaintPasses: 5}), "painted pixels")
	if err := decodeWith(layeredPSD(64, 64, ls), psd.Limits{MaxPaintPasses: 1}); err != nil {
		t.Errorf("small canvas: %v", err)
	}
}

func TestZIPLayerBytes(t *testing.T) {
	var z bytes.Buffer
	z.Write([]byte{0, 2})
	w := zlib.NewWriter(&z)
	_, _ = w.Write(make([]byte, 1000*1000))
	_ = w.Close()
	data := layeredPSD(1000, 1000, []testLayer{{w: 1000, h: 1000, alpha: z.Bytes()}})
	wantLimit(t, decodeWith(data, psd.Limits{MaxZIPLayerBytes: 1 << 16}), "ZIP layer bytes")
	for _, lim := range []psd.Limits{{}, {MaxZIPLayerBytes: -1}} {
		if err := decodeWith(data, lim); err != nil {
			t.Errorf("%+v: %v", lim, err)
		}
	}
}
