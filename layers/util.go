package layers

import (
	"fmt"
	"math"
	"runtime"

	"recursiveai.org/go/oneimage"
)

// lastBlendMode is the highest blend mode the library defines.
const lastBlendMode = oneimage.BlendLuminosity

func errNoPixels() error {
	return fmt.Errorf("%w: frame without pixels", oneimage.ErrOperation)
}

// workersFor turns a per-call cap into a goroutine count: positive values are
// used as given, 0 means the process-wide setting ([oneimage.SetParallelism])
// and a negative value means runtime.GOMAXPROCS.
func workersFor(par int) int {
	switch {
	case par > 0:
		return par
	case par < 0:
		return runtime.GOMAXPROCS(0)
	}
	return oneimage.Parallelism()
}

// toneS2L decodes an sRGB-encoded value to linear light (IEC 61966-2-1).
func toneS2L(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// toneL2S encodes linear light as sRGB, clamping to 0..1 first.
func toneL2S(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}
