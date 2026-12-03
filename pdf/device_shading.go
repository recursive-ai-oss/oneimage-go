package pdf

import "recursiveai.org/go/onepdf/device"

// This file is the seam for shadings.
//
// PaintShading(sh, st) is the sh operator: paint the shading over the whole
// clip in force with st's alpha, blend mode and soft mask, st.CTM mapping the
// shading's space to the frame (d.matrix(st.CTM) gives it as the engine's
// matrix). A shading pattern (see device_pattern.go) uses the same colour
// function through a rowSource: fillRow gives the straight RGBA of a run of
// pixels, and fillFlat/compositeRow lay it over the surface. Use
// d.colours.rgb for the colours the shading's function produces; build the
// area of the whole clip from d.topClip().box.

// PaintShading paints a shading over the current clip. Not drawn yet.
func (d *pageDevice) PaintShading(sh *device.Shading, st *device.State) {}
