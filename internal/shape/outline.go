package shape

import (
	"recursiveai.org/go/oneimage/internal/geom"
)

// Scratch holds the buffers the flattening steps reuse from one shape to the
// next. A result computed with a Scratch lives in it and is valid until the
// next call with the same Scratch; one Scratch must not be used by two
// goroutines at once.
type Scratch struct {
	path, out geom.Flat
	stroke    geom.Path
	xf        geom.Path // the transformed copy of a filled path
	// Build is the storage a caller may build its input path in (see
	// geom.Builder.Use); the shape functions never touch it.
	Build geom.Path
}

// Trim drops the buffers that grew past limit values, so a scratch kept for
// reuse does not hold on to the memory of one huge shape.
func (s *Scratch) Trim(limit int) {
	if cap(s.path.Pts) > limit {
		s.path = geom.Flat{}
	}
	if cap(s.out.Pts) > limit {
		s.out = geom.Flat{}
	}
	if cap(s.stroke.Pts) > limit {
		s.stroke = geom.Path{}
	}
	if cap(s.xf.Pts) > limit {
		s.xf = geom.Path{}
	}
	if cap(s.Build.Pts) > limit {
		s.Build = geom.Path{}
	}
}

// FillFlat maps g by m and flattens it to the tolerance tol (pixels), keeping
// what can reach a w by h canvas: the outline a fill rasterises. With a
// Scratch the result is kept in it.
func FillFlat(g geom.Path, m geom.Matrix, tol float64, w, h int, sc *Scratch) (geom.Flat, error) {
	if m != (geom.Matrix{1, 0, 0, 1, 0, 0}) {
		if sc != nil {
			g.TransformInto(&sc.xf, m)
			g = sc.xf
		} else {
			g = g.Transform(m)
		}
	}
	cull := [4]float64{-1, -1, float64(w) + 1, float64(h) + 1}
	if sc == nil {
		return g.Flatten(tol, &cull)
	}
	if err := g.FlattenInto(&sc.out, tol, &cull); err != nil {
		return geom.Flat{}, err
	}
	return sc.out, nil
}

// StrokeFlat returns the outline of the stroke of path with style st under m
// (which scales the width too), flattened to tol pixels, cut to a w by h
// canvas and merged into non-overlapping contours, ready to fill non-zero.
// The scale of m must be positive and finite. Contours that overlap at joins,
// caps and dashes would be counted twice inside an edge pixel by summed
// signed areas, hence the merge; a shape too big for the merge is returned as
// it is. With a Scratch the result may be kept in it. workers bounds the goroutines the merge may use (0 for all).
func StrokeFlat(path geom.Path, st geom.Style, m geom.Matrix, tol float64, w, h, workers int, sc *Scratch) (geom.Flat, error) {
	scale := m.MaxScale()
	var fl geom.Flat
	if sc != nil {
		fl = sc.path
	}
	err := path.FlattenInto(&fl, tol/scale, nil)
	if sc != nil {
		sc.path = fl
	}
	if err != nil {
		return geom.Flat{}, err
	}
	// Dashes that stay away from the canvas are not worth generating.
	st.Cull = m.PreimageBox([4]float64{-1, -1, float64(w) + 1, float64(h) + 1})
	var sbuf *geom.Path
	if sc != nil {
		sbuf = &sc.stroke
	}
	outline, err := geom.StrokeInto(sbuf, &fl, st)
	if err != nil {
		return geom.Flat{}, err
	}
	if m != (geom.Matrix{1, 0, 0, 1, 0, 0}) {
		outline.TransformInPlace(m) // a stroke's outline is its own
	}
	cull := [4]float64{-1, -1, float64(w) + 1, float64(h) + 1}
	var ofl geom.Flat
	if sc != nil {
		ofl = sc.out
	}
	err = outline.FlattenInto(&ofl, tol, &cull)
	if sc != nil {
		sc.out = ofl
	}
	if err != nil {
		return geom.Flat{}, err
	}
	// Contours that reach beyond the canvas are cut to it first, so the merge
	// never works on edges far outside the picture.
	ofl = ofl.ClipTo(cull[0], cull[1], cull[2], cull[3])
	if res, err := ResolveStroke(&ofl, workers); err == nil {
		ofl = res
	}
	return ofl, nil
}
