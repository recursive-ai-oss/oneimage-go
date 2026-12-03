package oneimage

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"

	"recursiveai.org/go/oneimage/internal/par"
)

type opSample interface{ uint8 | uint16 | float32 }

// geomPixel returns a 1x1 pixmap of format f holding colour c: straight
// 8-bit channels as given, gray as the Rec. 709 luma of the stored values,
// and for a format without alpha only the colour (the alpha is dropped).
func geomPixel(f PixelFormat, c color.Color) (*Pixmap, error) {
	r8, g8, b8, a8 := opNRGBA(c)
	r, g, b, a := float64(r8)/255, float64(g8)/255, float64(b8)/255, float64(a8)/255
	if !f.HasAlpha() {
		a = 1
	}
	var v [4]float64
	switch f.Model {
	case Gray:
		v[0] = 0.2126*r + 0.7152*g + 0.0722*b
	case RGB:
		v[0], v[1], v[2] = r, g, b
	case CMYK:
		// Naive device conversion: no ink where the colour is white.
		k := 1 - math.Max(r, math.Max(g, b))
		if k < 1 {
			v[0], v[1], v[2] = (1-r-k)/(1-k), (1-g-k)/(1-k), (1-b-k)/(1-k)
		}
		v[3] = k
	default:
		return nil, &UnsupportedError{Feature: "a background colour for " + f.String()}
	}
	cc := f.Model.colorChannels()
	if f.Alpha == AlphaPremultiplied {
		for i := 0; i < cc; i++ {
			v[i] *= a
		}
	}
	p := NewPixmap(image.Rect(0, 0, 1, 1), f)
	for i := 0; i < cc; i++ {
		geomStore(p, i, v[i])
	}
	if f.HasAlpha() {
		geomStore(p, cc, a)
	}
	return p, nil
}

func geomStore(p *Pixmap, i int, v float64) {
	switch p.Format.Sample {
	case Uint8:
		p.Pix8[i] = uint8(math.Floor(v*255 + 0.5))
	case Uint16:
		p.Pix16[i] = uint16(math.Floor(v*65535 + 0.5))
	case Float16:
		p.Pix16[i] = float32ToHalf(float32(v))
	default:
		p.PixF[i] = float32(v)
	}
}

// geomCropPixmap copies the rectangle r (relative to the pixmap's origin).
func geomCropPixmap(p *Pixmap, r image.Rectangle) *Pixmap {
	sub := p.SubImage(r.Add(p.Rect.Min)).(*Pixmap).Clone()
	sub.Rect = sub.Rect.Sub(sub.Rect.Min)
	return sub
}

// geomFillCanvas returns a w x h pixmap of format f filled with colour c.
func geomFillCanvas(f PixelFormat, w, h int, c color.Color) (*Pixmap, error) {
	px, err := geomPixel(f, c)
	if err != nil {
		return nil, err
	}
	out := NewPixmap(image.Rect(0, 0, w, h), f)
	switch {
	case out.Pix8 != nil:
		geomFillSlice(out.Pix8, px.Pix8)
	case out.Pix16 != nil:
		geomFillSlice(out.Pix16, px.Pix16)
	default:
		geomFillSlice(out.PixF, px.PixF)
	}
	return out, nil
}

// geomFillSlice repeats pat across dst by doubling copies.
func geomFillSlice[T opSample](dst, pat []T) {
	allZero := true
	for _, v := range pat {
		if v != 0 {
			allZero = false
		}
	}
	if allZero || len(dst) == 0 {
		return
	}
	n := copy(dst, pat)
	for n < len(dst) {
		n += copy(dst[n:], dst[:n])
	}
}

// geomPlace puts s at (ox, oy) on a cw x ch canvas of the background colour,
// cutting off what lies outside.
func geomPlace(s *Pixmap, cw, ch, ox, oy int, c *opConfig) (*Pixmap, error) {
	out, err := geomFillCanvas(s.Format, cw, ch, c.background)
	if err != nil {
		return nil, err
	}
	geomBlit(out, ox, oy, s)
	return out, nil
}

// geomBlit copies src into dst at (x, y) relative to dst's origin, clipped.
// Both have the same format.
func geomBlit(dst *Pixmap, x, y int, src *Pixmap) {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	x0, y0 := max(x, 0), max(y, 0)
	x1, y1 := min(x+sw, dst.Rect.Dx()), min(y+sh, dst.Rect.Dy())
	if x1 <= x0 || y1 <= y0 {
		return
	}
	ch := dst.Format.Channels()
	n := (x1 - x0) * ch
	for yy := y0; yy < y1; yy++ {
		so := (yy-y)*src.Stride + (x0-x)*ch
		do := yy*dst.Stride + x0*ch
		switch {
		case dst.Pix8 != nil:
			copy(dst.Pix8[do:do+n], src.Pix8[so:so+n])
		case dst.Pix16 != nil:
			copy(dst.Pix16[do:do+n], src.Pix16[so:so+n])
		default:
			copy(dst.PixF[do:do+n], src.PixF[so:so+n])
		}
	}
}

// ---- crop ----

type cropOp struct {
	r image.Rectangle
}

// Crop returns the operation that keeps the rectangle r of every frame, in
// pixel coordinates from the top-left corner. An empty rectangle or one not
// wholly inside the image is an [ErrOperation]; a rectangle that is the whole
// image is the identity. The result's bounds start at (0, 0).
func Crop(r image.Rectangle) Op { return &cropOp{r: r} }

func (o *cropOp) Name() string { return "crop" }
func (o *cropOp) Params() []Param {
	return []Param{{"x", o.r.Min.X}, {"y", o.r.Min.Y}, {"width", o.r.Dx()}, {"height", o.r.Dy()}}
}

func (o *cropOp) Apply(img *Image) (*Image, error) {
	b := img.Bounds()
	r := o.r
	if r.Empty() || r.Min.X < 0 || r.Min.Y < 0 || r.Max.X > b.Dx() || r.Max.Y > b.Dy() {
		return nil, fmt.Errorf("%w: crop rectangle %v is not inside the %dx%d image", ErrOperation, r, b.Dx(), b.Dy())
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		if r.Min == (image.Point{}) && r.Dx() == p.Rect.Dx() && r.Dy() == p.Rect.Dy() && p.Rect.Min == (image.Point{}) {
			return p, nil
		}
		return geomCropPixmap(p, r), nil
	})
}

// ---- pad ----

type padOp struct {
	l, t, r, b int
	cfg        *opConfig
}

// Pad returns the operation that adds the given number of pixels on each
// side. The new area follows the edge mode ([WithEdge], default
// [EdgeConstant], which fills with [WithBackground]); clamp, mirror and wrap
// may reach further than the image is wide, repeating as needed. A negative
// amount is an [ErrOperation]; all zero is the identity.
func Pad(left, top, right, bottom int, opts ...OpOption) Op {
	return &padOp{l: left, t: top, r: right, b: bottom, cfg: newOpConfig(opts)}
}

func (o *padOp) Name() string { return "pad" }
func (o *padOp) Params() []Param {
	return []Param{{"left", o.l}, {"top", o.t}, {"right", o.r}, {"bottom", o.b},
		{"mode", o.cfg.edge.String()}, {"background", o.cfg.backgroundParam()}}
}

func geomEdgeIndex(i, n int, e Edge) int {
	switch e {
	case EdgeClamp:
		return min(max(i, 0), n-1)
	case EdgeMirror:
		m := ((i % (2 * n)) + 2*n) % (2 * n)
		if m < n {
			return m
		}
		return 2*n - 1 - m
	case EdgeWrap:
		return ((i % n) + n) % n
	}
	if i < 0 || i >= n {
		return -1
	}
	return i
}

func (o *padOp) Apply(img *Image) (*Image, error) {
	if o.l < 0 || o.t < 0 || o.r < 0 || o.b < 0 {
		return nil, fmt.Errorf("%w: negative padding", ErrOperation)
	}
	if o.l|o.t|o.r|o.b == 0 {
		return img, nil
	}
	if int(o.cfg.edge) >= len(edgeNames) {
		return nil, fmt.Errorf("%w: unknown edge mode %v", ErrOperation, o.cfg.edge)
	}
	w, h := img.Width(), img.Height()
	nw, nh := int64(w)+int64(o.l)+int64(o.r), int64(h)+int64(o.t)+int64(o.b)
	if nw > math.MaxInt32 || nh > math.MaxInt32 {
		return nil, &LimitError{Format: "pad", Limit: "dimension", Value: max(nw, nh), Max: math.MaxInt32}
	}
	if err := o.cfg.checkOutput("pad", len(img.Frames), int(nw), int(nh)); err != nil {
		return nil, err
	}
	e := o.cfg.edge
	xi := make([]int, nw)
	for i := range xi {
		xi[i] = geomEdgeIndex(i-o.l, w, e)
	}
	yi := make([]int, nh)
	for i := range yi {
		yi[i] = geomEdgeIndex(i-o.t, h, e)
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		var out *Pixmap
		if e == EdgeConstant {
			c, err := geomFillCanvas(p.Format, int(nw), int(nh), o.cfg.background)
			if err != nil {
				return nil, err
			}
			out = c
		} else {
			out = NewPixmap(image.Rect(0, 0, int(nw), int(nh)), p.Format)
		}
		ch := p.Format.Channels()
		switch {
		case p.Pix8 != nil:
			geomPadRows(out.Pix8, p.Pix8, out.Stride, p.Stride, ch, xi, yi)
		case p.Pix16 != nil:
			geomPadRows(out.Pix16, p.Pix16, out.Stride, p.Stride, ch, xi, yi)
		default:
			geomPadRows(out.PixF, p.PixF, out.Stride, p.Stride, ch, xi, yi)
		}
		return out, nil
	})
}

func geomPadRows[T opSample](dst, src []T, ds, ss, ch int, xi, yi []int) {
	for y, sy := range yi {
		if sy < 0 {
			continue
		}
		d := dst[y*ds : y*ds+len(xi)*ch]
		s := src[sy*ss:]
		// Runs of consecutive source columns copy in one piece.
		for x := 0; x < len(xi); {
			sx := xi[x]
			if sx < 0 {
				x++
				continue
			}
			n := 1
			for x+n < len(xi) && xi[x+n] == sx+n {
				n++
			}
			copy(d[x*ch:(x+n)*ch], s[sx*ch:(sx+n)*ch])
			x += n
		}
	}
}

// ---- flip, orient, 90-degree rotation ----

type flipOp struct{ axis Axis }

// Flip returns the operation that mirrors every frame left to right
// ([FlipHorizontal]) or top to bottom ([FlipVertical]). It moves pixels
// exactly.
func Flip(axis Axis) Op { return &flipOp{axis} }

func (o *flipOp) Name() string    { return "flip" }
func (o *flipOp) Params() []Param { return []Param{{"axis", o.axis.String()}} }
func (o *flipOp) Apply(img *Image) (*Image, error) {
	ori := 2
	if o.axis == FlipVertical {
		ori = 4
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) { return geomPermute(p, ori), nil })
}

type orientOp struct{ o int }

// Reorient returns the operation that turns pixels stored with Exif
// orientation o (1 to 8, see [Orient]) upright. Orientation 1 is the
// identity; any other value than 1 to 8 is an [ErrOperation]. It does not
// read or change metadata; see [AutoOrient].
func Reorient(o int) Op { return &orientOp{o} }

func (o *orientOp) Name() string    { return "orient" }
func (o *orientOp) Params() []Param { return []Param{{"orientation", o.o}} }
func (o *orientOp) Apply(img *Image) (*Image, error) {
	if o.o < 1 || o.o > 8 {
		return nil, fmt.Errorf("%w: orientation %d is not 1 to 8", ErrOperation, o.o)
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) { return geomPermute(p, o.o), nil })
}

type autoOrientOp struct{}

// AutoOrient returns the operation that turns the image upright by the
// orientation its Exif block records (1 when it has none or cannot be read),
// then rewrites that tag to 1 in the result's Exif block, so applying it
// again changes nothing. Every frame is turned.
func AutoOrient() Op { return autoOrientOp{} }

func (autoOrientOp) Name() string    { return "auto_orient" }
func (autoOrientOp) Params() []Param { return nil }
func (autoOrientOp) Apply(img *Image) (*Image, error) {
	o := img.Metadata.EffectiveOrientation()
	if o == 1 {
		return img, nil
	}
	out, err := opMapFrames(img, func(p *Pixmap) (*Pixmap, error) { return geomPermute(p, o), nil })
	if err != nil {
		return nil, err
	}
	if out != img {
		out.Metadata.Exif = geomSetExifOrientation(img.Metadata.Exif, 1)
		out.Metadata.Orientation = 1
	}
	return out, nil
}

// geomSetExifOrientation returns a copy of the Exif block with the
// orientation tag of the first IFD set to v; the block is returned unchanged
// when it holds no such tag.
func geomSetExifOrientation(ex []byte, v int) []byte {
	out := append([]byte(nil), ex...)
	if len(out) < 8 {
		return out
	}
	big := out[0] == 'M'
	u16 := func(b []byte) int {
		if big {
			return int(b[0])<<8 | int(b[1])
		}
		return int(b[0]) | int(b[1])<<8
	}
	u32 := func(b []byte) int {
		if big {
			return int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
		}
		return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 | int(b[3])<<24
	}
	off := u32(out[4:])
	if off < 8 || off > len(out)-2 {
		return out
	}
	n := u16(out[off:])
	off += 2
	for i := 0; i < n && off+12 <= len(out); i++ {
		e := out[off : off+12]
		off += 12
		if u16(e) != 0x0112 || u16(e[2:]) != 3 {
			continue
		}
		if big {
			e[8], e[9] = byte(v>>8), byte(v)
		} else {
			e[8], e[9] = byte(v), byte(v>>8)
		}
		break
	}
	return out
}

// geomPermute applies one of the eight Exif orientations (see [Orient]);
// orientation 1 returns p itself.
func geomPermute(p *Pixmap, o int) *Pixmap {
	if o == 1 {
		return p
	}
	w, h := p.Rect.Dx(), p.Rect.Dy()
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	q := NewPixmap(image.Rect(0, 0, ow, oh), p.Format)
	ch := p.Format.Channels()
	s := p.Stride
	// The source offset of output pixel (x, y) is s0 + x*xs + y*ys in samples.
	var s0, xs, ys int
	switch o {
	case 2:
		s0, xs, ys = (w-1)*ch, -ch, s
	case 3:
		s0, xs, ys = (h-1)*s+(w-1)*ch, -ch, -s
	case 4:
		s0, xs, ys = (h-1)*s, ch, -s
	case 5:
		s0, xs, ys = 0, s, ch
	case 6:
		s0, xs, ys = (h-1)*s, -s, ch
	case 7:
		s0, xs, ys = (h-1)*s+(w-1)*ch, -s, -ch
	default:
		s0, xs, ys = (w-1)*ch, s, -ch
	}
	switch {
	case p.Pix8 != nil:
		geomPermuteRows(q.Pix8, p.Pix8, q.Stride, ow, oh, ch, s0, xs, ys)
	case p.Pix16 != nil:
		geomPermuteRows(q.Pix16, p.Pix16, q.Stride, ow, oh, ch, s0, xs, ys)
	default:
		geomPermuteRows(q.PixF, p.PixF, q.Stride, ow, oh, ch, s0, xs, ys)
	}
	return q
}

// geomPermuteRows fills dst in bands of tile rows on several goroutines;
// each band writes only its own rows, so the result does not depend on the
// count.
func geomPermuteRows[T opSample](dst, src []T, ds, ow, oh, ch, s0, xs, ys int) {
	const tile = 32
	bands := (oh + tile - 1) / tile
	par.Rows(workersFor(0), bands, int64(ow)*int64(oh)*int64(ch), func(lo, hi int) {
		geomPermuteBand(dst, src, ds, ow, min(hi*tile, oh), lo*tile, ch, s0, xs, ys)
	})
}

// geomPermute4 moves whole 4-byte pixels with one load and one store each.
func geomPermute4(dst, src []uint8, ds, ow, oh, y0, s0, xs, ys int) {
	const tile = 32
	// Flips read along rows, so they need no blocking; blocking them makes
	// every row start map to the same cache sets when the width is a power
	// of two.
	tw := tile
	if xs == 4 || xs == -4 {
		tw = ow
	}
	for ty := y0; ty < oh; ty += tile {
		for tx := 0; tx < ow; tx += tw {
			ye, xe := min(ty+tile, oh), min(tx+tw, ow)
			for y := ty; y < ye; y++ {
				d := dst[y*ds : y*ds+ow*4]
				so := s0 + y*ys + tx*xs
				for x := tx; x < xe; x++ {
					*(*[4]byte)(d[x*4:]) = *(*[4]byte)(src[so:])
					so += xs
				}
			}
		}
	}
}

// geomTransposeTile is the side, in pixels, of the blocks geomTranspose4 works
// in. Source rows a whole image width apart land on the same cache sets when
// the width is a power of two, so the block is kept small enough for its rows
// to stay resident while its columns are read.
const geomTransposeTile = 64

// geomTranspose4 is geomPermute4 for the orientations that swap rows and
// columns (a quarter turn, a transpose). It moves 2x2 pixel blocks: two
// 8-byte loads of side-by-side pixels become two 8-byte stores of the
// transposed pairs, half the memory operations of one pixel at a time.
func geomTranspose4(dst, src []uint8, ds, ow, oh, y0, s0, xs, ys int) {
	const tile = geomTransposeTile
	const lo = 0x00000000ffffffff
	le := binary.LittleEndian
	for ty := y0; ty < oh; ty += tile {
		ye := min(ty+tile, oh)
		for tx := 0; tx < ow; tx += tile {
			xe := min(tx+tile, ow)
			y := ty
			for ; y+1 < ye; y += 2 {
				// A load at a pair's lowest address holds both pixels of
				// two output rows; which row is the low half depends on the
				// direction the source columns run.
				pb := s0 + y*ys
				dLo, dHi := dst[y*ds:], dst[(y+1)*ds:]
				if ys < 0 {
					pb += ys
					dLo, dHi = dHi, dLo
				}
				x := tx
				for ; x+1 < xe; x += 2 {
					so := pb + x*xs
					a, b := le.Uint64(src[so:]), le.Uint64(src[so+xs:])
					le.PutUint64(dLo[x*4:], a&lo|b<<32)
					le.PutUint64(dHi[x*4:], a>>32|b&^lo)
				}
				for ; x < xe; x++ {
					so := s0 + y*ys + x*xs
					*(*[4]byte)(dst[y*ds+x*4:]) = *(*[4]byte)(src[so:])
					so += ys
					*(*[4]byte)(dst[(y+1)*ds+x*4:]) = *(*[4]byte)(src[so:])
				}
			}
			for ; y < ye; y++ {
				so := s0 + y*ys + tx*xs
				for x := tx; x < xe; x++ {
					*(*[4]byte)(dst[y*ds+x*4:]) = *(*[4]byte)(src[so:])
					so += xs
				}
			}
		}
	}
}

func geomPermuteBand[T opSample](dst, src []T, ds, ow, oh, y0, ch, s0, xs, ys int) {
	if ch == 4 {
		if d, ok := any(dst).([]uint8); ok {
			if s, ok := any(src).([]uint8); ok {
				if (ys == 4 || ys == -4) && xs != 4 && xs != -4 {
					geomTranspose4(d, s, ds, ow, oh, y0, s0, xs, ys)
				} else {
					geomPermute4(d, s, ds, ow, oh, y0, s0, xs, ys)
				}
				return
			}
		}
	}
	const tile = 32 // cache blocking: rotations read with a large stride
	if xs == ch && ys < 0 && ds == ow*ch && -ys >= ow*ch {
		// Vertical flip: whole rows are copied.
		for y := y0; y < oh; y++ {
			so := s0 + y*ys
			copy(dst[y*ds:y*ds+ow*ch], src[so:so+ow*ch])
		}
		return
	}
	for ty := y0; ty < oh; ty += tile {
		for tx := 0; tx < ow; tx += tile {
			ye, xe := min(ty+tile, oh), min(tx+tile, ow)
			for y := ty; y < ye; y++ {
				d := dst[y*ds : y*ds+ow*ch]
				so := s0 + y*ys + tx*xs
				switch ch {
				case 4:
					for x := tx; x < xe; x++ {
						q := src[so : so+4 : so+4]
						dd := d[x*4 : x*4+4 : x*4+4]
						dd[0], dd[1], dd[2], dd[3] = q[0], q[1], q[2], q[3]
						so += xs
					}
				case 3:
					for x := tx; x < xe; x++ {
						q := src[so : so+3 : so+3]
						dd := d[x*3 : x*3+3 : x*3+3]
						dd[0], dd[1], dd[2] = q[0], q[1], q[2]
						so += xs
					}
				case 1:
					for x := tx; x < xe; x++ {
						d[x] = src[so]
						so += xs
					}
				default:
					for x := tx; x < xe; x++ {
						copy(d[x*ch:x*ch+ch], src[so:so+ch])
						so += xs
					}
				}
			}
		}
	}
}

// ---- trim and entropy crop ----

type trimOp struct {
	threshold int
	bg        color.Color
	hasBG     bool
}

// Trim returns the operation that cuts away the border of pixels close to
// the background: it keeps the smallest rectangle holding every pixel whose
// channel (alpha included, 8-bit scale) differs from the background by more
// than threshold. The background is the top-left pixel of the first frame
// unless [WithBackground] gives one. Pixels fully transparent on both sides
// always match. When nothing differs, the result is the 1x1 top-left pixel.
// A negative threshold counts as 0. All frames are cut to the rectangle found
// on the first.
func Trim(threshold int, opts ...OpOption) Op {
	c := newOpConfig(opts)
	return &trimOp{threshold: threshold, bg: c.background, hasBG: c.background != nil}
}

func (o *trimOp) Name() string { return "trim" }
func (o *trimOp) Params() []Param {
	r, g, b, a := opNRGBA(o.bg)
	var bg any
	if o.hasBG {
		bg = []int{int(r), int(g), int(b), int(a)}
	}
	return []Param{{"threshold", o.threshold}, {"background", bg}}
}

func (o *trimOp) Apply(img *Image) (*Image, error) {
	if img == nil || len(img.Frames) == 0 {
		return nil, fmt.Errorf("%w: image without frames", ErrOperation)
	}
	first, err := geomRGBA8(FromImage(img.Frames[0].Image))
	if err != nil {
		return nil, err
	}
	w, h := first.Rect.Dx(), first.Rect.Dy()
	var bg [4]int
	if o.hasBG {
		r, g, b, a := opNRGBA(o.bg)
		bg = [4]int{int(r), int(g), int(b), int(a)}
	} else {
		px := first.Pix8[0:4]
		bg = [4]int{int(px[0]), int(px[1]), int(px[2]), int(px[3])}
	}
	th := max(o.threshold, 0)
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		row := first.Pix8[y*first.Stride : y*first.Stride+w*4]
		for x := 0; x < w; x++ {
			q := row[x*4 : x*4+4 : x*4+4]
			if q[3] == 0 && bg[3] == 0 {
				continue
			}
			far := false
			for c := 0; c < 4; c++ {
				d := int(q[c]) - bg[c]
				if d < 0 {
					d = -d
				}
				if d > th {
					far = true
				}
			}
			if far {
				minX, maxX = min(minX, x), max(maxX, x)
				minY, maxY = min(minY, y), max(maxY, y)
			}
		}
	}
	if maxX < 0 {
		return Crop(image.Rect(0, 0, 1, 1)).Apply(img)
	}
	return Crop(image.Rect(minX, minY, maxX+1, maxY+1)).Apply(img)
}

// geomRGBA8 returns p as straight 8-bit RGBA with origin at (0, 0) and
// a tight or strided layout; gray expands to equal channels.
func geomRGBA8(p *Pixmap) (*Pixmap, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: image without pixels", ErrOperation)
	}
	q, err := p.Convert(NRGBA8)
	if err != nil {
		return nil, err
	}
	return q, nil
}

type entropyCropOp struct{ threshold float64 }

// EntropyCrop returns the operation that cuts the image to the area with
// detail: a Sobel edge detection per channel on the 8-bit values (edges
// replicated), reduced to Rec. 709 luma and rounded to 8 bits; every pixel
// at or above threshold*255 counts as detail, and the smallest rectangle
// holding them is kept. An image without any detail is returned unchanged.
// The rectangle is found on the first frame and applied to all.
func EntropyCrop(threshold float64) Op { return &entropyCropOp{threshold} }

func (o *entropyCropOp) Name() string    { return "entropy_crop" }
func (o *entropyCropOp) Params() []Param { return []Param{{"threshold", o.threshold}} }

func (o *entropyCropOp) Apply(img *Image) (*Image, error) {
	if !opFinite(o.threshold) {
		return nil, fmt.Errorf("%w: entropy_crop threshold is not finite", ErrOperation)
	}
	first, err := geomRGBA8(FromImage(img.Frames[0].Image))
	if err != nil {
		return nil, err
	}
	w, h := first.Rect.Dx(), first.Rect.Dy()
	at := func(x, y, c int) float64 {
		x = min(max(x, 0), w-1)
		y = min(max(y, 0), h-1)
		return float64(first.Pix8[y*first.Stride+x*4+c])
	}
	th := o.threshold * 255
	minX, minY, maxX, maxY := w, h, -1, -1
	coef := [3]float64{0.2126, 0.7152, 0.0722}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var l float64
			for c := 0; c < 3; c++ {
				gx := (at(x+1, y-1, c) + 2*at(x+1, y, c) + at(x+1, y+1, c)) - (at(x-1, y-1, c) + 2*at(x-1, y, c) + at(x-1, y+1, c))
				gy := (at(x-1, y+1, c) + 2*at(x, y+1, c) + at(x+1, y+1, c)) - (at(x-1, y-1, c) + 2*at(x, y-1, c) + at(x+1, y-1, c))
				e := math.Sqrt(gx*gx + gy*gy)
				e = math.Floor(math.Min(e, 255) + 0.5)
				l += coef[c] * e
			}
			if math.Floor(l+0.5) >= th {
				minX, maxX = min(minX, x), max(maxX, x)
				minY, maxY = min(minY, y), max(maxY, y)
			}
		}
	}
	if maxX < 0 {
		return img, nil
	}
	return Crop(image.Rect(minX, minY, maxX+1, maxY+1)).Apply(img)
}

func (o *padOp) options() *opConfig { return o.cfg }
