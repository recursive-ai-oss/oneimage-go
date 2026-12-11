package svg

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// CSS: a parser for the subset SVG documents use (style sheets with type,
// class, id, universal, attribute and structural selectors and the four
// combinators) and the cascade that folds the result into each element's
// attributes. Cascade order follows CSS Cascade 4 section 6.1: origin and
// importance, then specificity, then source order; a style attribute beats
// every sheet rule of the same importance.

type cssSimple struct {
	kind  byte // 't' type, '*' any, '#' id, '.' class, '[' attribute, ':' pseudo
	name  string
	op    string // attribute operator: "", "=", "~=", "|=", "^=", "$=", "*="
	value string
	nth   [2]int // an+b for nth-* pseudo classes
	sub   [][]cssCompound
}

type cssCompound struct {
	comb  byte // combinator joining this compound to the one before it: ' ', '>', '+', '~' (0 for the first)
	parts []cssSimple
}

type cssRule struct {
	sel   []cssCompound
	spec  [3]int
	order int
	decls []cssDecl
}

type cssDecl struct {
	name, value string
	important   bool
}

type cssSheet struct {
	rules   []*cssRule
	byID    map[string][]*cssRule
	byClass map[string][]*cssRule
	byType  map[string][]*cssRule
	any     []*cssRule
}

type cssBudget struct {
	bytes, rules, steps int64
	lim                 *Limits
}

func (b *cssBudget) addBytes(n int) error {
	b.bytes += int64(n)
	if b.bytes > int64(b.lim.MaxCSSBytes) {
		return errLimit("CSS characters", b.bytes, int64(b.lim.MaxCSSBytes))
	}
	return nil
}

func (b *cssBudget) step() error {
	b.steps++
	if b.steps > int64(b.lim.MaxCSSMatchSteps) {
		return errLimit("CSS match steps", b.steps, int64(b.lim.MaxCSSMatchSteps))
	}
	return nil
}

func stripCSSComments(s string) string {
	if !strings.Contains(s, "/*") {
		return s
	}
	var sb strings.Builder
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			sb.WriteString(s)
			break
		}
		sb.WriteString(s[:i])
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			break
		}
		s = s[i+2+j+2:]
	}
	return sb.String()
}

// parseSheet adds the rules of one style sheet to sh.
func (sh *cssSheet) parseSheet(text string, bud *cssBudget) error {
	if err := bud.addBytes(utf8.RuneCountInString(text)); err != nil {
		return err
	}
	s := stripCSSComments(text)
	i := 0
	for i < len(s) {
		for i < len(s) && (isXMLSpace(s[i]) || s[i] == '<' && strings.HasPrefix(s[i:], "<!--") || s[i] == '-' && strings.HasPrefix(s[i:], "-->")) {
			if s[i] == '<' {
				i += 4
			} else if s[i] == '-' {
				i += 3
			} else {
				i++
			}
		}
		if i >= len(s) {
			break
		}
		if s[i] == '@' {
			// At-rule: skip a statement or a block (nesting counted iteratively).
			j := i
			depth := 0
			for j < len(s) {
				c := s[j]
				if c == '"' || c == '\'' {
					j = skipCSSString(s, j)
					continue
				}
				if c == '{' {
					depth++
				} else if c == '}' {
					depth--
					if depth <= 0 {
						j++
						break
					}
				} else if c == ';' && depth == 0 {
					j++
					break
				}
				j++
			}
			i = j
			continue
		}
		// Prelude up to '{'.
		j := i
		for j < len(s) && s[j] != '{' {
			if s[j] == '"' || s[j] == '\'' {
				j = skipCSSString(s, j)
				continue
			}
			j++
		}
		if j >= len(s) {
			break
		}
		prelude := s[i:j]
		k := j + 1
		for k < len(s) && s[k] != '}' {
			if s[k] == '"' || s[k] == '\'' {
				k = skipCSSString(s, k)
				continue
			}
			if s[k] == '(' {
				for k < len(s) && s[k] != ')' {
					k++
				}
			}
			k++
		}
		body := s[j+1 : min(k, len(s))]
		i = k + 1
		decls := parseDecls(body)
		for _, selText := range splitSelectorList(prelude) {
			bud.rules++
			if bud.rules > int64(bud.lim.MaxCSSRules) {
				return errLimit("CSS rules", bud.rules, int64(bud.lim.MaxCSSRules))
			}
			sel, spec, ok := parseSelector(selText)
			if !ok {
				continue
			}
			r := &cssRule{sel: sel, spec: spec, order: len(sh.rules), decls: decls}
			sh.rules = append(sh.rules, r)
		}
	}
	return nil
}

func skipCSSString(s string, i int) int {
	q := s[i]
	i++
	for i < len(s) && s[i] != q {
		if s[i] == '\\' {
			i++
		}
		i++
	}
	return i + 1
}

func splitSelectorList(s string) []string {
	var out []string
	depth, st := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[st:i]))
				st = i + 1
			}
		}
	}
	out = append(out, strings.TrimSpace(s[st:]))
	return out
}

// parseDecls reads "name: value [!important]; ..." declarations.
func parseDecls(s string) []cssDecl {
	var out []cssDecl
	depth := 0
	st := 0
	flush := func(end int) {
		d := s[st:end]
		c := strings.IndexByte(d, ':')
		if c <= 0 {
			return
		}
		name := asciiLower(strings.TrimSpace(d[:c]))
		val := strings.TrimSpace(d[c+1:])
		imp := false
		if i := strings.LastIndexByte(val, '!'); i >= 0 && asciiLower(strings.TrimSpace(val[i+1:])) == "important" {
			imp = true
			val = strings.TrimSpace(val[:i])
		}
		if name != "" && val != "" {
			out = append(out, cssDecl{name, val, imp})
		}
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\'':
			i = skipCSSString(s, i) - 1
		case '(':
			depth++
		case ')':
			depth--
		case ';':
			if depth <= 0 {
				flush(i)
				st = i + 1
			}
		}
	}
	flush(len(s))
	return out
}

func isIdentChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80
}

// parseSelector parses one complex selector; ok is false for selectors the
// subset does not know (they never match, per CSS error handling).
func parseSelector(s string) (sel []cssCompound, spec [3]int, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, spec, false
	}
	i := 0
	comb := byte(0)
	for i < len(s) {
		sawSpace := false
		for i < len(s) && isXMLSpace(s[i]) {
			i++
			sawSpace = true
		}
		if i >= len(s) {
			break
		}
		if s[i] == '>' || s[i] == '+' || s[i] == '~' {
			comb = s[i]
			i++
			continue
		}
		if len(sel) > 0 && comb == 0 {
			if !sawSpace {
				return nil, spec, false
			}
			comb = ' '
		}
		var cp cssCompound
		cp.comb = comb
		comb = 0
		start := i
		for i < len(s) && !isXMLSpace(s[i]) && s[i] != '>' && s[i] != '+' && s[i] != '~' {
			c := s[i]
			switch {
			case c == '*':
				cp.parts = append(cp.parts, cssSimple{kind: '*'})
				i++
			case c == '#' || c == '.':
				j := i + 1
				for j < len(s) && isIdentChar(s[j]) {
					j++
				}
				if j == i+1 {
					return nil, spec, false
				}
				cp.parts = append(cp.parts, cssSimple{kind: c, name: s[i+1 : j]})
				if c == '#' {
					spec[0]++
				} else {
					spec[1]++
				}
				i = j
			case c == '[':
				j := strings.IndexByte(s[i:], ']')
				if j < 0 {
					return nil, spec, false
				}
				inner := s[i+1 : i+j]
				i += j + 1
				a := cssSimple{kind: '['}
				if e := strings.IndexByte(inner, '='); e > 0 {
					op := "="
					nameEnd := e
					if strings.IndexByte("~|^$*", inner[e-1]) >= 0 {
						op = inner[e-1:e] + "="
						nameEnd = e - 1
					}
					a.name = strings.TrimSpace(inner[:nameEnd])
					a.op = op
					v := strings.TrimSpace(inner[e+1:])
					if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
						v = v[1 : len(v)-1]
					}
					a.value = v
				} else {
					a.name = strings.TrimSpace(inner)
				}
				cp.parts = append(cp.parts, a)
				spec[1]++
			case c == ':':
				j := i + 1
				if j < len(s) && s[j] == ':' {
					return nil, spec, false // pseudo-elements never match an element
				}
				for j < len(s) && isIdentChar(s[j]) {
					j++
				}
				name := asciiLower(s[i+1 : j])
				ps := cssSimple{kind: ':', name: name}
				if j < len(s) && s[j] == '(' {
					depth := 1
					k := j + 1
					for k < len(s) && depth > 0 {
						if s[k] == '(' {
							depth++
						} else if s[k] == ')' {
							depth--
						}
						k++
					}
					if depth != 0 {
						return nil, spec, false
					}
					arg := s[j+1 : k-1]
					j = k
					switch name {
					case "not", "is", "where", "matches":
						var best [3]int
						for _, one := range splitSelectorList(arg) {
							sub, sp, ok := parseSelector(one)
							if !ok {
								if name == "not" {
									continue
								}
								continue
							}
							ps.sub = append(ps.sub, sub)
							if sp[0] > best[0] || sp[0] == best[0] && (sp[1] > best[1] || sp[1] == best[1] && sp[2] > best[2]) {
								best = sp
							}
						}
						if name != "where" {
							spec[0] += best[0]
							spec[1] += best[1]
							spec[2] += best[2]
						}
					case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
						a, b, ok := parseNth(arg)
						if !ok {
							return nil, spec, false
						}
						ps.nth = [2]int{a, b}
						spec[1]++
					default:
						return nil, spec, false
					}
				} else {
					switch name {
					case "first-child", "last-child", "only-child", "first-of-type", "last-of-type", "only-of-type", "empty", "root":
						spec[1]++
					default:
						return nil, spec, false
					}
				}
				cp.parts = append(cp.parts, ps)
				i = j
			case isIdentChar(c):
				j := i
				for j < len(s) && isIdentChar(s[j]) {
					j++
				}
				cp.parts = append(cp.parts, cssSimple{kind: 't', name: s[i:j]})
				spec[2]++
				i = j
			default:
				return nil, spec, false
			}
		}
		if i == start {
			return nil, spec, false
		}
		sel = append(sel, cp)
	}
	if len(sel) == 0 || comb != 0 {
		return nil, spec, false
	}
	return sel, spec, true
}

func parseNth(s string) (a, b int, ok bool) {
	s = strings.ReplaceAll(asciiLower(strings.TrimSpace(s)), " ", "")
	switch s {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	}
	atoi := func(t string) (int, bool) {
		if t == "" || len(t) > 6 {
			return 0, false
		}
		sign, n := 1, 0
		k := 0
		if t[0] == '+' || t[0] == '-' {
			if t[0] == '-' {
				sign = -1
			}
			k = 1
		}
		if k == len(t) {
			return 0, false
		}
		for ; k < len(t); k++ {
			if t[k] < '0' || t[k] > '9' {
				return 0, false
			}
			n = n*10 + int(t[k]-'0')
		}
		return sign * n, true
	}
	if i := strings.IndexByte(s, 'n'); i >= 0 {
		as := s[:i]
		switch as {
		case "", "+":
			a = 1
		case "-":
			a = -1
		default:
			v, ok := atoi(as)
			if !ok {
				return 0, 0, false
			}
			a = v
		}
		if rest := s[i+1:]; rest != "" {
			v, ok := atoi(rest)
			if !ok {
				return 0, 0, false
			}
			b = v
		}
		return a, b, true
	}
	v, ok := atoi(s)
	return 0, v, ok
}

// index files each rule under the most selective key of its rightmost compound.
func (sh *cssSheet) index() {
	sh.byID, sh.byClass, sh.byType = map[string][]*cssRule{}, map[string][]*cssRule{}, map[string][]*cssRule{}
	for _, r := range sh.rules {
		last := r.sel[len(r.sel)-1]
		placed := false
		for _, p := range last.parts {
			if p.kind == '#' {
				sh.byID[p.name] = append(sh.byID[p.name], r)
				placed = true
				break
			}
		}
		if !placed {
			for _, p := range last.parts {
				if p.kind == '.' {
					sh.byClass[p.name] = append(sh.byClass[p.name], r)
					placed = true
					break
				}
			}
		}
		if !placed {
			for _, p := range last.parts {
				if p.kind == 't' {
					sh.byType[p.name] = append(sh.byType[p.name], r)
					placed = true
					break
				}
			}
		}
		if !placed {
			sh.any = append(sh.any, r)
		}
	}
}

// elemIndex returns the element siblings of n (SVG-namespace and others).
func elemSiblings(n *node) []*node {
	if n.parent == nil {
		return nil
	}
	var out []*node
	for _, k := range n.parent.kids {
		if !k.isText() {
			out = append(out, k)
		}
	}
	return out
}

func nthMatch(a, b, pos int) bool {
	if a == 0 {
		return pos == b
	}
	d := pos - b
	return d%a == 0 && d/a >= 0
}

func (sh *cssSheet) matchSimple(p *cssSimple, n *node, bud *cssBudget) (bool, error) {
	if err := bud.step(); err != nil {
		return false, err
	}
	switch p.kind {
	case '*':
		return true, nil
	case 't':
		return n.name == p.name, nil
	case '#':
		v, _ := n.get("id")
		return v == p.name, nil
	case '.':
		v, _ := n.get("class")
		for _, c := range strings.Fields(v) {
			if c == p.name {
				return true, nil
			}
		}
		return false, nil
	case '[':
		v, ok := n.get(p.name)
		if !ok {
			return false, nil
		}
		switch p.op {
		case "":
			return true, nil
		case "=":
			return v == p.value, nil
		case "~=":
			for _, c := range strings.Fields(v) {
				if c == p.value {
					return true, nil
				}
			}
			return false, nil
		case "|=":
			return v == p.value || strings.HasPrefix(v, p.value+"-"), nil
		case "^=":
			return p.value != "" && strings.HasPrefix(v, p.value), nil
		case "$=":
			return p.value != "" && strings.HasSuffix(v, p.value), nil
		case "*=":
			return p.value != "" && strings.Contains(v, p.value), nil
		}
		return false, nil
	case ':':
		switch p.name {
		case "root":
			return n.parent == nil, nil
		case "empty":
			return len(n.kids) == 0, nil
		case "not":
			for _, sub := range p.sub {
				m, err := sh.matchComplex(sub, len(sub)-1, n, bud)
				if err != nil {
					return false, err
				}
				if m {
					return false, nil
				}
			}
			return true, nil
		case "is", "where", "matches":
			for _, sub := range p.sub {
				m, err := sh.matchComplex(sub, len(sub)-1, n, bud)
				if err != nil {
					return false, err
				}
				if m {
					return true, nil
				}
			}
			return false, nil
		}
		sibs := elemSiblings(n)
		pos, total := 0, 0
		ofType := strings.HasSuffix(p.name, "of-type")
		for _, s := range sibs {
			if ofType && (s.name != n.name || s.ns != n.ns) {
				continue
			}
			total++
			if s == n {
				pos = total
			}
		}
		if pos == 0 {
			return false, nil
		}
		switch p.name {
		case "first-child", "first-of-type":
			return pos == 1, nil
		case "last-child", "last-of-type":
			return pos == total, nil
		case "only-child", "only-of-type":
			return total == 1, nil
		case "nth-child", "nth-of-type":
			return nthMatch(p.nth[0], p.nth[1], pos), nil
		case "nth-last-child", "nth-last-of-type":
			return nthMatch(p.nth[0], p.nth[1], total-pos+1), nil
		}
	}
	return false, nil
}

func (sh *cssSheet) matchCompound(c *cssCompound, n *node, bud *cssBudget) (bool, error) {
	for i := range c.parts {
		ok, err := sh.matchSimple(&c.parts[i], n, bud)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// matchComplex matches sel[0..k] with its last compound at n. Ancestor and
// sibling moves are bounded by the step budget; backtracking is explicit via
// a small stack so selector length cannot grow the call stack unboundedly
// (selectors are short, so plain recursion over compounds is bounded by it).
func (sh *cssSheet) matchComplex(sel []cssCompound, k int, n *node, bud *cssBudget) (bool, error) {
	ok, err := sh.matchCompound(&sel[k], n, bud)
	if err != nil || !ok || k == 0 {
		return ok, err
	}
	switch sel[k].comb {
	case '>':
		if n.parent == nil {
			return false, nil
		}
		if err := bud.step(); err != nil {
			return false, err
		}
		return sh.matchComplex(sel, k-1, n.parent, bud)
	case ' ':
		for a := n.parent; a != nil; a = a.parent {
			if err := bud.step(); err != nil {
				return false, err
			}
			m, err := sh.matchComplex(sel, k-1, a, bud)
			if err != nil || m {
				return m, err
			}
		}
		return false, nil
	case '+', '~':
		sibs := elemSiblings(n)
		idx := -1
		for i, s := range sibs {
			if s == n {
				idx = i
				break
			}
		}
		for i := idx - 1; i >= 0; i-- {
			if err := bud.step(); err != nil {
				return false, err
			}
			m, err := sh.matchComplex(sel, k-1, sibs[i], bud)
			if err != nil || m || sel[k].comb == '+' {
				return m, err
			}
		}
	}
	return false, nil
}

// cssProps are the properties a style sheet or style attribute may set on an
// element (the presentation properties plus the transform properties).
var cssProps = func() map[string]bool {
	m := map[string]bool{}
	for _, p := range strings.Fields(`alignment-baseline baseline-shift clip clip-path clip-rule color color-interpolation
color-interpolation-filters color-rendering cursor direction display dominant-baseline fill fill-opacity fill-rule
filter flood-color flood-opacity font font-family font-kerning font-size font-size-adjust font-stretch font-style
font-variant font-variant-caps font-variant-east-asian font-variant-ligatures font-variant-numeric font-variant-position
font-weight font-feature-settings font-variation-settings glyph-orientation-horizontal glyph-orientation-vertical image-rendering
isolation kerning letter-spacing lighting-color marker marker-end marker-mid marker-start mask mask-type mix-blend-mode opacity
overflow paint-order pointer-events shape-rendering stop-color stop-opacity stroke stroke-dasharray stroke-dashoffset
stroke-linecap stroke-linejoin stroke-miterlimit stroke-opacity stroke-width text-anchor text-decoration text-overflow
text-rendering transform transform-box transform-origin unicode-bidi vector-effect visibility white-space word-spacing
writing-mode text-orientation line-height background-color
mask-image mask-mode mask-composite mask-size mask-position mask-repeat mask-origin mask-clip`) {
		m[p] = true
	}
	return m
}()

// applyDecl sets one declaration on an element. The marker shorthand expands
// to its three longhands.
func applyDecl(n *node, d cssDecl) {
	if cssGeometryProp(n, d.name) {
		applyGeometryDecl(n, d)
		return
	}
	switch d.name {
	case "translate", "rotate", "scale":
		// Stored apart from the attributes of the same name: rotate is also a
		// text attribute, and these three are CSS properties only.
		n.set("css-"+d.name, d.value)
		return
	}
	if !cssProps[d.name] {
		return
	}
	if d.name == "marker" {
		n.set("marker-start", d.value)
		n.set("marker-mid", d.value)
		n.set("marker-end", d.value)
		return
	}
	if d.name == "font" {
		expandFontShorthand(n, d.value)
		return
	}
	n.set(d.name, d.value)
}

// cascade folds every style element and style attribute into the elements'
// attributes.
func applyStyles(root *node, lim *Limits) error {
	bud := &cssBudget{lim: lim}
	sh := &cssSheet{}
	// Collect sheets in document order and strip the style elements' content.
	var all []*node
	stack := []*node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.isText() {
			continue
		}
		all = append(all, n)
		for i := len(n.kids) - 1; i >= 0; i-- {
			stack = append(stack, n.kids[i])
		}
	}
	for _, n := range all {
		if n.ns == nsSVG && n.name == "style" {
			if t, ok := n.get("type"); ok && t != "" && asciiLower(strings.TrimSpace(t)) != "text/css" {
				continue
			}
			if err := sh.parseSheet(n.textContent(), bud); err != nil {
				return err
			}
		}
	}
	sh.index()
	for _, n := range all {
		if n.ns != nsSVG {
			continue
		}
		// isolation and mix-blend-mode are CSS properties only: as XML
		// attributes they are not presentation attributes (Compositing 1
		// section 3.2) and are dropped before the cascade adds the real ones.
		n.del("isolation")
		n.del("mix-blend-mode")
		// The mask layer properties are CSS properties only too.
		for _, p := range []string{"mask-image", "mask-mode", "mask-composite", "mask-size", "mask-position", "mask-repeat", "mask-origin", "mask-clip"} {
			n.del(p)
		}
		// font-kerning is a CSS property only, not a presentation attribute.
		n.del("font-kerning")
		var cands []*cssRule
		if len(sh.rules) > 0 {
			cands = append(cands, sh.any...)
			if v, ok := n.get("id"); ok {
				cands = append(cands, sh.byID[v]...)
			}
			if v, ok := n.get("class"); ok {
				for _, c := range strings.Fields(v) {
					cands = append(cands, sh.byClass[c]...)
				}
			}
			cands = append(cands, sh.byType[n.name]...)
		}
		var matched []*cssRule
		seen := map[*cssRule]bool{}
		for _, r := range cands {
			if seen[r] {
				continue
			}
			seen[r] = true
			ok, err := sh.matchComplex(r.sel, len(r.sel)-1, n, bud)
			if err != nil {
				return err
			}
			if ok {
				matched = append(matched, r)
			}
		}
		sortRules(matched)
		var styleDecls []cssDecl
		if st, ok := n.get("style"); ok {
			if err := bud.addBytes(utf8.RuneCountInString(st)); err != nil {
				return err
			}
			styleDecls = parseDecls(stripCSSComments(st))
			n.del("style")
		}
		for _, r := range matched {
			for _, d := range r.decls {
				if !d.important {
					applyDecl(n, d)
				}
			}
		}
		for _, d := range styleDecls {
			if !d.important {
				applyDecl(n, d)
			}
		}
		for _, r := range matched {
			for _, d := range r.decls {
				if d.important {
					applyDecl(n, d)
				}
			}
		}
		for _, d := range styleDecls {
			if d.important {
				applyDecl(n, d)
			}
		}
	}
	return nil
}

func sortRules(rs []*cssRule) {
	slices.SortStableFunc(rs, func(a, b *cssRule) int {
		if ruleLess(a, b) {
			return -1
		}
		if ruleLess(b, a) {
			return 1
		}
		return 0
	})
}

func ruleLess(a, b *cssRule) bool {
	for i := 0; i < 3; i++ {
		if a.spec[i] != b.spec[i] {
			return a.spec[i] < b.spec[i]
		}
	}
	return a.order < b.order
}

// cssGeometryProps lists, per property, the elements it applies to as a
// property (SVG 2 chapter 7, Geometry Properties). width and height are CSS
// properties of rect, image and the outermost svg only; nested svg, use and
// symbol take them as attributes alone.
var cssGeometryProps = map[string]string{
	"width": "rect image", "height": "rect image", "x": "rect image svg", "y": "rect image svg",
	"rx": "rect ellipse", "ry": "rect ellipse", "r": "circle", "cx": "circle ellipse", "cy": "circle ellipse",
}

// cssGeometryProp reports whether name is a geometry property of element n.
func cssGeometryProp(n *node, name string) bool {
	applies, ok := cssGeometryProps[name]
	if !ok {
		return false
	}
	if n.name == "svg" && (name == "width" || name == "height") {
		return n.parent == nil
	}
	for _, e := range strings.Fields(applies) {
		if e == n.name {
			return true
		}
	}
	return false
}

// applyGeometryDecl sets a geometry property from CSS. The value is a CSS
// <length-percentage> (a unitless number is only valid as 0) or auto, which
// removes the attribute so the element's own default applies: a rect's width
// and height are 0, an image keeps its natural size, the outermost svg fills
// its container. An author declaration replaces the presentation attribute of
// the same name (CSS Cascade 4 section 6: a presentation attribute is an
// author-level hint of specificity 0). A value that does not parse, or a
// negative width, height, r, rx or ry, is an invalid declaration: it is
// dropped and the attribute stays.
func applyGeometryDecl(n *node, d cssDecl) {
	v := strings.TrimSpace(d.value)
	if asciiLower(v) == "auto" {
		n.del(d.name)
		return
	}
	l, ok := parseLength(v)
	if !ok {
		return
	}
	if l.unit == unitNone && l.v != 0 && !endsWithUnit(v) {
		return
	}
	if l.v < 0 && d.name != "x" && d.name != "y" && d.name != "cx" && d.name != "cy" {
		return
	}
	n.set(d.name, v)
}

// endsWithUnit reports whether a length value ends in a unit rather than a digit.
func endsWithUnit(v string) bool {
	if v == "" {
		return false
	}
	c := v[len(v)-1]
	return !(c >= '0' && c <= '9') && c != '.'
}
