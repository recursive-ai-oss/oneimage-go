package icc

import "math"

// curve kinds
const (
	curveIdentity = iota
	curveGamma
	curveTable
	curvePara
)

// Curve is a one-dimensional transfer function from 0..1 to 0..1: the
// 'curv' and 'para' types of ICC.1 clauses 10.6 and 10.18. Inputs outside
// 0..1 are clamped and results are clamped to 0..1.
type Curve struct {
	kind  uint8
	ptype uint8
	p     [7]float64 // g a b c d e f
	tab   []float32  // normalised table entries
	mono  bool       // table is non-decreasing
}

// IdentityCurve returns the curve y = x.
func IdentityCurve() *Curve { return &Curve{kind: curveIdentity} }

// GammaCurve returns y = x^g.
func GammaCurve(g float64) *Curve {
	return &Curve{kind: curvePara, ptype: 0, p: [7]float64{g}}
}

// ParaCurve returns a parametric curve of the given function type (0 to 4)
// with parameters g, a, b, c, d, e, f (those a type does not use are ignored).
func ParaCurve(ptype int, params ...float64) *Curve {
	c := &Curve{kind: curvePara, ptype: uint8(ptype)}
	copy(c.p[:], params)
	return c
}

// TableCurve returns a curve sampled at len(t) equally spaced points.
func TableCurve(t []float64) *Curve {
	c := &Curve{kind: curveTable, tab: make([]float32, len(t))}
	for i, v := range t {
		c.tab[i] = float32(clamp01(v))
	}
	c.finish()
	return c
}

func (c *Curve) finish() {
	if c.kind == curveTable {
		c.mono = true
		for i := 1; i < len(c.tab); i++ {
			if c.tab[i] < c.tab[i-1] {
				c.mono = false
				break
			}
		}
	}
}

// IsLinear reports whether the curve is the identity (to the precision of its
// storage: tables within 1/65535 of y = x).
func (c *Curve) IsLinear() bool {
	switch c.kind {
	case curveIdentity:
		return true
	case curvePara:
		switch c.ptype {
		case 0:
			return c.p[0] == 1
		case 1:
			return c.p[0] == 1 && c.p[1] == 1 && c.p[2] == 0
		case 2:
			return c.p[0] == 1 && c.p[1] == 1 && c.p[2] == 0 && c.p[3] == 0
		case 3:
			return c.p[0] == 1 && c.p[1] == 1 && c.p[2] == 0
		case 4:
			return c.p[0] == 1 && c.p[1] == 1 && c.p[2] == 0 && c.p[4] == 0 && c.p[5] == 0
		}
		return false
	case curveTable:
		n := len(c.tab)
		if n < 2 {
			return false
		}
		for i, v := range c.tab {
			if math.Abs(float64(v)-float64(i)/float64(n-1)) > 1.5/65535 {
				return false
			}
		}
		return true
	}
	return false
}

// Eval evaluates the curve.
func (c *Curve) Eval(x float64) float64 { return c.eval(x, true) }

// EvalExt evaluates a curve inside a table pipeline: parametric and gamma
// curves are not limited to 0..1 on either side (a type 4 curve with an
// offset can leave the range, and the stages after it see that), as the
// ICC.1 pipeline arithmetic leaves them. Table curves still clamp their input.
func (c *Curve) EvalExt(x float64) float64 { return c.eval(x, false) }

func (c *Curve) eval(x float64, clamp bool) float64 {
	if clamp || c.kind != curvePara {
		if !(x > 0) {
			x = 0
		} else if x > 1 {
			x = 1
		}
	} else if x != x {
		x = 0
	}
	switch c.kind {
	case curveIdentity:
		return x
	case curveTable:
		n := len(c.tab)
		if n == 0 {
			return x
		}
		if n == 1 {
			return float64(c.tab[0])
		}
		pos := x * float64(n-1)
		i := int(pos)
		if i >= n-1 {
			return float64(c.tab[n-1])
		}
		f := pos - float64(i)
		a := float64(c.tab[i])
		return a + (float64(c.tab[i+1])-a)*f
	}
	g, a, b, cc, d, e, f := c.p[0], c.p[1], c.p[2], c.p[3], c.p[4], c.p[5], c.p[6]
	var y float64
	switch c.ptype {
	case 0:
		y = powPos(x, g)
	case 1:
		if a != 0 && x >= -b/a {
			y = powPos(a*x+b, g)
		}
	case 2:
		if a != 0 && x >= -b/a {
			y = powPos(a*x+b, g) + cc
		} else {
			y = cc
		}
	case 3:
		if x >= d {
			y = powPos(a*x+b, g)
		} else {
			y = cc * x
		}
	default:
		if x >= d {
			y = powPos(a*x+b, g) + e
		} else {
			y = cc*x + f
		}
	}
	if clamp {
		return clamp01(y)
	}
	return y
}

func powPos(base, g float64) float64 {
	if base <= 0 {
		return 0
	}
	return math.Pow(base, g)
}

// Inverse returns x in 0..1 with Eval(x) = y, for the non-decreasing curves
// profiles hold. It is closed-form for gamma and parametric curves and a
// binary search over the table for table curves.
func (c *Curve) Inverse(y float64) float64 {
	y = clamp01(y)
	switch c.kind {
	case curveIdentity:
		return y
	case curveTable:
		return c.tableInverse(y)
	}
	g, a, b, cc, d, e, f := c.p[0], c.p[1], c.p[2], c.p[3], c.p[4], c.p[5], c.p[6]
	ok := g > 0 && !math.IsInf(g, 0)
	switch c.ptype {
	case 0:
		if ok {
			return clamp01(math.Pow(y, 1/g))
		}
	case 1:
		if ok && a > 0 {
			return clamp01((math.Pow(y, 1/g) - b) / a)
		}
	case 2:
		if ok && a > 0 {
			if y <= cc {
				return clamp01(-b / a)
			}
			return clamp01((math.Pow(y-cc, 1/g) - b) / a)
		}
	case 3:
		if ok && a > 0 && cc > 0 {
			if y < cc*d {
				return clamp01(y / cc)
			}
			return clamp01((math.Pow(y, 1/g) - b) / a)
		}
	case 4:
		if ok && a > 0 && cc > 0 {
			if y < cc*d+f {
				return clamp01((y - f) / cc)
			}
			return clamp01((math.Pow(math.Max(y-e, 0), 1/g) - b) / a)
		}
	}
	return c.bisect(y)
}

func (c *Curve) bisect(y float64) float64 {
	lo, hi := 0.0, 1.0
	if y <= c.Eval(0) {
		return 0
	}
	if y >= c.Eval(1) {
		return 1
	}
	for i := 0; i < 60; i++ {
		mid := (lo + hi) / 2
		if c.Eval(mid) < y {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

func (c *Curve) tableInverse(y float64) float64 {
	n := len(c.tab)
	if n < 2 {
		return y
	}
	if !c.mono {
		return c.bisect(y)
	}
	if y <= float64(c.tab[0]) {
		return 0
	}
	if y >= float64(c.tab[n-1]) {
		return 1
	}
	// First index whose value reaches y.
	lo, hi := 0, n-1
	for lo < hi {
		m := (lo + hi) / 2
		if float64(c.tab[m]) < y {
			lo = m + 1
		} else {
			hi = m
		}
	}
	i := lo
	a, b := float64(c.tab[i-1]), float64(c.tab[i])
	t := 0.0
	if b > a {
		t = (y - a) / (b - a)
	}
	return (float64(i-1) + t) / float64(n-1)
}

// InvTable is a sampled inverse of a Curve for integer outputs. It samples in
// the square-root domain, where power-law inverses (steep near black) are
// smooth, so a few thousand entries keep the error far below one 16-bit step.
type InvTable struct{ t [invN + 2]float32 }

const invN = 4096

// NewInvTable samples c.Inverse.
func NewInvTable(c *Curve) *InvTable {
	t := &InvTable{}
	for i := 0; i <= invN; i++ {
		u := float64(i) / invN
		t.t[i] = float32(c.Inverse(u * u))
	}
	t.t[invN+1] = t.t[invN]
	return t
}

// Eval returns the inverse curve at y (clamped to 0..1).
func (t *InvTable) Eval(y float64) float64 {
	if !(y > 0) {
		return float64(t.t[0])
	}
	if y >= 1 {
		return float64(t.t[invN])
	}
	p := math.Sqrt(y) * invN
	i := int(p)
	f := p - float64(i)
	a := float64(t.t[i])
	return a + (float64(t.t[i+1])-a)*f
}
