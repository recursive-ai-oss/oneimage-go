package oneimage

import (
	"math"
)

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
	// maximum of about 1032. It also bounds the decoded bytes of all the frames
	// of an animation, a multi-page TIFF or an icon together, once they pass
	// 1 GiB.
	MaxExpansionRatio float64
	// MaxInputBytes bounds how much a reader is drained into memory by Decode
	// and Identify. Default 1 GiB.
	MaxInputBytes int64
	// MaxFrameBytes bounds the memory of one decoded frame in bytes, checked by
	// decoders that build a frame from a declared size (see
	// [Limits.CheckFrameBytes]). Frames are held in memory in full, so the
	// pixel limit alone would let a 2^28-pixel RGBA frame take a gigabyte.
	// Default 512 MiB.
	MaxFrameBytes int64
	// MaxJPEGScanPasses bounds the work of a JPEG with many scans. Every scan
	// costs a pass over the blocks it covers however little data it holds. All
	// scans together may go over at most this many times the 8x8 blocks the
	// picture stores; a file within 1<<22 blocks in all is never refused, so
	// that small pictures may hold any script of scans. Ordinary progressive
	// files need fewer than ten passes. Default 100.
	MaxJPEGScanPasses int
}

// defaultMaxJPEGScanPasses is the default of [Limits.MaxJPEGScanPasses].
const defaultMaxJPEGScanPasses = 100

// Hard caps that apply even to [UnrestrictedLimits], so sizes always fit the
// int arithmetic the library uses.
// noRatioCap is a ratio so large it never triggers; it keeps Resolved
// idempotent, since zero means "default".
const noRatioCap = 1e18

const (
	hardMaxDimension = 1 << 24
	hardMaxPixels    = 1 << 32
)

// The hard caps as exported values: no limits, not even [UnrestrictedLimits],
// allow a side beyond HardMaxDimension or a frame of more than HardMaxPixels.
// The library holds frames in memory rather than in tiles, so its second cap
// is on pixels, not on a tile count.
const (
	HardMaxDimension = hardMaxDimension
	HardMaxPixels    = hardMaxPixels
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
		MaxFrameBytes:     512 << 20,
		MaxJPEGScanPasses: defaultMaxJPEGScanPasses,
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
		MaxFrameBytes:     -1,
		MaxJPEGScanPasses: -1,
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
	if l.MaxFrameBytes == 0 {
		l.MaxFrameBytes = d.MaxFrameBytes
	}
	if l.MaxFrameBytes < 0 {
		l.MaxFrameBytes = math.MaxInt64
	}
	if l.MaxJPEGScanPasses == 0 {
		l.MaxJPEGScanPasses = d.MaxJPEGScanPasses
	}
	if l.MaxJPEGScanPasses < 0 || l.MaxJPEGScanPasses > math.MaxInt32 {
		l.MaxJPEGScanPasses = math.MaxInt32
	}
	return l
}

// CheckFrame verifies a frame size against the limits (resolved first, so
// unset fields mean the defaults) and returns a [*LimitError] when it is too
// large. format names the codec for the error message.
func (l Limits) CheckFrame(format string, width, height int) error {
	l = l.Resolved()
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

// framesFreeBytes is the memory all frames of one file may take together
// whatever the file's size.
const framesFreeBytes = 1 << 30

// checkFramesBytes bounds the memory of all the frames a decode is about to
// keep, bytes in all, from input bytes of file. A few bytes can declare a
// frame as large as the canvas, so beyond framesFreeBytes the frames must
// also stay within the expansion ratio.
func (l Limits) checkFramesBytes(format string, bytes int64, input int) error {
	if bytes <= framesFreeBytes || float64(bytes) <= l.MaxExpansionRatio*float64(input) {
		return nil
	}
	allowed := max(framesFreeBytes, int64(l.MaxExpansionRatio*float64(input)))
	return &LimitError{Format: format, Limit: "expansion ratio", Value: bytes, Max: allowed}
}

// CheckTotal verifies that frames frames of the given size stay within the
// frame-count and total-pixel limits.
func (l Limits) CheckTotal(format string, frames, width, height int) error {
	l = l.Resolved()
	if frames > l.MaxFrames {
		return &LimitError{Format: format, Limit: "frames", Value: int64(frames), Max: int64(l.MaxFrames)}
	}
	total := int64(frames) * int64(width) * int64(height)
	if total > l.MaxTotalPixels || total < 0 {
		return &LimitError{Format: format, Limit: "total pixels", Value: total, Max: l.MaxTotalPixels}
	}
	return nil
}

// CheckFrameBytes verifies that a frame of the given size at bytesPerPixel
// stays within MaxFrameBytes and returns a
// [*LimitError] when it does not. Decoders call it, after CheckFrame, with the
// pixel size of the buffer they are about to allocate.
func (l Limits) CheckFrameBytes(format string, width, height, bytesPerPixel int) error {
	l = l.Resolved()
	n := int64(width) * int64(height) * int64(bytesPerPixel)
	if n > l.MaxFrameBytes || n < 0 {
		return &LimitError{Format: format, Limit: "frame bytes", Value: n, Max: l.MaxFrameBytes}
	}
	return nil
}
