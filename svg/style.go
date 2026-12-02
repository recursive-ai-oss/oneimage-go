package svg

import (
	"math"
	"strings"

	"recursiveai.org/go/oneimage/internal/geom"
)

// style holds the computed properties the renderer reads. Inherited
// properties are copied from the parent and overridden by the element's
// own attributes (after the CSS cascade has folded style sheets into them).
type style struct {
	fill, stroke         paint
	fillOpacity, strokeO float64
	fillEvenOdd          bool
	clipEvenOdd          bool
	strokeWidth          length
	dash                 []length
	dashOffset           length
	cap                  geom.Cap
	join                 geom.Join
	miter                float64
	color                color
	hidden               bool     // visibility is hidden or collapse
	crisp                bool     // shape-rendering crispEdges / optimizeSpeed
	order                [3]uint8 // paint-order: 0 fill, 1 stroke, 2 markers
	markers              [3]string
	hasMarker            [3]bool
	fontSize             float64
	linearFilters        bool // color-interpolation-filters: linearRGB
	linearInterp         bool // color-interpolation: linearRGB
	nearest              bool // image-rendering: optimizeSpeed/pixelated/crisp-edges
	nonScaling           bool // vector-effect: non-scaling-stroke (not inherited, set per element)
	textProps            textStyle
	ctxFill, ctxStroke   *contextPaint
}

// contextPaint is the fill or stroke of the element a marker or use is
// instantiated for (SVG 2 context-fill and context-stroke).
type contextPaint struct {
	p    paint
	bbox rect
	has  bool
	st   *style
}

func (r *renderer) rootStyle() *style {
	return &style{
		fill: paint{kind: paintColor, c: color{0, 0, 0, 1}}, stroke: paint{kind: paintNone},
		fillOpacity: 1, strokeO: 1, strokeWidth: length{v: 1}, miter: 4,
		cap: geom.CapButt, join: geom.JoinMiter, color: color{0, 0, 0, 1},
		order: [3]uint8{0, 1, 2}, linearFilters: true, fontSize: r.cfg.fontSize, textProps: defaultTextStyle(),
	}
}

func keyword(s string) string { return asciiLower(strings.TrimSpace(s)) }

var fontSizeKeywords = map[string]float64{
	"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18, "x-large": 24, "xx-large": 32,
}

// resolveStyle computes the style of n given its parent's.
func (r *renderer) resolveStyle(n *node, parent *style) *style {
	s := *parent
	s.nonScaling = false
	// Font size first: em lengths of the other properties use it.
	if v, ok := n.get("font-size"); ok {
		v = keyword(v)
		switch {
		case v == "inherit":
		case v == "smaller":
			s.fontSize = parent.fontSize / 1.2
		case v == "larger":
			s.fontSize = parent.fontSize * 1.2
		default:
			if k, ok := fontSizeKeywords[v]; ok {
				s.fontSize = k * r.cfg.fontSize / 16
			} else if l, ok := parseLength(v); ok {
				switch l.unit {
				case unitNone:
					s.fontSize = l.v
				case unitPct:
					s.fontSize = parent.fontSize * l.v / 100
				case unitEm:
					s.fontSize = parent.fontSize * l.v
				case unitEx:
					s.fontSize = parent.fontSize * l.v / 2
				}
			}
		}
		if !(s.fontSize >= 0) || math.IsInf(s.fontSize, 0) {
			s.fontSize = parent.fontSize
		}
	}
	rl := func(l length) length { // fold em/ex into pixels at this element
		switch l.unit {
		case unitEm:
			return length{l.v * s.fontSize, unitNone}
		case unitEx:
			return length{l.v * s.fontSize / 2, unitNone}
		}
		return l
	}
	if v, ok := n.get("color"); ok {
		if c, k, ok := parseColorPrefix(strings.TrimSpace(v)); ok && k == len(strings.TrimSpace(v)) {
			s.color = c
		} else if keyword(v) == "currentcolor" {
			// keeps the inherited colour
		}
	}
	setPaint := func(name string, dst *paint) {
		if v, ok := n.get(name); ok {
			if keyword(v) == "inherit" {
				return
			}
			if p, ok := parsePaint(v); ok {
				if p.kind == paintCurrent {
					p = paint{kind: paintColor, c: s.color}
				}
				if p.hasFB && p.fallback.kind == paintCurrent {
					fb := paint{kind: paintColor, c: s.color}
					p.fallback = &fb
				}
				*dst = p
			}
		} else if dst.kind == paintCurrent {
			*dst = paint{kind: paintColor, c: s.color}
		}
	}
	setPaint("fill", &s.fill)
	setPaint("stroke", &s.stroke)
	opac := func(name string, dst *float64) {
		if v, ok := n.get(name); ok {
			if keyword(v) == "inherit" {
				return
			}
			if f, ok := parseOpacity(v); ok {
				*dst = f
			}
		}
	}
	opac("fill-opacity", &s.fillOpacity)
	opac("stroke-opacity", &s.strokeO)
	if v, ok := n.get("fill-rule"); ok {
		switch keyword(v) {
		case "evenodd":
			s.fillEvenOdd = true
		case "nonzero":
			s.fillEvenOdd = false
		}
	}
	if v, ok := n.get("clip-rule"); ok {
		switch keyword(v) {
		case "evenodd":
			s.clipEvenOdd = true
		case "nonzero":
			s.clipEvenOdd = false
		}
	}
	if v, ok := n.get("stroke-width"); ok {
		if l, ok := parseLength(v); ok {
			if l.v < 0 {
				l.v = 0 // a negative width draws no stroke
			}
			s.strokeWidth = rl(l)
		}
	}
	if v, ok := n.get("stroke-dasharray"); ok && keyword(v) != "inherit" {
		if d, ok := parseDashes(v); ok {
			s.dash = nil
			for _, l := range d {
				s.dash = append(s.dash, rl(l))
			}
		}
	}
	if v, ok := n.get("stroke-dashoffset"); ok {
		if l, ok := parseLength(v); ok {
			s.dashOffset = rl(l)
		}
	}
	if v, ok := n.get("stroke-linecap"); ok {
		switch keyword(v) {
		case "butt":
			s.cap = geom.CapButt
		case "round":
			s.cap = geom.CapRound
		case "square":
			s.cap = geom.CapSquare
		}
	}
	if v, ok := n.get("stroke-linejoin"); ok {
		switch keyword(v) {
		case "miter", "miter-clip", "arcs":
			s.join = geom.JoinMiter
		case "round":
			s.join = geom.JoinRound
		case "bevel":
			s.join = geom.JoinBevel
		}
	}
	if v, ok := n.get("stroke-miterlimit"); ok {
		if f, ok := parseNumber(v); ok {
			s.miter = math.Max(f, 1) // below 1 is invalid; the join bevels
		}
	}
	if v, ok := n.get("visibility"); ok {
		switch keyword(v) {
		case "visible":
			s.hidden = false
		case "hidden", "collapse":
			s.hidden = true
		}
	}
	if v, ok := n.get("shape-rendering"); ok {
		switch keyword(v) {
		case "crispedges", "optimizespeed":
			s.crisp = true
		case "auto", "geometricprecision":
			s.crisp = false
		}
	}
	if v, ok := n.get("image-rendering"); ok {
		switch keyword(v) {
		case "optimizespeed", "pixelated", "crisp-edges":
			s.nearest = true
		case "auto", "optimizequality", "smooth", "high-quality":
			s.nearest = false
		}
	}
	if v, ok := n.get("color-interpolation-filters"); ok {
		switch keyword(v) {
		case "linearrgb":
			s.linearFilters = true
		case "srgb", "auto":
			s.linearFilters = false
		}
	}
	if v, ok := n.get("color-interpolation"); ok {
		switch keyword(v) {
		case "linearrgb":
			s.linearInterp = true
		case "srgb", "auto":
			s.linearInterp = false
		}
	}
	if v, ok := n.get("paint-order"); ok {
		s.order = parsePaintOrder(v, s.order)
	}
	for i, name := range [3]string{"marker-start", "marker-mid", "marker-end"} {
		if v, ok := n.get(name); ok {
			v = strings.TrimSpace(v)
			if keyword(v) == "none" {
				s.markers[i], s.hasMarker[i] = "", false
			} else if id, _, ok := parseURLRef(v); ok {
				s.markers[i], s.hasMarker[i] = id, true
			}
		}
	}
	if v, ok := n.get("vector-effect"); ok && keyword(v) == "non-scaling-stroke" {
		s.nonScaling = true
	}
	r.resolveTextStyle(n, parent, &s)
	return &s
}

func parseOpacity(v string) (float64, bool) {
	v = strings.TrimSpace(v)
	if strings.HasSuffix(v, "%") {
		f, ok := parseNumber(v[:len(v)-1])
		return clamp01(f / 100), ok
	}
	f, ok := parseNumber(v)
	return clamp01(f), ok
}

// parsePaintOrder follows SVG 2 section 13.5: listed keywords come first,
// the rest in the default order fill, stroke, markers.
func parsePaintOrder(v string, cur [3]uint8) [3]uint8 {
	f := strings.Fields(keyword(v))
	def := [3]uint8{0, 1, 2}
	if len(f) == 0 {
		return cur
	}
	if f[0] == "normal" && len(f) == 1 {
		return def
	}
	var out []uint8
	seen := [3]bool{}
	for _, w := range f {
		var k uint8
		switch w {
		case "fill":
			k = 0
		case "stroke":
			k = 1
		case "markers":
			k = 2
		default:
			return cur
		}
		if seen[k] {
			return cur
		}
		seen[k] = true
		out = append(out, k)
	}
	for _, k := range def {
		if !seen[k] {
			out = append(out, k)
		}
	}
	return [3]uint8{out[0], out[1], out[2]}
}

// lengthPx resolves a length against a viewport axis ('x', 'y' or 'd' for
// the normalised diagonal).
func lengthPx(l length, axis byte, vp [2]float64) float64 {
	if l.unit != unitPct {
		return l.v
	}
	switch axis {
	case 'x':
		return l.v / 100 * vp[0]
	case 'y':
		return l.v / 100 * vp[1]
	}
	return l.v / 100 * math.Sqrt((vp[0]*vp[0]+vp[1]*vp[1])/2)
}

// attrLen reads a length attribute of n in user units; def is used when it
// is missing or invalid.
func (r *renderer) attrLen(n *node, name string, axis byte, st *style, vp [2]float64, def float64) float64 {
	v, ok := n.get(name)
	if !ok {
		return def
	}
	l, ok := parseLength(v)
	if !ok {
		return def
	}
	switch l.unit {
	case unitEm:
		return l.v * st.fontSize
	case unitEx:
		return l.v * st.fontSize / 2
	}
	return lengthPx(l, axis, vp)
}

func (r *renderer) hasAttrLen(n *node, name string) bool {
	v, ok := n.get(name)
	if !ok {
		return false
	}
	_, ok = parseLength(v)
	return ok
}
