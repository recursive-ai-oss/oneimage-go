package pdf

import "recursiveai.org/go/onepdf/device"

// This file is the seam for transparency: groups, soft masks, blend modes and
// knockout.
//
// What it receives:
//   - BeginGroup(g, st): g is the group (box, isolated, knockout, colour
//     space) in the user space of st.CTM; st.FillAlpha, st.Blend and
//     st.SoftMask apply to the group as a whole when it is composited by
//     EndGroup, and the content inside starts from fresh values of those.
//   - paint.blend and paint.mask: every paint (fill, stroke, image, pattern)
//     carries the blend mode and soft mask of its graphics state. compositeRow
//     hands a paint with either set to compositeAdvanced, which must lay it
//     over the surface the way ISO 32000-2 11.3 and 11.6.5 say.
//   - device.SoftMask: Content is a Replayer of the mask group in output
//     space; replay it into a pageDevice of its own to render the mask.
//
// What to use: d.surf is the paint target; a group draws on a new surface of
// the page's size (newSurface(d.w, d.h)) swapped in for d.surf, and EndGroup
// composites it over the previous target through the clip that was in force at
// BeginGroup (d.topClip()), with d.enter/d.leave counting the nesting limit.
// Per-state data goes in groupState, which pageDevice embeds as d.g.
// compositeSimple(s, y, x0, cov, p) is the plain source-over of one row onto
// any surface; forCoverage and fillFlat rasterise a shape through the clip;
// d.colours.rgb converts colours to sRGB.

// groupState holds what the open transparency groups need.
type groupState struct {
	// counted has one entry per open group: whether it was counted against
	// the nesting limit (one that was refused is not left again).
	counted []bool
}

// BeginGroup opens a transparency group. It is counted against the nesting
// limit; it is not drawn as a group yet: its content is painted straight onto
// the current surface.
func (d *pageDevice) BeginGroup(g *device.Group, st *device.State) {
	d.g.counted = append(d.g.counted, d.enter())
}

// EndGroup closes the group opened by the matching BeginGroup.
func (d *pageDevice) EndGroup() {
	if n := len(d.g.counted); n > 0 {
		if d.g.counted[n-1] {
			d.leave()
		}
		d.g.counted = d.g.counted[:n-1]
	}
}

// compositeAdvanced lays a paint with a blend mode or soft mask over row y.
// Until blending is built it is the plain source-over.
func (d *pageDevice) compositeAdvanced(y, x0 int, cov []float32, p *paint) {
	d.compositeSimple(d.surf, y, x0, cov, p)
}
