package svg

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/oneimage/internal/geom"
)

// This file is the document reader: a strict XML 1.0 + Namespaces parser
// written for SVG. It cannot be configured unsafely: any DOCTYPE is refused,
// no entity except the five predefined ones and numeric character references
// is honoured, and every bound is checked as the parser goes. It keeps an
// explicit element stack, so nesting never grows the call stack.

const (
	nsSVG   = "http://www.w3.org/2000/svg"
	nsXLink = "http://www.w3.org/1999/xlink"
	nsXML   = "http://www.w3.org/XML/1998/namespace"
)

// attr is one attribute: a name and its normalised value. Attributes in the
// SVG namespace's own (empty) namespace keep their plain name; xlink and xml
// attributes are named "xlink:href", "xml:space" and so on; attributes of any
// other namespace are dropped.
type attr struct{ name, value string }

// node is an element or a run of character data.
type node struct {
	name   string // local name; empty for text
	ns     string
	attrs  []attr
	kids   []*node
	text   string
	parent *node
	geo    *geom.Path // path, polyline and polygon geometry, read once at parse time
	segs   int        // path segments, or polyline and polygon points, read at parse time
}

func (n *node) isText() bool { return n.name == "" }

func (n *node) get(name string) (string, bool) {
	for i := range n.attrs {
		if n.attrs[i].name == name {
			return n.attrs[i].value, true
		}
	}
	return "", false
}

func (n *node) set(name, value string) {
	for i := range n.attrs {
		if n.attrs[i].name == name {
			n.attrs[i].value = value
			return
		}
	}
	n.attrs = append(n.attrs, attr{name, value})
}

func (n *node) del(name string) {
	for i := range n.attrs {
		if n.attrs[i].name == name {
			n.attrs = append(n.attrs[:i], n.attrs[i+1:]...)
			return
		}
	}
}

// textContent concatenates the character data below n in document order.
func (n *node) textContent() string {
	var sb strings.Builder
	var walk func(*node, int)
	walk = func(m *node, depth int) {
		if depth > 64 {
			return
		}
		for _, k := range m.kids {
			if k.isText() {
				sb.WriteString(k.text)
			} else {
				walk(k, depth+1)
			}
		}
	}
	walk(n, 0)
	return sb.String()
}

// decodeText converts the document bytes to UTF-8 following XML 1.0
// appendix F: a byte-order mark or the first bytes name UTF-16, otherwise the
// XML declaration's encoding names UTF-8, ASCII or ISO-8859-1.
func decodeText(b []byte) (string, error) {
	switch {
	case len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF:
		b = b[3:]
	case len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE:
		return utf16Text(b[2:], false)
	case len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF:
		return utf16Text(b[2:], true)
	case len(b) >= 4 && b[0] == '<' && b[1] == 0 && b[2] == '?' && b[3] == 0:
		return utf16Text(b, false)
	case len(b) >= 4 && b[0] == 0 && b[1] == '<' && b[2] == 0 && b[3] == '?':
		return utf16Text(b, true)
	}
	if len(b) > 5 && string(b[:5]) == "<?xml" {
		end := 0
		for end < len(b) && end < 512 && b[end] != '>' {
			end++
		}
		decl := string(b[:end])
		if i := strings.Index(decl, "encoding"); i >= 0 {
			rest := decl[i+8:]
			rest = strings.TrimLeft(rest, " \t\r\n=")
			if len(rest) > 1 && (rest[0] == '"' || rest[0] == '\'') {
				if j := strings.IndexByte(rest[1:], rest[0]); j >= 0 {
					switch asciiLower(rest[1 : 1+j]) {
					case "iso-8859-1", "latin1", "latin-1", "iso_8859-1", "l1":
						rs := make([]rune, len(b))
						for k, c := range b {
							rs[k] = rune(c)
						}
						return string(rs), nil
					}
				}
			}
		}
	}
	if !utf8.Valid(b) {
		return "", errFormat("the document is not valid UTF-8")
	}
	return string(b), nil
}

func utf16Text(b []byte, be bool) (string, error) {
	if len(b)%2 != 0 {
		return "", errFormat("odd number of bytes in a UTF-16 document")
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		if be {
			u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		} else {
			u[i] = uint16(b[2*i+1])<<8 | uint16(b[2*i])
		}
	}
	return string(utf16.Decode(u)), nil
}

type xmlParser struct {
	s    string
	i    int
	lim  *Limits
	elem int
}

type nsBinding struct{ prefix, uri string }

func isNameStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == ':' || c >= 0x80
}
func isNameChar(c byte) bool {
	return isNameStart(c) || c >= '0' && c <= '9' || c == '-' || c == '.'
}
func isXMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func (p *xmlParser) skipSpace() {
	for p.i < len(p.s) && isXMLSpace(p.s[p.i]) {
		p.i++
	}
}

func (p *xmlParser) name() (string, error) {
	st := p.i
	if p.i >= len(p.s) || !isNameStart(p.s[p.i]) {
		return "", errFormat("expected a name at byte %d", p.i)
	}
	for p.i < len(p.s) && isNameChar(p.s[p.i]) {
		p.i++
		if p.i-st > p.lim.MaxNameLength*4+8 {
			break // measured in characters below; this only stops runaway scans
		}
	}
	nm := p.s[st:p.i]
	if utf8.RuneCountInString(nm) > p.lim.MaxNameLength {
		return "", errLimit("name length", int64(utf8.RuneCountInString(nm)), int64(p.lim.MaxNameLength))
	}
	return nm, nil
}

// parseXML reads a whole document into a tree of elements.
func parseXML(data []byte, lim *Limits) (*node, error) {
	s, err := decodeText(data)
	if err != nil {
		return nil, err
	}
	p := &xmlParser{s: s, lim: lim}
	return p.parse()
}

func (p *xmlParser) parse() (*node, error) {
	var root, cur *node
	type frame struct {
		qname string
		nsLen int
	}
	var stack []frame
	var scope []nsBinding
	// The XML declaration is only allowed first.
	if strings.HasPrefix(p.s, "\ufeff") {
		p.i += 3
	}
	if strings.HasPrefix(p.s[p.i:], "<?xml") && p.i+5 < len(p.s) && isXMLSpace(p.s[p.i+5]) {
		e := strings.Index(p.s[p.i:], "?>")
		if e < 0 {
			return nil, errFormat("unterminated XML declaration")
		}
		p.i += e + 2
	}
	for p.i < len(p.s) {
		if p.s[p.i] != '<' {
			// Character data.
			st := p.i
			for p.i < len(p.s) && p.s[p.i] != '<' {
				p.i++
			}
			raw := p.s[st:p.i]
			if cur == nil {
				if strings.TrimFunc(raw, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }) != "" {
					return nil, errFormat("character data outside the root element")
				}
				continue
			}
			t, err := unescapeXML(raw, false)
			if err != nil {
				return nil, err
			}
			p.addText(cur, t)
			continue
		}
		rest := p.s[p.i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			e := strings.Index(rest[4:], "-->")
			if e < 0 {
				return nil, errFormat("unterminated comment")
			}
			p.i += 4 + e + 3
		case strings.HasPrefix(rest, "<![CDATA["):
			if cur == nil {
				return nil, errFormat("CDATA outside the root element")
			}
			e := strings.Index(rest[9:], "]]>")
			if e < 0 {
				return nil, errFormat("unterminated CDATA section")
			}
			p.addText(cur, rest[9:9+e])
			p.i += 9 + e + 3
		case strings.HasPrefix(rest, "<!"):
			return nil, errFormat("a DOCTYPE or markup declaration is not allowed")
		case strings.HasPrefix(rest, "<?"):
			e := strings.Index(rest[2:], "?>")
			if e < 0 {
				return nil, errFormat("unterminated processing instruction")
			}
			p.i += 2 + e + 2
		case strings.HasPrefix(rest, "</"):
			p.i += 2
			nm, err := p.name()
			if err != nil {
				return nil, err
			}
			p.skipSpace()
			if p.i >= len(p.s) || p.s[p.i] != '>' {
				return nil, errFormat("malformed end tag")
			}
			p.i++
			if len(stack) == 0 || stack[len(stack)-1].qname != nm {
				return nil, errFormat("end tag </%s> does not match", nm)
			}
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			scope = scope[:f.nsLen]
			cur = cur.parent
		default:
			if root != nil && cur == nil {
				return nil, errFormat("more than one root element")
			}
			p.i++
			qn, err := p.name()
			if err != nil {
				return nil, err
			}
			p.elem++
			if p.elem > p.lim.MaxElements {
				return nil, errLimit("elements", int64(p.elem), int64(p.lim.MaxElements))
			}
			if len(stack)+1 > p.lim.MaxDepth {
				return nil, errLimit("element depth", int64(len(stack)+1), int64(p.lim.MaxDepth))
			}
			type rawAttr struct{ q, v string }
			var raws []rawAttr
			selfClose := false
			for {
				hadSpace := p.i < len(p.s) && isXMLSpace(p.s[p.i])
				p.skipSpace()
				if p.i >= len(p.s) {
					return nil, errFormat("unterminated start tag")
				}
				c := p.s[p.i]
				if c == '>' {
					p.i++
					break
				}
				if c == '/' {
					if p.i+1 < len(p.s) && p.s[p.i+1] == '>' {
						p.i += 2
						selfClose = true
						break
					}
					return nil, errFormat("malformed start tag")
				}
				if !hadSpace {
					return nil, errFormat("attributes need a space before them")
				}
				an, err := p.name()
				if err != nil {
					return nil, err
				}
				p.skipSpace()
				if p.i >= len(p.s) || p.s[p.i] != '=' {
					return nil, errFormat("attribute %s has no value", an)
				}
				p.i++
				p.skipSpace()
				if p.i >= len(p.s) || (p.s[p.i] != '"' && p.s[p.i] != '\'') {
					return nil, errFormat("attribute %s value is not quoted", an)
				}
				q := p.s[p.i]
				p.i++
				e := strings.IndexByte(p.s[p.i:], q)
				if e < 0 {
					return nil, errFormat("unterminated attribute value")
				}
				val := p.s[p.i : p.i+e]
				p.i += e + 1
				if strings.IndexByte(val, '<') >= 0 {
					return nil, errFormat("'<' in an attribute value")
				}
				if len(raws)+1 > p.lim.MaxAttributesPerElement {
					return nil, errLimit("attributes per element", int64(len(raws)+1), int64(p.lim.MaxAttributesPerElement))
				}
				for _, r := range raws {
					if r.q == an {
						return nil, errFormat("duplicate attribute %s", an)
					}
				}
				v, err := unescapeXML(val, true)
				if err != nil {
					return nil, err
				}
				raws = append(raws, rawAttr{an, v})
			}
			nsLen := len(scope)
			for _, r := range raws {
				switch {
				case r.q == "xmlns":
					scope = append(scope, nsBinding{"", r.v})
				case strings.HasPrefix(r.q, "xmlns:"):
					scope = append(scope, nsBinding{r.q[6:], r.v})
				}
			}
			if len(scope) > p.lim.MaxNamespaceBindings {
				return nil, errLimit("namespace declarations", int64(len(scope)), int64(p.lim.MaxNamespaceBindings))
			}
			lookup := func(prefix string) (string, bool) {
				for k := len(scope) - 1; k >= 0; k-- {
					if scope[k].prefix == prefix {
						return scope[k].uri, true
					}
				}
				if prefix == "xml" {
					return nsXML, true
				}
				return "", prefix == ""
			}
			n := &node{parent: cur}
			pre, loc := splitQName(qn)
			uri, ok := lookup(pre)
			if !ok {
				return nil, errFormat("undeclared namespace prefix %q", pre)
			}
			n.name, n.ns = loc, uri
			for _, r := range raws {
				if r.q == "xmlns" || strings.HasPrefix(r.q, "xmlns:") {
					continue
				}
				apre, aloc := splitQName(r.q)
				if apre == "" {
					n.attrs = append(n.attrs, attr{aloc, r.v})
					continue
				}
				auri, ok := lookup(apre)
				if !ok {
					return nil, errFormat("undeclared namespace prefix %q", apre)
				}
				switch auri {
				case nsXLink:
					n.attrs = append(n.attrs, attr{"xlink:" + aloc, r.v})
				case nsXML:
					n.attrs = append(n.attrs, attr{"xml:" + aloc, r.v})
				case nsSVG:
					n.attrs = append(n.attrs, attr{aloc, r.v})
				}
			}
			if cur != nil {
				cur.kids = append(cur.kids, n)
			} else {
				root = n
			}
			if selfClose {
				scope = scope[:nsLen]
			} else {
				stack = append(stack, frame{qn, nsLen})
				cur = n
			}
		}
	}
	if len(stack) != 0 {
		return nil, errFormat("unclosed element <%s>", stack[len(stack)-1].qname)
	}
	if root == nil {
		return nil, errFormat("no root element")
	}
	return root, nil
}

func splitQName(q string) (prefix, local string) {
	if i := strings.IndexByte(q, ':'); i > 0 && i < len(q)-1 {
		return q[:i], q[i+1:]
	}
	return "", q
}

func (p *xmlParser) addText(cur *node, t string) {
	if t == "" {
		return
	}
	if k := len(cur.kids); k > 0 && cur.kids[k-1].isText() {
		cur.kids[k-1].text += t
		return
	}
	cur.kids = append(cur.kids, &node{text: t, parent: cur})
}

// unescapeXML resolves the five predefined entities and numeric character
// references. In an attribute value, tabs and line breaks become spaces
// (XML 1.0 section 3.3.3) and line endings are normalised in text (2.11).
func unescapeXML(s string, attrVal bool) (string, error) {
	if strings.IndexByte(s, '&') < 0 && strings.IndexByte(s, '\r') < 0 && (!attrVal || !strings.ContainsAny(s, "\t\n")) {
		return s, nil
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			if attrVal {
				sb.WriteByte(' ')
			} else {
				sb.WriteByte('\n')
			}
		case attrVal && (c == '\t' || c == '\n'):
			sb.WriteByte(' ')
		case c == '&':
			e := strings.IndexByte(s[i:], ';')
			if e < 0 || e > 12 {
				return "", errFormat("malformed entity reference")
			}
			ref := s[i+1 : i+e]
			i += e
			switch ref {
			case "lt":
				sb.WriteByte('<')
			case "gt":
				sb.WriteByte('>')
			case "amp":
				sb.WriteByte('&')
			case "quot":
				sb.WriteByte('"')
			case "apos":
				sb.WriteByte('\'')
			default:
				if len(ref) < 2 || ref[0] != '#' {
					return "", errFormat("undefined entity &%s;", ref)
				}
				var v uint32
				digits := ref[1:]
				base := uint32(10)
				if digits[0] == 'x' {
					base, digits = 16, digits[1:]
				}
				if digits == "" {
					return "", errFormat("malformed character reference")
				}
				for k := 0; k < len(digits); k++ {
					d := digits[k]
					var x uint32
					switch {
					case d >= '0' && d <= '9':
						x = uint32(d - '0')
					case base == 16 && d >= 'a' && d <= 'f':
						x = uint32(d-'a') + 10
					case base == 16 && d >= 'A' && d <= 'F':
						x = uint32(d-'A') + 10
					default:
						return "", errFormat("malformed character reference")
					}
					v = v*base + x
					if v > 0x10FFFF {
						return "", errFormat("character reference out of range")
					}
				}
				if v == 0 || (v >= 0xD800 && v <= 0xDFFF) || (v < 0x20 && v != '\t' && v != '\n' && v != '\r') || v == 0xFFFE || v == 0xFFFF {
					return "", errFormat("character reference to a forbidden character")
				}
				sb.WriteRune(rune(v))
			}
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String(), nil
}

// asciiLower folds ASCII upper case only, as CSS and SVG keywords require.
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func asciiEqualFold(a, b string) bool { return len(a) == len(b) && asciiLower(a) == asciiLower(b) }
