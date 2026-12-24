package jbig2

import "context"

// Limits bounds what a stream may ask for. Every field is checked against
// header values before the allocation or loop it guards. A zero field takes
// its default.
type Limits struct {
	// MaxPagePixels bounds the page bitmap (default 1<<28).
	MaxPagePixels int64
	// MaxDimension bounds the page width and height (default 65535).
	MaxDimension int
	// MaxSegments bounds segments in globals plus page data (default 131072).
	MaxSegments int
	// MaxReferred bounds the segments one segment refers to (default 65536).
	MaxReferred int
	// MaxSymbols bounds symbols one dictionary defines, exports or imports
	// (default 1<<20).
	MaxSymbols int
	// MaxSymbolPixels bounds the pixels in one symbol or pattern (default 1<<24).
	MaxSymbolPixels int64
	// MaxRetainedBytes bounds symbol and pattern bitmaps kept for later
	// segments (default 128 MiB).
	MaxRetainedBytes int64
	// MaxInstances bounds symbol instances drawn in a stream (default 1<<25).
	MaxInstances int64
	// MaxPlacedPixels bounds the pixels of the symbols and patterns drawn
	// into regions, one over another as they may be (default 1<<32). The
	// symbols a segment takes over from dictionaries count against
	// MaxInstances.
	MaxPlacedPixels int64
	// MaxDecodedPixels bounds the pixels allocated and decoded in total
	// (default 1<<29).
	MaxDecodedPixels int64
	// MaxTableLines bounds the lines of a custom Huffman table (default 65536).
	MaxTableLines int
	// MaxPixelsPerByte bounds the declared pixels of a region per byte of its
	// coded data (default 1<<20).
	MaxPixelsPerByte int64
	// MaxPatterns bounds the patterns in a dictionary (default 65536).
	MaxPatterns int
	// MaxHalftoneCells bounds the cells of a halftone grid (default 1<<24).
	MaxHalftoneCells int64
	// Context, when set, stops the decode early with the context's error: it is
	// checked between segments and every few rows of a region.
	Context context.Context
}

// DefaultLimits returns the default limits.
func DefaultLimits() Limits { return Limits{}.withDefaults() }

func (l Limits) withDefaults() Limits {
	if l.MaxPagePixels <= 0 {
		l.MaxPagePixels = 1 << 28
	}
	if l.MaxDimension <= 0 {
		l.MaxDimension = 65535
	}
	if l.MaxSegments <= 0 {
		l.MaxSegments = 131072
	}
	if l.MaxReferred <= 0 {
		l.MaxReferred = 65536
	}
	if l.MaxSymbols <= 0 {
		l.MaxSymbols = 1 << 20
	}
	if l.MaxSymbolPixels <= 0 {
		l.MaxSymbolPixels = 1 << 24
	}
	if l.MaxRetainedBytes <= 0 {
		l.MaxRetainedBytes = 128 << 20
	}
	if l.MaxInstances <= 0 {
		l.MaxInstances = 1 << 25
	}
	if l.MaxPlacedPixels <= 0 {
		l.MaxPlacedPixels = 1 << 32
	}
	if l.MaxDecodedPixels <= 0 {
		l.MaxDecodedPixels = 1 << 29
	}
	if l.MaxTableLines <= 0 {
		l.MaxTableLines = 65536
	}
	if l.MaxPixelsPerByte <= 0 {
		l.MaxPixelsPerByte = 1 << 20
	}
	if l.MaxPatterns <= 0 {
		l.MaxPatterns = 65536
	}
	if l.MaxHalftoneCells <= 0 {
		l.MaxHalftoneCells = 1 << 24
	}
	return l
}

// cancelled returns the context's error once it is done.
func (l *Limits) cancelled() error {
	if l.Context == nil {
		return nil
	}
	return l.Context.Err()
}
