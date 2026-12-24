package svg

import "image"

// A render is bounded by the pixels it paints in all, however they come to be
// painted: every copy that use, markers and patterns make counts again, and so
// does every offscreen layer, mask and filter step. The sum is held to
// Limits.MaxPaintedPixels.

const (
	// workFlush is how much a renderer counts before it adds to the sum the
	// bands of a render share.
	workFlush = 1 << 20
	// workPoint is what one point of a flattened outline counts, for the edge
	// it adds to the rasteriser.
	workPoint = 16
	// workShape is what any painted shape counts besides.
	workShape = 256
)

// charge counts n painted pixels.
func (r *renderer) charge(n int64) error {
	r.pending += n
	if r.pending < workFlush {
		return nil
	}
	return r.flushWork()
}

// chargeArea counts a buffer of the pixels of rc.
func (r *renderer) chargeArea(rc image.Rectangle) error {
	return r.charge(int64(rc.Dx()) * int64(rc.Dy()))
}

// flushWork adds what is pending to the render's sum and reports a sum beyond
// the limit, or a context that is done.
func (r *renderer) flushWork() error {
	total := r.budget.painted.Add(r.pending)
	r.pending = 0
	if max := r.lim.MaxPaintedPixels; total > max {
		// Which band passes the limit first varies; the report does not.
		return errLimit("painted pixels", max+1, max)
	}
	return r.cancelled()
}
