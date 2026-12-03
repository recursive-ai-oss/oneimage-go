package layers

import (
	"image"
	"math"
)

// GradientFillBrush is a [Brush] that paints a [GradientFill] laid out over
// a box: the layout the gradient overlay of a [LayerStyle] uses, for fill
// layers. Fill.AlignWithLayer is not consulted; Box is the area the gradient
// spans.
type GradientFillBrush struct {
	// Fill is the gradient to lay out.
	Fill GradientFill
	// Box is the rectangle the gradient is laid out on, in document pixels.
	Box image.Rectangle
}

// FillRow implements [Brush]: the position is taken at pixel centres, as the
// effect renderer does.
func (b *GradientFillBrush) FillRow(x, y int, rgba []float32) {
	f := &b.Fill
	box := b.Box
	bw, bh := math.Max(float64(box.Dx()), 1), math.Max(float64(box.Dy()), 1)
	cx := float64(box.Min.X) + bw/2 + f.OffsetX*bw
	cy := float64(box.Min.Y) + bh/2 + f.OffsetY*bh
	th := f.Angle * math.Pi / 180
	ux, uy := math.Cos(th), -math.Sin(th)
	ext := math.Max(math.Abs(bw*ux)+math.Abs(bh*uy), 1) * f.Scale
	rad := math.Max(math.Hypot(bw, bh)/2*f.Scale, 1)
	for i := 0; i+3 < len(rgba); i += 4 {
		dx, dy := float64(x+i/4)+0.5-cx, float64(y)+0.5-cy
		var t float64
		switch f.Style {
		case GradientLinear:
			t = (dx*ux+dy*uy)/ext + 0.5
		case GradientRadial:
			t = math.Hypot(dx, dy) / rad
		case GradientAngle:
			t = (math.Atan2(-dy, dx)-th)/(2*math.Pi) + 0.5
			t -= math.Floor(t)
		case GradientReflected:
			t = math.Abs((dx*ux+dy*uy)/ext) * 2
		case GradientBurst:
			t = 0
		default:
			p, q := dx*ux+dy*uy, -dx*uy+dy*ux
			t = (math.Abs(p) + math.Abs(q)) / rad
		}
		if f.Reverse {
			t = 1 - t
		}
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = gradientAt(&f.Gradient, float32(math.Min(math.Max(t, 0), 1)))
	}
}

// PatternFillBrush is a [Brush] that tiles a [PatternFill] from Origin.
type PatternFillBrush struct {
	// Fill is the pattern to tile.
	Fill PatternFill
	// Origin is where the pattern's top-left pixel sits when LinkWithLayer is
	// set; otherwise the document origin is used.
	Origin image.Point
}

// FillRow implements [Brush].
func (b *PatternFillBrush) FillRow(x, y int, rgba []float32) {
	f := &b.Fill
	p := &f.Pattern
	ox, oy := 0.0, 0.0
	if f.LinkWithLayer {
		ox, oy = float64(b.Origin.X), float64(b.Origin.Y)
	}
	if p.Width <= 0 || p.Height <= 0 || len(p.NRGBA) < p.Width*p.Height*4 {
		for i := range rgba {
			rgba[i] = 0
		}
		return
	}
	for i := 0; i+3 < len(rgba); i += 4 {
		u := math.Floor((float64(x+i/4) + 0.5 - ox - f.PhaseX) / f.Scale)
		v := math.Floor((float64(y) + 0.5 - oy - f.PhaseY) / f.Scale)
		ix := int(math.Mod(math.Mod(u, float64(p.Width))+float64(p.Width), float64(p.Width)))
		iy := int(math.Mod(math.Mod(v, float64(p.Height))+float64(p.Height), float64(p.Height)))
		o := (iy*p.Width + ix) * 4
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = float32(p.NRGBA[o])/255, float32(p.NRGBA[o+1])/255, float32(p.NRGBA[o+2])/255, float32(p.NRGBA[o+3])/255
	}
}
