package pdf

import (
	"recursiveai.org/go/onepdf/device"
)

// patternPaint builds the paint of a pattern colour (8.7). A shading pattern
// paints the shading with the pattern's matrix, its Background filling what
// the shading leaves open; a tiling pattern paints a tile rendered from its
// cell (pattern_tile.go). The result is nil for a pattern that cannot be
// painted, which then draws nothing.
func (d *pageDevice) patternPaint(c device.Color, p *paint, st *device.State) *paint {
	pat := c.Pattern
	if pat == nil || d.err != nil {
		return nil
	}
	switch pat.Kind {
	case device.ShadingPattern:
		src := d.newShadingSource(pat.Shading, d.matrix(pat.Matrix), true)
		if src == nil {
			return nil
		}
		p.src = src
	case device.TilingPattern:
		src := d.tileSource(pat, c)
		if src == nil {
			return nil
		}
		p.src = src
	default:
		return nil
	}
	return p
}
