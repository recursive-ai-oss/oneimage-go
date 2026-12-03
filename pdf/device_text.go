package pdf

import "recursiveai.org/go/onepdf/device"

// This file is the seam for text.
//
// ShowText(run, st) draws one shown string: run.Mode says fill, stroke, both,
// invisible or clip-only; each glyph has an outline in em space (set because
// the interpreter is asked for outlines) and a position, st.CTM maps text
// space to the frame, and the fill and stroke colours, line parameters and
// alphas are those of st. Build a path per glyph and paint it the way
// FillPath and StrokePath do (paintFor, shape.FillFlat, fillFlat).
//
// ClipText(runs, st) intersects the clip with the glyphs of runs and must
// push exactly one clip, which the matching PopClip removes: build the glyph
// area as a geom.Flat and use d.intersectClip(&fl, rule) and d.pushClip.
// Type 3 glyph procedures are bracketed by BeginType3Glyph/EndType3Glyph; their
// content arrives through the ordinary path, image and shading calls between the
// two, with st.CTM already holding the glyph matrix.

// ShowText draws one shown string. Text is not drawn yet.
func (d *pageDevice) ShowText(run *device.GlyphRun, st *device.State) {}

// ClipText intersects the clip with the glyphs of runs. Until text is drawn
// the clip is left as it is, so the matching PopClip stays balanced.
func (d *pageDevice) ClipText(runs []*device.GlyphRun, st *device.State) {
	d.pushClip(*d.topClip())
}

// BeginType3Glyph opens a Type 3 glyph procedure.
func (d *pageDevice) BeginType3Glyph(g *device.Type3Glyph, st *device.State) {}

// EndType3Glyph closes it.
func (d *pageDevice) EndType3Glyph() {}
