package pdf

import (
	"image"
	"image/color"
	"math"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage/internal/blend"
	"recursiveai.org/go/oneimage/internal/geom"
)

// Transparency (ISO 32000-2 11): groups, soft masks, blend modes and knockout.
//
// A group that has to be composited as a whole is painted on a surface of its
// own that covers only the pixels it can touch. The surface starts empty for
// an isolated group (11.4.4) and as a copy of the backdrop for a non-isolated
// one; a non-isolated group also keeps its own alpha in a plane of its own,
// so that EndGroup can take the backdrop out again (11.4.8) before it
// composites the group with its opacity, blend mode and soft mask. A group
// that changes nothing (a non-isolated, non-knockout group painted with full
// opacity, Normal blending and no mask) is not made at all: painting its
// content straight onto the parent gives the same pixels (11.4.5).

// maxGroupBytes bounds the memory of the group surfaces alive at once.
const maxGroupBytes = 1 << 29

// groupFrame is one open group.
type groupFrame struct {
	counted bool // counted against the nesting limit
	pass    bool // painted straight onto the parent: nothing to composite
	clipped bool // a clip was pushed for the group's area
	empty   bool // the group's area is empty: nothing is painted

	parent *surface
	own    *surface
	shadow []uint8 // the group's own alpha, one byte a pixel (non-isolated groups)
	rect   image.Rectangle
	bytes  int64

	isolated, knockout bool
	alpha              float32
	blend              device.BlendMode
	mask               *device.SoftMask
}

// groupState holds what the open transparency groups and the soft masks need.
type groupState struct {
	frames []*groupFrame
	// special is set while the innermost group needs every paint to go
	// through compositeAdvanced: a knockout group, or one that tracks its own
	// alpha.
	special bool
	bytes   int64 // memory of the open group surfaces

	masks     map[*device.SoftMask][]uint8
	maskBytes int64

	// tiles keeps the rendered cells of tiling patterns, with their pixels.
	tiles      map[tileKey]*picture
	tilePixels int64

	// meshes keeps the rasterised planes of mesh shadings, with their bytes.
	meshes    map[meshKey]*meshPlane
	meshBytes int64
	meshWork  int64 // pixels visited by mesh triangles on this page
}

// top is the innermost group that has a surface of its own, nil on the page.
func (g *groupState) top() *groupFrame {
	for i := len(g.frames) - 1; i >= 0; i-- {
		if !g.frames[i].pass {
			return g.frames[i]
		}
	}
	return nil
}

func (g *groupState) refresh() {
	f := g.top()
	g.special = f != nil && (f.knockout || f.shadow != nil)
}

// blendKernelMode maps a PDF blend mode to the number the blend kernel uses.
func blendKernelMode(m device.BlendMode) uint8 {
	switch {
	case m <= device.BlendExclusion:
		return uint8(m) // Normal to Exclusion are numbered alike
	case m == device.BlendHue:
		return blend.ModeHue
	case m == device.BlendSaturation:
		return blend.ModeSaturation
	case m == device.BlendColor:
		return blend.ModeColor
	case m == device.BlendLuminosity:
		return blend.ModeLuminosity
	}
	return blend.ModeNormal
}

// groupRect is the pixels of box a group with the box g.BBox can touch. A
// group that names no box (all zero) is bounded by box alone.
func (d *pageDevice) groupRect(g *device.Group, st *device.State, box image.Rectangle) image.Rectangle {
	b := g.BBox
	if b == (device.Rect{}) || !b.IsFinite() {
		return box
	}
	return box.Intersect(d.pixelBounds(b.X0, b.Y0, b.X1, b.Y1, d.matrix(st.CTM)))
}

// pixelBounds is the smallest pixel rectangle holding the rectangle
// (x0, y0)-(x1, y1) mapped by m.
func (d *pageDevice) pixelBounds(x0, y0, x1, y1 float64, m geom.Matrix) image.Rectangle {
	lo := [2]float64{math.Inf(1), math.Inf(1)}
	hi := [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, c := range [4][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}} {
		x, y := m.Apply(c[0], c[1])
		lo[0], lo[1] = math.Min(lo[0], x), math.Min(lo[1], y)
		hi[0], hi[1] = math.Max(hi[0], x), math.Max(hi[1], y)
	}
	if math.IsNaN(lo[0] + lo[1] + hi[0] + hi[1]) {
		return image.Rect(0, 0, d.w, d.h)
	}
	const big = 1 << 30
	c := func(v float64) int { return int(math.Max(-big, math.Min(big, v))) }
	return image.Rect(c(math.Floor(lo[0])), c(math.Floor(lo[1])), c(math.Ceil(hi[0])), c(math.Ceil(hi[1])))
}

// cropClip narrows clip c to r, which lies inside c.box.
func (d *pageDevice) cropClip(c clipMask, r image.Rectangle) clipMask {
	if r == c.box || c.box.Empty() {
		return c
	}
	if r.Empty() {
		return clipMask{}
	}
	out := clipMask{box: r}
	if c.mask == nil {
		return out
	}
	if d.maskBytes+int64(r.Dx())*int64(r.Dy()) > maxClipMaskBytes {
		d.fail(limitErr("memory of clip masks", d.maskBytes, maxClipMaskBytes))
		return c
	}
	out.mask = make([]uint8, r.Dx()*r.Dy())
	bw := c.box.Dx()
	full := true
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := c.mask[(y-c.box.Min.Y)*bw+(r.Min.X-c.box.Min.X):][:r.Dx()]
		copy(out.mask[(y-r.Min.Y)*r.Dx():], src)
		for _, v := range src {
			if v != 255 {
				full = false
			}
		}
	}
	if full {
		out.mask = nil
		return out
	}
	d.maskBytes += int64(len(out.mask))
	return out
}

// BeginGroup opens a transparency group. st.FillAlpha, st.Blend and
// st.SoftMask apply to the group when EndGroup composites it.
func (d *pageDevice) BeginGroup(g *device.Group, st *device.State) {
	d.flushShapes()
	f := &groupFrame{counted: d.enter()}
	if !f.counted || d.err != nil {
		f.pass = true
		d.g.frames = append(d.g.frames, f)
		d.g.refresh()
		return
	}
	d.beginGroup(f, d.groupRect(g, st, d.topClip().box), g.Isolated, g.Knockout,
		float32(clamp01(st.FillAlpha)), st.Blend, st.SoftMask)
}

// beginGroup fills in f and makes the group's surface the paint target.
func (d *pageDevice) beginGroup(f *groupFrame, rect image.Rectangle, isolated, knockout bool, alpha float32, bm device.BlendMode, mask *device.SoftMask) {
	f.isolated, f.knockout, f.alpha, f.blend, f.mask = isolated, knockout, alpha, bm, mask
	d.g.frames = append(d.g.frames, f)
	defer d.g.refresh()
	if isolated || knockout || alpha < 1 || bm != device.BlendNormal || mask != nil {
		// needs a surface of its own
	} else {
		f.pass = true
		return
	}
	box := d.topClip().box
	rect = rect.Intersect(box)
	f.clipped = true
	d.pushClip(d.cropClip(*d.topClip(), rect))
	if rect.Empty() {
		f.empty, f.pass = true, true
		return
	}
	n := int64(rect.Dx()) * int64(rect.Dy())
	f.bytes = 5 * n
	if d.g.bytes+f.bytes > maxGroupBytes {
		d.fail(limitErr("memory of transparency groups", d.g.bytes+f.bytes, maxGroupBytes))
		f.pass = true
		f.bytes = 0
		return
	}
	d.g.bytes += f.bytes
	f.rect = rect
	f.parent = d.surf
	f.own = &surface{w: rect.Dx(), h: rect.Dy(), ox: rect.Min.X, oy: rect.Min.Y, pix: make([]uint8, 4*n)}
	if !isolated {
		// The backdrop is the starting point; the group's own alpha is tracked apart.
		p := f.parent
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			o := ((y-p.oy)*p.w + rect.Min.X - p.ox) * 4
			copy(f.own.pix[(y-rect.Min.Y)*rect.Dx()*4:][:rect.Dx()*4], p.pix[o:o+rect.Dx()*4])
		}
		f.shadow = make([]uint8, n)
	}
	d.surf = f.own
}

// EndGroup closes the group opened by the matching BeginGroup and composites
// it onto what it was painted over.
func (d *pageDevice) EndGroup() {
	d.flushShapes()
	n := len(d.g.frames)
	if n == 0 {
		return
	}
	f := d.g.frames[n-1]
	d.g.frames = d.g.frames[:n-1]
	defer d.g.refresh()
	if f.clipped {
		defer d.PopClip()
	}
	if f.counted {
		defer d.leave()
	}
	if f.own != nil {
		d.surf = f.parent
		d.g.bytes -= f.bytes
		if d.err == nil {
			d.compositeGroup(f)
		}
		f.own, f.shadow = nil, nil
	}
}

func loadPx(p []uint8) [4]float64 {
	return [4]float64{float64(p[0]) / 255, float64(p[1]) / 255, float64(p[2]) / 255, float64(p[3]) / 255}
}

func storePx(p []uint8, v *[4]float64) {
	for i := 0; i < 4; i++ {
		p[i] = uint8(math.Max(0, math.Min(1, v[i]))*255 + 0.5)
	}
}

// compositeGroup lays a finished group over its backdrop with its opacity,
// blend mode and soft mask.
func (d *pageDevice) compositeGroup(f *groupFrame) {
	mode := blendKernelMode(f.blend)
	parentFrame := d.g.top()
	rect := f.rect
	w := rect.Dx()
	var maskPlane []uint8
	if f.mask != nil {
		maskPlane = d.maskPlane(f.mask)
		if d.err != nil {
			return
		}
	}
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		own := f.own.pix[(y-rect.Min.Y)*w*4:][:w*4]
		for x := rect.Min.X; x < rect.Max.X; x++ {
			i := x - rect.Min.X
			px := own[4*i : 4*i+4 : 4*i+4]
			src := loadPx(px)
			if f.shadow != nil {
				ag := float64(f.shadow[(y-rect.Min.Y)*w+i]) / 255
				if ag <= 0 {
					continue
				}
				// 11.4.8: take the backdrop out of the colour the group
				// accumulated: C = Cn + (Cn - C0) * (a0 / ag - a0).
				bp := f.parent
				o := ((y-bp.oy)*bp.w + x - bp.ox) * 4
				b := loadPx(bp.pix[o : o+4])
				k := b[3]/ag - b[3]
				for c := 0; c < 3; c++ {
					src[c] = math.Max(0, math.Min(1, src[c]+(src[c]-b[c])*k))
				}
				src[3] = ag
			}
			if !(src[3] > 0) {
				continue
			}
			a := float64(f.alpha)
			if maskPlane != nil {
				a *= float64(maskPlane[y*d.w+x]) / 255
			}
			src[3] *= a
			if !(src[3] > 0) {
				continue
			}
			d.blendInto(parentFrame, d.surf, x, y, &src, 1, mode)
		}
	}
}

// blendInto composites the straight-alpha pixel src (its alpha final: opacity
// and mask applied) onto the pixel (x, y) of s. shape is the share of the
// pixel the object covers. Inside a knockout group the object is composited
// with the group's initial backdrop and replaces what is there in proportion
// to its shape (11.4.6); elsewhere shape scales the alpha.
func (d *pageDevice) blendInto(f *groupFrame, s *surface, x, y int, src *[4]float64, shape float64, mode uint8) {
	o := ((y-s.oy)*s.w + x - s.ox) * 4
	px := s.pix[o : o+4 : o+4]
	dst := loadPx(px)
	var sh []uint8
	si := 0
	if f != nil && f.shadow != nil {
		sh = f.shadow
		si = (y-f.rect.Min.Y)*f.rect.Dx() + x - f.rect.Min.X
	}
	if f != nil && f.knockout && !f.pass {
		var tmp [4]float64
		if !f.isolated {
			bp := f.parent
			bo := ((y-bp.oy)*bp.w + x - bp.ox) * 4
			tmp = loadPx(bp.pix[bo : bo+4])
		}
		blend.Pixel(&tmp, src, mode, blend.CompSrcOver, 1)
		a := (1-shape)*dst[3] + shape*tmp[3]
		var out [4]float64
		if a > 0 {
			for c := 0; c < 3; c++ {
				out[c] = ((1-shape)*dst[c]*dst[3] + shape*tmp[c]*tmp[3]) / a
			}
		}
		out[3] = a
		storePx(px, &out)
		if sh != nil {
			g := float64(sh[si]) / 255
			sh[si] = uint8(math.Max(0, math.Min(1, (1-shape)*g+shape*src[3]))*255 + 0.5)
		}
		return
	}
	s2 := *src
	s2[3] *= shape
	blend.Pixel(&dst, &s2, mode, blend.CompSrcOver, 1)
	storePx(px, &dst)
	if sh != nil {
		g := float64(sh[si]) / 255
		sh[si] = uint8(math.Max(0, math.Min(1, g+s2[3]*(1-g)))*255 + 0.5)
	}
}

// compositeAdvanced lays a paint with a blend mode or soft mask, or one
// painted inside a knockout or non-isolated group, over row y (11.3, 11.4,
// 11.6.4).
func (d *pageDevice) compositeAdvanced(y, x0 int, cov []float32, p *paint) {
	n := len(cov)
	var mrow []uint8
	if p.mask != nil {
		if plane := d.maskPlane(p.mask); plane != nil && y >= 0 && y < d.h {
			mrow = plane[y*d.w+x0:][:n]
		}
	}
	f := d.g.top()
	mode := blendKernelMode(p.blend)
	if mode == blend.ModeNormal && !d.g.special {
		// A soft mask scales the shape: plain source-over does the rest.
		for i, m := range mrow {
			cov[i] *= float32(m) * (1.0 / 255)
		}
		d.compositeSimple(d.surf, y, x0, cov, p)
		return
	}
	sc := d.rowBuf(4 * n)
	if p.src != nil {
		p.src.fillRow(y, x0, sc)
	} else {
		for i := 0; i < n; i++ {
			sc[4*i], sc[4*i+1], sc[4*i+2], sc[4*i+3] = p.cs[0], p.cs[1], p.cs[2], 1
		}
	}
	knock := f != nil && f.knockout && !f.pass
	for i := 0; i < n; i++ {
		c := float64(cov[i])
		if c <= 0 {
			continue
		}
		a := float64(sc[4*i+3]) * float64(p.alpha)
		if mrow != nil {
			m := float64(mrow[i]) / 255
			if knock {
				a *= m
			} else {
				c *= m
			}
		}
		if !knock && !(a*c > 0) {
			continue
		}
		src := [4]float64{float64(sc[4*i]), float64(sc[4*i+1]), float64(sc[4*i+2]), a}
		d.blendInto(f, d.surf, x0+i, y, &src, math.Min(c, 1), mode)
	}
}

// maskPlane renders a soft mask to one byte a pixel of the frame (11.6.5.2):
// the luminosity of its group over the backdrop colour, or its alpha, through
// the transfer function. The plane is nil when it cannot be made.
func (d *pageDevice) maskPlane(sm *device.SoftMask) []uint8 {
	if sm == nil || sm.Content == nil {
		return nil
	}
	if pl, ok := d.g.masks[sm]; ok {
		return pl
	}
	size := int64(d.w) * int64(d.h)
	if d.g.maskBytes+size > maxGroupBytes/2 {
		clear(d.g.masks)
		d.g.maskBytes = 0
	}
	if d.g.masks == nil {
		d.g.masks = map[*device.SoftMask][]uint8{}
	}
	m := d.subDevice(d.w, d.h, d.post)
	if m == nil {
		return nil
	}
	m.BeginPage(&d.page)
	sm.Content.Replay(m, nil)
	if m.err != nil {
		d.fail(m.err)
		return nil
	}
	var bc [3]float32
	if sm.Type == device.LuminosityMask {
		switch {
		case sm.BackdropColor != nil:
			bc = d.colours.rgb(*sm.BackdropColor)
		case len(sm.Backdrop) == 1:
			g := float32(clamp01(sm.Backdrop[0]))
			bc = [3]float32{g, g, g}
		case len(sm.Backdrop) == 3:
			bc = [3]float32{float32(clamp01(sm.Backdrop[0])), float32(clamp01(sm.Backdrop[1])), float32(clamp01(sm.Backdrop[2]))}
		}
	}
	plane := make([]uint8, size)
	m.flushShapes()
	pix := m.base.pix
	for i := range plane {
		q := pix[4*i : 4*i+4 : 4*i+4]
		var v uint8
		if sm.Type == device.AlphaMask {
			v = q[3]
		} else {
			a := float32(q[3]) * (1.0 / 255)
			r := float32(q[0])*(1.0/255)*a + bc[0]*(1-a)
			g := float32(q[1])*(1.0/255)*a + bc[1]*(1-a)
			b := float32(q[2])*(1.0/255)*a + bc[2]*(1-a)
			// 11.6.5.2: the luminosity of the group's colour (the usual
			// weights of 0.30, 0.59 and 0.11 for RGB).
			v = uint8((0.3*r+0.59*g+0.11*b)*255 + 0.5)
		}
		if sm.Table != nil {
			v = sm.Table[v]
		}
		plane[i] = v
	}
	d.g.masks[sm] = plane
	d.g.maskBytes += size
	return plane
}

// subDevice makes a device for content drawn apart from the page (a soft
// mask, a pattern cell): an empty frame w by h with a transparent background,
// counted against the nesting limit. It is nil, with the limit error
// recorded, when the nesting is too deep.
func (d *pageDevice) subDevice(w, h int, post geom.Matrix) *pageDevice {
	cfg := *d.cfg
	cfg.background = color.NRGBA{}
	m := newPageDevice(&cfg, d.colours, d.pics)
	m.fw, m.fh, m.post = w, h, post
	m.nesting = d.nesting
	if !m.enter() {
		d.fail(m.err)
		return nil
	}
	return m
}

// FillStrokePath fills and strokes one path as a single knockout group
// (11.7.4.4): where the stroke overlaps the fill it replaces it rather than
// composing over it, which only shows when one of them is translucent.
func (d *pageDevice) FillStrokePath(path *device.Path, rule device.FillRule, st *device.State) {
	if d.err != nil {
		return
	}
	if st.FillAlpha >= 1 && st.StrokeAlpha >= 1 && st.Blend == device.BlendNormal && st.SoftMask == nil {
		d.FillPath(path, rule, st)
		d.StrokePath(path, st)
		return
	}
	g, ok := geomPath(path)
	if !ok {
		return
	}
	m := d.matrix(st.CTM)
	lo := [2]float64{math.Inf(1), math.Inf(1)}
	hi := [2]float64{math.Inf(-1), math.Inf(-1)}
	for i := 0; i+1 < len(g.Pts); i += 2 {
		lo[0], lo[1] = math.Min(lo[0], g.Pts[i]), math.Min(lo[1], g.Pts[i+1])
		hi[0], hi[1] = math.Max(hi[0], g.Pts[i]), math.Max(hi[1], g.Pts[i+1])
	}
	if lo[0] > hi[0] {
		return
	}
	reach := math.Max(st.LineWidth, 0) * math.Max(st.MiterLimit, 2) * m.MaxScale()
	rect := d.pixelBounds(lo[0], lo[1], hi[0], hi[1], m)
	if reach >= 0 && !math.IsInf(reach, 0) {
		rect = rect.Inset(-int(math.Ceil(math.Min(reach, 1<<20))) - 2)
	} else {
		rect = image.Rect(0, 0, d.w, d.h)
	}
	if !d.enter() {
		return
	}
	defer d.leave()
	f := &groupFrame{}
	d.beginGroup(f, rect, false, true, 1, device.BlendNormal, nil)
	d.FillPath(path, rule, st)
	d.StrokePath(path, st)
	d.EndGroup()
}
