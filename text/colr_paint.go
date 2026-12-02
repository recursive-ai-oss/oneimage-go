package text

import (
	"image"
	"image/color"
	"math"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/blend"
)

// colrGroup is a COLR version 1 glyph, painted as one unit: its paint graph is
// drawn into an offscreen group the size of its ink and the group is filled
// onto the target, so opacity, blend mode and composition apply to the whole
// glyph.
type colrGroup struct {
	t       *colrTable
	fc      *face
	graph   *colrGraph
	m       affine64 // font units to target pixels
	palette int
	plain   gpath // the outline drawn when the graph cannot be painted
}

// colrGraphFor returns the compiled graph of g, cached on the face. A glyph
// whose graph is over budget, cyclic or damaged is cached as having none.
func (fc *face) colrGraphFor(t *colrTable, g onefont.GlyphID) *colrGraph {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if cg, ok := fc.graphs[g]; ok {
		return cg
	}
	cg, ok := t.compile(g)
	if !ok {
		cg = nil
	}
	if fc.graphs == nil {
		fc.graphs = map[onefont.GlyphID]*colrGraph{}
	}
	if len(fc.graphs) < 1<<12 {
		fc.graphs[g] = cg
	}
	return cg
}

// addColour records a colour glyph in p and reports whether it did; false
// means the glyph is drawn as a plain outline.
func (l *layout) addColour(p *part, g *placedGlyph, c *cell, m affine64) bool {
	t := g.face.colorTable()
	if t == nil {
		return false
	}
	if _, ok := t.findPaint(g.gid); ok {
		if cg := g.face.colrGraphFor(t, g.gid); cg != nil {
			grp := &colrGroup{t: t, fc: g.face, graph: cg, m: m, palette: l.o.Palette}
			grp.plain.addGlyph(g.face.glyphOutline(g.gid).segs, m)
			p.layers = append(p.layers, colourLayer{group: grp})
			return true
		}
		return false
	}
	first, n := t.v0Layers(g.gid)
	if n == 0 {
		return false
	}
	for i := 0; i < n; i++ {
		lg, pal := t.v0Layer(first + i)
		ly := colourLayer{index: i}
		if pal == 0xFFFF {
			ly.foreground = true
		} else {
			col, ok := t.colour(l.o.Palette, pal)
			if !ok {
				continue
			}
			ly.rgba = col
		}
		ly.path.addGlyph(g.face.glyphOutline(lg).segs, m)
		p.layers = append(p.layers, ly)
	}
	return true
}

func (l *layout) paintGroup(dst *oneimage.Pixmap, g *colrGroup, b oneimage.Brush, opts []oneimage.DrawOption) error {
	pl, x0, y0, w, h, ok := g.render(dst, b)
	if !ok {
		// Over budget, cyclic or degenerate: the plain outline with the brush.
		if b == nil || g.plain.empty() {
			return nil
		}
		path, err := g.plain.toPath()
		if err != nil {
			return err
		}
		return dst.FillPath(b, path, opts...)
	}
	if pl == nil {
		return nil
	}
	var pb oneimage.PathBuilder
	pb.MoveTo(float64(x0), float64(y0))
	pb.LineTo(float64(x0+w), float64(y0))
	pb.LineTo(float64(x0+w), float64(y0+h))
	pb.LineTo(float64(x0), float64(y0+h))
	pb.Close()
	rect, err := pb.Path()
	if err != nil {
		return err
	}
	return dst.FillPath(&groupBrush{pix: pl, x0: x0, y0: y0, w: w, h: h}, rect, opts...)
}

// groupBrush hands out the pixels of a painted group (premultiplied floats).
type groupBrush struct {
	pix          []float32
	x0, y0, w, h int
}

func (b *groupBrush) FillRow(x, y int, rgba []float32) {
	clear(rgba)
	gy := y - b.y0
	if gy < 0 || gy >= b.h {
		return
	}
	for i := 0; i < len(rgba)/4; i++ {
		gx := x + i - b.x0
		if gx < 0 || gx >= b.w {
			continue
		}
		s := b.pix[4*(gy*b.w+gx):]
		if a := s[3]; a > 0 {
			rgba[4*i], rgba[4*i+1], rgba[4*i+2], rgba[4*i+3] = s[0]/a, s[1]/a, s[2]/a, a
		}
	}
}

type colrRender struct {
	g       *colrGroup
	w, h    int
	fg      [4]float32
	scratch *oneimage.Pixmap
	work    int
	failed  bool
	free    [][]float32
}

func (r *colrRender) plane() []float32 {
	if n := len(r.free); n > 0 {
		p := r.free[n-1]
		r.free = r.free[:n-1]
		clear(p)
		return p
	}
	return make([]float32, r.w*r.h*4)
}

func (r *colrRender) maskPlane() []float32 { return make([]float32, r.w*r.h) }

func (r *colrRender) release(p []float32) {
	if len(p) == r.w*r.h*4 && len(r.free) < 8 {
		r.free = append(r.free, p)
	}
}

// render paints the group into a premultiplied float plane covering the ink
// that falls inside dst. ok is false when the glyph must be drawn as a plain
// outline; a nil plane with ok true means nothing is visible.
func (g *colrGroup) render(dst *oneimage.Pixmap, brush oneimage.Brush) (pl []float32, x0, y0, w, h int, ok bool) {
	dw, dh := dst.Rect.Dx(), dst.Rect.Dy()
	var bb box
	g.graphBounds(&bb)
	if !bb.ok {
		return nil, 0, 0, 0, 0, true
	}
	if g.graph.hasCl {
		c := g.graph.clip
		var cb box
		for _, p := range [4][2]float64{{c[0], c[1]}, {c[2], c[1]}, {c[2], c[3]}, {c[0], c[3]}} {
			q := g.m.apply(p[0], p[1])
			cb.add(q.x, q.y)
		}
		bb.x0, bb.y0 = math.Max(bb.x0, cb.x0), math.Max(bb.y0, cb.y0)
		bb.x1, bb.y1 = math.Min(bb.x1, cb.x1), math.Min(bb.y1, cb.y1)
		if bb.x0 >= bb.x1 || bb.y0 >= bb.y1 {
			return nil, 0, 0, 0, 0, true
		}
	}
	if !(bb.x0 > -1e9 && bb.y0 > -1e9 && bb.x1 < 1e9 && bb.y1 < 1e9) {
		return nil, 0, 0, 0, 0, false
	}
	x0, y0 = max(int(math.Floor(bb.x0)), 0), max(int(math.Floor(bb.y0)), 0)
	x1, y1 := min(int(math.Ceil(bb.x1)), dw), min(int(math.Ceil(bb.y1)), dh)
	if x0 >= x1 || y0 >= y1 {
		return nil, 0, 0, 0, 0, true
	}
	w, h = x1-x0, y1-y0
	if w*h > colrMaxGroupPixels {
		return nil, 0, 0, 0, 0, false
	}
	r := &colrRender{g: g, w: w, h: h, scratch: oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.GrayF32)}
	switch fb := brush.(type) {
	case nil:
	case oneimage.SolidColorBrush:
		r.fg, _ = fb.SolidColor()
	default:
		var px [4]float32
		brush.FillRow(x0, y0, px[:])
		r.fg = px
	}
	base := compose(affine64{a: 1, d: 1, e: -float64(x0), f: -float64(y0)}, g.m)
	var mask []float32
	if g.graph.hasCl {
		// The clip box's edges are anti-aliased like any other shape.
		c := g.graph.clip
		var cp gpath
		for i, p := range [4][2]float64{{c[0], c[1]}, {c[2], c[1]}, {c[2], c[3]}, {c[0], c[3]}} {
			q := base.apply(p[0], p[1])
			k := segLine
			if i == 0 {
				k = segMove
			}
			cp.segs = append(cp.segs, seg{k: k, p: [3]pt{q}})
		}
		cp.segs = append(cp.segs, seg{k: segClose})
		cov, good := r.coverage(&cp)
		if !good {
			return nil, 0, 0, 0, 0, false
		}
		mask = cov
	}
	out := make([]float32, w*h*4)
	r.run(0, base, mask, out)
	if r.failed {
		return nil, 0, 0, 0, 0, false
	}
	return out, x0, y0, w, h, true
}

// graphBounds adds the device-space bounds of every glyph shape in the graph.
func (g *colrGroup) graphBounds(bb *box) {
	var rec func(n int32, m affine64)
	rec = func(n int32, m affine64) {
		nd := &g.graph.nodes[n]
		switch nd.kind {
		case pkGlyph:
			var p gpath
			p.addGlyph(g.fc.glyphOutline(nd.gid).segs, m)
			bb.union(p.bounds())
		case pkTransform:
			m = compose(m, nd.m)
		}
		for _, c := range nd.ch {
			rec(c, m)
		}
	}
	rec(0, g.m)
}

// coverage rasterises a path into a plane of 0..1 coverage.
func (r *colrRender) coverage(p *gpath) ([]float32, bool) {
	r.work += r.w * r.h
	if r.work > colrMaxWork {
		r.failed = true
		return nil, false
	}
	path, err := p.toPath()
	if err != nil {
		r.failed = true
		return nil, false
	}
	if err := r.scratch.ClearColor(color.NRGBA{A: 255}); err != nil {
		r.failed = true
		return nil, false
	}
	if err := r.scratch.FillPath(oneimage.SolidBrush(color.NRGBA{255, 255, 255, 255}), path); err != nil {
		r.failed = true
		return nil, false
	}
	out := r.maskPlane()
	for y := 0; y < r.h; y++ {
		copy(out[y*r.w:(y+1)*r.w], r.scratch.RowF(y))
	}
	return out, true
}

func (r *colrRender) run(n int32, m affine64, mask, dst []float32) {
	if r.failed {
		return
	}
	nd := &r.g.graph.nodes[n]
	switch nd.kind {
	case pkLayers:
		for _, c := range nd.ch {
			r.run(c, m, mask, dst)
		}
	case pkTransform:
		for _, c := range nd.ch {
			r.run(c, compose(m, nd.m), mask, dst)
		}
	case pkGlyph:
		var p gpath
		p.addGlyph(r.g.fc.glyphOutline(nd.gid).segs, m)
		if p.empty() {
			return
		}
		cov, ok := r.coverage(&p)
		if !ok {
			return
		}
		if mask != nil {
			for i := range cov {
				cov[i] *= mask[i]
			}
		}
		for _, c := range nd.ch {
			r.run(c, m, cov, dst)
		}
	case pkComposite:
		if len(nd.ch) != 2 {
			return
		}
		r.work += r.w * r.h
		if r.work > colrMaxWork {
			r.failed = true
			return
		}
		src, bd := r.plane(), r.plane()
		r.run(nd.ch[0], m, mask, src)
		r.run(nd.ch[1], m, mask, bd)
		bm, comp := colrCompositeMode(nd.mode)
		blend.Row(bd, src, bm, comp, 1)
		srcOver(dst, bd)
		r.release(src)
		r.release(bd)
	default:
		r.leaf(nd, m, mask, dst)
	}
}

// colrCompositeMode maps a COLR composite mode to the blend mode and
// Porter-Duff operator of the shared kernel.
func colrCompositeMode(m uint8) (bm, comp uint8) {
	switch m {
	case 0:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompClear)
	case 1:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompSrc)
	case 2:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompDest)
	case 3:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompSrcOver)
	case 4:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompDestOver)
	case 5:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompSrcIn)
	case 6:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompDestIn)
	case 7:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompSrcOut)
	case 8:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompDestOut)
	case 9:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompSrcAtop)
	case 10:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompDestAtop)
	case 11:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompXor)
	case 12:
		return uint8(oneimage.BlendNormal), uint8(oneimage.CompPlus)
	}
	modes := [...]oneimage.BlendMode{
		13: oneimage.BlendScreen, 14: oneimage.BlendOverlay, 15: oneimage.BlendDarken, 16: oneimage.BlendLighten,
		17: oneimage.BlendColorDodge, 18: oneimage.BlendColorBurn, 19: oneimage.BlendHardLight, 20: oneimage.BlendSoftLight,
		21: oneimage.BlendDifference, 22: oneimage.BlendExclusion, 23: oneimage.BlendMultiply,
		24: oneimage.BlendHue, 25: oneimage.BlendSaturation, 26: oneimage.BlendColor, 27: oneimage.BlendLuminosity,
	}
	if int(m) < len(modes) {
		return uint8(modes[m]), uint8(oneimage.CompSrcOver)
	}
	return uint8(oneimage.BlendNormal), uint8(oneimage.CompSrcOver)
}

// srcOver adds the premultiplied plane s onto d.
func srcOver(d, s []float32) {
	for i := 0; i+3 < len(d) && i+3 < len(s); i += 4 {
		k := 1 - s[i+3]
		d[i] = s[i] + d[i]*k
		d[i+1] = s[i+1] + d[i+1]*k
		d[i+2] = s[i+2] + d[i+2]*k
		d[i+3] = s[i+3] + d[i+3]*k
	}
}

type rampStop struct {
	off float64
	c   [4]float32 // straight RGBA
}

// colour resolves a palette entry and alpha: 0xFFFF is the text colour.
func (r *colrRender) colour(pal int, alpha float64) [4]float32 {
	var c [4]float32
	if pal == 0xFFFF {
		c = r.fg
	} else if cc, ok := r.g.t.colour(r.g.palette, pal); ok {
		c = cc
	}
	c[3] *= float32(math.Min(math.Max(alpha, 0), 1))
	return c
}

func (r *colrRender) leaf(nd *paintNode, m affine64, mask, dst []float32) {
	r.work += r.w * r.h
	if r.work > colrMaxWork {
		r.failed = true
		return
	}
	put := func(i int, c [4]float32) {
		a := c[3]
		if mask != nil {
			a *= mask[i]
		}
		if a <= 0 {
			return
		}
		k := 1 - a
		o := dst[4*i : 4*i+4]
		o[0] = c[0]*a + o[0]*k
		o[1] = c[1]*a + o[1]*k
		o[2] = c[2]*a + o[2]*k
		o[3] = a + o[3]*k
	}
	if nd.kind == pkSolid {
		c := r.colour(nd.pal, nd.alph)
		for i := 0; i < r.w*r.h; i++ {
			put(i, c)
		}
		return
	}
	inv, ok := invertAffine(m)
	if !ok {
		return
	}
	stops := make([]rampStop, len(nd.stops))
	for i, s := range nd.stops {
		stops[i] = rampStop{s.off, r.colour(s.pal, s.alph)}
	}
	var at func(x, y float64) float64
	switch nd.kind {
	case pkLinear:
		x0, y0 := nd.p[0], nd.p[1]
		vx, vy := nd.p[2]-x0, nd.p[3]-y0
		dx, dy := nd.p[4]-x0, nd.p[5]-y0
		dl := math.Hypot(dx, dy)
		if dl == 0 {
			return
		}
		// The gradient line is the projection of p1 on the normal to p0p2.
		nx, ny := -dy/dl, dx/dl
		k := vx*nx + vy*ny
		ex, ey := k*nx, k*ny
		l2 := ex*ex + ey*ey
		if l2 == 0 {
			return
		}
		at = func(x, y float64) float64 { return ((x-x0)*ex + (y-y0)*ey) / l2 }
	case pkRadial:
		c0x, c0y, r0 := nd.p[0], nd.p[1], nd.p[2]
		cx, cy, dr := nd.p[3]-c0x, nd.p[4]-c0y, nd.p[5]-nd.p[2]
		a := cx*cx + cy*cy - dr*dr
		at = func(x, y float64) float64 {
			px, py := x-c0x, y-c0y
			b := px*cx + py*cy + r0*dr
			c := px*px + py*py - r0*r0
			if math.Abs(a) < 1e-9 {
				if b == 0 {
					return math.NaN()
				}
				s := c / (2 * b)
				if r0+s*dr < 0 {
					return math.NaN()
				}
				return s
			}
			disc := b*b - a*c
			if disc < 0 {
				return math.NaN()
			}
			sq := math.Sqrt(disc)
			s1, s2 := (b+sq)/a, (b-sq)/a
			hi, lo := math.Max(s1, s2), math.Min(s1, s2)
			switch {
			case r0+hi*dr >= 0:
				return hi
			case r0+lo*dr >= 0:
				return lo
			}
			return math.NaN()
		}
	default: // sweep
		cx, cy := nd.p[0], nd.p[1]
		s0, s1 := nd.p[2], nd.p[3]
		span := s1 - s0
		at = func(x, y float64) float64 {
			ang := math.Atan2(y-cy, x-cx) * 180 / math.Pi
			if ang < 0 {
				ang += 360
			}
			if span == 0 {
				if ang >= s0 {
					return 2
				}
				return -1
			}
			// Angles of a sweep that starts below zero wrap around.
			t := (ang - s0) / span
			if t < 0 && s0 < 0 {
				t = (ang + 360 - s0) / span
			}
			return t
		}
	}
	for y := 0; y < r.h; y++ {
		for x := 0; x < r.w; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			t := at(inv.a*fx+inv.c*fy+inv.e, inv.b*fx+inv.d*fy+inv.f)
			if math.IsNaN(t) {
				continue
			}
			put(y*r.w+x, rampAt(stops, t, nd.ext))
		}
	}
}

func invertAffine(m affine64) (affine64, bool) {
	det := m.a*m.d - m.b*m.c
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return affine64{}, false
	}
	a, b := m.d/det, -m.b/det
	c, d := -m.c/det, m.a/det
	return affine64{a: a, b: b, c: c, d: d, e: -(a*m.e + c*m.f), f: -(b*m.e + d*m.f)}, true
}

// rampAt evaluates a colour line at t. The stops' span is the unit interval of
// the extend mode (pad, repeat, reflect); colours blend as straight RGBA.
func rampAt(s []rampStop, t float64, ext uint8) [4]float32 {
	first, last := s[0], s[len(s)-1]
	span := last.off - first.off
	if len(s) == 1 || span <= 0 {
		if t > first.off && len(s) > 0 && ext == 0 {
			return last.c
		}
		return first.c
	}
	u := (t - first.off) / span
	switch ext {
	case 1:
		u -= math.Floor(u)
	case 2:
		u = math.Mod(math.Abs(u), 2)
		if u > 1 {
			u = 2 - u
		}
	default:
		u = math.Min(math.Max(u, 0), 1)
	}
	v := first.off + u*span
	if v <= first.off {
		return first.c
	}
	for i := 1; i < len(s); i++ {
		if v <= s[i].off {
			a, b := s[i-1], s[i]
			d := b.off - a.off
			if d <= 0 {
				return b.c
			}
			f := float32((v - a.off) / d)
			var o [4]float32
			for k := range o {
				o[k] = a.c[k] + (b.c[k]-a.c[k])*f
			}
			return o
		}
	}
	return last.c
}
