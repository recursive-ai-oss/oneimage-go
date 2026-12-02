package layers

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"recursiveai.org/go/oneimage"
)

// LayerStyle is a list of effects drawn from a layer's shape at composite
// time, in Photoshop's order: drop shadows, outer glows, the outside of
// bevels and embosses, the layer's pixels, colour, gradient and pattern
// overlays, satin, inner glows, inner shadows, the inside of bevels and
// embosses, and strokes; effects of one kind draw in list order. The layer's
// opacity scales every effect. Fill opacity scales the pixels and the
// overlays only.
//
// Effects are fitted approximations of Photoshop's. A style holds at most
// [MaxLayerStyleEffects] effects. Sizes are 0..250 pixels, distances
// 0..30000, spread, choke and opacities 0..1; Validate reports a value
// outside.
type LayerStyle struct {
	// Effects are the effects in the order they were added (see the type's
	// comment for the order they are drawn in); at most [MaxLayerStyleEffects].
	Effects []LayerEffect
	// ShapeFromMask takes the shape the effects follow from the layer's
	// mask alone instead of its alpha times the mask.
	ShapeFromMask bool
	// AlignBox is the rectangle gradients and patterns "aligned with the
	// layer" are laid out on (document coordinates); empty means the
	// layer's own bounds.
	AlignBox image.Rectangle
}

// LayerEffect is one effect of a [LayerStyle]: [*DropShadow], [*InnerShadow],
// [*OuterGlow], [*InnerGlow], [*Stroke], [*ColorOverlay], [*GradientOverlay],
// [*PatternOverlay], [*Satin] or [*BevelEmboss].
type LayerEffect interface {
	// EffectKind is the language-neutral kind: "drop-shadow", "stroke", ...
	EffectKind() string
	effectParams() []oneimage.Param
	validate() error
	reach() int
	common() *EffectCommon
	clone() LayerEffect
}

// EffectCommon holds what every effect has.
type EffectCommon struct {
	// Disabled effects are kept but not drawn.
	Disabled bool
	// Blend is how the effect's colour combines with what is below it.
	Blend oneimage.BlendMode
	// Opacity is 0..1.
	Opacity float64
	// Color is the effect's colour (alpha counts).
	Color color.NRGBA
}

func (c *EffectCommon) common() *EffectCommon { return c }

// EffectContour is a piecewise-linear remap of an effect's falloff: points of
// (input, output) in 0..1 with increasing input, at most 256. Nil is the
// identity.
type EffectContour [][2]float64

func (c EffectContour) validate() error {
	if len(c) > 256 {
		return fmt.Errorf("%w: a contour has at most 256 points", oneimage.ErrOperation)
	}
	prev := math.Inf(-1)
	for _, p := range c {
		if !(p[0] >= 0 && p[0] <= 1 && p[1] >= 0 && p[1] <= 1) || p[0] < prev {
			return fmt.Errorf("%w: contour points must lie in 0..1 with increasing input", oneimage.ErrOperation)
		}
		prev = p[0]
	}
	return nil
}

// eval maps v through the contour.
func (c EffectContour) eval(v float32) float32 {
	if len(c) == 0 {
		return v
	}
	x := float64(v)
	if x <= c[0][0] {
		return float32(c[0][1])
	}
	for i := 1; i < len(c); i++ {
		if x <= c[i][0] {
			if c[i][0] == c[i-1][0] {
				return float32(c[i][1])
			}
			f := (x - c[i-1][0]) / (c[i][0] - c[i-1][0])
			return float32(c[i-1][1] + f*(c[i][1]-c[i-1][1]))
		}
	}
	return float32(c[len(c)-1][1])
}

// GradientColorStop is a colour stop of an [EffectGradient]: a location and
// midpoint in 0..1 and the colour (alpha ignored; see the opacity stops).
type GradientColorStop struct {
	// Location is the stop's position along the ramp, 0..1.
	Location float64
	// Midpoint is where, 0..1, the blend towards the next stop is halfway
	// (0.5 is the middle).
	Midpoint float64
	// Color is the stop's colour; its alpha is ignored (see the opacity stops).
	Color color.NRGBA
}

// GradientOpacityStop is an opacity stop of an [EffectGradient].
type GradientOpacityStop struct {
	// Location is the stop's position along the ramp, 0..1.
	Location float64
	// Midpoint is where, 0..1, the blend towards the next stop is halfway.
	Midpoint float64
	// Opacity is the opacity at the stop, 0..1.
	Opacity float64
}

// EffectGradient is a Photoshop-style gradient: colour stops and opacity
// stops (at most 256 each), and a smoothness in 0..1 (1 eases between stops
// with a smooth step, 0 interpolates linearly).
type EffectGradient struct {
	// Colors are the colour stops in order of Location; 1 to 256.
	Colors []GradientColorStop
	// Opacities are the opacity stops in order of Location; none means
	// fully opaque. At most 256.
	Opacities []GradientOpacityStop
	// Smoothness is 0..1: 1 eases between stops, 0 interpolates linearly.
	Smoothness float64
}

func (g *EffectGradient) validate() error {
	if g == nil {
		return nil
	}
	if len(g.Colors) == 0 || len(g.Colors) > 256 || len(g.Opacities) > 256 || !(g.Smoothness >= 0 && g.Smoothness <= 1) {
		return fmt.Errorf("%w: a gradient needs 1..256 colour stops, at most 256 opacity stops and a smoothness in 0..1", oneimage.ErrOperation)
	}
	for _, s := range g.Colors {
		if !(s.Location >= 0 && s.Location <= 1 && s.Midpoint >= 0 && s.Midpoint <= 1) {
			return fmt.Errorf("%w: gradient stop outside 0..1", oneimage.ErrOperation)
		}
	}
	for _, s := range g.Opacities {
		if !(s.Location >= 0 && s.Location <= 1 && s.Midpoint >= 0 && s.Midpoint <= 1 && s.Opacity >= 0 && s.Opacity <= 1) {
			return fmt.Errorf("%w: gradient opacity stop outside 0..1", oneimage.ErrOperation)
		}
	}
	return nil
}

func (g *EffectGradient) clone() *EffectGradient {
	if g == nil {
		return nil
	}
	c := *g
	c.Colors = append([]GradientColorStop(nil), g.Colors...)
	c.Opacities = append([]GradientOpacityStop(nil), g.Opacities...)
	return &c
}

// GradientFillStyle says how a gradient is laid out.
type GradientFillStyle string

// Gradient layouts; ShapeBurst applies to strokes only.
const (
	GradientLinear    GradientFillStyle = "linear"
	GradientRadial    GradientFillStyle = "radial"
	GradientAngle     GradientFillStyle = "angle"
	GradientReflected GradientFillStyle = "reflected"
	GradientDiamond   GradientFillStyle = "diamond"
	GradientBurst     GradientFillStyle = "shape-burst"
)

// GradientFill lays an [EffectGradient] out over a box: Angle in degrees
// counter-clockwise from the right, Scale 0.1..10 (1 spans the box), Reverse
// flips the ramp, AlignWithLayer lays it on [LayerStyle.AlignBox] or the
// layer's bounds instead of the document, and OffsetX/OffsetY move the
// centre by fractions of the box.
type GradientFill struct {
	// Gradient is the colour ramp.
	Gradient EffectGradient
	// Style is the layout: linear, radial, angle, reflected, diamond or
	// shape-burst.
	Style GradientFillStyle
	// Angle is the direction in degrees counter-clockwise from the right; Scale
	// is the size relative to the box, 0.1..10 (1 spans it).
	Angle, Scale float64
	// Reverse flips the ramp.
	Reverse bool
	// AlignWithLayer lays the gradient on the layer's box instead of the
	// document.
	AlignWithLayer bool
	// OffsetX moves the centre horizontally, in fractions of the box width.
	OffsetX float64
	// OffsetY moves the centre vertically, in fractions of the box height.
	OffsetY float64
}

// EffectPattern is an RGBA tile (straight alpha, up to 2^24 pixels). ID names
// the pattern in file formats that identify patterns (a PSD writes it as the
// pattern's identifier); empty, the writer derives one from the pixels.
type EffectPattern struct {
	// ID names the pattern in file formats that identify patterns.
	ID string
	// Width and Height are the tile size in pixels.
	Width, Height int
	// NRGBA holds the pixels, 4 bytes each with straight alpha, row by row; its
	// length is 4*Width*Height.
	NRGBA []uint8
}

// PatternFill tiles an [EffectPattern] with Scale 0.01..10, anchored to the
// layer when LinkWithLayer is set and to the document otherwise, shifted by
// PhaseX and PhaseY pixels.
type PatternFill struct {
	// Pattern is the tile.
	Pattern EffectPattern
	// Scale is the pattern's size factor, 0.01..10 (1 is natural size).
	Scale float64
	// LinkWithLayer anchors the pattern to the layer instead of the document.
	LinkWithLayer bool
	// PhaseX and PhaseY shift the pattern, in pixels.
	PhaseX, PhaseY float64
}

func (g *GradientFill) validate() error {
	if g == nil {
		return nil
	}
	if !(g.Scale >= 0.1 && g.Scale <= 10) || math.IsNaN(g.Angle) || math.IsInf(g.Angle, 0) {
		return fmt.Errorf("%w: gradient scale must be 0.1..10", oneimage.ErrOperation)
	}
	switch g.Style {
	case GradientLinear, GradientRadial, GradientAngle, GradientReflected, GradientDiamond, GradientBurst:
	default:
		return fmt.Errorf("%w: unknown gradient style %q", oneimage.ErrOperation, g.Style)
	}
	return g.Gradient.validate()
}

func (p *PatternFill) validate() error {
	if p == nil {
		return nil
	}
	n := int64(p.Pattern.Width) * int64(p.Pattern.Height)
	if p.Pattern.Width <= 0 || p.Pattern.Height <= 0 || n > 1<<24 || int64(len(p.Pattern.NRGBA)) != 4*n {
		return fmt.Errorf("%w: a pattern is Width x Height RGBA pixels of at most 2^24", oneimage.ErrOperation)
	}
	if !(p.Scale >= 0.01 && p.Scale <= 10) {
		return fmt.Errorf("%w: pattern scale must be 0.01..10", oneimage.ErrOperation)
	}
	return nil
}

func (g *GradientFill) clone() *GradientFill {
	if g == nil {
		return nil
	}
	c := *g
	c.Gradient = *g.Gradient.clone()
	return &c
}

func (p *PatternFill) clone() *PatternFill {
	if p == nil {
		return nil
	}
	c := *p
	c.Pattern.NRGBA = append([]uint8(nil), p.Pattern.NRGBA...)
	return &c
}

func effectCheck(c *EffectCommon, vals ...[3]float64) error {
	if !(c.Opacity >= 0 && c.Opacity <= 1) || c.Blend > lastBlendMode {
		return fmt.Errorf("%w: effect opacity must be 0..1", oneimage.ErrOperation)
	}
	for _, v := range vals {
		if !(v[0] >= v[1] && v[0] <= v[2]) {
			return fmt.Errorf("%w: effect value %v is outside %v..%v", oneimage.ErrOperation, v[0], v[1], v[2])
		}
	}
	return nil
}

func commonParams(c *EffectCommon, kind string) []oneimage.Param {
	return []oneimage.Param{{Name: "kind", Value: kind}, {Name: "enabled", Value: !c.Disabled}, {Name: "blend", Value: c.Blend.String()}, {Name: "opacity", Value: c.Opacity},
		{Name: "color", Value: fmt.Sprintf("%d,%d,%d,%d", c.Color.R, c.Color.G, c.Color.B, c.Color.A)}}
}

// DropShadow is a shadow of the shape on what lies below. Defaults (from
// [NewDropShadow]): Multiply, 75%, black, light angle 120 degrees, distance
// 5, size 5, knocked out where the shape is.
type DropShadow struct {
	EffectCommon
	// Angle is the direction of the light in degrees; the shadow falls away
	// from it.
	Angle float64
	// Distance is the offset of the shadow in pixels, 0..30000.
	Distance float64
	// Size is the blur radius in pixels, 0..250.
	Size float64
	// Spread is 0..1: how much of the blur stays solid.
	Spread float64
	// Contour remaps the falloff; nil is linear.
	Contour EffectContour
	// KnockedOut hides the shadow where the shape itself is.
	KnockedOut bool
}

// NewDropShadow returns a drop shadow with Photoshop's defaults.
func NewDropShadow() *DropShadow {
	return &DropShadow{EffectCommon: EffectCommon{Blend: oneimage.BlendMultiply, Opacity: .75, Color: color.NRGBA{A: 255}}, Angle: 120, Distance: 5, Size: 5, KnockedOut: true}
}

// EffectKind returns "drop-shadow".
func (*DropShadow) EffectKind() string { return "drop-shadow" }
func (e *DropShadow) validate() error {
	if err := e.Contour.validate(); err != nil {
		return err
	}
	return effectCheck(&e.EffectCommon, [3]float64{e.Size, 0, 250}, [3]float64{e.Distance, 0, 30000}, [3]float64{e.Spread, 0, 1})
}
func (e *DropShadow) reach() int { return int(e.Distance+e.Size*(1.5+e.Spread)) + 3 }
func (e *DropShadow) effectParams() []oneimage.Param {
	return append(commonParams(&e.EffectCommon, e.EffectKind()), oneimage.Param{Name: "angle", Value: e.Angle}, oneimage.Param{Name: "distance", Value: e.Distance},
		oneimage.Param{Name: "size", Value: e.Size}, oneimage.Param{Name: "spread", Value: e.Spread}, oneimage.Param{Name: "knocked-out", Value: e.KnockedOut})
}
func (e *DropShadow) clone() LayerEffect {
	c := *e
	c.Contour = append(EffectContour(nil), e.Contour...)
	return &c
}

// InnerShadow is a shadow inside the shape's edge. Defaults: Multiply, 75%,
// black, angle 120, distance 5, size 5, choke 0.
type InnerShadow struct {
	EffectCommon
	// Angle is the direction of the light in degrees.
	Angle float64
	// Distance is the offset in pixels, 0..30000.
	Distance float64
	// Size is the blur radius in pixels, 0..250.
	Size float64
	// Choke is 0..1: how much of the blur stays solid.
	Choke float64
	// Contour remaps the falloff; nil is linear.
	Contour EffectContour
}

// NewInnerShadow returns an inner shadow with Photoshop's defaults.
func NewInnerShadow() *InnerShadow {
	return &InnerShadow{EffectCommon: EffectCommon{Blend: oneimage.BlendMultiply, Opacity: .75, Color: color.NRGBA{A: 255}}, Angle: 120, Distance: 5, Size: 5}
}

// EffectKind returns "inner-shadow".
func (*InnerShadow) EffectKind() string { return "inner-shadow" }
func (e *InnerShadow) validate() error {
	if err := e.Contour.validate(); err != nil {
		return err
	}
	return effectCheck(&e.EffectCommon, [3]float64{e.Size, 0, 250}, [3]float64{e.Distance, 0, 30000}, [3]float64{e.Choke, 0, 1})
}
func (e *InnerShadow) reach() int { return int(e.Distance+e.Size*1.5) + 3 }
func (e *InnerShadow) effectParams() []oneimage.Param {
	return append(commonParams(&e.EffectCommon, e.EffectKind()), oneimage.Param{Name: "angle", Value: e.Angle}, oneimage.Param{Name: "distance", Value: e.Distance},
		oneimage.Param{Name: "size", Value: e.Size}, oneimage.Param{Name: "choke", Value: e.Choke})
}
func (e *InnerShadow) clone() LayerEffect {
	c := *e
	c.Contour = append(EffectContour(nil), e.Contour...)
	return &c
}

// OuterGlow is a glow around the shape. Defaults: Screen, 75%, light yellow,
// size 5, spread 0, range 1. A Gradient colours the glow by its falloff,
// first stop at the shape.
type OuterGlow struct {
	EffectCommon
	// Size is the blur radius in pixels, 0..250.
	Size float64
	// Spread is 0..1: how much of the blur stays solid.
	Spread float64
	// Range is 0..1: how much of the falloff the contour applies to.
	Range float64
	// Contour remaps the falloff; nil is linear.
	Contour EffectContour
	// Gradient colours the glow by its falloff; nil uses Color.
	Gradient *EffectGradient
}

// NewOuterGlow returns an outer glow with Photoshop's defaults.
func NewOuterGlow() *OuterGlow {
	return &OuterGlow{EffectCommon: EffectCommon{Blend: oneimage.BlendScreen, Opacity: .75, Color: color.NRGBA{255, 255, 190, 255}}, Size: 5, Range: 1}
}

// EffectKind returns "outer-glow".
func (*OuterGlow) EffectKind() string { return "outer-glow" }
func (e *OuterGlow) validate() error {
	if err := e.Contour.validate(); err != nil {
		return err
	}
	if err := e.Gradient.validate(); err != nil {
		return err
	}
	return effectCheck(&e.EffectCommon, [3]float64{e.Size, 0, 250}, [3]float64{e.Spread, 0, 1}, [3]float64{e.Range, 0, 1})
}
func (e *OuterGlow) reach() int { return int(e.Size*(1.5+e.Spread)) + 3 }
func (e *OuterGlow) effectParams() []oneimage.Param {
	return append(commonParams(&e.EffectCommon, e.EffectKind()), oneimage.Param{Name: "size", Value: e.Size}, oneimage.Param{Name: "spread", Value: e.Spread}, oneimage.Param{Name: "range", Value: e.Range})
}
func (e *OuterGlow) clone() LayerEffect {
	c := *e
	c.Contour = append(EffectContour(nil), e.Contour...)
	c.Gradient = e.Gradient.clone()
	return &c
}

// InnerGlow is a glow inside the shape, from its edge (Source "edge") or its
// centre ("center"). Defaults: Screen, 75%, light yellow, size 5, choke 0.
type InnerGlow struct {
	EffectCommon
	// Size is the blur radius in pixels, 0..250.
	Size float64
	// Choke is 0..1: how much of the blur stays solid.
	Choke float64
	// Range is 0..1: how much of the falloff the contour applies to.
	Range float64
	// Source is where the glow starts: "edge" or "center".
	Source string
	// Contour remaps the falloff; nil is linear.
	Contour EffectContour
	// Gradient colours the glow by its falloff; nil uses Color.
	Gradient *EffectGradient
}

// NewInnerGlow returns an inner glow with Photoshop's defaults.
func NewInnerGlow() *InnerGlow {
	return &InnerGlow{EffectCommon: EffectCommon{Blend: oneimage.BlendScreen, Opacity: .75, Color: color.NRGBA{255, 255, 190, 255}}, Size: 5, Range: 1, Source: "edge"}
}

// EffectKind returns "inner-glow".
func (*InnerGlow) EffectKind() string { return "inner-glow" }
func (e *InnerGlow) validate() error {
	if e.Source != "edge" && e.Source != "center" {
		return fmt.Errorf("%w: inner glow source is \"edge\" or \"center\"", oneimage.ErrOperation)
	}
	if err := e.Contour.validate(); err != nil {
		return err
	}
	if err := e.Gradient.validate(); err != nil {
		return err
	}
	return effectCheck(&e.EffectCommon, [3]float64{e.Size, 0, 250}, [3]float64{e.Choke, 0, 1}, [3]float64{e.Range, 0, 1})
}
func (e *InnerGlow) reach() int { return int(e.Size*1.5) + 3 }
func (e *InnerGlow) effectParams() []oneimage.Param {
	return append(commonParams(&e.EffectCommon, e.EffectKind()), oneimage.Param{Name: "size", Value: e.Size}, oneimage.Param{Name: "choke", Value: e.Choke}, oneimage.Param{Name: "source", Value: e.Source})
}
func (e *InnerGlow) clone() LayerEffect {
	c := *e
	c.Contour = append(EffectContour(nil), e.Contour...)
	c.Gradient = e.Gradient.clone()
	return &c
}

// Stroke outlines the shape: Position "outside", "inside" or "center". It is
// painted with Color, or with Gradient or PatternFill when set. Defaults:
// Normal, 100%, black, 3 pixels, outside.
type Stroke struct {
	EffectCommon
	// Size is the stroke width in pixels, 0..250.
	Size float64
	// Position is "outside", "inside" or "center".
	Position string
	// Gradient paints the stroke with a gradient when set.
	Gradient *GradientFill
	// PatternFill paints the stroke with a pattern when set.
	PatternFill *PatternFill
}

// NewStroke returns a stroke with Photoshop's defaults.
func NewStroke() *Stroke {
	return &Stroke{EffectCommon: EffectCommon{Opacity: 1, Color: color.NRGBA{A: 255}}, Size: 3, Position: "outside"}
}

// EffectKind returns "stroke".
func (*Stroke) EffectKind() string { return "stroke" }
func (e *Stroke) validate() error {
	if e.Position != "outside" && e.Position != "inside" && e.Position != "center" {
		return fmt.Errorf("%w: stroke position is outside, inside or center", oneimage.ErrOperation)
	}
	if err := e.Gradient.validate(); err != nil {
		return err
	}
	if err := e.PatternFill.validate(); err != nil {
		return err
	}
	return effectCheck(&e.EffectCommon, [3]float64{e.Size, 0, 250})
}
func (e *Stroke) reach() int { return int(e.Size) + 3 }
func (e *Stroke) effectParams() []oneimage.Param {
	return append(commonParams(&e.EffectCommon, e.EffectKind()), oneimage.Param{Name: "size", Value: e.Size}, oneimage.Param{Name: "position", Value: e.Position})
}
func (e *Stroke) clone() LayerEffect {
	c := *e
	c.Gradient = e.Gradient.clone()
	c.PatternFill = e.PatternFill.clone()
	return &c
}

// ColorOverlay recolours the shape. Defaults: Normal, 100%, black.
type ColorOverlay struct{ EffectCommon }

// NewColorOverlay returns a colour overlay with Photoshop's defaults.
func NewColorOverlay() *ColorOverlay {
	return &ColorOverlay{EffectCommon{Opacity: 1, Color: color.NRGBA{A: 255}}}
}

// EffectKind returns "color-overlay".
func (*ColorOverlay) EffectKind() string { return "color-overlay" }
func (e *ColorOverlay) validate() error  { return effectCheck(&e.EffectCommon) }
func (e *ColorOverlay) reach() int       { return 0 }
func (e *ColorOverlay) effectParams() []oneimage.Param {
	return commonParams(&e.EffectCommon, e.EffectKind())
}
func (e *ColorOverlay) clone() LayerEffect { c := *e; return &c }

// GradientOverlay paints a gradient over the shape.
type GradientOverlay struct {
	EffectCommon
	// Fill is the gradient laid over the shape.
	Fill GradientFill
}

// NewGradientOverlay returns a gradient overlay of fill with Normal, 100%.
func NewGradientOverlay(fill GradientFill) *GradientOverlay {
	return &GradientOverlay{EffectCommon{Opacity: 1, Color: color.NRGBA{A: 255}}, fill}
}

// NewGradientFill returns a linear, unreversed fill of g at scale 1, laid
// on the layer (AlignWithLayer is set, as Photoshop's default is).
func NewGradientFill(g EffectGradient) GradientFill {
	return GradientFill{Gradient: g, Style: GradientLinear, Scale: 1, AlignWithLayer: true}
}

// EffectKind returns "gradient-overlay".
func (*GradientOverlay) EffectKind() string { return "gradient-overlay" }
func (e *GradientOverlay) validate() error {
	if err := e.Fill.validate(); err != nil {
		return err
	}
	return effectCheck(&e.EffectCommon)
}
func (e *GradientOverlay) reach() int { return 0 }
func (e *GradientOverlay) effectParams() []oneimage.Param {
	return append(commonParams(&e.EffectCommon, e.EffectKind()), oneimage.Param{Name: "style", Value: string(e.Fill.Style)}, oneimage.Param{Name: "angle", Value: e.Fill.Angle})
}
func (e *GradientOverlay) clone() LayerEffect { c := *e; c.Fill = *e.Fill.clone(); return &c }

// PatternOverlay tiles a pattern over the shape.
type PatternOverlay struct {
	EffectCommon
	// Fill is the pattern laid over the shape.
	Fill PatternFill
}

// NewPatternOverlay returns a pattern overlay with Normal, 100%, scale 1.
func NewPatternOverlay(p EffectPattern) *PatternOverlay {
	return &PatternOverlay{EffectCommon{Opacity: 1, Color: color.NRGBA{A: 255}}, PatternFill{Pattern: p, Scale: 1, LinkWithLayer: true}}
}

// EffectKind returns "pattern-overlay".
func (*PatternOverlay) EffectKind() string { return "pattern-overlay" }
func (e *PatternOverlay) validate() error {
	if err := e.Fill.validate(); err != nil {
		return err
	}
	return effectCheck(&e.EffectCommon)
}
func (e *PatternOverlay) reach() int { return 0 }
func (e *PatternOverlay) effectParams() []oneimage.Param {
	return append(commonParams(&e.EffectCommon, e.EffectKind()), oneimage.Param{Name: "scale", Value: e.Fill.Scale})
}
func (e *PatternOverlay) clone() LayerEffect { c := *e; c.Fill = *e.Fill.clone(); return &c }

// Satin shades the inside of the shape with interlocking ripples. Defaults:
// Multiply, 50%, black, angle 19, distance 11, size 14, inverted.
type Satin struct {
	EffectCommon
	// Angle is the direction of the ripples in degrees.
	Angle float64
	// Distance is the offset of the ripples in pixels, 0..30000.
	Distance float64
	// Size is the blur radius in pixels, 0..250.
	Size float64
	// Inverted flips the shading.
	Inverted bool
	// Contour remaps the falloff; nil is linear.
	Contour EffectContour
}

// NewSatin returns a satin effect with Photoshop's defaults.
func NewSatin() *Satin {
	return &Satin{EffectCommon: EffectCommon{Blend: oneimage.BlendMultiply, Opacity: .5, Color: color.NRGBA{A: 255}}, Angle: 19, Distance: 11, Size: 14, Inverted: true}
}

// EffectKind returns "satin".
func (*Satin) EffectKind() string { return "satin" }
func (e *Satin) validate() error {
	if err := e.Contour.validate(); err != nil {
		return err
	}
	return effectCheck(&e.EffectCommon, [3]float64{e.Size, 0, 250}, [3]float64{e.Distance, 0, 30000})
}
func (e *Satin) reach() int { return int(e.Distance+e.Size*1.5) + 3 }
func (e *Satin) effectParams() []oneimage.Param {
	return append(commonParams(&e.EffectCommon, e.EffectKind()), oneimage.Param{Name: "angle", Value: e.Angle}, oneimage.Param{Name: "distance", Value: e.Distance},
		oneimage.Param{Name: "size", Value: e.Size}, oneimage.Param{Name: "inverted", Value: e.Inverted})
}
func (e *Satin) clone() LayerEffect {
	c := *e
	c.Contour = append(EffectContour(nil), e.Contour...)
	return &c
}

// BevelEmboss lights the shape as a height field. Style is "outer-bevel",
// "inner-bevel", "emboss", "pillow-emboss" or "stroke-emboss"; Technique
// "smooth", "chisel-hard" or "chisel-soft". Depth 0..10, Size 0..250,
// Soften 0..16 pixels, Angle and Altitude of the light in degrees, Up
// raises (false sinks) the surface. The highlight and shadow have their own
// blend mode, colour and opacity; the embedded EffectCommon's Opacity scales
// both, and its Blend and Color are not used. Defaults: inner bevel, smooth,
// depth 1, size 5, angle 120, altitude 30, highlight white Screen 75%,
// shadow black Multiply 75%.
type BevelEmboss struct {
	EffectCommon
	// Style is "outer-bevel", "inner-bevel", "emboss", "pillow-emboss" or
	// "stroke-emboss".
	Style string
	// Technique is "smooth", "chisel-hard" or "chisel-soft".
	Technique string
	// Depth is the strength, 0..10.
	Depth float64
	// Size is the bevel width in pixels, 0..250.
	Size float64
	// Soften is the blur of the height field in pixels, 0..16.
	Soften float64
	// Angle is the direction of the light in degrees.
	Angle float64
	// Altitude is the height of the light above the surface in degrees.
	Altitude float64
	// Up raises the surface; false sinks it.
	Up bool
	// HighlightBlend is how the lit side combines with what is below it.
	HighlightBlend oneimage.BlendMode
	// HighlightColor is the lit side's colour.
	HighlightColor color.NRGBA
	// HighlightOpacity is its opacity, 0..1.
	HighlightOpacity float64
	// ShadowBlend is how the shaded side combines with what is below it.
	ShadowBlend oneimage.BlendMode
	// ShadowColor is the shaded side's colour.
	ShadowColor color.NRGBA
	// ShadowOpacity is its opacity, 0..1.
	ShadowOpacity float64
	// Contour remaps the falloff; nil is linear.
	Contour EffectContour
}

// NewBevelEmboss returns a bevel with Photoshop's defaults.
func NewBevelEmboss() *BevelEmboss {
	return &BevelEmboss{EffectCommon: EffectCommon{Opacity: 1, Color: color.NRGBA{A: 255}}, Style: "inner-bevel", Technique: "smooth",
		Depth: 1, Size: 5, Angle: 120, Altitude: 30, Up: true,
		HighlightBlend: oneimage.BlendScreen, HighlightColor: color.NRGBA{255, 255, 255, 255}, HighlightOpacity: .75,
		ShadowBlend: oneimage.BlendMultiply, ShadowColor: color.NRGBA{A: 255}, ShadowOpacity: .75}
}

// EffectKind returns "bevel-emboss".
func (*BevelEmboss) EffectKind() string { return "bevel-emboss" }
func (e *BevelEmboss) validate() error {
	switch e.Style {
	case "outer-bevel", "inner-bevel", "emboss", "pillow-emboss", "stroke-emboss":
	default:
		return fmt.Errorf("%w: unknown bevel style %q", oneimage.ErrOperation, e.Style)
	}
	switch e.Technique {
	case "smooth", "chisel-hard", "chisel-soft":
	default:
		return fmt.Errorf("%w: unknown bevel technique %q", oneimage.ErrOperation, e.Technique)
	}
	if err := e.Contour.validate(); err != nil {
		return err
	}
	if e.HighlightBlend > lastBlendMode || e.ShadowBlend > lastBlendMode ||
		!(e.HighlightOpacity >= 0 && e.HighlightOpacity <= 1 && e.ShadowOpacity >= 0 && e.ShadowOpacity <= 1) {
		return fmt.Errorf("%w: bevel highlight or shadow outside its range", oneimage.ErrOperation)
	}
	return effectCheck(&e.EffectCommon, [3]float64{e.Depth, 0, 10}, [3]float64{e.Size, 0, 250}, [3]float64{e.Soften, 0, 16},
		[3]float64{e.Altitude, 0, 90})
}
func (e *BevelEmboss) reach() int { return int(math.Ceil(math.Max(e.Size, 1)+3.5*e.bevelSoft())) + 4 }

// bevelSoft is the standard deviation of the blur applied to the height
// field: the technique's own smoothing plus the soften setting.
func (e *BevelEmboss) bevelSoft() float64 {
	switch e.Technique {
	case "smooth":
		return 0.2*math.Max(e.Size, 1) + e.Soften*0.41
	case "chisel-soft":
		return 0.5 + e.Soften*0.41
	}
	return e.Soften * 0.41
}
func (e *BevelEmboss) effectParams() []oneimage.Param {
	return append(commonParams(&e.EffectCommon, e.EffectKind()), oneimage.Param{Name: "style", Value: e.Style}, oneimage.Param{Name: "technique", Value: e.Technique},
		oneimage.Param{Name: "depth", Value: e.Depth}, oneimage.Param{Name: "size", Value: e.Size}, oneimage.Param{Name: "soften", Value: e.Soften}, oneimage.Param{Name: "angle", Value: e.Angle},
		oneimage.Param{Name: "altitude", Value: e.Altitude}, oneimage.Param{Name: "up", Value: e.Up})
}
func (e *BevelEmboss) clone() LayerEffect {
	c := *e
	c.Contour = append(EffectContour(nil), e.Contour...)
	return &c
}

// Validate checks the style: at most [MaxLayerStyleEffects] effects, no nil
// effect, every value in its range. Errors match [ErrOperation].
func (s *LayerStyle) Validate() error {
	if s == nil {
		return nil
	}
	if len(s.Effects) > MaxLayerStyleEffects {
		return &oneimage.LimitError{Limit: "layer style effects", Max: MaxLayerStyleEffects}
	}
	for _, e := range s.Effects {
		if e == nil {
			return fmt.Errorf("%w: a style has a nil effect", oneimage.ErrOperation)
		}
		if err := e.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (s *LayerStyle) clone() *LayerStyle {
	if s == nil {
		return nil
	}
	c := *s
	c.Effects = make([]LayerEffect, len(s.Effects))
	for i, e := range s.Effects {
		c.Effects[i] = e.clone()
	}
	return &c
}

// reach is how far beyond its shape the style can change pixels.
func (s *LayerStyle) reach() int {
	if s == nil {
		return 0
	}
	r := 0
	for _, e := range s.Effects {
		if !e.common().Disabled {
			r = max(r, e.reach())
		}
	}
	return r
}

func (s *LayerStyle) describe() []oneimage.Param {
	ps := []oneimage.Param{{Name: "style.effects", Value: int64(len(s.Effects))}, {Name: "style.shape-from-mask", Value: s.ShapeFromMask}}
	for i, e := range s.Effects {
		for _, p := range e.effectParams() {
			ps = append(ps, oneimage.Param{Name: fmt.Sprintf("style.%d.%s", i, p.Name), Value: p.Value})
		}
	}
	return ps
}
