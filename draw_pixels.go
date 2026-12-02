package oneimage

import (
	"fmt"
	"math"
	"sync"
)

// drawPix reads and writes the pixels of a Pixmap as straight RGBA floats in
// 0..1 (the pixmap's encoded values), whatever its layout.
type drawPix struct {
	p      *Pixmap
	ch, cc int
	hasA   bool
	premul bool
	gray   bool
}

func newDrawPix(p *Pixmap) (*drawPix, error) {
	if p == nil || !p.Format.Valid() {
		return nil, fmt.Errorf("%w: drawing needs a pixmap", ErrOperation)
	}
	f := p.Format
	if f.Model != Gray && f.Model != RGB {
		return nil, &UnsupportedError{Feature: "drawing on " + f.Model.String() + " pixels"}
	}
	return &drawPix{p: p, ch: f.Channels(), cc: f.Model.colorChannels(), hasA: f.HasAlpha(),
		premul: f.Alpha == AlphaPremultiplied, gray: f.Model == Gray}, nil
}

func (d *drawPix) width() int  { return d.p.Rect.Dx() }
func (d *drawPix) height() int { return d.p.Rect.Dy() }

func (d *drawPix) rowOffset(y int) int { return y * d.p.Stride }

// load reads n pixels of row y from column x0 into dst (4 floats each).
func (d *drawPix) load(y, x0, n int, dst []float32) {
	o := d.rowOffset(y) + x0*d.ch
	switch d.p.Format.Sample {
	case Uint8:
		loadInts(d, d.p.Pix8[o:o+n*d.ch], 1.0/255, n, dst)
	case Uint16:
		loadInts(d, d.p.Pix16[o:o+n*d.ch], 1.0/65535, n, dst)
	case Float16:
		src := d.p.Pix16[o : o+n*d.ch]
		loadFloats(d, src, func(v uint16) float32 { return halfToFloat32(v) }, n, dst)
	default:
		loadFloats(d, d.p.PixF[o:o+n*d.ch], func(v float32) float32 { return v }, n, dst)
	}
}

func loadInts[T uint8 | uint16](d *drawPix, src []T, scale float32, n int, dst []float32) {
	ch, cc := d.ch, d.cc
	for i := 0; i < n; i++ {
		s := src[i*ch : i*ch+ch]
		o := dst[4*i : 4*i+4]
		a := float32(1)
		if d.hasA {
			a = float32(s[cc]) * scale
		}
		if d.gray {
			v := float32(s[0]) * scale
			o[0], o[1], o[2] = v, v, v
		} else {
			o[0], o[1], o[2] = float32(s[0])*scale, float32(s[1])*scale, float32(s[2])*scale
		}
		o[3] = a
		if d.premul {
			drawUnpremul(o)
		}
	}
}

func loadFloats[T uint16 | float32](d *drawPix, src []T, conv func(T) float32, n int, dst []float32) {
	ch, cc := d.ch, d.cc
	for i := 0; i < n; i++ {
		s := src[i*ch : i*ch+ch]
		o := dst[4*i : 4*i+4]
		a := float32(1)
		if d.hasA {
			a = conv(s[cc])
		}
		if d.gray {
			v := conv(s[0])
			o[0], o[1], o[2] = v, v, v
		} else {
			o[0], o[1], o[2] = conv(s[0]), conv(s[1]), conv(s[2])
		}
		o[3] = a
		if d.premul {
			drawUnpremul(o)
		}
	}
}

func drawUnpremul(o []float32) {
	if o[3] > 0 {
		inv := 1 / o[3]
		o[0], o[1], o[2] = o[0]*inv, o[1]*inv, o[2]*inv
	} else {
		o[0], o[1], o[2] = 0, 0, 0
	}
}

// store writes the pixels of src (straight RGBA floats) whose coverage is
// above zero back to row y from column x0; the others are left untouched.
// An image without alpha keeps the colour and drops alpha.
func (d *drawPix) store(y, x0, n int, src []float32, cov []float32) {
	o := d.rowOffset(y) + x0*d.ch
	switch d.p.Format.Sample {
	case Uint8:
		storeInts(d, d.p.Pix8[o:o+n*d.ch], 255, n, src, cov)
	case Uint16:
		storeInts(d, d.p.Pix16[o:o+n*d.ch], 65535, n, src, cov)
	case Float16:
		storeFloats(d, d.p.Pix16[o:o+n*d.ch], float32ToHalf, n, src, cov)
	default:
		storeFloats(d, d.p.PixF[o:o+n*d.ch], func(v float32) float32 { return v }, n, src, cov)
	}
}

func drawGray(r, g, b float32) float32 { return 0.2126*r + 0.7152*g + 0.0722*b }

func storeInts[T uint8 | uint16](d *drawPix, dst []T, max float32, n int, src []float32, cov []float32) {
	ch, cc := d.ch, d.cc
	for i := 0; i < n; i++ {
		if cov[i] <= 0 {
			continue
		}
		s := src[4*i : 4*i+4]
		r, g, b, a := s[0], s[1], s[2], s[3]
		if d.premul {
			r, g, b = r*a, g*a, b*a
		}
		q := func(v float32) T {
			if !(v > 0) {
				return 0
			}
			if v >= 1 {
				return T(max)
			}
			return T(v*max + 0.5)
		}
		out := dst[i*ch : i*ch+ch]
		if d.gray {
			out[0] = q(drawGray(r, g, b))
		} else {
			out[0], out[1], out[2] = q(r), q(g), q(b)
		}
		if d.hasA {
			out[cc] = q(a)
		}
	}
}

func storeFloats[T uint16 | float32](d *drawPix, dst []T, conv func(float32) T, n int, src []float32, cov []float32) {
	ch, cc := d.ch, d.cc
	for i := 0; i < n; i++ {
		if cov[i] <= 0 {
			continue
		}
		s := src[4*i : 4*i+4]
		r, g, b, a := s[0], s[1], s[2], s[3]
		if d.premul {
			r, g, b = r*a, g*a, b*a
		}
		out := dst[i*ch : i*ch+ch]
		if d.gray {
			out[0] = conv(drawGray(r, g, b))
		} else {
			out[0], out[1], out[2] = conv(r), conv(g), conv(b)
		}
		if d.hasA {
			out[cc] = conv(a)
		}
	}
}

// ---------------------------------------------------------------- sRGB curve

var (
	drawCurveOnce sync.Once
	drawS2L8      [256]float32
	drawS2L       [4097]float32 // encoded -> linear, 4096 steps
	drawL2S       [4097]float32 // linear -> encoded, 4096 steps
)

func drawS2LExact(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func drawL2SExact(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

func drawInitCurves() {
	for i := range drawS2L8 {
		drawS2L8[i] = float32(drawS2LExact(float64(i) / 255))
	}
	for i := range drawS2L {
		drawS2L[i] = float32(drawS2LExact(float64(i) / 4096))
		drawL2S[i] = float32(drawL2SExact(float64(i) / 4096))
	}
}

func drawLUT(t *[4097]float32, v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	f := v * 4096
	i := int(f)
	fr := f - float32(i)
	return t[i] + (t[i+1]-t[i])*fr
}

// drawToLinear converts encoded sRGB values to linear light.
func drawToLinear(v float32) float32 {
	drawCurveOnce.Do(drawInitCurves)
	return drawLUT(&drawS2L, v)
}

// drawToEncoded converts linear light to encoded sRGB values.
func drawToEncoded(v float32) float32 {
	drawCurveOnce.Do(drawInitCurves)
	return drawLUT(&drawL2S, v)
}

// drawRowToLinear converts the colour of straight RGBA floats in place.
func drawRowToLinear(px []float32, n int) {
	drawCurveOnce.Do(drawInitCurves)
	for i := 0; i < n; i++ {
		o := px[4*i : 4*i+3]
		for c := range o {
			o[c] = drawLUT(&drawS2L, o[c])
		}
	}
}

func drawRowToEncoded(px []float32, n int) {
	drawCurveOnce.Do(drawInitCurves)
	for i := 0; i < n; i++ {
		o := px[4*i : 4*i+3]
		for c := range o {
			o[c] = drawLUT(&drawL2S, o[c])
		}
	}
}
