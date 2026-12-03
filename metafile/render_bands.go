package metafile

import (
	"context"
	"image"
	"math"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneimage"
)

// A picture made only of state changes, solid fills and solid strokes can be
// drawn in bands of rows side by side: each band replays the whole command
// list into its own rows (a view of the output) and skips a shape that cannot
// reach them. Every pixel is still the result of the same commands in the
// same order, so the output does not depend on how many goroutines run. The
// bands are a fixed height, so it is the picture, not the machine, that
// decides whether bands are used. A band's coordinates are shifted by its
// first row, which can move an edge by the last bit of a float and so change
// a pixel whose coverage sits exactly on a rounding boundary by one level.
// Pictures with text, bitmaps, gradients, hatches or other paints, whose
// results depend on the whole surface, are drawn in one piece.

const (
	// renderBandMinRows is the least height of a band: a shape that straddles
	// two bands is drawn twice, so thin bands waste work.
	renderBandMinRows = 64
	// renderBandCount is how many bands a tall picture is cut into.
	renderBandCount = 12
	// renderBandMinCmds is the fewest commands worth drawing in bands.
	renderBandMinCmds = 64
)

// bandBox is the rows of the output a command can touch.
type bandBox struct{ top, bottom float64 }

// bandPlan returns the rows each command can reach (in whole-output pixels),
// and false when the picture has a command that needs the whole surface.
func bandPlan(cmds []Command, base Matrix) ([]bandBox, bool) {
	boxes := make([]bandBox, len(cmds))
	cur := base
	var stack []Matrix
	all := bandBox{math.Inf(-1), math.Inf(1)}
	for i, cmd := range cmds {
		boxes[i] = all
		switch c := cmd.(type) {
		case SetTransform:
			cur = c.Transform.Mul(base)
		case Save:
			stack = append(stack, cur)
		case Restore:
			if n := len(stack); n > 0 {
				cur, stack = stack[n-1], stack[:n-1]
			}
		case Clip, OffsetClip, Clear, RenderingHints, BeginPicture, Comment, Diagnostic:
		case FillPath:
			switch c.Paint.(type) {
			case nil, SolidPaint, *SolidPaint:
			default:
				return nil, false
			}
			boxes[i] = bandReach(c.Path, cur, 0, 1, false, false)
		case StrokePath:
			p := c.Pen
			if p.Paint != nil || p.Plus != nil || p.IsInsideFrame {
				return nil, false
			}
			boxes[i] = bandReach(c.Path, cur, p.Width, p.MiterLimit, p.IsCosmetic, p.Join == JoinMiter)
		default:
			return nil, false
		}
	}
	return boxes, true
}

// bandReach bounds the rows a path under cur can touch with a pen of the
// given logical width (0 for a fill): the mapped box grown by the pen's
// reach from the centre line (half its width, square caps and miter joins
// reach further) and a margin for edge pixels and half-pixel placement.
func bandReach(p Outline, cur Matrix, width, miter float64, cosmetic, miterJoin bool) bandBox {
	b := reachBox(p, cur, width, miter, cosmetic, miterJoin)
	if !(b.Top <= b.Bottom) || math.IsInf(b.Top, 0) || math.IsInf(b.Bottom, 0) {
		return bandBox{math.Inf(-1), math.Inf(1)}
	}
	return bandBox{b.Top, b.Bottom}
}

// reachBox is the box of output pixels a path under cur can touch: its mapped
// box grown by the pen's reach and a margin (see bandReach).
func reachBox(p Outline, cur Matrix, width, miter float64, cosmetic, miterJoin bool) Rect {
	return reachBoxFrom(p.boundsUnder(cur), cur, width, miter, cosmetic, miterJoin)
}

// reachBoxFrom is reachBox for a path whose bounds under cur are b.
func reachBoxFrom(b Rect, cur Matrix, width, miter float64, cosmetic, miterJoin bool) Rect {
	w := 0.0
	if width > 0 {
		sc := math.Hypot(cur[0], cur[1]) + math.Hypot(cur[2], cur[3])
		w = math.Max(width*sc, 1)
		if cosmetic {
			w = 1
		}
		f := 1.5 // a square cap reaches half the width times sqrt 2
		if miterJoin {
			f = math.Max(f, miter)
		}
		w = w / 2 * f
	}
	m := w + 4
	return Rect{Left: b.Left - m, Top: b.Top - m, Right: b.Right + m, Bottom: b.Bottom + m}
}

// renderBands draws cmds into r.pm in bands; boxes is bandPlan's result.
func (r *renderer) renderBands(ctx context.Context, cmds []Command, boxes []bandBox) error {
	w, h := r.pm.Rect.Dx(), r.pm.Rect.Dy()
	rows := max(renderBandMinRows, (h+renderBandCount-1)/renderBandCount)
	nb := (h + rows - 1) / rows
	workers := min(oneimage.Parallelism(), nb)
	var next atomic.Int64
	var failed atomic.Value
	var wg sync.WaitGroup
	for k := 0; k < workers; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				b := int(next.Add(1)) - 1
				if b >= nb || failed.Load() != nil {
					return
				}
				y0, y1 := b*rows, min((b+1)*rows, h)
				view, ok := r.pm.SubImage(image.Rect(0, y0, w, y1)).(*oneimage.Pixmap)
				if !ok {
					failed.CompareAndSwap(nil, context.Canceled)
					return
				}
				br := &renderer{pm: view, cfg: r.cfg, fonts: r.fonts}
				br.base = r.base
				br.base[5] -= float64(y0)
				br.cur = br.base
				lo, hi := float64(y0), float64(y1)
				for i, cmd := range cmds {
					if i&255 == 0 {
						if err := ctxErr(ctx); err != nil {
							failed.CompareAndSwap(nil, err)
							return
						}
					}
					if bx := boxes[i]; bx.bottom < lo || bx.top > hi {
						// Out of reach: only commands that draw are skipped,
						// and their boxes are finite.
						switch cmd.(type) {
						case FillPath, StrokePath:
							continue
						}
					}
					br.command(cmd)
				}
			}
		}()
	}
	wg.Wait()
	if e := failed.Load(); e != nil {
		return e.(error)
	}
	return nil
}
