package svg

import (
	"math"
	"strconv"
	"strings"
)

// mat is an affine matrix [a b c d e f] in SVG's order: x' = a*x + c*y + e,
// y' = b*x + d*y + f.
type mat [6]float64

var ident = mat{1, 0, 0, 1, 0, 0}

func (m mat) mul(n mat) mat { // m applied after n: result = m * n
	return mat{
		m[0]*n[0] + m[2]*n[1], m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3], m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4], m[1]*n[4] + m[3]*n[5] + m[5],
	}
}
func (m mat) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}
func (m mat) det() float64 { return m[0]*m[3] - m[1]*m[2] }
func (m mat) finite() bool {
	for _, v := range m {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}
func (m mat) invert() (mat, bool) {
	d := m.det()
	if d == 0 || math.IsNaN(d) || math.IsInf(d, 0) {
		return ident, false
	}
	id := 1 / d
	r := mat{m[3] * id, -m[1] * id, -m[2] * id, m[0] * id, 0, 0}
	r[4] = -(r[0]*m[4] + r[2]*m[5])
	r[5] = -(r[1]*m[4] + r[3]*m[5])
	return r, true
}
func translate(x, y float64) mat { return mat{1, 0, 0, 1, x, y} }
func scaleM(x, y float64) mat    { return mat{x, 0, 0, y, 0, 0} }

// meanScale is the geometric mean of the matrix's axis scales.
func (m mat) meanScale() float64 { return math.Sqrt(math.Abs(m.det())) }

// scanner is a cursor over an attribute value.
type scanner struct {
	s string
	i int
}

func (c *scanner) eof() bool { return c.i >= len(c.s) }
func (c *scanner) skipWS() {
	for c.i < len(c.s) && (isXMLSpace(c.s[c.i]) || c.s[c.i] == '\f') {
		c.i++
	}
}
func (c *scanner) skipWSComma() {
	c.skipWS()
	if c.i < len(c.s) && c.s[c.i] == ',' {
		c.i++
		c.skipWS()
	}
}

// number reads a number at the cursor (SVG 1.1 section 4.2 grammar). An 'e'
// followed by a letter is a unit (em, ex), not an exponent.
func (c *scanner) number() (float64, bool) {
	s := c.s
	st := c.i
	i := st
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	v, err := strconv.ParseFloat(s[st:i], 64)
	if err != nil && !math.IsInf(v, 0) {
		return 0, false
	}
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, false
	}
	c.i = i
	return v, true
}

// parseNumber parses a whole attribute as one number.
func parseNumber(s string) (float64, bool) {
	c := scanner{s: strings.TrimSpace(s)}
	v, ok := c.number()
	if !ok || !c.eof() {
		return 0, false
	}
	return v, true
}

// parseNumberList reads whitespace- and comma-separated numbers; ok is false
// when anything else is in the value.
func parseNumberList(s string) ([]float64, bool) {
	c := scanner{s: s}
	var out []float64
	c.skipWS()
	for !c.eof() {
		v, ok := c.number()
		if !ok {
			return out, false
		}
		out = append(out, v)
		c.skipWSComma()
	}
	return out, true
}

// Length units.
const (
	unitNone byte = iota // user units / px
	unitPct
	unitEm
	unitEx
)

type length struct {
	v    float64
	unit byte
}

// parseLengthAt reads a length at the cursor. Absolute units become pixels
// at 96 per inch (CSS Values 3 section 5.2).
func (c *scanner) length() (length, bool) {
	v, ok := c.number()
	if !ok {
		return length{}, false
	}
	rest := c.s[c.i:]
	u := unitNone
	n := 0
	switch {
	case strings.HasPrefix(rest, "%"):
		u, n = unitPct, 1
	case len(rest) >= 2:
		switch asciiLower(rest[:2]) {
		case "px":
			n = 2
		case "pt":
			v, n = v*96/72, 2
		case "pc":
			v, n = v*16, 2
		case "mm":
			v, n = v*96/25.4, 2
		case "cm":
			v, n = v*96/2.54, 2
		case "in":
			v, n = v*96, 2
		case "em":
			u, n = unitEm, 2
		case "ex":
			u, n = unitEx, 2
		}
	}
	c.i += n
	return length{v, u}, true
}

func parseLength(s string) (length, bool) {
	c := scanner{s: strings.TrimSpace(s)}
	l, ok := c.length()
	if !ok || !c.eof() {
		return length{}, false
	}
	return l, true
}

func parseLengthList(s string) ([]length, bool) {
	c := scanner{s: s}
	var out []length
	c.skipWS()
	for !c.eof() {
		l, ok := c.length()
		if !ok {
			return out, false
		}
		out = append(out, l)
		c.skipWSComma()
	}
	return out, true
}

// color is a straight (non-premultiplied) colour with components in 0..1.
type color struct{ r, g, b, a float64 }

func rgb24(v uint32) color {
	return color{float64(v>>16&255) / 255, float64(v>>8&255) / 255, float64(v&255) / 255, 1}
}

func clamp01(v float64) float64 {
	if v < 0 || math.IsNaN(v) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// parseColorPrefix reads a colour (no currentColor) at the start of s and
// returns it with the bytes consumed.
func parseColorPrefix(s string) (color, int, bool) {
	if s == "" {
		return color{}, 0, false
	}
	if s[0] == '#' {
		n := 1
		for n < len(s) && hexVal(s[n]) >= 0 {
			n++
		}
		h := s[1:n]
		var d [8]int
		for i := 0; i < len(h) && i < 8; i++ {
			d[i] = hexVal(h[i])
		}
		switch len(h) {
		case 3, 4:
			c := color{float64(d[0]*17) / 255, float64(d[1]*17) / 255, float64(d[2]*17) / 255, 1}
			if len(h) == 4 {
				c.a = float64(d[3]*17) / 255
			}
			return c, n, true
		case 6, 8:
			c := color{float64(d[0]*16+d[1]) / 255, float64(d[2]*16+d[3]) / 255, float64(d[4]*16+d[5]) / 255, 1}
			if len(h) == 8 {
				c.a = float64(d[6]*16+d[7]) / 255
			}
			return c, n, true
		}
		return color{}, 0, false
	}
	n := 0
	for n < len(s) && (s[n] >= 'a' && s[n] <= 'z' || s[n] >= 'A' && s[n] <= 'Z') {
		n++
	}
	if n == 0 {
		return color{}, 0, false
	}
	name := asciiLower(s[:n])
	if n < len(s) && s[n] == '(' {
		e := strings.IndexByte(s[n:], ')')
		if e < 0 {
			return color{}, 0, false
		}
		args := s[n+1 : n+e]
		total := n + e + 1
		switch name {
		case "rgb", "rgba":
			v, a, ok := colorArgs(args, 255)
			if !ok {
				return color{}, 0, false
			}
			return color{clamp01(v[0]), clamp01(v[1]), clamp01(v[2]), a}, total, true
		case "hsl", "hsla":
			v, a, ok := hslArgs(args)
			if !ok {
				return color{}, 0, false
			}
			r, g, b := hslToRGB(v[0], v[1], v[2])
			return color{r, g, b, a}, total, true
		}
		return color{}, 0, false
	}
	if name == "transparent" {
		return color{}, n, true
	}
	if v, ok := namedColors[name]; ok {
		return rgb24(v), n, true
	}
	return color{}, 0, false
}

// splitColorArgs splits "a, b, c / d" or "a b c / d" into value strings.
func splitColorArgs(args string) []string {
	args = strings.ReplaceAll(args, "/", " , ")
	args = strings.ReplaceAll(args, ",", " , ")
	var out []string
	for _, f := range strings.Fields(args) {
		if f != "," {
			out = append(out, f)
		}
	}
	return out
}

func parsePctOrNum(s string, scale float64) (float64, bool) {
	if strings.HasSuffix(s, "%") {
		v, ok := parseNumber(s[:len(s)-1])
		return v / 100, ok
	}
	v, ok := parseNumber(s)
	return v / scale, ok
}

func colorArgs(args string, scale float64) ([3]float64, float64, bool) {
	f := splitColorArgs(args)
	var out [3]float64
	if len(f) != 3 && len(f) != 4 {
		return out, 1, false
	}
	pct := strings.HasSuffix(f[0], "%")
	for i := 0; i < 3; i++ {
		if strings.HasSuffix(f[i], "%") != pct {
			return out, 1, false // numbers and percentages do not mix
		}
		v, ok := parsePctOrNum(f[i], scale)
		if !ok {
			return out, 1, false
		}
		out[i] = v
	}
	a := 1.0
	if len(f) == 4 {
		v, ok := parsePctOrNum(f[3], 1)
		if !ok {
			return out, 1, false
		}
		a = clamp01(v)
	}
	return out, a, true
}

func hslArgs(args string) ([3]float64, float64, bool) {
	f := splitColorArgs(args)
	var out [3]float64
	if len(f) != 3 && len(f) != 4 {
		return out, 1, false
	}
	h := f[0]
	h = strings.TrimSuffix(asciiLower(h), "deg")
	hv, ok := parseNumber(h)
	if !ok {
		return out, 1, false
	}
	out[0] = hv
	for i := 1; i < 3; i++ {
		v, ok := parsePctOrNum(f[i], 100)
		if !ok {
			return out, 1, false
		}
		out[i] = clamp01(v)
	}
	a := 1.0
	if len(f) == 4 {
		v, ok := parsePctOrNum(f[3], 1)
		if !ok {
			return out, 1, false
		}
		a = clamp01(v)
	}
	return out, a, true
}

func hslToRGB(h, s, l float64) (r, g, b float64) {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	h /= 360
	var t2 float64
	if l <= 0.5 {
		t2 = l * (s + 1)
	} else {
		t2 = l + s - l*s
	}
	t1 := l*2 - t2
	hue := func(h float64) float64 {
		if h < 0 {
			h++
		}
		if h > 1 {
			h--
		}
		switch {
		case h*6 < 1:
			return t1 + (t2-t1)*h*6
		case h*2 < 1:
			return t2
		case h*3 < 2:
			return t1 + (t2-t1)*(2.0/3-h)*6
		}
		return t1
	}
	return hue(h + 1.0/3), hue(h), hue(h - 1.0/3)
}

// paintKind says what a fill or stroke value means.
type paintKind uint8

const (
	paintNone paintKind = iota
	paintColor
	paintCurrent
	paintURL
	paintContextFill
	paintContextStroke
)

type paint struct {
	kind     paintKind
	c        color
	url      string // element id for paintURL
	fallback *paint // after a url: none, a colour or currentColor
	hasFB    bool
}

// parsePaint reads a <paint> value; ok is false when it is invalid, in which
// case the property keeps its inherited or initial value.
func parsePaint(s string) (paint, bool) {
	s = strings.TrimSpace(s)
	l := asciiLower(s)
	switch l {
	case "none":
		return paint{kind: paintNone}, true
	case "currentcolor":
		return paint{kind: paintCurrent}, true
	case "context-fill":
		return paint{kind: paintContextFill}, true
	case "context-stroke":
		return paint{kind: paintContextStroke}, true
	}
	if strings.HasPrefix(l, "url(") {
		id, n, ok := parseURLRef(s)
		if !ok {
			return paint{}, false
		}
		p := paint{kind: paintURL, url: id}
		rest := strings.TrimSpace(s[n:])
		if rest != "" {
			fb, ok := parsePaint(rest)
			if !ok || fb.kind == paintURL {
				return paint{}, false
			}
			p.fallback, p.hasFB = &fb, true
		}
		return p, true
	}
	c, n, ok := parseColorPrefix(s)
	if !ok {
		return paint{}, false
	}
	if rest := strings.TrimSpace(s[n:]); rest != "" {
		return paint{}, false
	}
	return paint{kind: paintColor, c: c}, true
}

// parseURLRef reads url(#id) (quotes allowed) at the start of s. An external
// reference gives an empty id: it is dangling, as the document cannot be
// opened. It returns the bytes consumed.
func parseURLRef(s string) (id string, n int, ok bool) {
	if len(s) < 4 || asciiLower(s[:4]) != "url(" {
		return "", 0, false
	}
	e := strings.IndexByte(s, ')')
	if e < 0 {
		return "", 0, false
	}
	inner := strings.TrimSpace(s[4:e])
	if len(inner) >= 2 && (inner[0] == '"' || inner[0] == '\'') && inner[len(inner)-1] == inner[0] {
		inner = strings.TrimSpace(inner[1 : len(inner)-1])
	}
	if strings.HasPrefix(inner, "#") {
		return inner[1:], e + 1, true
	}
	return "", e + 1, true
}

// parseTransform reads a transform list. ok is false on a syntax error, in
// which case the attribute is ignored (SVG 1.1 section 7.15.3).
func parseTransform(s string) (mat, bool) {
	m := ident
	c := scanner{s: s}
	c.skipWS()
	for !c.eof() {
		st := c.i
		for c.i < len(s) && (s[c.i] >= 'a' && s[c.i] <= 'z' || s[c.i] >= 'A' && s[c.i] <= 'Z') {
			c.i++
		}
		name := s[st:c.i]
		c.skipWS()
		if c.i >= len(s) || s[c.i] != '(' {
			return ident, false
		}
		c.i++
		var a []float64
		c.skipWS()
		for c.i < len(s) && s[c.i] != ')' {
			v, ok := c.number()
			if !ok {
				return ident, false
			}
			a = append(a, v)
			c.skipWSComma()
		}
		if c.i >= len(s) {
			return ident, false
		}
		c.i++
		var t mat
		switch name {
		case "matrix":
			if len(a) != 6 {
				return ident, false
			}
			t = mat{a[0], a[1], a[2], a[3], a[4], a[5]}
		case "translate":
			switch len(a) {
			case 1:
				t = translate(a[0], 0)
			case 2:
				t = translate(a[0], a[1])
			default:
				return ident, false
			}
		case "scale":
			switch len(a) {
			case 1:
				t = scaleM(a[0], a[0])
			case 2:
				t = scaleM(a[0], a[1])
			default:
				return ident, false
			}
		case "rotate":
			if len(a) != 1 && len(a) != 3 {
				return ident, false
			}
			r := a[0] * math.Pi / 180
			sn, cs := math.Sincos(r)
			t = mat{cs, sn, -sn, cs, 0, 0}
			if len(a) == 3 {
				t = translate(a[1], a[2]).mul(t).mul(translate(-a[1], -a[2]))
			}
		case "skewX":
			if len(a) != 1 {
				return ident, false
			}
			t = mat{1, 0, math.Tan(a[0] * math.Pi / 180), 1, 0, 0}
		case "skewY":
			if len(a) != 1 {
				return ident, false
			}
			t = mat{1, math.Tan(a[0] * math.Pi / 180), 0, 1, 0, 0}
		default:
			return ident, false
		}
		m = m.mul(t)
		c.skipWSComma()
	}
	if !m.finite() {
		return ident, false
	}
	return m, true
}

// viewBox is x, y, w, h.
type viewBox struct{ x, y, w, h float64 }

func parseViewBox(s string) (viewBox, bool) {
	v, ok := parseNumberList(s)
	if !ok || len(v) != 4 || v[2] <= 0 || v[3] <= 0 {
		return viewBox{}, false
	}
	return viewBox{v[0], v[1], v[2], v[3]}, true
}

// aspect is a preserveAspectRatio value.
type aspect struct {
	none  bool
	ax    float64 // 0, .5, 1 alignment
	ay    float64
	slice bool
}

var defaultAspect = aspect{ax: 0.5, ay: 0.5}

func parseAspect(s string) aspect {
	f := strings.Fields(s)
	if len(f) > 0 && f[0] == "defer" {
		f = f[1:]
	}
	if len(f) == 0 || len(f) > 2 {
		return defaultAspect
	}
	a := aspect{}
	switch f[0] {
	case "none":
		a.none = true
	case "xMinYMin":
	case "xMidYMin":
		a.ax = .5
	case "xMaxYMin":
		a.ax = 1
	case "xMinYMid":
		a.ay = .5
	case "xMidYMid":
		a.ax, a.ay = .5, .5
	case "xMaxYMid":
		a.ax, a.ay = 1, .5
	case "xMinYMax":
		a.ay = 1
	case "xMidYMax":
		a.ax, a.ay = .5, 1
	case "xMaxYMax":
		a.ax, a.ay = 1, 1
	default:
		return defaultAspect
	}
	if len(f) == 2 {
		switch f[1] {
		case "slice":
			a.slice = true
		case "meet":
		default:
			return defaultAspect
		}
	}
	return a
}

// viewBoxTransform maps vb into the viewport (0,0,w,h) (SVG 1.1 section 7.8).
func viewBoxTransform(vb viewBox, a aspect, w, h float64) mat {
	sx, sy := w/vb.w, h/vb.h
	if a.none {
		return mat{sx, 0, 0, sy, -vb.x * sx, -vb.y * sy}
	}
	s := math.Min(sx, sy)
	if a.slice {
		s = math.Max(sx, sy)
	}
	tx := (w - vb.w*s) * a.ax
	ty := (h - vb.h*s) * a.ay
	return mat{s, 0, 0, s, tx - vb.x*s, ty - vb.y*s}
}
