package pdf

import (
	"math"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
	"recursiveai.org/go/oneimage/internal/shape"
)

// Shadings (ISO 32000-2 8.7.4.5), for the sh operator and for shading
// patterns. A shading becomes a rowSource: for every pixel centre it finds
// the point in shading space and the colour there. Axial and radial shadings
// look the colour up in a table of their colour function sampled along the
// parameter, sized to the length the gradient has on the page; function-based
// shadings evaluate the function per pixel; meshes are rasterised once into a
// plane (shading_mesh.go).

// shadingLUTMax bounds the samples of a colour table.
const shadingLUTMax = 4096

// shadingSource is the colour of a shading at the pixels of the frame.
type shadingSource struct {
	sh  *device.Shading
	inv geom.Matrix // frame pixels to shading space
	d   *pageDevice

	n     int       // components of the shading's space
	lut   []float32 // rgb per entry for axial and radial shadings and function-driven meshes
	mesh  *meshPlane
	bbox  *device.Rect
	hasBG bool
	bg    [3]float32

	finv   geom.Matrix // frame to the domain of a function-based shading
	finvOK bool
	comps  [4]float64
}

// newShadingSource prepares sh drawn with m mapping shading space to frame
// pixels. background says whether the shading's Background applies (patterns
// only). It is nil when the shading cannot be painted.
func (d *pageDevice) newShadingSource(sh *device.Shading, m geom.Matrix, background bool) *shadingSource {
	if sh == nil {
		return nil
	}
	inv, ok := m.Invert()
	if !ok {
		return nil
	}
	n := sh.Space.NumComps()
	if n < 1 || n > 4 {
		return nil
	}
	s := &shadingSource{sh: sh, inv: inv, d: d, n: n}
	if sh.BBox != nil {
		b := *sh.BBox
		if b.X0 > b.X1 {
			b.X0, b.X1 = b.X1, b.X0
		}
		if b.Y0 > b.Y1 {
			b.Y0, b.Y1 = b.Y1, b.Y0
		}
		s.bbox = &b
	}
	if background && len(sh.Background) >= n {
		var c device.Color
		c.Space = sh.Space
		copy(c.Comps[:], sh.Background[:n])
		s.bg, s.hasBG = d.colours.rgb(c), true
	}
	switch sh.Type {
	case device.FunctionShading:
		if sh.Function == nil {
			return nil
		}
		s.finv, s.finvOK = geom.Matrix{sh.Matrix.A, sh.Matrix.B, sh.Matrix.C, sh.Matrix.D, sh.Matrix.E, sh.Matrix.F}.Invert()
		if !s.finvOK {
			return nil
		}
	case device.AxialShading, device.RadialShading:
		if sh.Function == nil {
			return nil
		}
		// One sample for every half pixel of the gradient, at least 256.
		span := math.Hypot(sh.Coords[2]-sh.Coords[0], sh.Coords[3]-sh.Coords[1])
		if sh.Type == device.RadialShading {
			span = math.Max(span, math.Abs(sh.Coords[5]-sh.Coords[2])) + 2*math.Max(sh.Coords[2], sh.Coords[5])
		}
		px := span * m.MaxScale() * 2
		size := 256
		if px > 256 && !math.IsInf(px, 0) {
			size = int(math.Min(px, shadingLUTMax))
		} else if math.IsInf(px, 0) || math.IsNaN(px) {
			size = shadingLUTMax
		}
		s.lut = d.shadingTable(sh, size)
	case device.FreeFormMesh, device.LatticeMesh, device.CoonsPatchMesh, device.TensorProductPatches:
		if sh.Mesh == nil {
			return nil
		}
		if sh.Function != nil {
			s.lut = d.shadingTable(sh, 1024)
		}
		s.mesh = d.meshPlaneFor(sh, m, s)
		if d.err != nil {
			return nil
		}
	default:
		return nil
	}
	return s
}

// shadingColour converts components of the shading's space to sRGB.
func (d *pageDevice) shadingColour(sp device.ColorSpace, comps []float64) [3]float32 {
	switch sp.Kind {
	case device.Gray, device.CalGray:
		g := float32(clamp01(comps[0]))
		return [3]float32{g, g, g}
	case device.RGB, device.CalRGB:
		return [3]float32{float32(clamp01(comps[0])), float32(clamp01(comps[1])), float32(clamp01(comps[2]))}
	}
	c := device.Color{Space: sp}
	copy(c.Comps[:], comps)
	return d.colours.rgb(c)
}

// shadingTable samples the colour function over its domain: size entries of
// sRGB, entry i for the parameter at i/(size-1) of the domain.
func (d *pageDevice) shadingTable(sh *device.Shading, size int) []float32 {
	out := make([]float32, 3*size)
	var comps [4]float64
	n := sh.Space.NumComps()
	for i := 0; i < size; i++ {
		f := 0.0
		if size > 1 {
			f = float64(i) / float64(size-1)
		}
		t := sh.Domain[0] + f*(sh.Domain[1]-sh.Domain[0])
		comps = [4]float64{}
		if !sh.EvalParam(t, comps[:n]) {
			continue
		}
		c := d.shadingColour(sh.Space, comps[:n])
		out[3*i], out[3*i+1], out[3*i+2] = c[0], c[1], c[2]
	}
	return out
}

func (s *shadingSource) lutColour(f float64) [3]float32 {
	n := len(s.lut) / 3
	i := int(f*float64(n-1) + 0.5)
	if i < 0 {
		i = 0
	} else if i >= n {
		i = n - 1
	}
	return [3]float32{s.lut[3*i], s.lut[3*i+1], s.lut[3*i+2]}
}

// colourAt is the colour at the point (x, y) of shading space; ok is false
// where the shading paints nothing.
func (s *shadingSource) colourAt(x, y float64, px, py int) (c [3]float32, ok bool) {
	sh := s.sh
	switch sh.Type {
	case device.FunctionShading:
		u, v := s.finv.Apply(x, y)
		dm := &sh.Domain
		if !(u >= dm[0] && u <= dm[1] && v >= dm[2] && v <= dm[3]) {
			return c, false
		}
		s.comps = [4]float64{}
		sh.Function.Eval([2]float64{u, v}, s.comps[:s.n])
		return s.d.shadingColour(sh.Space, s.comps[:s.n]), true
	case device.AxialShading:
		x0, y0, x1, y1 := sh.Coords[0], sh.Coords[1], sh.Coords[2], sh.Coords[3]
		dx, dy := x1-x0, y1-y0
		den := dx*dx + dy*dy
		if !(den > 0) {
			return c, false
		}
		f := ((x-x0)*dx + (y-y0)*dy) / den
		if f < 0 {
			if !sh.Extend[0] {
				return c, false
			}
			f = 0
		} else if f > 1 {
			if !sh.Extend[1] {
				return c, false
			}
			f = 1
		}
		return s.lutColour(f), true
	case device.RadialShading:
		f, ok := radialParam(sh, x, y)
		if !ok {
			return c, false
		}
		return s.lutColour(f), true
	}
	// Meshes.
	m := s.mesh
	if m == nil || px < m.x0 || py < m.y0 || px >= m.x0+m.w || py >= m.y0+m.h {
		return c, false
	}
	q := m.pix[4*((py-m.y0)*m.w+px-m.x0):][:4]
	if q[3] == 0 {
		return c, false
	}
	return [3]float32{float32(q[0]) * (1.0 / 255), float32(q[1]) * (1.0 / 255), float32(q[2]) * (1.0 / 255)}, true
}

// radialParam finds the parameter of the circle of a radial shading through
// (x, y) (8.7.4.5.4): of the circles c(s) = c0 + s(c1 - c0), r(s) = r0 + s(r1 - r0)
// with r(s) >= 0 that pass through the point, the one with the largest s that
// lies in 0..1 or in an extended end. The result is clamped to 0..1.
func radialParam(sh *device.Shading, x, y float64) (float64, bool) {
	x0, y0, r0 := sh.Coords[0], sh.Coords[1], sh.Coords[2]
	dx, dy, dr := sh.Coords[3]-x0, sh.Coords[4]-y0, sh.Coords[5]-r0
	px, py := x-x0, y-y0
	// |p - s*d|^2 = (r0 + s*dr)^2  ->  a s^2 - 2 b s + c = 0
	a := dx*dx + dy*dy - dr*dr
	b := px*dx + py*dy + r0*dr
	c := px*px + py*py - r0*r0
	ok := func(s float64) bool {
		if math.IsNaN(s) || r0+s*dr < 0 {
			return false
		}
		return (s >= 0 && s <= 1) || (s < 0 && sh.Extend[0]) || (s > 1 && sh.Extend[1])
	}
	clamp := func(s float64) float64 { return math.Max(0, math.Min(1, s)) }
	if math.Abs(a) < 1e-12 {
		if b == 0 {
			return 0, false
		}
		s := c / (2 * b)
		if ok(s) {
			return clamp(s), true
		}
		return 0, false
	}
	disc := b*b - a*c
	if disc < 0 || math.IsNaN(disc) {
		return 0, false
	}
	sq := math.Sqrt(disc)
	s1, s2 := (b+sq)/a, (b-sq)/a
	if s1 < s2 {
		s1, s2 = s2, s1
	}
	if ok(s1) {
		return clamp(s1), true
	}
	if ok(s2) {
		return clamp(s2), true
	}
	return 0, false
}

func (s *shadingSource) fillRow(y, x0 int, dst []float32) {
	n := len(dst) / 4
	fy := float64(y) + 0.5
	for i := 0; i < n; i++ {
		x, yy := s.inv.Apply(float64(x0+i)+0.5, fy)
		var col [3]float32
		ok := true
		if s.bbox != nil && !(x >= s.bbox.X0 && x <= s.bbox.X1 && yy >= s.bbox.Y0 && yy <= s.bbox.Y1) {
			ok = false
		} else {
			col, ok = s.colourAt(x, yy, x0+i, y)
		}
		q := dst[4*i : 4*i+4 : 4*i+4]
		switch {
		case ok:
			q[0], q[1], q[2], q[3] = col[0], col[1], col[2], 1
		case s.hasBG:
			q[0], q[1], q[2], q[3] = s.bg[0], s.bg[1], s.bg[2], 1
		default:
			q[0], q[1], q[2], q[3] = 0, 0, 0, 0
		}
	}
}

// PaintShading paints a shading over the current clip (the sh operator). The
// shading's Background is not used (8.7.4.3).
func (d *pageDevice) PaintShading(sh *device.Shading, st *device.State) {
	if d.err != nil {
		return
	}
	src := d.newShadingSource(sh, d.matrix(st.CTM), false)
	if src == nil {
		return
	}
	box := d.topClip().box
	if box.Empty() {
		return
	}
	var quad geom.Path
	quad.Verbs = []geom.Verb{geom.MoveTo, geom.LineTo, geom.LineTo, geom.LineTo, geom.Close}
	quad.Pts = []float64{
		float64(box.Min.X), float64(box.Min.Y), float64(box.Max.X), float64(box.Min.Y),
		float64(box.Max.X), float64(box.Max.Y), float64(box.Min.X), float64(box.Max.Y),
	}
	fl, err := shape.FillFlat(quad, geom.Identity, flatTolerance, d.w, d.h, &d.sc)
	if err != nil {
		return
	}
	p := &paint{alpha: float32(clamp01(st.FillAlpha)), src: src, blend: st.Blend, mask: st.SoftMask}
	d.fillFlat(&fl, raster.NonZero, p)
}
