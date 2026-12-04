package pdf

// Limits bound what one file may cost to draw, each checked against the value
// the file states before the memory is allocated. They apply together with
// the frame limits ([oneimage.WithLimits]) and the reader's own ([WithDocumentLimits]).
// They are set with [WithRenderLimits]. A zero field takes its default; a negative field removes that bound.
type Limits struct {
	// MaxFileBytes is the most bytes of file read. Default 1 GiB.
	MaxFileBytes int64
	// MaxImagePixels is the most pixels one image may have; a larger image
	// is skipped without being decoded. Default 2^26.
	MaxImagePixels int64
	// MaxNesting is the deepest nesting of transparency groups, soft masks
	// and pattern cells drawn at once; deeper content is an error matching
	// [oneimage.ErrLimit]. Default 24.
	MaxNesting int
	// MaxClipDepth is the most clips that may be active at once; one more is
	// an error matching [oneimage.ErrLimit]. Default 4096.
	MaxClipDepth int
	// MaxPatternTileSide is the longest side in pixels of a tiling pattern's
	// cell; a larger cell is drawn at a lower resolution. Default 2048.
	MaxPatternTileSide int
	// MaxPatternCopies is how many copies of a pattern cell are drawn into
	// the cell above it; further copies are not drawn. Default 64.
	MaxPatternCopies int
	// MaxCachedPixels is the budget of finished pictures (images as drawn,
	// pattern tiles) kept while a page is drawn. Default 2^26.
	MaxCachedPixels int64
	// MaxDecodedImagePixels is the most image pixels one page's drawing may
	// decode in total, an image counting each time it is decoded; beyond it
	// the page fails with an error matching [oneimage.ErrLimit]. Default 2^29.
	MaxDecodedImagePixels int64
}

// DefaultLimits returns the limits used when none are set.
func DefaultLimits() Limits {
	return Limits{
		MaxFileBytes: 1 << 30, MaxImagePixels: 1 << 26, MaxNesting: 24, MaxClipDepth: 4096,
		MaxPatternTileSide: 2048, MaxPatternCopies: 64, MaxCachedPixels: 1 << 26,
		MaxDecodedImagePixels: 1 << 29,
	}
}

// UnrestrictedLimits returns limits with every bound removed.
func UnrestrictedLimits() Limits {
	return Limits{
		MaxFileBytes: -1, MaxImagePixels: -1, MaxNesting: -1, MaxClipDepth: -1,
		MaxPatternTileSide: -1, MaxPatternCopies: -1, MaxCachedPixels: -1, MaxDecodedImagePixels: -1,
	}
}

// resolved fills zero fields with the defaults and turns negative ones into
// 0, which the internal checks read as no bound.
func (l Limits) resolved() Limits {
	d := DefaultLimits()
	f64 := func(v, def int64) int64 {
		switch {
		case v == 0:
			return def
		case v < 0:
			return 0
		}
		return v
	}
	fi := func(v, def int) int { return int(f64(int64(v), int64(def))) }
	return Limits{
		MaxFileBytes: f64(l.MaxFileBytes, d.MaxFileBytes), MaxImagePixels: f64(l.MaxImagePixels, d.MaxImagePixels),
		MaxNesting: fi(l.MaxNesting, d.MaxNesting), MaxClipDepth: fi(l.MaxClipDepth, d.MaxClipDepth),
		MaxPatternTileSide: fi(l.MaxPatternTileSide, d.MaxPatternTileSide), MaxPatternCopies: fi(l.MaxPatternCopies, d.MaxPatternCopies),
		MaxCachedPixels: f64(l.MaxCachedPixels, d.MaxCachedPixels), MaxDecodedImagePixels: f64(l.MaxDecodedImagePixels, d.MaxDecodedImagePixels),
	}
}
