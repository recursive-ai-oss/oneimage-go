package vp8

import (
	"math/rand"
	"testing"
)

// The filter search judges each sampled macroblock row on a small copy of it.
// That must give the squared error that filtering the sampled rows of a whole
// copy of the frame gives.
func TestSampledErrorsMatchWholeFrame(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	for _, size := range [][2]int{{200, 180}, {333, 421}, {96, 400}} {
		w, h := size[0], size[1]
		rgba := make([]byte, 4*w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				v := (x*3 + y*2) & 255
				for c := 0; c < 3; c++ {
					rgba[4*(y*w+x)+c] = byte(v + c*20 + rng.Intn(24))
				}
				rgba[4*(y*w+x)+3] = 255
			}
		}
		for _, workers := range []int{1, 3} {
			src := NewSource(rgba, 4*w, w, h, false, workers)
			e, _, err := encodeFrame(src, EncodeOptions{Quality: 60, Effort: 4, FilterStrength: -1, Segments: 4, SNS: 50, Workers: workers})
			if err != nil {
				t.Fatal(err)
			}
			step := e.filterStep()
			if step < 2 {
				t.Fatalf("%dx%d: step %d does not sample rows", w, h, step)
			}
			levels := []int{0, 1, 12, 30, 63}
			got := e.sampledErrors(levels, step)
			for i, level := range levels {
				filters := make([]mbFilter, len(e.mbs))
				for j := range e.mbs {
					mb := &e.mbs[j]
					filters[j] = makeFilter(level, e.opt.Sharpness, mb.ymode == bPred || mb.nonzero)
				}
				f := *e.f
				f.Y, f.U, f.V = append([]byte(nil), e.f.Y...), append([]byte(nil), e.f.U...), append([]byte(nil), e.f.V...)
				if level > 0 {
					applyLoopFilterRows(&f, e.mbw, e.mbh, filters, step)
				}
				if want := e.errorOf(&f, step); got[i] != want {
					t.Fatalf("%dx%d workers %d level %d: strips give %v, whole frame %v", w, h, workers, level, got[i], want)
				}
			}
		}
	}
}
