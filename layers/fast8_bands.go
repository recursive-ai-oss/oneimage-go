package layers

import (
	"context"
	"image"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneimage"
)

// bandRows is how many rows of the output a render goroutine takes at once
// in a band render.
const bandRows = 4

// renderBands draws a region as full-width bands of rows instead of 128 by
// 128 tiles when the fused byte pass covers the whole region: every layer
// reads one long run per row, which the memory system streams, where a tile
// reads 512 bytes from each of the ten or so rows a layer-row apart. The
// fused pass works pixel by pixel and the plan (which layers, which weights)
// depends only on the layers, so a band gives the same bytes as the tiles it
// cuts across. It reports false, having drawn nothing that matters, when the
// region does not qualify.
func (sn *DocumentSnapshot) renderBands(ctx context.Context, r image.Rectangle, out *oneimage.Pixmap) (bool, error) {
	d := sn.doc
	if d.cache.budget >= 0 || out.Pix8 == nil || r.Dx() < 2*layerTile {
		return false, nil
	}
	c := &lctx{sn: sn}
	if layersNoFast8 || !c.fast8Eligible() {
		return false, nil
	}
	c.rect, c.w, c.h = r, r.Dx(), r.Dy()
	if _, ok := c.fusedPlan(r, sn.background8()); !ok {
		return false, nil
	}
	nb := (r.Dy() + bandRows - 1) / bandRows
	workers := min(workersFor(d.opts.Parallelism), nb)
	var next int64 = -1
	var failed atomic.Bool
	var cerr atomic.Value
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := &lctx{sn: sn}
			for !failed.Load() {
				b := int(atomic.AddInt64(&next, 1))
				if b >= nb {
					return
				}
				if err := ctx.Err(); err != nil {
					cerr.CompareAndSwap(nil, err)
					failed.Store(true)
					return
				}
				y0 := r.Min.Y + b*bandRows
				br := image.Rect(r.Min.X, y0, r.Max.X, min(y0+bandRows, r.Max.Y))
				if !c.computeTile8Rows(br, out.Pix8[(y0-r.Min.Y)*out.Stride:], out.Stride) {
					failed.Store(true)
					return
				}
			}
		}()
	}
	wg.Wait()
	if e := cerr.Load(); e != nil {
		return false, e.(error)
	}
	if failed.Load() {
		return false, nil
	}
	tx := (r.Max.X-1)/layerTile - r.Min.X/layerTile + 1
	ty := (r.Max.Y-1)/layerTile - r.Min.Y/layerTile + 1
	atomic.AddInt64(&d.stats.TilesComputed, int64(tx*ty))
	return true, nil
}
