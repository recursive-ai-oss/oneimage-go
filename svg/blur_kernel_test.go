package svg

import (
	"math"
	"testing"
)

// The exact Gaussian is normalised in double precision, so a flat region
// stays exactly as bright as it was and an impulse becomes the correctly
// rounded Gaussian (Filter Effects 1 section 13.1, feGaussianBlur).
func TestExactGaussianKeepsFlatRegionsAndImpulses(t *testing.T) {
	for _, sigma := range []float64{0.7, 1.3, 1.7, 2.4, 3.1, 5.9} {
		const n = 64
		line := make([]float32, 4*n)
		for i := range line {
			line[i] = 0.3
		}
		blur1D(line, n, 4, sigma, 6)
		mid := n / 2
		for c := 0; c < 4; c++ {
			if got := line[4*mid+c]; got != 0.3 {
				t.Errorf("sigma %v: flat 0.3 became %v", sigma, got)
			}
		}

		imp := make([]float32, 4*n)
		imp[4*mid] = 1
		blur1D(imp, n, 4, sigma, 6)
		rad := int(math.Ceil(sigma * 3))
		var sum float64
		for k := -rad; k <= rad; k++ {
			sum += math.Exp(-float64(k*k) / (2 * sigma * sigma))
		}
		for k := -rad; k <= rad; k++ {
			want := float32(math.Exp(-float64(k*k)/(2*sigma*sigma)) / sum)
			if got := imp[4*(mid+k)]; got != want {
				t.Fatalf("sigma %v tap %d: got %v want %v", sigma, k, got, want)
			}
		}
	}
}
