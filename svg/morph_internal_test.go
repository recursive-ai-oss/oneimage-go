package svg

import (
	"math/rand/v2"
	"testing"
)

// extremes gives what looking at every pixel of each window gives.
func TestExtremesMatchesEveryWindow(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		n, count, rad := 1+rng.IntN(20), 1+rng.IntN(3), 1+rng.IntN(24)
		dilate := rng.IntN(2) == 0
		src := make([]float32, 4*n*count)
		for i := range src {
			src[i] = float32(rng.IntN(9)) / 8
		}
		got := make([]float32, len(src))
		extremes(src, got, n, count, 4, 4*n, rad, dilate)
		for l := range count {
			for i := range n {
				for c := range 4 {
					var want float32
					for k := i - rad; k <= i+rad; k++ {
						var v float32
						if k >= 0 && k < n {
							v = src[4*(l*n+k)+c]
						}
						if k == i-rad || dilate && v > want || !dilate && v < want {
							want = v
						}
					}
					if g := got[4*(l*n+i)+c]; g != want {
						t.Fatalf("n=%d rad=%d dilate=%v at %d,%d: got %v, want %v", n, rad, dilate, i, c, g, want)
					}
				}
			}
		}
	}
}
