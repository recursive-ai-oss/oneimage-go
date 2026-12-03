package vp8l

import "testing"

// Every predictor mode, applied through the per-mode loops, must give what the
// general predict function gives pixel by pixel (RFC 9649 section 4.1).
func TestInversePredictorAllModes(t *testing.T) {
	const w, h, bits = 37, 19, 2
	tw, th := subSize(w, bits), subSize(h, bits)
	x := uint32(7)
	rnd := func() uint32 { x = x*1664525 + 1013904223; return x }
	data := make([]uint32, tw*th)
	for i := range data {
		data[i] = (uint32(i) % 16) << 8 // all 16 modes appear
	}
	res := make([]uint32, w*h)
	for i := range res {
		res[i] = rnd()
	}
	got := append([]uint32(nil), res...)
	inversePredictor(got, w, h, bits, data)

	want := append([]uint32(nil), res...)
	want[0] = addPixels(want[0], 0xff000000)
	for i := 1; i < w; i++ {
		want[i] = addPixels(want[i], want[i-1])
	}
	for y := 1; y < h; y++ {
		want[y*w] = addPixels(want[y*w], want[(y-1)*w])
		for xx := 1; xx < w; xx++ {
			mode := data[(y>>bits)*tw+xx>>bits] >> 8 & 0xf
			i := y*w + xx
			want[i] = addPixels(want[i], predict(mode, want[i-1], want[i-w], want[i-w+1], want[i-w-1]))
		}
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("pixel %d (x %d, y %d, mode %d): got %08x, want %08x", i, i%w, i/w, data[(i/w>>bits)*tw+i%w>>bits]>>8&0xf, got[i], want[i])
		}
	}
}
