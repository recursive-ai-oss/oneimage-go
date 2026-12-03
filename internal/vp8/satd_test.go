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
