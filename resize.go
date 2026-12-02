package oneimage

import (
	"fmt"
	"image"
	"math"
)

// resizeOp is the value behind [Resize], [ResizeInto] and the thumbnail
// operation.
type resizeOp struct {
	name          string
	w, h          int // box (resize) or the scaled size (resize_into)
	canvasW       int // resize_into only
	canvasH       int
	x, y          int
	cfg           *opConfig
	resizeIntoSet bool
}

// Resize returns the operation that scales an image into a width-by-height
// box. A zero width or height is left free: the other side then sets the
// scale and keeps the aspect ratio; both zero (or negative) is an
// [ErrOperation] when applied.
//
// The scaled size follows the fit (default [FitContain]): the limiting side
// lands on the box size and the other is rounded half up, at least 1. Scaling
// is separable, in float32 on premultiplied alpha and, unless
// [WithLinear](false), in linear light (sRGB is assumed for untagged colour),
// with pixel-centre mapping and replicated edges. Reductions of 4 or more per
// axis first average whole blocks of floor(ratio/2) samples. Gray, RGB, CMYK
// and Lab images keep their pixel format (a premultiplied or half-float
// format is scaled through its straight or float32 twin).
//
// Options read: [WithFit], [WithAnchor], [WithFilter], [WithUpscale],
// [WithLinear], [WithBackground] (the canvas of [FitPad] and [FitBoxPad]) and
// [WithLimits]. Parameters: width, height, fit, anchor, upscale, filter,
// linear, background. A resize to the image's own size is the identity.
func Resize(width, height int, opts ...OpOption) Op {
	return &resizeOp{name: "resize", w: width, h: height, cfg: newOpConfig(opts)}
}

// ThumbnailOp is [Resize] with upscaling off unless [WithUpscale](true)
// follows: the result never exceeds the source size. It is the one rule
// behind [Thumbnail], [ThumbnailImage] and [Source.Thumbnail]: the image is
// turned upright by its Exif orientation first, and the result carries the ICC
// profile but not the Exif, XMP, IPTC or text blocks, which can hold a
// location; [WithKeepMetadata](true) keeps them. Its name in descriptors is
// "thumbnail". Options read: those of [Resize] and [WithKeepMetadata].
func ThumbnailOp(width, height int, opts ...OpOption) Op {
	all := append([]OpOption{WithUpscale(false)}, opts...)
	return &resizeOp{name: "thumbnail", w: width, h: height, cfg: newOpConfig(all)}
}

// ResizeInto returns the operation that scales an image to width by height
// (a stretch) and places it with its top-left corner at (x, y) on a canvas
// of canvasWidth by canvasHeight filled with the background; what falls
// outside the canvas is cut off. Options read: [WithFilter], [WithLinear],
// [WithBackground], [WithLimits].
func ResizeInto(canvasWidth, canvasHeight, x, y, width, height int, opts ...OpOption) Op {
	return &resizeOp{name: "resize_into", w: width, h: height, canvasW: canvasWidth, canvasH: canvasHeight,
		x: x, y: y, cfg: newOpConfig(opts), resizeIntoSet: true}
}

func (o *resizeOp) Name() string { return o.name }

func (o *resizeOp) Params() []Param {
	c := o.cfg
	if o.resizeIntoSet {
		return []Param{{"canvas_width", o.canvasW}, {"canvas_height", o.canvasH}, {"x", o.x}, {"y", o.y},
			{"width", o.w}, {"height", o.h}, {"filter", c.filter.String()}, {"linear", !c.stored}, {"background", c.backgroundParam()}}
	}
	return []Param{{"width", o.w}, {"height", o.h}, {"fit", c.fit.String()}, {"anchor", c.anchor.String()},
		{"upscale", !c.noUpscale}, {"filter", c.filter.String()}, {"linear", !c.stored}, {"background", c.backgroundParam()}}
}

func (o *resizeOp) Apply(img *Image) (*Image, error) {
	if o.name != "thumbnail" {
		return o.apply(img)
	}
	// A thumbnail is the privacy-safe form of a resize: turned upright first
	// (the box is the upright size), then stripped of Exif, XMP, IPTC and
	// text, which can carry a location; the ICC profile stays.
	if img == nil || len(img.Frames) == 0 {
		return nil, fmt.Errorf("%w: image without frames", ErrOperation)
	}
	up, err := AutoOrient().Apply(img)
	if err != nil {
		return nil, err
	}
	out, err := o.apply(up)
	if err != nil {
		return nil, err
	}
	return thumbnailStrip(out, img, o.cfg), nil
}

// thumbnailStrip drops the private metadata from a thumbnail result unless
// the call keeps it. out is copied first when it is the input itself.
func thumbnailStrip(out, in *Image, c *opConfig) *Image {
	if c.keepMeta {
		return out
	}
	if out == in {
		cp := *out
		out = &cp
	}
	out.Metadata.Exif, out.Metadata.XMP, out.Metadata.IPTC, out.Metadata.Text = nil, nil, nil, nil
	return out
}

func (o *resizeOp) apply(img *Image) (*Image, error) {
	c := o.cfg
	if o.resizeIntoSet {
		if o.w <= 0 || o.h <= 0 || o.canvasW <= 0 || o.canvasH <= 0 {
			return nil, fmt.Errorf("%w: resize_into sizes must be positive", ErrOperation)
		}
		if err := c.checkOutput("resize", len(img.Frames), max(o.w, o.canvasW), max(o.h, o.canvasH)); err != nil {
			return nil, err
		}
		return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
			s, err := resizePixmap(img.ctx, c.par, p, o.w, o.h, c.filter, !c.stored)
			if err != nil {
				return nil, err
			}
			return geomPlace(s, o.canvasW, o.canvasH, o.x, o.y, c)
		})
	}
	if img == nil || len(img.Frames) == 0 {
		return nil, fmt.Errorf("%w: image without frames", ErrOperation)
	}
	sw, sh := img.Width(), img.Height()
	pl, err := resizePlan(sw, sh, o.w, o.h, c.fit, !c.noUpscale)
	if err != nil {
		return nil, err
	}
	if err := c.checkOutput("resize", len(img.Frames), max(pl.w, pl.cw), max(pl.h, pl.ch)); err != nil {
		return nil, err
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		s, err := resizePixmap(img.ctx, c.par, p, pl.w, pl.h, c.filter, !c.stored)
		if err != nil {
			return nil, err
		}
		switch pl.mode {
		case resizeCrop:
			bw, bh := min(pl.cw, s.Rect.Dx()), min(pl.ch, s.Rect.Dy())
			if bw == s.Rect.Dx() && bh == s.Rect.Dy() {
				return s, nil
			}
			ox, oy := resizeAnchorOffset(c.anchor, s.Rect.Dx()-bw, s.Rect.Dy()-bh)
			if c.anchor == AnchorSmart {
				ox, oy = resizeSmartOffset(s, bw, bh)
			}
			return geomCropPixmap(s, image.Rect(ox, oy, ox+bw, oy+bh)), nil
		case resizePad:
			ox, oy := resizeAnchorOffset(c.anchor, pl.cw-s.Rect.Dx(), pl.ch-s.Rect.Dy())
			if pl.cw == s.Rect.Dx() && pl.ch == s.Rect.Dy() {
				return s, nil
			}
			return geomPlace(s, pl.cw, pl.ch, ox, oy, c)
		}
		return s, nil
	})
}

// ResizeSize returns the size [Resize] gives an sw by sh image for the box
// width by height, without touching pixels: the size the scaling lands on
// before any crop or padding.
func ResizeSize(sw, sh, width, height int, fit Fit, upscale bool) (w, h int, err error) {
	pl, err := resizePlan(sw, sh, width, height, fit, upscale)
	if err != nil {
		return 0, 0, err
	}
	return pl.w, pl.h, nil
}

const (
	resizePlain = iota
	resizePad
	resizeCrop
)

type resizePlanT struct {
	w, h   int
	mode   int
	cw, ch int
}

func resizeHalfUp(a, b, c int) int {
	// floor(a*b/c + 1/2) for positive integers.
	return int((2*int64(a)*int64(b) + int64(c)) / (2 * int64(c)))
}

func resizePlan(sw, sh, width, height int, fit Fit, upscale bool) (resizePlanT, error) {
	if sw <= 0 || sh <= 0 {
		return resizePlanT{}, fmt.Errorf("%w: empty source image", ErrOperation)
	}
	if width < 0 || height < 0 || (width == 0 && height == 0) {
		return resizePlanT{}, fmt.Errorf("%w: resize needs a width or a height", ErrOperation)
	}
	if width > math.MaxInt32 || height > math.MaxInt32 {
		return resizePlanT{}, &LimitError{Format: "resize", Limit: "dimension", Value: int64(max(width, height)), Max: math.MaxInt32}
	}
	if int(fit) >= len(fitNames) {
		return resizePlanT{}, fmt.Errorf("%w: unknown fit %v", ErrOperation, fit)
	}
	if width == 0 || height == 0 {
		var nw, nh int
		if width != 0 {
			nw, nh = width, max(1, resizeHalfUp(sh, width, sw))
		} else {
			nw, nh = max(1, resizeHalfUp(sw, height, sh)), height
		}
		if (fit == FitMin || fit == FitBoxPad || !upscale) && (nw > sw || nh > sh) && fit != FitStretch {
			return resizePlanT{w: sw, h: sh}, nil
		}
		return resizePlanT{w: nw, h: nh}, nil
	}
	// width*sh <= height*sw is width/sw <= height/sh: the width limits.
	widthLimits := int64(width)*int64(sh) <= int64(height)*int64(sw)
	fitted := func(byWidth bool) (int, int) {
		if byWidth {
			return width, max(1, resizeHalfUp(sh, width, sw))
		}
		return max(1, resizeHalfUp(sw, height, sh)), height
	}
	switch fit {
	case FitStretch:
		nw, nh := width, height
		if !upscale {
			nw, nh = min(nw, sw), min(nh, sh)
		}
		return resizePlanT{w: nw, h: nh}, nil
	case FitContain, FitPad:
		nw, nh := fitted(widthLimits)
		if !upscale && width > sw && height > sh {
			nw, nh = sw, sh
		}
		if fit == FitPad {
			return resizePlanT{w: nw, h: nh, mode: resizePad, cw: width, ch: height}, nil
		}
		return resizePlanT{w: nw, h: nh}, nil
	case FitBoxPad:
		if sw <= width && sh <= height {
			return resizePlanT{w: sw, h: sh, mode: resizePad, cw: width, ch: height}, nil
		}
		nw, nh := fitted(widthLimits)
		return resizePlanT{w: nw, h: nh, mode: resizePad, cw: width, ch: height}, nil
	case FitCover:
		nw, nh := fitted(int64(width)*int64(sh) >= int64(height)*int64(sw))
		if !upscale && (width > sw || height > sh) {
			nw, nh = sw, sh
		}
		return resizePlanT{w: nw, h: nh, mode: resizeCrop, cw: width, ch: height}, nil
	case FitMin:
		if width >= sw || height >= sh {
			return resizePlanT{w: sw, h: sh}, nil
		}
		nw, nh := fitted(int64(width)*int64(sh) >= int64(height)*int64(sw))
		return resizePlanT{w: nw, h: nh}, nil
	}
	return resizePlanT{}, fmt.Errorf("%w: unknown fit %v", ErrOperation, fit)
}

// resizeAnchorOffset is the offset of a box inside one larger by (dx, dy).
func resizeAnchorOffset(a Anchor, dx, dy int) (int, int) {
	var ax, ay int // 0 start, 1 centre, 2 end
	switch a {
	case AnchorTopLeft:
	case AnchorTop:
		ax = 1
	case AnchorTopRight:
		ax = 2
	case AnchorLeft:
		ay = 1
	case AnchorRight:
		ax, ay = 2, 1
	case AnchorBottomLeft:
		ay = 2
	case AnchorBottom:
		ax, ay = 1, 2
	case AnchorBottomRight:
		ax, ay = 2, 2
	default:
		ax, ay = 1, 1
	}
	pick := func(a, d int) int {
		switch a {
		case 1:
			return d / 2
		case 2:
			return d
		}
		return 0
	}
	return pick(ax, dx), pick(ay, dy)
}

// resizeSmartOffset picks the window of size bw x bh with the most detail:
// the largest sum of Sobel gradient magnitudes of the 8-bit luma, ties to the
// window nearest the centre. Only the cropped axis is searched. Large images
// are analysed after an integer box reduction (offsets scale back).
func resizeSmartOffset(p *Pixmap, bw, bh int) (int, int) {
	w, h := p.Rect.Dx(), p.Rect.Dy()
	k := 1
	for w/k > 256 || h/k > 256 {
		k++
	}
	aw, ah := w/k, h/k
	q, err := p.Convert(NRGBA8)
	if err != nil {
		return resizeAnchorOffset(AnchorCenter, w-bw, h-bh)
	}
	lum := make([]float64, aw*ah)
	for y := 0; y < ah; y++ {
		for x := 0; x < aw; x++ {
			var r, g, b float64
			for dy := 0; dy < k; dy++ {
				row := q.Row8(q.Rect.Min.Y + y*k + dy)
				for dx := 0; dx < k; dx++ {
					o := (x*k + dx) * 4
					r, g, b = r+float64(row[o]), g+float64(row[o+1]), b+float64(row[o+2])
				}
			}
			n := float64(k * k)
			lum[y*aw+x] = math.Floor((0.2126*r+0.7152*g+0.0722*b)/n + 0.5)
		}
	}
	at := func(x, y int) float64 {
		x = min(max(x, 0), aw-1)
		y = min(max(y, 0), ah-1)
		return lum[y*aw+x]
	}
	mag := make([]float64, aw*ah)
	for y := 0; y < ah; y++ {
		for x := 0; x < aw; x++ {
			gx := (at(x+1, y-1) + 2*at(x+1, y) + at(x+1, y+1)) - (at(x-1, y-1) + 2*at(x-1, y) + at(x-1, y+1))
			gy := (at(x-1, y+1) + 2*at(x, y+1) + at(x+1, y+1)) - (at(x-1, y-1) + 2*at(x, y-1) + at(x+1, y-1))
			mag[y*aw+x] = math.Sqrt(gx*gx + gy*gy)
		}
	}
	if bw < w {
		cw := max(bw/k, 1)
		best := resizeBestWindow(aw, cw, float64(w-bw)/float64(k)/2, func(s int) float64 {
			var sum float64
			for y := 0; y < ah; y++ {
				for x := s; x < s+cw; x++ {
					sum += mag[y*aw+x]
				}
			}
			return sum
		})
		return min(best*k, w-bw), 0
	}
	ch := max(bh/k, 1)
	best := resizeBestWindow(ah, ch, float64(h-bh)/float64(k)/2, func(s int) float64 {
		var sum float64
		for y := s; y < s+ch; y++ {
			for x := 0; x < aw; x++ {
				sum += mag[y*aw+x]
			}
		}
		return sum
	})
	return 0, min(best*k, h-bh)
}

// resizeBestWindow returns the start of the best of the windows of width win
// over n positions; sums closer than 1e-6 tie and the window nearest centre
// wins (the first when equally near).
func resizeBestWindow(n, win int, centre float64, sum func(int) float64) int {
	best, bestSum, bestDist := 0, math.Inf(-1), 0.0
	for s := 0; s+win <= n; s++ {
		v := math.Round(sum(s)*1e6) / 1e6
		d := math.Abs(float64(s) - centre)
		if v > bestSum || (v == bestSum && d < bestDist) {
			best, bestSum, bestDist = s, v, d
		}
	}
	return best
}

func (o *resizeOp) options() *opConfig { return o.cfg }
