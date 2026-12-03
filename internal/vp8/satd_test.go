package vp8

import (
	"math/rand"
	"testing"
)

// The direct rank scores of the constant-prediction modes must equal what
// predicting the block and running satd4 gives.
func TestSatdDirectModes(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	yw := make([]byte, 5*ybps+ybps)
	src := make([]byte, 4*32)
	for iter := 0; iter < 2000; iter++ {
		for i := range yw {
			yw[i] = byte(rng.Intn(256))
		}
		for i := range src {
			src[i] = byte(rng.Intn(256))
		}
		o := ybps + 1
		hs := newSatdSource(src, 32, yw, o, ybps)
		for _, m := range []uint8{bDC, bVE, bHE} {
			got, ok := hs.cost(m)
			if !ok {
				t.Fatalf("mode %d has no direct score", m)
			}
			predict4(m, yw, o, ybps)
			if want := satd4(src, 32, yw[o:], ybps); got != want {
				t.Fatalf("mode %d: direct %d, predicted %d", m, got, want)
			}
		}
		if _, ok := hs.cost(bTM); ok {
			t.Fatal("TM has no direct score")
		}
	}
}

// The whole-macroblock mode scores must equal predicting each mode and
// summing satd4 over the sixteen blocks.
func TestRankI16(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	yw := make([]byte, 17*ybps+ybps)
	src := make([]byte, 16*48)
	for iter := 0; iter < 400; iter++ {
		for i := range yw {
			yw[i] = byte(rng.Intn(256))
		}
		for i := range src {
			src[i] = byte(rng.Intn(256))
		}
		haveLeft, haveTop := iter&1 == 0, iter&2 == 0
		got := rankI16(yw, src, 48, haveLeft, haveTop)
		for i, m := range []int{dcPred, tmPred, vPred, hPred} {
			predictBlock(yw, ybps, 16, m, haveLeft, haveTop)
			want := 0
			for j := 0; j < 16; j++ {
				o := (j>>2*4+1)*ybps + (j&3)*4 + 1
				want += satd4(src[(j>>2)*4*48+(j&3)*4:], 48, yw[o:], ybps)
			}
			if got[i] != want {
				t.Fatalf("mode %d (left %v top %v): ranked %d, measured %d", m, haveLeft, haveTop, got[i], want)
			}
		}
	}
}
