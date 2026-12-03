package pdf

import (
	"image"
	"math"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage/internal/geom"
)

// Mesh shadings (types 4 to 7, 8.7.4.5.5 to 8.7.4.5.8) arrive as triangles
// with a colour or a function parameter at every vertex; patch meshes are
// already cut into triangles. A mesh is rasterised once into a plane of the
// frame's pixels, interpolating linearly across each triangle (Gouraud), and
// the source reads the plane.

// maxMeshWork bounds the pixels all the triangles of a page may visit.
const maxMeshWork = 1 << 29

// maxMeshBytes bounds the planes kept at once.
const maxMeshBytes = 1 << 27

type meshKey struct {
	sh *device.Shading
	m  geom.Matrix
}

// meshPlane is the rasterised mesh: straight RGBA bytes for the w by h pixels
// from (x0, y0); alpha is 0 where no triangle lies.
type meshPlane struct {
	x0, y0, w, h int
	pix          []uint8
}

func (d *pageDevice) meshPlaneFor(sh *device.Shading, m geom.Matrix, s *shadingSource) *meshPlane {
	key := meshKey{sh, m}
	if pl, ok := d.g.meshes[key]; ok {
		return pl
	}
	mesh := sh.Mesh
	nv := len(mesh.Vertices)
	if nv == 0 || len(mesh.Triangles) < 3 {
		return nil
	}
	n := s.n
	// The vertices in pixels, with their colour (sRGB) or parameter.
	type vtx struct {
		x, y float64
		c    [3]float64
	}
	vs := make([]vtx, nv)
	var comps [4]float64
	d0, d1 := sh.Domain[0], sh.Domain[1]
	lo := [2]float64{math.Inf(1), math.Inf(1)}
	hi := [2]float64{math.Inf(-1), math.Inf(-1)}
	for i, v := range mesh.Vertices {
		x, y := m.Apply(v.X, v.Y)
		vs[i].x, vs[i].y = x, y
		if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
			vs[i].x, vs[i].y = math.NaN(), 0
			continue
		}
		lo[0], lo[1] = math.Min(lo[0], x), math.Min(lo[1], y)
		hi[0], hi[1] = math.Max(hi[0], x), math.Max(hi[1], y)
		if sh.Function != nil {
			f := 0.0
			if d1 != d0 {
				f = (v.V[0] - d0) / (d1 - d0)
			}
			vs[i].c[0] = math.Max(0, math.Min(1, f))
		} else {
			comps = [4]float64{}
			copy(comps[:n], v.V[:n])
			c := d.shadingColour(sh.Space, comps[:n])
			vs[i].c = [3]float64{float64(c[0]), float64(c[1]), float64(c[2])}
		}
	}
	if lo[0] > hi[0] {
		return nil
	}
	box := image.Rect(0, 0, d.w, d.h).Intersect(d.pixelBoundsF(lo, hi))
	if box.Empty() {
		return nil
	}
	size := int64(box.Dx()) * int64(box.Dy()) * 4
	if d.g.meshBytes+size > maxMeshBytes {
		clear(d.g.meshes)
		d.g.meshBytes = 0
	}
	if size > maxMeshBytes {
		d.fail(limitErr("memory of a mesh shading", size, maxMeshBytes))
		return nil
	}
	pl := &meshPlane{x0: box.Min.X, y0: box.Min.Y, w: box.Dx(), h: box.Dy(), pix: make([]uint8, size)}
	viaLUT := sh.Function != nil
	for t := 0; t+2 < len(mesh.Triangles); t += 3 {
		i0, i1, i2 := int(mesh.Triangles[t]), int(mesh.Triangles[t+1]), int(mesh.Triangles[t+2])
		if i0 >= nv || i1 >= nv || i2 >= nv {
			continue
		}
		a, b, c := &vs[i0], &vs[i1], &vs[i2]
		if math.IsNaN(a.x) || math.IsNaN(b.x) || math.IsNaN(c.x) {
			continue
		}
		area := (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
		if !(math.Abs(area) > 1e-12) {
			continue
		}
		x0 := max(int(math.Floor(math.Min(a.x, math.Min(b.x, c.x)))), box.Min.X)
		x1 := min(int(math.Ceil(math.Max(a.x, math.Max(b.x, c.x)))), box.Max.X)
		y0 := max(int(math.Floor(math.Min(a.y, math.Min(b.y, c.y)))), box.Min.Y)
		y1 := min(int(math.Ceil(math.Max(a.y, math.Max(b.y, c.y)))), box.Max.Y)
		if x0 >= x1 || y0 >= y1 {
			continue
		}
		d.g.meshWork += int64(x1-x0) * int64(y1-y0)
		if d.g.meshWork > maxMeshWork {
			d.fail(limitErr("pixels visited by mesh shading triangles", d.g.meshWork, maxMeshWork))
			return nil
		}
		inv := 1 / area
		const eps = -1e-7 // pixels on a shared edge belong to both triangles: no seams
		for y := y0; y < y1; y++ {
			py := float64(y) + 0.5
			row := pl.pix[4*(y-pl.y0)*pl.w:][:4*pl.w]
			for x := x0; x < x1; x++ {
				px := float64(x) + 0.5
				w1 := ((px-a.x)*(c.y-a.y) - (py-a.y)*(c.x-a.x)) * inv
				w2 := ((b.x-a.x)*(py-a.y) - (b.y-a.y)*(px-a.x)) * inv
				w0 := 1 - w1 - w2
				if w0 < eps || w1 < eps || w2 < eps {
					continue
				}
				o := 4 * (x - pl.x0)
				q := row[o : o+4 : o+4]
				var r, g, bl float64
				if viaLUT {
					f := w0*a.c[0] + w1*b.c[0] + w2*c.c[0]
					col := s.lutColour(f)
					r, g, bl = float64(col[0]), float64(col[1]), float64(col[2])
				} else {
					r = w0*a.c[0] + w1*b.c[0] + w2*c.c[0]
					g = w0*a.c[1] + w1*b.c[1] + w2*c.c[1]
					bl = w0*a.c[2] + w1*b.c[2] + w2*c.c[2]
				}
				q[0], q[1], q[2], q[3] = colourByte(r), colourByte(g), colourByte(bl), 255
			}
		}
	}
	if d.g.meshes == nil {
		d.g.meshes = map[meshKey]*meshPlane{}
	}
	d.g.meshes[key] = pl
	d.g.meshBytes += size
	return pl
}

func colourByte(v float64) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

// pixelBoundsF is the pixel rectangle holding the box lo..hi.
func (d *pageDevice) pixelBoundsF(lo, hi [2]float64) image.Rectangle {
	const big = 1 << 30
	c := func(v float64) int { return int(math.Max(-big, math.Min(big, v))) }
	return image.Rect(c(math.Floor(lo[0])), c(math.Floor(lo[1])), c(math.Ceil(hi[0])), c(math.Ceil(hi[1])))
}
