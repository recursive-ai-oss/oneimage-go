package psd

import (
	"image"
	"image/color"
	"math"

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

// vectorPlan works out what rasterising the paths over area (document pixels,
// the path coordinates being in document fractions) takes: the box of each
// subpath, the part of area they can cover together (one pixel at area's
// corner when none does) and the number of pixels to be gone over.
func vectorPlan(subs []vsubpath, filled bool, area image.Rectangle, docW, docH int) (boxes []image.Rectangle, used image.Rectangle, cost int64) {
	pixels := func(r image.Rectangle) int64 { return int64(r.Dx()) * int64(r.Dy()) }
	coord := func(v float64) int { return int(max(-1<<30, min(1<<30, v))) }
	var support image.Rectangle
	if filled {
		support = area
	}
	first := true
	boxes = make([]image.Rectangle, len(subs))
	for i, s := range subs {
		if len(s.knots) < 2 || !s.closed {
			continue
		}
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, k := range s.knots {
			for j := 0; j < 6; j += 2 {
				x0, x1 = min(x0, k[j]*float64(docW)), max(x1, k[j]*float64(docW))
				y0, y1 = min(y0, k[j+1]*float64(docH)), max(y1, k[j+1]*float64(docH))
			}
		}
		b := image.Rect(coord(math.Floor(x0))-1, coord(math.Floor(y0))-1, coord(math.Ceil(x1))+1, coord(math.Ceil(y1))+1).Intersect(area)
		boxes[i] = b
		cost += pixels(b)
		used = used.Union(b)
		switch {
		case first && !filled:
			support = b
		case s.op == 3:
			cost += pixels(support) - pixels(support.Intersect(b))
			support = support.Intersect(b)
		case s.op != 2:
			support = support.Union(b)
		}
		first = false
	}
	if used.Empty() {
		used = image.Rectangle{Min: area.Min, Max: area.Min.Add(image.Pt(1, 1))}.Intersect(area)
	}
	return boxes, used, cost
}

// vectorRaster rasterises the mask's paths over area with the non-zero rule;
// subpaths combine by their operation (combine, subtract, intersect, exclude).
// Each path is drawn only in its box from vectorPlan, clipped to area.
func vectorRaster(subs []vsubpath, filled bool, boxes []image.Rectangle, area image.Rectangle, docW, docH int) *image.Gray {
	w, h := area.Dx(), area.Dy()
	acc := make([]float64, w*h)
	var support image.Rectangle // where acc may be other than zero
	if filled {
		for i := range acc {
			acc[i] = 1
		}
		support = image.Rect(0, 0, w, h)
	}
	first := true
	for k, s := range subs {
		p, ok := subpathPath(s, float64(docW), float64(docH))
		if !ok || !s.closed {
			continue
		}
		b := boxes[k].Intersect(area)
		var pm *oneimage.Pixmap
		if !b.Empty() {
			pm = oneimage.NewPixmap(image.Rect(0, 0, b.Dx(), b.Dy()), oneimage.NRGBA8)
			if err := pm.FillPath(oneimage.SolidBrush(color.NRGBA{255, 255, 255, 255}), p.Translate(float64(-b.Min.X), float64(-b.Min.Y))); err != nil {
				continue
			}
		}
		b = b.Sub(area.Min)
		if b.Empty() {
			b = image.Rectangle{}
		}
		switch {
		case first && !filled:
			support = b
		case s.op == 3:
			// Intersecting clears what lies outside this path.
			for y := support.Min.Y; y < support.Max.Y; y++ {
				for x := support.Min.X; x < support.Max.X; x++ {
					if !image.Pt(x, y).In(b) {
						acc[y*w+x] = 0
					}
				}
			}
			support = support.Intersect(b)
		case s.op != 2:
			support = support.Union(b)
		}
		for y := b.Min.Y; y < b.Max.Y; y++ {
			row := acc[y*w+b.Min.X : y*w+b.Max.X]
			alpha := pm.Pix8[(y-b.Min.Y)*pm.Stride:]
			for x := range row {
				c := float64(alpha[x*4+3]) / 255
				switch {
				case first && !filled:
					row[x] = c
				case s.op == 2:
					row[x] *= 1 - c
				case s.op == 3:
					row[x] *= c
				case s.op == 0:
					row[x] = row[x] + c - 2*row[x]*c
				default:
					row[x] = 1 - (1-row[x])*(1-c)
				}
			}
		}
		first = false
	}
	g := image.NewGray(image.Rect(0, 0, w, h))
	for i, v := range acc {
		g.Pix[i] = uint8(max(0, min(255, int(v*255+0.5))))
	}
	return g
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
