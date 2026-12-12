package oneimage

import (
	"fmt"
	"image/color"

	"recursiveai.org/go/oneimage/internal/geom"
)

// StrokeJoin is the shape of a stroke's corners.
type StrokeJoin uint8

// Stroke joins. A miter longer than MiterLimit times half the width is cut
// to a bevel (SVG 1.1 section 11.4.4). JoinSquare is the library's own join:
// the corner is cut flat at half the width from the vertex, so it covers more
// than a bevel and less than a miter.
const (
	JoinMiter  = StrokeJoin(geom.JoinMiter)
	JoinRound  = StrokeJoin(geom.JoinRound)
	JoinBevel  = StrokeJoin(geom.JoinBevel)
	JoinSquare = StrokeJoin(geom.JoinSquare)
)

// StrokeCap is the shape of the open ends of a stroke and of every dash.
type StrokeCap uint8

// Stroke caps (SVG 1.1 section 11.4.3). Round and square caps lengthen each
// dash by half the width at both ends; with them a dash of zero length is a
// dot.
const (
	CapButt   = StrokeCap(geom.CapButt)
	CapRound  = StrokeCap(geom.CapRound)
	CapSquare = StrokeCap(geom.CapSquare)
)

// Pen describes how to stroke a path: a brush, a width, and the shape of
// corners, ends and dashes. A Pen is a value; the With methods return a
// changed copy. The zero Pen has no brush and draws nothing; build one with
// [NewPen], [SolidPen] or a preset.
//
// Defaults: width 1, miter joins with a limit of 4, butt caps, no dashes. The
// stroke is centred on the path, half the width each side, and always filled
// with the non-zero rule, so a translucent pen is even where it crosses
// itself. A stroke given a transform is scaled by it, width included.
type Pen struct {
	brush      Brush
	width      float64
	join       StrokeJoin
	cap        StrokeCap
	miter      float64
	dash       []float64
	dashOffset float64
}

// NewPen returns a pen of the given width that paints with brush.
func NewPen(brush Brush, width float64) Pen {
	return Pen{brush: brush, width: width, miter: 4}
}

// SolidPen returns a pen of one colour.
func SolidPen(c color.NRGBA, width float64) Pen { return NewPen(SolidBrush(c), width) }

func presetPen(c color.NRGBA, width float64, units ...float64) Pen {
	p := SolidPen(c, width)
	p.dash = make([]float64, len(units))
	for i, u := range units {
		p.dash[i] = u * width
	}
	return p
}

// DashPen is a solid colour pen with a dash pattern of 3 widths on, 1 off.
func DashPen(c color.NRGBA, width float64) Pen { return presetPen(c, width, 3, 1) }

// DotPen is a solid colour pen with a dash pattern of 1 width on, 1 off.
func DotPen(c color.NRGBA, width float64) Pen { return presetPen(c, width, 1, 1) }

// DashDotPen has the pattern 3 on, 1 off, 1 on, 1 off, in widths.
func DashDotPen(c color.NRGBA, width float64) Pen { return presetPen(c, width, 3, 1, 1, 1) }

// DashDotDotPen has the pattern 3 on, 1 off, 1 on, 1 off, 1 on, 1 off, in
// widths.
func DashDotDotPen(c color.NRGBA, width float64) Pen { return presetPen(c, width, 3, 1, 1, 1, 1, 1) }

// WithBrush returns the pen painting with brush.
func (p Pen) WithBrush(b Brush) Pen { p.brush = b; return p }

// WithWidth returns the pen with the given width. A dash pattern keeps its
// absolute lengths.
func (p Pen) WithWidth(w float64) Pen { p.width = w; return p }

// WithJoin returns the pen with the given corner shape.
func (p Pen) WithJoin(j StrokeJoin) Pen { p.join = j; return p }

// WithCap returns the pen with the given end shape.
func (p Pen) WithCap(c StrokeCap) Pen { p.cap = c; return p }

// WithMiterLimit returns the pen with the given miter limit (at least 1).
func (p Pen) WithMiterLimit(l float64) Pen { p.miter = l; return p }

// WithDash returns the pen with a dash pattern of alternating on and off
// lengths in path units, starting with on; an odd-length pattern is repeated
// once (SVG). The offset moves the start into the pattern and may be
// negative. Every figure restarts the pattern at its start. A nil or empty
// pattern means a solid line.
func (p Pen) WithDash(pattern []float64, offset float64) Pen {
	p.dash = append([]float64(nil), pattern...)
	p.dashOffset = offset
	return p
}

// Width returns the pen's width.
func (p Pen) Width() float64 { return p.width }

func (p Pen) style() (geom.Style, error) {
	if !(p.width >= 0) || p.width > MaxStrokeWidth {
		return geom.Style{}, fmt.Errorf("%w: pen width %v is outside 0..%d", ErrOperation, p.width, MaxStrokeWidth)
	}
	st := geom.Style{Width: p.width, Join: geom.Join(p.join), Cap: geom.Cap(p.cap), MiterLimit: p.miter,
		Dash: p.dash, DashOffset: p.dashOffset}
	if err := st.Validate(); err != nil || p.join > JoinSquare {
		return geom.Style{}, fmt.Errorf("%w: invalid pen (miter limit at least 1, dash lengths of 0 or more with a positive sum, at most %d entries)", ErrOperation, MaxDashEntries)
	}
	return st, nil
}

// Outline returns the stroke of path as a path: closed contours that, filled
// non-zero, cover exactly the stroke (one contour per open figure or dash,
// two per closed figure). Curves are flattened to tolerance first (positive); round joins and caps are exact cubic
// arcs. A width of 0 gives an empty path. Contours may overlap where parts of
// the stroke do; use [Path.Resolve] for non-overlapping polygons.
func (p Path) Outline(pen Pen, tolerance float64) (Path, error) {
	st, err := pen.style()
	if err != nil {
		return Path{}, err
	}
	if err := checkTolerance(tolerance); err != nil {
		return Path{}, err
	}
	fl, err := p.g.Flatten(tolerance, nil)
	if err != nil {
		return Path{}, mapGeomErr(err)
	}
	g, err := geom.Stroke(&fl, st)
	return Path{g}, mapGeomErr(err)
}
