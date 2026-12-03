package vp8

import (
	"math"
	"math/rand"
	"testing"
)

func testSource(w, h int, seed int64) *Source {
	rng := rand.New(rand.NewSource(seed))
	rgba := make([]byte, 4*w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := 4 * (y*w + x)
			rgba[o] = byte(128 + 100*math.Sin(float64(x)/9) + float64(rng.Intn(9)))
			rgba[o+1] = byte(128 + 100*math.Sin(float64(y)/7+float64(x)/23) + float64(rng.Intn(9)))
			rgba[o+2] = byte((x*y)/5 + rng.Intn(5))
			rgba[o+3] = 255
		}
	}
	return NewSource(rgba, 4*w, w, h, false, 0)
}

func psnrYUV(a *Source, f *Frame) float64 {
	var se float64
	n := 0
	for y := 0; y < a.Height; y++ {
		for x := 0; x < a.Width; x++ {
			d := float64(a.Y[y*a.YStride+x]) - float64(f.Y[y*f.YStride+x])
			se += d * d
			n++
		}
	}
	if se == 0 {
		return 99
	}
	return 10 * math.Log10(255*255/(se/float64(n)))
}

func TestBoolCoderRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	n := 20000
	probs := make([]uint8, n)
	bitsIn := make([]int, n)
	w := newBoolWriter()
	for i := range probs {
		probs[i] = uint8(1 + rng.Intn(255))
		if rng.Intn(256) >= int(probs[i]) {
			bitsIn[i] = 1
		}
		w.bit(probs[i], bitsIn[i])
	}
	r := newBoolReader(w.finish())
	for i := range probs {
		if got := r.bit(probs[i]); got != bitsIn[i] {
			t.Fatalf("bit %d: got %d want %d", i, got, bitsIn[i])
		}
	}
	if r.eof {
		t.Fatal("reader hit the end of a complete partition")
	}
}

func TestTransformRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for it := 0; it < 200; it++ {
		var res [16]int
		for i := range res {
			res[i] = rng.Intn(121) - 60
		}
		var co [16]int
		fdct(&res, &co)
		var c16 [16]int16
		for i, v := range co {
			c16[i] = int16(v)
		}
		pred := make([]byte, 16)
		for i := range pred {
			pred[i] = 128
		}
		idctAdd(pred, 0, 4, &c16)
		for i := range pred {
			if d := int(pred[i]) - 128 - res[i]; d < -1 || d > 1 {
				t.Fatalf("block %d: dct round trip off by %d at %d", it, d, i)
			}
		}
	}
}

func TestWHTRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for it := 0; it < 200; it++ {
		var dc, y2 [16]int
		for i := range dc {
			dc[i] = rng.Intn(2001) - 1000
		}
		fwht(&dc, &y2)
		var in [16]int16
		for i, v := range y2 {
			in[i] = int16(v)
		}
		var blk [25][16]int16
		iwht(&in, &blk)
		for i := range dc {
			if d := int(blk[i][0]) - dc[i]; d < -2 || d > 2 {
				t.Fatalf("iteration %d: wht round trip off by %d", it, d)
			}
		}
	}
}

// With the loop filter off, a decoder reconstructs exactly what the encoder
// predicted from, whatever the modes, segments and efforts.
func TestEncoderDecoderAgree(t *testing.T) {
	for _, size := range [][2]int{{16, 16}, {37, 21}, {100, 70}} {
		src := testSource(size[0], size[1], 4)
		for _, q := range []int{0, 30, 75, 100} {
			for effort := 0; effort <= 6; effort += 2 {
				opt := EncodeOptions{Quality: q, Effort: effort, Segments: 4, SNS: 50}
				opt.FilterStrength = 0
				enc, data, err := encodeFrame(src, opt)
				if err != nil {
					t.Fatal(err)
				}
				f, err := Decode(data, 0, 0)
				if err != nil {
					t.Fatalf("%v q%d e%d: %v", size, q, effort, err)
				}
				if string(f.Y) != string(enc.f.Y) || string(f.U) != string(enc.f.U) || string(f.V) != string(enc.f.V) {
					t.Fatalf("%v q%d e%d: decoder output differs from the encoder's reconstruction", size, q, effort)
				}
				if p := psnrYUV(src, f); p < 20 {
					t.Fatalf("%v q%d e%d: PSNR %.1f", size, q, effort, p)
				}
				again, _ := Encode(src, opt)
				if string(again) != string(data) {
					t.Fatalf("%v q%d e%d: output differs between runs", size, q, effort)
				}
			}
		}
	}
}

func TestFilterSearchHelps(t *testing.T) {
	src := testSource(96, 64, 5)
	auto, _ := Encode(src, EncodeOptions{Quality: 30, Effort: 4, FilterStrength: -1})
	none, _ := Encode(src, EncodeOptions{Quality: 30, Effort: 4, FilterStrength: 0})
	fa, err := Decode(auto, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	fn, err := Decode(none, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if pa, pn := psnrYUV(src, fa), psnrYUV(src, fn); pa < pn {
		t.Fatalf("filter search lowered PSNR from %.2f to %.2f", pn, pa)
	}
}

func FuzzDecode(f *testing.F) {
	for _, s := range []struct{ w, h, q int }{{16, 16, 75}, {33, 17, 20}, {64, 48, 90}} {
		data, _ := Encode(testSource(s.w, s.h, 1), EncodeOptions{Quality: s.q, Effort: 4, FilterStrength: -1, Segments: 4, SNS: 50})
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		h, err := ParseHeader(data)
		if err != nil || h.Width*h.Height > 1<<20 {
			return // the container checks sizes against its limits first
		}
		fr, err := Decode(data, 0, 0)
		if err == nil && (len(fr.Y) < fr.YStride*fr.Height || fr.Width != h.Width) {
			t.Fatal("inconsistent frame")
		}
	})
}
