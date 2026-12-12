package svg

import (
	"image"
	"math"
	"strings"

	"recursiveai.org/go/oneimage/internal/blend"
)

// primitive evaluates one filter primitive. It returns nil when the
// primitive is invalid, which makes the whole filter output transparent.
func (fc *fctx) primitive(k *node) (*fimg, error) {
	linear := fc.pst.linearFilters
	inName, _ := k.get("in")
	getIn := func(name string) *fimg { return fc.input(name).toSpace(linear) }
	var out *fimg
	var err error
	switch k.name {
	case "feFlood":
		out = fc.flood(linear)
	case "feOffset":
		out = fc.offset(getIn(inName))
	case "feGaussianBlur":
		out = fc.blur(getIn(inName))
	case "feBlend":
		in2, _ := k.get("in2")
		out = fc.blendPrim(getIn(inName), getIn(in2))
	case "feComposite":
		in2, _ := k.get("in2")
		out = fc.composite(getIn(inName), getIn(in2))
	case "feMerge":
		out = newFimg(fc.reg, linear)
		for _, mn := range k.kids {
			if mn.isText() || mn.name != "feMergeNode" {
				continue
			}
			nm, _ := mn.get("in")
			src := getIn(nm)
			overInto(out, src)
		}
	case "feColorMatrix":
		out = fc.colorMatrix(getIn(inName))
	case "feComponentTransfer":
		out = fc.componentTransfer(getIn(inName))
	case "feMorphology":
		out = fc.morphology(getIn(inName))
	case "feTile":
		out = fc.tile(getIn(inName), inName)
	case "feDisplacementMap":
		in2, _ := k.get("in2")
		if m := fc.input(in2); m.tainted {
			// A tainted displacement map could reveal its pixels through
			// the displacement, so the primitive passes its input through
			// (Filter Effects 1 section 15.2).
			out = getIn(inName).clone()
		} else {
			out = fc.displacement(getIn(inName), getIn(in2))
		}
	case "feConvolveMatrix":
		out = fc.convolve(getIn(inName))
	case "feTurbulence":
		out = fc.turbulence(linear)
	case "feImage":
		out, err = fc.feImage()
	case "feDropShadow":
		out = fc.dropShadow(getIn(inName), linear)
	case "feDiffuseLighting", "feSpecularLighting":
		out = fc.lighting(getIn(inName), linear)
	default:
		return nil, nil
	}
	if err != nil || out == nil {
		return nil, err
	}
	out.linear = linear
	if k.name == "feImage" {
		out.linear = false
	}
	out.tainted = fc.taints(k, inName)
	sub := fc.subregion(k, fc.defaultSub(k))
	out.crop(sub)
	out.sub = sub
	if k.name == "feOffset" {
		// A shifted result still tiles by the cell of the result it moved.
		if in := fc.input(inName); !in.cell.Empty() {
			out.cell = in.cell
		} else if !in.sub.Empty() {
			out.cell = in.sub
		}
	}
	return out, nil
}

// taints reports whether the result of primitive k is tainted: an feFlood
// whose colour is currentcolor, or any primitive with a tainted input
// (Filter Effects 1 section 15.1).
func (fc *fctx) taints(k *node, inName string) bool {
	switch k.name {
	case "feFlood":
		v, ok := inheritedAttr(k, "flood-color")
		return ok && keyword(v) == "currentcolor"
	case "feTurbulence", "feImage":
		return false
	case "feMerge":
		for _, mn := range k.kids {
			if mn.isText() || mn.name != "feMergeNode" {
				continue
			}
			nm, _ := mn.get("in")
			if fc.input(nm).tainted {
				return true
			}
		}
		return false
	case "feBlend", "feComposite", "feDisplacementMap":
		in2, _ := k.get("in2")
		if fc.input(in2).tainted {
			return true
		}
	}
	return fc.input(inName).tainted
}

// overInto composites src over dst (same rectangle).
func overInto(dst, src *fimg) {
	for i := 0; i < len(dst.pix); i += 4 {
		k := 1 - src.pix[i+3]
		dst.pix[i] = src.pix[i] + dst.pix[i]*k
		dst.pix[i+1] = src.pix[i+1] + dst.pix[i+1]*k
		dst.pix[i+2] = src.pix[i+2] + dst.pix[i+2]*k
		dst.pix[i+3] = src.pix[i+3] + dst.pix[i+3]*k
	}
}

func (fc *fctx) floodColor(n *node, linear bool) (color, bool) {
	col := color{0, 0, 0, 1}
	if v, ok := inheritedAttr(n, "flood-color"); ok {
		if keyword(v) == "currentcolor" {
			col = fc.pst.color
		} else if c, k, ok := parseColorPrefix(strings.TrimSpace(v)); ok && k == len(strings.TrimSpace(v)) {
			col = c
		}
	}
	if v, ok := inheritedAttr(n, "flood-opacity"); ok {
		if f, ok := parseOpacity(v); ok {
			col.a *= f
		}
	}
	if linear {
		col.r = float64(srgbToLinearF(float32(col.r)))
		col.g = float64(srgbToLinearF(float32(col.g)))
		col.b = float64(srgbToLinearF(float32(col.b)))
	}
	return col, true
}

func (fc *fctx) flood(linear bool) *fimg {
	col, _ := fc.floodColor(fc.prim, linear)
	out := newFimg(fc.reg, linear)
	p := premulColor(col, 1)
	for i := 0; i < len(out.pix); i += 4 {
		copy(out.pix[i:i+4], p[:])
	}
	return out
}

func (fc *fctx) offset(in *fimg) *fimg {
	dx, dy := fc.scale2(fc.num("dx", 0), fc.num("dy", 0))
	return shiftImg(in, int(dx), int(dy))
}

func shiftImg(in *fimg, dx, dy int) *fimg {
	out := newFimg(in.r, in.linear)
	w, h := in.r.Dx(), in.r.Dy()
	for y := 0; y < h; y++ {
		sy := y - dy
		if sy < 0 || sy >= h {
			continue
		}
		for x := 0; x < w; x++ {
			sx := x - dx
			if sx < 0 || sx >= w {
				continue
			}
			copy(out.pix[4*(y*w+x):4*(y*w+x)+4], in.pix[4*(sy*w+sx):4*(sy*w+sx)+4])
		}
	}
	return out
}

func (fc *fctx) stdDev() (float64, float64, bool) {
	l, ok := fc.numbers("stdDeviation")
	if !ok && len(l) == 0 {
		if _, has := fc.prim.get("stdDeviation"); has {
			return 0, 0, false
		}
		return 0, 0, true
	}
	switch len(l) {
	case 1:
		l = append(l, l[0])
	case 2:
	default:
		return 0, 0, false
	}
	if l[0] < 0 || l[1] < 0 {
		return 0, 0, false
	}
	x, y := fc.scale2(l[0], l[1])
	return x, y, true
}

func (fc *fctx) blur(in *fimg) *fimg {
	sx, sy, ok := fc.stdDev()
	if !ok || (sx == 0 && sy == 0) {
		return in.clone() // an unusable or zero deviation passes the input through
	}
	return blurImg(in, sx, sy, fc.r.exactBlurTo())
}

// blurImg blurs with deviations sx, sy in device pixels.
func blurImg(in *fimg, sx, sy, exactTo float64) *fimg {
	out := in.clone()
	w, h := in.r.Dx(), in.r.Dy()
	// Past a few image widths the blur only dims the picture; the clamp keeps
	// the window arithmetic small for hostile deviations.
	sx, sy = math.Min(sx, 16*float64(w)+16), math.Min(sy, 16*float64(h)+16)
	buf := make([]float32, 4*max(w, h))
	// Horizontal pass over every row, then vertical over every column.
	for y := 0; y < h && sx > 0; y++ {
		row := out.pix[4*y*w : 4*(y+1)*w]
		blur1D(row, w, 4, sx, exactTo)
	}
	for x := 0; x < w && sy > 0; x++ {
		for y := 0; y < h; y++ {
			copy(buf[4*y:4*y+4], out.pix[4*(y*w+x):4*(y*w+x)+4])
		}
		blur1D(buf[:4*h], h, 4, sy, exactTo)
		for y := 0; y < h; y++ {
			copy(out.pix[4*(y*w+x):4*(y*w+x)+4], buf[4*y:4*y+4])
		}
	}
	return out
}

// blur1D blurs one line of n pixels (4 floats each) in place. A Gaussian is
// applied exactly up to a deviation of exactTo device pixels; beyond that
// three box blurs stand in for it, as Filter Effects 1 section 13.1
// (feGaussianBlur) allows.
func blur1D(line []float32, n, ch int, sigma, exactTo float64) {
	if sigma <= exactTo {
		rad := int(math.Ceil(sigma * 3))
		ker := make([]float64, 2*rad+1)
		var sum float64
		for i := -rad; i <= rad; i++ {
			v := math.Exp(-float64(i*i) / (2 * sigma * sigma))
			ker[i+rad] = v
			sum += v
		}
		for i := range ker {
			ker[i] /= sum
		}
		src := make([]float32, len(line))
		copy(src, line)
		for i := 0; i < n; i++ {
			var a0, a1, a2, a3 float64
			for k := -rad; k <= rad; k++ {
				j := i + k
				if j < 0 || j >= n {
					continue
				}
				kv := ker[k+rad]
				a0 += float64(kv * float64(src[4*j]))
				a1 += float64(kv * float64(src[4*j+1]))
				a2 += float64(kv * float64(src[4*j+2]))
				a3 += float64(kv * float64(src[4*j+3]))
			}
			line[4*i], line[4*i+1], line[4*i+2], line[4*i+3] = float32(a0), float32(a1), float32(a2), float32(a3)
		}
		return
	}
	d := int(math.Floor(sigma*3*math.Sqrt(2*math.Pi)/4 + 0.5))
	if d < 1 {
		return
	}
	src := make([]float32, len(line))
	if d%2 == 1 {
		for p := 0; p < 3; p++ {
			copy(src, line)
			boxPass(src, line, n, d, d/2)
		}
	} else {
		copy(src, line)
		boxPass(src, line, n, d, d/2) // left-shifted
		copy(src, line)
		boxPass(src, line, n, d, d/2-1) // right-shifted
		copy(src, line)
		boxPass(src, line, n, d+1, d/2)
	}
}

// boxPass averages d pixels with the window starting `left` before each
// pixel; outside the line is transparent.
func boxPass(src, dst []float32, n, d, left int) {
	var a0, a1, a2, a3 float64
	inv := 1 / float64(d)
	// window for pixel i: [i-left, i-left+d)
	for j := max(-left, 0); j < min(-left+d, n); j++ {
		a0 += float64(src[4*j])
		a1 += float64(src[4*j+1])
		a2 += float64(src[4*j+2])
		a3 += float64(src[4*j+3])
	}
	for i := 0; i < n; i++ {
		dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = float32(a0*inv), float32(a1*inv), float32(a2*inv), float32(a3*inv)
		out := i - left
		in := i - left + d
		if out >= 0 && out < n {
			a0 -= float64(src[4*out])
			a1 -= float64(src[4*out+1])
			a2 -= float64(src[4*out+2])
			a3 -= float64(src[4*out+3])
		}
		if in >= 0 && in < n {
			a0 += float64(src[4*in])
			a1 += float64(src[4*in+1])
			a2 += float64(src[4*in+2])
			a3 += float64(src[4*in+3])
		}
	}
}

func (fc *fctx) blendPrim(a, b *fimg) *fimg {
	mode := blend.ModeNormal
	if v, ok := fc.prim.get("mode"); ok {
		if m, ok := blendModes[keyword(v)]; ok {
			mode = m
		}
	}
	out := b.clone()
	if mode == blend.ModeNormal {
		overInto(out, a)
		return out
	}
	blend.Row(out.pix, a.pix, mode, blend.CompSrcOver, 1)
	return out
}

func (fc *fctx) composite(a, b *fimg) *fimg {
	op := "over"
	if v, ok := fc.prim.get("operator"); ok {
		op = keyword(v)
	}
	out := newFimg(a.r, a.linear)
	k1, k2, k3, k4 := fc.num("k1", 0), fc.num("k2", 0), fc.num("k3", 0), fc.num("k4", 0)
	for i := 0; i < len(out.pix); i += 4 {
		aa, ba := a.pix[i+3], b.pix[i+3]
		for c := 0; c < 4; c++ {
			s, d := a.pix[i+c], b.pix[i+c]
			var v float32
			switch op {
			case "in":
				v = s * ba
			case "out":
				v = s * (1 - ba)
			case "atop":
				v = s*ba + d*(1-aa)
			case "xor":
				v = s*(1-ba) + d*(1-aa)
			case "lighter":
				v = min(1, s+d) // Compositing 1 plus-lighter
			case "arithmetic":
				v = float32(k1*float64(s)*float64(d) + k2*float64(s) + k3*float64(d) + k4)
				if v < 0 {
					v = 0
				}
				if v > 1 {
					v = 1
				}
			default:
				v = s + d*(1-aa)
			}
			out.pix[i+c] = v
		}
		if op == "arithmetic" {
			al := out.pix[i+3]
			for c := 0; c < 3; c++ {
				if out.pix[i+c] > al {
					out.pix[i+c] = al
				}
			}
		}
	}
	return out
}

func (fc *fctx) colorMatrix(in *fimg) *fimg {
	typ := "matrix"
	if v, ok := fc.prim.get("type"); ok {
		typ = keyword(v)
		switch typ {
		case "matrix", "saturate", "huerotate", "luminancetoalpha":
		default:
			typ = "matrix" // an unknown type falls back to the default
		}
	}
	var m [20]float64
	m = [20]float64{1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 1, 0}
	vals, _ := fc.numbers("values")
	_, hasVals := fc.prim.get("values")
	switch typ {
	case "matrix":
		if hasVals && len(vals) == 20 {
			copy(m[:], vals)
		}
	case "saturate":
		s := 1.0
		if hasVals && len(vals) == 1 {
			s = math.Min(1, math.Max(0, vals[0])) // larger values are undefined: treated as 1
		}
		m = saturateMatrix(s)
	case "huerotate":
		a := 0.0
		if hasVals && len(vals) == 1 {
			a = vals[0]
		}
		m = hueMatrix(a)
	case "luminancetoalpha":
		m = [20]float64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0.2125, 0.7154, 0.0721, 0, 0}
	}
	return applyColorMatrix(in, &m)
}

func saturateMatrix(s float64) [20]float64 {
	return [20]float64{
		0.213 + 0.787*s, 0.715 - 0.715*s, 0.072 - 0.072*s, 0, 0,
		0.213 - 0.213*s, 0.715 + 0.285*s, 0.072 - 0.072*s, 0, 0,
		0.213 - 0.213*s, 0.715 - 0.715*s, 0.072 + 0.928*s, 0, 0,
		0, 0, 0, 1, 0}
}

func hueMatrix(deg float64) [20]float64 {
	s, c := math.Sincos(deg * math.Pi / 180)
	return [20]float64{
		0.213 + c*0.787 - s*0.213, 0.715 - c*0.715 - s*0.715, 0.072 - c*0.072 + s*0.928, 0, 0,
		0.213 - c*0.213 + s*0.143, 0.715 + c*0.285 + s*0.140, 0.072 - c*0.072 - s*0.283, 0, 0,
		0.213 - c*0.213 - s*0.787, 0.715 - c*0.715 + s*0.715, 0.072 + c*0.928 + s*0.072, 0, 0,
		0, 0, 0, 1, 0}
}

func applyColorMatrix(in *fimg, m *[20]float64) *fimg {
	out := newFimg(in.r, in.linear)
	for i := 0; i < len(in.pix); i += 4 {
		a := float64(in.pix[i+3])
		var r, g, b float64
		if a > 0 {
			r, g, b = float64(in.pix[i])/a, float64(in.pix[i+1])/a, float64(in.pix[i+2])/a
		}
		nr := clamp01(m[0]*r + m[1]*g + m[2]*b + m[3]*a + m[4])
		ng := clamp01(m[5]*r + m[6]*g + m[7]*b + m[8]*a + m[9])
		nb := clamp01(m[10]*r + m[11]*g + m[12]*b + m[13]*a + m[14])
		na := clamp01(m[15]*r + m[16]*g + m[17]*b + m[18]*a + m[19])
		out.pix[i], out.pix[i+1], out.pix[i+2], out.pix[i+3] = float32(nr*na), float32(ng*na), float32(nb*na), float32(na)
	}
	return out
}

type transferFn struct {
	typ                             string
	table                           []float64
	slope, intercept, amp, exp, off float64
}

func (t *transferFn) apply(c float64) float64 {
	switch t.typ {
	case "table":
		n := len(t.table) - 1
		if n < 0 {
			return c
		}
		if n == 0 {
			return t.table[0]
		}
		k := int(c * float64(n))
		if k >= n {
			k = n - 1
		}
		return t.table[k] + (c-float64(k)/float64(n))*float64(n)*(t.table[k+1]-t.table[k])
	case "discrete":
		n := len(t.table)
		if n == 0 {
			return c
		}
		k := int(c * float64(n))
		if k >= n {
			k = n - 1
		}
		return t.table[k]
	case "linear":
		return t.slope*c + t.intercept
	case "gamma":
		return t.amp*math.Pow(c, t.exp) + t.off
	}
	return c
}

func (fc *fctx) transferOf(name string) *transferFn {
	var fn *node
	for _, k := range fc.prim.kids {
		if !k.isText() && k.ns == nsSVG && k.name == name {
			fn = k
		}
	}
	if fn == nil {
		return nil
	}
	t := &transferFn{slope: 1, amp: 1, exp: 1}
	typ, _ := fn.get("type")
	t.typ = keyword(typ)
	num := func(a string, def float64) float64 {
		if v, ok := fn.get(a); ok {
			if f, ok := parseNumber(v); ok {
				return f
			}
		}
		return def
	}
	switch t.typ {
	case "table", "discrete":
		v, _ := fn.get("tableValues")
		var ok bool
		t.table, ok = parseNumberList(v)
		if !ok || len(t.table) == 0 {
			return nil
		}
	case "linear":
		t.slope, t.intercept = num("slope", 1), num("intercept", 0)
	case "gamma":
		t.amp, t.exp, t.off = num("amplitude", 1), num("exponent", 1), num("offset", 0)
	default:
		return nil
	}
	return t
}

func (fc *fctx) componentTransfer(in *fimg) *fimg {
	fns := [4]*transferFn{fc.transferOf("feFuncR"), fc.transferOf("feFuncG"), fc.transferOf("feFuncB"), fc.transferOf("feFuncA")}
	out := newFimg(in.r, in.linear)
	for i := 0; i < len(in.pix); i += 4 {
		a := float64(in.pix[i+3])
		var c [4]float64
		if a > 0 {
			c = [4]float64{float64(in.pix[i]) / a, float64(in.pix[i+1]) / a, float64(in.pix[i+2]) / a, a}
		} else {
			c[3] = 0
		}
		for k := 0; k < 4; k++ {
			if fns[k] != nil {
				c[k] = clamp01(fns[k].apply(c[k]))
			}
		}
		out.pix[i], out.pix[i+1], out.pix[i+2], out.pix[i+3] = float32(c[0]*c[3]), float32(c[1]*c[3]), float32(c[2]*c[3]), float32(c[3])
	}
	return out
}

func (fc *fctx) dropShadow(in *fimg, linear bool) *fimg {
	dx, dy := fc.scale2(fc.num("dx", 2), fc.num("dy", 2))
	sx, sy := 2.0, 2.0
	if l, ok := fc.numbers("stdDeviation"); ok && len(l) > 0 && len(l) <= 2 {
		sx = l[0]
		sy = l[0]
		if len(l) == 2 {
			sy = l[1]
		}
	}
	sx, sy = fc.scale2(math.Max(0, sx), math.Max(0, sy))
	col, _ := fc.floodColor(fc.prim, linear)
	sh := newFimg(in.r, linear)
	p := premulColor(col, 1)
	for i := 0; i < len(sh.pix); i += 4 {
		a := in.pix[i+3]
		sh.pix[i], sh.pix[i+1], sh.pix[i+2], sh.pix[i+3] = p[0]*a, p[1]*a, p[2]*a, p[3]*a
	}
	if sx > 0 || sy > 0 {
		sh = blurImg(sh, sx, sy, fc.r.exactBlurTo())
	}
	sh = shiftImg(sh, int(dx), int(dy))
	overInto(sh, in)
	return sh
}

// runFunction builds the equivalent primitive for a CSS filter function.
func (fc *fctx) runFunction(it *filterItem) (*fimg, error) {
	arg := strings.TrimSpace(it.args[0])
	num := func(def float64) float64 {
		if arg == "" {
			return def
		}
		if strings.HasSuffix(arg, "%") {
			if f, ok := parseNumber(arg[:len(arg)-1]); ok {
				return f / 100
			}
			return def
		}
		if f, ok := parseNumber(arg); ok {
			return f
		}
		return def
	}
	in := fc.source.toSpace(false)
	// CSS filter functions work in sRGB.
	var m [20]float64
	switch it.fn {
	case "blur":
		s := 0.0
		if l, ok := parseLength(arg); ok {
			s = l.v
		}
		return blurImg(in, s*fc.sx, s*fc.sy, fc.r.exactBlurTo()), nil
	case "drop-shadow":
		return fc.cssDropShadow(in, arg), nil
	case "brightness":
		v := num(1)
		return scaleRGB(in, v, 0), nil
	case "contrast":
		v := num(1)
		return scaleRGB(in, v, 0.5-0.5*v), nil
	case "grayscale":
		v := clamp01(num(1))
		m = [20]float64{
			0.2126 + 0.7874*(1-v), 0.7152 - 0.7152*(1-v), 0.0722 - 0.0722*(1-v), 0, 0,
			0.2126 - 0.2126*(1-v), 0.7152 + 0.2848*(1-v), 0.0722 - 0.0722*(1-v), 0, 0,
			0.2126 - 0.2126*(1-v), 0.7152 - 0.7152*(1-v), 0.0722 + 0.9278*(1-v), 0, 0,
			0, 0, 0, 1, 0}
	case "sepia":
		v := clamp01(num(1))
		m = [20]float64{
			0.393 + 0.607*(1-v), 0.769 - 0.769*(1-v), 0.189 - 0.189*(1-v), 0, 0,
			0.349 - 0.349*(1-v), 0.686 + 0.314*(1-v), 0.168 - 0.168*(1-v), 0, 0,
			0.272 - 0.272*(1-v), 0.534 - 0.534*(1-v), 0.131 + 0.869*(1-v), 0, 0,
			0, 0, 0, 1, 0}
	case "saturate":
		m = saturateMatrix(math.Max(0, num(1)))
	case "hue-rotate":
		a := 0.0
		if arg != "" {
			a, _ = parseAngle(arg)
		}
		m = hueMatrix(a)
	case "invert":
		v := clamp01(num(1))
		out := newFimg(in.r, false)
		for i := 0; i < len(in.pix); i += 4 {
			a := in.pix[i+3]
			if a <= 0 {
				continue
			}
			for c := 0; c < 3; c++ {
				u := float64(in.pix[i+c] / a)
				u = u*(1-v) + (1-u)*v
				out.pix[i+c] = float32(u) * a
			}
			out.pix[i+3] = a
		}
		return out, nil
	case "opacity":
		v := clamp01(num(1))
		out := newFimg(in.r, false)
		for i := range in.pix {
			out.pix[i] = in.pix[i] * float32(v)
		}
		return out, nil
	}
	return applyColorMatrix(in, &m), nil
}

func scaleRGB(in *fimg, slope, icpt float64) *fimg {
	out := newFimg(in.r, false)
	for i := 0; i < len(in.pix); i += 4 {
		a := in.pix[i+3]
		if a <= 0 {
			continue
		}
		for c := 0; c < 3; c++ {
			u := clamp01(float64(in.pix[i+c]/a)*slope + icpt)
			out.pix[i+c] = float32(u) * a
		}
		out.pix[i+3] = a
	}
	return out
}

// splitDropShadow reads drop-shadow(<color>? && <length>{2,3}): the colour may
// come first or last, lengths may be separated by spaces or commas.
func splitDropShadow(arg string) (lens []length, col color, hasCol bool, ok bool) {
	var tokens []string
	cur := ""
	depth := 0
	seenCol := false
	for _, ch := range arg {
		switch {
		case ch == '(':
			depth++
			cur += string(ch)
		case ch == ')':
			depth--
			cur += string(ch)
		case ch == ',' && depth == 0:
			return nil, color{}, false, false // commas are not allowed between the values
		case (ch == ' ' || ch == 9 || ch == 10 || ch == 13) && depth == 0:
			if cur != "" {
				tokens = append(tokens, cur)
				cur = ""
			}
		default:
			cur += string(ch)
		}
	}
	if cur != "" {
		tokens = append(tokens, cur)
	}
	for _, t := range tokens {
		if l, lok := parseLength(t); lok {
			if l.unit == unitPct {
				return nil, color{}, false, false
			}
			lens = append(lens, l)
		} else if asciiEqualFold(t, "currentcolor") && !seenCol {
			seenCol = true
		} else if c, n, cok := parseColorPrefix(t); cok && n == len(t) && !seenCol {
			col, hasCol, seenCol = c, true, true
		} else {
			return nil, color{}, false, false
		}
	}
	if len(lens) < 2 || len(lens) > 3 || len(lens) == 3 && lens[2].v < 0 {
		return nil, color{}, false, false
	}
	return lens, col, hasCol, true
}

func (fc *fctx) cssDropShadow(in *fimg, arg string) *fimg {
	lens, col, hasCol, ok := splitDropShadow(arg)
	if !ok {
		return in
	}
	if !hasCol {
		col = fc.c.st.color
	}
	fs := fc.c.st.fontSize
	px := func(l length) float64 {
		switch l.unit {
		case unitEm:
			return l.v * fs
		case unitEx:
			return l.v * fs / 2
		}
		return l.v
	}
	dx, dy := px(lens[0])*fc.sx, px(lens[1])*fc.sy
	blur := 0.0
	if len(lens) == 3 {
		blur = px(lens[2])
	}
	sh := newFimg(in.r, false)
	p := premulColor(col, 1)
	for i := 0; i < len(sh.pix); i += 4 {
		a := in.pix[i+3]
		sh.pix[i], sh.pix[i+1], sh.pix[i+2], sh.pix[i+3] = p[0]*a, p[1]*a, p[2]*a, p[3]*a
	}
	if blur > 0 {
		// The reference renderings take the blur value as a standard deviation.
		sh = blurImg(sh, blur*fc.sx, blur*fc.sy, fc.r.exactBlurTo())
	}
	sh = shiftImg(sh, int(dx), int(dy))
	overInto(sh, in)
	return sh
}

var _ = image.Rect
