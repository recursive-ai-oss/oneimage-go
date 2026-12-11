package svg

import (
	"math"
	"strings"
)

// CSS gradients (CSS Images 3 section 3) as mask layers: linear-gradient(),
// radial-gradient(), conic-gradient() and the repeating forms. A gradient has
// no intrinsic size, so it fills the tile it is given.

type cssGradient struct {
	kind      byte // 'l' linear, 'r' radial, 'c' conic
	repeating bool
	fs        float64

	// linear
	angle  float64 // radians clockwise from "up"
	corner string  // "top right" etc. for "to <corner>"; empty with an angle
	// radial
	circle   bool
	sizeKW   string // closest-side, farthest-side, closest-corner, farthest-corner
	radii    []string
	posX     string
	posY     string
	from     float64 // conic start angle
	stops    []gradStop
	tw, th   float64
	resolved bool
	// resolved geometry
	cx, cy, rx, ry float64
	dirX, dirY     float64
	length         float64
	pos            []float64
	col            [][4]float32
	hint           []float64 // per stop: hint position before it, NaN when none
}

type gradStop struct {
	c    [4]float32 // premultiplied
	pos  string     // "" when missing; a length, percentage or angle
	hint bool       // a transition hint rather than a colour stop
}

func (g *cssGradient) setTile(w, h float64) { g.tw, g.th, g.resolved = w, h, false }

// splitArgs splits the text between a function's parentheses at top-level commas.
func splitArgs(s string) ([]string, bool) {
	return splitTopLevel(s, func(c byte) bool { return c == ',' })
}

func (r *renderer) parseCSSGradient(s string, st *style) (*cssGradient, bool) {
	s = strings.TrimSpace(s)
	open := strings.IndexByte(s, '(')
	if open <= 0 || !strings.HasSuffix(s, ")") {
		return nil, false
	}
	name := asciiLower(s[:open])
	g := &cssGradient{fs: st.fontSize}
	switch name {
	case "linear-gradient", "repeating-linear-gradient":
		g.kind = 'l'
	case "radial-gradient", "repeating-radial-gradient":
		g.kind = 'r'
	case "conic-gradient", "repeating-conic-gradient":
		g.kind = 'c'
	default:
		return nil, false
	}
	g.repeating = strings.HasPrefix(name, "repeating-")
	args, ok := splitArgs(s[open+1 : len(s)-1])
	if !ok || len(args) < 2 {
		return nil, false
	}
	// A colour stop starts with a colour; anything else first is the geometry.
	if _, _, isColor := parseColorPrefix(strings.TrimSpace(args[0])); !isColor {
		first := keyword(args[0])
		if !g.parseGeometry(first) {
			return nil, false
		}
		args = args[1:]
	}
	if len(args) < 1 {
		return nil, false
	}
	for _, a := range args {
		a = strings.TrimSpace(a)
		if c, n, ok := parseColorPrefix(a); ok {
			if keyword(a[:n]) == "currentcolor" {
				c = st.color
			}
			stop := gradStop{c: premulColor(c, 1)}
			rest := strings.Fields(strings.TrimSpace(a[n:]))
			if len(rest) > 2 {
				return nil, false
			}
			if len(rest) == 0 {
				g.stops = append(g.stops, stop)
				continue
			}
			stop.pos = rest[0]
			g.stops = append(g.stops, stop)
			if len(rest) == 2 {
				stop.pos = rest[1]
				g.stops = append(g.stops, stop)
			}
			continue
		}
		// A lone position is a transition hint.
		if f := strings.Fields(a); len(f) == 1 && len(g.stops) > 0 && !g.stops[len(g.stops)-1].hint {
			g.stops = append(g.stops, gradStop{pos: f[0], hint: true})
			continue
		}
		return nil, false
	}
	// A hint needs a colour on both sides.
	if len(g.stops) < 2 || g.stops[len(g.stops)-1].hint {
		return nil, false
	}
	n := 0
	for _, st := range g.stops {
		if !st.hint {
			n++
		}
	}
	if n < 2 && !g.repeating || n < 1 {
		return nil, false
	}
	return g, true
}

func (g *cssGradient) parseGeometry(s string) bool {
	f := strings.Fields(strings.ReplaceAll(s, ",", " "))
	switch g.kind {
	case 'l':
		if len(f) == 0 {
			return false
		}
		if f[0] == "to" {
			if len(f) < 2 || len(f) > 3 {
				return false
			}
			side := strings.Join(f[1:], " ")
			switch side {
			case "top", "bottom", "left", "right":
				g.corner = side
			case "top left", "left top":
				g.corner = "top left"
			case "top right", "right top":
				g.corner = "top right"
			case "bottom left", "left bottom":
				g.corner = "bottom left"
			case "bottom right", "right bottom":
				g.corner = "bottom right"
			default:
				return false
			}
			return true
		}
		if len(f) != 1 {
			return false
		}
		a, ok := parseCSSAngle(f[0])
		g.angle = a
		return ok
	case 'r':
		g.sizeKW = "farthest-corner"
		i := 0
		sawShape, sawSize := false, false
		for ; i < len(f) && f[i] != "at"; i++ {
			switch f[i] {
			case "circle":
				g.circle, sawShape = true, true
			case "ellipse":
				sawShape = true
			case "closest-side", "farthest-side", "closest-corner", "farthest-corner":
				g.sizeKW, sawSize = f[i], true
			default:
				if _, ok := parseLength(f[i]); !ok {
					return false
				}
				g.radii = append(g.radii, f[i])
				sawSize = true
			}
		}
		_ = sawShape
		_ = sawSize
		if len(g.radii) > 2 || len(g.radii) == 2 && g.circle || len(g.radii) == 1 && !g.circle && false {
			return false
		}
		if len(g.radii) == 1 && !g.circle {
			// A single length with no shape is a circle.
			g.circle = true
		}
		g.posX, g.posY = "center", "center"
		if i < len(f) {
			return g.parsePos(f[i+1:])
		}
		return true
	case 'c':
		i := 0
		if len(f) >= 2 && f[0] == "from" {
			a, ok := parseCSSAngle(f[1])
			if !ok {
				return false
			}
			g.from = a
			i = 2
		}
		g.posX, g.posY = "center", "center"
		if i < len(f) {
			if f[i] != "at" {
				return false
			}
			return g.parsePos(f[i+1:])
		}
		return true
	}
	return false
}

func (g *cssGradient) parsePos(f []string) bool {
	switch len(f) {
	case 1:
		switch f[0] {
		case "top", "bottom":
			g.posX, g.posY = "center", f[0]
		default:
			g.posX, g.posY = f[0], "center"
		}
	case 2:
		a, b := f[0], f[1]
		if a == "top" || a == "bottom" || b == "left" || b == "right" {
			a, b = b, a
		}
		g.posX, g.posY = a, b
	default:
		return false
	}
	return true
}

// resolve fixes the gradient's geometry and stop positions for a tile of
// g.tw by g.th.
func (g *cssGradient) resolve() {
	g.resolved = true
	w, h := g.tw, g.th
	axis := func(t string, size float64, lo, hi string) float64 {
		switch t {
		case lo:
			return 0
		case hi:
			return size
		case "center":
			return size / 2
		}
		l, ok := parseLength(t)
		if !ok {
			return size / 2
		}
		switch l.unit {
		case unitPct:
			return size * l.v / 100
		case unitEm:
			return l.v * g.fs
		case unitEx:
			return l.v * g.fs / 2
		}
		return l.v
	}
	var span float64 // what 100% of a stop position is
	switch g.kind {
	case 'l':
		dx, dy := 0.0, 0.0
		switch g.corner {
		case "":
			dx, dy = math.Sin(g.angle), -math.Cos(g.angle)
		case "top":
			dx, dy = 0, -1
		case "bottom":
			dx, dy = 0, 1
		case "left":
			dx, dy = -1, 0
		case "right":
			dx, dy = 1, 0
		default:
			// The 50% line passes through the two corners that are not the target.
			nx, ny := h, w
			if g.corner == "top right" || g.corner == "top left" {
				ny = -w
			}
			if g.corner == "top left" || g.corner == "bottom left" {
				nx = -h
			}
			l := math.Hypot(nx, ny)
			if l > 0 {
				dx, dy = nx/l, ny/l
			}
		}
		g.dirX, g.dirY = dx, dy
		g.length = math.Abs(w*dx) + math.Abs(h*dy)
		g.cx, g.cy = w/2, h/2
		span = g.length
	case 'r':
		g.cx, g.cy = axis(g.posX, w, "left", "right"), axis(g.posY, h, "top", "bottom")
		g.radialSize(w, h)
		span = g.rx
	case 'c':
		g.cx, g.cy = axis(g.posX, w, "left", "right"), axis(g.posY, h, "top", "bottom")
		span = 1 // turns
	}
	g.resolveStops(span)
}

func (g *cssGradient) radialSize(w, h float64) {
	dl, dr, dt, db := g.cx, w-g.cx, g.cy, h-g.cy
	near := func(a, b float64) float64 { return math.Min(math.Abs(a), math.Abs(b)) }
	far := func(a, b float64) float64 { return math.Max(math.Abs(a), math.Abs(b)) }
	if len(g.radii) > 0 {
		get := func(t string, box float64) float64 {
			l, _ := parseLength(t)
			switch l.unit {
			case unitPct:
				return box * l.v / 100
			case unitEm:
				return l.v * g.fs
			case unitEx:
				return l.v * g.fs / 2
			}
			return l.v
		}
		g.rx = get(g.radii[0], w)
		if len(g.radii) == 2 {
			g.ry = get(g.radii[1], h)
		} else {
			g.ry = g.rx
		}
		return
	}
	switch g.sizeKW {
	case "closest-side":
		if g.circle {
			g.rx = math.Min(near(dl, dr), near(dt, db))
			g.ry = g.rx
		} else {
			g.rx, g.ry = near(dl, dr), near(dt, db)
		}
	case "farthest-side":
		if g.circle {
			g.rx = math.Max(far(dl, dr), far(dt, db))
			g.ry = g.rx
		} else {
			g.rx, g.ry = far(dl, dr), far(dt, db)
		}
	case "closest-corner":
		if g.circle {
			g.rx = math.Hypot(near(dl, dr), near(dt, db))
			g.ry = g.rx
		} else {
			sx, sy := near(dl, dr), near(dt, db)
			g.rx, g.ry = sx*math.Sqrt2, sy*math.Sqrt2
		}
	default:
		if g.circle {
			g.rx = math.Hypot(far(dl, dr), far(dt, db))
			g.ry = g.rx
		} else {
			sx, sy := far(dl, dr), far(dt, db)
			g.rx, g.ry = sx*math.Sqrt2, sy*math.Sqrt2
		}
	}
}

// resolveStops turns the stop list into positions in the gradient's own unit
// (pixels along the line or ray, turns around a cone), fixing up missing and
// out-of-order positions (CSS Images 3 section 3.4.3).
func (g *cssGradient) resolveStops(span float64) {
	parse := func(t string) (float64, bool) {
		if g.kind == 'c' {
			if strings.HasSuffix(t, "%") {
				n, ok := parseNumber(strings.TrimSuffix(t, "%"))
				return n / 100, ok
			}
			a, ok := parseCSSAngle(t)
			return a / (2 * math.Pi), ok
		}
		l, ok := parseLength(t)
		if !ok || (l.unit == unitNone && l.v != 0 && !endsWithUnit(t)) {
			return 0, false
		}
		switch l.unit {
		case unitPct:
			return span * l.v / 100, true
		case unitEm:
			return l.v * g.fs, true
		case unitEx:
			return l.v * g.fs / 2, true
		}
		return l.v, true
	}
	var cols [][4]float32
	var pos []float64
	var has []bool
	var hints []float64
	for _, s := range g.stops {
		if s.hint {
			p, ok := parse(s.pos)
			if !ok {
				p = math.NaN()
			}
			hints[len(hints)-1] = p
			continue
		}
		p, ok := 0.0, false
		if s.pos != "" {
			p, ok = parse(s.pos)
		}
		cols = append(cols, s.c)
		pos = append(pos, p)
		has = append(has, ok)
		hints = append(hints, math.NaN())
	}
	// hints[i] is the hint after stop i; shift to "before stop i+1".
	n := len(cols)
	if !has[0] {
		pos[0], has[0] = 0, true
	}
	if !has[n-1] {
		pos[n-1], has[n-1] = span, true
	}
	for i := 1; i < n; i++ {
		if has[i] && pos[i] < pos[i-1] {
			pos[i] = pos[i-1]
		}
	}
	for i := 0; i < n; {
		if has[i] {
			i++
			continue
		}
		j := i
		for !has[j] {
			j++
		}
		step := (pos[j] - pos[i-1]) / float64(j-i+1)
		for k := i; k < j; k++ {
			pos[k] = pos[i-1] + step*float64(k-i+1)
		}
		i = j
	}
	g.col, g.pos = cols, pos
	g.hint = make([]float64, n)
	for i := range g.hint {
		g.hint[i] = math.NaN()
		if i > 0 {
			g.hint[i] = hints[i-1]
		}
	}
}

// colorAt evaluates the stops at position t.
func (g *cssGradient) colorAt(t float64) [4]float32 {
	n := len(g.pos)
	first, last := g.pos[0], g.pos[n-1]
	if g.repeating {
		if span := last - first; span > 0 {
			t = first + math.Mod(math.Mod(t-first, span)+span, span)
		} else {
			// A zero-length repeating gradient is the average colour; use the last.
			return g.col[n-1]
		}
	}
	if t <= first {
		return g.col[0]
	}
	if t >= last {
		return g.col[n-1]
	}
	// The first stop past t; positions never decrease, so a binary search does.
	lo, hi := 1, n-1
	for lo < hi {
		mid := (lo + hi) / 2
		if t >= g.pos[mid] {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	i := lo
	// Between stop i-1 and i.
	p0, p1 := g.pos[i-1], g.pos[i]
	if p1 <= p0 {
		return g.col[i]
	}
	u := (t - p0) / (p1 - p0)
	if h := g.hint[i]; !math.IsNaN(h) {
		hu := (h - p0) / (p1 - p0)
		switch {
		case hu <= 0:
			u = 1
		case hu >= 1:
			u = 0
		default:
			u = math.Pow(u, math.Log(0.5)/math.Log(hu))
		}
	}
	var o [4]float32
	a, b := g.col[i-1], g.col[i]
	for k := 0; k < 4; k++ {
		o[k] = a[k] + (b[k]-a[k])*float32(u)
	}
	return o
}

func (g *cssGradient) at(u, v float64) [4]float32 {
	if !g.resolved {
		g.resolve()
	}
	switch g.kind {
	case 'l':
		t := (u-g.cx)*g.dirX + (v-g.cy)*g.dirY
		return g.colorAt(t + g.length/2)
	case 'r':
		dx, dy := u-g.cx, v-g.cy
		var t float64
		switch {
		case g.rx > 0 && g.ry > 0:
			t = math.Hypot(dx/g.rx, dy/g.ry) * g.rx
		case g.rx > 0 || g.ry > 0:
			// A degenerate ellipse is a line of colour: everything off it is past the end.
			t = math.Inf(1)
			if (g.rx > 0 && dy == 0) || (g.ry > 0 && dx == 0) {
				t = math.Hypot(dx, dy)
			}
		default:
			t = math.Inf(1)
		}
		if math.IsInf(t, 1) {
			return g.col[len(g.col)-1]
		}
		return g.colorAt(t)
	}
	// conic: 0 is up, increasing clockwise.
	a := math.Atan2(u-g.cx, -(v-g.cy)) - g.from
	t := a / (2 * math.Pi)
	t -= math.Floor(t)
	return g.colorAt(t)
}
