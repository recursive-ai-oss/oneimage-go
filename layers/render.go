package layers

import (
	"container/list"
	"context"
	"fmt"
	"image"
	"math"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneimage/internal/blend"

	"recursiveai.org/go/oneimage"
)

// DocumentSnapshot is an immutable copy of a document's state. Render it
// from any goroutine while the document goes on changing; the pixels of the
// state it was taken in never change.
type DocumentSnapshot struct {
	doc    *Document
	rev    uint64
	w, h   int
	format oneimage.PixelFormat
	bg     [4]float32
	linear bool
	nodes  []*rnode
}

// rnode is a layer frozen for rendering.
type rnode struct {
	kind          LayerKind
	visible       bool
	opacity, fill float32
	blend         oneimage.BlendMode
	clip, pass    bool
	mask          *rmask
	style         *LayerStyle
	pix           *pixStore
	x, y, w, h    int
	brush         oneimage.Brush
	op            oneimage.Op
	kids          []*rnode
	bounds        image.Rectangle
	whole         bool // can change any pixel of the document
	align         image.Rectangle
}

type rmask struct {
	pix              *pixStore
	x, y, w, h       int
	density, feather float32
	outside          uint8
}

func (n *rnode) eff() float32 { return n.opacity * n.fill }

// hasStyle reports whether the node draws any effect.
func (n *rnode) hasStyle() bool {
	if n.style == nil || (n.kind != KindPixel && n.kind != KindFill) {
		return false
	}
	for _, e := range n.style.Effects {
		if !e.common().Disabled {
			return true
		}
	}
	return false
}

// Snapshot freezes the document's current state in time proportional to the
// number of layers. Layer pixels are shared with the document until the
// document next writes them, which copies them first.
func (d *Document) Snapshot() *DocumentSnapshot { return d.snapshot(true) }

// snapshot freezes the state; share says whether the layers' pixels must be
// protected from later writes (a render that finishes before the caller can
// write again needs no protection).
func (d *Document) snapshot(share bool) *DocumentSnapshot {
	d.mu.RLock()
	rev := d.rev
	d.mu.RUnlock()
	bg := d.opts.Background
	sn := &DocumentSnapshot{doc: d, rev: rev, w: d.w, h: d.h, format: d.opts.Format, linear: d.opts.BlendInLinearLight,
		bg: [4]float32{float32(bg.R) / 255, float32(bg.G) / 255, float32(bg.B) / 255, float32(bg.A) / 255}}
	sn.nodes = freezeChildren(d.root, share)
	return sn
}

func freezeOne(l Layer, share bool) *rnode {
	b := l.lbase()
	n := &rnode{kind: l.Kind(), visible: b.visible, opacity: float32(b.opacity), fill: float32(b.fill), blend: b.blend, clip: b.clip, style: b.style.clone()}
	if m := b.mask; m != nil && m.enabled {
		if share {
			m.pix.shared.Store(true)
		}
		n.mask = &rmask{pix: m.pix, x: m.x, y: m.y, w: m.pix.pm.Rect.Dx(), h: m.pix.pm.Rect.Dy(), density: float32(m.density), feather: float32(m.feather), outside: m.outside}
	}
	if n.style != nil && !n.style.AlignBox.Empty() {
		n.align = n.style.AlignBox
	}
	switch t := l.(type) {
	case *PixelLayer:
		if share {
			t.pix.shared.Store(true)
		}
		n.pix, n.x, n.y = t.pix, t.x, t.y
		n.w, n.h = t.pix.pm.Rect.Dx(), t.pix.pm.Rect.Dy()
		n.bounds = image.Rect(n.x, n.y, n.x+n.w, n.y+n.h)
		if n.align.Empty() {
			n.align = n.bounds
		}
		if rc := n.style.reach(); rc > 0 {
			n.bounds = n.bounds.Inset(-rc)
		}
	case *FillLayer:
		n.brush, n.whole = t.brush, true
	case *AdjustmentLayer:
		n.op, n.whole = t.op, true
	case *GroupLayer:
		n.pass = t.passThrough
	}
	return n
}

func freezeChildren(g *GroupLayer, share bool) []*rnode {
	list := make([]*rnode, len(g.children))
	type frame struct {
		g    *GroupLayer
		dst  []*rnode
		own  *rnode
		next int
	}
	stack := []frame{{g: g, dst: list}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.next == len(f.g.children) {
			// children done: fold their bounds into the group's node
			if f.own != nil {
				for _, k := range f.dst {
					f.own.bounds = f.own.bounds.Union(k.bounds)
					f.own.whole = f.own.whole || k.whole
				}
			}
			stack = stack[:len(stack)-1]
			continue
		}
		c := f.g.children[f.next]
		n := freezeOne(c, share)
		f.dst[f.next] = n
		f.next++
		if cg, ok := c.(*GroupLayer); ok {
			n.kids = make([]*rnode, len(cg.children))
			stack = append(stack, frame{g: cg, dst: n.kids, own: n})
		}
	}
	return list
}

// Render computes the whole document.
func (sn *DocumentSnapshot) Render() (*oneimage.Pixmap, error) {
	return sn.RenderRegionContext(context.Background(), image.Rect(0, 0, sn.w, sn.h))
}

// RenderContext is [DocumentSnapshot.Render] that stops with ctx.Err() once ctx
// is cancelled; it is checked before each tile.
func (sn *DocumentSnapshot) RenderContext(ctx context.Context) (*oneimage.Pixmap, error) {
	return sn.RenderRegionContext(ctx, image.Rect(0, 0, sn.w, sn.h))
}

// RenderRegion computes the part of the document inside r (clipped to the
// document) and returns it as a pixmap whose bounds are r's size at the
// origin. Only the 128 by 128 tiles r touches are computed, and a tile
// whose layers have not changed since it was last computed comes from the
// cache. A region equals the same pixels of a whole render, at any degree of
// parallelism.
func (sn *DocumentSnapshot) RenderRegion(r image.Rectangle) (*oneimage.Pixmap, error) {
	return sn.RenderRegionContext(context.Background(), r)
}

// RenderRegionContext is [DocumentSnapshot.RenderRegion] that stops with
// ctx.Err() once ctx is cancelled; it is checked before each tile.
func (sn *DocumentSnapshot) RenderRegionContext(ctx context.Context, r image.Rectangle) (*oneimage.Pixmap, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r = r.Intersect(image.Rect(0, 0, sn.w, sn.h))
	if r.Empty() {
		return nil, fmt.Errorf("%w: the region lies outside the document", oneimage.ErrOperation)
	}
	out := oneimage.NewPixmap(image.Rect(0, 0, r.Dx(), r.Dy()), sn.format)
	d := sn.doc
	if done, err := sn.renderBands(ctx, r, out); err != nil {
		return nil, err
	} else if done {
		return out, nil
	}
	var tiles [][2]int
	for ty := r.Min.Y / layerTile; ty <= (r.Max.Y-1)/layerTile; ty++ {
		for tx := r.Min.X / layerTile; tx <= (r.Max.X-1)/layerTile; tx++ {
			tiles = append(tiles, [2]int{tx, ty})
		}
	}
	workers := min(workersFor(sn.doc.opts.Parallelism), len(tiles))
	var next int64 = -1
	var firstErr atomic.Value
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := &lctx{sn: sn}
			for {
				// A worker takes a few neighbouring tiles at a time: they read
				// the same rows of every layer, so the pages stay mapped.
				i0 := int(atomic.AddInt64(&next, layerGrab)) - layerGrab + 1
				for i := i0; i < min(i0+layerGrab, len(tiles)); i++ {
					if firstErr.Load() != nil {
						return
					}
					if err := ctx.Err(); err != nil {
						firstErr.CompareAndSwap(nil, err)
						return
					}
					if err := c.tile(tiles[i][0], tiles[i][1], r, out); err != nil {
						firstErr.CompareAndSwap(nil, err)
						return
					}
				}
				if i0 >= len(tiles) {
					return
				}
			}
		}()
	}
	wg.Wait()
	_ = d
	if e := firstErr.Load(); e != nil {
		return nil, e.(error)
	}
	return out, nil
}

// Render computes the current state of the whole document as an image with
// one frame in the document's format.
func (d *Document) Render() (*oneimage.Image, error) {
	return d.RenderContext(context.Background())
}

// RenderContext is [Document.Render] that stops with ctx.Err() once ctx is
// cancelled; it is checked before each tile.
func (d *Document) RenderContext(ctx context.Context) (*oneimage.Image, error) {
	pm, err := d.snapshot(false).RenderContext(ctx)
	if err != nil {
		return nil, err
	}
	return oneimage.NewImage(pm), nil
}

// RenderRegion is [DocumentSnapshot.RenderRegion] on the current state.
func (d *Document) RenderRegion(r image.Rectangle) (*oneimage.Pixmap, error) {
	return d.snapshot(false).RenderRegion(r)
}

// RenderRegionContext is [Document.RenderRegion] with the cancellation of
// [Document.RenderContext].
func (d *Document) RenderRegionContext(ctx context.Context, r image.Rectangle) (*oneimage.Pixmap, error) {
	return d.snapshot(false).RenderRegionContext(ctx, r)
}

// ---------------------------------------------------------------- tile cache

type layerTileCache struct {
	mu     sync.Mutex
	budget int64
	used   int64
	lru    *list.List
	byKey  map[int]*list.Element
}

type layerCached struct {
	key  int
	rev  uint64
	px8  []uint8
	px16 []uint16
	pxf  []float32
}

func (e *layerCached) size() int64 { return int64(len(e.px8) + 2*len(e.px16) + 4*len(e.pxf)) }

func newLayerTileCache(budget int64) *layerTileCache {
	return &layerTileCache{budget: budget, lru: list.New(), byKey: map[int]*list.Element{}}
}

// get returns the cached tile for key when it is valid for a render at
// revision rev: nothing under it changed between the two revisions.
func (c *layerTileCache) get(key int, rev, changed uint64) *layerCached {
	if c.budget < 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el := c.byKey[key]
	if el == nil {
		return nil
	}
	e := el.Value.(*layerCached)
	if e.rev != rev && changed > min(e.rev, rev) {
		return nil
	}
	c.lru.MoveToFront(el)
	return e
}

func (c *layerTileCache) put(e *layerCached) {
	if c.budget < 0 || e.size() > c.budget {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.byKey[e.key]; el != nil {
		c.used -= el.Value.(*layerCached).size()
		c.lru.Remove(el)
	}
	c.byKey[e.key] = c.lru.PushFront(e)
	c.used += e.size()
	for c.used > c.budget && c.lru.Len() > 1 {
		el := c.lru.Back()
		old := el.Value.(*layerCached)
		c.used -= old.size()
		delete(c.byKey, old.key)
		c.lru.Remove(el)
	}
}

// ---------------------------------------------------------------- tiles

// layersNoFast8 turns the byte tile path off; tests compare the two paths.
var layersNoFast8 bool

// layerGrab is how many neighbouring tiles a render goroutine takes at once.
const layerGrab = 4

// lctx is the working state of one render goroutine.
type lctx struct {
	sn   *DocumentSnapshot
	rect image.Rectangle // the tile being computed, document coordinates
	w, h int
	maxv float32 // 255 or 65535; 0 for float documents (no rounding)
	inv  float32
	pool [][]float32
	cbuf []float32 // reused by content: valid until the next call
	l8   l8state
	buf8 []uint8
	fst  [3][]uint64
	sink uint8 // keeps the loads of fusedTouch
	fast int8  // 0 unknown, 1 byte path, -1 float path
	err  error
}

// surf is a tile-sized NRGBA float surface.
type surf struct{ px []float32 }

func (c *lctx) getSurf() *surf {
	n := c.w * c.h * 4
	if k := len(c.pool); k > 0 && cap(c.pool[k-1]) >= n {
		p := c.pool[k-1][:n]
		c.pool = c.pool[:k-1]
		clear(p)
		return &surf{p}
	}
	return &surf{make([]float32, n)}
}

func (c *lctx) putSurf(s *surf) {
	if len(c.pool) < 12 {
		c.pool = append(c.pool, s.px[:cap(s.px)])
	}
}

// q rounds a 0..1 value to the document's sample depth, half up.
func (c *lctx) q(v float32) float32 {
	if c.maxv == 0 {
		return v
	}
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return float32(int32(float32(v*c.maxv)+0.5)) * c.inv
}

// tile computes (or fetches) one tile and copies the part inside r to out.
func (c *lctx) tile(tx, ty int, r image.Rectangle, out *oneimage.Pixmap) error {
	sn, d := c.sn, c.sn.doc
	tr := image.Rect(tx*layerTile, ty*layerTile, min((tx+1)*layerTile, sn.w), min((ty+1)*layerTile, sn.h))
	key := ty*d.tw + tx
	d.mu.RLock()
	changed := d.tileRev[key]
	d.mu.RUnlock()
	e := d.cache.get(key, sn.rev, changed)
	if c.fast == 0 {
		c.fast = -1
		if !layersNoFast8 && c.fast8Eligible() {
			c.fast = 1
		}
	}
	if e == nil && d.cache.budget < 0 && c.fast > 0 {
		if tr.In(r) && out.Pix8 != nil {
			// A tile inside the region is drawn straight into the output.
			o := (tr.Min.Y-r.Min.Y)*out.Stride + (tr.Min.X-r.Min.X)*4
			if c.computeTile8Rows(tr, out.Pix8[o:], out.Stride) {
				atomic.AddInt64(&d.stats.TilesComputed, 1)
				return nil
			}
			c.fast = -1
		} else {
			if n := tr.Dx() * tr.Dy() * 4; cap(c.buf8) < n {
				c.buf8 = make([]uint8, n)
			}
			if c.computeTile8(tr, c.buf8) {
				atomic.AddInt64(&d.stats.TilesComputed, 1)
				ov := tr.Intersect(r)
				for y := ov.Min.Y; y < ov.Max.Y; y++ {
					so := ((y-tr.Min.Y)*tr.Dx() + (ov.Min.X - tr.Min.X)) * 4
					do := (y-r.Min.Y)*out.Stride + (ov.Min.X-r.Min.X)*4
					copy(out.Pix8[do:do+ov.Dx()*4], c.buf8[so:so+ov.Dx()*4])
				}
				return nil
			}
			c.fast = -1
		}
	}
	if e == nil && d.cache.budget < 0 {
		// Nothing is kept, so the tile goes straight to the output.
		s, err := c.computeSurf(tr)
		if err != nil {
			return err
		}
		atomic.AddInt64(&d.stats.TilesComputed, 1)
		c.storeSurf(s, tr, r, out)
		c.putSurf(s)
		return nil
	}
	if e != nil {
		atomic.AddInt64(&d.stats.TilesReused, 1)
	} else {
		var err error
		if e, err = c.compute(tr, key); err != nil {
			return err
		}
		atomic.AddInt64(&d.stats.TilesComputed, 1)
		d.cache.put(e)
	}
	// copy the intersection of the tile and the region
	ov := tr.Intersect(r)
	nch := 4
	for y := ov.Min.Y; y < ov.Max.Y; y++ {
		so := ((y-tr.Min.Y)*tr.Dx() + (ov.Min.X - tr.Min.X)) * nch
		do := (y-r.Min.Y)*out.Stride + (ov.Min.X-r.Min.X)*nch
		n := ov.Dx() * nch
		switch {
		case e.px8 != nil:
			copy(out.Pix8[do:do+n], e.px8[so:so+n])
		case e.px16 != nil:
			copy(out.Pix16[do:do+n], e.px16[so:so+n])
		default:
			copy(out.PixF[do:do+n], e.pxf[so:so+n])
		}
	}
	return nil
}

// computeSurf folds every layer over the background for one tile. The caller
// returns the surface with putSurf.
func (c *lctx) computeSurf(tr image.Rectangle) (*surf, error) {
	sn := c.sn
	c.rect, c.w, c.h, c.err = tr, tr.Dx(), tr.Dy(), nil
	switch sn.format.Sample {
	case oneimage.Uint8:
		c.maxv = 255
	case oneimage.Uint16:
		c.maxv = 65535
	default:
		c.maxv = 0
	}
	if c.maxv != 0 {
		c.inv = 1 / c.maxv
	}
	s := c.getSurf()
	bg := [4]float32{c.q(sn.bg[0]), c.q(sn.bg[1]), c.q(sn.bg[2]), c.q(sn.bg[3])}
	if bg[3] == 0 {
		bg = [4]float32{}
	}
	if bg != [4]float32{} {
		for i := 0; i < len(s.px); i += 4 {
			copy(s.px[i:i+4], bg[:])
		}
	}
	c.fold(sn.nodes, s, 1)
	if c.err != nil {
		c.putSurf(s)
		return nil, c.err
	}
	return s, nil
}

// storeSurf converts the part of tile tr inside r to the document's sample
// type and writes it to out (whose origin is r's corner).
func (c *lctx) storeSurf(s *surf, tr, r image.Rectangle, out *oneimage.Pixmap) {
	ov := tr.Intersect(r)
	for y := ov.Min.Y; y < ov.Max.Y; y++ {
		so := ((y-tr.Min.Y)*tr.Dx() + (ov.Min.X - tr.Min.X)) * 4
		do := (y-r.Min.Y)*out.Stride + (ov.Min.X-r.Min.X)*4
		n := ov.Dx() * 4
		src := s.px[so : so+n]
		switch {
		case out.Pix8 != nil:
			dst := out.Pix8[do : do+n]
			for i, v := range src {
				dst[i] = uint8(float32(v*255) + 0.5)
			}
		case out.Pix16 != nil:
			dst := out.Pix16[do : do+n]
			for i, v := range src {
				dst[i] = uint16(float32(v*65535) + 0.5)
			}
		default:
			copy(out.PixF[do:do+n], src)
		}
	}
}

// compute folds every layer over the background for one tile and keeps the
// result in the sample type of the document.
func (c *lctx) compute(tr image.Rectangle, key int) (*layerCached, error) {
	sn := c.sn
	if c.fast > 0 {
		buf := make([]uint8, tr.Dx()*tr.Dy()*4)
		if c.computeTile8(tr, buf) {
			return &layerCached{key: key, rev: sn.rev, px8: buf}, nil
		}
		c.fast = -1
	}
	s, err := c.computeSurf(tr)
	if err != nil {
		return nil, err
	}
	e := &layerCached{key: key, rev: sn.rev}
	switch sn.format.Sample {
	case oneimage.Uint8:
		e.px8 = make([]uint8, len(s.px))
		for i, v := range s.px {
			e.px8[i] = uint8(float32(v*255) + 0.5)
		}
	case oneimage.Uint16:
		e.px16 = make([]uint16, len(s.px))
		for i, v := range s.px {
			e.px16[i] = uint16(float32(v*65535) + 0.5)
		}
	default:
		e.pxf = append([]float32(nil), s.px...)
	}
	c.putSurf(s)
	return e, nil
}

// fold draws nodes, bottom first, onto s. Layers clipped to a base are drawn
// with it as one run.
func (c *lctx) fold(nodes []*rnode, s *surf, depth int) {
	if depth > MaxGroupDepth+2 {
		c.err = layerErr("groups nest deeper than %d", MaxGroupDepth)
		return
	}
	for i := 0; i < len(nodes) && c.err == nil; {
		n := nodes[i]
		j := i + 1
		if n.kind != KindAdjustment && !n.clip {
			for j < len(nodes) && nodes[j].clip {
				j++
			}
		}
		if j == i+1 {
			c.drawOne(n, s, depth)
		} else {
			c.drawRun(nodes[i:j], s, depth)
		}
		i = j
	}
}

func (c *lctx) reaches(n *rnode) bool { return n.whole || n.bounds.Overlaps(c.rect) }

func (c *lctx) drawOne(n *rnode, s *surf, depth int) {
	if !n.visible || n.opacity <= 0 || !c.reaches(n) {
		return
	}
	styled := n.hasStyle()
	if n.eff() <= 0 && !styled {
		return
	}
	switch n.kind {
	case KindPixel, KindFill:
		if styled {
			c.drawStyled(n, s)
			return
		}
		cov := c.maskCov(n.mask, c.rect)
		if n.kind == KindPixel && n.blend == oneimage.BlendNormal && !c.sn.linear && c.blendPixelsU8(s, n, cov) {
			return
		}
		content := c.content(n, c.rect)
		if content == nil {
			return
		}
		c.blendOnto(s.px, content, cov, n.blend, oneimage.CompSrcOver, n.eff())
	case KindAdjustment:
		c.adjustInto(s, n)
	case KindGroup:
		k := n.eff()
		if k <= 0 {
			return
		}
		cov := c.maskCov(n.mask, c.rect)
		if n.pass {
			if k >= 1 && cov == nil {
				c.fold(n.kids, s, depth+1)
				return
			}
			backup := c.getSurf()
			copy(backup.px, s.px)
			c.fold(n.kids, s, depth+1)
			c.mixBack(s.px, backup.px, k, cov)
			c.putSurf(backup)
			return
		}
		t := c.getSurf()
		c.fold(n.kids, t, depth+1)
		c.blendOnto(s.px, t.px, cov, n.blend, oneimage.CompSrcOver, k)
		c.putSurf(t)
	}
}

// drawRun draws a base and the layers clipped to it: all on a transparent
// surface (the base as it is, each clipped layer source-atop with its own
// mode, opacity and mask), then the surface over s with the base's mode,
// opacity and mask.
func (c *lctx) drawRun(run []*rnode, s *surf, depth int) {
	base := run[0]
	if !base.visible || base.eff() <= 0 || !c.reaches(base) {
		return
	}
	t := c.getSurf()
	defer c.putSurf(t)
	if base.kind == KindGroup {
		c.fold(base.kids, t, depth+1)
	} else if content := c.content(base, c.rect); content != nil {
		copy(t.px, content)
	}
	for _, l := range run[1:] {
		c.drawClipped(l, t, depth+1)
	}
	c.blendOnto(s.px, t.px, c.maskCov(base.mask, c.rect), base.blend, oneimage.CompSrcOver, base.eff())
}

// drawClipped draws l onto the clipping surface t, only where t has alpha.
func (c *lctx) drawClipped(l *rnode, t *surf, depth int) {
	if !l.visible || l.eff() <= 0 || c.err != nil {
		return
	}
	if depth > MaxGroupDepth+2 {
		c.err = layerErr("groups nest deeper than %d", MaxGroupDepth)
		return
	}
	k := l.eff()
	switch l.kind {
	case KindPixel, KindFill:
		if !c.reaches(l) {
			return
		}
		if content := c.content(l, c.rect); content != nil {
			c.blendOnto(t.px, content, c.maskCov(l.mask, c.rect), l.blend, oneimage.CompSrcAtop, k)
		}
	case KindAdjustment:
		c.adjustInto(t, l)
	case KindGroup:
		cov := c.maskCov(l.mask, c.rect)
		if !l.pass {
			g := c.getSurf()
			c.fold(l.kids, g, depth+1)
			c.blendOnto(t.px, g.px, cov, l.blend, oneimage.CompSrcAtop, k)
			c.putSurf(g)
			return
		}
		var backup *surf
		if k < 1 || cov != nil {
			backup = c.getSurf()
			copy(backup.px, t.px)
		}
		for _, kid := range l.kids {
			c.drawClipped(kid, t, depth+1)
		}
		if backup != nil {
			c.mixBack(t.px, backup.px, k, cov)
			c.putSurf(backup)
		}
	}
}

// content returns the layer's NRGBA pixels over r (nil when the
// layer is empty there). The slice belongs to the context and is valid until
// the next call.
func (c *lctx) content(n *rnode, r image.Rectangle) []float32 {
	w, h := r.Dx(), r.Dy()
	var ov image.Rectangle
	if n.kind == KindPixel {
		ov = r.Intersect(image.Rect(n.x, n.y, n.x+n.w, n.y+n.h))
		if ov.Empty() {
			return nil
		}
	}
	if cap(c.cbuf) < w*h*4 {
		c.cbuf = make([]float32, w*h*4)
	}
	out := c.cbuf[:w*h*4]
	if ov != r { // a layer that covers the tile overwrites every sample
		clear(out)
	}
	switch n.kind {
	case KindPixel:
		pm := c.sn.doc.spill.pageIn(n.pix)
		for y := ov.Min.Y; y < ov.Max.Y; y++ {
			so := (y-n.y)*pm.Stride + (ov.Min.X-n.x)*4
			do := ((y-r.Min.Y)*w + (ov.Min.X - r.Min.X)) * 4
			cnt := ov.Dx() * 4
			switch {
			case pm.Pix8 != nil:
				for i, v := range pm.Pix8[so : so+cnt] {
					out[do+i] = float32(v) * (1.0 / 255)
				}
			case pm.Pix16 != nil:
				for i, v := range pm.Pix16[so : so+cnt] {
					out[do+i] = float32(v) * (1.0 / 65535)
				}
			default:
				copy(out[do:do+cnt], pm.PixF[so:so+cnt])
			}
		}
	case KindFill:
		row := make([]float32, w*4)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			n.brush.FillRow(r.Min.X, y, row)
			for i, v := range row {
				if !(v > 0) {
					v = 0
				} else if v > 1 {
					v = 1
				}
				out[(y-r.Min.Y)*w*4+i] = c.q(v)
			}
		}
	}
	return out
}

// blendOnto composites the NRGBA tile src onto dst with mode and
// operator. cov (nil for none) scales the source alpha and op scales it
// again. Each result is rounded to the document's depth.
func (c *lctx) blendOnto(dst, src, cov []float32, mode oneimage.BlendMode, comp oneimage.AlphaComposition, op float32) {
	n := len(dst) / 4
	linear := c.sn.linear
	fast := mode == oneimage.BlendNormal && comp == oneimage.CompSrcOver && !linear
	skip0 := comp == oneimage.CompSrcOver || comp == oneimage.CompSrcAtop
	for i := 0; i < n; i++ {
		sp := src[4*i : 4*i+4 : 4*i+4]
		sa := sp[3]
		if cov != nil {
			sa = c.q(sa * cov[i])
		}
		if sa <= 0 && skip0 {
			continue
		}
		dp := dst[4*i : 4*i+4 : 4*i+4]
		if fast {
			sa = float32(sa * op) // rounded here so it is never fused into the sum below
			if sa <= 0 {
				continue
			}
			ab := dp[3]
			ia := float32(ab * (1 - sa))
			ao := sa + ia
			if ao <= 0 {
				dp[0], dp[1], dp[2], dp[3] = 0, 0, 0, 0
				continue
			}
			k := 1 / ao
			dp[0] = c.q((float32(sp[0]*sa) + float32(dp[0]*ia)) * k)
			dp[1] = c.q((float32(sp[1]*sa) + float32(dp[1]*ia)) * k)
			dp[2] = c.q((float32(sp[2]*sa) + float32(dp[2]*ia)) * k)
			dp[3] = c.q(ao)
			continue
		}
		d := [4]float64{float64(dp[0]), float64(dp[1]), float64(dp[2]), float64(dp[3])}
		s := [4]float64{float64(sp[0]), float64(sp[1]), float64(sp[2]), float64(sa)}
		if linear {
			for k := 0; k < 3; k++ {
				d[k], s[k] = toneS2L(d[k]), toneS2L(s[k])
			}
		}
		blend.Pixel(&d, &s, uint8(mode), uint8(comp), float64(op))
		if linear {
			for k := 0; k < 3; k++ {
				d[k] = toneL2S(d[k])
			}
		}
		dp[0], dp[1], dp[2], dp[3] = c.q(float32(d[0])), c.q(float32(d[1])), c.q(float32(d[2])), c.q(float32(d[3]))
	}
}

// mixBack sets dst to backup + k*(dst - backup) on premultiplied values, with
// k scaled per pixel by cov (nil for none).
func (c *lctx) mixBack(dst, backup []float32, k float32, cov []float32) {
	for i := 0; i < len(dst)/4; i++ {
		kk := k
		if cov != nil {
			kk = float32(kk * cov[i])
		}
		d, b := dst[4*i:4*i+4:4*i+4], backup[4*i:4*i+4:4*i+4]
		ra, ba := d[3], b[3]
		a := ba + float32(kk*(ra-ba))
		if a <= 0 {
			d[0], d[1], d[2], d[3] = 0, 0, 0, 0
			continue
		}
		for j := 0; j < 3; j++ {
			pb := float32(b[j] * ba)
			d[j] = c.q((pb + float32(kk*(float32(d[j]*ra)-pb))) / a)
		}
		d[3] = c.q(a)
	}
}

// adjustInto applies an adjustment layer to s: the adjusted colour (alpha
// untouched) is blended over the backdrop with the layer's mode, then mixed
// back by opacity and mask.
func (c *lctx) adjustInto(s *surf, n *rnode) {
	if !n.visible || n.eff() <= 0 || c.err != nil {
		return
	}
	pm := oneimage.NewPixmap(image.Rect(0, 0, c.w, c.h), c.sn.format)
	for i, v := range s.px {
		switch {
		case pm.Pix8 != nil:
			pm.Pix8[i] = uint8(float32(v*255) + 0.5)
		case pm.Pix16 != nil:
			pm.Pix16[i] = uint16(float32(v*65535) + 0.5)
		default:
			pm.PixF[i] = v
		}
	}
	res, err := n.op.Apply(oneimage.NewImage(pm))
	if err != nil {
		c.err = err
		return
	}
	var rp *oneimage.Pixmap
	if res != nil && len(res.Frames) > 0 {
		rp = oneimage.FromImage(res.Frames[0].Image)
	}
	if rp == nil || rp.Format != pm.Format || rp.Rect.Dx() != c.w || rp.Rect.Dy() != c.h {
		c.err = fmt.Errorf("%w: an adjustment must keep the size and format of its input", oneimage.ErrOperation)
		return
	}
	adj := make([]float32, len(s.px))
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w*4; x++ {
			var v float32
			switch {
			case rp.Pix8 != nil:
				v = float32(rp.Pix8[y*rp.Stride+x]) * (1.0 / 255)
			case rp.Pix16 != nil:
				v = float32(rp.Pix16[y*rp.Stride+x]) * (1.0 / 65535)
			default:
				v = rp.PixF[y*rp.Stride+x]
			}
			adj[y*c.w*4+x] = v
		}
	}
	backup := c.getSurf()
	defer c.putSurf(backup)
	copy(backup.px, s.px)
	if n.blend != oneimage.BlendNormal {
		// the adjusted backdrop is blended over the backdrop with the mode
		copy(s.px, backup.px)
		c.blendOnto(s.px, adj, nil, n.blend, oneimage.CompSrcOver, 1)
	} else {
		copy(s.px, adj)
	}
	c.mixBack(s.px, backup.px, n.eff(), c.maskCov(n.mask, c.rect))
}

// maskCov returns the per-pixel coverage of the mask over r (nil when there
// is none).
func (c *lctx) maskCov(m *rmask, r image.Rectangle) []float32 {
	if m == nil {
		return nil
	}
	w, h := r.Dx(), r.Dy()
	pad := 0
	if m.feather > 0 {
		pad = int(math.Ceil(float64(m.feather)*4)) + 1
	}
	win := r.Inset(-pad)
	ww, wh := win.Dx(), win.Dy()
	field := make([]float32, ww*wh)
	pm := c.sn.doc.spill.pageIn(m.pix)
	out := float32(m.outside) * (1.0 / 255)
	at := func(mx, my int) float32 {
		return float32(pm.Pix8[my*pm.Stride+mx]) * (1.0 / 255)
	}
	for y := 0; y < wh; y++ {
		my := win.Min.Y + y - m.y
		for x := 0; x < ww; x++ {
			mx := win.Min.X + x - m.x
			switch {
			case mx >= 0 && mx < m.w && my >= 0 && my < m.h:
				field[y*ww+x] = at(mx, my)
			case m.feather > 0 && m.w > 0 && m.h > 0:
				// feathering blurs the mask's own pixels with clamped edges
				field[y*ww+x] = at(min(max(mx, 0), m.w-1), min(max(my, 0), m.h-1))
			default:
				field[y*ww+x] = out
			}
		}
	}
	if m.feather > 0 {
		layerGaussExact(field, ww, wh, float64(m.feather))
	}
	cov := make([]float32, w*h)
	d := m.density
	for y := 0; y < h; y++ {
		my := r.Min.Y + y - m.y
		for x := 0; x < w; x++ {
			mx := r.Min.X + x - m.x
			v := field[(y+pad)*ww+x+pad]
			if m.feather > 0 && !(mx >= 0 && mx < m.w && my >= 0 && my < m.h) {
				v = out
			}
			cov[y*w+x] = (1 - d) + float32(d*v)
		}
	}
	return cov
}

// blendPixelsU8 draws an 8-bit pixel layer with normal source-over straight
// from its bytes, without first widening the tile to floats. It does the
// arithmetic of blendOnto's normal path on the same values, so the result is
// the same bit for bit. It reports false when the layer is not 8-bit.
func (c *lctx) blendPixelsU8(s *surf, n *rnode, cov []float32) bool {
	pm := c.sn.doc.spill.pageIn(n.pix)
	if pm.Pix8 == nil || pm.Format.Channels() != 4 {
		return false
	}
	r := c.rect
	ov := r.Intersect(image.Rect(n.x, n.y, n.x+n.w, n.y+n.h))
	if ov.Empty() {
		return true
	}
	op := n.eff()
	maxv, inv := c.maxv, c.inv
	q := func(v float32) float32 {
		if maxv == 0 {
			return v
		}
		if !(v > 0) {
			return 0
		}
		if v >= 1 {
			return 1
		}
		return float32(int32(float32(v*maxv)+0.5)) * inv
	}
	cnt := ov.Dx()
	if maxv == 255 {
		for y := ov.Min.Y; y < ov.Max.Y; y++ {
			src := pm.Pix8[(y-n.y)*pm.Stride+(ov.Min.X-n.x)*4:]
			dst := s.px[((y-r.Min.Y)*c.w+(ov.Min.X-r.Min.X))*4:]
			var crow []float32
			if cov != nil {
				crow = cov[(y-r.Min.Y)*c.w+(ov.Min.X-r.Min.X):][:cnt]
			}
			blendRowU8Doc8(dst[:cnt*4:cnt*4], src[:cnt*4:cnt*4], crow, op)
		}
		return true
	}
	for y := ov.Min.Y; y < ov.Max.Y; y++ {
		src := pm.Pix8[(y-n.y)*pm.Stride+(ov.Min.X-n.x)*4:]
		src = src[: cnt*4 : cnt*4]
		dst := s.px[((y-r.Min.Y)*c.w+(ov.Min.X-r.Min.X))*4:]
		dst = dst[: cnt*4 : cnt*4]
		crow := (y-r.Min.Y)*c.w + (ov.Min.X - r.Min.X)
		for i := 0; i < cnt; i++ {
			sb := src[4*i : 4*i+4 : 4*i+4]
			sa := float32(sb[3]) * (1.0 / 255)
			if cov != nil {
				sa = q(sa * cov[crow+i])
			}
			if sa <= 0 {
				continue
			}
			sa = float32(sa * op) // rounded here so it is never fused into the sum below
			if sa <= 0 {
				continue
			}
			dp := dst[4*i : 4*i+4 : 4*i+4]
			ia := float32(dp[3] * (1 - sa))
			ao := sa + ia
			if ao <= 0 {
				dp[0], dp[1], dp[2], dp[3] = 0, 0, 0, 0
				continue
			}
			k := 1 / ao
			dp[0] = q((float32(float32(sb[0])*(1.0/255)*sa) + float32(dp[0]*ia)) * k)
			dp[1] = q((float32(float32(sb[1])*(1.0/255)*sa) + float32(dp[1]*ia)) * k)
			dp[2] = q((float32(float32(sb[2])*(1.0/255)*sa) + float32(dp[2]*ia)) * k)
			dp[3] = q(ao)
		}
	}
	return true
}

// layerQ8 rounds a 0..1 value to 8 bits, half up (lctx.q for an 8-bit document).
func layerQ8(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return float32(int32(float32(v*255)+0.5)) * (1.0 / 255)
}

// blendRowU8Doc8 is blendPixelsU8 for one row of an 8-bit document. When the
// source and backdrop alphas add up to exactly 1 (an opaque backdrop always
// does) the division by the result alpha is by 1 and is left out; the values
// are the same.
func blendRowU8Doc8(dst []float32, src []uint8, cov []float32, op float32) {
	// Flat areas repeat the same source and backdrop alpha, so the factors
	// that come from the two alphas are kept from the pixel before.
	var lsa, lab, ia, ao, k, qao float32 = -1, -1, 0, 0, 0, 0
	// A pixel is a function of its source bytes, its coverage and the
	// backdrop it lands on, so a repeat of the previous triple repeats the
	// previous result (flat fills, large uniform areas).
	var mSrc [4]uint8
	var mCov float32
	var mIn, mOut [4]float32
	haveMemo := false
	for i := 0; i < len(src)/4; i++ {
		sb := src[4*i : 4*i+4 : 4*i+4]
		dp := dst[4*i : 4*i+4 : 4*i+4]
		var cv float32
		if cov != nil {
			cv = cov[i]
		}
		if haveMemo && [4]uint8(sb) == mSrc && cv == mCov && dp[0] == mIn[0] && dp[1] == mIn[1] && dp[2] == mIn[2] && dp[3] == mIn[3] {
			*(*[4]float32)(dp) = mOut
			continue
		}
		mSrc, mCov, mIn = [4]uint8(sb), cv, [4]float32(dp)
		haveMemo = true
		sa := float32(sb[3]) * (1.0 / 255)
		if cov != nil {
			sa = layerQ8(sa * cov[i])
		}
		if sa <= 0 {
			mOut = [4]float32(dp)
			continue
		}
		sa = float32(sa * op) // rounded here so it is never fused into the sum below
		if sa <= 0 {
			mOut = [4]float32(dp)
			continue
		}
		if sa != lsa || dp[3] != lab {
			lsa, lab = sa, dp[3]
			ia = float32(lab * (1 - sa))
			ao = sa + ia
			k, qao = 0, 0
			if ao > 0 {
				k = 1 / ao
				qao = layerQ8(ao)
			}
		}
		if ao <= 0 {
			dp[0], dp[1], dp[2], dp[3] = 0, 0, 0, 0
			mOut = [4]float32(dp)
			continue
		}
		if ao == 1 {
			dp[0] = layerQ8(float32(float32(sb[0])*(1.0/255)*sa) + float32(dp[0]*ia))
			dp[1] = layerQ8(float32(float32(sb[1])*(1.0/255)*sa) + float32(dp[1]*ia))
			dp[2] = layerQ8(float32(float32(sb[2])*(1.0/255)*sa) + float32(dp[2]*ia))
			dp[3] = 1
			mOut = [4]float32(dp)
			continue
		}
		dp[0] = layerQ8((float32(float32(sb[0])*(1.0/255)*sa) + float32(dp[0]*ia)) * k)
		dp[1] = layerQ8((float32(float32(sb[1])*(1.0/255)*sa) + float32(dp[1]*ia)) * k)
		dp[2] = layerQ8((float32(float32(sb[2])*(1.0/255)*sa) + float32(dp[2]*ia)) * k)
		dp[3] = qao
		mOut = [4]float32(dp)
	}
}
