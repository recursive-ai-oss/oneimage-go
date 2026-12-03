package oneimage

import (
	"fmt"
	"math"
)

// FitRenderSize resolves a requested raster size for a resolution-independent
// picture whose natural size is natW by natH (in pixels, possibly fractional).
// It is the rule behind [WithRenderSize], [DecodeRequest.RenderSize] and the
// render options of the svg and metafile packages:
//
//   - both sides zero: the natural size, each side rounded up;
//   - one side zero: that side follows the natural aspect ratio, rounded up;
//   - both sides given: used as they are (the picture is stretched to fit);
//   - a negative side: an error wrapping [ErrOperation].
//
// Every result side is at least 1. A natural size that is not positive and
// finite is treated as 1 by 1.
func FitRenderSize(natW, natH float64, reqW, reqH int) (w, h int, err error) {
	if reqW < 0 || reqH < 0 {
		return 0, 0, fmt.Errorf("%w: render size %dx%d must not be negative", ErrOperation, reqW, reqH)
	}
	if !(natW > 0) || !(natH > 0) || math.IsInf(natW, 0) || math.IsInf(natH, 0) {
		natW, natH = 1, 1
	}
	switch {
	case reqW == 0 && reqH == 0:
		return ceilSide(natW), ceilSide(natH), nil
	case reqW == 0:
		return ceilSide(float64(reqH) * natW / natH), reqH, nil
	case reqH == 0:
		return reqW, ceilSide(float64(reqW) * natH / natW), nil
	}
	return reqW, reqH, nil
}

// ceilSide rounds a side up to a whole pixel, at least 1; a hair of float
// noise above a whole number does not add a pixel. Values past 2^24, the
// largest side the library draws, saturate and the caller's limits reject them.
func ceilSide(v float64) int {
	switch {
	case !(v > 1):
		return 1
	case v > 1<<24:
		return 1 << 24
	}
	return int(math.Ceil(v - 1e-9))
}
