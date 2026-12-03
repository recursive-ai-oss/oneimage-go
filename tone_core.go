package oneimage

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"math"
)

// Tone operations work on straight (not premultiplied) colour and leave alpha
// alone unless they are alpha operations. Per-channel curves run through
// lookup tables for 8- and 16-bit samples, and consecutive curve operations
// in one [Apply] call fuse into a single table pass: each table is built by
// feeding every possible sample through the steps in order, rounding to the
// sample type after each step, so the fused result equals running the
// operations one by one.

// toneS2L decodes an sRGB-encoded value to linear light (IEC 61966-2-1).
func toneS2L(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// toneL2S encodes linear light as sRGB, clamping to 0..1 first.
func toneL2S(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

func toneClamp(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// toneRound rounds a clamped 0..1 value to an integer sample, halves up.
func toneRound(v, max float64) int { return int(toneClamp(v)*max + 0.5) }

// toneWorking returns p in the form the tone operations read: gray or RGB,
// straight alpha, 8-bit, 16-bit or float32 samples. restore converts a result
// back to p's alpha mode and sample type.
func toneWorking(p *Pixmap) (*Pixmap, func(*Pixmap) (*Pixmap, error), error) {
	f := p.Format
	if f.Model != Gray && f.Model != RGB {
		return nil, nil, fmt.Errorf("%w: this operation works on gray and RGB images, not %s", ErrUnsupported, f.Model)
	}
	if f.Alpha != AlphaPremultiplied && f.Sample != Float16 {
		return p, func(r *Pixmap) (*Pixmap, error) { return r, nil }, nil
	}
	if f == RGBA8 && pixmapOpaque8(p) {
		// Premultiplied and straight alpha are the same bytes where alpha is 255,
		// so an opaque image is read in place as straight RGBA, and a result that
		// is still opaque goes back the same way. The view shares p's samples.
		v := *p
		v.Format = NRGBA8
		return &v, func(r *Pixmap) (*Pixmap, error) {
			if r.Format == NRGBA8 && pixmapOpaque8(r) {
				v := *r
				v.Format = RGBA8
				return &v, nil
			}
			if r.Format.Alpha == AlphaStraight && r.Format.HasAlpha() {
				t := r.Format
				t.Alpha = AlphaPremultiplied
				return r.Convert(t)
			}
			return r, nil
		}, nil
	}
	g := f
	if g.Alpha == AlphaPremultiplied {
		g.Alpha = AlphaStraight
	}
	if g.Sample == Float16 {
		g.Sample = Float32
	}
	w, err := p.Convert(g)
	if err != nil {
		return nil, nil, err
	}
	return w, func(r *Pixmap) (*Pixmap, error) {
		t := r.Format
		if f.Alpha == AlphaPremultiplied && t.HasAlpha() {
			t.Alpha = AlphaPremultiplied
		}
		if f.Sample == Float16 {
			t.Sample = Float16
		}
		if t == r.Format {
			return r, nil
		}
		return r.Convert(t)
	}, nil
}

// toneLoad reads row y (local index) of a working pixmap as NRGBA in
// 0..1 (float samples are not clamped); gray repeats its value, a missing
// alpha is 1.
func toneLoad(p *Pixmap, y int, buf [][4]float64) {
	f := p.Format
	nc := f.Channels()
	gray, alpha := f.Model == Gray, f.HasAlpha()
	n := len(buf)
	ai := nc - 1
	switch f.Sample {
	case Uint8:
		row := p.Pix8[y*p.Stride : y*p.Stride+n*nc]
		for i := 0; i < n; i++ {
			q := row[i*nc : i*nc+nc]
			b := &buf[i]
			if gray {
				v := float64(q[0]) / 255
				b[0], b[1], b[2] = v, v, v
			} else {
				b[0], b[1], b[2] = float64(q[0])/255, float64(q[1])/255, float64(q[2])/255
			}
			b[3] = 1
			if alpha {
				b[3] = float64(q[ai]) / 255
			}
		}
	case Uint16:
		row := p.Pix16[y*p.Stride : y*p.Stride+n*nc]
		for i := 0; i < n; i++ {
			q := row[i*nc : i*nc+nc]
			b := &buf[i]
			if gray {
				v := float64(q[0]) / 65535
				b[0], b[1], b[2] = v, v, v
			} else {
				b[0], b[1], b[2] = float64(q[0])/65535, float64(q[1])/65535, float64(q[2])/65535
			}
			b[3] = 1
			if alpha {
				b[3] = float64(q[ai]) / 65535
			}
		}
	default:
		row := p.PixF[y*p.Stride : y*p.Stride+n*nc]
		for i := 0; i < n; i++ {
			q := row[i*nc : i*nc+nc]
			b := &buf[i]
			if gray {
				v := float64(q[0])
				b[0], b[1], b[2] = v, v, v
			} else {
				b[0], b[1], b[2] = float64(q[0]), float64(q[1]), float64(q[2])
			}
			b[3] = 1
			if alpha {
				b[3] = float64(q[ai])
			}
		}
	}
}

// toneStore writes NRGBA values (clamped to 0..1) into row y of a
// working pixmap, rounding half up for integer samples. Gray takes the first
// channel.
func toneStore(p *Pixmap, y int, buf [][4]float64) {
	f := p.Format
	nc := f.Channels()
	gray, alpha := f.Model == Gray, f.HasAlpha()
	n := len(buf)
	ai := nc - 1
	switch f.Sample {
	case Uint8:
		row := p.Pix8[y*p.Stride : y*p.Stride+n*nc]
		for i := 0; i < n; i++ {
			q := row[i*nc : i*nc+nc]
			b := &buf[i]
			q[0] = uint8(toneClamp(b[0])*255 + 0.5)
			if !gray {
				q[1] = uint8(toneClamp(b[1])*255 + 0.5)
				q[2] = uint8(toneClamp(b[2])*255 + 0.5)
			}
			if alpha {
				q[ai] = uint8(toneClamp(b[3])*255 + 0.5)
			}
		}
	case Uint16:
		row := p.Pix16[y*p.Stride : y*p.Stride+n*nc]
		for i := 0; i < n; i++ {
			q := row[i*nc : i*nc+nc]
			b := &buf[i]
			q[0] = uint16(toneClamp(b[0])*65535 + 0.5)
			if !gray {
				q[1] = uint16(toneClamp(b[1])*65535 + 0.5)
				q[2] = uint16(toneClamp(b[2])*65535 + 0.5)
			}
			if alpha {
				q[ai] = uint16(toneClamp(b[3])*65535 + 0.5)
			}
		}
	default:
		row := p.PixF[y*p.Stride : y*p.Stride+n*nc]
		for i := 0; i < n; i++ {
			q := row[i*nc : i*nc+nc]
			b := &buf[i]
			q[0] = float32(toneClamp(b[0]))
			if !gray {
				q[1] = float32(toneClamp(b[1]))
				q[2] = float32(toneClamp(b[2]))
			}
			if alpha {
				q[ai] = float32(toneClamp(b[3]))
			}
		}
	}
}

// toneFormat returns f with the colour model and alpha presence changed
// (straight alpha).
func toneFormat(f PixelFormat, model ColorModel, alpha bool) PixelFormat {
	f.Model = model
	f.Alpha = AlphaNone
	if alpha {
		f.Alpha = AlphaStraight
	}
	return f
}

// toneMapPixels builds a dstF pixmap from src by calling fn on every pixel's
// NRGBA values. Rows are processed in parallel; fn must not share
// state between pixels.
func toneMapPixels(ctx context.Context, par int, src *Pixmap, dstF PixelFormat, fn func(px *[4]float64)) *Pixmap {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dst := NewPixmap(image.Rect(0, 0, w, h), dstF)
	opRows(ctx, h, resizeWorkers(par, h, int64(w)*int64(h)*8), func(lo, hi int) {
		buf := make([][4]float64, w)
		for y := lo; y < hi; y++ {
			toneLoad(src, y, buf)
			for i := range buf {
				fn(&buf[i])
			}
			toneStore(dst, y, buf)
		}
	})
	return dst
}

// toneCurveFn maps a colour value in 0..1 to 0..1.
type toneCurveFn func(float64) float64

// toneWrap makes a curve that optionally works in linear light, and clamps.
func toneWrap(f func(float64) float64, linear bool) toneCurveFn {
	return func(v float64) float64 {
		if linear {
			v = toneS2L(v)
		}
		v = toneClamp(f(v))
		if linear {
			v = toneL2S(v)
		}
		return v
	}
}

// lutOp is a tone operation that maps each colour channel through its own
// curve; consecutive ones fuse.
type lutOp struct {
	name    string
	params  []Param
	curves  [3]toneCurveFn // nil: identity for that channel
	alt8    [3]toneCurveFn // when set, used instead of curves for 8-bit samples
	channel Channel
	err     error
}

func (o *lutOp) Name() string    { return o.name }
func (o *lutOp) Params() []Param { return o.params }

func (o *lutOp) Apply(img *Image) (*Image, error) { return toneApplyChain(img, []*lutOp{o}) }

// lutChain is a run of fused curve operations.
type lutChain struct{ ops []*lutOp }

func (c *lutChain) Name() string    { return c.ops[0].name }
func (c *lutChain) Params() []Param { return c.ops[0].params }

func (c *lutChain) Apply(img *Image) (*Image, error) { return toneApplyChain(img, c.ops) }

// opFuse replaces each run of two or more consecutive curve operations by one
// fused operation.
func opFuse(ops []Op) []Op {
	var out []Op
	for i := 0; i < len(ops); {
		if _, ok := ops[i].(*lutOp); !ok {
			out = append(out, ops[i])
			i++
			continue
		}
		j := i
		var run []*lutOp
		for j < len(ops) {
			l, ok := ops[j].(*lutOp)
			if !ok {
				break
			}
			run = append(run, l)
			j++
		}
		if len(run) == 1 {
			out = append(out, run[0])
		} else {
			out = append(out, &lutChain{ops: run})
		}
		i = j
	}
	return out
}

func toneApplyChain(img *Image, chain []*lutOp) (*Image, error) {
	ctx := imgCtx(img)
	for _, o := range chain {
		if o.err != nil {
			return nil, o.err
		}
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) { return toneLUTPixmap(ctx, 0, p, chain) })
}

func toneLUTPixmap(ctx context.Context, par int, p *Pixmap, chain []*lutOp) (*Pixmap, error) {
	w, restore, err := toneWorking(p)
	if err != nil {
		return nil, err
	}
	cc := w.Format.Model.colorChannels()
	if cc == 1 {
		for _, o := range chain {
			if o.channel != ChannelAll {
				return nil, fmt.Errorf("%w: a gray image accepts only the composite channel", ErrUnsupported)
			}
		}
	}
	var steps [3][]toneCurveFn
	used := false
	for c := 0; c < cc; c++ {
		for _, o := range chain {
			f := o.curves[c]
			if w.Format.Sample == Uint8 && o.alt8[c] != nil {
				f = o.alt8[c]
			}
			if f != nil {
				steps[c] = append(steps[c], f)
				used = true
			}
		}
	}
	if !used {
		return p, nil
	}
	h, wd := w.Rect.Dy(), w.Rect.Dx()
	nc := w.Format.Channels()
	if w.Format.Sample == Uint8 && w.Stride == wd*nc && w.Format.Valid() {
		// One pass from the source into the result, instead of a copy followed
		// by a pass over the copy.
		return toneLUT8(ctx, par, w, steps, cc, restore)
	}
	out := w.Clone()
	switch out.Format.Sample {
	case Uint8:
		var tab [3][256]uint8
		for c := 0; c < cc; c++ {
			for i := range tab[c] {
				idx := i
				for _, f := range steps[c] {
					idx = toneRound(f(float64(idx)/255), 255)
				}
				tab[c][i] = uint8(idx)
			}
		}
		opRows(ctx, h, resizeWorkers(par, h, int64(wd)*int64(h)), func(lo, hi int) {
			for y := lo; y < hi; y++ {
				row := out.Pix8[y*out.Stride : y*out.Stride+wd*nc]
				for i := 0; i < len(row); i += nc {
					for c := 0; c < cc; c++ {
						row[i+c] = tab[c][row[i+c]]
					}
				}
			}
		})
	case Uint16:
		var tab [3][]uint16
		for c := 0; c < cc; c++ {
			if len(steps[c]) == 0 {
				continue
			}
			tab[c] = make([]uint16, 65536)
			for i := range tab[c] {
				idx := i
				for _, f := range steps[c] {
					idx = toneRound(f(float64(idx)/65535), 65535)
				}
				tab[c][i] = uint16(idx)
			}
		}
		opRows(ctx, h, resizeWorkers(par, h, int64(wd)*int64(h)), func(lo, hi int) {
			for y := lo; y < hi; y++ {
				row := out.Pix16[y*out.Stride : y*out.Stride+wd*nc]
				for i := 0; i < len(row); i += nc {
					for c := 0; c < cc; c++ {
						if t := tab[c]; t != nil {
							row[i+c] = t[row[i+c]]
						}
					}
				}
			}
		})
	default:
		opRows(ctx, h, resizeWorkers(par, h, int64(wd)*int64(h)*4), func(lo, hi int) {
			for y := lo; y < hi; y++ {
				row := out.PixF[y*out.Stride : y*out.Stride+wd*nc]
				for i := 0; i < len(row); i += nc {
					for c := 0; c < cc; c++ {
						v := float64(row[i+c])
						for _, f := range steps[c] {
							v = f(v)
						}
						row[i+c] = float32(v)
					}
				}
			}
		})
	}
	return restore(out)
}

// toneCurveOp builds a curve operation that applies f to the selected
// channels, in linear light when linear is set.
func toneCurveOp(name string, params []Param, f func(float64) float64, linear bool, ch Channel) *lutOp {
	o := &lutOp{name: name, params: params, channel: ch}
	fn := toneWrap(f, linear)
	for c := 0; c < 3; c++ {
		if ch == ChannelAll || int(ch)-1 == c {
			o.curves[c] = fn
		}
	}
	return o
}

// pixOp is a tone operation that needs to see whole pixels (several channels
// at once, or alpha). prep inspects the working pixmap and returns the pixel
// function and the output format, or ident for an operation that changes
// nothing.
type pixOp struct {
	name   string
	params []Param
	err    error
	prep   func(p *Pixmap) (fn func(px *[4]float64), out PixelFormat, ident bool, err error)
}

func (o *pixOp) Name() string    { return o.name }
func (o *pixOp) Params() []Param { return o.params }

func (o *pixOp) Apply(img *Image) (*Image, error) {
	ctx := imgCtx(img)
	if o.err != nil {
		return nil, o.err
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		w, restore, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		fn, out, ident, err := o.prep(w)
		if err != nil {
			return nil, err
		}
		if ident {
			return p, nil
		}
		return restore(toneMapPixels(ctx, 0, w, out, fn))
	})
}

func toneBad(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrOperation}, a...)...)
}

// toneLUT8 maps a tightly packed 8-bit pixmap through the per-channel curves
// in one pass. Alpha (the channel after the colour channels) is copied.
func toneLUT8(ctx context.Context, par int, w *Pixmap, steps [3][]toneCurveFn, cc int, restore func(*Pixmap) (*Pixmap, error)) (*Pixmap, error) {
	h, wd := w.Rect.Dy(), w.Rect.Dx()
	nc := w.Format.Channels()
	var tab [3][256]uint8
	invert := nc == 4 && cc == 3
	for c := 0; c < cc; c++ {
		for i := range tab[c] {
			idx := i
			for _, f := range steps[c] {
				idx = toneRound(f(float64(idx)/255), 255)
			}
			tab[c][i] = uint8(idx)
			invert = invert && idx == 255-i
		}
	}
	out := &Pixmap{Rect: w.Rect, Format: w.Format, Stride: w.Stride, Pix8: make([]uint8, len(w.Pix8))}
	opRows(ctx, h, resizeWorkers(par, h, int64(wd)*int64(h)), func(lo, hi int) {
		for y := lo; y < hi; y++ {
			src := w.Pix8[y*w.Stride : y*w.Stride+wd*nc]
			dst := out.Pix8[y*out.Stride : y*out.Stride+wd*nc]
			switch {
			case invert:
				// 255-v is v xor 255: two pixels per word, alpha left alone.
				i := 0
				for ; i+8 <= len(src) && i+8 <= len(dst); i += 8 {
					binary.LittleEndian.PutUint64(dst[i:], binary.LittleEndian.Uint64(src[i:])^0x00FFFFFF00FFFFFF)
				}
				for ; i+4 <= len(src) && i+4 <= len(dst); i += 4 {
					dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i]^255, src[i+1]^255, src[i+2]^255, src[i+3]
				}
			case nc == 4 && cc == 3:
				for i := 0; i+4 <= len(src) && i+4 <= len(dst); i += 4 {
					s, d := src[i:i+4:i+4], dst[i:i+4:i+4]
					d[0], d[1], d[2], d[3] = tab[0][s[0]], tab[1][s[1]], tab[2][s[2]], s[3]
				}
			default:
				for i := 0; i+nc <= len(src); i += nc {
					for c := 0; c < nc; c++ {
						if c < cc {
							dst[i+c] = tab[c][src[i+c]]
						} else {
							dst[i+c] = src[i+c]
						}
					}
				}
			}
		}
	})
	return restore(out)
}
