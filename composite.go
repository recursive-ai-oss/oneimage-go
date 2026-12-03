package oneimage

import (
	"context"
	"fmt"
	"image"
	"image/color"
)

type compositeOp struct {
	overlay *Image
	x, y    int
	cfg     *opConfig
}

// Composite draws overlay (its first frame) onto every frame of the image with
// its top-left corner at (x, y); parts outside the image are ignored, pixels
// outside the overlay are unchanged. Options: [WithOpacity] (default 1, a
// value of 0 returns the image unchanged), [WithBlend] (default
// [BlendNormal]), [WithComposition] (default [CompSrcOver]) and [WithLinear]
// (default false: blend the stored values; true blends in linear light). The
// result has the image's own format. An image without alpha accepts only the
// operators that keep it opaque ([CompSrcOver], [CompSrcAtop], [CompDest], [CompDestOver]),
// others fail with [ErrUnsupported]; the colour blend modes need an RGB image.
func Composite(overlay *Image, x, y int, opts ...OpOption) Op {
	return &compositeOp{overlay: overlay, x: x, y: y, cfg: newOpConfig(opts)}
}

func (o *compositeOp) opacity() float64 {
	if o.cfg.x.opacitySet {
		return o.cfg.x.opacity
	}
	return 1
}

func (o *compositeOp) Name() string { return "composite" }
func (o *compositeOp) Params() []Param {
	size := "0x0"
	if o.overlay != nil {
		size = fmt.Sprintf("%dx%d", o.overlay.Width(), o.overlay.Height())
	}
	return opParams(Param{"image", size}, Param{"x", o.x}, Param{"y", o.y}, Param{"opacity", o.opacity()},
		Param{"linear", o.cfg.linearOr(false)}, Param{"mode", o.cfg.x.blend.String()}, Param{"alpha", o.cfg.x.comp.String()})
}

func (o *compositeOp) Apply(img *Image) (*Image, error) {
	ctx := imgCtx(img)
	op := o.opacity()
	if !(op >= 0 && op <= 1) {
		return nil, toneBad("opacity must lie in 0..1")
	}
	if o.overlay == nil || len(o.overlay.Frames) == 0 {
		return nil, toneBad("composite needs an overlay image")
	}
	ov := FromImage(o.overlay.Frames[0].Image)
	if ov == nil {
		return nil, toneBad("overlay has no pixels")
	}
	if op == 0 {
		return img, nil
	}
	ow, _, err := toneWorking(ov)
	if err != nil {
		return nil, err
	}
	mode, comp, lin := o.cfg.x.blend, o.cfg.x.comp, o.cfg.linearOr(false)
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		w, restore, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		if !w.Format.HasAlpha() && !comp.keepsOpaque() {
			return nil, fmt.Errorf("%w: %s would make an image without alpha transparent", ErrUnsupported, comp)
		}
		if w.Format.Model == Gray && mode >= BlendHue {
			return nil, fmt.Errorf("%w: the colour blend modes need an RGB image", ErrUnsupported)
		}
		// w is a private copy when p needed converting, so it can be drawn on
		// directly; otherwise it is the caller's pixmap and must be cloned.
		out := compositeRegion(ctx, o.cfg.par, w, ow, o.x, o.y, mode, comp, op, lin, w != p && !pixSharesSamples(w, p))
		return restore(out)
	})
}

// compositeRegion blends src, placed at (x, y), onto a copy of dst.
func compositeRegion(ctx context.Context, par int, dst, src *Pixmap, x, y int, mode BlendMode, comp AlphaComposition, opacity float64, lin, inPlace bool) *Pixmap {
	out := dst
	if !inPlace {
		out = dst.Clone()
	}
	dw, dh := dst.Rect.Dx(), dst.Rect.Dy()
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	x0, y0 := max(x, 0), max(y, 0)
	x1, y1 := min(x+sw, dw), min(y+sh, dh)
	if x1 <= x0 || y1 <= y0 {
		return out
	}
	if compositeFast8(ctx, par, out, src, x, y, x0, y0, x1, y1, mode, comp, opacity, lin) {
		return out
	}
	n := x1 - x0
	opRows(ctx, y1-y0, resizeWorkers(par, y1-y0, int64(n)*int64(y1-y0)*16), func(lo, hi int) {
		db, sb := make([][4]float64, dw), make([][4]float64, sw)
		for yy := y0 + lo; yy < y0+hi; yy++ {
			toneLoad(out, yy, db)
			toneLoad(src, yy-y, sb)
			for xx := x0; xx < x1; xx++ {
				d, s := &db[xx], sb[xx-x]
				if lin {
					for c := 0; c < 3; c++ {
						d[c], s[c] = toneS2L(d[c]), toneS2L(s[c])
					}
				}
				blendPixel(d, &s, mode, comp, opacity)
				if lin {
					for c := 0; c < 3; c++ {
						d[c] = toneL2S(d[c])
					}
				}
			}
			toneStore(out, yy, db)
		}
	})
	return out
}

// compositeFast8 handles the common case, normal source-over of 8-bit RGBA or
// RGB onto 8-bit RGBA or RGB in the stored space, without per-pixel interface
// or float64 work. It reports whether it ran.
func compositeFast8(ctx context.Context, par int, dst, src *Pixmap, x, y, x0, y0, x1, y1 int, mode BlendMode, comp AlphaComposition, opacity float64, lin bool) bool {
	df, sf := dst.Format, src.Format
	if mode != BlendNormal || comp != CompSrcOver || lin || df.Sample != Uint8 || sf.Sample != Uint8 || df.Model != RGB || sf.Model != RGB {
		return false
	}
	dn, sn := df.Channels(), sf.Channels()
	dAlpha, sAlpha := df.HasAlpha(), sf.HasAlpha()
	op := float32(opacity)
	opRows(ctx, y1-y0, resizeWorkers(par, y1-y0, int64(x1-x0)*int64(y1-y0)), func(lo, hi int) {
		for yy := y0 + lo; yy < y0+hi; yy++ {
			d := dst.Pix8[yy*dst.Stride+x0*dn : yy*dst.Stride+x1*dn]
			s := src.Pix8[(yy-y)*src.Stride+(x0-x)*sn : (yy-y)*src.Stride+(x1-x)*sn]
			for i := 0; i < len(d)/dn; i++ {
				dp, sp := d[i*dn:i*dn+dn], s[i*sn:i*sn+sn]
				sa := op
				if sAlpha {
					sa *= float32(sp[3]) * (1.0 / 255)
				}
				if sa <= 0 {
					continue
				}
				if !dAlpha {
					ia := 1 - sa
					for c := 0; c < 3; c++ {
						dp[c] = uint8(float32(sp[c])*sa + float32(dp[c])*ia + 0.5)
					}
					continue
				}
				ab := float32(dp[3]) * (1.0 / 255)
				ia := ab * (1 - sa)
				ao := sa + ia
				if ao <= 0 {
					dp[0], dp[1], dp[2], dp[3] = 0, 0, 0, 0
					continue
				}
				k := 1 / ao
				for c := 0; c < 3; c++ {
					dp[c] = uint8((float32(sp[c])*sa+float32(dp[c])*ia)*k + 0.5)
				}
				dp[3] = uint8(ao*255 + 0.5)
			}
		}
	})
	return true
}

type fillOp struct {
	c   color.Color
	cfg *opConfig
}

// Fill composites a solid colour over the whole image with the same blend
// mode, operator and opacity options as [Composite] (the colour's alpha
// counts). On a gray image the colour is reduced to its luma first.
func Fill(c color.Color, opts ...OpOption) Op { return &fillOp{c: c, cfg: newOpConfig(opts)} }

func (o *fillOp) Name() string { return "fill" }
func (o *fillOp) Params() []Param {
	op := 1.0
	if o.cfg.x.opacitySet {
		op = o.cfg.x.opacity
	}
	return opParams(Param{"color", opColorParam(o.c, [4]int{0, 0, 0, 0})}, Param{"opacity", op}, Param{"mode", o.cfg.x.blend.String()},
		Param{"alpha", o.cfg.x.comp.String()}, Param{"linear", o.cfg.linearOr(false)})
}

func (o *fillOp) Apply(img *Image) (*Image, error) {
	ctx := imgCtx(img)
	op := 1.0
	if o.cfg.x.opacitySet {
		op = o.cfg.x.opacity
	}
	if !(op >= 0 && op <= 1) {
		return nil, toneBad("opacity must lie in 0..1")
	}
	mode, comp, lin := o.cfg.x.blend, o.cfg.x.comp, o.cfg.linearOr(false)
	r, g, b, a := opNRGBA(o.c)
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		w, restore, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		if !w.Format.HasAlpha() && !comp.keepsOpaque() {
			return nil, fmt.Errorf("%w: %s would make an image without alpha transparent", ErrUnsupported, comp)
		}
		if w.Format.Model == Gray && mode >= BlendHue {
			return nil, fmt.Errorf("%w: the colour blend modes need an RGB image", ErrUnsupported)
		}
		src := [4]float64{float64(r) / 255, float64(g) / 255, float64(b) / 255, float64(a) / 255}
		if w.Format.Model == Gray {
			y := toneLuma709(src[0], src[1], src[2])
			src[0], src[1], src[2] = y, y, y
		}
		if lin {
			for c := 0; c < 3; c++ {
				src[c] = toneS2L(src[c])
			}
		}
		out := toneMapPixels(ctx, o.cfg.par, w, w.Format, func(d *[4]float64) {
			if lin {
				for c := 0; c < 3; c++ {
					d[c] = toneS2L(d[c])
				}
			}
			s := src
			blendPixel(d, &s, mode, comp, op)
			if lin {
				for c := 0; c < 3; c++ {
					d[c] = toneL2S(d[c])
				}
			}
		})
		return restore(out)
	})
}

type clearOp struct{ c color.Color }

// Clear replaces every pixel by a colour. On an image with alpha every pixel
// becomes exactly that colour and alpha; on an image without alpha the colour
// is blended over the old pixels by its alpha, so an opaque colour replaces
// them. A gray image takes the colour's luma.
func Clear(c color.Color) Op { return &clearOp{c: c} }

func (o *clearOp) Name() string { return "clear" }
func (o *clearOp) Params() []Param {
	return opParams(Param{"color", opColorParam(o.c, [4]int{0, 0, 0, 0})})
}

func (o *clearOp) Apply(img *Image) (*Image, error) {
	ctx := imgCtx(img)
	r, g, b, a := opNRGBA(o.c)
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		w, restore, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		col := [3]float64{float64(r) / 255, float64(g) / 255, float64(b) / 255}
		if w.Format.Model == Gray {
			y := toneLuma709(col[0], col[1], col[2])
			col = [3]float64{y, y, y}
		}
		al := float64(a) / 255
		hasA := w.Format.HasAlpha()
		return restore(toneMapPixels(ctx, 0, w, w.Format, func(d *[4]float64) {
			if hasA {
				d[0], d[1], d[2], d[3] = col[0], col[1], col[2], al
				return
			}
			for c := 0; c < 3; c++ {
				d[c] = col[c]*al + d[c]*(1-al)
			}
		}))
	})
}

type maskOp struct {
	mask *Image
	x, y int
	cfg  *opConfig
}

// ApplyMask multiplies the image's alpha by a mask image (its first frame)
// placed with its top-left corner at (x, y); alpha outside the mask becomes
// 0. The mask's alpha channel is used, or with [WithMaskLuminance] its
// luminance (weights 0.2125, 0.7154, 0.0721) times its alpha, in linear light
// when [WithLinear] is set (default false). The mask is first reduced to 8
// bits. An image without alpha fails with [ErrUnsupported].
func ApplyMask(mask *Image, x, y int, opts ...OpOption) Op {
	return &maskOp{mask: mask, x: x, y: y, cfg: newOpConfig(opts)}
}

func (o *maskOp) Name() string { return "apply_mask" }
func (o *maskOp) Params() []Param {
	ch := "alpha"
	if o.cfg.x.maskLuma {
		ch = "luminance"
	}
	return opParams(Param{"channel", ch}, Param{"x", o.x}, Param{"y", o.y}, Param{"linear", o.cfg.linearOr(false)})
}

func (o *maskOp) Apply(img *Image) (*Image, error) {
	if o.mask == nil || len(o.mask.Frames) == 0 {
		return nil, toneBad("apply_mask needs a mask image")
	}
	mp := FromImage(o.mask.Frames[0].Image)
	if mp == nil {
		return nil, toneBad("mask has no pixels")
	}
	mw, _, err := toneWorking(mp)
	if err != nil {
		return nil, err
	}
	lin, luma := o.cfg.linearOr(false), o.cfg.x.maskLuma
	mwid, mh := mw.Rect.Dx(), mw.Rect.Dy()
	cov := make([]float64, mwid*mh)
	buf := make([][4]float64, mwid)
	for y := 0; y < mh; y++ {
		toneLoad(mw, y, buf)
		for x := range buf {
			var c [4]float64
			for k := range c {
				c[k] = float64(int(buf[x][k]*255+0.5)) / 255
			}
			if !luma {
				cov[y*mwid+x] = c[3]
				continue
			}
			if lin {
				c[0], c[1], c[2] = toneS2L(c[0]), toneS2L(c[1]), toneS2L(c[2])
			}
			cov[y*mwid+x] = (0.2125*c[0] + 0.7154*c[1] + 0.0721*c[2]) * c[3]
		}
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		w, restore, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		if !w.Format.HasAlpha() {
			return nil, fmt.Errorf("%w: apply_mask needs an image with an alpha channel", ErrUnsupported)
		}
		pw, ph := w.Rect.Dx(), w.Rect.Dy()
		out := NewPixmap(image.Rect(0, 0, pw, ph), w.Format)
		row := make([][4]float64, pw)
		for y := 0; y < ph; y++ {
			toneLoad(w, y, row)
			for x := range row {
				mx, my := x-o.x, y-o.y
				if mx >= 0 && mx < mwid && my >= 0 && my < mh {
					row[x][3] *= cov[my*mwid+mx]
				} else {
					row[x][3] = 0
				}
			}
			toneStore(out, y, row)
		}
		return restore(out)
	})
}

func (o *compositeOp) options() *opConfig { return o.cfg }

func (o *fillOp) options() *opConfig { return o.cfg }

func (o *maskOp) options() *opConfig { return o.cfg }
