package svg

import (
	"math"
	"strings"

	"recursiveai.org/go/oneimage/internal/geom"
)

// readShape reads the geometry that needs no viewport: path data and the
// points of polyline and polygon. Everything else is built at draw time,
// when percentages and em units can be resolved.
func (c *config) readShape(n *node) error {
	switch n.name {
	case "path":
		d, ok := n.get("d")
		if !ok {
			return nil
		}
		p, segs := parsePathData(d)
		if err := c.countSegments(segs); err != nil {
			return err
		}
		n.geo, n.segs = &p, segs
	case "polyline", "polygon":
		v, ok := n.get("points")
		if !ok {
			return nil
		}
		nums, _ := parseNumberList(v) // numbers up to the first error are used
		npt := len(nums) / 2
		if err := c.countSegments(npt); err != nil {
			return err
		}
		n.segs = npt
		if npt < 2 {
			return nil
		}
		var b geom.Builder
		b.MoveTo(nums[0], nums[1])
		for i := 1; i < npt; i++ {
			b.LineTo(nums[2*i], nums[2*i+1])
		}
		if n.name == "polygon" {
			b.Close()
		}
		p := finishPath(&b)
		n.geo = &p
	}
	return nil
}

// parsePathData reads SVG path data (SVG 1.1 section 8.3). On an error the
// path up to the last complete command is kept, as section 8.3.9 requires.
// It returns the number of segments read.
func parsePathData(d string) (geom.Path, int) {
	var b geom.Builder
	sc := scanner{s: d}
	segs := 0
	var cx, cy, sx, sy float64 // current point, subpath start
	var lcx, lcy float64       // last control point
	var prev byte
	first := true
	flag := func() (bool, bool) {
		sc.skipWSComma()
		if sc.i < len(d) && (d[sc.i] == '0' || d[sc.i] == '1') {
			v := d[sc.i] == '1'
			sc.i++
			return v, true
		}
		return false, false
	}
	num := func() (float64, bool) {
		sc.skipWSComma()
		return sc.number()
	}
	sc.skipWS()
	for !sc.eof() {
		cmd := d[sc.i]
		up := cmd &^ 0x20
		if !(up == 'M' || up == 'L' || up == 'H' || up == 'V' || up == 'C' || up == 'S' || up == 'Q' || up == 'T' || up == 'A' || up == 'Z') {
			break
		}
		if first && up != 'M' {
			break
		}
		first = false
		sc.i++
		rel := cmd >= 'a'
		if up == 'Z' {
			b.Close()
			cx, cy = sx, sy
			prev = 'Z'
			segs++
			sc.skipWS()
			continue
		}
		implicit := false
		for {
			var a [7]float64
			ok := true
			var large, sweep bool
			switch up {
			case 'M', 'L', 'T':
				a[0], ok = num()
				if ok {
					a[1], ok = num()
				}
			case 'H', 'V':
				a[0], ok = num()
			case 'C':
				for i := 0; i < 6 && ok; i++ {
					a[i], ok = num()
				}
			case 'S', 'Q':
				for i := 0; i < 4 && ok; i++ {
					a[i], ok = num()
				}
			case 'A':
				a[0], ok = num()
				if ok {
					a[1], ok = num()
				}
				if ok {
					a[2], ok = num()
				}
				if ok {
					large, ok = flag()
				}
				if ok {
					sweep, ok = flag()
				}
				if ok {
					a[5], ok = num()
				}
				if ok {
					a[6], ok = num()
				}
			}
			if !ok {
				if implicit {
					// trailing garbage after complete groups ends the data
				}
				goto done
			}
			ox, oy := 0.0, 0.0
			if rel {
				ox, oy = cx, cy
			}
			segs++
			switch up {
			case 'M':
				x, y := a[0]+ox, a[1]+oy
				if implicit {
					b.LineTo(x, y)
					prev = 'L'
				} else {
					b.MoveTo(x, y)
					sx, sy = x, y
					prev = 'M'
				}
				cx, cy = x, y
			case 'L':
				cx, cy = a[0]+ox, a[1]+oy
				b.LineTo(cx, cy)
				prev = 'L'
			case 'H':
				cx = a[0] + ox
				b.LineTo(cx, cy)
				prev = 'L'
			case 'V':
				cy = a[0] + oy
				b.LineTo(cx, cy)
				prev = 'L'
			case 'C':
				b.CubicTo(a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy, a[4]+ox, a[5]+oy)
				lcx, lcy = a[2]+ox, a[3]+oy
				cx, cy = a[4]+ox, a[5]+oy
				prev = 'C'
			case 'S':
				c1x, c1y := cx, cy
				if prev == 'C' || prev == 'S' {
					c1x, c1y = 2*cx-lcx, 2*cy-lcy
				}
				b.CubicTo(c1x, c1y, a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy)
				lcx, lcy = a[0]+ox, a[1]+oy
				cx, cy = a[2]+ox, a[3]+oy
				prev = 'S'
			case 'Q':
				b.QuadTo(a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy)
				lcx, lcy = a[0]+ox, a[1]+oy
				cx, cy = a[2]+ox, a[3]+oy
				prev = 'Q'
			case 'T':
				qx, qy := cx, cy
				if prev == 'Q' || prev == 'T' {
					qx, qy = 2*cx-lcx, 2*cy-lcy
				}
				b.QuadTo(qx, qy, a[0]+ox, a[1]+oy)
				lcx, lcy = qx, qy
				cx, cy = a[0]+ox, a[1]+oy
				prev = 'T'
			case 'A':
				x, y := a[5]+ox, a[6]+oy
				b.ArcTo(math.Abs(a[0]), math.Abs(a[1]), a[2], large, sweep, x, y)
				cx, cy = x, y
				prev = 'A'
			}
			sc.skipWSComma()
			if sc.eof() {
				goto done
			}
			c := d[sc.i]
			if !(c == '+' || c == '-' || c == '.' || c >= '0' && c <= '9') {
				break
			}
			implicit = true
		}
		sc.skipWS()
	}
done:
	if b.Err() != nil {
		return geom.Path{}, segs
	}
	p, _ := b.Path()
	return p, segs
}

// kappa is the cubic approximation constant for a quarter ellipse.
const kappa = 0.5522847498307936

func ellipsePath(cx, cy, rx, ry float64) geom.Path {
	var b geom.Builder
	kx, ky := rx*kappa, ry*kappa
	b.MoveTo(cx+rx, cy)
	b.CubicTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	b.CubicTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	b.CubicTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	b.CubicTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	b.Close()
	return finishPath(&b)
}

func rectPath(x, y, w, h, rx, ry float64) geom.Path {
	var b geom.Builder
	if rx <= 0 || ry <= 0 {
		b.MoveTo(x, y)
		b.LineTo(x+w, y)
		b.LineTo(x+w, y+h)
		b.LineTo(x, y+h)
		b.Close()
		return finishPath(&b)
	}
	kx, ky := rx*kappa, ry*kappa
	b.MoveTo(x+rx, y)
	b.LineTo(x+w-rx, y)
	b.CubicTo(x+w-rx+kx, y, x+w, y+ry-ky, x+w, y+ry)
	b.LineTo(x+w, y+h-ry)
	b.CubicTo(x+w, y+h-ry+ky, x+w-rx+kx, y+h, x+w-rx, y+h)
	b.LineTo(x+rx, y+h)
	b.CubicTo(x+rx-kx, y+h, x, y+h-ry+ky, x, y+h-ry)
	b.LineTo(x, y+ry)
	b.CubicTo(x, y+ry-ky, x+rx-kx, y, x+rx, y)
	b.Close()
	return finishPath(&b)
}

// parseDashes reads stroke-dasharray into lengths; ok is false for an
// invalid list (negative value, bad syntax), which means no dashing.
func parseDashes(s string) ([]length, bool) {
	s = strings.TrimSpace(s)
	if asciiLower(s) == "none" || s == "" {
		return nil, true
	}
	l, ok := parseLengthList(s)
	if !ok {
		return nil, false
	}
	sum := 0.0
	for _, v := range l {
		if v.v < 0 {
			return nil, false
		}
		sum += v.v
	}
	if !(sum > 0) {
		return nil, true
	}
	return l, true
}
