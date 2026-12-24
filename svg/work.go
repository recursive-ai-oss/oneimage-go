package svg

import (
	"image"
	"math"
)

// A render is bounded by the pixels it paints in all, however they come to be
// painted: every copy that use, markers and patterns make counts again, and so
// does every offscreen layer, mask and filter step. The sum is held to
// Limits.MaxPaintPasses times the pixels of the picture, and never below
// freePaint.

const (
	// workFlush is how much a renderer counts before it adds to the sum the
	// bands of a render share.
	workFlush = 1 << 20
	// workPoint is what one point of a flattened outline counts, for the edge
	// it adds to the rasteriser.
	workPoint = 16
	// workShape is what any painted shape, buffer or filter primitive counts
	// besides.
	workShape = 256
	// strokeFreeCrossings is how many crossings of one stroke outline with
	// itself cost nothing extra, and workCrossing what each one after that
	// counts; strokeFreeTests and workTests (tests to the pixel) likewise
	// for the pairs of edges looked at.
	strokeFreeCrossings = 1 << 16
	workCrossing        = 1 << 8
	strokeFreeTests     = 1 << 24
	workTests           = 4
)

// freePaint is what any picture may paint, however small. Tests lower it.
var freePaint int64 = 1 << 29

// paintBudget is what a render of a width x height picture may paint.
func paintBudget(passes, width, height int) int64 {
	pixels := max(1, int64(width)*int64(height))
	if int64(passes) > math.MaxInt64/pixels {
		return math.MaxInt64
	}
	return max(freePaint, int64(passes)*pixels)
}

// charge counts n painted pixels.
func (r *renderer) charge(n int64) error {
	r.pending += n
	if r.pending < workFlush {
		return nil
	}
	return r.flushWork()
}

// chargeArea counts a buffer of the pixels of rc, and what making one costs
// however small it is.
func (r *renderer) chargeArea(rc image.Rectangle) error {
	return r.charge(int64(rc.Dx())*int64(rc.Dy()) + workShape)
}

// flushWork adds what is pending to the render's sum and reports a sum beyond
// the limit, or a context that is done.
func (r *renderer) flushWork() error {
	total := r.budget.painted.Add(r.pending)
	r.pending = 0
	if max := max(r.budget.maxPaint, freePaint); total > max {
		// Which band passes the limit first varies; the report does not.
		return errLimit("painted pixels", max+1, max)
	}
	return r.cancelled()
}
