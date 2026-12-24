package layers

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"iter"
	"math"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneimage"
)

// A Document is a layered picture that renders on demand: pixel layers with
// offsets, groups, fill and adjustment layers, masks, clipping and layer
// styles, composited bottom to top over a background.
//
// A document is for one writer: build and edit it from one goroutine. A
// [DocumentSnapshot] is a frozen copy of the state taken in time proportional
// to the number of layers; it and the images rendered from it may be used
// from any goroutine while the document goes on changing.
//
// The zero Document is not usable; make one with [NewDocument].
//
// Compositing uses the same blend kernel as [Composite]: a stack of pixel
// layers renders to the pixels of the equivalent chain of Composite calls.
// Each step rounds to the document's sample depth, so a layer's result never
// depends on how many layers were folded before it.
type Document struct {
	w, h   int
	opts   DocumentOptions
	root   *GroupLayer
	nextID int

	mu      sync.RWMutex // guards rev and tileRev against concurrent renders
	rev     uint64
	tileRev []uint64 // the revision at which each cache tile last changed
	tw, th  int

	cache *layerTileCache
	spill *layerSpill
	stats LayerRenderStats
}

// DocumentOptions configures a [Document]; the zero value is an 8-bit NRGBA
// document with a transparent background that blends stored values.
type DocumentOptions struct {
	// Format is the pixel format of layers and renders: [NRGBA8] (the
	// default), [NRGBA16] or [NRGBAF32]. Pixels are straight (not
	// premultiplied) colour.
	Format oneimage.PixelFormat
	// Background is the colour under every layer (default transparent).
	Background color.NRGBA
	// BlendInLinearLight makes every compositing step blend in linear light
	// (as [Composite] with [WithLinear]) instead of in the stored values.
	BlendInLinearLight bool
	// RenderCacheBytes bounds the cache of composited tiles (default 256
	// MiB; a negative value turns the cache off).
	RenderCacheBytes int64
	// Spill, when set, lets sealed layer pixels move out of memory; see
	// [SpillOptions].
	Spill *SpillOptions
	// Parallelism caps the goroutines one render uses (0 means the
	// process-wide setting, see [SetParallelism]). The pixels are identical
	// for every value.
	Parallelism int
}

// Limits of the layer model.
const (
	// MaxGroupDepth bounds how deeply groups nest. Inserting a layer that
	// would exceed it fails with a [LimitError].
	MaxGroupDepth = 64
	// MaxDocumentLayers bounds the number of layers in one document.
	MaxDocumentLayers = 1 << 20
	// MaxDocumentPixels bounds the area of the document.
	MaxDocumentPixels = 1 << 30
	// MaxLayerStyleEffects bounds the effects of one style.
	MaxLayerStyleEffects = 64
	layerTile            = 128
)

// ErrLayer marks a layer-model failure that is not a limit (a layer that
// belongs to another document, a cycle, an index out of range). Errors
// matching it also match [ErrOperation].
var ErrLayer = fmt.Errorf("%w: layer", oneimage.ErrOperation)

func layerErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrLayer, fmt.Sprintf(format, a...))
}

// NewDocument returns an empty document of the given size.
func NewDocument(width, height int, opts DocumentOptions) (*Document, error) {
	if width <= 0 || height <= 0 || int64(width)*int64(height) > MaxDocumentPixels || width > 1<<24 || height > 1<<24 {
		return nil, &oneimage.LimitError{Limit: "document size", Max: MaxDocumentPixels}
	}
	if opts.Format == (oneimage.PixelFormat{}) {
		opts.Format = oneimage.NRGBA8
	}
	switch opts.Format {
	case oneimage.NRGBA8, oneimage.NRGBA16, oneimage.NRGBAF32:
	default:
		return nil, fmt.Errorf("%w: documents are NRGBA8, NRGBA16 or NRGBAF32, not %v", oneimage.ErrUnsupported, opts.Format)
	}
	if opts.RenderCacheBytes == 0 {
		opts.RenderCacheBytes = 256 << 20
	}
	d := &Document{w: width, h: height, opts: opts, rev: 1}
	d.tw, d.th = (width+layerTile-1)/layerTile, (height+layerTile-1)/layerTile
	d.tileRev = make([]uint64, d.tw*d.th)
	d.cache = newLayerTileCache(opts.RenderCacheBytes)
	if opts.Spill != nil {
		d.spill = newLayerSpill(opts.Spill)
	}
	d.root = &GroupLayer{passThrough: true}
	d.root.init(d, d.root, "root")
	return d, nil
}

// Width is the document's width in pixels.
func (d *Document) Width() int { return d.w }

// Height is the document's height in pixels.
func (d *Document) Height() int { return d.h }

// Bounds is the document's rectangle, with its corner at the origin.
func (d *Document) Bounds() image.Rectangle { return image.Rect(0, 0, d.w, d.h) }

// PixelFormat is the pixel format of the document's layers and renders.
func (d *Document) PixelFormat() oneimage.PixelFormat { return d.opts.Format }

// Root is the top-level group; its layers are the document's layers, bottom
// first. The root is always pass-through, fully opaque and unmasked.
func (d *Document) Root() *GroupLayer { return d.root }

// Background returns the background colour.
func (d *Document) Background() color.NRGBA { return d.opts.Background }

// SetBackground changes the colour under every layer.
func (d *Document) SetBackground(c color.NRGBA) {
	d.opts.Background = c
	d.markDirty(d.Bounds())
}

// BlendInLinearLight reports the document option of that name.
func (d *Document) BlendInLinearLight() bool { return d.opts.BlendInLinearLight }

// SetBlendInLinearLight changes the option; every tile is recomputed.
func (d *Document) SetBlendInLinearLight(on bool) {
	d.opts.BlendInLinearLight = on
	d.markDirty(d.Bounds())
}

// LayerRenderStats counts tile requests, for tests and tuning.
type LayerRenderStats struct {
	// TilesComputed counts the tiles that were composited.
	TilesComputed int64
	// TilesReused counts the tiles answered from the cache.
	TilesReused int64
}

// Stats returns how many tile requests were computed and how many were
// answered from the cache since the document was made.
func (d *Document) Stats() LayerRenderStats {
	return LayerRenderStats{atomic.LoadInt64(&d.stats.TilesComputed), atomic.LoadInt64(&d.stats.TilesReused)}
}

// markDirty records that the pixels of r (document coordinates) may have
// changed, so cached tiles there are stale.
func (d *Document) markDirty(r image.Rectangle) {
	r = r.Intersect(d.Bounds())
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rev++
	if r.Empty() {
		return
	}
	for ty := r.Min.Y / layerTile; ty <= (r.Max.Y-1)/layerTile; ty++ {
		for tx := r.Min.X / layerTile; tx <= (r.Max.X-1)/layerTile; tx++ {
			d.tileRev[ty*d.tw+tx] = d.rev
		}
	}
}

// ---------------------------------------------------------------- layers

// LayerKind names what a layer is.
type LayerKind string

// Layer kinds.
const (
	KindPixel      LayerKind = "pixel"
	KindGroup      LayerKind = "group"
	KindFill       LayerKind = "fill"
	KindAdjustment LayerKind = "adjustment"
)

// LayerLocks are lock flags carried as plain data, for formats that store
// them. The model never refuses an edit because of them.
type LayerLocks struct {
	// TransparentPixels locks the transparency of the layer's pixels.
	TransparentPixels bool
	// Pixels locks the layer's pixel values.
	Pixels bool
	// Position locks the layer's position.
	Position bool
	// All locks everything.
	All bool
}

// Layer is one node of a document's layer tree: a [PixelLayer], [GroupLayer],
// [FillLayer] or [AdjustmentLayer]. A layer belongs to one document; it is
// created by the document ([Document.NewPixelLayer] and friends), put into a
// group with [GroupLayer.Add] or [GroupLayer.Insert], and edited in place.
type Layer interface {
	// Kind says which concrete type the layer is.
	Kind() LayerKind
	// ID is a number unique within the document, assigned at creation and
	// kept by edits.
	ID() int
	// Name is the layer's display name; names need not be unique.
	Name() string
	// SetName changes the name.
	SetName(name string)
	// Visible reports whether the layer is drawn (default true).
	Visible() bool
	// SetVisible shows or hides the layer.
	SetVisible(v bool)
	// Opacity is 0..1 (default 1); the effective opacity of a layer is
	// Opacity times FillOpacity.
	Opacity() float64
	// SetOpacity sets the opacity. A value outside 0..1 is clamped to it and
	// a NaN is ignored.
	SetOpacity(v float64)
	// FillOpacity is 0..1 (default 1): the share of the layer's own pixels
	// that shows, while effects of its style keep their opacity.
	FillOpacity() float64
	// SetFillOpacity sets the fill opacity, clamped like [Layer.SetOpacity].
	SetFillOpacity(v float64)
	// BlendMode is how the layer's colour combines with the backdrop
	// (default [BlendNormal]). A group's blend mode applies when the group
	// is isolated; a pass-through group ignores it.
	BlendMode() oneimage.BlendMode
	// SetBlendMode changes the blend mode; a value that is not a blend mode is
	// an [oneimage.ErrOperation].
	SetBlendMode(m oneimage.BlendMode) error
	// ClipToBelow draws the layer only where the nearest unclipped layer
	// below it (its base) has coverage.
	ClipToBelow() bool
	// SetClipToBelow turns clipping to the layer below on or off.
	SetClipToBelow(v bool)
	// Locks returns the lock flags, which are data only: the model never
	// refuses an edit because of them.
	Locks() LayerLocks
	// SetLocks stores the lock flags.
	SetLocks(l LayerLocks)
	// Mask returns the layer's mask or nil.
	Mask() *LayerMask
	// SetMask attaches a mask (nil removes it). A mask belongs to one layer.
	SetMask(m *LayerMask) error
	// Style returns the layer's style or nil. Pixel and fill layers draw
	// their style; on a group or adjustment layer it is kept but not drawn.
	Style() *LayerStyle
	// SetStyle replaces the style (nil removes it). The style is copied.
	SetStyle(s *LayerStyle) error
	// Extra returns the value a format package attached to the layer with
	// SetExtra (nil when none). The model never looks inside it: it is how
	// a reader keeps what it cannot express (a file's raw blocks, its own
	// numbering) with the layer so the matching writer can put it back.
	Extra() any
	// SetExtra attaches v to the layer, replacing what was there. It is
	// kept through edits and is not copied when a style or mask is cloned.
	SetExtra(v any)
	// Parent is the group the layer is in (nil when it is in none, and for
	// the root).
	Parent() *GroupLayer
	// Bounds is the area the layer can change, in document coordinates,
	// style reach included; not clipped to the document.
	Bounds() image.Rectangle
	// Describe returns the language-neutral description of the layer.
	Describe() LayerDescription

	lbase() *layerBase
}

type layerBase struct {
	doc    *Document
	self   Layer
	parent *GroupLayer

	id         int
	name       string
	visible    bool
	opacity    float64
	fill       float64
	blend      oneimage.BlendMode
	clip       bool
	locks      LayerLocks
	mask       *LayerMask
	style      *LayerStyle
	extra      any
	inDocument bool
}

func (b *layerBase) init(d *Document, self Layer, name string) {
	d.nextID++
	*b = layerBase{doc: d, self: self, id: d.nextID, name: name, visible: true, opacity: 1, fill: 1}
}

func (b *layerBase) lbase() *layerBase             { return b }
func (b *layerBase) ID() int                       { return b.id }
func (b *layerBase) Name() string                  { return b.name }
func (b *layerBase) SetName(n string)              { b.name = n }
func (b *layerBase) Visible() bool                 { return b.visible }
func (b *layerBase) Opacity() float64              { return b.opacity }
func (b *layerBase) FillOpacity() float64          { return b.fill }
func (b *layerBase) BlendMode() oneimage.BlendMode { return b.blend }
func (b *layerBase) ClipToBelow() bool             { return b.clip }
func (b *layerBase) Locks() LayerLocks             { return b.locks }
func (b *layerBase) Mask() *LayerMask              { return b.mask }
func (b *layerBase) Style() *LayerStyle            { return b.style }
func (b *layerBase) Extra() any                    { return b.extra }
func (b *layerBase) SetExtra(v any)                { b.extra = v }
func (b *layerBase) Parent() *GroupLayer           { return b.parent }

// dirty marks the layer's current area as changed.
func (b *layerBase) dirty() {
	if b.inDocument {
		b.doc.markDirty(layerArea(b.self))
	}
}

func (b *layerBase) SetVisible(v bool) { b.visible = v; b.dirty() }
func (b *layerBase) SetOpacity(v float64) {
	if v = clampUnit(v, b.opacity); v != b.opacity {
		b.opacity = v
		b.dirty()
	}
}
func (b *layerBase) SetFillOpacity(v float64) {
	if v = clampUnit(v, b.fill); v != b.fill {
		b.fill = v
		b.dirty()
	}
}
func (b *layerBase) SetBlendMode(m oneimage.BlendMode) error {
	if m > lastBlendMode {
		return fmt.Errorf("%w: unknown blend mode %d", oneimage.ErrOperation, m)
	}
	b.blend = m
	b.dirty()
	return nil
}
func (b *layerBase) SetClipToBelow(v bool) {
	b.clip = v
	if b.parent != nil && b.inDocument {
		b.doc.markDirty(layerArea(b.parent))
	}
}
func (b *layerBase) SetLocks(l LayerLocks) { b.locks = l }

func (b *layerBase) SetMask(m *LayerMask) error {
	if m != nil && m.owner != nil && m.owner != b {
		return layerErr("the mask belongs to another layer")
	}
	b.dirty()
	if b.mask != nil {
		b.mask.owner = nil
	}
	b.mask = m
	if m != nil {
		m.owner = b
	}
	b.dirty()
	return nil
}

func (b *layerBase) SetStyle(s *LayerStyle) error {
	if s != nil {
		if err := s.Validate(); err != nil {
			return err
		}
	}
	b.dirty()
	b.style = s.clone()
	b.dirty()
	return nil
}

func (b *layerBase) Bounds() image.Rectangle { return layerArea(b.self) }

// layerArea is the area the layer can change in document coordinates.
func layerArea(l Layer) image.Rectangle {
	b := l.lbase()
	switch t := l.(type) {
	case *PixelLayer:
		r := image.Rect(t.x, t.y, t.x+t.pix.pm.Rect.Dx(), t.y+t.pix.pm.Rect.Dy())
		if rc := b.style.reach(); rc > 0 {
			r = r.Inset(-rc)
		}
		return r
	case *GroupLayer:
		var u image.Rectangle
		for _, c := range t.children {
			if _, ok := c.(*AdjustmentLayer); ok {
				return image.Rect(math.MinInt32/2, math.MinInt32/2, math.MaxInt32/2, math.MaxInt32/2)
			}
			u = u.Union(layerArea(c))
		}
		return u
	}
	return image.Rect(math.MinInt32/2, math.MinInt32/2, math.MaxInt32/2, math.MaxInt32/2)
}

// ---------------------------------------------------------------- pixel layers

// pixStore holds a layer's pixels. Snapshots share it; the first write after
// a snapshot copies it, so a snapshot keeps the state it was taken in.
type pixStore struct {
	pm     *oneimage.Pixmap
	shared atomic.Bool
	spill  *spillEntry
}

// PixelLayer is a layer of pixels placed at an offset. Its pixels are NRGBA in
// the document's format; paint on them with [PixelLayer.Edit] or the drawing
// helpers, which tell the document what changed.
type PixelLayer struct {
	layerBase
	pix  *pixStore
	x, y int
}

// NewPixelLayer returns a layer of width by height transparent pixels placed
// at (x, y). It is not in the tree until added to a group.
func (d *Document) NewPixelLayer(name string, width, height, x, y int) (*PixelLayer, error) {
	if width < 0 || height < 0 || int64(width)*int64(height) > MaxDocumentPixels {
		return nil, &oneimage.LimitError{Limit: "layer size", Max: MaxDocumentPixels}
	}
	l := &PixelLayer{x: x, y: y}
	l.init(d, l, name)
	l.pix = &pixStore{pm: oneimage.NewPixmap(image.Rect(0, 0, width, height), d.opts.Format)}
	return l, nil
}

// NewPixelLayerFromImage returns a layer holding img converted to the
// document's format, placed at (x, y).
func (d *Document) NewPixelLayerFromImage(name string, img image.Image, x, y int) (*PixelLayer, error) {
	pm := oneimage.FromImage(img)
	if pm == nil {
		return nil, errNoPixels()
	}
	if n := int64(pm.Rect.Dx()) * int64(pm.Rect.Dy()); n > MaxDocumentPixels {
		return nil, &oneimage.LimitError{Limit: "layer size", Max: MaxDocumentPixels}
	}
	if pm.Format != d.opts.Format {
		var err error
		if pm, err = pm.Convert(d.opts.Format); err != nil {
			return nil, err
		}
	} else {
		pm = pm.Clone()
	}
	pm.Rect = image.Rect(0, 0, pm.Rect.Dx(), pm.Rect.Dy())
	l := &PixelLayer{x: x, y: y}
	l.init(d, l, name)
	l.pix = &pixStore{pm: pm}
	return l, nil
}

// Kind returns [KindPixel].
func (l *PixelLayer) Kind() LayerKind { return KindPixel }

// Offset is the position of the layer's top-left pixel in the document.
func (l *PixelLayer) Offset() image.Point { return image.Pt(l.x, l.y) }

// SetOffset moves the layer.
func (l *PixelLayer) SetOffset(x, y int) {
	l.dirty()
	l.x, l.y = x, y
	l.dirty()
}

// Size is the width and height of the layer's pixels.
func (l *PixelLayer) Size() image.Point {
	return image.Pt(l.pix.pm.Rect.Dx(), l.pix.pm.Rect.Dy())
}

// Pixels returns the layer's pixmap for reading. Writing to it directly is
// allowed only through [PixelLayer.Edit], which tells the document which
// area changed and keeps snapshots intact.
func (l *PixelLayer) Pixels() *oneimage.Pixmap { return l.doc.spill.pageIn(l.pix) }

// Edit runs fn on the layer's pixmap (coordinates from the layer's top-left
// corner, so the drawing functions of [Pixmap] apply directly) and marks area
// changed, in the layer's coordinates. An empty area means the whole layer.
// fn must only change pixels inside area: tiles outside it are not
// recomputed. If a snapshot shares the layer's pixels they are copied first.
func (l *PixelLayer) Edit(area image.Rectangle, fn func(p *oneimage.Pixmap) error) error {
	if view := l.doc.spill.pageIn(l.pix); l.pix.shared.Load() {
		l.pix = &pixStore{pm: view.Clone()}
	}
	err := fn(l.pix.pm)
	if area.Empty() {
		area = l.pix.pm.Rect
	}
	l.doc.markDirtyIn(l, area.Add(image.Pt(l.x, l.y)))
	return err
}

// markDirtyIn marks r, widened by the layer's style reach, when the layer is
// part of the tree.
func (d *Document) markDirtyIn(l *PixelLayer, r image.Rectangle) {
	if !l.inDocument {
		return
	}
	if rc := l.style.reach(); rc > 0 {
		r = r.Inset(-rc)
	}
	d.markDirty(r)
}

// Flush tells the document the layer is finished for now, so a spill store
// may move its pixels out of memory.
func (l *PixelLayer) Flush() {
	if l.doc.spill != nil {
		l.doc.spill.seal(l.pix)
	}
}

// FillPath paints brush over path on the layer (path in layer coordinates).
func (l *PixelLayer) FillPath(brush oneimage.Brush, path oneimage.Path, opts ...oneimage.DrawOption) error {
	area := layerPathArea(path, 0)
	return l.Edit(area, func(p *oneimage.Pixmap) error { return p.FillPath(brush, path, opts...) })
}

// StrokePath paints the stroke of path with pen on the layer.
func (l *PixelLayer) StrokePath(pen oneimage.Pen, path oneimage.Path, opts ...oneimage.DrawOption) error {
	area := layerPathArea(path, pen.Width()*2+4)
	return l.Edit(area, func(p *oneimage.Pixmap) error { return p.StrokePath(pen, path, opts...) })
}

// layerPathArea is the bounding box of path grown by pad pixels, as a
// rectangle in whole pixels; transforms are not accounted for, so a caller
// that passes WithTransform should use Edit with its own area.
func layerPathArea(p oneimage.Path, pad float64) image.Rectangle {
	b, ok := p.Bounds()
	if !ok {
		return image.Rectangle{}
	}
	return image.Rect(int(math.Floor(b.Min.X-pad))-1, int(math.Floor(b.Min.Y-pad))-1, int(math.Ceil(b.Max.X+pad))+1, int(math.Ceil(b.Max.Y+pad))+1)
}

// ---------------------------------------------------------------- fill, adjustment

// FillLayer paints a brush over the whole document.
type FillLayer struct {
	layerBase
	brush oneimage.Brush
}

// NewFillLayer returns a layer that fills the document with brush (any
// [Brush]; brush coordinates are document pixels).
func (d *Document) NewFillLayer(name string, brush oneimage.Brush) (*FillLayer, error) {
	if brush == nil {
		return nil, fmt.Errorf("%w: a fill layer needs a brush", oneimage.ErrOperation)
	}
	l := &FillLayer{brush: brush}
	l.init(d, l, name)
	return l, nil
}

// NewSolidFillLayer is [Document.NewFillLayer] with a solid colour.
func (d *Document) NewSolidFillLayer(name string, c color.NRGBA) (*FillLayer, error) {
	return d.NewFillLayer(name, oneimage.SolidBrush(c))
}

// Kind returns [KindFill].
func (l *FillLayer) Kind() LayerKind { return KindFill }

// Brush returns the layer's brush.
func (l *FillLayer) Brush() oneimage.Brush { return l.brush }

// SetBrush changes the brush.
func (l *FillLayer) SetBrush(b oneimage.Brush) error {
	if b == nil {
		return fmt.Errorf("%w: a fill layer needs a brush", oneimage.ErrOperation)
	}
	l.brush = b
	l.dirty()
	return nil
}

// AdjustmentLayer applies a point operation to everything below it in its
// scope, mixed back by the layer's opacity and mask.
type AdjustmentLayer struct {
	layerBase
	op oneimage.Op
}

// NewAdjustmentLayer returns a layer that applies op. The operation must be a
// point operation (each output pixel depends only on the same input pixel:
// [Invert], [Levels], [Curves] and the other tone operations are), because
// the renderer applies it one tile at a time; an operation that looks at
// neighbours would show seams. It must keep the image's size and format; a
// violation fails the render with [ErrOperation].
func (d *Document) NewAdjustmentLayer(name string, op oneimage.Op) (*AdjustmentLayer, error) {
	if op == nil {
		return nil, fmt.Errorf("%w: an adjustment layer needs an operation", oneimage.ErrOperation)
	}
	l := &AdjustmentLayer{op: op}
	l.init(d, l, name)
	return l, nil
}

// Kind returns [KindAdjustment].
func (l *AdjustmentLayer) Kind() LayerKind { return KindAdjustment }

// Operation returns the layer's operation.
func (l *AdjustmentLayer) Operation() oneimage.Op { return l.op }

// SetOperation changes the operation.
func (l *AdjustmentLayer) SetOperation(op oneimage.Op) error {
	if op == nil {
		return fmt.Errorf("%w: an adjustment layer needs an operation", oneimage.ErrOperation)
	}
	l.op = op
	l.dirty()
	return nil
}

// ---------------------------------------------------------------- groups

// GroupLayer holds layers, bottom first. A pass-through group composites its
// children straight onto the backdrop; an isolated group composites them on
// a transparent surface and lays that over the backdrop as one layer.
type GroupLayer struct {
	layerBase
	children    []Layer
	passThrough bool
}

// NewGroup returns an empty group (pass-through when passThrough is true).
func (d *Document) NewGroup(name string, passThrough bool) *GroupLayer {
	g := &GroupLayer{passThrough: passThrough}
	g.init(d, g, name)
	return g
}

// Kind returns [KindGroup].
func (g *GroupLayer) Kind() LayerKind { return KindGroup }

// PassThrough reports whether the group is pass-through.
func (g *GroupLayer) PassThrough() bool { return g.passThrough }

// Layers returns the group's children, bottom first (a copy).
func (g *GroupLayer) Layers() []Layer { return append([]Layer(nil), g.children...) }

// Len is the number of children.
func (g *GroupLayer) Len() int { return len(g.children) }

// Add puts l on top of the group.
func (g *GroupLayer) Add(l Layer) error { return g.Insert(len(g.children), l) }

// Insert puts l into the group at index (0 is the bottom). l must belong to
// the same document and be in no group; the nesting depth may not exceed
// [MaxGroupDepth] (a [LimitError]); a group cannot be put into itself or
// into its own descendants.
func (g *GroupLayer) Insert(index int, l Layer) error {
	lb := l.lbase()
	switch {
	case lb.doc != g.doc:
		return layerErr("the layer belongs to another document")
	case lb.parent != nil || l == Layer(g.doc.root):
		return layerErr("the layer is already in a group")
	case index < 0 || index > len(g.children):
		return layerErr("index %d is outside 0..%d", index, len(g.children))
	}
	if sub, ok := l.(*GroupLayer); ok {
		for p := g; p != nil; p = p.parent {
			if p == sub {
				return layerErr("a group cannot contain itself")
			}
		}
	}
	if g.depth()+subtreeDepth(l) > MaxGroupDepth {
		return &oneimage.LimitError{Limit: "group nesting", Max: MaxGroupDepth}
	}
	if g.doc.layerCount()+subtreeCount(l) > MaxDocumentLayers {
		return &oneimage.LimitError{Limit: "layers", Max: MaxDocumentLayers}
	}
	g.children = append(g.children, nil)
	copy(g.children[index+1:], g.children[index:])
	g.children[index] = l
	lb.parent = g
	inDocument := g.inDocument || g == g.doc.root
	markTree(l, inDocument)
	if inDocument {
		g.doc.markDirty(layerArea(l))
	}
	return nil
}

// Remove detaches l from the group and returns it; it may be added again.
func (g *GroupLayer) Remove(l Layer) error {
	i := g.indexOf(l)
	if i < 0 {
		return layerErr("the layer is not in this group")
	}
	area := layerArea(l)
	g.children = append(g.children[:i], g.children[i+1:]...)
	l.lbase().parent = nil
	if g.inDocument || g == g.doc.root {
		g.doc.markDirty(area)
	}
	markTree(l, false)
	return nil
}

// Move puts l, which must be in this group, at index counted after the
// layer is taken out (so Move(l, Len()-1) makes it the top layer).
func (g *GroupLayer) Move(l Layer, index int) error {
	i := g.indexOf(l)
	if i < 0 {
		return layerErr("the layer is not in this group")
	}
	if index < 0 || index >= len(g.children) {
		return layerErr("index %d is outside 0..%d", index, len(g.children)-1)
	}
	lo, hi := min(i, index), max(i, index)
	var area image.Rectangle
	for _, c := range g.children[lo : hi+1] {
		area = area.Union(layerArea(c))
	}
	g.children = append(g.children[:i], g.children[i+1:]...)
	g.children = append(g.children, nil)
	copy(g.children[index+1:], g.children[index:])
	g.children[index] = l
	if g.inDocument || g == g.doc.root {
		g.doc.markDirty(area)
	}
	return nil
}

func (g *GroupLayer) indexOf(l Layer) int {
	for i, c := range g.children {
		if c == l {
			return i
		}
	}
	return -1
}

// depth is the number of groups from the root down to and including g.
func (g *GroupLayer) depth() int {
	n := 0
	for p := g; p != nil && p != g.doc.root; p = p.parent {
		n++
	}
	return n
}

// subtreeDepth is the nesting of groups in l, counting l itself when it is a
// group, found with an explicit stack.
func subtreeDepth(l Layer) int {
	type item struct {
		l Layer
		d int
	}
	best := 0
	stack := []item{{l, 1}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if g, ok := it.l.(*GroupLayer); ok {
			best = max(best, it.d)
			for _, c := range g.children {
				stack = append(stack, item{c, it.d + 1})
			}
		}
	}
	return best
}

func subtreeCount(l Layer) int {
	n := 0
	stack := []Layer{l}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n++
		if g, ok := x.(*GroupLayer); ok {
			stack = append(stack, g.children...)
		}
	}
	return n
}

func (d *Document) layerCount() int { return subtreeCount(d.root) - 1 }

// markTree sets the in-document flag of l and everything below it.
func markTree(l Layer, in bool) {
	stack := []Layer{l}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		x.lbase().inDocument = in
		if g, ok := x.(*GroupLayer); ok {
			stack = append(stack, g.children...)
		}
	}
}

// FindLayer returns the first layer named name in tree order (depth first,
// bottom first) and false if there is none.
func (d *Document) FindLayer(name string) (Layer, bool) {
	for l := range d.All() {
		if l.Name() == name {
			return l, true
		}
	}
	return nil, false
}

// All iterates over every layer below the root in tree order, bottom first,
// parents before their children, with the nesting depth (1 for top-level
// layers). It stops when the loop body does. It uses an explicit stack, so
// nesting depth never deepens the call stack, and it does not allocate per
// layer. Changing the tree during the loop is not supported.
func (d *Document) All() iter.Seq2[Layer, int] {
	return func(yield func(Layer, int) bool) {
		type item struct {
			l Layer
			d int
		}
		stack := make([]item, 0, 16)
		for i := len(d.root.children) - 1; i >= 0; i-- {
			stack = append(stack, item{d.root.children[i], 1})
		}
		for len(stack) > 0 {
			it := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !yield(it.l, it.d) {
				return
			}
			if g, ok := it.l.(*GroupLayer); ok {
				for i := len(g.children) - 1; i >= 0; i-- {
					stack = append(stack, item{g.children[i], it.d + 1})
				}
			}
		}
	}
}

// ---------------------------------------------------------------- masks

// LayerMask is an 8-bit gray mask placed in document coordinates. The
// coverage of a pixel is the mask value over 255, mixed toward fully visible
// by Density, 255*(1-d) + d*value, after a Gaussian blur of standard
// deviation Feather pixels. Outside the mask's pixels the value is
// OutsideValue (255 for a reveal-all mask) before density and feather. A
// disabled mask is ignored.
type LayerMask struct {
	owner   *layerBase
	pix     *pixStore
	x, y    int
	density float64
	feather float64
	outside uint8
	enabled bool
}

// NewLayerMask returns a mask of the given area (document coordinates) filled
// with 255 when revealAll is true and 0 otherwise; outside the area the mask
// has the same value. Density is 1, feather 0, and the mask is enabled.
func NewLayerMask(area image.Rectangle, revealAll bool) (*LayerMask, error) {
	area = area.Canon()
	if int64(area.Dx())*int64(area.Dy()) > MaxDocumentPixels {
		return nil, &oneimage.LimitError{Limit: "mask size", Max: MaxDocumentPixels}
	}
	pm := oneimage.NewPixmap(image.Rect(0, 0, area.Dx(), area.Dy()), oneimage.Gray8)
	var v uint8
	if revealAll {
		v = 255
		for i := range pm.Pix8 {
			pm.Pix8[i] = v
		}
	}
	return &LayerMask{pix: &pixStore{pm: pm}, x: area.Min.X, y: area.Min.Y, density: 1, outside: v, enabled: true}, nil
}

// NewLayerMaskFromImage returns a mask whose pixels are the red channel of
// img (so a gray image gives its gray values; alpha is ignored), placed at
// (x, y), with the outside value 0.
func NewLayerMaskFromImage(img image.Image, x, y int) (*LayerMask, error) {
	pm := oneimage.FromImage(img)
	if pm == nil {
		return nil, errNoPixels()
	}
	// The mask takes the red channel (a gray image has the same value in all
	// three); alpha is ignored.
	w, h := pm.Rect.Dx(), pm.Rect.Dy()
	g := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.Gray8)
	for y := 0; y < h; y++ {
		if pm.Format == oneimage.Gray8 {
			// A gray pixel is its own red channel.
			copy(g.Pix8[y*g.Stride:y*g.Stride+w], pm.Pix8[y*pm.Stride:])
			continue
		}
		for x := 0; x < w; x++ {
			g.Pix8[y*g.Stride+x] = color.NRGBAModel.Convert(pm.At(pm.Rect.Min.X+x, pm.Rect.Min.Y+y)).(color.NRGBA).R
		}
	}
	return &LayerMask{pix: &pixStore{pm: g}, x: x, y: y, density: 1, enabled: true}, nil
}

// Pixels returns the mask's Gray8 pixmap, with its corner at the origin.
func (m *LayerMask) Pixels() *oneimage.Pixmap { return m.pix.pm }

// Offset is the document position of the mask's top-left pixel.
func (m *LayerMask) Offset() image.Point { return image.Pt(m.x, m.y) }

// Density is 0..1 (default 1).
func (m *LayerMask) Density() float64 { return m.density }

// Feather is the blur in pixels (default 0).
func (m *LayerMask) Feather() float64 { return m.feather }

// OutsideValue is the mask value beyond its pixels.
func (m *LayerMask) OutsideValue() uint8 { return m.outside }

// Enabled reports whether the mask is applied.
func (m *LayerMask) Enabled() bool { return m.enabled }

func (m *LayerMask) dirty() {
	if m.owner != nil {
		m.owner.dirty()
	}
}

// SetDensity changes the density. A value outside 0..1 is clamped to it, and a
// NaN is ignored.
func (m *LayerMask) SetDensity(v float64) {
	m.density = clampUnit(v, m.density)
	m.dirty()
}

// SetFeather changes the blur, the standard deviation of a Gaussian in pixels.
// A value outside 0..1000 is clamped to it, and a NaN is ignored.
func (m *LayerMask) SetFeather(v float64) {
	if v == v { // NaN keeps the current value
		m.feather = min(max(v, 0), 1000)
	}
	m.dirty()
}

// clampUnit limits v to 0..1; a NaN, which has no nearest value, returns keep.
func clampUnit(v, keep float64) float64 {
	if v != v {
		return keep
	}
	return min(max(v, 0), 1)
}

// SetOutsideValue changes the value beyond the mask's pixels.
func (m *LayerMask) SetOutsideValue(v uint8) { m.outside = v; m.dirty() }

// SetEnabled turns the mask on or off.
func (m *LayerMask) SetEnabled(v bool) { m.enabled = v; m.dirty() }

// SetOffset moves the mask.
func (m *LayerMask) SetOffset(x, y int) {
	m.dirty()
	m.x, m.y = x, y
	m.dirty()
}

// Edit runs fn on the mask's pixmap and marks the layer dirty (the whole
// layer area; masks are usually small compared with it). Snapshots keep the
// earlier pixels.
func (m *LayerMask) Edit(fn func(p *oneimage.Pixmap) error) error {
	if m.pix.shared.Load() {
		m.pix = &pixStore{pm: m.pix.pm.Clone()}
	}
	err := fn(m.pix.pm)
	m.dirty()
	return err
}

// ---------------------------------------------------------------- description

// LayerDescription is a language-neutral account of a layer or a document:
// a kind ("document", "pixel", "group", "fill", "adjustment"), parameters in a
// fixed order whose values are int64, float64, bool or string, and the
// children of a group, bottom first. Pixels are not part of it.
type LayerDescription struct {
	// Kind is "document", "pixel", "group", "fill" or "adjustment".
	Kind string
	// Params are the parameters in a fixed order.
	Params []oneimage.Param
	// Children are a group's layers, bottom first.
	Children []LayerDescription
}

// Param returns the value of the parameter called name.
func (d LayerDescription) Param(name string) (any, bool) {
	for _, p := range d.Params {
		if p.Name == name {
			return p.Value, true
		}
	}
	return nil, false
}

// Describe describes the document and every layer in it.
func (d *Document) Describe() LayerDescription {
	out := LayerDescription{Kind: "document", Params: []oneimage.Param{
		{Name: "width", Value: int64(d.w)}, {Name: "height", Value: int64(d.h)}, {Name: "format", Value: d.opts.Format.String()},
		{Name: "background", Value: fmt.Sprintf("%d,%d,%d,%d", d.opts.Background.R, d.opts.Background.G, d.opts.Background.B, d.opts.Background.A)},
		{Name: "blend-in-linear-light", Value: d.opts.BlendInLinearLight}}}
	out.Children = describeChildren(d.root)
	return out
}

func describeChildren(g *GroupLayer) []LayerDescription {
	list := make([]LayerDescription, len(g.children))
	// Build bottom-up with an explicit stack: describe leaves, then attach.
	type frame struct {
		g    *GroupLayer
		dst  []LayerDescription
		next int
	}
	stack := []frame{{g, list, 0}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.next == len(f.g.children) {
			stack = stack[:len(stack)-1]
			continue
		}
		c := f.g.children[f.next]
		ds := &f.dst[f.next]
		f.next++
		*ds = describeOne(c)
		if cg, ok := c.(*GroupLayer); ok {
			ds.Children = make([]LayerDescription, len(cg.children))
			stack = append(stack, frame{cg, ds.Children, 0})
		}
	}
	return list
}

// Describe describes the layer (and, for a group, everything below it).
func (b *layerBase) Describe() LayerDescription {
	d := describeOne(b.self)
	if g, ok := b.self.(*GroupLayer); ok {
		d.Children = describeChildren(g)
	}
	return d
}

func describeOne(l Layer) LayerDescription {
	b := l.lbase()
	blend := b.blend.String()
	if g, ok := l.(*GroupLayer); ok && g.passThrough {
		blend = "pass-through"
	}
	ps := []oneimage.Param{{Name: "name", Value: b.name}, {Name: "visible", Value: b.visible}, {Name: "opacity", Value: b.opacity}, {Name: "fill-opacity", Value: b.fill},
		{Name: "blend", Value: blend}, {Name: "clip-to-below", Value: b.clip}, {Name: "lock-transparent-pixels", Value: b.locks.TransparentPixels},
		{Name: "lock-pixels", Value: b.locks.Pixels}, {Name: "lock-position", Value: b.locks.Position}, {Name: "lock-all", Value: b.locks.All}}
	switch t := l.(type) {
	case *PixelLayer:
		ps = append(ps, oneimage.Param{Name: "x", Value: int64(t.x)}, oneimage.Param{Name: "y", Value: int64(t.y)}, oneimage.Param{Name: "width", Value: int64(t.pix.pm.Rect.Dx())}, oneimage.Param{Name: "height", Value: int64(t.pix.pm.Rect.Dy())})
	case *GroupLayer:
		ps = append(ps, oneimage.Param{Name: "pass-through", Value: t.passThrough})
	case *FillLayer:
		ps = append(ps, oneimage.Param{Name: "brush", Value: fmt.Sprintf("%T", t.brush)})
	case *AdjustmentLayer:
		ps = append(ps, oneimage.Param{Name: "adjustment", Value: t.op.Name()})
		for _, p := range t.op.Params() {
			ps = append(ps, oneimage.Param{Name: "adjustment." + p.Name, Value: fmt.Sprint(p.Value)})
		}
	}
	if m := b.mask; m != nil {
		ps = append(ps, oneimage.Param{Name: "mask-x", Value: int64(m.x)}, oneimage.Param{Name: "mask-y", Value: int64(m.y)}, oneimage.Param{Name: "mask-width", Value: int64(m.pix.pm.Rect.Dx())},
			oneimage.Param{Name: "mask-height", Value: int64(m.pix.pm.Rect.Dy())}, oneimage.Param{Name: "mask-outside", Value: int64(m.outside)},
			oneimage.Param{Name: "mask-density", Value: m.density}, oneimage.Param{Name: "mask-feather", Value: m.feather}, oneimage.Param{Name: "mask-enabled", Value: m.enabled})
	}
	if b.style != nil {
		ps = append(ps, b.style.describe()...)
	}
	return LayerDescription{Kind: string(l.Kind()), Params: ps}
}

var _ = errors.New
