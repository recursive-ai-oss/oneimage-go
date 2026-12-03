package jpx

// Limits bounds what a codestream may ask for. Every field is checked against
// header values before the allocation or loop it guards; a zero field takes
// its default.
type Limits struct {
	// MaxPixels bounds width times height of the image (default 1<<28).
	MaxPixels int64
	// MaxDimension bounds width and height (default 65535).
	MaxDimension int
	// MaxComponents bounds the components (default 16384, the standard's own bound).
	MaxComponents int
	// MaxTiles bounds the tiles (default 65535, the standard's own bound).
	MaxTiles int
	// MaxBlocksPerTile bounds code-blocks plus precincts in one tile (default
	// 1<<21). Whatever the setting, a stream may not have more than 1<<16 plus
	// 256 per byte of input, so a short file cannot reserve a large tile
	// structure.
	MaxBlocksPerTile int
	// MaxExpansion bounds output samples (all components) per byte of input,
	// above a floor of 4 Msamples (default ratio 1100).
	MaxExpansion int64
	// MaxWorkingBytes bounds planes and one tile's coefficients (default 1 GiB).
	MaxWorkingBytes int64
	// MaxPassWork bounds the effort of the coding passes over the whole
	// decode: about 2 million units plus this many per byte of codestream
	// (default 2048). A unit is one coded symbol, or four samples scanned by
	// a pass. The count is kept as blocks decode, so a small file cannot
	// buy long runs of passes over empty or random data.
	MaxPassWork int64
	// MaxPOC bounds progression order changes (default 1024).
	MaxPOC int
	// MaxPackets bounds the positions the progression visits (default 1<<27).
	MaxPackets int64
	// MaxTileParts bounds the tile-parts (default 1000000).
	MaxTileParts int
	// MaxBitPlanes bounds the magnitude bit-planes (default 30).
	MaxBitPlanes int
}

// DefaultLimits returns the default limits.
func DefaultLimits() Limits { return Limits{}.withDefaults() }

func (l Limits) withDefaults() Limits {
	if l.MaxPixels <= 0 {
		l.MaxPixels = 1 << 28
	}
	if l.MaxDimension <= 0 {
		l.MaxDimension = 65535
	}
	if l.MaxComponents <= 0 {
		l.MaxComponents = 16384
	}
	if l.MaxTiles <= 0 {
		l.MaxTiles = 65535
	}
	if l.MaxBlocksPerTile <= 0 {
		l.MaxBlocksPerTile = 1 << 21
	}
	if l.MaxExpansion <= 0 {
		l.MaxExpansion = 1100
	}
	if l.MaxWorkingBytes <= 0 {
		l.MaxWorkingBytes = 1 << 30
	}
	if l.MaxPassWork <= 0 {
		l.MaxPassWork = 2048
	}
	if l.MaxPOC <= 0 {
		l.MaxPOC = 1024
	}
	if l.MaxPackets <= 0 {
		l.MaxPackets = 1 << 27
	}
	if l.MaxTileParts <= 0 {
		l.MaxTileParts = 1000000
	}
	if l.MaxBitPlanes <= 0 {
		l.MaxBitPlanes = 30
	}
	return l
}
