package oneimage

import (
	"image"
	"image/color"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneimage/internal/par"
)

// FromImage returns img as a Pixmap. The common standard-library types are
// recognised without going through At: image.Gray, image.NRGBA, image.RGBA and
// image.CMYK share their samples with the result (so writing to the result
// writes to img), image.Gray16, image.NRGBA64, image.RGBA64, image.YCbCr and
// image.Paletted are converted in one pass. Any other image is read through At
// into 16-bit NRGBA. A *Pixmap is returned as is, and a *Image gives
// its first frame.
//
// A nil image returns nil.
func FromImage(img image.Image) *Pixmap {
	switch m := img.(type) {
	case nil:
		return nil
	case *Pixmap:
		return m
	case *Image:
		if len(m.Frames) == 0 {
			return nil
		}
		return FromImage(m.Frames[0].Image)
	case *image.Gray:
		return &Pixmap{Rect: m.Rect, Format: Gray8, Stride: m.Stride, Pix8: m.Pix}
	case *image.NRGBA:
		return &Pixmap{Rect: m.Rect, Format: NRGBA8, Stride: m.Stride, Pix8: m.Pix}
	case *image.RGBA:
		return &Pixmap{Rect: m.Rect, Format: RGBA8, Stride: m.Stride, Pix8: m.Pix}
	case *image.CMYK:
		return &Pixmap{Rect: m.Rect, Format: CMYK8, Stride: m.Stride, Pix8: m.Pix}
	case *image.Gray16:
		return be16Pixmap(m.Rect, Gray16, m.Pix, m.Stride)
	case *image.NRGBA64:
		return be16Pixmap(m.Rect, NRGBA16, m.Pix, m.Stride)
	case *image.RGBA64:
		return be16Pixmap(m.Rect, RGBA16, m.Pix, m.Stride)
	case *image.YCbCr:
		return fromYCbCr(m)
	case *image.Paletted:
		return fromPaletted(m)
	}
	return fromGeneric(img)
}

// be16Pixmap copies big-endian 16-bit samples (the standard library's layout)
// into a native-order Pixmap.
func be16Pixmap(r image.Rectangle, f PixelFormat, pix []uint8, stride int) *Pixmap {
	p := NewPixmap(r, f)
	w := r.Dx() * f.Channels()
	for y := 0; y < r.Dy(); y++ {
		src := pix[y*stride : y*stride+2*w]
		dst := p.Pix16[y*p.Stride : y*p.Stride+w]
		for i := range dst {
			dst[i] = uint16(src[2*i])<<8 | uint16(src[2*i+1])
		}
	}
	return p
}

func fromYCbCr(m *image.YCbCr) *Pixmap {
	r := m.Rect
	p := NewPixmap(r, RGB8)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := p.Row8(y)
		for x := r.Min.X; x < r.Max.X; x++ {
			yi, ci := m.YOffset(x, y), m.COffset(x, y)
			cr, cg, cb := color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
			o := (x - r.Min.X) * 3
			row[o], row[o+1], row[o+2] = cr, cg, cb
		}
	}
	return p
}

func fromPaletted(m *image.Paletted) *Pixmap {
	r := m.Rect
	var pal [256]color.NRGBA
	opaque := true
	for i, c := range m.Palette {
		if i >= 256 {
			break
		}
		n := color.NRGBAModel.Convert(c).(color.NRGBA)
		pal[i] = n
		if n.A != 0xff {
			opaque = false
		}
	}
	f := NRGBA8
	if opaque {
		f = RGB8
	}
	p := NewPixmap(r, f)
	ch := f.Channels()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := m.Pix[(y-r.Min.Y)*m.Stride : (y-r.Min.Y)*m.Stride+r.Dx()]
		row := p.Row8(y)
		for x, idx := range src {
			c := pal[idx]
			o := x * ch
			row[o], row[o+1], row[o+2] = c.R, c.G, c.B
			if ch == 4 {
				row[o+3] = c.A
			}
		}
	}
	return p
}

func fromGeneric(img image.Image) *Pixmap {
	r := img.Bounds()
	p := NewPixmap(r, NRGBA16)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := p.Row16(y)
		for x := r.Min.X; x < r.Max.X; x++ {
			c := color.NRGBA64Model.Convert(img.At(x, y)).(color.NRGBA64)
			o := (x - r.Min.X) * 4
			row[o], row[o+1], row[o+2], row[o+3] = c.R, c.G, c.B, c.A
		}
	}
	return p
}

// Convert returns p in format f. The result is a new Pixmap, or p itself when
// the format already matches. Rules:
//
//   - Sample types convert by scaling: 8 to 16 bits is v*257, 16 to 8 bits
//     rounds to nearest, floats are clamped to 0..1 for integer targets.
//   - Gray to RGB repeats the value; RGB to gray uses BT.709 luma of the
//     encoded values (no colour management).
//   - A missing alpha channel is filled opaque; dropping alpha discards it,
//     un-premultiplying first so the colour kept is the straight colour.
//   - Straight to premultiplied multiplies colour by alpha with rounding;
//     premultiplied to straight divides, with transparent pixels becoming
//     (0, 0, 0, 0).
//
// CMYK and Lab sources and targets convert through the default profiles
// ([DefaultProfile]) with relative colorimetric intent and black point
// compensation; within CMYK or within Lab only the sample type and alpha mode
// change. Lab samples other than Float32 hold L/100 and (a+128)/255.
func (p *Pixmap) Convert(f PixelFormat) (*Pixmap, error) {
	if !f.Valid() {
		return nil, &UnsupportedError{Feature: "pixel format " + f.String()}
	}
	if p.Format == f {
		return p, nil
	}
	if (p.Format.Model != Gray && p.Format.Model != RGB) || (f.Model != Gray && f.Model != RGB) {
		return p.convertManaged(f)
	}
	q := NewPixmap(p.Rect, f)
	if p.Format.Sample == Uint8 && f.Sample == Uint8 && p.Format.Alpha != AlphaPremultiplied && f.Alpha != AlphaPremultiplied {
		convertU8(p, q)
		return q, nil
	}
	if p.Format.Sample >= Float16 || f.Sample >= Float16 {
		convertViaFloat(p, q)
		return q, nil
	}
	if p.Format.Sample == Uint8 && f.Sample == Uint8 && p.Format.Model == f.Model && p.Format.HasAlpha() && f.HasAlpha() {
		convertU8AlphaMode(p, q)
		return q, nil
	}
	convertViaU16(p, q)
	return q, nil
}

// alphaTabs holds, for every 8-bit alpha and colour value, the result of the
// 16-bit premultiply and unpremultiply used by convertViaU16 rounded back to
// 8 bits, so the 8-bit path gives the same bytes without a division per
// channel. Index is alpha<<8 | colour.
var alphaTabs struct {
	once       sync.Once
	pre, unpre []uint8
}

func buildAlphaTabs() {
	t := &alphaTabs
	t.pre, t.unpre = make([]uint8, 1<<16), make([]uint8, 1<<16)
	for a := 0; a < 256; a++ {
		a16 := uint32(a) * 257
		for c := 0; c < 256; c++ {
			c16 := uint32(c) * 257
			t.pre[a<<8|c] = uint8((uint32(premul16(c16, a16)) + 128) / 257)
			t.unpre[a<<8|c] = uint8((uint32(unpremul16(c16, a16)) + 128) / 257)
		}
	}
}

// convertU8AlphaMode converts between straight and premultiplied alpha for
// 8-bit gray+alpha and RGBA pixmaps of the same model.
func convertU8AlphaMode(p, q *Pixmap) {
	alphaTabs.once.Do(buildAlphaTabs)
	nc := p.Format.Channels()
	w, h := p.Rect.Dx(), p.Rect.Dy()
	var tab []uint8
	switch {
	case p.Format.Alpha == AlphaPremultiplied && q.Format.Alpha != AlphaPremultiplied:
		tab = alphaTabs.unpre
	case p.Format.Alpha != AlphaPremultiplied && q.Format.Alpha == AlphaPremultiplied:
		tab = alphaTabs.pre
	}
	par.Rows(workersFor(0), h, int64(w)*int64(h)*int64(nc), func(lo, hi int) {
		for y := lo; y < hi; y++ {
			src := p.Pix8[y*p.Stride : y*p.Stride+w*nc]
			dst := q.Pix8[y*q.Stride : y*q.Stride+w*nc]
			// Both tables leave colour unchanged where alpha is 255, so a row
			// without transparency is a plain copy.
			if tab == nil || u8RowOpaque(src, nc) {
				copy(dst, src)
				continue
			}
			if nc == 4 {
				for x := 0; x+4 <= len(src) && x+4 <= len(dst); x += 4 {
					s, d := src[x:x+4:x+4], dst[x:x+4:x+4]
					a := uint(s[3]) << 8
					d[0], d[1], d[2], d[3] = tab[a|uint(s[0])], tab[a|uint(s[1])], tab[a|uint(s[2])], s[3]
				}
				continue
			}
			for x := 0; x+2 <= len(src) && x+2 <= len(dst); x += 2 {
				a := uint(src[x+1]) << 8
				dst[x], dst[x+1] = tab[a|uint(src[x])], src[x+1]
			}
		}
	})
}

// pixmapOpaque8 reports whether an 8-bit pixmap with alpha as its last channel
// has alpha 255 everywhere. It stops at the first transparent row.
func pixmapOpaque8(p *Pixmap) bool {
	nc := p.Format.Channels()
	w, h := p.Rect.Dx(), p.Rect.Dy()
	var bad atomic.Bool
	par.Rows(workersFor(0), h, int64(w)*int64(h), func(lo, hi int) {
		for y := lo; y < hi && !bad.Load(); y++ {
			if !u8RowOpaque(p.Pix8[y*p.Stride:y*p.Stride+w*nc], nc) {
				bad.Store(true)
			}
		}
	})
	return !bad.Load()
}

// u8RowOpaque reports whether every alpha sample (the last of each nc) is 255.
func u8RowOpaque(row []uint8, nc int) bool {
	for i := nc - 1; i < len(row); i += nc {
		if row[i] != 255 {
			return false
		}
	}
	return true
}

// convertU8 handles 8-bit straight-alpha changes of model and alpha only.
func convertU8(p, q *Pixmap) {
	sf, df := p.Format, q.Format
	sc, dc := sf.Channels(), df.Channels()
	w := p.Rect.Dx()
	for y := 0; y < p.Rect.Dy(); y++ {
		src := p.Pix8[y*p.Stride : y*p.Stride+w*sc]
		dst := q.Pix8[y*q.Stride : y*q.Stride+w*dc]
		for x := 0; x < w; x++ {
			s := src[x*sc : x*sc+sc]
			d := dst[x*dc : x*dc+dc]
			var r, g, b uint8
			a := uint8(255)
			if sf.Model == Gray {
				r, g, b = s[0], s[0], s[0]
				if sf.HasAlpha() {
					a = s[1]
				}
			} else {
				r, g, b = s[0], s[1], s[2]
				if sf.HasAlpha() {
					a = s[3]
				}
			}
			if df.Model == Gray {
				if sf.Model == Gray {
					d[0] = r
				} else {
					d[0] = uint8((uint32(lumaU16(uint16(r)*257, uint16(g)*257, uint16(b)*257)) + 128) / 257)
				}
				if df.HasAlpha() {
					d[1] = a
				}
			} else {
				d[0], d[1], d[2] = r, g, b
				if df.HasAlpha() {
					d[3] = a
				}
			}
		}
	}
}

func premul16(c, a uint32) uint16 { return uint16((c*a + 32767) / 65535) }

func unpremul16(c, a uint32) uint16 {
	if a == 0 {
		return 0
	}
	v := (c*65535 + a/2) / a
	if v > 65535 {
		v = 65535
	}
	return uint16(v)
}

func convertViaU16(p, q *Pixmap) {
	sf, df := p.Format, q.Format
	sc, dc := sf.Channels(), df.Channels()
	w := p.Rect.Dx()
	for y := 0; y < p.Rect.Dy(); y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := p.rgba16(y*p.Stride + x*sc)
			if sf.Alpha == AlphaPremultiplied && df.Alpha != AlphaPremultiplied {
				r, g, b = unpremul16(uint32(r), uint32(a)), unpremul16(uint32(g), uint32(a)), unpremul16(uint32(b), uint32(a))
			} else if sf.Alpha != AlphaPremultiplied && df.Alpha == AlphaPremultiplied {
				r, g, b = premul16(uint32(r), uint32(a)), premul16(uint32(g), uint32(a)), premul16(uint32(b), uint32(a))
			}
			var v [4]uint16
			n := 3
			v[0], v[1], v[2] = r, g, b
			if df.Model == Gray {
				if sf.Model != Gray {
					v[0] = lumaU16(r, g, b)
				}
				n = 1
			}
			if df.HasAlpha() {
				v[n] = a
			}
			o := y*q.Stride + x*dc
			for i := 0; i < dc; i++ {
				if df.Sample == Uint8 {
					q.Pix8[o+i] = uint8((uint32(v[i]) + 128) / 257)
				} else {
					q.Pix16[o+i] = v[i]
				}
			}
		}
	}
}

// readF reads the sample at offset o as a float in its nominal 0..1 range.
func (p *Pixmap) readF(o int) float32 {
	switch p.Format.Sample {
	case Uint8:
		return float32(p.Pix8[o]) / 255
	case Uint16:
		return float32(p.Pix16[o]) / 65535
	case Float16:
		return halfToFloat32(p.Pix16[o])
	}
	return p.PixF[o]
}

func (p *Pixmap) writeF(o int, v float32) {
	switch p.Format.Sample {
	case Uint8:
		p.Pix8[o] = uint8(float64(clamp01(v))*255 + 0.5)
	case Uint16:
		p.Pix16[o] = uint16(float64(clamp01(v))*65535 + 0.5)
	case Float16:
		p.Pix16[o] = float32ToHalf(v)
	default:
		p.PixF[o] = v
	}
}

func clamp01(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func convertViaFloat(p, q *Pixmap) {
	sf, df := p.Format, q.Format
	sc, dc := sf.Channels(), df.Channels()
	w := p.Rect.Dx()
	for y := 0; y < p.Rect.Dy(); y++ {
		for x := 0; x < w; x++ {
			so := y*p.Stride + x*sc
			var r, g, b float32
			a := float32(1)
			r = p.readF(so)
			if sf.Model == Gray {
				g, b = r, r
				if sf.HasAlpha() {
					a = p.readF(so + 1)
				}
			} else {
				g, b = p.readF(so+1), p.readF(so+2)
				if sf.HasAlpha() {
					a = p.readF(so + 3)
				}
			}
			if sf.Alpha == AlphaPremultiplied && df.Alpha != AlphaPremultiplied {
				if a > 0 {
					r, g, b = r/a, g/a, b/a
				} else {
					r, g, b = 0, 0, 0
				}
			} else if sf.Alpha != AlphaPremultiplied && df.Alpha == AlphaPremultiplied {
				r, g, b = r*a, g*a, b*a
			}
			do := y*q.Stride + x*dc
			if df.Model == Gray {
				if sf.Model != Gray {
					r = 0.2126*r + 0.7152*g + 0.0722*b
				}
				q.writeF(do, r)
				if df.HasAlpha() {
					q.writeF(do+1, a)
				}
			} else {
				q.writeF(do, r)
				q.writeF(do+1, g)
				q.writeF(do+2, b)
				if df.HasAlpha() {
					q.writeF(do+3, a)
				}
			}
		}
	}
}

// StdImage returns p as the closest standard-library image type. 8-bit Gray,
// NRGBA and premultiplied RGBA share their samples with p (image.Gray,
// image.NRGBA, image.RGBA), as does 8-bit CMYK (image.CMYK); RGB8 is widened to
// image.NRGBA; 16-bit formats are copied into image.Gray16, image.NRGBA64 or
// image.RGBA64; every other format goes through image.NRGBA64.
func (p *Pixmap) StdImage() image.Image {
	f := p.Format
	switch {
	case f == Gray8:
		return &image.Gray{Pix: p.Pix8, Stride: p.Stride, Rect: p.Rect}
	case f == NRGBA8:
		return &image.NRGBA{Pix: p.Pix8, Stride: p.Stride, Rect: p.Rect}
	case f == RGBA8:
		return &image.RGBA{Pix: p.Pix8, Stride: p.Stride, Rect: p.Rect}
	case f == CMYK8:
		return &image.CMYK{Pix: p.Pix8, Stride: p.Stride, Rect: p.Rect}
	case f == RGB8:
		q, _ := p.Convert(NRGBA8)
		return &image.NRGBA{Pix: q.Pix8, Stride: q.Stride, Rect: q.Rect}
	case f == Gray16:
		out := image.NewGray16(p.Rect)
		for y := 0; y < p.Rect.Dy(); y++ {
			for x := 0; x < p.Rect.Dx(); x++ {
				v := p.Pix16[y*p.Stride+x]
				o := y*out.Stride + 2*x
				out.Pix[o], out.Pix[o+1] = uint8(v>>8), uint8(v)
			}
		}
		return out
	case f == RGBA16:
		out := image.NewRGBA64(p.Rect)
		p.copyBE(out.Pix, out.Stride)
		return out
	}
	q, err := p.Convert(NRGBA16)
	if err != nil {
		return image.NewNRGBA64(p.Rect)
	}
	out := image.NewNRGBA64(p.Rect)
	q.copyBE(out.Pix, out.Stride)
	return out
}

// copyBE writes a four-channel Uint16 pixmap as big-endian bytes.
func (p *Pixmap) copyBE(pix []uint8, stride int) {
	w := p.Rect.Dx() * 4
	for y := 0; y < p.Rect.Dy(); y++ {
		src := p.Pix16[y*p.Stride : y*p.Stride+w]
		out := pix[y*stride : y*stride+2*w]
		for i, v := range src {
			out[2*i], out[2*i+1] = uint8(v>>8), uint8(v)
		}
	}
}

// pixSharesSamples reports whether two 8-bit pixmaps are views of the same
// first sample.
func pixSharesSamples(a, b *Pixmap) bool {
	return len(a.Pix8) > 0 && len(b.Pix8) > 0 && &a.Pix8[0] == &b.Pix8[0]
}
