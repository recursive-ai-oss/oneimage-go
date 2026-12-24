package svg

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
)

// extremes writes to each of the n pixels of count lines the largest (dilate)
// or smallest value of each channel within rad pixels along its line, pixels
// beyond the line being transparent black. It takes the same time whatever the
// radius (van Herk and Gil and Werman): the line is cut into blocks of the
// window's length, and a window is the end of one block and the start of the
// next, both kept as running extremes.
func extremes(src, dst []float32, n, count, stepIn, stepLine, rad int, dilate bool) {
	win := 2*rad + 1
	m := n + 2*rad // the line with rad transparent pixels at both ends
	line := make([][4]float32, m)
	head := make([][4]float32, m) // from the start of the block up to here
	tail := make([][4]float32, m) // from here to the end of the block
	pick := func(a, b [4]float32) [4]float32 {
		for c := range a {
			if dilate && b[c] > a[c] || !dilate && b[c] < a[c] {
				a[c] = b[c]
			}
		}
		return a
	}
	for l := range count {
		for i := range n {
			o := l*stepLine + i*stepIn
			copy(line[rad+i][:], src[o:o+4])
		}
		for i := range m {
			if i%win == 0 {
				head[i] = line[i]
			} else {
				head[i] = pick(head[i-1], line[i])
			}
		}
		for i := m - 1; i >= 0; i-- {
			if i == m-1 || i%win == win-1 {
				tail[i] = line[i]
			} else {
				tail[i] = pick(tail[i+1], line[i])
			}
		}
		for i := range n {
			v := pick(tail[i], head[i+win-1])
			copy(dst[l*stepLine+i*stepIn:], v[:])
		}
	}
}

func (fc *fctx) morphology(in *fimg) *fimg {
	rx, ry := 0.0, 0.0
	if l, ok := fc.numbers("radius"); ok || fc.prim.has("radius") {
		switch len(l) {
		case 1:
			rx, ry = l[0], l[0]
		case 2:
			rx, ry = l[0], l[1]
		default:
			return in.clone()
		}
	}
	if rx <= 0 && ry <= 0 || rx < 0 || ry < 0 {
		return in.clone()
	}
	rx, ry = fc.scale2(rx, ry)
	dilate := false
	if v, ok := fc.prim.get("operator"); ok && keyword(v) == "dilate" {
		dilate = true
	}
	w, h := in.r.Dx(), in.r.Dy()
	irx, iry := int(math.Round(rx)), int(math.Round(ry))
	if rx > 0 && irx == 0 {
		irx = 0
	}
	irx, iry = min(irx, w), min(iry, h)
	tmp := make([]float32, len(in.pix))
	copy(tmp, in.pix)
	out := newFimg(in.r, in.linear)
	if irx > 0 {
		extremes(in.pix, tmp, w, h, 4, 4*w, irx, dilate)
	}
	if iry > 0 {
		extremes(tmp, out.pix, h, w, 4*w, 4, iry, dilate)
	} else {
		copy(out.pix, tmp)
	}
	return out
}

func (n *node) has(name string) bool { _, ok := n.get(name); return ok }

func (fc *fctx) tile(in *fimg, inName string) *fimg {
	// The tile is the input's subregion: the primitive that produced it.
	src := in.cell
	if src.Empty() {
		src = in.sub
	}
	if src.Empty() {
		src = fc.reg
	}
	out := newFimg(in.r, in.linear)
	tw, th := src.Dx(), src.Dy()
	if tw <= 0 || th <= 0 {
		return out
	}
	w, h := in.r.Dx(), in.r.Dy()
	for y := 0; y < h; y++ {
		gy := y + in.r.Min.Y
		sy := ((gy-src.Min.Y)%th+th)%th + src.Min.Y
		for x := 0; x < w; x++ {
			gx := x + in.r.Min.X
			sx := ((gx-src.Min.X)%tw+tw)%tw + src.Min.X
			copy(out.pix[4*(y*w+x):4*(y*w+x)+4], in.pix[4*((sy-in.r.Min.Y)*w+sx-in.r.Min.X):][:4])
		}
	}
	return out
}

func (fc *fctx) displacement(in, m *fimg) *fimg {
	scale := fc.num("scale", 0)
	sx, sy := fc.scale2(scale, scale)
	ch := func(a string) int {
		v, _ := fc.prim.get(a)
		switch strings.TrimSpace(v) {
		case "R":
			return 0
		case "G":
			return 1
		case "B":
			return 2
		}
		return 3
	}
	xc, yc := ch("xChannelSelector"), ch("yChannelSelector")
	out := newFimg(in.r, in.linear)
	w, h := in.r.Dx(), in.r.Dy()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := m.pix[4*(y*w+x):]
			a := p[3]
			var c [4]float32
			if a > 0 {
				c = [4]float32{p[0] / a, p[1] / a, p[2] / a, a}
			}
			dx := sx * (float64(c[xc]) - 0.5)
			dy := sy * (float64(c[yc]) - 0.5)
			ix, iy := int(math.Floor(float64(x)+dx+0.5)), int(math.Floor(float64(y)+dy+0.5))
			if ix < 0 || iy < 0 || ix >= w || iy >= h {
				continue
			}
			copy(out.pix[4*(y*w+x):4*(y*w+x)+4], in.pix[4*(iy*w+ix):][:4])
		}
	}
	return out
}

func (fc *fctx) convolve(in *fimg) *fimg {
	bad := newFimg(in.r, in.linear)
	ord, ok := fc.numbers("order")
	if !ok && fc.prim.has("order") {
		return bad
	}
	ox, oy := 3, 3
	switch len(ord) {
	case 0:
	case 1, 2:
		if ord[0] != math.Trunc(ord[0]) || ord[0] <= 0 {
			return bad
		}
		ox, oy = int(ord[0]), int(ord[0])
		if len(ord) == 2 {
			if ord[1] != math.Trunc(ord[1]) || ord[1] <= 0 {
				return bad
			}
			oy = int(ord[1])
		}
	default:
		return bad
	}
	if ox*oy > 4096 {
		return bad
	}
	km, ok := fc.numbers("kernelMatrix")
	if !ok || len(km) != ox*oy {
		return bad
	}
	div := 0.0
	for _, v := range km {
		div += v
	}
	if v, ok := fc.prim.get("divisor"); ok {
		if f, ok := parseNumber(v); ok {
			// A zero divisor means the default, the sum of the kernel
			// (Filter Effects 1 section 9.9).
			if f != 0 {
				div = f
			}
		}
	}
	if math.Abs(div) < 1e-9 {
		div = 1
	}
	bias := fc.num("bias", 0)
	tx, ty := ox/2, oy/2
	if v, ok := fc.prim.get("targetX"); ok {
		f, ok := parseNumber(v)
		if !ok || f < 0 || int(f) >= ox {
			return bad
		}
		tx = int(f)
	}
	if v, ok := fc.prim.get("targetY"); ok {
		f, ok := parseNumber(v)
		if !ok || f < 0 || int(f) >= oy {
			return bad
		}
		ty = int(f)
	}
	edge := "duplicate"
	if v, ok := fc.prim.get("edgeMode"); ok {
		edge = keyword(v)
	}
	preserve := false
	if v, ok := fc.prim.get("preserveAlpha"); ok && keyword(v) == "true" {
		preserve = true
	}
	w, h := in.r.Dx(), in.r.Dy()
	if int64(w)*int64(h)*int64(ox*oy) > 1<<33 {
		return bad
	}
	out := newFimg(in.r, in.linear)
	get := func(x, y int) (r, g, b, a float64) {
		switch edge {
		case "wrap":
			x, y = ((x%w)+w)%w, ((y%h)+h)%h
		case "none":
			if x < 0 || y < 0 || x >= w || y >= h {
				return
			}
		default:
			x, y = max(0, min(w-1, x)), max(0, min(h-1, y))
		}
		p := in.pix[4*(y*w+x):]
		if preserve {
			al := float64(p[3])
			if al > 0 {
				return float64(p[0]) / al, float64(p[1]) / al, float64(p[2]) / al, al
			}
			return 0, 0, 0, 0
		}
		return float64(p[0]), float64(p[1]), float64(p[2]), float64(p[3])
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var sr, sg, sb, sa float64
			for j := 0; j < oy; j++ {
				for i := 0; i < ox; i++ {
					kv := km[(oy-1-j)*ox+(ox-1-i)]
					if kv == 0 {
						continue
					}
					r, g, b, a := get(x-tx+i, y-ty+j)
					sr += r * kv
					sg += g * kv
					sb += b * kv
					sa += a * kv
				}
			}
			o := out.pix[4*(y*w+x):]
			if preserve {
				_, _, _, a := get(x, y)
				al := clamp01(a)
				r, g, b := clamp01(sr/div+bias), clamp01(sg/div+bias), clamp01(sb/div+bias)
				o[0], o[1], o[2], o[3] = float32(r*al), float32(g*al), float32(b*al), float32(al)
			} else {
				al := clamp01(sa/div + bias)
				r, g, b := clamp01(sr/div+bias*al), clamp01(sg/div+bias*al), clamp01(sb/div+bias*al)
				r, g, b = math.Min(r, al), math.Min(g, al), math.Min(b, al)
				o[0], o[1], o[2], o[3] = float32(r), float32(g), float32(b), float32(al)
			}
		}
	}
	return out
}

// ---- Turbulence (SVG 1.1 section 15.25, reference algorithm) ----

const (
	turbBSize = 0x100
	turbBM    = 0xff
	turbN     = 0x1000
)

type turbulence struct {
	lattice  [turbBSize + turbBSize + 2]int
	gradient [4][turbBSize + turbBSize + 2][2]float64
}

func turbRandom(seed int64) int64 {
	const ra, rm, rq, rr = 16807, 2147483647, 127773, 2836
	seed = ra*(seed%rq) - rr*(seed/rq)
	if seed <= 0 {
		seed += rm
	}
	return seed
}

func newTurbulence(seed int64) *turbulence {
	t := &turbulence{}
	if seed <= 0 {
		seed = -(seed % (2147483647 - 1)) + 1
	}
	if seed > 2147483647-1 {
		seed = 2147483647 - 1
	}
	for k := 0; k < 4; k++ {
		for i := 0; i < turbBSize; i++ {
			t.lattice[i] = i
			for j := 0; j < 2; j++ {
				seed = turbRandom(seed)
				t.gradient[k][i][j] = float64((seed%(turbBSize+turbBSize))-turbBSize) / turbBSize
			}
			s := math.Hypot(t.gradient[k][i][0], t.gradient[k][i][1])
			if s != 0 {
				t.gradient[k][i][0] /= s
				t.gradient[k][i][1] /= s
			}
		}
	}
	for i := turbBSize - 1; i > 0; i-- {
		k := t.lattice[i]
		seed = turbRandom(seed)
		j := int(seed % turbBSize)
		t.lattice[i] = t.lattice[j]
		t.lattice[j] = k
	}
	for i := 0; i < turbBSize+2; i++ {
		t.lattice[turbBSize+i] = t.lattice[i]
		for k := 0; k < 4; k++ {
			t.gradient[k][turbBSize+i] = t.gradient[k][i]
		}
	}
	return t
}

type stitch struct {
	on                          bool
	width, height, wrapX, wrapY int
}

func (t *turbulence) noise2(ch int, vx, vy float64, st *stitch) float64 {
	tx := vx + turbN
	bx0 := int(tx)
	bx1 := bx0 + 1
	rx0 := tx - float64(int(tx))
	rx1 := rx0 - 1
	ty := vy + turbN
	by0 := int(ty)
	by1 := by0 + 1
	ry0 := ty - float64(int(ty))
	ry1 := ry0 - 1
	if st.on {
		if bx0 >= st.wrapX {
			bx0 -= st.width
		}
		if bx1 >= st.wrapX {
			bx1 -= st.width
		}
		if by0 >= st.wrapY {
			by0 -= st.height
		}
		if by1 >= st.wrapY {
			by1 -= st.height
		}
	}
	bx0 &= turbBM
	bx1 &= turbBM
	by0 &= turbBM
	by1 &= turbBM
	i, j := t.lattice[bx0], t.lattice[bx1]
	b00, b10 := t.lattice[i+by0], t.lattice[j+by0]
	b01, b11 := t.lattice[i+by1], t.lattice[j+by1]
	sx := rx0 * rx0 * (3 - 2*rx0)
	sy := ry0 * ry0 * (3 - 2*ry0)
	g := &t.gradient[ch]
	u := rx0*g[b00][0] + ry0*g[b00][1]
	v := rx1*g[b10][0] + ry0*g[b10][1]
	a := u + sx*(v-u)
	u = rx0*g[b01][0] + ry1*g[b01][1]
	v = rx1*g[b11][0] + ry1*g[b11][1]
	b := u + sx*(v-u)
	return a + sy*(b-a)
}

func (t *turbulence) turb(ch int, px, py, bfx, bfy float64, octaves int, fractal bool, stitchTiles bool, tx, ty, tw, th float64) float64 {
	var st stitch
	if stitchTiles {
		if bfx != 0 {
			lo := math.Floor(tw*bfx) / tw
			hi := math.Ceil(tw*bfx) / tw
			if bfx/lo < hi/bfx {
				bfx = lo
			} else {
				bfx = hi
			}
		}
		if bfy != 0 {
			lo := math.Floor(th*bfy) / th
			hi := math.Ceil(th*bfy) / th
			if bfy/lo < hi/bfy {
				bfy = lo
			} else {
				bfy = hi
			}
		}
		st.on = true
		st.width = int(tw*bfx + 0.5)
		st.wrapX = int(tx*bfx) + turbN + st.width
		st.height = int(th*bfy + 0.5)
		st.wrapY = int(ty*bfy) + turbN + st.height
	}
	sum := 0.0
	vx, vy := px*bfx, py*bfy
	ratio := 1.0
	for o := 0; o < octaves; o++ {
		n := t.noise2(ch, vx, vy, &st)
		if fractal {
			sum += n / ratio
		} else {
			sum += math.Abs(n) / ratio
		}
		vx *= 2
		vy *= 2
		ratio *= 2
		if st.on {
			st.width *= 2
			st.wrapX = 2*st.wrapX - turbN
			st.height *= 2
			st.wrapY = 2*st.wrapY - turbN
		}
	}
	return sum
}

func (fc *fctx) turbulence(linear bool) *fimg {
	out := newFimg(fc.reg, linear)
	bf := []float64{0, 0}
	if l, ok := fc.numbers("baseFrequency"); ok || fc.prim.has("baseFrequency") {
		switch len(l) {
		case 1:
			bf = []float64{l[0], l[0]}
		case 2:
			bf = l
		default:
			return out
		}
		if bf[0] < 0 || bf[1] < 0 {
			return out
		}
	}
	octaves := int(fc.num("numOctaves", 1))
	if octaves < 0 {
		return out
	}
	octaves = min(octaves, 10)
	seed := int64(fc.num("seed", 0))
	fractal := false
	if v, ok := fc.prim.get("type"); ok && keyword(v) == "fractalnoise" {
		fractal = true
	}
	stitchT := false
	if v, ok := fc.prim.get("stitchTiles"); ok && keyword(v) == "stitch" {
		stitchT = true
	}
	t := newTurbulence(seed)
	inv, ok := fc.c.ctm.invert()
	if !ok {
		return out
	}
	w, h := fc.reg.Dx(), fc.reg.Dy()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ux, uy := inv.apply(float64(x+fc.reg.Min.X), float64(y+fc.reg.Min.Y))
			var c [4]float64
			for ch := 0; ch < 4; ch++ {
				v := t.turb(ch, ux, uy, bf[0], bf[1], octaves, fractal, stitchT, float64(fc.reg.Min.X), float64(fc.reg.Min.Y), float64(fc.reg.Dx()), float64(fc.reg.Dy()))
				if fractal {
					v = (v + 1) / 2
				}
				c[ch] = clamp01(v)
			}
			o := out.pix[4*(y*w+x):]
			o[0], o[1], o[2], o[3] = float32(c[0]*c[3]), float32(c[1]*c[3]), float32(c[2]*c[3]), float32(c[3])
		}
	}
	return out
}

// ---- feImage ----

func (fc *fctx) feImage() (*fimg, error) {
	r := fc.r
	out := newFimg(fc.reg, false)
	href := strings.TrimSpace(hrefOf(fc.prim))
	sub := fc.subregion(fc.prim, fc.reg)
	if sub.Empty() {
		return out, nil
	}
	l := newLayer(fc.reg)
	cc := &rctx{ctm: fc.c.ctm, st: fc.pst, vp: fc.c.vp, dst: l}
	if strings.HasPrefix(href, "#") {
		t := r.doc.ids[href[1:]]
		if t == nil || t.ns != nsSVG {
			return out, nil
		}
		ok, err := r.pushRef(t)
		if err != nil || !ok {
			return out, err
		}
		defer r.popRef()
		r.inUse++
		defer func() { r.inUse-- }()
		// An element is drawn like use: in the user space of the filtered
		// element, translated to the subregion origin when x and y are given.
		if t != r.filterOwner {
			ur := fc.userRegion(fc.prim, fc.reg)
			cc.ctm = cc.ctm.mul(translate(ur.x0, ur.y0))
		}
		if err := r.renderElement(t, cc); err != nil {
			return nil, err
		}
	} else {
		ur := fc.userRegion(fc.prim, fc.reg)
		fake := &node{name: "image", ns: nsSVG, attrs: []attr{
			{"href", href}, {"x", gfmt(ur.x0)}, {"y", gfmt(ur.y0)}, {"width", gfmt(ur.w())}, {"height", gfmt(ur.h())},
		}}
		if v, ok := fc.prim.get("preserveAspectRatio"); ok {
			fake.attrs = append(fake.attrs, attr{"preserveAspectRatio", v})
		}
		st := *fc.pst
		if v, ok := fc.prim.get("image-rendering"); ok {
			switch keyword(v) {
			case "optimizespeed":
				st.nearest = true
			}
		}
		cc.st = &st
		if err := r.drawImage(fake, cc); err != nil {
			return nil, err
		}
	}
	copy(out.pix, l.pix)
	return out, nil
}

func gfmt(v float64) string { return fmtFloat(v) }

func fmtFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// ---- Lighting ----

func (fc *fctx) lighting(in *fimg, linear bool) *fimg {
	k := fc.prim
	var light *node
	for _, c := range k.kids {
		if !c.isText() && c.ns == nsSVG && (c.name == "feDistantLight" || c.name == "fePointLight" || c.name == "feSpotLight") {
			light = c
			break
		}
	}
	out := newFimg(in.r, linear)
	if light == nil {
		return out
	}
	spec := k.name == "feSpecularLighting"
	ss := fc.num("surfaceScale", 1)
	kd := fc.num("diffuseConstant", 1)
	ks := fc.num("specularConstant", 1)
	se := fc.num("specularExponent", 1)
	if spec && (se < 1 || se > 128) {
		return out
	}
	if !spec && kd < 0 {
		kd = 0 // an invalid constant lights nothing: black, opaque
	}
	if spec && ks < 0 {
		return out
	}
	lc := color{1, 1, 1, 1}
	if v, ok := inheritedAttr(k, "lighting-color"); ok {
		if keyword(v) == "currentcolor" {
			lc = fc.pst.color
		} else if c, n, ok := parseColorPrefix(strings.TrimSpace(v)); ok && n == len(strings.TrimSpace(v)) {
			lc = c
		}
	}
	if linear {
		lc.r = float64(srgbToLinearF(float32(lc.r)))
		lc.g = float64(srgbToLinearF(float32(lc.g)))
		lc.b = float64(srgbToLinearF(float32(lc.b)))
	}
	ln := func(n *node, a string, def float64) float64 {
		if v, ok := n.get(a); ok {
			if f, ok := parseNumber(v); ok {
				return f
			}
		}
		return def
	}
	// Light position in device pixels relative to the region origin.
	var lx, ly, lz, px, py, pz float64
	var az, el float64
	m := fc.c.ctm
	if light.name == "feDistantLight" {
		az, el = ln(light, "azimuth", 0)*math.Pi/180, ln(light, "elevation", 0)*math.Pi/180
	} else {
		x, y, z := ln(light, "x", 0), ln(light, "y", 0), ln(light, "z", 0)
		if fc.obbPrim && fc.hasBBox {
			x, y = fc.bbox.x0+x*fc.bbox.w(), fc.bbox.y0+y*fc.bbox.h()
		}
		dx, dy := m.apply(x, y)
		lx, ly, lz = dx-float64(fc.reg.Min.X), dy-float64(fc.reg.Min.Y), z*math.Sqrt(math.Abs(m.det()))
		if light.name == "feSpotLight" {
			x2, y2, z2 := ln(light, "pointsAtX", 0), ln(light, "pointsAtY", 0), ln(light, "pointsAtZ", 0)
			if fc.obbPrim && fc.hasBBox {
				x2, y2 = fc.bbox.x0+x2*fc.bbox.w(), fc.bbox.y0+y2*fc.bbox.h()
			}
			ddx, ddy := m.apply(x2, y2)
			px, py, pz = ddx-float64(fc.reg.Min.X), ddy-float64(fc.reg.Min.Y), z2*math.Sqrt(math.Abs(m.det()))
		}
	}
	spotExp := ln(light, "specularExponent", 1)
	if spotExp < 0 {
		spotExp = 1
	}
	cone, hasCone := 0.0, false
	if light.name == "feSpotLight" {
		if v, ok := light.get("limitingConeAngle"); ok {
			if f, ok := parseNumber(v); ok {
				cone, hasCone = math.Abs(f)*math.Pi/180, true
			}
		}
	}
	w, h := in.r.Dx(), in.r.Dy()
	A := func(x, y int) float64 { return float64(in.pix[4*(y*w+x)+3]) }
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Surface normal with the edge kernels of SVG 1.1 section 15.14.
			xl, xr := max(x-1, 0), min(x+1, w-1)
			yt, yb := max(y-1, 0), min(y+1, h-1)
			var sumX, wX, sumY, wY float64
			for yy := yt; yy <= yb; yy++ {
				wt := 1.0
				if yy == y {
					wt = 2
				}
				sumX += wt * (A(xr, yy) - A(xl, yy))
				wX += wt
			}
			for xx := xl; xx <= xr; xx++ {
				wt := 1.0
				if xx == x {
					wt = 2
				}
				sumY += wt * (A(xx, yb) - A(xx, yt))
				wY += wt
			}
			nx, ny := 0.0, 0.0
			if xr != xl {
				nx = -ss * sumX / (float64(xr-xl) * wX / 2)
			}
			if yb != yt {
				ny = -ss * sumY / (float64(yb-yt) * wY / 2)
			}
			nl := math.Sqrt(nx*nx + ny*ny + 1)
			Nx, Ny, Nz := nx/nl, ny/nl, 1/nl
			var Lx, Ly, Lz float64
			cr, cg, cb := lc.r, lc.g, lc.b
			if light.name == "feDistantLight" {
				Lx, Ly, Lz = math.Cos(az)*math.Cos(el), math.Sin(az)*math.Cos(el), math.Sin(el)
			} else {
				z := ss * A(x, y)
				Lx, Ly, Lz = lx-float64(x), ly-float64(y), lz-z
				d := math.Sqrt(Lx*Lx + Ly*Ly + Lz*Lz)
				if d > 0 {
					Lx, Ly, Lz = Lx/d, Ly/d, Lz/d
				}
				if light.name == "feSpotLight" {
					Sx, Sy, Sz := px-lx, py-ly, pz-lz
					sd := math.Sqrt(Sx*Sx + Sy*Sy + Sz*Sz)
					if sd > 0 {
						Sx, Sy, Sz = Sx/sd, Sy/sd, Sz/sd
					}
					minusLdotS := -(Lx*Sx + Ly*Sy + Lz*Sz)
					if minusLdotS <= 0 || (hasCone && math.Acos(math.Min(1, minusLdotS)) > cone) {
						cr, cg, cb = 0, 0, 0
					} else {
						f := math.Pow(minusLdotS, spotExp)
						cr, cg, cb = cr*f, cg*f, cb*f
					}
				}
			}
			o := out.pix[4*(y*w+x):]
			if !spec {
				f := kd * (Nx*Lx + Ny*Ly + Nz*Lz)
				if f < 0 {
					f = 0
				}
				o[0], o[1], o[2], o[3] = float32(clamp01(f*cr)), float32(clamp01(f*cg)), float32(clamp01(f*cb)), 1
			} else {
				Hx, Hy, Hz := Lx, Ly, Lz+1
				hl := math.Sqrt(Hx*Hx + Hy*Hy + Hz*Hz)
				f := 0.0
				if hl > 0 {
					d := (Nx*Hx + Ny*Hy + Nz*Hz) / hl
					if d > 0 {
						f = ks * math.Pow(d, se)
					}
				}
				r, g, b := clamp01(f*cr), clamp01(f*cg), clamp01(f*cb)
				a := math.Max(r, math.Max(g, b))
				o[0], o[1], o[2], o[3] = float32(r), float32(g), float32(b), float32(a)
			}
		}
	}
	return out
}

var _ = geom.Matrix{}
var _ = raster.NonZero
