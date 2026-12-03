package shape

import (
	"recursiveai.org/go/oneimage/internal/geom"
)

// FillFlat maps g by m and flattens it to the tolerance tol (pixels), keeping
// what can reach a w by h canvas: the outline a fill rasterises.
func FillFlat(g geom.Path, m geom.Matrix, tol float64, w, h int) (geom.Flat, error) {
	if m != (geom.Matrix{1, 0, 0, 1, 0, 0}) {
		g = g.Transform(m)
	}
	cull := [4]float64{-1, -1, float64(w) + 1, float64(h) + 1}
	return g.Flatten(tol, &cull)
}

// StrokeFlat returns the outline of the stroke of path with style st under m
// (which scales the width too), flattened to tol pixels, cut to a w by h
// canvas and merged into non-overlapping contours, ready to fill non-zero.
// The scale of m must be positive and finite. Contours that overlap at joins,
// caps and dashes would be counted twice inside an edge pixel by summed
// signed areas, hence the merge; a shape too big for the merge is returned as
// it is. workers bounds the goroutines the merge may use (0 for all).
func StrokeFlat(path geom.Path, st geom.Style, m geom.Matrix, tol float64, w, h, workers int) (geom.Flat, error) {
	scale := m.MaxScale()
	fl, err := path.Flatten(tol/scale, nil)
	if err != nil {
		return geom.Flat{}, err
	}
	// Dashes that stay away from the canvas are not worth generating.
	st.Cull = m.PreimageBox([4]float64{-1, -1, float64(w) + 1, float64(h) + 1})
	outline, err := geom.Stroke(&fl, st)
	if err != nil {
		return geom.Flat{}, err
	}
	if m != (geom.Matrix{1, 0, 0, 1, 0, 0}) {
		outline.TransformInPlace(m) // a stroke's outline is its own
	}
	cull := [4]float64{-1, -1, float64(w) + 1, float64(h) + 1}
	ofl, err := outline.Flatten(tol, &cull)
	if err != nil {
		return geom.Flat{}, err
	}
	// Contours that reach beyond the canvas are cut to it first, so the merge
	// never works on edges far outside the picture.
	ofl = ofl.ClipTo(cull[0], cull[1], cull[2], cull[3])
	if res, err := Resolve(&ofl, workers); err == nil {
		ofl = res
	}
	return ofl, nil
}
