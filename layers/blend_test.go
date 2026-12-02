package layers

import (
	"math/rand"
	"recursiveai.org/go/oneimage"
	"testing"
)

// The 8-bit row blend must give exactly what the general float path gives.
func TestBlendRowU8MatchesFloatPath(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	const n = 4096
	c := &lctx{sn: &DocumentSnapshot{}, maxv: 255, inv: 1.0 / 255}
	for _, op := range []float32{1, 0.5, 0.37, 0.999, 0.003} {
		for _, withCov := range []bool{false, true} {
			src := make([]uint8, 4*n)
			content := make([]float32, 4*n)
			dst, want := make([]float32, 4*n), make([]float32, 4*n)
			var cov []float32
			if withCov {
				cov = make([]float32, n)
				for i := range cov {
					cov[i] = rng.Float32()
				}
			}
			for i := range src {
				switch rng.Intn(4) {
				case 0:
					src[i] = 255
				case 1:
					src[i] = 0
				default:
					src[i] = uint8(rng.Intn(256))
				}
				content[i] = float32(src[i]) * (1.0 / 255)
				dst[i] = float32(rng.Intn(256)) * (1.0 / 255)
			}
			for i := 0; i < n; i += 3 { // some opaque and some empty backdrop pixels
				dst[4*i+3] = 1
			}
			for i := 1; i < n; i += 5 {
				dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = 0, 0, 0, 0
			}
			copy(want, dst)
			c.blendOnto(want, content, cov, oneimage.BlendNormal, oneimage.CompSrcOver, op)
			blendRowU8Doc8(dst, src, cov, op)
			for i := range want {
				if dst[i] != want[i] {
					t.Fatalf("op %v cov %v: sample %d is %v, want %v", op, withCov, i, dst[i], want[i])
				}
			}
		}
	}
}
