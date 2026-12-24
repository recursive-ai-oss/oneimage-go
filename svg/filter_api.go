package svg

import (
	"context"
	"image"
	"math"

	"recursiveai.org/go/oneimage"
)

// FilterOption adjusts [Document.ApplyFilter].
type FilterOption interface{ applyFilter(*filterConfig) }

type filterConfig struct {
	scale    float64
	ox, oy   float64
	box      rect
	hasBox   bool
	region   image.Rectangle
	hasRegio bool
}

type filterOptionFunc func(*filterConfig)

func (f filterOptionFunc) applyFilter(c *filterConfig) { f(c) }

// WithFilterScale sets how many pixels one user unit of the filter takes, as
// the device scale factor of the picture being filtered does. The default is
// 1. A value that is not a positive finite number is ignored.
func WithFilterScale(pixelsPerUnit float64) FilterOption {
	return filterOptionFunc(func(c *filterConfig) {
		if pixelsPerUnit > 0 && !math.IsInf(pixelsPerUnit, 0) {
			c.scale = pixelsPerUnit
		}
	})
}

// WithFilterOrigin says where the user space origin of the filtered element
// lies, in user units from the picture's top left corner. A filter with
// filterUnits or primitiveUnits of userSpaceOnUse measures its x, y, width and
// height from that origin (Filter Effects 1 sections 5 and 6), so an element
// drawn at (40, 20) in its document gives (40, 20) here when the picture
// starts at the document's corner. The box of [WithFilterBox] is in the same
// user space, after the origin. The default is (0, 0), the picture's corner.
// A value that is not finite is ignored.
func WithFilterOrigin(x, y float64) FilterOption {
	return filterOptionFunc(func(c *filterConfig) {
		if !math.IsNaN(x+y) && !math.IsInf(x+y, 0) {
			c.ox, c.oy = x, y
		}
	})
}

// WithFilterBox gives the bounding box of the filtered element, in user
// units, from the picture's top left corner unless [WithFilterOrigin] moves
// the origin. It is the box that
// filterUnits="objectBoundingBox" and primitiveUnits="objectBoundingBox"
// refer to, and the box the default filter region is taken around. The default
// is the whole picture. An empty box disables bounding-box units, and a filter
// that needs them then draws nothing, as it does for an element without a box.
func WithFilterBox(x, y, width, height float64) FilterOption {
	return filterOptionFunc(func(c *filterConfig) {
		c.box = rect{x, y, x + width, y + height}
		c.hasBox = true
	})
}

// WithFilterRegion sets the filter region directly, in pixels of the picture,
// instead of taking it from the filter element's x, y, width and height. Input
// outside it is not seen by the filter and nothing is drawn outside it
// (Filter Effects 1 section 8: the region is a hard clip). The default is the
// region the filter element describes, within the picture.
func WithFilterRegion(r image.Rectangle) FilterOption {
	return filterOptionFunc(func(c *filterConfig) { c.region, c.hasRegio = r, true })
}

// ApplyFilter runs the filter element with the given id over a picture and
// returns the result, so a renderer of other content (HTML, for instance) can
// do what the filter property's url() form does with a filter that lives in
// an SVG document. The filter chain reads src as its SourceGraphic.
//
// The result is an NRGBA8 pixmap of src's size whose top left corner is
// (0, 0), transparent outside the filter region. Pixel (0, 0) is the user
// space origin unless [WithFilterOrigin] says otherwise; use [WithFilterScale] when a user unit is more than one
// pixel and [WithFilterBox] to say where the filtered element is.
//
// Filter functions are not part of this call; only the filter element named
// by id is used, with its href chain, as the property would. An id that is
// missing or is not a filter element is an error, since the property would
// ignore the whole chain and the caller can do that itself. A filter with no
// primitives, or one whose region is empty, gives a transparent result, as it
// does for an element in a document. Limits of the document (primitive count,
// filter pixels) apply, and src is held to the document's image limits.
func (d *Document) ApplyFilter(id string, src image.Image, opts ...FilterOption) (*oneimage.Pixmap, error) {
	return d.ApplyFilterContext(context.Background(), id, src, opts...)
}

// ApplyFilterContext is [Document.ApplyFilter] that stops when ctx is done,
// checked before each filter primitive.
func (d *Document) ApplyFilterContext(ctx context.Context, id string, src image.Image, opts ...FilterOption) (*oneimage.Pixmap, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, &oneimage.FormatError{Format: formatName, Msg: "the picture to filter is empty"}
	}
	fe := d.ids[id]
	if id == "" || fe == nil || fe.ns != nsSVG || fe.name != "filter" {
		return nil, &oneimage.FormatError{Format: formatName, Msg: "no filter element has the id " + quoteShort(id)}
	}
	cfg := filterConfig{scale: 1}
	for _, o := range opts {
		if o != nil {
			o.applyFilter(&cfg)
		}
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if err := checkOutput(w, h, d.cfg.imgLimits); err != nil {
		return nil, err
	}
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	canvas := image.Rect(0, 0, w, h)
	r := newRenderer(d, nil)
	r.ctx = ctx
	r.canvas = canvas
	r.pictureBlur = true
	r.budget.maxPaint = paintBudget(d.cfg.limits.MaxPaintPasses, w, h)
	st := r.rootStyle()
	vp := [2]float64{float64(w) / cfg.scale, float64(h) / cfg.scale}
	box := rect{-cfg.ox, -cfg.oy, vp[0] - cfg.ox, vp[1] - cfg.oy}
	if cfg.hasBox {
		box = cfg.box
	}
	boxOK := cfg.hasBox && box.w() > 0 && box.h() > 0 || !cfg.hasBox
	bb := func() (rect, bool) { return box, boxOK }
	c := &rctx{ctm: mat{cfg.scale, 0, 0, cfg.scale, cfg.ox * cfg.scale, cfg.oy * cfg.scale}, st: st, vp: vp}

	region := canvas
	if cfg.hasRegio {
		region = region.Intersect(cfg.region)
	}
	out := oneimage.NewPixmap(canvas, oneimage.NRGBA8)
	if region.Empty() {
		return out, nil
	}
	buf := toImgBuf(src)
	l := newLayer(region)
	for y := region.Min.Y; y < region.Max.Y; y++ {
		row := l.span(y, region.Min.X, region.Max.X)
		copy(row, buf.pix[4*(y*w+region.Min.X):4*(y*w+region.Max.X)])
	}
	c.dst = l
	res, err := r.runFilterItem(&filterItem{ref: fe}, c, l, bb)
	if err != nil {
		return nil, err
	}
	res.toStraight8(out.Pix8, out.Stride, canvas)
	return out, nil
}

func quoteShort(s string) string {
	if len(s) > 40 {
		s = s[:40] + "..."
	}
	return `"` + s + `"`
}
