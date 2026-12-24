package metafile

import (
	"math"

	"recursiveai.org/go/oneimage"
)

// paintFreePixels is what a render may paint whatever the picture's size.
const paintFreePixels = 1 << 29

// checkPaint estimates, before anything is drawn, the pixels the commands
// paint on a w by h picture: each shape counts the part of the picture its box
// covers (a line no more than its length times its width), twice under a clip,
// plus a little for itself and for each of its points. A few records can each
// cover the whole picture, so the sum is bounded by passes times the picture's
// pixels, and never below paintFreePixels.
func checkPaint(cmds []Command, base Matrix, w, h, passes int) error {
	size := int64(w) * int64(h)
	limit := int64(math.MaxInt64)
	if int64(passes) <= limit/size {
		limit = max(paintFreePixels, int64(passes)*size)
	}
	// area is the part of the picture inside b, in output pixels.
	area := func(b Rect) int64 {
		x := math.Min(b.Right, float64(w)) - math.Max(b.Left, 0)
		y := math.Min(b.Bottom, float64(h)) - math.Max(b.Top, 0)
		if x <= 0 || y <= 0 {
			return 0
		}
		if a := x * y; a < float64(size) {
			return int64(math.Ceil(a))
		}
		return size // also for coordinates that are not numbers
	}
	type state struct {
		cur     Matrix
		clipped bool
	}
	s := state{cur: base}
	var stack []state
	var total int64
	var quad [4]Point
	// boxOf is the box of the points under the current transform.
	boxOf := func(pts ...Point) Rect {
		return Outline{pts: pts}.boundsUnder(s.cur)
	}
	for _, cmd := range cmds {
		n, points := int64(-1), 0
		switch c := cmd.(type) {
		case SetTransform:
			s.cur = c.Transform.Mul(base)
		case Save:
			stack = append(stack, s)
		case Restore:
			if l := len(stack); l > 0 {
				s, stack = stack[l-1], stack[:l-1]
			}
		case Clip:
			s.clipped = c.Mode != ClipReset
			if s.clipped {
				points = len(c.Path.pts)
				n = area(c.Path.boundsUnder(base))
			}
		case Clear:
			n = size
		case FillPath:
			points = len(c.Path.pts)
			n = area(reachBox(c.Path, s.cur, 0, 1, false, false))
		case StrokePath:
			p := c.Pen
			points = len(c.Path.pts)
			n = area(reachBox(c.Path, s.cur, p.Width, p.MiterLimit, p.IsCosmetic, p.Join == JoinMiter))
			width := 1.0
			if !p.IsCosmetic {
				width = max(1, p.Width*(math.Hypot(s.cur[0], s.cur[1])+math.Hypot(s.cur[2], s.cur[3])))
			}
			length := 0.0
			for i := 1; i < len(c.Path.pts); i++ {
				a, b := s.cur.Apply(c.Path.pts[i-1]), s.cur.Apply(c.Path.pts[i])
				length += math.Hypot(b.X-a.X, b.Y-a.Y)
			}
			if a := length * (width + 2); a < float64(n) {
				n = int64(a)
			}
		case Blit:
			quad = [4]Point{c.DestTopLeft, c.DestTopRight, c.DestBottomLeft,
				{X: c.DestTopRight.X + c.DestBottomLeft.X - c.DestTopLeft.X, Y: c.DestTopRight.Y + c.DestBottomLeft.Y - c.DestTopLeft.Y}}
			n = area(boxOf(quad[:]...))
		case DrawImage:
			quad = [4]Point{c.DestTopLeft, c.DestTopRight, c.DestBottomLeft,
				{X: c.DestTopRight.X + c.DestBottomLeft.X - c.DestTopLeft.X, Y: c.DestTopRight.Y + c.DestBottomLeft.Y - c.DestTopLeft.Y}}
			n = area(boxOf(quad[:]...))
		case GradientFill:
			step := 2
			if c.Mode == GradientTriangle {
				step = 3
			}
			n = 0
			for i := 0; i+step <= len(c.Indices) && total+n <= limit; i += step {
				pts := quad[:0]
				for _, k := range c.Indices[i : i+step] {
					if k >= 0 && k < len(c.Vertices) {
						pts = append(pts, c.Vertices[k].Position)
					}
				}
				n += area(boxOf(pts...)) + 256
			}
		}
		if n < 0 {
			continue
		}
		if s.clipped {
			n *= 2
		}
		total += n + 256 + 16*int64(points)
		if total > limit {
			return &oneimage.LimitError{Format: "metafile", Limit: "painted pixels", Value: total, Max: limit}
		}
	}
	return nil
}
