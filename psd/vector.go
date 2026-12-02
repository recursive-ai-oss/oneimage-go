package psd

import (
	"image"
	"image/color"

	"recursiveai.org/go/oneimage"
)

// vsubpath is one subpath of a vector mask: its knots in unit coordinates
// (fractions of the document's width and height), whether it is closed, and
// how it combines with the ones before it.
type vsubpath struct {
	knots  [][6]float64 // control before (x, y), anchor, control after
	closed bool
	op     int
}

// parseVectorMask reads the path records of a vsms/vmsk block (the
// specification's "Path resource format": 26-byte records).
func parseVectorMask(d []byte) (subs []vsubpath, initialFilled bool, ok bool) {
	if len(d) < 8 {
		return nil, false, false
	}
	r := &reader{d: d[8:]}
	var cur *vsubpath
	left := 0
	const maxSubpaths = 1024
	for r.left() >= 26 && r.err == nil {
		rec := r.take(26)
		sel := int(rec[0])<<8 | int(rec[1])
		switch sel {
		case 0, 3:
			if len(subs) >= maxSubpaths {
				return subs, initialFilled, true
			}
			left = int(rec[2])<<8 | int(rec[3])
			op := int(int16(uint16(rec[4])<<8 | uint16(rec[5])))
			subs = append(subs, vsubpath{closed: sel == 0, op: op})
			cur = &subs[len(subs)-1]
		case 1, 2, 4, 5:
			if cur == nil || left <= 0 {
				continue
			}
			left--
			var k [6]float64
			for i := 0; i < 3; i++ {
				y := float64(int32(uint32(rec[2+i*8])<<24|uint32(rec[3+i*8])<<16|uint32(rec[4+i*8])<<8|uint32(rec[5+i*8]))) / (1 << 24)
				x := float64(int32(uint32(rec[6+i*8])<<24|uint32(rec[7+i*8])<<16|uint32(rec[8+i*8])<<8|uint32(rec[9+i*8]))) / (1 << 24)
				k[i*2], k[i*2+1] = x, y
			}
			cur.knots = append(cur.knots, k)
		case 8:
			initialFilled = rec[3] == 1
		}
	}
	return subs, initialFilled, true
}

func subpathPath(s vsubpath, w, h float64) (oneimage.Path, bool) {
	if len(s.knots) < 2 {
		return oneimage.Path{}, false
	}
	var b oneimage.PathBuilder
	k0 := s.knots[0]
	b.MoveTo(k0[2]*w, k0[3]*h)
	for i := 1; i < len(s.knots); i++ {
		p, c := s.knots[i-1], s.knots[i]
		b.CubicTo(p[4]*w, p[5]*h, c[0]*w, c[1]*h, c[2]*w, c[3]*h)
	}
	if s.closed {
		l := s.knots[len(s.knots)-1]
		b.CubicTo(l[4]*w, l[5]*h, k0[0]*w, k0[1]*h, k0[2]*w, k0[3]*h)
		b.Close()
	}
	p, err := b.Path()
	return p, err == nil
}

// vectorRaster rasterises the mask's paths over area (document pixels, the
// paths are in document fractions) with the non-zero rule; subpaths combine
// by their operation (combine, subtract, intersect, exclude).
func vectorRaster(data []byte, area image.Rectangle, docW, docH int) (*image.Gray, bool) {
	subs, filled, ok := parseVectorMask(data)
	if !ok || len(subs) == 0 || area.Empty() {
		return nil, false
	}
	w, h := area.Dx(), area.Dy()
	acc := make([]float64, w*h)
	if filled {
		for i := range acc {
			acc[i] = 1
		}
	}
	first := true
	for _, s := range subs {
		p, ok := subpathPath(s, float64(docW), float64(docH))
		if !ok || !s.closed {
			continue
		}
		pm := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.NRGBA8)
		if err := pm.FillPath(oneimage.SolidBrush(color.NRGBA{255, 255, 255, 255}), p.Translate(float64(-area.Min.X), float64(-area.Min.Y))); err != nil {
			continue
		}
		for i := range acc {
			c := float64(pm.Pix8[i*4+3]) / 255
			switch {
			case first && !filled:
				acc[i] = c
			case s.op == 2:
				acc[i] *= 1 - c
			case s.op == 3:
				acc[i] *= c
			case s.op == 0:
				acc[i] = acc[i] + c - 2*acc[i]*c
			default:
				acc[i] = 1 - (1-acc[i])*(1-c)
			}
		}
		first = false
	}
	g := image.NewGray(image.Rect(0, 0, w, h))
	for i, v := range acc {
		g.Pix[i] = uint8(max(0, min(255, int(v*255+0.5))))
	}
	return g, true
}

// vectorBounds is the bounding box of the mask's anchors, in document pixels.
func vectorBounds(data []byte, docW, docH int) image.Rectangle {
	subs, _, ok := parseVectorMask(data)
	if !ok {
		return image.Rectangle{}
	}
	r := image.Rectangle{Min: image.Pt(1<<30, 1<<30), Max: image.Pt(-1<<30, -1<<30)}
	for _, s := range subs {
		for _, k := range s.knots {
			x, y := int(k[2]*float64(docW)+0.5), int(k[3]*float64(docH)+0.5)
			r.Min.X, r.Min.Y = min(r.Min.X, x), min(r.Min.Y, y)
			r.Max.X, r.Max.Y = max(r.Max.X, x), max(r.Max.Y, y)
		}
	}
	if r.Max.X < r.Min.X {
		return image.Rectangle{}
	}
	return r
}
