package psd

import (
	"encoding/binary"
	"errors"
	"math"
	"unicode/utf16"
)

// A descriptor is Photoshop's key/value tree (the specification's
// "Descriptor structure"). Parsing keeps the encoded bytes of every value, so
// a reader can write untouched items back byte for byte.

var errDescLimit = errors.New("psd: descriptor beyond the limits")
var errDescBad = errors.New("psd: malformed descriptor")

// dnode is one descriptor value.
type dnode struct {
	typ          string // the OSType: "Objc", "VlLs", "doub", "UntF", "TEXT", "enum", "long", "comp", "bool", ...
	unit         string // UntF unit, such as "#Prc"
	f            float64
	i            int64
	b            bool
	s            string // TEXT value
	enumT, enumV string
	class, name  string // Objc class id and display name
	items        []ditem
	list         []*dnode
	raw          []byte // the value's encoded bytes (nil for nodes built in memory)
}

type ditem struct {
	key string
	val *dnode
}

func (n *dnode) get(key string) *dnode {
	if n == nil {
		return nil
	}
	for _, it := range n.items {
		if it.key == key {
			return it.val
		}
	}
	return nil
}

// num returns a numeric value of any numeric type; ok is false for others.
func (n *dnode) num() (float64, bool) {
	if n == nil {
		return 0, false
	}
	switch n.typ {
	case "doub", "UntF":
		return n.f, !math.IsNaN(n.f)
	case "long", "comp":
		return float64(n.i), true
	}
	return 0, false
}

func (n *dnode) numOr(def float64) float64 {
	if v, ok := n.num(); ok {
		return v
	}
	return def
}

func (n *dnode) boolOr(def bool) bool {
	if n != nil && n.typ == "bool" {
		return n.b
	}
	return def
}

// dparser parses with an explicit stack.
type dparser struct {
	r        *reader
	maxDepth int
	maxItems int
	items    int
}

type dframe struct {
	node   *dnode
	left   int
	start  int
	isList bool
}

func (p *dparser) unicode() string {
	n := int64(p.r.u32())
	if n > int64(p.r.left())/2 {
		p.r.fail()
		return ""
	}
	b := p.r.take(n * 2)
	u := make([]uint16, n)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b[i*2:])
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u))
}

// idString reads the "length 0 means four characters" string form.
func (p *dparser) idString() string {
	n := int64(p.r.u32())
	if n == 0 {
		n = 4
	}
	return string(p.r.take(n))
}

func (p *dparser) count() int {
	n := p.r.u32()
	p.items += int(min(n, math.MaxInt32))
	if int64(n) > int64(p.r.left()) || p.items > p.maxItems {
		if int64(n) > int64(p.r.left()) {
			p.r.fail()
			return 0
		}
		p.r.err = errDescLimit
		return 0
	}
	return int(n)
}

// header reads an Objc header (name, class, item count) into a node.
func (p *dparser) header(n *dnode) int {
	n.name = p.unicode()
	n.class = p.idString()
	return p.count()
}

// parseDescriptor parses the descriptor at the start of d (after any version
// prefix the caller skipped) and returns it with the bytes it used.
func parseDescriptor(d []byte, maxDepth, maxItems int) (*dnode, int, error) {
	p := &dparser{r: &reader{d: d}, maxDepth: maxDepth, maxItems: maxItems}
	root := &dnode{typ: "Objc"}
	n := p.header(root)
	if p.r.err != nil {
		return nil, 0, p.fail()
	}
	stack := []dframe{{node: root, left: n, start: 0}}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.left == 0 {
			top.node.raw = d[top.start:p.r.p]
			stack = stack[:len(stack)-1]
			continue
		}
		top.left--
		var key string
		if !top.isList {
			key = p.idString()
		}
		typ := string(p.r.take(4))
		if p.r.err != nil {
			return nil, 0, p.fail()
		}
		child := &dnode{typ: typ}
		start := p.r.p
		var push bool
		switch typ {
		case "Objc", "GlbO":
			child.typ = "Objc"
			n := p.header(child)
			push = true
			if len(stack) >= p.maxDepth {
				return nil, 0, errDescLimit
			}
			stack = append(stack, dframe{node: child, left: n, start: start})
			top = &stack[len(stack)-2]
		case "VlLs":
			n := p.count()
			push = true
			if len(stack) >= p.maxDepth {
				return nil, 0, errDescLimit
			}
			stack = append(stack, dframe{node: child, left: n, start: start, isList: true})
			top = &stack[len(stack)-2]
		default:
			if !p.scalar(child) {
				return nil, 0, p.fail()
			}
			child.raw = d[start:p.r.p]
		}
		if p.r.err != nil {
			return nil, 0, p.fail()
		}
		if top.isList {
			top.node.list = append(top.node.list, child)
		} else {
			top.node.items = append(top.node.items, ditem{key, child})
		}
		_ = push
	}
	return root, p.r.p, nil
}

func (p *dparser) fail() error {
	if errors.Is(p.r.err, errDescLimit) {
		return errDescLimit
	}
	return errDescBad
}

// scalar reads a value that holds no other descriptors.
func (p *dparser) scalar(n *dnode) bool {
	r := p.r
	switch n.typ {
	case "doub":
		n.f = r.f64()
	case "UntF":
		n.unit = string(r.take(4))
		n.f = r.f64()
	case "TEXT":
		n.s = p.unicode()
	case "enum":
		n.enumT = p.idString()
		n.enumV = p.idString()
	case "long":
		n.i = int64(r.i32())
	case "comp":
		n.i = int64(r.u64())
	case "bool":
		n.b = r.u8() != 0
	case "type", "GlbC":
		n.name = p.unicode()
		n.class = p.idString()
	case "alis", "tdta":
		r.take(int64(r.u32()))
	case "obj ":
		cnt := p.count()
		for i := 0; i < cnt && r.err == nil; i++ {
			switch string(r.take(4)) {
			case "prop":
				p.unicode()
				p.idString()
				p.idString()
			case "Clss":
				p.unicode()
				p.idString()
			case "Enmr":
				p.unicode()
				p.idString()
				p.idString()
				p.idString()
			case "rele":
				p.unicode()
				p.idString()
				r.u32()
			case "Idnt", "indx":
				r.u32()
			case "name":
				p.unicode()
				p.idString()
				p.unicode()
			default:
				return false
			}
		}
	default:
		return false
	}
	return r.err == nil
}

// ---- writing

type dwriter struct{ b []byte }

func (w *dwriter) u32(v uint32) { w.b = binary.BigEndian.AppendUint32(w.b, v) }
func (w *dwriter) unicode(s string) {
	u := utf16.Encode([]rune(s))
	w.u32(uint32(len(u) + 1))
	for _, c := range u {
		w.b = binary.BigEndian.AppendUint16(w.b, c)
	}
	w.b = append(w.b, 0, 0)
}
func (w *dwriter) id(s string) {
	if len(s) == 4 {
		w.u32(0)
	} else {
		w.u32(uint32(len(s)))
	}
	w.b = append(w.b, s...)
}

// encode writes a node's value bytes; parsed nodes keep their original bytes.
func (n *dnode) encode(w *dwriter) {
	if n.raw != nil {
		w.b = append(w.b, n.raw...)
		return
	}
	switch n.typ {
	case "Objc":
		w.unicode(n.name)
		w.id(n.class)
		w.u32(uint32(len(n.items)))
		for _, it := range n.items {
			w.id(it.key)
			w.b = append(w.b, it.val.typ...)
			it.val.encode(w)
		}
	case "VlLs":
		w.u32(uint32(len(n.list)))
		for _, it := range n.list {
			w.b = append(w.b, it.typ...)
			it.encode(w)
		}
	case "doub":
		w.b = binary.BigEndian.AppendUint64(w.b, math.Float64bits(n.f))
	case "UntF":
		w.b = append(w.b, n.unit...)
		w.b = binary.BigEndian.AppendUint64(w.b, math.Float64bits(n.f))
	case "TEXT":
		w.unicode(n.s)
	case "enum":
		w.id(n.enumT)
		w.id(n.enumV)
	case "long":
		w.u32(uint32(int32(n.i)))
	case "bool":
		if n.b {
			w.b = append(w.b, 1)
		} else {
			w.b = append(w.b, 0)
		}
	}
}

// Constructors for values built in memory.
func dObjc(class string, kv ...any) *dnode {
	n := &dnode{typ: "Objc", class: class}
	for i := 0; i+1 < len(kv); i += 2 {
		n.items = append(n.items, ditem{kv[i].(string), kv[i+1].(*dnode)})
	}
	return n
}
func dDoub(v float64) *dnode              { return &dnode{typ: "doub", f: v} }
func dUnit(unit string, v float64) *dnode { return &dnode{typ: "UntF", unit: unit, f: v} }
func dBool(v bool) *dnode                 { return &dnode{typ: "bool", b: v} }
func dLong(v int64) *dnode                { return &dnode{typ: "long", i: v} }
func dText(s string) *dnode               { return &dnode{typ: "TEXT", s: s} }
func dEnum(t, v string) *dnode            { return &dnode{typ: "enum", enumT: t, enumV: v} }
func dList(items ...*dnode) *dnode        { return &dnode{typ: "VlLs", list: items} }

// enum returns the value of an enumerated item; a missing item has none.
func (n *dnode) enum() string {
	if n == nil {
		return ""
	}
	return n.enumV
}

// str returns the value of a text item; a missing item has none.
func (n *dnode) str() string {
	if n == nil {
		return ""
	}
	return n.s
}
