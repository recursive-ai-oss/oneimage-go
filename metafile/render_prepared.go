package metafile

import (
	"context"
	"image"
	"image/color"
	"math"
	"sort"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
	"recursiveai.org/go/oneimage/internal/shape"
)

// A picture made only of state changes, clears, solid fills and solid strokes
// is drawn in two passes. The first prepares every shape once: its outline
// (stroked, flattened, merged into non-overlapping contours) and its edges
// sorted into bands of rows, with the shapes prepared side by side. The
// second paints bands of rows side by side, each laying the shapes that reach
// it over the rows in command order. A shape is prepared once however many
// bands it crosses, and every pixel is the result of the same shapes in the
// same order, so the output does not depend on how many goroutines run.
// Pictures with clips, text, bitmaps, gradients, hatches, raster operations
// or other paints are drawn by the general path.

// renderNoPrepared turns the prepared path off; tests compare it with the
// banded one.
var renderNoPrepared bool

// preparedBand is the rows of one band, and so of one raster band.
const preparedBand = 16

// preparedStep is one drawing step of a prepared picture: a clear, or a
// shape with the raster that holds its edges.
type preparedStep struct {
	clear bool
	color color.NRGBA
	rz    *raster.Rasterizer
	cs    [4]float32  // the solid colour, clamped
	col   color.NRGBA // the colour cs is made from

	// what is needed to prepare a shape: its command, the fill or stroke
	cmd Command
	m   Matrix
}

// planPrepared walks the commands and returns the steps of a picture the
// prepared path can draw, or false when it has a command it cannot.
func (r *renderer) planPrepared(cmds []Command) ([]preparedStep, bool) {
	steps := make([]preparedStep, 0, len(cmds)/8+16)
	cur := r.base
	var stack []Matrix
	defer func() { r.cur = r.base }()
	for i := range cmds {
		switch c := cmds[i].(type) {
		case SetTransform:
			cur = c.Transform.Mul(r.base)
		case Save:
			stack = append(stack, cur)
		case Restore:
			if n := len(stack); n > 0 {
				cur, stack = stack[n-1], stack[:n-1]
			}
		case RenderingHints, BeginPicture, Comment, Diagnostic:
		case Clear:
			steps = append(steps, preparedStep{clear: true, color: c.Color})
		case FillPath:
			r.cur = cur
			b := c.Path.boundsUnder(cur)
			if farOffBox(b, cur, 0) || c.Mix == MixNop || !r.reaches(reachBoxFrom(b, cur, 0, 1, false, false)) {
				continue
			}
			if c.Mix != MixCopyPen && c.Mix != 0 {
				return nil, false
			}
			switch p := c.Paint.(type) {
			case nil:
				continue // no brush: nothing is drawn
			case SolidPaint:
				steps = append(steps, preparedStep{cmd: c, m: cur, col: p.Color})
			default:
				return nil, false
			}
		case StrokePath:
			r.cur = cur
			p := c.Pen
			if p.Paint != nil || p.Plus != nil || p.IsInsideFrame || p.GapColor != nil {
				return nil, false
			}
			b := c.Path.boundsUnder(cur)
			if farOffBox(b, cur, p.Width) || c.Mix == MixNop ||
				!r.reaches(reachBoxFrom(b, cur, p.Width, p.MiterLimit, p.IsCosmetic, p.Join == JoinMiter)) {
				continue
			}
			if c.Mix != MixCopyPen && c.Mix != 0 {
				return nil, false
			}
			steps = append(steps, preparedStep{cmd: c, m: cur, col: p.Color})
		default:
			return nil, false
		}
	}
	return steps, true
}

// reaches reports whether a shape's reach box meets the picture. A shape that
// does not draws nothing, so it is not prepared; a box that is not finite is
// kept and left to the drawing to decide.
func (r *renderer) reaches(b Rect) bool {
	if !(b.Left <= b.Right) || !(b.Top <= b.Bottom) {
		return true
	}
	return b.Right >= 0 && b.Left <= float64(r.pm.Rect.Dx()) && b.Bottom >= 0 && b.Top <= float64(r.pm.Rect.Dy())
}

// solidFloats is the colour a solid brush paints with, as the drawing engine
// reads it.
func solidFloats(c color.NRGBA) [4]float32 {
	cs, _ := oneimage.SolidBrush(c).(oneimage.SolidColorBrush).SolidColor()
	for i := range cs {
		if !(cs[i] > 0) {
			cs[i] = 0
		} else if cs[i] > 1 {
			cs[i] = 1
		}
	}
	return cs
}

// geomPath is an outline as the drawing engine's own path.
func (p Outline) geomPath(buf *geom.Path) (geom.Path, error) {
	return p.geomPathUnder(geom.Matrix{1, 0, 0, 1, 0, 0}, buf)
}

// geomPathUnder is geomPath with every point mapped through m on the way, one
// pass instead of a path and a mapped copy of it. The identity leaves
// every point as it is.
func (p Outline) geomPathUnder(m geom.Matrix, buf *geom.Path) (geom.Path, error) {
	var b geom.Builder
	if buf != nil {
		b.Use(*buf)
	}
	b.Grow(len(p.verbs), 2*len(p.pts))
	ident := m == geom.Matrix{1, 0, 0, 1, 0, 0}
	at := func(i int) (float64, float64) {
		if ident {
			return p.pts[i].X, p.pts[i].Y
		}
		return m.Apply(p.pts[i].X, p.pts[i].Y)
	}
	i := 0
	for _, v := range p.verbs {
		switch v {
		case MoveTo:
			x, y := at(i)
			b.MoveTo(x, y)
			i++
		case LineTo:
			x, y := at(i)
			b.LineTo(x, y)
			i++
		case CubicTo:
			x1, y1 := at(i)
			x2, y2 := at(i + 1)
			x3, y3 := at(i + 2)
			b.CubicTo(x1, y1, x2, y2, x3, y3)
			i += 3
		case Close:
			b.Close()
		}
	}
	g, err := b.Take()
	if buf != nil {
		*buf = b.Storage()
	}
	return g, err
}

// prepare computes the raster of a shape step for a w by h picture. A shape
// that cannot be drawn (an invalid pen, a non-finite transform) is left
// without one, which paints nothing, as a failed draw call does.
func (s *preparedStep) prepare(w, h int, aa bool, sc *shape.Scratch) {
	s.cs = solidFloats(s.col)
	var fl geom.Flat
	var err error
	rule := raster.NonZero
	if f, isFill := s.cmd.(FillPath); isFill {
		if f.Rule == EvenOdd {
			rule = raster.EvenOdd
		}
		if !geom.Matrix(s.m).Finite() {
			return
		}
		g, perr := f.Path.geomPathUnder(geom.Matrix(s.m), &sc.Build)
		if perr != nil {
			return
		}
		fl, err = shape.FillFlat(g, geom.Matrix{1, 0, 0, 1, 0, 0}, oneimage.DefaultFlatnessTolerance, w, h, sc)
	} else {
		c := s.cmd.(StrokePath)
		g, perr := c.Path.geomPath(&sc.Build)
		if perr != nil {
			return
		}
		pen := c.Pen
		m := geom.Matrix(s.m)
		width := pen.Width
		if pen.IsCosmetic {
			// A cosmetic pen is one output pixel wide whatever the scale: the
			// path is mapped first and stroked in pixels.
			g = g.Transform(m)
			m = geom.Matrix{1, 0, 0, 1, 0, 0}
			width = 1
		}
		if !(width > 0) || !(width <= oneimage.MaxStrokeWidth) {
			return
		}
		st := geom.Style{Width: width, MiterLimit: math.Max(1, pen.MiterLimit), Dash: pen.Dashes}
		switch pen.Cap {
		case CapSquare:
			st.Cap = geom.CapSquare
		case CapRound:
			st.Cap = geom.CapRound
		default:
			st.Cap = geom.CapButt
		}
		switch pen.Join {
		case JoinBevel:
			st.Join = geom.JoinBevel
		case JoinMiter:
			st.Join = geom.JoinMiter
		default:
			st.Join = geom.JoinRound
		}
		if st.Validate() != nil || !m.Finite() {
			return
		}
		if scale := m.MaxScale(); !(scale > 0) || math.IsInf(scale, 0) {
			return
		}
		fl, err = shape.StrokeFlat(g, st, m, oneimage.DefaultFlatnessTolerance, w, h, 1, sc)
	}
	if err != nil {
		return
	}
	if rz, err := raster.New(&fl, w, h, preparedBand, rule, aa); err == nil && !rz.Empty() {
		s.rz = rz
	}
}

// renderPrepared draws cmds into r.pm in two passes; it reports false, with
// the picture untouched, when the picture needs the general path.
func (r *renderer) renderPrepared(ctx context.Context, cmds []Command) (bool, error) {
	if renderNoPrepared {
		return false, nil
	}
	steps, ok := r.planPrepared(cmds)
	if !ok {
		return false, nil
	}
	w, h := r.pm.Rect.Dx(), r.pm.Rect.Dy()
	workers := oneimage.Parallelism()
	aa := !r.cfg.noAA
	preparedEachScratch(workers, len(steps), 2, func(lo, hi int, ws *workerScratch) {
		if ctxErr(ctx) != nil {
			return
		}
		for i := lo; i < hi; i++ {
			if !steps[i].clear {
				steps[i].prepare(w, h, aa, &ws.shape)
			}
		}
	})
	if err := ctxErr(ctx); err != nil {
		return true, err
	}
	// the steps that reach each band, in order
	nb := (h + preparedBand - 1) / preparedBand
	lists := make([][]int32, nb)
	for i := range steps {
		s := &steps[i]
		switch {
		case s.clear:
			for b := range lists {
				lists[b] = append(lists[b], int32(i))
			}
		case s.rz != nil:
			first, end := s.rz.Bands()
			for b := max(first, 0); b < min(end, nb); b++ {
				lists[b] = append(lists[b], int32(i))
			}
		}
	}
	// Bands with more shapes take longer; starting with those leaves the cheap
	// ones to fill the gaps at the end. The bands do not overlap, so the order
	// does not change a pixel.
	order := make([]int, nb)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return len(lists[order[a]]) > len(lists[order[b]]) })
	pm := r.pm
	preparedEachScratch(workers, nb, 1, func(lo, hi int, ws *workerScratch) {
		if len(ws.cov) < w*preparedBand {
			ws.cov = make([]float32, w*preparedBand)
		}
		cov := ws.cov
		for _, b := range order[lo:hi] {
			if ctxErr(ctx) != nil {
				return
			}
			y0, y1 := b*preparedBand, min((b+1)*preparedBand, h)
			for _, si := range lists[b] {
				s := &steps[si]
				if s.clear {
					if v, ok := pm.SubImage(image.Rect(0, y0, w, y1)).(*oneimage.Pixmap); ok {
						_ = v.ClearColor(s.color)
					}
					continue
				}
				rc := *s.rz
				rc.ResetScratch()
				rc.SetScratch(ws.raster)
				paintPreparedBand(pm, &rc, b, cov, &s.cs)
				ws.raster = rc.Scratch()
			}
		}
	})
	err := ctxErr(ctx)
	if err == nil {
		for i := range steps {
			if steps[i].rz != nil {
				steps[i].rz.Release()
				steps[i].rz = nil
			}
		}
	}
	return true, err
}

// paintPreparedBand lays the solid colour cs over the rows of band b that the
// raster covers.
func paintPreparedBand(pm *oneimage.Pixmap, rc *raster.Rasterizer, b int, cov []float32, cs *[4]float32) {
	nw := rc.X1 - rc.X0
	cov = cov[:preparedBand*nw]
	y0, y1 := rc.Rows(b, cov)
	for y := y0; y < y1; y++ {
		row := pm.Pix8[y*pm.Stride+rc.X0*4 : y*pm.Stride+rc.X1*4]
		cr := cov[(y-y0)*nw : (y-y0+1)*nw]
		if live := rc.Live(y - y0); live != nil {
			shape.SolidLive(row, cr, live, rc.Full(y-y0), cs, cs[3])
			continue
		}
		i0, i1 := 0, nw
		for i0 < i1 && cr[i0] <= 0 {
			i0++
		}
		for i1 > i0 && cr[i1-1] <= 0 {
			i1--
		}
		if i0 < i1 {
			shape.SolidRow(row[4*i0:4*i1], cr[i0:i1], cs, cs[3])
		}
	}
}

// workerScratch is what each goroutine of a pass keeps between its chunks:
// the rasteriser's buffers, a coverage band and the flattening buffers.
type workerScratch struct {
	raster raster.Scratch
	cov    []float32
	shape  shape.Scratch
}

// trim drops buffers that one large picture grew, so the pool does not keep
// them.
func (ws *workerScratch) trim() {
	const limit = 1 << 18
	ws.shape.Trim(limit)
	if len(ws.raster.Acc) > limit {
		ws.raster = raster.Scratch{}
	}
	if len(ws.cov) > limit {
		ws.cov = nil
	}
}

// workerPool keeps the scratch of finished passes for the next render: its
// buffers are all-zero or overwritten before use, so reuse changes no result.
var workerPool = sync.Pool{New: func() any { return new(workerScratch) }}

// preparedEachScratch calls fn over [0, n) in chunks of chunk items, taken in
// turn by up to workers goroutines (the caller's goroutine is one of them).
// The chunks never overlap, so the result does not depend on who takes which.
func preparedEachScratch(workers, n, chunk int, fn func(lo, hi int, ws *workerScratch)) {
	workers = max(1, min(workers, (n+chunk-1)/chunk))
	var next atomic.Int64
	work := func() {
		ws := workerPool.Get().(*workerScratch)
		for {
			lo := int(next.Add(int64(chunk))) - chunk
			if lo >= n {
				// Not deferred: a scratch that was in use when a panic
				// unwound is not handed on.
				ws.trim()
				workerPool.Put(ws)
				return
			}
			fn(lo, min(lo+chunk, n), ws)
		}
	}
	var wg sync.WaitGroup
	for k := 1; k < workers; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			work()
		}()
	}
	work()
	wg.Wait()
}
