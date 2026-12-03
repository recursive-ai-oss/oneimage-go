package oneimage

import (
	"image"
	"image/color"
	"math"
	"slices"
)

// Pixmap is oneimage's concrete raster: a rectangle of interleaved samples in
// one [PixelFormat]. It implements [image.Image] and [draw.Image] and is what
// decoders return for non-indexed images.
//
// Exactly one of Pix8, Pix16 and PixF is non-nil, chosen by Format.Sample:
// Pix8 for Uint8, Pix16 for Uint16 and Float16 (half-precision bits), PixF for
// Float32. Stride is in samples, not bytes (image.RGBA.Stride is in bytes;
// [Pixmap.StrideBytes] gives the byte figure), and a row y starts at
// (y-Rect.Min.Y)*Stride.
//
// The zero Pixmap is an empty image: reading it is safe and gives nothing.
//
// Reading a pixel through At returns a standard colour value: straight-alpha
// formats give color.NRGBA/NRGBA64 (gray without alpha gives color.Gray and
// Gray16), premultiplied ones give color.RGBA/RGBA64, 8-bit CMYK gives
// color.CMYK. Float32 pixels are clamped to 16 bits.
type Pixmap struct {
	// Rect is the pixmap's bounds in pixels; Min need not be (0, 0).
	Rect image.Rectangle
	// Format is the sample type, colour model and alpha mode of the pixels.
	Format PixelFormat
	// Stride is the distance between vertically adjacent pixels in samples of
	// the pixel slice in use, not in bytes: a row has Format.Channels() times
	// Rect.Dx() samples, so Stride is at least that. See [Pixmap.StrideBytes].
	Stride int
	// Pix8 holds 8-bit samples (Format.Sample is Uint8); otherwise nil.
	Pix8 []uint8
	// Pix16 holds 16-bit samples, or half-float bits (Format.Sample is Uint16
	// or Float16); otherwise nil.
	Pix16 []uint16
	// PixF holds float32 samples (Format.Sample is Float32); otherwise nil.
	PixF []float32
}

// StrideBytes is the distance between vertically adjacent pixels in bytes,
// the figure image.RGBA.Stride and the other standard types call Stride: the
// sample stride times the size of one sample (1, 2 or 4 bytes).
func (p *Pixmap) StrideBytes() int { return p.Stride * (p.Format.Sample.Bits() / 8) }

// NewPixmap allocates a zeroed Pixmap. It panics when the format is invalid or
// the rectangle is so large its size overflows int; decoders check the sizes
// against [Limits] first.
func NewPixmap(r image.Rectangle, f PixelFormat) *Pixmap {
	if !f.Valid() {
		panic("oneimage: NewPixmap with an invalid pixel format")
	}
	r = r.Canon()
	w, h, ch := int64(r.Dx()), int64(r.Dy()), int64(f.Channels())
	if ch*w*h > math.MaxInt32*8 {
		panic("oneimage: NewPixmap size overflows")
	}
	p := &Pixmap{Rect: r, Format: f, Stride: int(ch * w)}
	n := int(ch * w * h)
	switch f.Sample {
	case Uint8:
		p.Pix8 = make([]uint8, n)
	case Uint16, Float16:
		p.Pix16 = make([]uint16, n)
	case Float32:
		p.PixF = make([]float32, n)
	}
	return p
}

// Bounds implements image.Image.
func (p *Pixmap) Bounds() image.Rectangle { return p.Rect }

// ColorModel implements image.Image. It is the model of the colour At returns.
func (p *Pixmap) ColorModel() color.Model {
	f := p.Format
	switch {
	case f.Model == CMYK && f.Sample == Uint8 && f.Alpha == AlphaNone:
		return color.CMYKModel
	case f.Alpha == AlphaPremultiplied && f.Sample == Uint8:
		return color.RGBAModel
	case f.Alpha == AlphaPremultiplied:
		return color.RGBA64Model
	case f.Model == Gray && f.Alpha == AlphaNone && f.Sample == Uint8:
		return color.GrayModel
	case f.Model == Gray && f.Alpha == AlphaNone && f.Sample == Uint16:
		return color.Gray16Model
	case f.Sample == Uint8:
		return color.NRGBAModel
	}
	return color.NRGBA64Model
}

// offset returns the index of the first sample of pixel (x, y), or -1.
func (p *Pixmap) offset(x, y int) int {
	if !(image.Point{x, y}.In(p.Rect)) {
		return -1
	}
	return (y-p.Rect.Min.Y)*p.Stride + (x-p.Rect.Min.X)*p.Format.Channels()
}

// Row8 returns the samples of row y (y in Rect coordinates) of a Uint8 pixmap,
// or nil when the format or row does not fit. The slice aliases the pixmap.
func (p *Pixmap) Row8(y int) []uint8 {
	if p.Pix8 == nil || y < p.Rect.Min.Y || y >= p.Rect.Max.Y {
		return nil
	}
	o := (y - p.Rect.Min.Y) * p.Stride
	return p.Pix8[o : o+p.Rect.Dx()*p.Format.Channels()]
}

// Row16 is Row8 for Uint16 and Float16 pixmaps.
func (p *Pixmap) Row16(y int) []uint16 {
	if p.Pix16 == nil || y < p.Rect.Min.Y || y >= p.Rect.Max.Y {
		return nil
	}
	o := (y - p.Rect.Min.Y) * p.Stride
	return p.Pix16[o : o+p.Rect.Dx()*p.Format.Channels()]
}

// RowF is Row8 for Float32 pixmaps.
func (p *Pixmap) RowF(y int) []float32 {
	if p.PixF == nil || y < p.Rect.Min.Y || y >= p.Rect.Max.Y {
		return nil
	}
	o := (y - p.Rect.Min.Y) * p.Stride
	return p.PixF[o : o+p.Rect.Dx()*p.Format.Channels()]
}

// At implements image.Image. Outside the bounds it returns the zero colour.
func (p *Pixmap) At(x, y int) color.Color {
	o := p.offset(x, y)
	if o < 0 {
		return p.ColorModel().Convert(color.Transparent)
	}
	f := p.Format
	if f.Model == CMYK && f.Sample == Uint8 && f.Alpha == AlphaNone {
		return color.CMYK{C: p.Pix8[o], M: p.Pix8[o+1], Y: p.Pix8[o+2], K: p.Pix8[o+3]}
	}
	switch p.ColorModel() {
	case color.GrayModel:
		return color.Gray{Y: p.Pix8[o]}
	case color.Gray16Model:
		return color.Gray16{Y: p.Pix16[o]}
	}
	r, g, b, a := p.rgba16(o)
	switch p.ColorModel() {
	case color.NRGBAModel:
		return color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
	case color.RGBAModel:
		return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
	case color.RGBA64Model:
		return color.RGBA64{R: r, G: g, B: b, A: a}
	}
	return color.NRGBA64{R: r, G: g, B: b, A: a}
}

// rgba16 reads the pixel at sample offset o as 16-bit channels in the pixmap's
// own alpha mode (straight or premultiplied). 8-bit values are widened exactly
// (v*257); Gray repeats its value; CMYK and Lab are converted without colour
// management (the ICC conversion is the real thing).
func (p *Pixmap) rgba16(o int) (r, g, b, a uint16) {
	f := p.Format
	var c [5]uint16
	n := f.Channels()
	switch f.Sample {
	case Uint8:
		for i := 0; i < n; i++ {
			c[i] = uint16(p.Pix8[o+i]) * 257
		}
	case Uint16:
		copy(c[:n], p.Pix16[o:o+n])
	case Float16:
		for i := 0; i < n; i++ {
			c[i] = f32ToU16(halfToFloat32(p.Pix16[o+i]))
		}
	case Float32:
		for i := 0; i < n; i++ {
			c[i] = f32ToU16(p.PixF[o+i])
		}
	}
	a = 0xffff
	switch f.Model {
	case Gray:
		r, g, b = c[0], c[0], c[0]
		if f.HasAlpha() {
			a = c[1]
		}
	case RGB:
		r, g, b = c[0], c[1], c[2]
		if f.HasAlpha() {
			a = c[3]
		}
	case CMYK:
		k := uint32(0xffff - c[3])
		r = uint16((uint32(0xffff-c[0])*k + 0x7fff) / 0xffff)
		g = uint16((uint32(0xffff-c[1])*k + 0x7fff) / 0xffff)
		b = uint16((uint32(0xffff-c[2])*k + 0x7fff) / 0xffff)
		if f.HasAlpha() {
			a = c[4]
		}
	case Lab:
		// L only: a gray ramp, standing in until colour conversion is applied.
		var l float32
		if f.Sample == Float32 {
			l = p.PixF[o] / 100
		} else {
			l = float32(c[0]) / 65535
		}
		v := f32ToU16(l)
		r, g, b = v, v, v
		if f.HasAlpha() {
			a = c[3]
		}
	}
	return
}

func f32ToU16(v float32) uint16 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 0xffff
	}
	return uint16(v*65535 + 0.5)
}

// Set implements draw.Image. The colour is converted to the pixmap's format
// (to gray by BT.709 luma where the format has no colour). Pixels outside the
// bounds are ignored. CMYK and Lab pixmaps ignore Set.
func (p *Pixmap) Set(x, y int, c color.Color) {
	o := p.offset(x, y)
	if o < 0 {
		return
	}
	f := p.Format
	if f.Model != Gray && f.Model != RGB {
		return
	}
	r, g, b, a := c.RGBA() // premultiplied, 16 bits
	pr, pg, pb := uint16(r), uint16(g), uint16(b)
	if f.Alpha != AlphaPremultiplied && a != 0 && a != 0xffff {
		pr = uint16((r*0xffff + a/2) / a)
		pg = uint16((g*0xffff + a/2) / a)
		pb = uint16((b*0xffff + a/2) / a)
	}
	var v [4]uint16
	n := 0
	if f.Model == Gray {
		v[0] = lumaU16(pr, pg, pb)
		n = 1
	} else {
		v[0], v[1], v[2] = pr, pg, pb
		n = 3
	}
	if f.HasAlpha() {
		v[n] = uint16(a)
		n++
	}
	for i := 0; i < n; i++ {
		switch f.Sample {
		case Uint8:
			p.Pix8[o+i] = uint8((uint32(v[i]) + 128) / 257)
		case Uint16:
			p.Pix16[o+i] = v[i]
		case Float16:
			p.Pix16[o+i] = float32ToHalf(float32(v[i]) / 65535)
		case Float32:
			p.PixF[o+i] = float32(v[i]) / 65535
		}
	}
}

// lumaU16 is BT.709 luma of encoded values, in 0..65535.
func lumaU16(r, g, b uint16) uint16 {
	return uint16((2126*uint32(r) + 7152*uint32(g) + 722*uint32(b) + 5000) / 10000)
}

// SubImage returns the part of p inside r, sharing p's samples.
func (p *Pixmap) SubImage(r image.Rectangle) image.Image {
	r = r.Intersect(p.Rect)
	if r.Empty() {
		return &Pixmap{Format: p.Format}
	}
	o := p.offset(r.Min.X, r.Min.Y)
	q := &Pixmap{Rect: r, Format: p.Format, Stride: p.Stride}
	switch {
	case p.Pix8 != nil:
		q.Pix8 = p.Pix8[o:]
	case p.Pix16 != nil:
		q.Pix16 = p.Pix16[o:]
	default:
		q.PixF = p.PixF[o:]
	}
	return q
}

// Clone returns a deep copy with a tight stride.
func (p *Pixmap) Clone() *Pixmap {
	w := p.Rect.Dx() * p.Format.Channels()
	if p.Stride == w && p.Format.Valid() {
		// Tightly packed: one copy into memory that is not cleared first.
		q := &Pixmap{Rect: p.Rect, Format: p.Format, Stride: p.Stride}
		switch {
		case p.Pix8 != nil:
			q.Pix8 = slices.Clone(p.Pix8)
		case p.Pix16 != nil:
			q.Pix16 = slices.Clone(p.Pix16)
		default:
			q.PixF = slices.Clone(p.PixF)
		}
		return q
	}
	q := NewPixmap(p.Rect, p.Format)
	for y := 0; y < p.Rect.Dy(); y++ {
		so, do := y*p.Stride, y*q.Stride
		switch {
		case p.Pix8 != nil:
			copy(q.Pix8[do:do+w], p.Pix8[so:so+w])
		case p.Pix16 != nil:
			copy(q.Pix16[do:do+w], p.Pix16[so:so+w])
		default:
			copy(q.PixF[do:do+w], p.PixF[so:so+w])
		}
	}
	return q
}

// Opaque reports whether every pixel is fully opaque. Formats without alpha
// are always opaque.
func (p *Pixmap) Opaque() bool {
	f := p.Format
	if !f.HasAlpha() {
		return true
	}
	ch := f.Channels()
	w := p.Rect.Dx()
	for y := 0; y < p.Rect.Dy(); y++ {
		o := y * p.Stride
		switch f.Sample {
		case Uint8:
			row := p.Pix8[o : o+w*ch]
			for i := ch - 1; i < len(row); i += ch {
				if row[i] != 0xff {
					return false
				}
			}
		case Uint16:
			row := p.Pix16[o : o+w*ch]
			for i := ch - 1; i < len(row); i += ch {
				if row[i] != 0xffff {
					return false
				}
			}
		case Float16:
			row := p.Pix16[o : o+w*ch]
			for i := ch - 1; i < len(row); i += ch {
				if halfToFloat32(row[i]) < 1 {
					return false
				}
			}
		default:
			row := p.PixF[o : o+w*ch]
			for i := ch - 1; i < len(row); i += ch {
				if row[i] < 1 {
					return false
				}
			}
		}
	}
	return true
}

// halfToFloat32 converts IEEE 754 half-precision bits to float32.
func halfToFloat32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32(h>>10) & 0x1f
	man := uint32(h) & 0x3ff
	switch {
	case exp == 0:
		if man == 0 {
			return math.Float32frombits(sign)
		}
		e := uint32(127 - 15 + 1)
		for man&0x400 == 0 {
			man <<= 1
			e--
		}
		man &= 0x3ff
		return math.Float32frombits(sign | e<<23 | man<<13)
	case exp == 0x1f:
		return math.Float32frombits(sign | 0x7f800000 | man<<13)
	}
	return math.Float32frombits(sign | (exp+127-15)<<23 | man<<13)
}

// float32ToHalf converts to half precision, rounding to nearest even.
func float32ToHalf(f float32) uint16 {
	b := math.Float32bits(f)
	sign := uint16(b>>16) & 0x8000
	exp := int32(b>>23&0xff) - 127 + 15
	man := b & 0x7fffff
	switch {
	case b&0x7fffffff > 0x7f800000: // NaN
		return sign | 0x7e00
	case exp >= 0x1f: // overflow and infinity
		return sign | 0x7c00
	case exp <= 0:
		if exp < -10 {
			return sign
		}
		man |= 0x800000
		shift := uint32(14 - exp)
		h := man >> shift
		rem := man & (1<<shift - 1)
		half := uint32(1) << (shift - 1)
		if rem > half || (rem == half && h&1 == 1) {
			h++
		}
		return sign | uint16(h)
	}
	h := uint32(exp)<<10 | man>>13
	rem := man & 0x1fff
	if rem > 0x1000 || (rem == 0x1000 && h&1 == 1) {
		h++
	}
	return sign | uint16(h)
}
