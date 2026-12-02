package oneimage

import (
	"image"
	"image/color"
	"math"

	"recursiveai.org/go/oneimage/internal/quant"
)

// Palette reduction operations: Quantize chooses a palette, Dither maps to
// one you give. Both return an 8-bit NRGBA (or RGB) image whose pixels are
// palette colours.

// dopRGBA returns frame p as tight 8-bit NRGBA.
func dopRGBA(p *Pixmap) ([]uint8, int, int, error) {
	q, err := p.Convert(NRGBA8)
	if err != nil {
		return nil, 0, 0, err
	}
	w, h := q.Rect.Dx(), q.Rect.Dy()
	pix := make([]uint8, w*h*4)
	for y := 0; y < h; y++ {
		copy(pix[y*w*4:(y+1)*w*4], q.Pix8[y*q.Stride:y*q.Stride+w*4])
	}
	return pix, w, h, nil
}

func dopPixmap(pix []uint8, w, h int, alpha bool) *Pixmap {
	f := RGB8
	if alpha {
		f = NRGBA8
	}
	out := NewPixmap(image.Rect(0, 0, w, h), f)
	for y := 0; y < h; y++ {
		row := out.Pix8[y*out.Stride : y*out.Stride+w*f.Channels()]
		src := pix[y*w*4 : (y+1)*w*4]
		if alpha {
			copy(row, src)
			continue
		}
		for x := 0; x < w; x++ {
			row[3*x], row[3*x+1], row[3*x+2] = src[4*x], src[4*x+1], src[4*x+2]
		}
	}
	return out
}

type quantizeOp struct {
	colors int
	cfg    *opConfig
}

// Quantize reduces an image to at most colors colours (2 to 256), chosen by
// [WithQuantizer] (default [QuantizerWu]; the web-safe and Werner quantizers
// use their fixed palettes whatever colors says). [WithQuantizeAlpha] says
// whether partial transparency is kept in the palette (default) or snapped
// to opaque or transparent. [WithDither] (default [DitherNone]) spreads the
// colour error. An image that already has no more distinct colours than
// asked for keeps its pixels. The result is 8-bit NRGBA.
func Quantize(colors int, opts ...OpOption) Op {
	return &quantizeOp{colors: colors, cfg: newOpConfig(opts)}
}

func (o *quantizeOp) Name() string { return "quantize" }
func (o *quantizeOp) Params() []Param {
	d := o.cfg.x.dither
	if d == DitherDefault {
		d = DitherNone
	}
	return opParams(Param{"colors", o.colors}, Param{"alpha", o.cfg.x.qalpha.String()},
		Param{"quantizer", o.cfg.x.quantizer.String()}, Param{"dither", d.String()})
}

func (o *quantizeOp) Apply(img *Image) (*Image, error) {
	if o.colors < 2 || o.colors > 256 {
		return nil, toneBad("colors must lie in 2..256")
	}
	d := o.cfg.x.dither
	if d == DitherDefault {
		d = DitherNone
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		pix, w, h, err := dopRGBA(p)
		if err != nil {
			return nil, err
		}
		if o.cfg.x.qalpha == QuantizeAlphaBinary {
			for i := 0; i < len(pix); i += 4 {
				if pix[i+3] >= 128 {
					pix[i+3] = 255
				} else {
					pix[i+3] = 0
				}
			}
		}
		seen := map[uint32]struct{}{}
		translucent := false
		for i := 0; i < len(pix); i += 4 {
			seen[uint32(pix[i])<<24|uint32(pix[i+1])<<16|uint32(pix[i+2])<<8|uint32(pix[i+3])] = struct{}{}
			if pix[i+3] != 255 {
				translucent = true
			}
			if len(seen) > o.colors {
				break
			}
		}
		fixed := o.cfg.x.quantizer.fixedPalette()
		if fixed == nil && len(seen) <= o.colors {
			return dopPixmap(pix, w, h, true), nil
		}
		out := make([]uint8, len(pix))
		switch {
		case fixed != nil:
			idx := make([]uint8, w*h)
			ditherIndices(idx, pix, w*4, w, h, fixed, d, 0)
			for i, v := range idx {
				if pix[4*i+3] < quant.OpaqueAlpha {
					copy(out[4*i:], pix[4*i:4*i+4])
					out[4*i+3] = pix[4*i+3]
					continue
				}
				out[4*i], out[4*i+1], out[4*i+2], out[4*i+3] = fixed[v][0], fixed[v][1], fixed[v][2], pix[4*i+3]
			}
		case translucent:
			pal := quant.Build(o.colors, pix)
			for i := 0; i < len(pix); i += 4 {
				c := pal.Colors[pal.Index(pix[i], pix[i+1], pix[i+2], pix[i+3])]
				copy(out[i:], c[:])
			}
		default:
			var pal []quant.RGB
			if o.cfg.x.quantizer == QuantizerOctree {
				pal = quant.Octree(o.colors, pix)
			} else {
				pal = quant.Wu(o.colors, pix)
			}
			idx := make([]uint8, w*h)
			ditherIndices(idx, pix, w*4, w, h, pal, d, 0)
			for i, v := range idx {
				out[4*i], out[4*i+1], out[4*i+2], out[4*i+3] = pal[v][0], pal[v][1], pal[v][2], 255
			}
		}
		return dopPixmap(out, w, h, true), nil
	})
}

type ditherOp struct {
	name    string
	palette [][4]uint8
	cfg     *opConfig
}

func dopPalette(cols []color.Color) [][4]uint8 {
	pal := make([][4]uint8, len(cols))
	for i, c := range cols {
		r, g, b, a := opNRGBA(c)
		if c == nil {
			a = 255
		}
		pal[i] = [4]uint8{r, g, b, a}
	}
	return pal
}

// DitherToPalette maps an image to the colours of palette (1 to 65536 colours, alpha
// counts in the distance) and spreads the difference with d ([DitherNone]
// maps to the nearest colour). The default dither for the option-less call
// is [DitherFloydSteinberg]. Ordered dithers shift the colour channels by
// S·scale·((m+1)/n² − ½) before choosing, with S = min(255,
// ⌊255/(∛|palette| − 1)⌋) and m the n by n Bayer matrix; [DitherBayer8x8]
// is the 8 by 8 matrix. Error diffusion takes palettes of at most 256
// colours and chooses by RGB distance; its strength is fixed, and a scale of
// 0 turns every dither into nearest-colour mapping ([WithDitherScale]). The
// result is 8-bit RGB, or NRGBA when the image or a palette colour has alpha.
func DitherToPalette(palette []color.Color, d Dither, opts ...OpOption) Op {
	cfg := newOpConfig(opts)
	if d == DitherDefault {
		d = DitherFloydSteinberg
	}
	cfg.x.dither = d
	return &ditherOp{name: "dither", palette: dopPalette(palette), cfg: cfg}
}

// BinaryDither reduces an image to two colours: lower (default black) and
// upper (default white, set with [WithColors]) chosen like [DitherToPalette].
func BinaryDither(d Dither, opts ...OpOption) Op {
	cfg := newOpConfig(opts)
	lo, up := color.Color(color.NRGBA{A: 255}), color.Color(color.NRGBA{255, 255, 255, 255})
	if cfg.x.lower != nil {
		lo = cfg.x.lower
	}
	if cfg.x.upper != nil {
		up = cfg.x.upper
	}
	if d == DitherDefault {
		d = DitherFloydSteinberg
	}
	cfg.x.dither = d
	return &ditherOp{name: "binary_dither", palette: dopPalette([]color.Color{lo, up}), cfg: cfg}
}

func (o *ditherOp) Name() string { return o.name }
func (o *ditherOp) Params() []Param {
	scale := 1.0
	if o.cfg.x.scaleSet {
		scale = o.cfg.x.scale
	}
	if o.name == "binary_dither" {
		return opParams(Param{"dither", o.cfg.x.dither.String()}, Param{"upper", opColorParam(color.NRGBA{o.palette[1][0], o.palette[1][1], o.palette[1][2], o.palette[1][3]}, [4]int{})},
			Param{"lower", opColorParam(color.NRGBA{o.palette[0][0], o.palette[0][1], o.palette[0][2], o.palette[0][3]}, [4]int{})}, Param{"scale", scale})
	}
	flat := make([]int, 0, 4*len(o.palette))
	for _, c := range o.palette {
		flat = append(flat, int(c[0]), int(c[1]), int(c[2]), int(c[3]))
	}
	return opParams(Param{"palette", flat}, Param{"dither", o.cfg.x.dither.String()}, Param{"scale", scale})
}

func (o *ditherOp) Apply(img *Image) (*Image, error) {
	if len(o.palette) < 1 || len(o.palette) > 65536 {
		return nil, toneBad("a palette has 1 to 65536 colours")
	}
	d := o.cfg.x.dither
	scale := 1.0
	if o.cfg.x.scaleSet {
		scale = o.cfg.x.scale
	}
	if !(scale >= 0) || math.IsInf(scale, 0) {
		return nil, toneBad("dither scale must not be negative")
	}
	palAlpha := false
	for _, c := range o.palette {
		if c[3] != 255 {
			palAlpha = true
		}
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		pix, w, h, err := dopRGBA(p)
		if err != nil {
			return nil, err
		}
		hasAlpha := p.Format.HasAlpha() || palAlpha
		out := make([]uint8, len(pix))
		idx := make([]int, w*h)
		switch {
		case d == DitherNone || scale == 0:
			dopNearestAll(idx, pix, w, o.palette, nil, 0, 0)
		case d >= DitherBayer2x2:
			n, mat := 8, quant.Bayer(8)
			switch d {
			case DitherBayer2x2:
				n, mat = 2, quant.Bayer(2)
			case DitherBayer4x4:
				n, mat = 4, quant.Bayer(4)
			case DitherBayer16x16:
				n, mat = 16, quant.Bayer(16)
			case DitherOrdered3x3:
				n, mat = 3, quant.Ordered3x3
			}
			cb := math.Cbrt(float64(len(o.palette)))
			s := 255.0
			if cb > 1 {
				s = math.Min(255, math.Floor(255/(cb-1)+1e-9))
			}
			dopNearestAll(idx, pix, w, o.palette, mat, n, s*scale)
		default:
			if len(o.palette) > 256 {
				return nil, errUnsupportedDither
			}
			rgb := make([]quant.RGB, len(o.palette))
			for i, c := range o.palette {
				rgb[i] = quant.RGB{c[0], c[1], c[2]}
			}
			small := make([]uint8, w*h)
			trans := uint8(dopNearestIndex(o.palette, [4]int{0, 0, 0, 0}))
			ditherIndices(small, pix, w*4, w, h, rgb, d, trans)
			for i, v := range small {
				idx[i] = int(v)
			}
		}
		for i, k := range idx {
			copy(out[4*i:4*i+4], o.palette[k][:])
		}
		return dopPixmap(out, w, h, hasAlpha), nil
	})
}

var errUnsupportedDither = &UnsupportedError{Feature: "error diffusion with more than 256 palette colours"}

func dopNearestIndex(pal [][4]uint8, c [4]int) int {
	best, bd := 0, math.MaxInt
	for i, p := range pal {
		var d int
		for k := 0; k < 4; k++ {
			e := c[k] - int(p[k])
			d += e * e
		}
		if d < bd {
			best, bd = i, d
		}
	}
	return best
}

// dopNearestAll maps every pixel to its nearest palette entry (squared
// distance over R, G, B and A, the lowest index on ties), after shifting the
// colour channels by amp*((m+1)/n^2 - 1/2) and truncating when a threshold
// matrix (n by n, tiled from the top left) is given. Repeated colours are
// looked up once.
func dopNearestAll(idx []int, pix []uint8, w int, pal [][4]uint8, mat []uint8, n int, amp float64) {
	cache := map[uint32]int{}
	for i := range idx {
		c := [4]int{int(pix[4*i]), int(pix[4*i+1]), int(pix[4*i+2]), int(pix[4*i+3])}
		if mat != nil {
			x, y := i%w, i/w
			shift := amp * ((float64(mat[(y%n)*n+x%n])+1)/float64(n*n) - 0.5)
			for k := 0; k < 3; k++ {
				c[k] = int(math.Floor(math.Min(255, math.Max(0, float64(c[k])+shift))))
			}
		}
		key := uint32(c[0])<<24 | uint32(c[1])<<16 | uint32(c[2])<<8 | uint32(c[3])
		v, ok := cache[key]
		if !ok {
			v = dopNearestIndex(pal, c)
			if len(cache) < 1<<20 {
				cache[key] = v
			}
		}
		idx[i] = v
	}
}

func (o *quantizeOp) options() *opConfig { return o.cfg }

func (o *ditherOp) options() *opConfig { return o.cfg }
