package oneimage

import (
	"fmt"
	"image"
	"image/color"
	"math"
)

// Brush supplies the colour of the pixels a fill or stroke covers, one row at
// a time. It never sees geometry: the rasteriser decides how much of each
// pixel is covered and the brush says what colour goes there.
//
// A Brush works in the pixel grid of the image it paints and does not move
// with the shape, so two fills with one brush line up. Implement the
// interface to paint something the built-in brushes do not; FillRow may be
// called for different rows concurrently in later versions and must give the
// same numbers for the same pixel every time.
type Brush interface {
	// FillRow writes straight (not premultiplied) RGBA floats in 0..1, in the
	// image's own encoded values, for the run of len(rgba)/4 pixels that starts
	// at column x of row y. Rows are asked for at any coordinate; a brush must
	// not panic or produce NaN for any of them.
	FillRow(x, y int, rgba []float32)
}

// BackdropBrush is a Brush that needs the pixels already there, as Recolor
// does.
type BackdropBrush interface {
	Brush
	// FillRowOver is FillRow with the backdrop of the same run (straight RGBA
	// floats in the image's encoded values) passed in.
	FillRowOver(x, y int, backdrop, rgba []float32)
}

// SolidColorBrush is implemented by one-colour brushes; the engine then skips
// the per-row call.
type SolidColorBrush interface {
	Brush
	// SolidColor returns the colour (straight RGBA, 0..1) and true.
	SolidColor() ([4]float32, bool)
}

// brushPainter is how the engine drives the built-in brushes: colours in the
// working space (linear light when linear is set), with the backdrop in the
// same space.
type brushPainter interface {
	paintRow(x, y int, backdrop []float32, out []float32, linear bool)
}

// Vec2 is a point or vector in pixel coordinates.
type Vec2 struct{ X, Y float64 }

// Matrix3x2 is a row-vector affine map: a point (x, y) goes to
// (x*M[0] + y*M[2] + M[4], x*M[1] + y*M[3] + M[5]).
type Matrix3x2 [6]float64

// IdentityMatrix is the map that changes nothing.
var IdentityMatrix = Matrix3x2{1, 0, 0, 1, 0, 0}

// TranslationMatrix moves points by (dx, dy).
func TranslationMatrix(dx, dy float64) Matrix3x2 { return Matrix3x2{1, 0, 0, 1, dx, dy} }

// ScaleMatrix scales about the origin.
func ScaleMatrix(sx, sy float64) Matrix3x2 { return Matrix3x2{sx, 0, 0, sy, 0, 0} }

// RotationMatrix turns points clockwise on screen (y down) by degrees about
// (cx, cy).
func RotationMatrix(degrees, cx, cy float64) Matrix3x2 {
	a := degrees * math.Pi / 180
	c, s := math.Cos(a), math.Sin(a)
	return Matrix3x2{c, s, -s, c, cx - cx*c + cy*s, cy - cx*s - cy*c}
}

// Mul returns the map that applies m first and then n.
func (m Matrix3x2) Mul(n Matrix3x2) Matrix3x2 {
	return Matrix3x2{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

// Apply maps a point.
func (m Matrix3x2) Apply(p Vec2) Vec2 {
	return Vec2{p.X*m[0] + p.Y*m[2] + m[4], p.X*m[1] + p.Y*m[3] + m[5]}
}

// Invert returns the inverse map and false when m is singular or not finite.
func (m Matrix3x2) Invert() (Matrix3x2, bool) {
	det := m[0]*m[3] - m[1]*m[2]
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return Matrix3x2{}, false
	}
	i0, i1, i2, i3 := m[3]/det, -m[1]/det, -m[2]/det, m[0]/det
	r := Matrix3x2{i0, i1, i2, i3, -(m[4]*i0 + m[5]*i2), -(m[4]*i1 + m[5]*i3)}
	for _, v := range r {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return Matrix3x2{}, false
		}
	}
	return r, true
}

func (m Matrix3x2) finite() bool {
	for _, v := range m {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// Repetition says what a gradient does for positions outside 0..1.
type Repetition uint8

// Gradient repetitions.
const (
	// GradientClamp extends the first and last colours.
	GradientClamp Repetition = iota
	// GradientRepeat starts over every unit, negative positions too.
	GradientRepeat
	// GradientReflect runs back and forth.
	GradientReflect
	// GradientDontFill leaves positions outside 0..1 transparent (both ends
	// inclusive).
	GradientDontFill
)

// Sampling is how an image brush reads its source.
type Sampling uint8

// Samplings.
const (
	// SampleNearest takes the source pixel under the centre of each pixel.
	SampleNearest Sampling = iota
	// SampleBilinear blends the four source pixels around the centre, on
	// premultiplied colour; tiles wrap without a seam, and an untiled
	// source fades over half a source pixel at its edge.
	SampleBilinear
)

// HatchStyle is one of the built-in 4 by 4 cell patterns.
type HatchStyle uint8

// Hatch styles.
const (
	HatchHorizontal HatchStyle = iota
	HatchVertical
	HatchForwardDiagonal
	HatchBackwardDiagonal
	HatchPercent10
	HatchPercent20
	HatchMin
)

// Stop is a colour at a position along a gradient.
type Stop struct {
	Position float64
	Color    color.NRGBA
}

// BrushOption adjusts a brush constructor; options a constructor has no use
// for are ignored.
type BrushOption func(*brushOpts)

type brushOpts struct {
	repetition  Repetition
	straight    bool
	transform   Matrix3x2
	hasTrans    bool
	focal       Vec2
	focalRadius float64
	hasFocal    bool
	squared     bool
	sampling    Sampling
	region      image.Rectangle
	hasRegion   bool
	offX, offY  float64
	noTile      bool
	centre      Vec2
	centreCol   color.NRGBA
	hasCentre   bool
}

// WithRepetition sets what a gradient does outside 0..1 (default
// [GradientClamp]).
func WithRepetition(r Repetition) BrushOption { return func(o *brushOpts) { o.repetition = r } }

// WithStraightBlend makes a gradient blend straight (not premultiplied)
// colours. By default stops blend premultiplied by alpha, so red fading to
// transparent blue stays red as it fades; straight blending passes through
// purple. The two agree when every stop is opaque.
func WithStraightBlend() BrushOption { return func(o *brushOpts) { o.straight = true } }

// WithBrushTransform places the brush's own space in the image by an affine
// map: the position of a pixel is that of its centre taken back through the
// inverse. Gradients take their geometry in gradient space, patterns and
// image brushes their cells and source pixels. The default is the identity.
func WithBrushTransform(m Matrix3x2) BrushOption {
	return func(o *brushOpts) { o.transform, o.hasTrans = m, true }
}

// WithFocal makes a radial gradient a two-circle gradient (SVG 2): the colour
// position is where the circle growing linearly from (focal, focalRadius) to
// the gradient's own circle passes through the pixel, the larger position
// with a non-negative radius winning. A focal circle outside the end circle
// makes a cone, outside which pixels are transparent.
func WithFocal(focal Vec2, focalRadius float64) BrushOption {
	return func(o *brushOpts) { o.focal, o.focalRadius, o.hasFocal = focal, focalRadius, true }
}

// WithSquaredDistance makes an elliptic gradient use the square of the
// normalised distance as the position.
func WithSquaredDistance() BrushOption { return func(o *brushOpts) { o.squared = true } }

// WithSampling sets how an image brush reads its source (default
// [SampleNearest]).
func WithSampling(s Sampling) BrushOption { return func(o *brushOpts) { o.sampling = s } }

// WithSourceRegion limits an image brush to a rectangle of its source.
func WithSourceRegion(r image.Rectangle) BrushOption {
	return func(o *brushOpts) { o.region, o.hasRegion = r, true }
}

// WithSourceOffset moves an image brush's source by (dx, dy) pixels (after the
// brush transform).
func WithSourceOffset(dx, dy float64) BrushOption {
	return func(o *brushOpts) { o.offX, o.offY = dx, dy }
}

// WithoutTiling places an image brush's source once instead of repeating it.
func WithoutTiling() BrushOption { return func(o *brushOpts) { o.noTile = true } }

// WithPathGradientCentre sets the point and colour a path gradient blends
// towards; by default the centroid of the points and the mean of the colours.
func WithPathGradientCentre(p Vec2, c color.NRGBA) BrushOption {
	return func(o *brushOpts) { o.centre, o.centreCol, o.hasCentre = p, c, true }
}

func brushErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrOperation, fmt.Sprintf(format, args...))
}

func finite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

func nrgbaF(c color.NRGBA) [4]float32 {
	// Multiply by the reciprocal, as pixel loading does, so a colour and the same
	// 8-bit pixel give identical floats.
	const k = float32(1.0 / 255)
	return [4]float32{float32(c.R) * k, float32(c.G) * k, float32(c.B) * k, float32(c.A) * k}
}

func newBrushOpts(opts []BrushOption) brushOpts {
	o := brushOpts{transform: IdentityMatrix}
	for _, f := range opts {
		if f != nil {
			f(&o)
		}
	}
	return o
}

// inverse returns the pixel-to-brush-space map.
func (o *brushOpts) inverse() (Matrix3x2, error) {
	if !o.transform.finite() {
		return Matrix3x2{}, brushErr("brush transform is not finite")
	}
	inv, ok := o.transform.Invert()
	if !ok {
		return Matrix3x2{}, brushErr("brush transform is singular")
	}
	return inv, nil
}

// ---------------------------------------------------------------- solid

type solidBrush struct{ c [4]float32 }

// SolidBrush paints one colour.
func SolidBrush(c color.NRGBA) Brush { return &solidBrush{nrgbaF(c)} }

func (b *solidBrush) SolidColor() ([4]float32, bool) { return b.c, true }

func (b *solidBrush) FillRow(x, y int, rgba []float32) { b.paintRow(x, y, nil, rgba, false) }

func (b *solidBrush) paintRow(_, _ int, _ []float32, out []float32, linear bool) {
	c := b.c
	if linear {
		c[0], c[1], c[2] = drawToLinear(c[0]), drawToLinear(c[1]), drawToLinear(c[2])
	}
	for i := 0; i+3 < len(out); i += 4 {
		out[i], out[i+1], out[i+2], out[i+3] = c[0], c[1], c[2], c[3]
	}
}

// ---------------------------------------------------------------- pattern, hatch

type cellBrush struct {
	cells  [][]bool
	fg, bg [4]float32
	inv    Matrix3x2
	ch, cw int
}

// PatternBrush tiles a two-colour bitmap. cells is indexed [row][column]; every
// row must have the same non-zero length. Each pixel takes the cell under its
// centre in pattern space (see [WithBrushTransform]), without smoothing.
func PatternBrush(cells [][]bool, foreground, background color.NRGBA, opts ...BrushOption) (Brush, error) {
	if len(cells) == 0 || len(cells[0]) == 0 || len(cells) > 4096 {
		return nil, brushErr("a pattern needs between 1 and 4096 rows of cells")
	}
	w := len(cells[0])
	cp := make([][]bool, len(cells))
	for i, r := range cells {
		if len(r) != w || w > 4096 {
			return nil, brushErr("pattern rows must all have the same length (at most 4096)")
		}
		cp[i] = append([]bool(nil), r...)
	}
	o := newBrushOpts(opts)
	inv, err := o.inverse()
	if err != nil {
		return nil, err
	}
	return &cellBrush{cells: cp, fg: nrgbaF(foreground), bg: nrgbaF(background), inv: inv, ch: len(cp), cw: w}, nil
}

// HatchBrush tiles one of the built-in 4 by 4 hatch patterns: foreground where
// the style draws, background elsewhere (transparent black by default).
func HatchBrush(style HatchStyle, foreground, background color.NRGBA, opts ...BrushOption) (Brush, error) {
	if style > HatchMin {
		return nil, brushErr("unknown hatch style %d", style)
	}
	cells := make([][]bool, 4)
	for y := range cells {
		cells[y] = make([]bool, 4)
		for x := range cells[y] {
			switch style {
			case HatchHorizontal:
				cells[y][x] = y == 1
			case HatchVertical:
				cells[y][x] = x == 1
			case HatchForwardDiagonal:
				cells[y][x] = (x+y)%4 == 3
			case HatchBackwardDiagonal:
				cells[y][x] = (x-y+4)%4 == 0
			case HatchPercent10:
				cells[y][x] = (x == 0 && y == 0) || (x == 2 && y == 2)
			case HatchPercent20:
				cells[y][x] = (x == 0 && y%2 == 0) || (x == 2 && y%2 == 1)
			case HatchMin:
				cells[y][x] = y == 3
			}
		}
	}
	return PatternBrush(cells, foreground, background, opts...)
}

func (b *cellBrush) FillRow(x, y int, rgba []float32) { b.paintRow(x, y, nil, rgba, false) }

func (b *cellBrush) paintRow(x, y int, _ []float32, out []float32, linear bool) {
	n := len(out) / 4
	fy := float64(y) + 0.5
	for i := 0; i < n; i++ {
		fx := float64(x+i) + 0.5
		u := fx*b.inv[0] + fy*b.inv[2] + b.inv[4]
		v := fx*b.inv[1] + fy*b.inv[3] + b.inv[5]
		c := b.bg
		if cx, ok := cellIndex(u, b.cw); ok {
			if cy, ok := cellIndex(v, b.ch); ok && b.cells[cy][cx] {
				c = b.fg
			}
		}
		out[4*i], out[4*i+1], out[4*i+2], out[4*i+3] = c[0], c[1], c[2], c[3]
	}
	if linear {
		drawRowToLinear(out, n)
	}
}

// cellIndex is floor(v) modulo n; ok is false for coordinates that are not
// usable (NaN, or so large the cell is meaningless).
func cellIndex(v float64, n int) (int, bool) {
	if !(math.Abs(v) < 1<<52) {
		return 0, false
	}
	f := int64(math.Floor(v)) % int64(n)
	if f < 0 {
		f += int64(n)
	}
	return int(f), true
}

// ---------------------------------------------------------------- image

type imageBrush struct {
	pix        []float32 // premultiplied RGBA, row major
	straight   []float32
	w, h       int
	inv        Matrix3x2
	offX, offY float64
	tile       bool
	bilinear   bool
}

// MaxImageBrushPixels bounds the source region of an image brush.
const MaxImageBrushPixels = 1 << 26

// ImageBrush paints with the pixels of src, repeated (or placed once with
// [WithoutTiling]). The source is read once, at construction, as straight
// RGBA; a region over 2^26 pixels is refused. Anchoring is in the image: the
// source's top-left pixel sits at the image origin plus [WithSourceOffset].
func ImageBrush(src image.Image, opts ...BrushOption) (Brush, error) {
	if src == nil {
		return nil, brushErr("image brush without a source")
	}
	o := newBrushOpts(opts)
	inv, err := o.inverse()
	if err != nil {
		return nil, err
	}
	r := src.Bounds()
	if o.hasRegion {
		r = o.region.Add(src.Bounds().Min).Intersect(src.Bounds())
	}
	if r.Empty() {
		return nil, brushErr("image brush region is empty")
	}
	if int64(r.Dx())*int64(r.Dy()) > MaxImageBrushPixels {
		return nil, &LimitError{Limit: "image brush pixels", Value: int64(r.Dx()) * int64(r.Dy()), Max: MaxImageBrushPixels}
	}
	if !finite(o.offX, o.offY) {
		return nil, brushErr("image brush offset is not finite")
	}
	pm := FromImage(src)
	if pm == nil {
		return nil, errNoPixels()
	}
	q, err := pm.Convert(RGBA8)
	if err != nil {
		return nil, err
	}
	w, h := r.Dx(), r.Dy()
	b := &imageBrush{pix: make([]float32, 4*w*h), straight: make([]float32, 4*w*h), w: w, h: h, inv: inv,
		offX: o.offX, offY: o.offY, tile: !o.noTile, bilinear: o.sampling == SampleBilinear}
	for y := 0; y < h; y++ {
		row := q.Row8(r.Min.Y + y)
		for x := 0; x < w; x++ {
			px := row[(r.Min.X+x)*4 : (r.Min.X+x)*4+4]
			a := float32(px[3]) / 255
			for c := 0; c < 3; c++ {
				v := float32(px[c]) / 255
				b.straight[4*(y*w+x)+c] = v
				b.pix[4*(y*w+x)+c] = v * a
			}
			b.straight[4*(y*w+x)+3] = a
			b.pix[4*(y*w+x)+3] = a
		}
	}
	return b, nil
}

func (b *imageBrush) FillRow(x, y int, rgba []float32) { b.paintRow(x, y, nil, rgba, false) }

func (b *imageBrush) paintRow(x, y int, _ []float32, out []float32, linear bool) {
	n := len(out) / 4
	fy := float64(y) + 0.5
	for i := 0; i < n; i++ {
		fx := float64(x+i) + 0.5
		u := fx*b.inv[0] + fy*b.inv[2] + b.inv[4] - b.offX
		v := fx*b.inv[1] + fy*b.inv[3] + b.inv[5] - b.offY
		o := out[4*i : 4*i+4]
		o[0], o[1], o[2], o[3] = 0, 0, 0, 0
		if !(math.Abs(u) < 1<<40 && math.Abs(v) < 1<<40) {
			continue
		}
		if !b.bilinear {
			ix, iy := int64(math.Floor(u)), int64(math.Floor(v))
			if b.tile {
				ix, iy = mod64(ix, b.w), mod64(iy, b.h)
			} else if ix < 0 || iy < 0 || ix >= int64(b.w) || iy >= int64(b.h) {
				continue
			}
			copy(o, b.straight[4*(int(iy)*b.w+int(ix)):4*(int(iy)*b.w+int(ix))+4])
			continue
		}
		uu, vv := u-0.5, v-0.5
		x0, y0 := math.Floor(uu), math.Floor(vv)
		fxr, fyr := float32(uu-x0), float32(vv-y0)
		var acc [4]float32
		for k := 0; k < 4; k++ {
			dx, dy := int64(k&1), int64(k>>1)
			wt := (1 - fxr + float32(dx)*(2*fxr-1)) * (1 - fyr + float32(dy)*(2*fyr-1))
			ix, iy := int64(x0)+dx, int64(y0)+dy
			if b.tile {
				ix, iy = mod64(ix, b.w), mod64(iy, b.h)
			} else if ix < 0 || iy < 0 || ix >= int64(b.w) || iy >= int64(b.h) {
				continue
			}
			s := b.pix[4*(int(iy)*b.w+int(ix)) : 4*(int(iy)*b.w+int(ix))+4]
			acc[0] += wt * s[0]
			acc[1] += wt * s[1]
			acc[2] += wt * s[2]
			acc[3] += wt * s[3]
		}
		if acc[3] > 0 {
			o[0], o[1], o[2], o[3] = acc[0]/acc[3], acc[1]/acc[3], acc[2]/acc[3], acc[3]
		}
	}
	if linear {
		drawRowToLinear(out, n)
	}
}

func mod64(v int64, n int) int64 {
	m := v % int64(n)
	if m < 0 {
		m += int64(n)
	}
	return m
}

// ---------------------------------------------------------------- recolor

type recolorBrush struct {
	src, tgt [4]float32
	thresh   float32
}

// RecolorBrush paints the target colour where the pixels already there are
// close to the source colour. With d the Euclidean distance between a pixel
// and source over straight R, G, B, A in 0..1, the strength is
// max(0, 1 - d*d / (4*threshold)): 1 for an exact match, 0 from
// d = 2*sqrt(threshold); the pixel then becomes the target painted with its
// alpha times that strength. A threshold of 0 changes exact matches only.
// In a linear-light fill the comparison happens in linear light.
func RecolorBrush(source, target color.NRGBA, threshold float64) (Brush, error) {
	if !(threshold >= 0) || math.IsInf(threshold, 0) {
		return nil, brushErr("recolor threshold must be a number of 0 or more")
	}
	return &recolorBrush{nrgbaF(source), nrgbaF(target), float32(threshold)}, nil
}

// FillRow without a backdrop paints nothing: the brush is defined by the
// pixels under it.
func (b *recolorBrush) FillRow(x, y int, rgba []float32) { clear(rgba) }

func (b *recolorBrush) FillRowOver(x, y int, backdrop, rgba []float32) {
	b.paintRow(x, y, backdrop, rgba, false)
}

func (b *recolorBrush) paintRow(_, _ int, backdrop []float32, out []float32, linear bool) {
	src, tgt := b.src, b.tgt
	if linear {
		for c := 0; c < 3; c++ {
			src[c], tgt[c] = drawToLinear(src[c]), drawToLinear(tgt[c])
		}
	}
	if backdrop == nil {
		clear(out)
		return
	}
	for i := 0; i+3 < len(out); i += 4 {
		var d2 float32
		for c := 0; c < 4; c++ {
			d := backdrop[i+c] - src[c]
			d2 += d * d
		}
		var s float32
		if b.thresh > 0 {
			s = max(0, 1-d2/(4*b.thresh))
		} else if d2 < 1e-9 { // float rounding of the backdrop (unpremultiplying) must not break an exact match
			s = 1
		}
		out[i], out[i+1], out[i+2], out[i+3] = tgt[0], tgt[1], tgt[2], tgt[3]*s
	}
}
