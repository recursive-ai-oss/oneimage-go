package layers

import (
	"image"
	"image/color"
	"math"
	"sort"

	"recursiveai.org/go/oneimage"
)

// ---------------------------------------------------------------- helpers

// layerGauss blurs a w by h field in place with a Gaussian of standard
// deviation sigma: exact up to sigma 2.5, three box blurs beyond. Edges
// clamp.
func layerGauss(a []float32, w, h int, sigma float64) {
	layerGaussSized(a, w, h, sigma, 2.5)
}

// layerGaussExact blurs with a sampled Gaussian up to sigma 16, where three
// box passes would no longer be indistinguishable from it; mask feather uses
// it so the result follows the documented formula.
func layerGaussExact(a []float32, w, h int, sigma float64) {
	layerGaussSized(a, w, h, sigma, 16)
}

func layerGaussSized(a []float32, w, h int, sigma, boxAbove float64) {
	if sigma <= 0 || w == 0 || h == 0 {
		return
	}
	tmp := make([]float32, max(w, h))
	if sigma > boxAbove {
		for _, r := range layerBoxRadii(sigma) {
			for y := 0; y < h; y++ {
				layerBox(a[y*w:(y+1)*w], tmp, 1, w, r)
			}
			col := make([]float32, h)
			for x := 0; x < w; x++ {
				for y := 0; y < h; y++ {
					col[y] = a[y*w+x]
				}
				layerBox(col, tmp, 1, h, r)
				for y := 0; y < h; y++ {
					a[y*w+x] = col[y]
				}
			}
		}
		return
	}
	rad := int(math.Ceil(sigma*3)) + 1
	k := make([]float32, 2*rad+1)
	var sum float64
	for i := range k {
		v := math.Exp(-float64((i-rad)*(i-rad)) / (2 * sigma * sigma))
		k[i] = float32(v)
		sum += v
	}
	for i := range k {
		k[i] /= float32(sum)
	}
	conv := func(line []float32) {
		copy(tmp[:len(line)], line)
		n := len(line)
		for i := 0; i < n; i++ {
			var s float32
			for j := -rad; j <= rad; j++ {
				idx := min(max(i+j, 0), n-1)
				s += tmp[idx] * k[j+rad]
			}
			line[i] = s
		}
	}
	for y := 0; y < h; y++ {
		conv(a[y*w : (y+1)*w])
	}
	col := make([]float32, h)
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			col[y] = a[y*w+x]
		}
		conv(col)
		for y := 0; y < h; y++ {
			a[y*w+x] = col[y]
		}
	}
}

// layerBoxRadii gives three box radii whose blur has the variance of a
// Gaussian of the given sigma.
func layerBoxRadii(sigma float64) [3]int {
	wi := math.Sqrt(12*sigma*sigma/3 + 1)
	wl := int(math.Floor(wi))
	if wl%2 == 0 {
		wl--
	}
	wu := wl + 2
	m := int(math.Round((12*sigma*sigma - 3*float64(wl*wl) - 12*float64(wl) - 9) / (-4*float64(wl) - 4)))
	var r [3]int
	for i := range r {
		if i < m {
			r[i] = (wl - 1) / 2
		} else {
			r[i] = (wu - 1) / 2
		}
	}
	return r
}

func layerBox(line, tmp []float32, _ int, n, r int) {
	if r <= 0 {
		return
	}
	copy(tmp[:n], line)
	var sum float32
	inv := 1 / float32(2*r+1)
	for i := -r; i <= r; i++ {
		sum += tmp[min(max(i, 0), n-1)]
	}
	for i := 0; i < n; i++ {
		line[i] = sum * inv
		sum += tmp[min(i+r+1, n-1)] - tmp[max(i-r, 0)]
	}
}

// layerEDT returns the squared distance from every pixel to the nearest
// pixel where src is true (Felzenszwalb and Huttenlocher), or a large value
// if there is none.
func layerEDT(src []bool, w, h int) []float32 {
	const inf = 1e12
	f := make([]float32, w*h)
	for i, s := range src {
		if s {
			f[i] = 0
		} else {
			f[i] = inf
		}
	}
	pass := func(get func(i int) float32, set func(i int, v float32), n int) {
		v := make([]int, n)
		z := make([]float32, n+1)
		d := make([]float32, n)
		for i := range d {
			d[i] = get(i)
		}
		k := 0
		v[0] = 0
		z[0], z[1] = -inf, inf
		for q := 1; q < n; q++ {
			for {
				p := v[k]
				s := ((d[q] + float32(q*q)) - (d[p] + float32(p*p))) / float32(2*q-2*p)
				if s <= z[k] && k > 0 {
					k--
					continue
				}
				if s <= z[k] {
					v[0] = q
					z[0], z[1] = -inf, inf
					break
				}
				k++
				v[k] = q
				z[k], z[k+1] = s, inf
				break
			}
		}
		k = 0
		for q := 0; q < n; q++ {
			for z[k+1] < float32(q) {
				k++
			}
			p := v[k]
			set(q, float32((q-p)*(q-p))+d[p])
		}
	}
	for x := 0; x < w; x++ {
		pass(func(i int) float32 { return f[i*w+x] }, func(i int, v float32) { f[i*w+x] = v }, h)
	}
	for y := 0; y < h; y++ {
		pass(func(i int) float32 { return f[y*w+i] }, func(i int, v float32) { f[y*w+i] = v }, w)
	}
	return f
}

// layerSignedDist returns the signed distance from each pixel centre to the
// edge of the shape a (positive inside), exact for hard edges and from the
// coverage for antialiased ones.
func layerSignedDist(a []float32, w, h int) []float32 {
	in := make([]bool, len(a))
	out := make([]bool, len(a))
	for i, v := range a {
		in[i] = v >= 0.5
		out[i] = !in[i]
	}
	dOut := layerEDT(out, w, h) // distance to nearest outside pixel
	dIn := layerEDT(in, w, h)
	sd := make([]float32, len(a))
	for i, v := range a {
		switch {
		case v > 0 && v < 1:
			sd[i] = v - 0.5
		case in[i]:
			sd[i] = float32(math.Sqrt(float64(min(dOut[i], 1e8)))) - 0.5
		default:
			sd[i] = -(float32(math.Sqrt(float64(min(dIn[i], 1e8)))) - 0.5)
		}
	}
	return sd
}

func layerClamp01(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// ---------------------------------------------------------------- shape

// alphaOf returns the alpha of the shape the style follows over r.
func (c *lctx) shapeAt(n *rnode, r image.Rectangle) []float32 {
	w, h := r.Dx(), r.Dy()
	a := make([]float32, w*h)
	cov := c.maskCov(n.mask, r)
	if n.kind == KindPixel && !n.style.ShapeFromMask {
		ov := r.Intersect(image.Rect(n.x, n.y, n.x+n.w, n.y+n.h))
		pm := c.sn.doc.spill.pageIn(n.pix)
		for y := ov.Min.Y; y < ov.Max.Y; y++ {
			for x := ov.Min.X; x < ov.Max.X; x++ {
				o := (y-n.y)*pm.Stride + (x-n.x)*4 + 3
				var v float32
				switch {
				case pm.Pix8 != nil:
					v = float32(pm.Pix8[o]) * (1.0 / 255)
				case pm.Pix16 != nil:
					v = float32(pm.Pix16[o]) * (1.0 / 65535)
				default:
					v = layerClamp01(pm.PixF[o])
				}
				a[(y-r.Min.Y)*w+x-r.Min.X] = v
			}
		}
		if cov != nil {
			for i := range a {
				a[i] *= cov[i]
			}
		}
		return a
	}
	for i := range a {
		a[i] = 1
		if cov != nil {
			a[i] = cov[i]
		}
	}
	return a
}

// ---------------------------------------------------------------- styled drawing

// drawStyled draws a pixel or fill layer with its effects onto s. Effects
// that lie outside the shape (shadows, glows, outer bevels) go straight onto
// s with their own blend modes; the layer's pixels and the interior effects
// are composed on a transparent surface that is then laid over s with the
// layer's blend mode and opacity.
func (c *lctx) drawStyled(n *rnode, s *surf) {
	st := n.style
	lop := n.opacity
	shape := c.shapeAt(n, c.rect)
	var fx []LayerEffect
	for _, e := range st.Effects {
		if !e.common().Disabled {
			fx = append(fx, e)
		}
	}
	paintOut := func(px []float32, blendMode oneimage.BlendMode, op float64) {
		c.blendOnto(s.px, px, nil, blendMode, oneimage.CompSrcOver, float32(op)*lop)
	}
	for _, e := range fx {
		if d, ok := e.(*DropShadow); ok {
			paintOut(c.dropShadow(n, d, shape), d.Blend, d.Opacity)
		}
	}
	for _, e := range fx {
		if g, ok := e.(*OuterGlow); ok {
			paintOut(c.outerGlow(n, g, shape), g.Blend, g.Opacity)
		}
	}
	for _, e := range fx {
		if b, ok := e.(*BevelEmboss); ok && b.Style != "inner-bevel" {
			hl, sh := c.bevel(n, b, false)
			paintOut(hl, b.HighlightBlend, b.HighlightOpacity*b.Opacity)
			paintOut(sh, b.ShadowBlend, b.ShadowOpacity*b.Opacity)
		}
	}
	// the layer itself
	L := c.getSurf()
	defer c.putSurf(L)
	if content := c.content(n, c.rect); content != nil {
		copy(L.px, content)
		cov := c.maskCov(n.mask, c.rect)
		for i := 0; i < len(L.px)/4; i++ {
			al := L.px[4*i+3]
			if cov != nil {
				al = c.q(al * cov[i])
			}
			if n.fill < 1 {
				al = c.q(al * n.fill)
			}
			L.px[4*i+3] = al
		}
	}
	atop := func(px []float32, blendMode oneimage.BlendMode, op float64) {
		c.blendOnto(L.px, px, nil, blendMode, oneimage.CompSrcAtop, float32(op))
	}
	for _, e := range fx {
		switch t := e.(type) {
		case *ColorOverlay:
			// the overlay recolours: the layer's own alpha (already in L, and
			// atop keeps it) is the only coverage, so the paint is not shaped
			// by it a second time
			atop(c.solidPaint(c.ones(len(shape)), t.Color), t.Blend, t.Opacity)
		case *GradientOverlay:
			atop(c.gradientPaint(n, &t.Fill, shape, nil, 0), t.Blend, t.Opacity)
		case *PatternOverlay:
			atop(c.patternPaint(n, &t.Fill, shape), t.Blend, t.Opacity)
		}
	}
	for _, e := range fx {
		if t, ok := e.(*Satin); ok {
			atop(c.satin(n, t, shape), t.Blend, t.Opacity)
		}
	}
	for _, e := range fx {
		if t, ok := e.(*InnerGlow); ok {
			atop(c.innerGlow(n, t, shape), t.Blend, t.Opacity)
		}
	}
	for _, e := range fx {
		if t, ok := e.(*InnerShadow); ok {
			atop(c.innerShadow(n, t, shape), t.Blend, t.Opacity)
		}
	}
	for _, e := range fx {
		if b, ok := e.(*BevelEmboss); ok && b.Style != "outer-bevel" {
			hl, sh := c.bevel(n, b, true)
			atop(hl, b.HighlightBlend, b.HighlightOpacity*b.Opacity)
			atop(sh, b.ShadowBlend, b.ShadowOpacity*b.Opacity)
		}
	}
	for _, e := range fx {
		if t, ok := e.(*Stroke); ok {
			c.blendOnto(L.px, c.stroke(n, t, shape), nil, t.Blend, oneimage.CompSrcOver, float32(t.Opacity))
		}
	}
	c.blendOnto(s.px, L.px, nil, n.blend, oneimage.CompSrcOver, lop)
}

func maxf(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

// solidPaint returns a tile of colour col with alpha a times the colour's.
func (c *lctx) solidPaint(a []float32, col color.NRGBA) []float32 {
	px := make([]float32, len(a)*4)
	r, g, b, ca := float32(col.R)/255, float32(col.G)/255, float32(col.B)/255, float32(col.A)/255
	for i, v := range a {
		px[4*i], px[4*i+1], px[4*i+2], px[4*i+3] = r, g, b, c.q(v*ca)
	}
	return px
}

// lightOffset is how far a shadow of the given light angle and distance
// falls from its shape: away from the light, which sits angle degrees
// counter-clockwise from the right.
func lightOffset(angle, dist float64) (int, int) {
	rad := angle * math.Pi / 180
	return int(math.Round(-math.Cos(rad) * dist)), int(math.Round(math.Sin(rad) * dist))
}

// blurredShape returns the blur of the inverse (or the shape) of n over the
// tile shifted by (ox, oy), as a tile-sized slice.
func (c *lctx) blurredShape(n *rnode, invert bool, ox, oy int, sigma, grow float64) []float32 {
	margin := int(math.Ceil(3*sigma)) + 2 + int(math.Ceil(grow))
	win := c.rect.Sub(image.Pt(ox, oy)).Inset(-margin)
	a := c.shapeAt(n, win)
	if invert {
		for i := range a {
			a[i] = 1 - a[i]
		}
	}
	ww := win.Dx()
	if grow > 0 {
		layerGrow(a, ww, win.Dy(), grow)
	}
	layerGauss(a, ww, win.Dy(), sigma)
	out := make([]float32, c.w*c.h)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			out[y*c.w+x] = a[(y+margin)*ww+x+margin]
		}
	}
	return out
}

// layerGrow dilates the shape a by r pixels, measured from its edge. A pixel
// outside the shape is covered when the distance from its centre to the
// nearest pixel square of the shape is within r; the edge is hard and the
// blur that follows softens it. Spread and choke grow the shape before the
// blur, so the half-strength contour of a full spread lies size pixels from
// the edge.
func layerGrow(a []float32, w, h int, r float64) {
	k := int(math.Ceil(r)) + 1   // farther pixels stay uncovered
	gap := func(t int) float32 { // distance from a centre to the near side of a pixel t away
		if t <= 0 {
			return 0
		}
		return float32(t) - 0.5
	}
	const inf = float32(1e30)
	// g[y*w+x] = squared vertical gap from (x, y) to the nearest shape pixel in its column
	g := make([]float32, len(a))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			best := inf
			for t := 0; t <= k && best > 0; t++ {
				v := gap(t)
				v *= v
				if v >= best {
					break
				}
				if (y-t >= 0 && a[(y-t)*w+x] >= 0.5) || (y+t < h && a[(y+t)*w+x] >= 0.5) {
					best = v
				}
			}
			g[y*w+x] = best
		}
	}
	r2 := float32(r)
	for y := 0; y < h; y++ {
		row := g[y*w : (y+1)*w]
		for x := 0; x < w; x++ {
			if a[y*w+x] >= 0.5 {
				continue
			}
			best := inf
			for t := max(x-k, 0); t <= min(x+k, w-1); t++ {
				dx := gap(max(x-t, t-x))
				if v := dx*dx + row[t]; v < best {
					best = v
				}
			}
			if best < inf {
				if float32(math.Sqrt(float64(best))) <= r2 {
					a[y*w+x] = 1
				}
			}
		}
	}
}

func (c *lctx) dropShadow(n *rnode, e *DropShadow, shape []float32) []float32 {
	ox, oy := lightOffset(e.Angle, e.Distance)
	a := c.blurredShape(n, false, ox, oy, 0.41*e.Size, e.Spread*e.Size)
	for i := range a {
		v := e.Contour.eval(a[i])
		if e.KnockedOut {
			v *= 1 - shape[i]
		}
		a[i] = v
	}
	return c.solidPaint(a, e.Color)
}

func (c *lctx) innerShadow(n *rnode, e *InnerShadow, shape []float32) []float32 {
	ox, oy := lightOffset(e.Angle, e.Distance)
	a := c.blurredShape(n, true, ox, oy, 0.41*e.Size, e.Choke*e.Size)
	for i := range a {
		a[i] = e.Contour.eval(a[i]) * shape[i]
	}
	return c.solidPaint(a, e.Color)
}

func (c *lctx) outerGlow(n *rnode, e *OuterGlow, shape []float32) []float32 {
	a := c.blurredShape(n, false, 0, 0, 0.41*e.Size, e.Spread*e.Size)
	for i := range a {
		v := a[i]
		if e.Range > 0 && e.Range < 1 {
			v = layerClamp01(v / float32(e.Range))
		}
		a[i] = e.Contour.eval(v) * (1 - shape[i])
	}
	if e.Gradient == nil {
		return c.solidPaint(a, e.Color)
	}
	// colour by distance outside the shape: first stop at the edge
	margin := int(math.Ceil(e.Size)) + 2
	win := c.rect.Inset(-margin)
	sd := layerSignedDist(c.shapeAt(n, win), win.Dx(), win.Dy())
	px := make([]float32, len(a)*4)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			t := layerClamp01(float32(-sd[(y+margin)*win.Dx()+x+margin]) / float32(maxf(float32(e.Size), 1)))
			r, g, b, ga := gradientAt(e.Gradient, t)
			i := y*c.w + x
			px[4*i], px[4*i+1], px[4*i+2], px[4*i+3] = r, g, b, c.q(a[i]*ga)
		}
	}
	return px
}

func (c *lctx) innerGlow(n *rnode, e *InnerGlow, shape []float32) []float32 {
	edge := c.blurredShape(n, true, 0, 0, 0.41*e.Size, e.Choke*e.Size)
	a := make([]float32, len(edge))
	for i := range a {
		v := edge[i]
		if e.Range > 0 && e.Range < 1 {
			v = layerClamp01(v / float32(e.Range))
		}
		if e.Source == "center" {
			v = 1 - v
		}
		a[i] = e.Contour.eval(v) * shape[i]
	}
	if e.Gradient == nil {
		return c.solidPaint(a, e.Color)
	}
	margin := int(math.Ceil(e.Size)) + 2
	win := c.rect.Inset(-margin)
	sd := layerSignedDist(c.shapeAt(n, win), win.Dx(), win.Dy())
	px := make([]float32, len(a)*4)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			t := layerClamp01(sd[(y+margin)*win.Dx()+x+margin] / float32(maxf(float32(e.Size), 1)))
			if e.Source == "center" {
				t = 1 - t
			}
			r, g, b, ga := gradientAt(e.Gradient, t)
			i := y*c.w + x
			px[4*i], px[4*i+1], px[4*i+2], px[4*i+3] = r, g, b, c.q(a[i]*ga)
		}
	}
	return px
}

func (c *lctx) satin(n *rnode, e *Satin, shape []float32) []float32 {
	ox, oy := lightOffset(e.Angle+180, e.Distance)
	a1 := c.blurredShape(n, false, ox, oy, 0.41*e.Size, 0)
	a2 := c.blurredShape(n, false, -ox, -oy, 0.41*e.Size, 0)
	a := make([]float32, len(a1))
	for i := range a {
		v := a1[i] - a2[i]
		if v < 0 {
			v = -v
		}
		if e.Inverted {
			v = 1 - v
		}
		a[i] = e.Contour.eval(layerClamp01(v)) * shape[i]
	}
	return c.solidPaint(a, e.Color)
}

// stroke paints the stroke ring from the signed distance of the shape.
func (c *lctx) stroke(n *rnode, e *Stroke, shape []float32) []float32 {
	margin := int(math.Ceil(e.Size)) + 2
	win := c.rect.Inset(-margin)
	ww := win.Dx()
	sd := layerSignedDist(c.shapeAt(n, win), ww, win.Dy())
	size := float32(e.Size)
	cov := make([]float32, c.w*c.h)
	tpos := make([]float32, c.w*c.h)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			d := sd[(y+margin)*ww+x+margin] // positive inside
			var v float32
			switch e.Position {
			case "outside":
				v = layerClamp01(d+size+0.5) * layerClamp01(0.5-d)
				tpos[y*c.w+x] = layerClamp01(-d / maxf(size, 1))
			case "inside":
				v = layerClamp01(size-d+0.5) * layerClamp01(d+0.5)
				tpos[y*c.w+x] = layerClamp01(d / maxf(size, 1))
			default:
				v = layerClamp01(size/2 - absf(d) + 0.5)
				tpos[y*c.w+x] = layerClamp01(absf(d) / maxf(size/2, 1))
			}
			cov[y*c.w+x] = v
		}
	}
	switch {
	case e.Gradient != nil:
		return c.gradientPaint(n, e.Gradient, cov, tpos, 0)
	case e.PatternFill != nil:
		return c.patternPaint(n, e.PatternFill, cov)
	}
	return c.solidPaint(cov, e.Color)
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// ---------------------------------------------------------------- gradients and patterns

// gradientAt evaluates the gradient at t in 0..1 and returns straight colour
// and alpha.
func gradientAt(g *EffectGradient, t float32) (r, gg, b, a float32) {
	cs := g.Colors
	if !sort.SliceIsSorted(cs, func(i, j int) bool { return cs[i].Location < cs[j].Location }) {
		cs = append([]GradientColorStop(nil), cs...)
		sort.SliceStable(cs, func(i, j int) bool { return cs[i].Location < cs[j].Location })
	}
	ease := func(f, mid float64) float64 {
		if mid > 0 && mid < 1 && mid != 0.5 {
			f = math.Pow(f, math.Log(0.5)/math.Log(mid))
		}
		s := f * f * (3 - 2*f)
		return f*(1-g.Smoothness) + s*g.Smoothness
	}
	x := float64(t)
	var col [3]float64
	switch {
	case x <= cs[0].Location:
		col = nrgbF(cs[0].Color)
	case x >= cs[len(cs)-1].Location:
		col = nrgbF(cs[len(cs)-1].Color)
	default:
		i := 1
		for cs[i].Location < x {
			i++
		}
		f := (x - cs[i-1].Location) / math.Max(cs[i].Location-cs[i-1].Location, 1e-9)
		f = ease(f, cs[i-1].Midpoint)
		c0, c1 := nrgbF(cs[i-1].Color), nrgbF(cs[i].Color)
		for k := range col {
			col[k] = c0[k] + (c1[k]-c0[k])*f
		}
	}
	op := 1.0
	if os := g.Opacities; len(os) > 0 {
		switch {
		case x <= os[0].Location:
			op = os[0].Opacity
		case x >= os[len(os)-1].Location:
			op = os[len(os)-1].Opacity
		default:
			i := 1
			for os[i].Location < x {
				i++
			}
			f := (x - os[i-1].Location) / math.Max(os[i].Location-os[i-1].Location, 1e-9)
			f = ease(f, os[i-1].Midpoint)
			op = os[i-1].Opacity + (os[i].Opacity-os[i-1].Opacity)*f
		}
	}
	return float32(col[0]), float32(col[1]), float32(col[2]), float32(op)
}

func nrgbF(c color.NRGBA) [3]float64 {
	return [3]float64{float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255}
}

// gradientPaint lays the fill out and paints it with alpha cov. burst, when
// not nil, is the position along a shape burst.
func (c *lctx) gradientPaint(n *rnode, f *GradientFill, cov, burst []float32, _ int) []float32 {
	box := image.Rect(0, 0, c.sn.w, c.sn.h)
	if f.AlignWithLayer && !n.align.Empty() {
		box = n.align
	}
	bw, bh := float64(box.Dx()), float64(box.Dy())
	cx := float64(box.Min.X) + bw/2 + f.OffsetX*bw
	cy := float64(box.Min.Y) + bh/2 + f.OffsetY*bh
	th := f.Angle * math.Pi / 180
	ux, uy := math.Cos(th), -math.Sin(th)
	ext := math.Max(math.Abs(bw*ux)+math.Abs(bh*uy), 1) * f.Scale
	rad := math.Max(math.Hypot(bw, bh)/2*f.Scale, 1)
	px := make([]float32, len(cov)*4)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			i := y*c.w + x
			if cov[i] <= 0 {
				continue
			}
			dx, dy := float64(c.rect.Min.X+x)+0.5-cx, float64(c.rect.Min.Y+y)+0.5-cy
			var t float64
			switch {
			case burst != nil || f.Style == GradientBurst:
				if burst != nil {
					t = float64(burst[i])
				}
			case f.Style == GradientLinear:
				t = (dx*ux+dy*uy)/ext + 0.5
			case f.Style == GradientRadial:
				t = math.Hypot(dx, dy) / rad
			case f.Style == GradientAngle:
				t = (math.Atan2(-dy, dx)-th)/(2*math.Pi) + 0.5
				t -= math.Floor(t)
			case f.Style == GradientReflected:
				t = math.Abs((dx*ux+dy*uy)/ext) * 2
			default: // diamond
				p, q := dx*ux+dy*uy, -dx*uy+dy*ux
				t = (math.Abs(p) + math.Abs(q)) / rad
			}
			if f.Reverse {
				t = 1 - t
			}
			r, g, b, a := gradientAt(&f.Gradient, float32(math.Min(math.Max(t, 0), 1)))
			px[4*i], px[4*i+1], px[4*i+2], px[4*i+3] = r, g, b, c.q(cov[i]*a)
		}
	}
	return px
}

func (c *lctx) patternPaint(n *rnode, f *PatternFill, cov []float32) []float32 {
	p := &f.Pattern
	ox, oy := 0.0, 0.0
	if f.LinkWithLayer && !n.align.Empty() {
		ox, oy = float64(n.align.Min.X), float64(n.align.Min.Y)
	}
	px := make([]float32, len(cov)*4)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			i := y*c.w + x
			if cov[i] <= 0 {
				continue
			}
			u := math.Floor((float64(c.rect.Min.X+x) + 0.5 - ox - f.PhaseX) / f.Scale)
			v := math.Floor((float64(c.rect.Min.Y+y) + 0.5 - oy - f.PhaseY) / f.Scale)
			ix := int(math.Mod(math.Mod(u, float64(p.Width))+float64(p.Width), float64(p.Width)))
			iy := int(math.Mod(math.Mod(v, float64(p.Height))+float64(p.Height), float64(p.Height)))
			o := (iy*p.Width + ix) * 4
			px[4*i], px[4*i+1], px[4*i+2] = float32(p.NRGBA[o])/255, float32(p.NRGBA[o+1])/255, float32(p.NRGBA[o+2])/255
			px[4*i+3] = c.q(cov[i] * float32(p.NRGBA[o+3]) / 255)
		}
	}
	return px
}

// ---------------------------------------------------------------- bevel and emboss

// bevel lights the shape as a height field and returns the highlight and
// shadow paints for the inside part (inside true) or the outside part.
func (c *lctx) bevel(n *rnode, e *BevelEmboss, inside bool) (hl, sh []float32) {
	size := float32(math.Max(e.Size, 1))
	soft := e.bevelSoft()
	margin := int(math.Ceil(float64(size)+3.5*soft)) + 3
	win := c.rect.Inset(-margin)
	ww, wh := win.Dx(), win.Dy()
	shapeW := c.shapeAt(n, win)
	sd := layerSignedDist(shapeW, ww, wh)
	height := make([]float32, ww*wh)
	for i, d := range sd {
		var v float32
		switch e.Style {
		case "inner-bevel":
			v = layerClamp01(d / size)
		case "outer-bevel":
			v = layerClamp01(1 + d/size)
		case "emboss":
			v = layerClamp01(0.5 + d/(2*size))
		case "pillow-emboss":
			if d >= 0 {
				v = 1 - layerClamp01(d/size)
			} else {
				v = layerClamp01(1 + d/size)
			}
			v = layerClamp01(v)
		default: // stroke-emboss: a ridge along the edge
			v = layerClamp01(1 - absf(d)/size)
		}
		height[i] = v
	}
	if soft > 0 {
		layerGauss(height, ww, wh, soft)
	}
	rad, alt := e.Angle*math.Pi/180, e.Altitude*math.Pi/180
	lx, ly, lz := math.Cos(rad)*math.Cos(alt), -math.Sin(rad)*math.Cos(alt), math.Sin(alt)
	scale := e.Depth * float64(size)
	if !e.Up {
		scale = -scale
	}
	hl = make([]float32, c.w*c.h*4)
	sh = make([]float32, c.w*c.h*4)
	shapeTile := make([]float32, c.w*c.h)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			shapeTile[y*c.w+x] = shapeW[(y+margin)*ww+x+margin]
		}
	}
	hr, hg, hb, ha := float32(e.HighlightColor.R)/255, float32(e.HighlightColor.G)/255, float32(e.HighlightColor.B)/255, float32(e.HighlightColor.A)/255
	sr, sg, sb, sa := float32(e.ShadowColor.R)/255, float32(e.ShadowColor.G)/255, float32(e.ShadowColor.B)/255, float32(e.ShadowColor.A)/255
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			wx, wy := x+margin, y+margin
			gx := float64(height[wy*ww+wx+1]-height[wy*ww+wx-1]) / 2 * scale
			gy := float64(height[(wy+1)*ww+wx]-height[(wy-1)*ww+wx]) / 2 * scale
			inv := 1 / math.Sqrt(gx*gx+gy*gy+1)
			shade := (-gx*lx-gy*ly+lz)*inv - lz
			// ignore the faint tails of the blur: they would reach past the effect's reach
			if shade > 0 {
				shade = math.Max(shade-0.004, 0)
			} else {
				shade = math.Min(shade+0.004, 0)
			}
			region := shapeTile[y*c.w+x]
			if !inside {
				region = 1 - region
			}
			if e.Style == "outer-bevel" && inside || e.Style == "inner-bevel" && !inside {
				region = 0
			}
			i := y*c.w + x
			if shade > 0 {
				a := e.Contour.eval(layerClamp01(float32(shade / (0.5*(1-lz) + 1e-9))))
				hl[4*i], hl[4*i+1], hl[4*i+2], hl[4*i+3] = hr, hg, hb, c.q(a*region*ha)
			} else if shade < 0 {
				a := e.Contour.eval(layerClamp01(float32(-shade / (0.5*lz + 1e-9))))
				sh[4*i], sh[4*i+1], sh[4*i+2], sh[4*i+3] = sr, sg, sb, c.q(a*region*sa)
			}
		}
	}
	return hl, sh
}

// ones returns n full-coverage samples.
func (c *lctx) ones(n int) []float32 {
	a := make([]float32, n)
	for i := range a {
		a[i] = 1
	}
	return a
}
