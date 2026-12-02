package svg

import (
	"strconv"
	"strings"

	"recursiveai.org/go/oneimage/text"
)

// expandFontShorthand sets the longhands of a CSS font shorthand on n (CSS
// Fonts 3 section 3.7): [style || variant || weight || stretch]? size
// [/ line-height]? family. Values the shorthand does not name go back to
// their initial values, as the specification says. A declaration that does
// not parse changes nothing.
func expandFontShorthand(n *node, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	style, variant, weight, stretch := "normal", "normal", "normal", "normal"
	rest := value
	next := func() string {
		rest = strings.TrimLeft(rest, " \t\r\n")
		i := strings.IndexAny(rest, " \t\r\n")
		if i < 0 {
			i = len(rest)
		}
		t := rest[:i]
		rest = rest[i:]
		return t
	}
	var size string
	for rest != "" {
		save := rest
		tok := next()
		if tok == "" {
			break
		}
		low := asciiLower(tok)
		switch {
		case low == "normal":
		case low == "italic" || low == "oblique":
			style = low
		case low == "small-caps":
			variant = low
		case low == "bold" || low == "bolder" || low == "lighter":
			weight = low
		case isStretchKeyword(low):
			stretch = low
		default:
			if f, ok := parseNumber(low); ok && f >= 1 && f <= 1000 {
				weight = low
				continue
			}
			rest = save
			tok = next()
			if i := strings.IndexByte(tok, '/'); i >= 0 {
				tok = tok[:i] // line-height is not used
			}
			size = tok
		}
		if size != "" {
			break
		}
	}
	family := strings.TrimSpace(rest)
	if i := strings.IndexByte(family, '/'); i == 0 {
		// size/line-height written with spaces around the slash
		f := strings.Fields(strings.TrimLeft(family, "/ "))
		if len(f) > 0 {
			family = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.TrimLeft(family, "/ ")), f[0]))
		}
	}
	if size == "" || family == "" {
		return
	}
	n.set("font-style", style)
	n.set("font-variant", variant)
	n.set("font-weight", weight)
	n.set("font-stretch", stretch)
	n.set("font-size", size)
	n.set("font-family", family)
	n.set("font-kerning", "auto")
}

func isStretchKeyword(s string) bool {
	switch s {
	case "ultra-condensed", "extra-condensed", "condensed", "semi-condensed",
		"semi-expanded", "expanded", "extra-expanded", "ultra-expanded":
		return true
	}
	return false
}

// resolveTextFeatures reads the font-variant family, font-feature-settings
// and font-kerning into t.features. A property on the element replaces the
// inherited feature list of its own kind (CSS Fonts 3 section 6).
func (r *renderer) resolveTextFeatures(n *node, t *textStyle) {
	// "inherit" keeps the value already copied from the parent.
	get := func(name string) (string, bool) {
		v, ok := n.get(name)
		if ok && keyword(v) == "inherit" {
			return "", false
		}
		return v, ok
	}
	var caps, liga, num, pos string
	var settings []text.Feature
	var haveCaps, haveLiga, haveNum, havePos, haveSettings bool
	if v, ok := get("font-variant"); ok {
		// The shorthand also resets the other variant properties.
		caps, haveCaps = "normal", true
		haveLiga, haveNum, havePos = true, true, true
		for _, w := range strings.Fields(keyword(v)) {
			switch w {
			case "small-caps", "all-small-caps", "petite-caps", "all-petite-caps", "unicase", "titling-caps":
				caps = w
			case "sub", "super":
				pos = w
			case "lining-nums", "oldstyle-nums", "proportional-nums", "tabular-nums", "diagonal-fractions", "stacked-fractions", "ordinal", "slashed-zero":
				num += " " + w
			default:
				liga += " " + w
			}
		}
	}
	if v, ok := get("font-variant-caps"); ok {
		caps, haveCaps = keyword(v), true
	}
	if v, ok := get("font-variant-ligatures"); ok {
		liga, haveLiga = keyword(v), true
	}
	if v, ok := get("font-variant-numeric"); ok {
		num, haveNum = keyword(v), true
	}
	if v, ok := get("font-variant-position"); ok {
		pos, havePos = keyword(v), true
	}
	if v, ok := get("font-feature-settings"); ok {
		settings, haveSettings = parseFeatureSettings(v), true
		if keyword(v) == "normal" {
			settings = nil
		}
	}
	if !haveCaps && !haveLiga && !haveNum && !havePos && !haveSettings && true {
		return
	}
	// Rebuild from the properties this element sets over what it inherited:
	// the inherited list is kept and the new entries come after it, so they win.
	if haveCaps {
		t.capsFeats = nil
		switch caps {
		case "small-caps":
			t.capsFeats = []text.Feature{text.FeatureOn("smcp")}
		case "all-small-caps":
			t.capsFeats = []text.Feature{text.FeatureOn("smcp"), text.FeatureOn("c2sc")}
		case "petite-caps":
			t.capsFeats = []text.Feature{text.FeatureOn("pcap")}
		case "all-petite-caps":
			t.capsFeats = []text.Feature{text.FeatureOn("pcap"), text.FeatureOn("c2pc")}
		case "unicase":
			t.capsFeats = []text.Feature{text.FeatureOn("unic")}
		case "titling-caps":
			t.capsFeats = []text.Feature{text.FeatureOn("titl")}
		}
	}
	if haveLiga {
		t.ligaFeats = nil
		for _, w := range strings.Fields(liga) {
			switch w {
			case "none":
				t.ligaFeats = append(t.ligaFeats, text.FeatureOff("liga"), text.FeatureOff("clig"), text.FeatureOff("calt"))
			case "no-common-ligatures":
				t.ligaFeats = append(t.ligaFeats, text.FeatureOff("liga"), text.FeatureOff("clig"))
			case "common-ligatures":
				t.ligaFeats = append(t.ligaFeats, text.FeatureOn("liga"), text.FeatureOn("clig"))
			case "discretionary-ligatures":
				t.ligaFeats = append(t.ligaFeats, text.FeatureOn("dlig"))
			case "no-discretionary-ligatures":
				t.ligaFeats = append(t.ligaFeats, text.FeatureOff("dlig"))
			case "historical-ligatures":
				t.ligaFeats = append(t.ligaFeats, text.FeatureOn("hlig"))
			case "no-historical-ligatures":
				t.ligaFeats = append(t.ligaFeats, text.FeatureOff("hlig"))
			case "contextual":
				t.ligaFeats = append(t.ligaFeats, text.FeatureOn("calt"))
			case "no-contextual":
				t.ligaFeats = append(t.ligaFeats, text.FeatureOff("calt"))
			}
		}
	}
	if haveNum {
		t.numFeats = nil
		for _, w := range strings.Fields(num) {
			tags := map[string]string{"lining-nums": "lnum", "oldstyle-nums": "onum", "proportional-nums": "pnum",
				"tabular-nums": "tnum", "diagonal-fractions": "frac", "stacked-fractions": "afrc", "ordinal": "ordn", "slashed-zero": "zero"}
			if tag, ok := tags[w]; ok {
				t.numFeats = append(t.numFeats, text.FeatureOn(tag))
			}
		}
	}
	if havePos {
		t.posFeats = nil
		switch pos {
		case "sub":
			t.posFeats = []text.Feature{text.FeatureOn("subs")}
		case "super":
			t.posFeats = []text.Feature{text.FeatureOn("sups")}
		}
	}
	if haveSettings {
		t.setFeats = settings
	}
	var fs []text.Feature
	fs = append(fs, t.capsFeats...)
	fs = append(fs, t.ligaFeats...)
	fs = append(fs, t.numFeats...)
	fs = append(fs, t.posFeats...)
	fs = append(fs, t.setFeats...)
	t.features = fs
}

// parseFeatureSettings reads a font-feature-settings value: a comma separated
// list of a quoted four-letter tag and an optional integer, on or off.
func parseFeatureSettings(v string) []text.Feature {
	var out []text.Feature
	for _, part := range strings.Split(v, ",") {
		f := strings.Fields(part)
		if len(f) == 0 || len(f) > 2 {
			continue
		}
		tag := f[0]
		if len(tag) != 6 || (tag[0] != '"' && tag[0] != '\'') || tag[5] != tag[0] {
			continue
		}
		tag = tag[1:5]
		val := uint32(1)
		if len(f) == 2 {
			switch k := asciiLower(f[1]); k {
			case "on":
			case "off":
				val = 0
			default:
				x, ok := parseNumber(k)
				if !ok || x < 0 || x != float64(int(x)) {
					continue
				}
				val = uint32(x)
			}
		}
		out = append(out, text.Feature{Tag: tag, Value: val})
	}
	return out
}

// svgElementNames are the element names of SVG 1.1 and 2 that can hold text
// a tref may copy; an element the language does not define is not a source.
var svgElementNames = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(`a circle clipPath defs desc ellipse feBlend feColorMatrix feComponentTransfer
feComposite feConvolveMatrix feDiffuseLighting feDisplacementMap feDistantLight feDropShadow feFlood feFuncA feFuncB
feFuncG feFuncR feGaussianBlur feImage feMerge feMergeNode feMorphology feOffset fePointLight feSpecularLighting
feSpotLight feTile feTurbulence filter foreignObject g image line linearGradient marker mask metadata mpath path
pattern polygon polyline radialGradient rect script set stop style svg switch symbol text textPath title tref tspan
use view`) {
		m[n] = true
	}
	return m
}()

// fontStretchValues are the font-stretch keywords as percentages of the
// normal width (CSS Fonts 4 section 2.4).
var fontStretchValues = map[string]float64{
	"ultra-condensed": 50, "extra-condensed": 62.5, "condensed": 75, "semi-condensed": 87.5, "normal": 100,
	"semi-expanded": 112.5, "expanded": 125, "extra-expanded": 150, "ultra-expanded": 200,
}

// resolveTextVariations reads font-stretch, font-optical-sizing and
// font-variation-settings.
func (r *renderer) resolveTextVariations(n *node, t *textStyle) {
	if v, ok := n.get("font-stretch"); ok {
		k := keyword(v)
		if p, ok := fontStretchValues[k]; ok {
			t.stretch = p
		} else if l, ok := parseLength(k); ok && l.unit == unitPct && l.v >= 0 {
			t.stretch = l.v
		}
	}
	if v, ok := n.get("font-optical-sizing"); ok {
		switch keyword(v) {
		case "none":
			t.noOptical = true
		case "auto":
			t.noOptical = false
		}
	}
	if v, ok := n.get("font-variation-settings"); ok && keyword(v) != "inherit" {
		t.variations = parseVariationSettings(v)
	}
}

// parseVariationSettings reads font-variation-settings: "normal" or a comma
// separated list of a quoted four-character axis tag and a number. A later
// entry for a tag replaces an earlier one. An invalid list is ignored whole.
func parseVariationSettings(v string) []text.Variation {
	if keyword(v) == "normal" {
		return nil
	}
	var out []text.Variation
	for _, part := range strings.Split(v, ",") {
		f := strings.Fields(part)
		if len(f) != 2 {
			return nil
		}
		tag := f[0]
		if len(tag) != 6 || (tag[0] != '"' && tag[0] != '\'') || tag[5] != tag[0] {
			return nil
		}
		val, ok := parseNumber(f[1])
		if !ok {
			return nil
		}
		tag = tag[1:5]
		replaced := false
		for i := range out {
			if out[i].Tag == tag {
				out[i].Value, replaced = val, true
			}
		}
		if !replaced {
			out = append(out, text.Variation{Tag: tag, Value: val})
		}
	}
	return out
}

// designFor returns the variations that put a variable font at the design a
// style asks for: weight, width, slant and optical size from the matching
// properties, then the explicit font-variation-settings over them (CSS Fonts
// 4 section 7.1, 7.2).
func (t *textStyle) designFor(axes []text.Axis, size float64) []text.Variation {
	var out []text.Variation
	has := func(tag string) bool {
		for _, a := range axes {
			if a.Tag == tag {
				return true
			}
		}
		return false
	}
	if has("wght") {
		out = append(out, text.Variation{Tag: "wght", Value: float64(t.weight)})
	}
	if has("wdth") {
		out = append(out, text.Variation{Tag: "wdth", Value: t.stretch})
	}
	switch {
	case t.oblique != 0 && has("slnt"):
		out = append(out, text.Variation{Tag: "slnt", Value: -t.oblique})
	case t.italic && has("ital"):
		out = append(out, text.Variation{Tag: "ital", Value: 1})
	case t.italic && has("slnt"):
		out = append(out, text.Variation{Tag: "slnt", Value: -14})
	}
	if has("opsz") && !t.noOptical {
		out = append(out, text.Variation{Tag: "opsz", Value: size})
	}
	return append(out, t.variations...)
}

// variationKey is a string that tells apart the designs of one font.
func variationKey(v []text.Variation) string {
	var sb strings.Builder
	for _, x := range v {
		sb.WriteString(x.Tag)
		sb.WriteString(strconv.FormatFloat(x.Value, 'g', -1, 64))
		sb.WriteByte(';')
	}
	return sb.String()
}
