package pdf

import (
	"math"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
	"recursiveai.org/go/oneimage/internal/shape"
)

// Text (ISO 32000-2 9.3.6, 9.6.4).
//
// ShowText(run, st) draws one shown string: run.Mode says fill, stroke, both,
// invisible or clip-only; each glyph has an outline in em space and a position,
// and st carries the colours, line parameters and alphas. ClipText(runs, st)
// narrows the clip to the glyphs of a text object. Type 3 glyph procedures are
// bracketed by BeginType3Glyph/EndType3Glyph; their content arrives through the
// ordinary path, image and shading calls.

// maxTextPathCache is how many converted glyph outlines a page keeps.
const maxTextPathCache = 1 << 14

// maxTextClipVerbs bounds the outline segments gathered for one text clip.
const maxTextClipVerbs = 1 << 24

// glyphPath is the outline of g as an engine path in em space. Glyphs share
// outlines, so the conversion is cached per page. It reports false for a glyph
// without a drawable outline (a space).
func (d *pageDevice) glyphPath(g *device.Glyph) (geom.Path, bool) {
	if g.Outline == nil || len(g.Outline.Verbs) == 0 {
		return geom.Path{}, false
	}
	if p, ok := d.textPaths[g.Outline]; ok {
		return p, len(p.Verbs) > 0
	}
	p, ok := geomPath(g.Outline)
	if !ok {
		p = geom.Path{}
	}
	if d.textPaths == nil {
		d.textPaths = make(map[*device.Path]geom.Path)
	}
	// A page may name very many fonts: keep the cache from growing without bound.
	if len(d.textPaths) >= maxTextPathCache {
		clear(d.textPaths)
	}
	d.textPaths[g.Outline] = p
	return p, ok
}

// glyphUser maps the em space of glyph i to user space (what st.CTM maps on to
// the frame).
func glyphUser(run *device.GlyphRun, i int) geom.Matrix {
	m := run.GlyphMatrix(i, device.Matrix{A: 1, D: 1})
	return geom.Matrix{m.A, m.B, m.C, m.D, m.E, m.F}
}

// ShowText draws one shown string: every glyph is filled and stroked with the
// colours and line parameters of st as the render mode says. Invisible text
// and the clip-only mode draw nothing here; the clip is built by ClipText. A
// glyph without an outline draws nothing.
func (d *pageDevice) ShowText(run *device.GlyphRun, st *device.State) {
	if d.err != nil || run == nil {
		return
	}
	fills, strokes := run.Mode.Fills(), run.Mode.Strokes()
	if !fills && !strokes {
		return
	}
	var fillPaint, strokePaint *paint
	if fills {
		fillPaint = d.paintFor(st.Fill, st.FillAlpha, st)
	}
	if strokes {
		strokePaint = d.paintFor(st.Stroke, st.StrokeAlpha, st)
	}
	ctm := d.matrix(st.CTM)
	scale := ctm.MaxScale()
	var style geom.Style
	if strokePaint != nil && scale > 0 && !math.IsInf(scale, 0) {
		style = strokeStyle(st, scale)
	} else {
		strokePaint = nil
	}
	// The glyphs of one string are one shape: they are painted together, so
	// overlapping glyphs of a translucent colour do not darken each other
	// (the text knockout of 9.3.8) and the string costs one rasterisation.
	var user geom.Path
	for i := range run.Glyphs {
		em, ok := d.glyphPath(&run.Glyphs[i])
		if !ok {
			continue
		}
		gm := glyphUser(run, i)
		if !gm.Finite() {
			continue
		}
		if len(user.Verbs) > maxTextClipVerbs {
			d.fail(limitErr("outline segments of one string", int64(len(user.Verbs)), maxTextClipVerbs))
			return
		}
		t := em.Transform(gm)
		user.Verbs = append(user.Verbs, t.Verbs...)
		user.Pts = append(user.Pts, t.Pts...)
	}
	if len(user.Verbs) == 0 || d.err != nil {
		return
	}
	// Plain colours wait in the painting queue like the path operators' shapes.
	if fillPaint != nil && d.batchable(fillPaint) {
		d.queueShape(shapeJob{g: user, m: ctm, rule: raster.NonZero}, fillPaint)
		fillPaint = nil
	}
	if fillPaint != nil {
		fl, err := shape.FillFlat(user, ctm, flatTolerance, d.w, d.h, &d.sc)
		if err == nil {
			d.fillFlat(&fl, raster.NonZero, fillPaint)
		}
	}
	if strokePaint != nil && d.batchable(strokePaint) {
		d.queueShape(shapeJob{g: user, m: ctm, rule: raster.NonZero, stroke: true, style: style}, strokePaint)
		strokePaint = nil
	}
	if strokePaint != nil {
		// The line width is in user space, so the stroke is taken there.
		fl, err := shape.StrokeFlat(user, style, ctm, flatTolerance, d.w, d.h, 1, &d.sc)
		if err == nil {
			d.fillFlat(&fl, raster.NonZero, strokePaint)
		}
	}
}

// ClipText intersects the clip with the glyphs of runs (9.3.6: the union of
// the glyph outlines of the text object, whatever they are painted with). It
// pushes exactly one clip.
func (d *pageDevice) ClipText(runs []*device.GlyphRun, st *device.State) {
	if d.err != nil {
		d.pushClip(*d.topClip())
		return
	}
	ctm := d.matrix(st.CTM)
	var all geom.Path
	shown := false
	for _, run := range runs {
		if run == nil {
			continue
		}
		for i := range run.Glyphs {
			shown = true
			em, ok := d.glyphPath(&run.Glyphs[i])
			if !ok {
				continue
			}
			gm := glyphUser(run, i)
			if !gm.Finite() {
				continue
			}
			if len(all.Verbs) > maxTextClipVerbs {
				d.fail(limitErr("outline segments of one text clip", int64(len(all.Verbs)), maxTextClipVerbs))
				d.pushClip(*d.topClip())
				return
			}
			t := em.Transform(gm.Mul(ctm))
			all.Verbs = append(all.Verbs, t.Verbs...)
			all.Pts = append(all.Pts, t.Pts...)
		}
	}
	if !shown {
		d.pushClip(*d.topClip())
		return
	}
	fl, err := shape.FillFlat(all, geom.Identity, flatTolerance, d.w, d.h, &d.sc)
	if err != nil {
		d.pushClip(*d.topClip())
		return
	}
	d.pushClip(d.intersectClip(&fl, raster.NonZero))
}

// BeginType3Glyph opens a Type 3 glyph procedure. Its content arrives through
// the ordinary calls with the glyph matrix in st.CTM and the colours the
// interpreter put in the state, so nothing is needed here.
func (d *pageDevice) BeginType3Glyph(g *device.Type3Glyph, st *device.State) {}

// EndType3Glyph closes it.
func (d *pageDevice) EndType3Glyph() {}
