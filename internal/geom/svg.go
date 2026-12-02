package geom

import (
	"errors"
	"math"
	"strconv"
)

// MaxSVGBytes bounds the length of path data ParseSVG reads.
const MaxSVGBytes = 64 << 20

// ErrSVGSyntax is returned for malformed path data.
var ErrSVGSyntax = errors.New("geom: malformed SVG path data")

// ParseSVG reads SVG path data (SVG 1.1 section 8.3): M L H V C S Q T A Z in
// both cases. It is strict: the data must start with a move, and the first
// malformed command fails the whole parse. Empty data (or only whitespace)
// is an empty path. Arcs are converted to cubics.
func ParseSVG(s string) (Path, error) {
	if len(s) > MaxSVGBytes {
		return Path{}, ErrTooLarge
	}
	sp := svgScanner{s: s}
	var b Builder
	sp.skipWS()
	if sp.eof() {
		return Path{}, nil
	}
	var cx, cy, sx, sy float64 // current point and subpath start
	var lcx, lcy float64       // last control point, for S and T
	var prev byte              // previous command, upper-cased
	first := true
	for {
		sp.skipWS()
		if sp.eof() {
			break
		}
		cmd := s[sp.i]
		up := cmd &^ 0x20
		if !(up == 'M' || up == 'L' || up == 'H' || up == 'V' || up == 'C' || up == 'S' || up == 'Q' || up == 'T' || up == 'A' || up == 'Z') || cmd < 'A' {
			return Path{}, ErrSVGSyntax
		}
		if first && up != 'M' {
			return Path{}, ErrSVGSyntax
		}
		first = false
		sp.i++
		rel := cmd >= 'a'
		if up == 'Z' {
			b.Close()
			cx, cy = sx, sy
			prev = 'Z'
			// no numbers may follow a close directly
			sp.skipWS()
			if !sp.eof() && sp.atNumber() {
				return Path{}, ErrSVGSyntax
			}
			continue
		}
		nargs := svgArgCount(up)
		firstGroup := true
		for {
			var a [7]float64
			for k := 0; k < nargs; k++ {
				if k > 0 {
					sp.skipComma() // one comma may separate arguments
				} else {
					sp.skipWS()
				}
				var v float64
				var ok bool
				if up == 'A' && (k == 3 || k == 4) {
					v, ok = sp.flag()
				} else {
					v, ok = sp.number()
				}
				if !ok {
					return Path{}, ErrSVGSyntax
				}
				a[k] = v
			}
			if err := b.Err(); err != nil {
				return Path{}, err
			}
			ox, oy := 0.0, 0.0
			if rel {
				ox, oy = cx, cy
			}
			switch up {
			case 'M':
				cx, cy = a[0]+ox, a[1]+oy
				if firstGroup {
					b.MoveTo(cx, cy)
					sx, sy = cx, cy
				} else {
					b.LineTo(cx, cy)
				}
				lcx, lcy = cx, cy
			case 'L':
				cx, cy = a[0]+ox, a[1]+oy
				b.LineTo(cx, cy)
				lcx, lcy = cx, cy
			case 'H':
				if rel {
					cx += a[0]
				} else {
					cx = a[0]
				}
				b.LineTo(cx, cy)
				lcx, lcy = cx, cy
			case 'V':
				if rel {
					cy += a[0]
				} else {
					cy = a[0]
				}
				b.LineTo(cx, cy)
				lcx, lcy = cx, cy
			case 'C':
				b.CubicTo(a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy, a[4]+ox, a[5]+oy)
				lcx, lcy = a[2]+ox, a[3]+oy
				cx, cy = a[4]+ox, a[5]+oy
			case 'S':
				c1x, c1y := cx, cy
				if prev == 'C' || prev == 'S' {
					c1x, c1y = 2*cx-lcx, 2*cy-lcy
				}
				b.CubicTo(c1x, c1y, a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy)
				lcx, lcy = a[0]+ox, a[1]+oy
				cx, cy = a[2]+ox, a[3]+oy
			case 'Q':
				b.QuadTo(a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy)
				lcx, lcy = a[0]+ox, a[1]+oy
				cx, cy = a[2]+ox, a[3]+oy
			case 'T':
				c1x, c1y := cx, cy
				if prev == 'Q' || prev == 'T' {
					c1x, c1y = 2*cx-lcx, 2*cy-lcy
				}
				b.QuadTo(c1x, c1y, a[0]+ox, a[1]+oy)
				lcx, lcy = c1x, c1y
				cx, cy = a[0]+ox, a[1]+oy
			case 'A':
				b.ArcTo(a[0], a[1], a[2], a[3] != 0, a[4] != 0, a[5]+ox, a[6]+oy)
				cx, cy = a[5]+ox, a[6]+oy
			}
			prev = up
			firstGroup = false
			if len(b.p.Verbs) >= MaxCommands {
				return Path{}, ErrTooLarge
			}
			// More numbers repeat the command.
			save := sp.i
			sp.skipWS()
			if sp.eof() {
				break
			}
			if sp.s[sp.i] == ',' {
				sp.i++
				sp.skipWS()
				if sp.eof() || !sp.atNumber() {
					return Path{}, ErrSVGSyntax
				}
				continue
			}
			if sp.atNumber() {
				continue
			}
			sp.i = save
			break
		}
	}
	return b.Path()
}

type svgScanner struct {
	s string
	i int
}

func (sc *svgScanner) eof() bool { return sc.i >= len(sc.s) }

func (sc *svgScanner) skipWS() {
	for sc.i < len(sc.s) {
		switch sc.s[sc.i] {
		case ' ', '\t', '\n', '\r', '\f':
			sc.i++
		default:
			return
		}
	}
}

// skipComma skips whitespace and at most one comma.
func (sc *svgScanner) skipComma() {
	sc.skipWS()
	if sc.i < len(sc.s) && sc.s[sc.i] == ',' {
		sc.i++
		sc.skipWS()
	}
}

func (sc *svgScanner) atNumber() bool {
	if sc.i >= len(sc.s) {
		return false
	}
	c := sc.s[sc.i]
	return c >= '0' && c <= '9' || c == '.' || c == '+' || c == '-'
}

// flag reads an arc flag: one character, 0 or 1, with no separator needed.
func (sc *svgScanner) flag() (float64, bool) {
	if sc.i >= len(sc.s) {
		return 0, false
	}
	switch sc.s[sc.i] {
	case '0':
		sc.i++
		return 0, true
	case '1':
		sc.i++
		return 1, true
	}
	return 0, false
}

// number reads one number: sign, digits with an optional fraction, optional
// exponent. A number that overflows is an error.
func (sc *svgScanner) number() (float64, bool) {
	s := sc.s
	i := sc.i
	start := i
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
		ed := 0
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
			ed++
		}
		if ed == 0 {
			return 0, false
		}
		i = j
	}
	v, err := strconv.ParseFloat(s[start:i], 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, false
	}
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, false
	}
	sc.i = i
	return v, true
}

// SVG writes the path as SVG path data. Arcs were stored as cubics, so the
// data holds only M, L, Q, C and Z.
func (p Path) SVG() string {
	var buf []byte
	pi := 0
	f := func(v float64) {
		if v == 0 {
			v = 0 // no negative zero: it reads back as a plain zero
		}
		buf = append(buf, ' ')
		buf = strconv.AppendFloat(buf, v, 'g', -1, 64)
	}
	for k, v := range p.Verbs {
		if k > 0 {
			buf = append(buf, ' ')
		}
		switch v {
		case MoveTo:
			buf = append(buf, 'M')
			f(p.Pts[pi])
			f(p.Pts[pi+1])
			pi += 2
		case LineTo:
			buf = append(buf, 'L')
			f(p.Pts[pi])
			f(p.Pts[pi+1])
			pi += 2
		case QuadTo:
			buf = append(buf, 'Q')
			for j := 0; j < 4; j++ {
				f(p.Pts[pi+j])
			}
			pi += 4
		case CubicTo:
			buf = append(buf, 'C')
			for j := 0; j < 6; j++ {
				f(p.Pts[pi+j])
			}
			pi += 6
		case Close:
			buf = append(buf, 'Z')
		}
	}
	return string(buf)
}

func svgArgCount(c byte) int {
	switch c {
	case 'M', 'L', 'T':
		return 2
	case 'H', 'V':
		return 1
	case 'C':
		return 6
	case 'S', 'Q':
		return 4
	}
	return 7 // A
}
