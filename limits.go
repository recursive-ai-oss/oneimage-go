package oneimage

import "math"

// Limits bounds what a decoder may allocate and read. Every limit is checked
// against headers before memory is allocated, so a tiny hostile file cannot
// make a decoder reserve gigabytes. A zero field takes its default; a negative
// field turns that limit off (the hard caps below still apply).
//
// The defaults are DefaultLimits; [UnrestrictedLimits] lifts all of them.
type Limits struct {
	// MaxDimension bounds width and height. Default 65535.
	MaxDimension int
	// MaxPixels bounds width*height of one frame. Default 1<<28.
	MaxPixels int64
	// MaxTotalPixels bounds the pixels of all frames of one image. Default 1<<30.
	MaxTotalPixels int64
	// MaxFrames bounds the number of frames. Default 1000.
	MaxFrames int
	// MaxMetadataBytes bounds the decoded size of all metadata blobs (ICC,
	// Exif, XMP, text) of one image. Default 16 MiB.
	MaxMetadataBytes int64
	// MaxExpansionRatio bounds decompressed bytes per compressed byte for
	// deflate, LZW and similar. Default 1100, just above deflate's own
	// maximum of about 1032.
	MaxExpansionRatio float64
	// MaxInputBytes bounds how much a reader is drained into memory by Decode
	// and Identify. Default 1 GiB.
	MaxInputBytes int64
}

// Hard caps that apply even to [UnrestrictedLimits], so sizes always fit the
// int arithmetic the library uses.
// noRatioCap is a ratio so large it never triggers; it keeps Resolved
// idempotent, since zero means "default".
const noRatioCap = 1e18

const (
	hardMaxDimension = 1 << 24
	hardMaxPixels    = 1 << 32
)

// DefaultLimits returns the limits applied when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxDimension:      65535,
		MaxPixels:         1 << 28,
		MaxTotalPixels:    1 << 30,
		MaxFrames:         1000,
		MaxMetadataBytes:  16 << 20,
		MaxExpansionRatio: 1100,
		MaxInputBytes:     1 << 30,
	}
}

// UnrestrictedLimits returns limits that are off, apart from the hard caps of
// 1<<24 pixels per side and 1<<32 pixels per frame.
func UnrestrictedLimits() Limits {
	return Limits{
		MaxDimension:      -1,
		MaxPixels:         -1,
		MaxTotalPixels:    -1,
		MaxFrames:         -1,
		MaxMetadataBytes:  -1,
		MaxExpansionRatio: -1,
		MaxInputBytes:     -1,
	}
}

// Resolved returns the limits with defaults filled in and "off" values turned
// into the hard caps (or, for the others, a value too large to matter). Codec
// authors call it once at the start of a decode.
func (l Limits) Resolved() Limits {
	d := DefaultLimits()
	if l.MaxDimension == 0 {
		l.MaxDimension = d.MaxDimension
	}
	if l.MaxDimension < 0 || l.MaxDimension > hardMaxDimension {
		l.MaxDimension = hardMaxDimension
	}
	if l.MaxPixels == 0 {
		l.MaxPixels = d.MaxPixels
	}
	if l.MaxPixels < 0 || l.MaxPixels > hardMaxPixels {
		l.MaxPixels = hardMaxPixels
	}
	if l.MaxTotalPixels == 0 {
		l.MaxTotalPixels = d.MaxTotalPixels
	}
	if l.MaxTotalPixels < 0 {
		l.MaxTotalPixels = math.MaxInt64
	}
	if l.MaxFrames == 0 {
		l.MaxFrames = d.MaxFrames
	}
	if l.MaxFrames < 0 {
		l.MaxFrames = math.MaxInt32
	}
	if l.MaxMetadataBytes == 0 {
		l.MaxMetadataBytes = d.MaxMetadataBytes
	}
	if l.MaxMetadataBytes < 0 {
		l.MaxMetadataBytes = math.MaxInt64
	}
	if l.MaxExpansionRatio == 0 {
		l.MaxExpansionRatio = d.MaxExpansionRatio
	}
	if l.MaxExpansionRatio < 0 {
		l.MaxExpansionRatio = noRatioCap
	}
	if l.MaxInputBytes == 0 {
		l.MaxInputBytes = d.MaxInputBytes
	}
	if l.MaxInputBytes < 0 {
		l.MaxInputBytes = math.MaxInt64
	}
	return l
}

// CheckFrame verifies a frame size against the limits (the receiver must be
// [Limits.Resolved]) and returns a [*LimitError] when it is too large. format
// names the codec for the error message.
func (l Limits) CheckFrame(format string, width, height int) error {
	if width <= 0 || height <= 0 {
		return &FormatError{Format: format, Msg: "empty image"}
	}
	if width > l.MaxDimension {
		return &LimitError{Format: format, Limit: "width", Value: int64(width), Max: int64(l.MaxDimension)}
	}
	if height > l.MaxDimension {
		return &LimitError{Format: format, Limit: "height", Value: int64(height), Max: int64(l.MaxDimension)}
	}
	px := int64(width) * int64(height)
	if px > l.MaxPixels {
		return &LimitError{Format: format, Limit: "pixels per frame", Value: px, Max: l.MaxPixels}
	}
	return nil
}

// CheckTotal verifies that frames frames of the given size stay within the
// frame-count and total-pixel limits (the receiver must be resolved).
func (l Limits) CheckTotal(format string, frames, width, height int) error {
	if frames > l.MaxFrames {
		return &LimitError{Format: format, Limit: "frames", Value: int64(frames), Max: int64(l.MaxFrames)}
	}
	total := int64(frames) * int64(width) * int64(height)
	if total > l.MaxTotalPixels || total < 0 {
		return &LimitError{Format: format, Limit: "total pixels", Value: total, Max: l.MaxTotalPixels}
	}
	return nil
}
