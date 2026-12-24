package metafile

import (
	"context"
	"image"
	"image/color"
	"math"
	"sort"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/text"
)

// fontSettings says where text gets its faces. Metafile text names a face; it is
// looked for in this order: the Collection, then Substitutions (a face name,
// compared ignoring ASCII case, mapped to alternatives tried in order), then
// a small table of common Windows faces and the record's pitch and family,
// then DefaultFamily. Text for which no face is found draws nothing. Installed
// fonts are never read: the library opens no files.
type fontSettings struct {
	// Collection holds the faces to draw with. Nil means none.
	Collection *text.FontCollection
	// Substitutions maps a requested face name to alternatives, tried in order
	// when the Collection lacks the requested face.
	Substitutions map[string][]string
	// DefaultFamily is the last resort; empty means none.
	DefaultFamily string
}

// optionSet is what an [Option] changes: the settings of reading and of
// rendering. A call uses the ones it has a use for and ignores the rest.
type optionSet struct {
	readConfig
	renderConfig
}

type renderConfig struct {
	w, h  int
	noAA  bool
	bg    *color.NRGBA
	fonts fontSettings
}

// WithRenderSize stretches the picture over w by h pixels. Both sides zero (the
// default) is the natural size of the picture (see [Info.Width]); one zero
// side follows the natural aspect ratio, rounded up; a negative side is an
// error wrapping [oneimage.ErrOperation] ([oneimage.FitRenderSize] states the
// rule). Read by Render and RenderContext, and by the registered format.
func WithRenderSize(w, h int) Option {
	return func(c *optionSet) { c.w, c.h = w, h }
}

// WithAntialiasing chooses smooth edges (the default, true) or the hard edges
// GDI draws (false). Read by Render and the registered formats.
func WithAntialiasing(on bool) Option { return func(c *optionSet) { c.noAA = !on } }

// WithBackground paints the picture over a colour; the default is a
// transparent background. Raster operations that read the destination treat a
// transparent destination as white. Read by Render and the registered
// formats.
func WithBackground(c color.NRGBA) Option { return func(r *optionSet) { r.bg = &c } }

// WithFonts gives text the faces of a collection; text names a face and the
// renderer looks for it here first (see [WithFontSubstitutions] and
// [WithDefaultFamily] for the other places it looks). Read by Render and the
// registered formats. The
// collection is used while a render runs, so it must not change during one.
// The svg package's WithFonts means the same.
func WithFonts(c *text.FontCollection) Option {
	return func(s *optionSet) { s.fonts.Collection = c }
}

// WithFontSubstitutions maps a face name, compared ignoring ASCII case, to
// alternatives tried in order when the collection lacks the requested face.
// The map is copied. Read by Render and the registered formats.
func WithFontSubstitutions(m map[string][]string) Option {
	return func(s *optionSet) {
		s.fonts.Substitutions = make(map[string][]string, len(m))
		for k, v := range m {
			s.fonts.Substitutions[k] = append([]string(nil), v...)
		}
	}
}

// WithDefaultFamily names the family used when no other face is found; the
// default is none, and text for which no face is found draws nothing. Read by
// Render and the registered formats.
func WithDefaultFamily(name string) Option {
	return func(s *optionSet) { s.fonts.DefaultFamily = name }
}

const maxRenderSide = 1 << 14

// Render draws the document into a new NRGBA8 pixmap. Drawing that cannot be
// carried out (a non-finite coordinate, a singular transform, a shape too large
// for the drawing engine) draws nothing and the walk goes on.
func (d *Document) Render(opts ...Option) (*oneimage.Pixmap, error) {
	return d.RenderContext(context.Background(), opts...)
}

// RenderContext is [Document.Render] that stops when ctx is done: it is
// checked before each command is drawn, and the error wraps ctx.Err().
func (d *Document) RenderContext(ctx context.Context, opts ...Option) (*oneimage.Pixmap, error) {
	var set optionSet
	for _, o := range opts {
		if o != nil {
			o(&set)
		}
	}
	c := set.renderConfig
	pr := d.info.PictureRectangle
	// The natural size is the rounded one Identify reports, so a zero side
	// follows the aspect ratio of the pixels the picture would get.
	var err error
	c.w, c.h, err = oneimage.FitRenderSize(math.Round(pr.Width()), math.Round(pr.Height()), c.w, c.h)
	if err != nil {
		return nil, err
	}
	if c.w < 1 || c.h < 1 || c.w > maxRenderSide || c.h > maxRenderSide || int64(c.w)*int64(c.h) > 1<<27 {
		return nil, &oneimage.LimitError{Format: "metafile", Limit: "render size", Value: int64(c.w) * int64(c.h), Max: 1 << 27}
	}
	r := &renderer{pm: oneimage.NewPixmap(image.Rect(0, 0, c.w, c.h), oneimage.NRGBA8), cfg: &c, fonts: newFontResolver(c.fonts)}
	if c.bg != nil {
		_ = r.pm.ClearColor(*c.bg)
	}
	sx, sy := safeDivOne(float64(c.w), pr.Width()), safeDivOne(float64(c.h), pr.Height())
	r.base = Matrix{sx, 0, 0, sy, -pr.Left * sx, -pr.Top * sy}
	r.cur = r.base
	if err := checkPaint(d.cmds, r.base, c.w, c.h, d.passes); err != nil {
		return nil, err
	}
	if len(d.cmds) >= renderBandMinCmds && c.w*c.h >= 1<<14 {
		if done, err := r.renderPrepared(ctx, d.cmds); done {
			if err != nil {
				return nil, err
			}
			return r.pm, nil
		}
		if boxes, ok := bandPlan(d.cmds, r.base); ok {
			if err := r.renderBands(ctx, d.cmds, boxes); err != nil {
				return nil, err
			}
			return r.pm, nil
		}
	}
	for _, cmd := range d.cmds {
		if err := ctxErr(ctx); err != nil {
			return nil, err
		}
		r.command(cmd)
	}
	return r.pm, nil
}

type rstate struct {
	cur     Matrix
	clip    *oneimage.Path
	clipSet bool
	rule    oneimage.FillRule
}

type renderer struct {
	pm    *oneimage.Pixmap
	cfg   *renderConfig
	base  Matrix // picture device units to output pixels
	cur   Matrix // logical units to output pixels
	st    []rstate
	clip  *oneimage.Path
	rule  oneimage.FillRule
	fonts *fontResolver
	hints RenderingHints
}

func (r *renderer) opts(m Matrix, rule FillRule) []oneimage.DrawOption {
	o := []oneimage.DrawOption{oneimage.WithTransform(m)}
	if rule == EvenOdd {
		o = append(o, oneimage.WithFillRule(oneimage.FillEvenOdd))
	}
	if r.cfg.noAA {
		o = append(o, oneimage.WithoutAntialiasing())
	}
	if r.clip != nil {
		o = append(o, oneimage.WithClipPath(*r.clip, r.rule))
	}
	return o
}

// maxDeviceReach is how far from the picture a coordinate may land. The
// drawing engine's geometry is exact only within a bounded range, and a shape
// reaching further (a hostile file's 2e9 coordinate) can take seconds to
// resolve, so such a shape draws nothing.
const maxDeviceReach = 1 << 24

// farOff reports whether a path, mapped to output pixels, or a pen of the
// given logical width, reaches beyond [maxDeviceReach].
func (r *renderer) farOff(p Outline, penWidth float64) bool {
	return farOffBox(p.boundsUnder(r.cur), r.cur, penWidth)
}

// farOffBox is farOff for a path whose bounds under cur are b.
func farOffBox(b Rect, cur Matrix, penWidth float64) bool {
	scale := math.Hypot(cur[0], cur[1]) + math.Hypot(cur[2], cur[3])
	return !(math.Abs(b.Left) < maxDeviceReach && math.Abs(b.Top) < maxDeviceReach &&
		math.Abs(b.Right) < maxDeviceReach && math.Abs(b.Bottom) < maxDeviceReach && penWidth*scale < maxDeviceReach)
}

func (r *renderer) command(c Command) {
	switch c := c.(type) {
	case SetTransform:
		r.cur = c.Transform.Mul(r.base)
	case Save:
		r.st = append(r.st, rstate{r.cur, r.clip, r.clip != nil, r.rule})
	case Restore:
		if n := len(r.st); n > 0 {
			s := r.st[n-1]
			r.st = r.st[:n-1]
			r.cur, r.clip, r.rule = s.cur, s.clip, s.rule
		}
	case Clip:
		r.doClip(c)
	case OffsetClip:
		if r.clip != nil {
			d := transformVec(r.base, c.Delta)
			p := r.clip.Translate(d.X, d.Y)
			r.clip = &p
		}
	case Clear:
		_ = r.pm.ClearColor(c.Color)
	case RenderingHints:
		r.hints = c
	case FillPath:
		if r.farOff(c.Path, 0) {
			return
		}
		r.fill(c)
	case StrokePath:
		if r.farOff(c.Path, c.Pen.Width) {
			return
		}
		r.stroke(c)
	case Blit:
		r.blit(c)
	case GradientFill:
		r.gradient(c)
	case DrawText:
		r.drawText(c)
	case DrawString:
		r.drawString(c)
	case DrawGlyphs:
		r.drawGlyphs(c)
	case DrawImage:
		r.drawImage(c)
	}
}

var bigRect = Rect{-1 << 24, -1 << 24, 1 << 24, 1 << 24}

func (r *renderer) doClip(c Clip) {
	if c.Mode == ClipReset {
		r.clip = nil
		return
	}
	np, err := c.Path.Transform(r.base).Path()
	if err != nil {
		return
	}
	rule := oneimage.FillNonZero
	if c.Rule == EvenOdd {
		rule = oneimage.FillEvenOdd
	}
	cur, curRule := r.clip, r.rule
	if cur == nil {
		switch c.Mode {
		case ClipIntersect, ClipReplace:
			r.clip, r.rule = &np, rule
			return
		case ClipUnion:
			return
		}
		all, _ := rectFigure(bigRect).Path()
		cur, curRule = &all, oneimage.FillNonZero
	}
	op := oneimage.BoolIntersection
	switch c.Mode {
	case ClipReplace:
		r.clip, r.rule = &np, rule
		return
	case ClipExclude:
		op = oneimage.BoolDifference
	case ClipUnion:
		op = oneimage.BoolUnion
	case ClipXor:
		op = oneimage.BoolXor
	}
	res, err := cur.Boolean(op, np, oneimage.WithRule(curRule), oneimage.WithClipRule(rule))
	if err != nil {
		return
	}
	r.clip, r.rule = &res, oneimage.FillNonZero
}

// ---------------------------------------------------------------- brushes

func nrgbaF(c color.NRGBA) [4]float32 {
	return [4]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, float32(c.A) / 255}
}

// hatchCells builds the 8 by 8 cells of a GDI hatch: the horizontal line is on
// row 3, the vertical on column 4, the forward diagonal is x = y and the
// backward diagonal x + y = 7.
func hatchCells(kind HatchKind) [][]bool {
	cells := make([][]bool, 8)
	for y := range cells {
		cells[y] = make([]bool, 8)
		for x := range cells[y] {
			h, v, f, b := y == 3, x == 4, x == y, x+y == 7
			switch kind {
			case HatchHorizontal:
				cells[y][x] = h
			case HatchVertical:
				cells[y][x] = v
			case HatchForwardDiagonal:
				cells[y][x] = f
			case HatchBackwardDiagonal:
				cells[y][x] = b
			case HatchCross:
				cells[y][x] = h || v
			case HatchDiagonalCross:
				cells[y][x] = f || b
			}
		}
	}
	return cells
}

// styleHatchCoverage gives the 8 by 8 coverage (0 to 255 of the foreground)
// of a GDI+ hatch style. [MS-EMFPLUS] 2.1.1.13 names the 54 styles but not
// their pixels, so the pixels follow what GDI+ draws: lines on the cell
// grid, diagonals smoothed about one pixel wide, a one-pixel checker for 50
// percent, 2 and 4 pixel checker boards and the weave. The other percentage
// styles use an ordered dither of their coverage and the styles not listed a
// cross. Patterns are anchored at the device origin.
func styleHatchCoverage(style int) [8][8]uint8 {
	var c [8][8]uint8
	set := func(f func(x, y int) uint8) {
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				c[y][x] = f(x, y)
			}
		}
	}
	solid := func(on bool) uint8 {
		if on {
			return 255
		}
		return 0
	}
	// fold maps a distance along the 8-pixel period to -4..3.
	fold := func(v int) int {
		v = ((v % 8) + 8) % 8
		if v >= 4 {
			v -= 8
		}
		return v
	}
	line := func(d int) uint8 {
		switch d {
		case 0:
			return 235
		case 1, -1:
			return 64
		}
		return 0
	}
	switch style {
	case 0, 1, 4:
		cells := hatchCells(HatchKind(style))
		set(func(x, y int) uint8 { return solid(cells[y][x]) })
	case 2:
		set(func(x, y int) uint8 { return line(fold(x - y)) })
	case 3:
		set(func(x, y int) uint8 { return line(fold(x + y - 7)) })
	case 5:
		set(func(x, y int) uint8 { return max(line(fold(x-y)), line(fold(x+y-7))) })
	case 12: // Percent50
		set(func(x, y int) uint8 { return solid((x+y)%2 == 0) })
	case 49, 50: // SmallCheckerBoard, LargeCheckerBoard
		n := 2
		if style == 50 {
			n = 4
		}
		set(func(x, y int) uint8 { return solid((x/n+y/n)%2 == 0) })
	case 40: // Weave
		rows := [8]string{"#...#...", ".#.#.#..", "..#...#.", ".#...#.#", "#...#...", "...#.#..", "..#...#.", ".#.#...#"}
		set(func(x, y int) uint8 { return solid(rows[y][x] == '#') })
	default:
		pct := map[int]int{6: 5, 7: 10, 8: 20, 9: 25, 10: 30, 11: 40, 13: 60, 14: 70, 15: 75, 16: 80, 17: 90}
		p, ok := pct[style]
		if !ok {
			cells := hatchCells(HatchCross)
			set(func(x, y int) uint8 { return solid(cells[y][x]) })
			break
		}
		bayer := [8][8]int{{0, 32, 8, 40, 2, 34, 10, 42}, {48, 16, 56, 24, 50, 18, 58, 26}, {12, 44, 4, 36, 14, 46, 6, 38},
			{60, 28, 52, 20, 62, 30, 54, 22}, {3, 35, 11, 43, 1, 33, 9, 41}, {51, 19, 59, 27, 49, 17, 57, 25},
			{15, 47, 7, 39, 13, 45, 5, 37}, {63, 31, 55, 23, 61, 29, 53, 21}}
		set(func(x, y int) uint8 { return solid(bayer[y][x]*100 < p*64) })
	}
	return c
}

// styleHatchImage is the 8 by 8 tile of a GDI+ hatch: the foreground over the
// background by the style's coverage.
func styleHatchImage(style int, fg, bg color.NRGBA) *image.NRGBA {
	cov := styleHatchCoverage(style)
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			k := int(cov[y][x])
			// Blend premultiplied (alphas scaled by 255), then divide the alpha out.
			af, ab := int(fg.A)*k, int(bg.A)*(255-k)
			a := af + ab
			if a == 0 {
				continue
			}
			o := img.Pix[y*img.Stride+4*x:]
			o[0] = byte((int(fg.R)*af + int(bg.R)*ab + a/2) / a)
			o[1] = byte((int(fg.G)*af + int(bg.G)*ab + a/2) / a)
			o[2] = byte((int(fg.B)*af + int(bg.B)*ab + a/2) / a)
			o[3] = byte((a + 127) / 255)
		}
	}
	return img
}

func wrapRep(w EdgeWrap) oneimage.Repetition {
	switch w {
	case WrapTileFlipX, WrapTileFlipY, WrapTileFlipXY:
		return oneimage.GradientReflect
	case WrapClamp:
		return oneimage.GradientClamp
	}
	return oneimage.GradientRepeat
}

func nrgbaOf(img *Bitmap) *image.NRGBA {
	return &image.NRGBA{Pix: img.Pixels, Stride: 4 * img.Width, Rect: image.Rect(0, 0, img.Width, img.Height)}
}

func dibImage(d *DIB, alpha bool) *image.NRGBA {
	return &image.NRGBA{Pix: d.NRGBA(alpha), Stride: 4 * d.Width, Rect: image.Rect(0, 0, d.Width, d.Height)}
}

// brush turns a command's brush into a drawing brush. m maps the brush's own
// space (logical units) to pixels.
func (r *renderer) brush(b Paint, m Matrix) oneimage.Brush {
	switch b := b.(type) {
	case SolidPaint:
		return oneimage.SolidBrush(b.Color)
	case HatchPaint:
		bg := color.NRGBA{}
		if b.Background != nil {
			bg = *b.Background
		}
		o := r.base.Apply(b.Origin)
		br, err := oneimage.PatternBrush(hatchCells(b.Kind), b.Foreground, bg, oneimage.WithBrushTransform(Matrix{1, 0, 0, 1, math.Round(o.X), math.Round(o.Y)}))
		if err != nil {
			return nil
		}
		return br
	case StyleHatchPaint:
		br, err := oneimage.ImageBrush(styleHatchImage(b.Style, b.Foreground, b.Background))
		if err != nil {
			return nil
		}
		return br
	case PatternPaint:
		if b.Bitmap == nil {
			return nil
		}
		img := dibImage(b.Bitmap, false)
		if b.UseTextColors && b.Bitmap.BitCount == 1 {
			for i := 0; i < len(img.Pix); i += 4 {
				c := b.Background
				if img.Pix[i] > 127 {
					c = b.Foreground
				}
				img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
			}
		}
		o := r.base.Apply(b.Origin)
		br, err := oneimage.ImageBrush(img, oneimage.WithBrushTransform(Matrix{1, 0, 0, 1, math.Round(o.X), math.Round(o.Y)}))
		if err != nil {
			return nil
		}
		return br
	case TexturePaint:
		if b.Bitmap == nil {
			return nil
		}
		opts := []oneimage.BrushOption{oneimage.WithBrushTransform(b.Transform.Mul(m))}
		if b.Wrap == WrapClamp {
			opts = append(opts, oneimage.WithoutTiling())
		}
		if r.hints.Interpolation == InterpBilinear {
			opts = append(opts, oneimage.WithSampling(oneimage.SampleBilinear))
		}
		br, err := oneimage.ImageBrush(nrgbaOf(b.Bitmap), opts...)
		if err != nil {
			return nil
		}
		return br
	case LinearGradientPaint:
		stops := make([]oneimage.Stop, len(b.Stops))
		for i, s := range b.Stops {
			stops[i] = oneimage.Stop{Position: float64(s.Position), Color: s.Color}
		}
		br, err := oneimage.LinearGradientBrush(b.Start, b.End, stops, oneimage.WithBrushTransform(b.Transform.Mul(m)), oneimage.WithRepetition(wrapRep(b.Wrap)))
		if err != nil {
			return nil
		}
		return br
	case PathGradientPaint:
		if len(b.Boundary) < 3 || len(b.Boundary) != len(b.BoundaryColors) {
			return nil
		}
		br, err := oneimage.PathGradientBrush(b.Boundary, b.BoundaryColors, oneimage.WithPathGradientCentre(b.Center, b.CenterColor), oneimage.WithBrushTransform(b.Transform.Mul(m)))
		if err != nil {
			return nil
		}
		return br
	}
	return nil
}

// ropBrush paints the result of a raster operation against the pixels under
// it. A transparent destination counts as white.
type ropBrush struct {
	op func(d [3]uint8) [3]uint8
}

func (b *ropBrush) FillRow(x, y int, rgba []float32) {
	for i := 0; i+3 < len(rgba); i += 4 {
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = 0, 0, 0, 0
	}
}

func (b *ropBrush) FillRowOver(x, y int, backdrop, rgba []float32) {
	for i := 0; i+3 < len(rgba); i += 4 {
		var d [3]uint8
		for k := 0; k < 3; k++ {
			v := backdrop[i+k]
			if backdrop[i+3] < 1 { // under a transparent backdrop the colour is white
				v = v*backdrop[i+3] + (1 - backdrop[i+3])
			}
			d[k] = uint8(math.Max(0, math.Min(255, math.Floor(float64(v)*255+0.5))))
		}
		o := b.op(d)
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = float32(o[0])/255, float32(o[1])/255, float32(o[2])/255, 1
	}
}

func mixOp(m MixMode, p color.NRGBA) func(d [3]uint8) [3]uint8 {
	pc := [3]uint8{p.R, p.G, p.B}
	return func(d [3]uint8) [3]uint8 {
		var o [3]uint8
		for k := 0; k < 3; k++ {
			P, D := pc[k], d[k]
			switch m {
			case MixBlack:
				o[k] = 0
			case MixNotMergePen:
				o[k] = ^(D | P)
			case MixMaskNotPen:
				o[k] = D &^ P
			case MixNotCopyPen:
				o[k] = ^P
			case MixMaskPenNot:
				o[k] = P &^ D
			case MixNot:
				o[k] = ^D
			case MixXorPen:
				o[k] = P ^ D
			case MixNotMaskPen:
				o[k] = ^(D & P)
			case MixMaskPen:
				o[k] = D & P
			case MixNotXorPen:
				o[k] = ^(D ^ P)
			case MixNop:
				o[k] = D
			case MixMergeNotPen:
				o[k] = D | ^P
			case MixCopyPen:
				o[k] = P
			case MixMergePenNot:
				o[k] = P | ^D
			case MixMergePen:
				o[k] = P | D
			case MixWhite:
				o[k] = 255
			}
		}
		return o
	}
}

func (r *renderer) fill(c FillPath) {
	m := r.cur
	p, err := c.Path.Path()
	if err != nil {
		return
	}
	rule := c.Rule
	var br oneimage.Brush
	if sb, ok := c.Paint.(SolidPaint); ok && c.Mix != MixCopyPen && c.Mix != 0 {
		if c.Mix == MixNop {
			return
		}
		br = &ropBrush{op: mixOp(c.Mix, sb.Color)}
	} else {
		br = r.brush(c.Paint, m)
	}
	if br == nil {
		return
	}
	_ = r.pm.FillPath(br, p, r.opts(m, rule)...)
}

func (r *renderer) penBrush(p PenSpec, m Matrix) oneimage.Brush {
	if p.Paint != nil {
		return r.brush(p.Paint, m)
	}
	return oneimage.SolidBrush(p.Color)
}

func (r *renderer) stroke(c StrokePath) {
	p, err := c.Path.Path()
	if err != nil {
		return
	}
	pen := c.Pen
	m := r.cur
	br := r.penBrush(pen, m)
	if c.Mix != MixCopyPen && c.Mix != 0 && pen.Paint == nil {
		if c.Mix == MixNop {
			return
		}
		br = &ropBrush{op: mixOp(c.Mix, pen.Color)}
	}
	if br == nil {
		return
	}
	width := pen.Width
	opts := r.opts(m, NonZero)
	if pen.IsCosmetic {
		// A cosmetic pen is one output pixel wide whatever the scale: the path
		// is mapped first and stroked in pixels.
		p = p.Transform(m)
		opts = r.opts(oneimage.IdentityMatrix, NonZero)
		width = 1
	}
	if !(width > 0) {
		return
	}
	op := oneimage.NewPen(br, width).WithMiterLimit(math.Max(1, pen.MiterLimit))
	switch pen.Cap {
	case CapSquare:
		op = op.WithCap(oneimage.CapSquare)
	case CapRound:
		op = op.WithCap(oneimage.CapRound)
	default:
		op = op.WithCap(oneimage.CapButt)
	}
	switch pen.Join {
	case JoinBevel:
		op = op.WithJoin(oneimage.JoinBevel)
	case JoinMiter:
		op = op.WithJoin(oneimage.JoinMiter)
	default:
		op = op.WithJoin(oneimage.JoinRound)
	}
	if len(pen.Dashes) > 0 {
		if pen.GapColor != nil {
			gap := oneimage.NewPen(oneimage.SolidBrush(*pen.GapColor), width).WithCap(oneimage.CapButt)
			_ = r.pm.StrokePath(gap, p, opts...)
		}
		off := 0.0
		if pen.Plus != nil {
			off = pen.Plus.DashOffset * width
		}
		op = op.WithDash(pen.Dashes, off)
	}
	_ = r.pm.StrokePath(op, p, opts...)
}

// ---------------------------------------------------------------- images

// affineFor maps the source rectangle of an image onto the destination
// parallelogram (all in logical units).
func affineFor(src Rect, tl, tr, bl Point) Matrix {
	w, h := src.Width(), src.Height()
	if !(w > 0) || !(h > 0) {
		return Matrix{}
	}
	ux, uy := (tr.X-tl.X)/w, (tr.Y-tl.Y)/w
	vx, vy := (bl.X-tl.X)/h, (bl.Y-tl.Y)/h
	return Matrix{ux, uy, vx, vy, tl.X - src.Left*ux - src.Top*vx, tl.Y - src.Left*uy - src.Top*vy}
}

func parallelogram(tl, tr, bl Point) Outline {
	return plusPolygon([]Point{tl, tr, pt(tr.X+bl.X-tl.X, tr.Y+bl.Y-tl.Y), bl}, true)
}

func (r *renderer) paintImage(img *image.NRGBA, src Rect, tl, tr, bl Point, nearest bool, opacity float64, extra ...oneimage.DrawOption) {
	b := img.Bounds()
	sr := src.Normalized()
	ir := image.Rect(int(math.Floor(sr.Left)), int(math.Floor(sr.Top)), int(math.Ceil(sr.Right)), int(math.Ceil(sr.Bottom))).Intersect(b)
	if ir.Empty() {
		return
	}
	a := affineFor(Rect{float64(ir.Min.X), float64(ir.Min.Y), float64(ir.Max.X), float64(ir.Max.Y)}, tl, tr, bl)
	if a == (Matrix{}) {
		return
	}
	// The region's own corner is the brush's origin.
	a = Matrix{a[0], a[1], a[2], a[3], a[4] + float64(ir.Min.X)*a[0] + float64(ir.Min.Y)*a[2], a[5] + float64(ir.Min.X)*a[1] + float64(ir.Min.Y)*a[3]}
	opts := []oneimage.BrushOption{oneimage.WithBrushTransform(a.Mul(r.cur)), oneimage.WithSourceRegion(ir), oneimage.WithoutTiling()}
	if !nearest {
		opts = append(opts, oneimage.WithSampling(oneimage.SampleBilinear))
	}
	br, err := oneimage.ImageBrush(img, opts...)
	if err != nil {
		return
	}
	p, err := parallelogram(tl, tr, bl).Path()
	if err != nil {
		return
	}
	d := r.opts(r.cur, NonZero)
	if opacity < 1 {
		d = append(d, oneimage.WithDrawOpacity(opacity))
	}
	_ = r.pm.FillPath(br, p, append(d, extra...)...)
}

func (r *renderer) drawImage(c DrawImage) {
	if c.Bitmap == nil {
		return
	}
	r.paintImage(nrgbaOf(c.Bitmap), c.Source, c.DestTopLeft, c.DestTopRight, c.DestBottomLeft, c.Interpolation == InterpNearest, c.Opacity)
}

func (r *renderer) blit(c Blit) {
	tl, tr, bl := c.DestTopLeft, c.DestTopRight, c.DestBottomLeft
	if c.Bitmap == nil {
		// A pattern blit: the brush through the raster operation.
		r.patternBlit(c, tl, tr, bl)
		return
	}
	switch {
	case c.Kind == BlitAlphaBlend:
		img := dibImage(c.Bitmap, c.UsePerPixelAlpha)
		r.paintImage(img, c.Source, tl, tr, bl, true, float64(c.ConstantAlpha)/255)
	case c.Kind == BlitTransparentColor:
		img := dibImage(c.Bitmap, false)
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] == c.TransparentColor.R && img.Pix[i+1] == c.TransparentColor.G && img.Pix[i+2] == c.TransparentColor.B {
				img.Pix[i+3] = 0
			}
		}
		r.paintImage(img, c.Source, tl, tr, bl, true, 1)
	case c.Rop == 0x00CC0020:
		shrink := math.Abs(c.Source.Width()) > math.Hypot(tr.X-tl.X, tr.Y-tl.Y) && c.Stretch == StretchHalftone
		r.paintImage(dibImage(c.Bitmap, false), c.Source, tl, tr, bl, !shrink, 1)
	default:
		r.ropBlit(c, tl, tr, bl)
	}
}

// rop3 evaluates a ternary raster operation on one channel value: the high
// byte of the code is a truth table indexed by the pattern, source and
// destination bits ([MS-WMF] 2.1.1.31 and the GDI raster-operation codes).
func rop3(code uint32, p, s, d uint8) uint8 {
	table := uint8(code >> 16)
	var o uint8
	for bit := uint(0); bit < 8; bit++ {
		idx := (p>>bit&1)<<2 | (s>>bit&1)<<1 | d>>bit&1
		o |= (table >> idx & 1) << bit
	}
	return o
}

func (r *renderer) patternColor(b Paint) color.NRGBA {
	switch b := b.(type) {
	case SolidPaint:
		return b.Color
	case HatchPaint:
		return b.Foreground
	case StyleHatchPaint:
		return b.Foreground
	}
	return color.NRGBA{A: 255}
}

func (r *renderer) patternBlit(c Blit, tl, tr, bl Point) {
	p, err := parallelogram(tl, tr, bl).Path()
	if err != nil {
		return
	}
	if c.Rop == 0x00F00021 { // PATCOPY
		if br := r.brush(c.Paint, r.cur); br != nil {
			_ = r.pm.FillPath(br, p, r.opts(r.cur, NonZero)...)
		}
		return
	}
	pc := r.patternColor(c.Paint)
	rop := c.Rop
	br := &ropBrush{op: func(d [3]uint8) [3]uint8 {
		return [3]uint8{rop3(rop, pc.R, 0, d[0]), rop3(rop, pc.G, 0, d[1]), rop3(rop, pc.B, 0, d[2])}
	}}
	_ = r.pm.FillPath(br, p, r.opts(r.cur, NonZero)...)
}

// ropBlit combines a bitmap with the destination and the brush through a
// ternary raster operation, sampling the bitmap at the pixel centres.
func (r *renderer) ropBlit(c Blit, tl, tr, bl Point) {
	a := affineFor(c.Source, tl, tr, bl)
	if a == (Matrix{}) {
		return
	}
	inv, ok := a.Mul(r.cur).Invert()
	if !ok {
		return
	}
	img := dibImage(c.Bitmap, false)
	pc := r.patternColor(c.Paint)
	rop := c.Rop
	bw, bh := c.Bitmap.Width, c.Bitmap.Height
	bb := &ropSrcBrush{inv: inv, img: img, bw: bw, bh: bh, rop: rop, pc: pc}
	p, err := parallelogram(tl, tr, bl).Path()
	if err != nil {
		return
	}
	_ = r.pm.FillPath(bb, p, r.opts(r.cur, NonZero)...)
}

type ropSrcBrush struct {
	inv    Matrix
	img    *image.NRGBA
	bw, bh int
	rop    uint32
	pc     color.NRGBA
}

func (b *ropSrcBrush) FillRow(x, y int, rgba []float32) { clear(rgba) }

func (b *ropSrcBrush) FillRowOver(x, y int, backdrop, rgba []float32) {
	for i := 0; i+3 < len(rgba); i += 4 {
		fx, fy := float64(x+i/4)+0.5, float64(y)+0.5
		sx, sy := int(math.Floor(fx*b.inv[0]+fy*b.inv[2]+b.inv[4])), int(math.Floor(fx*b.inv[1]+fy*b.inv[3]+b.inv[5]))
		sx, sy = min(max(sx, 0), b.bw-1), min(max(sy, 0), b.bh-1)
		px := b.img.Pix[sy*b.img.Stride+4*sx:]
		s := [3]uint8{px[0], px[1], px[2]}
		pcs := [3]uint8{b.pc.R, b.pc.G, b.pc.B}
		for k := 0; k < 3; k++ {
			v := backdrop[i+k]
			if backdrop[i+3] < 1 {
				v = v*backdrop[i+3] + (1 - backdrop[i+3])
			}
			d := uint8(math.Max(0, math.Min(255, math.Floor(float64(v)*255+0.5))))
			rgba[i+k] = float32(rop3(b.rop, pcs[k], s[k], d)) / 255
		}
		rgba[i+3] = 1
	}
}

// ---------------------------------------------------------------- gradients

type triBrush struct {
	v     [3]Point
	c     [3]color.NRGBA
	denom float64
}

func (b *triBrush) FillRow(x, y int, rgba []float32) {
	for i := 0; i+3 < len(rgba); i += 4 {
		px, py := float64(x+i/4)+0.5, float64(y)+0.5
		l0 := ((b.v[1].Y-b.v[2].Y)*(px-b.v[2].X) + (b.v[2].X-b.v[1].X)*(py-b.v[2].Y)) / b.denom
		l1 := ((b.v[2].Y-b.v[0].Y)*(px-b.v[2].X) + (b.v[0].X-b.v[2].X)*(py-b.v[2].Y)) / b.denom
		l2 := 1 - l0 - l1
		var o [4]float32
		for k, l := range [3]float64{l0, l1, l2} {
			c := nrgbaF(b.c[k])
			for j := 0; j < 4; j++ {
				o[j] += float32(l) * c[j]
			}
		}
		copy(rgba[i:i+4], o[:])
	}
}

func (r *renderer) gradient(c GradientFill) {
	m := r.cur
	n := len(c.Vertices)
	switch c.Mode {
	case GradientTriangle:
		for i := 0; i+2 < len(c.Indices); i += 3 {
			var idx [3]int
			ok := true
			for k := range idx {
				idx[k] = c.Indices[i+k]
				ok = ok && idx[k] >= 0 && idx[k] < n
			}
			if !ok {
				continue
			}
			var b triBrush
			for k := range idx {
				b.v[k] = m.Apply(c.Vertices[idx[k]].Position)
				b.c[k] = c.Vertices[idx[k]].Color
			}
			b.denom = (b.v[1].Y-b.v[2].Y)*(b.v[0].X-b.v[2].X) + (b.v[2].X-b.v[1].X)*(b.v[0].Y-b.v[2].Y)
			if b.denom == 0 {
				continue
			}
			p, err := plusPolygon(c.vertexPoints(idx[:]), true).Path()
			if err != nil {
				continue
			}
			_ = r.pm.FillPath(&b, p, r.opts(m, NonZero)...)
		}
	default:
		for i := 0; i+1 < len(c.Indices); i += 2 {
			a, b := c.Indices[i], c.Indices[i+1]
			if a < 0 || b < 0 || a >= n || b >= n {
				continue
			}
			va, vb := c.Vertices[a], c.Vertices[b]
			rc := Rect{va.Position.X, va.Position.Y, vb.Position.X, vb.Position.Y}.Normalized()
			ca, cb := va.Color, vb.Color
			if (c.Mode == GradientHorizontal && va.Position.X > vb.Position.X) || (c.Mode == GradientVertical && va.Position.Y > vb.Position.Y) {
				ca, cb = cb, ca
			}
			start, end := pt(rc.Left, rc.Top), pt(rc.Right, rc.Top)
			if c.Mode == GradientVertical {
				end = pt(rc.Left, rc.Bottom)
			}
			br, err := oneimage.LinearGradientBrush(start, end, []oneimage.Stop{{Position: 0, Color: ca}, {Position: 1, Color: cb}}, oneimage.WithBrushTransform(m))
			if err != nil {
				continue
			}
			p, err := rectFigure(rc).Path()
			if err != nil {
				continue
			}
			_ = r.pm.FillPath(br, p, r.opts(m, NonZero)...)
		}
	}
}

func (c GradientFill) vertexPoints(idx []int) []Point {
	out := make([]Point, len(idx))
	for i, k := range idx {
		out[i] = c.Vertices[k].Position
	}
	return out
}

// ---------------------------------------------------------------- text

type fontResolver struct {
	f     fontSettings
	subs  map[string][]string
	cache map[string]*text.FontFamily
}

func asciiFold(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func newFontResolver(f fontSettings) *fontResolver {
	fr := &fontResolver{f: f, subs: map[string][]string{}, cache: map[string]*text.FontFamily{}}
	keys := make([]string, 0, len(f.Substitutions))
	for k := range f.Substitutions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fk := asciiFold(k)
		if _, dup := fr.subs[fk]; !dup {
			fr.subs[fk] = f.Substitutions[k]
		}
	}
	return fr
}

var builtinFaces = map[string][]string{
	"arial":           {"helvetica", "liberation sans", "arimo", "dejavu sans"},
	"helvetica":       {"arial", "liberation sans", "arimo"},
	"times new roman": {"times", "liberation serif", "tinos", "dejavu serif"},
	"courier new":     {"courier", "liberation mono", "cousine", "dejavu sans mono"},
	"segoe ui":        {"tahoma", "dejavu sans", "arial"},
	"tahoma":          {"dejavu sans", "arial"},
	"verdana":         {"dejavu sans", "arial"},
	"ms shell dlg":    {"tahoma", "arial"},
	"system":          {"arial", "tahoma"},
	"ms sans serif":   {"arial", "tahoma"},
	"calibri":         {"carlito", "arial"},
	"cambria":         {"caladea", "times new roman"},
}

func (fr *fontResolver) lookup(name string) *text.FontFamily {
	if fr.f.Collection == nil || name == "" {
		return nil
	}
	if f, ok := fr.f.Collection.Lookup(name); ok {
		return f
	}
	return nil
}

func (fr *fontResolver) family(spec FontSpec) *text.FontFamily {
	key := asciiFold(spec.FaceName) + "\x00" + string(rune(spec.PitchAndFamily))
	if f, ok := fr.cache[key]; ok {
		return f
	}
	f := fr.resolve(spec)
	fr.cache[key] = f
	return f
}

func (fr *fontResolver) resolve(spec FontSpec) *text.FontFamily {
	if f := fr.lookup(spec.FaceName); f != nil {
		return f
	}
	for _, alt := range fr.subs[asciiFold(spec.FaceName)] {
		if f := fr.lookup(alt); f != nil {
			return f
		}
	}
	for _, alt := range builtinFaces[asciiFold(spec.FaceName)] {
		if f := fr.lookup(alt); f != nil {
			return f
		}
	}
	var generic []string
	switch {
	case spec.PitchAndFamily&3 == 1 || spec.PitchAndFamily&0xF0 == 0x30:
		generic = []string{"courier new", "courier", "liberation mono", "dejavu sans mono"}
	case spec.PitchAndFamily&0xF0 == 0x10:
		generic = []string{"times new roman", "liberation serif", "dejavu serif"}
	case spec.PitchAndFamily&0xF0 == 0x20:
		generic = []string{"arial", "liberation sans", "dejavu sans"}
	}
	for _, alt := range generic {
		if f := fr.lookup(alt); f != nil {
			return f
		}
	}
	return fr.lookup(fr.f.DefaultFamily)
}

func (fr *fontResolver) font(spec FontSpec, size float64) *text.Font {
	fam := fr.family(spec)
	if fam == nil || !(size > 0) || size > 1e5 {
		return nil
	}
	style := text.StyleRegular
	switch {
	case spec.Weight >= 600 && spec.Italic:
		style = text.StyleBoldItalic
	case spec.Weight >= 600:
		style = text.StyleBold
	case spec.Italic:
		style = text.StyleItalic
	}
	f, err := fam.Font(size, style)
	if err != nil {
		return nil
	}
	return f
}

// emSize is the font's em in logical units: a negative height is the em
// height; a positive height is the cell height (ascent plus descent).
func (r *renderer) emSize(spec FontSpec) float64 {
	h := spec.Height
	if h < 0 {
		return -h
	}
	if h == 0 {
		return 12
	}
	if f := r.fonts.font(spec, 1000); f != nil {
		m := f.Metrics()
		if cell := float64(m.Ascender-m.Descender) / float64(max(m.UnitsPerEm, 1)); cell > 0 {
			return h / cell
		}
	}
	return h
}

// drawRun draws characters at origin along the x axis of a space whose map to
// pixels is m. advances, when given, place each character; otherwise the face's.
func (r *renderer) drawRun(f *text.Font, s string, origin Point, adv []float64, extra float64, m Matrix, br oneimage.Brush) float64 {
	x := 0.0
	i := 0
	for _, ch := range s {
		if p, err := f.GlyphOutline(ch); err == nil && !p.IsEmpty() {
			gm := Matrix{1, 0, 0, 1, origin.X + x, origin.Y}.Mul(m)
			_ = r.pm.FillPath(br, p, r.opts(gm, NonZero)...)
		}
		if i < len(adv) {
			x += adv[i]
		} else {
			x += f.Advance(ch) + extra
		}
		i++
	}
	return x
}

func (r *renderer) textMatrix(m Matrix, escapement int) Matrix {
	t := m
	if escapement != 0 {
		a := -float64(escapement) / 10 * math.Pi / 180
		c, s := math.Cos(a), math.Sin(a)
		t = Matrix{c, s, -s, c, 0, 0}.Mul(m)
	}
	return t
}

func (r *renderer) drawText(c DrawText) {
	em := r.emSize(c.Font)
	f := r.fonts.font(c.Font, em)
	if f == nil {
		r.drawTextBackdrop(c)
		return
	}
	// Glyph outlines run y down; a mapping with a flipped y axis would draw them
	// upside down, so the glyphs are flipped back.
	m := r.cur
	flip := m[3] < 0 && math.Abs(m[1]) < 1e-9
	if flip {
		m = Matrix{1, 0, 0, -1, 0, 0}.Mul(m)
	}
	width := 0.0
	if len(c.Advances) > 0 {
		for _, a := range c.Advances {
			width += a
		}
	} else {
		for _, ch := range c.Text {
			width += f.Advance(ch) + c.CharacterExtra
		}
	}
	met := f.Metrics()
	asc := float64(met.Ascender) * em / float64(max(met.UnitsPerEm, 1))
	desc := -float64(met.Descender) * em / float64(max(met.UnitsPerEm, 1))
	ox := c.Origin.X
	switch c.Horizontal {
	case TextCenter:
		ox -= width / 2
	case TextRight:
		ox -= width
	}
	oy := c.Origin.Y
	if flip {
		oy = -oy
	}
	switch c.Vertical {
	case TextTop:
		oy += asc
	case TextBottom:
		oy -= desc
	}
	tm := r.textMatrix(m, c.Font.Escapement)
	if c.OpaqueRectangle != nil {
		if p, err := rectFigure(*c.OpaqueRectangle).Path(); err == nil {
			_ = r.pm.FillPath(oneimage.SolidBrush(c.OpaqueColor), p, r.opts(r.cur, NonZero)...)
		}
	} else if c.Background != nil && c.OpaqueRectangle == nil {
		if p, err := rectFigure(Rect{ox, oy - asc, ox + width, oy + desc}).Path(); err == nil {
			bm := Matrix{1, 0, 0, 1, 0, 0}.Mul(tm)
			_ = r.pm.FillPath(oneimage.SolidBrush(*c.Background), p, r.opts(bm, NonZero)...)
		}
	}
	saved := r.clip
	if c.ClipRectangle != nil {
		if cp, err := rectFigure(*c.ClipRectangle).Transform(r.cur).Path(); err == nil {
			r.intersectClip(cp)
		}
	}
	br := oneimage.SolidBrush(c.Color)
	r.drawRun(f, c.Text, pt(ox, oy), c.Advances, c.CharacterExtra, tm, br)
	if c.Font.Underline || c.Font.StrikeOut {
		th := math.Max(1, em/14)
		for _, ln := range []struct {
			on  bool
			off float64
		}{{c.Font.Underline, 0.1 * em}, {c.Font.StrikeOut, -0.3 * em}} {
			if ln.on {
				if p, err := rectFigure(Rect{ox, oy + ln.off, ox + width, oy + ln.off + th}).Path(); err == nil {
					_ = r.pm.FillPath(br, p, r.opts(tm, NonZero)...)
				}
			}
		}
	}
	r.clip = saved
}

// drawTextBackdrop paints what text leaves behind when no face is found: the
// opaque rectangle of an ETO_OPAQUE string ([MS-EMF] 2.3.5.8), which is a
// fill of its own. The string's background cell has no width without a face,
// so it, like the glyphs, draws nothing.
func (r *renderer) drawTextBackdrop(c DrawText) {
	if c.OpaqueRectangle == nil {
		return
	}
	if p, err := rectFigure(*c.OpaqueRectangle).Path(); err == nil {
		_ = r.pm.FillPath(oneimage.SolidBrush(c.OpaqueColor), p, r.opts(r.cur, NonZero)...)
	}
}

func (r *renderer) intersectClip(cp oneimage.Path) {
	if r.clip == nil {
		r.clip, r.rule = &cp, oneimage.FillNonZero
		return
	}
	if res, err := r.clip.Boolean(oneimage.BoolIntersection, cp, oneimage.WithRule(r.rule)); err == nil {
		r.clip, r.rule = &res, oneimage.FillNonZero
	}
}

func (r *renderer) drawString(c DrawString) {
	em := math.Abs(c.Font.Height)
	f := r.fonts.font(c.Font, em)
	if f == nil || c.Paint == nil {
		return
	}
	br := r.brush(c.Paint, r.cur)
	if br == nil {
		return
	}
	met := f.Metrics()
	upem := float64(max(met.UnitsPerEm, 1))
	asc := float64(met.Ascender) * em / upem
	lay := c.Layout
	x := lay.Left + c.Format.LeadingMargin*em
	width := 0.0
	for _, ch := range c.Text {
		width += f.Advance(ch)
	}
	avail := lay.Width() - (c.Format.LeadingMargin+c.Format.TrailingMargin)*em
	switch c.Format.Alignment {
	case 1:
		x += (avail - width) / 2
	case 2:
		x += avail - width
	}
	y := lay.Top + asc
	line := float64(met.LineHeight) * em / upem
	switch c.Format.LineAlignment {
	case 1:
		y += (lay.Height() - line) / 2
	case 2:
		y += lay.Height() - line
	}
	r.drawRun(f, c.Text, pt(x, y), nil, 0, r.cur, br)
}

func (r *renderer) drawGlyphs(c DrawGlyphs) {
	em := math.Abs(c.Font.Height)
	f := r.fonts.font(c.Font, em)
	if f == nil || c.Paint == nil {
		return
	}
	br := r.brush(c.Paint, r.cur)
	if br == nil {
		return
	}
	m := r.cur
	if c.Transform != nil {
		m = c.Transform.Mul(m)
	}
	if c.Positions == nil {
		r.drawRun(f, c.Text, c.Origin, nil, 0, m, br)
		return
	}
	i := 0
	for _, ch := range c.Text {
		if i >= len(c.Positions) {
			break
		}
		r.drawRun(f, string(ch), c.Positions[i], nil, 0, m, br)
		i++
	}
}
