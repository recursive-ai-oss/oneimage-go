package pdf

import "recursiveai.org/go/onepdf/device"

// This file is the seam for patterns.
//
// paintFor calls patternPaint when a fill or stroke colour is in the Pattern
// space. c.Pattern is the pattern: for a tiling pattern c.Pattern.Cell is a
// Replayer of the cell in pattern space (Matrix maps pattern space to the
// frame's output space; d.post then maps that to pixels), and an uncoloured
// pattern's tint is c.TintColor(); a shading pattern carries c.Pattern.Shading.
// p is the paint to fill in: its alpha, blend mode and soft mask are those of
// the graphics state, and the result's src is the rowSource that gives the
// pattern's colour at a pixel. Return nil to paint nothing. Render a tile by
// replaying the cell into a pageDevice of its own (newPageDevice) sized to the
// tile, counting d.enter/d.leave against Limits.MaxPatternTileSide and
// MaxPatternCopies; keep finished tiles in d.pics-like caches.

// patternPaint builds the paint of a pattern colour. Patterns are not drawn
// yet, so such a paint draws nothing.
func (d *pageDevice) patternPaint(c device.Color, p *paint, st *device.State) *paint {
	return nil
}
