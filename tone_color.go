package oneimage

import (
	"fmt"
	"image"
	"math"
)

// Per-pixel tone operations: thresholds, hue/saturation/lightness, grays,
// colour matrices and channel mixing, alpha handling and channel splitting.

var toneLin8 = func() (t [256]float64) {
	for i := range t {
		t[i] = toneS2L(float64(i) / 255)
	}
	return
}()

// toneLinearReader returns the function that decodes a working pixmap's
// colour to linear light; 8-bit samples use a table.
func toneLinearReader(p *Pixmap) func(float64) float64 {
	if p.Format.Sample == Uint8 {
		return func(v float64) float64 { return toneLin8[int(v*255+0.5)&255] }
	}
	return toneS2L
}

func toneLuma709(r, g, b float64) float64 { return 0.2126*r + 0.7152*g + 0.0722*b }

// Threshold turns colour into black and white: a pixel whose luma (BT.709)
// reaches level in 0..1 becomes white, others black. [WithPerChannel] tests
// each colour channel on its own instead; [WithLinear] (default false)
// compares linear-light values. Alpha is unchanged.
func Threshold(level float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin, per := c.linearOr(false), c.x.perChannel
	o := &pixOp{name: "threshold", params: opParams(Param{"level", level}, Param{"per_channel", per}, Param{"linear", lin})}
	if !(level >= 0 && level <= 1) {
		o.err = toneBad("level must lie in 0..1")
		return o
	}
	o.prep = func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		s2l := toneLinearReader(p)
		per := per && p.Format.Model != Gray
		return func(px *[4]float64) {
			if lin {
				px[0], px[1], px[2] = s2l(px[0]), s2l(px[1]), s2l(px[2])
			}
			if per {
				for i := 0; i < 3; i++ {
					px[i] = b2f(px[i] >= level)
				}
			} else {
				v := b2f(toneLuma709(px[0], px[1], px[2]) >= level)
				px[0], px[1], px[2] = v, v, v
			}
		}, p.Format, false, nil
	}
	return o
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// HueSaturationLightness shifts the hue by hue degrees, scales saturation by
// 1+saturation and moves lightness toward white (positive) or black
// (negative) by the fraction lightness; saturation and lightness lie in -1..1.
// The maths is HSL, not a luminance-preserving matrix. [WithLinear] (default
// false) chooses linear light.
func HueSaturationLightness(hue, saturation, lightness float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(false)
	o := &pixOp{name: "hue_saturation_lightness", params: opParams(Param{"hue", hue}, Param{"saturation", saturation},
		Param{"lightness", lightness}, Param{"linear", lin})}
	if !(saturation >= -1 && saturation <= 1 && lightness >= -1 && lightness <= 1 && opFinite(hue)) {
		o.err = toneBad("saturation and lightness must lie in -1..1")
		return o
	}
	o.prep = func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		s2l := toneLinearReader(p)
		return func(px *[4]float64) {
			r, g, b := px[0], px[1], px[2]
			if lin {
				r, g, b = s2l(r), s2l(g), s2l(b)
			}
			h, s, l := toneRGBToHSL(r, g, b)
			h = math.Mod(h+hue/360, 1)
			if h < 0 {
				h++
			}
			s = toneClamp(s * (1 + saturation))
			if lightness >= 0 {
				l += (1 - l) * lightness
			} else {
				l *= 1 + lightness
			}
			r, g, b = toneHSLToRGB(h, s, l)
			if lin {
				r, g, b = toneL2S(r), toneL2S(g), toneL2S(b)
			}
			px[0], px[1], px[2] = r, g, b
		}, p.Format, false, nil
	}
	return o
}

func toneRGBToHSL(r, g, b float64) (h, s, l float64) {
	mx, mn := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	l = (mx + mn) / 2
	d := mx - mn
	if d == 0 {
		return 0, 0, l
	}
	s = d / (1 - math.Abs(2*l-1))
	switch mx {
	case r:
		h = math.Mod((g-b)/d, 6)
		if h < 0 {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h /= 6
	h = math.Mod(h, 1)
	return
}

func toneHSLToRGB(h, s, l float64) (r, g, b float64) {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h*6, 2)-1))
	m := l - c/2
	switch int(math.Floor(h*6)) % 6 {
	case 0:
		r, g, b = c, x, 0
	case 1:
		r, g, b = x, c, 0
	case 2:
		r, g, b = 0, c, x
	case 3:
		r, g, b = 0, x, c
	case 4:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return r + m, g + m, b + m
}

// Grayscale replaces colour by its BT.709 luma. The default space is linear
// light ([WithLinear] changes it). The result keeps the RGB model with equal
// channels unless [WithGrayFormat] asks for the gray model. A gray image is
// returned unchanged.
func Grayscale(opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin, gray := c.linearOr(true), c.x.grayFormat
	o := &pixOp{name: "grayscale", params: opParams(Param{"linear", lin}, Param{"to_gray_format", gray})}
	o.prep = func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		if p.Format.Model == Gray {
			return nil, p.Format, true, nil
		}
		model := RGB
		if gray {
			model = Gray
		}
		s2l := toneLinearReader(p)
		return func(px *[4]float64) {
			var y float64
			if lin {
				y = toneL2S(toneLuma709(s2l(px[0]), s2l(px[1]), s2l(px[2])))
			} else {
				y = toneLuma709(px[0], px[1], px[2])
			}
			px[0], px[1], px[2] = y, y, y
		}, toneFormat(p.Format, model, p.Format.HasAlpha()), false, nil
	}
	return o
}

// BlackWhite turns an image into a high-contrast black and white one with
// the gain min(1, max(0, 1.5·(r+g+b) − 1)) on every channel. The result is
// RGB with equal channels; alpha is unchanged.
func BlackWhite() Op {
	return &pixOp{name: "black_white", prep: func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		return func(px *[4]float64) {
			v := toneClamp(1.5*(px[0]+px[1]+px[2]) - 1)
			px[0], px[1], px[2] = v, v, v
		}, toneFormat(p.Format, RGB, p.Format.HasAlpha()), false, nil
	}}
}

// ColorMatrix is a 5 by 4 colour matrix in row-major order: a pixel
// (r, g, b, a, 1) is multiplied from the left, so row 0 says how much red
// every output channel gets and row 4 holds the offsets. It works on straight
// colour in 0..1, and the result is clamped.
type ColorMatrix [20]float64

// ColorMatrixIdentity returns the matrix that changes nothing.
func ColorMatrixIdentity() ColorMatrix {
	return ColorMatrix{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0}
}

// At returns the item in row (0..4) and column (0..3).
func (m ColorMatrix) At(row, col int) float64 { return m[row*4+col] }

// IsIdentity reports whether the matrix changes nothing.
func (m ColorMatrix) IsIdentity() bool {
	id := ColorMatrixIdentity()
	for i := range m {
		if math.Abs(m[i]-id[i]) > 1e-9 {
			return false
		}
	}
	return true
}

// Then returns the matrix that applies m first and n second.
func (m ColorMatrix) Then(n ColorMatrix) ColorMatrix {
	var out ColorMatrix
	for r := 0; r < 5; r++ {
		for c := 0; c < 4; c++ {
			var s float64
			for k := 0; k < 4; k++ {
				s += m[r*4+k] * n[k*4+c]
			}
			if r == 4 {
				s += n[16+c]
			}
			out[r*4+c] = s
		}
	}
	return out
}

// ColorMatrixSepia returns the sepia tone matrix blended with the identity by
// amount (0 is the identity, 1 full sepia).
func ColorMatrixSepia(amount float64) ColorMatrix {
	sep := [3][3]float64{{0.393, 0.349, 0.272}, {0.769, 0.686, 0.534}, {0.189, 0.168, 0.131}}
	m := ColorMatrixIdentity()
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			id := 0.0
			if r == c {
				id = 1
			}
			m[r*4+c] = (1-amount)*id + amount*sep[r][c]
		}
	}
	return m
}

// ColorMatrixOpacity returns the matrix that multiplies alpha by amount.
func ColorMatrixOpacity(amount float64) ColorMatrix {
	m := ColorMatrixIdentity()
	m[15] = amount
	return m
}

// colorMatrixFromRows builds a matrix from a 3 by 3 map written the usual
// way (output = A · input) and an offset per output channel.
func colorMatrixFromRows(a [3][3]float64, off [3]float64) ColorMatrix {
	m := ColorMatrixIdentity()
	for out := 0; out < 3; out++ {
		for in := 0; in < 3; in++ {
			m[in*4+out] = a[out][in]
		}
		m[16+out] = off[out]
	}
	return m
}

func (m ColorMatrix) blend(t float64) ColorMatrix {
	id := ColorMatrixIdentity()
	for i := range m {
		m[i] = (1-t)*id[i] + t*m[i]
	}
	return m
}

// BlindnessMode names a colour-vision deficiency for [ColorBlindness].
type BlindnessMode uint8

// The modes: the -opia ones are the complete deficiencies, the -omaly ones
// their milder anomalous forms, and achromatopsia (and its milder form) the
// absence of colour vision.
const (
	Protanopia BlindnessMode = iota
	Protanomaly
	Deuteranopia
	Deuteranomaly
	Tritanopia
	Tritanomaly
	Achromatopsia
	Achromatomaly
)

var blindNames = []string{"protanopia", "protanomaly", "deuteranopia", "deuteranomaly", "tritanopia", "tritanomaly", "achromatopsia", "achromatomaly"}

// String returns the name of the BlindnessMode, spelled as its text form and Parse function read it.
func (m BlindnessMode) String() string { return opEnumName(blindNames, int(m), "BlindnessMode") }

// ParseBlindnessMode reads a mode name as String writes it.
func ParseBlindnessMode(s string) (BlindnessMode, error) {
	i, err := opEnumParse("colour blindness mode", s, blindNames)
	return BlindnessMode(i), err
}

// ColorMatrixColorBlindness returns the matrix that simulates a deficiency on
// stored (encoded) values. Achromatopsia is gray by the BT.601 weights 0.299,
// 0.587 and 0.114; the anomalous forms blend the complete matrix 60:40 with
// the identity.
func ColorMatrixColorBlindness(mode BlindnessMode) ColorMatrix {
	var a [3][3]float64
	switch mode {
	case Protanopia, Protanomaly:
		a = [3][3]float64{{0.567, 0.433, 0}, {0.558, 0.442, 0}, {0, 0.242, 0.758}}
	case Deuteranopia, Deuteranomaly:
		a = [3][3]float64{{0.625, 0.375, 0}, {0.7, 0.3, 0}, {0, 0.3, 0.7}}
	case Tritanopia, Tritanomaly:
		a = [3][3]float64{{0.95, 0.05, 0}, {0, 0.433, 0.567}, {0, 0.475, 0.525}}
	default:
		g := [3]float64{0.299, 0.587, 0.114}
		a = [3][3]float64{g, g, g}
	}
	m := colorMatrixFromRows(a, [3]float64{})
	switch mode {
	case Protanomaly, Deuteranomaly, Tritanomaly, Achromatomaly:
		m = m.blend(0.6)
	}
	return m
}

func toneMatrixOp(name string, params []Param, m ColorMatrix, ident bool) Op {
	o := &pixOp{name: name, params: params}
	o.prep = func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		if ident || m.IsIdentity() {
			return nil, p.Format, true, nil
		}
		alpha := p.Format.HasAlpha() || m[3] != 0 || m[7] != 0 || m[11] != 0 || m[15] != 1 || m[19] != 0
		return func(px *[4]float64) {
			r, g, b, a := px[0], px[1], px[2], px[3]
			for c := 0; c < 4; c++ {
				px[c] = r*m[c] + g*m[4+c] + b*m[8+c] + a*m[12+c] + m[16+c]
			}
		}, toneFormat(p.Format, RGB, alpha), false, nil
	}
	return o
}

// ApplyColorMatrix multiplies straight colour and alpha by m. The result is
// RGB, and gains an alpha channel when the matrix changes alpha. The identity
// returns the image unchanged.
func ApplyColorMatrix(m ColorMatrix) Op {
	return toneMatrixOp("apply_color_matrix", opParams(Param{"matrix", m[:]}), m, false)
}

// Sepia gives the image a sepia tone, blended with the original by amount in
// 0..1 (0 returns the image unchanged).
func Sepia(amount float64) Op {
	if !(amount >= 0 && amount <= 1) {
		return &pixOp{name: "sepia", params: opParams(Param{"amount", amount}), err: toneBad("amount must lie in 0..1")}
	}
	return toneMatrixOp("sepia", opParams(Param{"amount", amount}), ColorMatrixSepia(amount), amount == 0)
}

// ColorBlindness simulates a colour-vision deficiency with
// [ColorMatrixColorBlindness].
func ColorBlindness(mode BlindnessMode) Op {
	return toneMatrixOp("color_blindness", opParams(Param{"mode", mode.String()}), ColorMatrixColorBlindness(mode), false)
}

// Kodachrome gives the warm, high-contrast look of Kodachrome film with a
// colour matrix. Alpha is unchanged.
func Kodachrome() Op {
	m := colorMatrixFromRows([3][3]float64{{1.12856, -0.39674, -0.03993}, {-0.16404, 1.08353, -0.05499}, {-0.16786, -0.56034, 1.60149}}, [3]float64{})
	return toneMatrixOp("kodachrome", nil, m, false)
}

// ChannelMixer mixes the colour channels of an RGB image: matrix holds nine
// values (three per output channel: how much red, green and blue it takes) or
// twelve (a fourth per output channel, an offset). [WithLinear] (default
// false) chooses linear light. Alpha is unchanged.
func ChannelMixer(matrix []float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(false)
	o := &pixOp{name: "channel_mixer", params: opParams(Param{"matrix", append([]float64(nil), matrix...)}, Param{"linear", lin})}
	m := append([]float64(nil), matrix...)
	o.prep = func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		if (len(m) != 9 && len(m) != 12) || p.Format.Model == Gray {
			return nil, p.Format, false, toneBad("the channel mixer needs 9 or 12 values and an RGB image")
		}
		k := len(m) / 3
		s2l := toneLinearReader(p)
		return func(px *[4]float64) {
			r, g, b := px[0], px[1], px[2]
			if lin {
				r, g, b = s2l(r), s2l(g), s2l(b)
			}
			var out [3]float64
			for i := 0; i < 3; i++ {
				v := m[i*k]*r + m[i*k+1]*g + m[i*k+2]*b
				if k == 4 {
					v += m[i*k+3]
				}
				v = toneClamp(v)
				if lin {
					v = toneL2S(v)
				}
				out[i] = v
			}
			px[0], px[1], px[2] = out[0], out[1], out[2]
		}, p.Format, false, nil
	}
	return o
}

// Opacity multiplies alpha by amount in 0..1; an image without alpha gains
// the channel. An amount of 1 returns the image unchanged.
func Opacity(amount float64) Op {
	o := &pixOp{name: "opacity", params: opParams(Param{"amount", amount})}
	if !(amount >= 0 && amount <= 1) {
		o.err = toneBad("amount must lie in 0..1")
		return o
	}
	o.prep = func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		return func(px *[4]float64) { px[3] *= amount }, toneFormat(p.Format, p.Format.Model, true), amount == 1, nil
	}
	return o
}

// AddAlpha gives an image without alpha a constant alpha channel (0..1). An
// image that has alpha is returned unchanged.
func AddAlpha(alpha float64) Op {
	o := &pixOp{name: "add_alpha", params: opParams(Param{"alpha", alpha})}
	if !(alpha >= 0 && alpha <= 1) {
		o.err = toneBad("alpha must lie in 0..1")
		return o
	}
	o.prep = func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		if p.Format.HasAlpha() {
			return nil, p.Format, true, nil
		}
		return func(px *[4]float64) { px[3] = alpha }, toneFormat(p.Format, p.Format.Model, true), false, nil
	}
	return o
}

// RemoveAlpha drops the alpha channel, keeping colour as stored (it does not
// flatten; see [Flatten]). An image without alpha is returned unchanged.
func RemoveAlpha() Op {
	return &pixOp{name: "remove_alpha", prep: func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		if !p.Format.HasAlpha() {
			return nil, p.Format, true, nil
		}
		return func(px *[4]float64) {}, toneFormat(p.Format, p.Format.Model, false), false, nil
	}}
}

// Flatten composites the image over an opaque background (set with
// [WithBackground], default black; the colour's alpha is ignored) and drops
// alpha. [WithLinear] (default false) blends in linear light. An image without
// alpha is returned unchanged.
func Flatten(opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(false)
	o := &pixOp{name: "flatten", params: opParams(Param{"background", c.backgroundParam()}, Param{"linear", lin})}
	r, g, b, _ := opNRGBA(c.background)
	if c.background == nil {
		r, g, b = 0, 0, 0
	}
	o.prep = func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
		if !p.Format.HasAlpha() {
			return nil, p.Format, true, nil
		}
		bg := [3]float64{float64(r) / 255, float64(g) / 255, float64(b) / 255}
		if p.Format.Model == Gray {
			y := toneLuma709(bg[0], bg[1], bg[2])
			bg = [3]float64{y, y, y}
		}
		if lin {
			for i := range bg {
				bg[i] = toneS2L(bg[i])
			}
		}
		return func(px *[4]float64) {
			a := px[3]
			for i := 0; i < 3; i++ {
				v := px[i]
				if lin {
					px[i] = toneL2S(toneS2L(v)*a + bg[i]*(1-a))
				} else {
					px[i] = v*a + bg[i]*(1-a)
				}
			}
			px[3] = 1
		}, toneFormat(p.Format, p.Format.Model, false), false, nil
	}
	return o
}

// SplitChannels returns the channels of the first frame as gray images of the
// same size and sample type: red, green, blue (or the single gray channel),
// then alpha when there is one. Colour is the straight (not premultiplied)
// value.
func SplitChannels(img *Image) ([]*Image, error) {
	if img == nil || len(img.Frames) == 0 {
		return nil, fmt.Errorf("%w: image without frames", ErrOperation)
	}
	src := FromImage(img.Frames[0].Image)
	if src == nil {
		return nil, fmt.Errorf("%w: image without pixels", ErrOperation)
	}
	w, _, err := toneWorking(src)
	if err != nil {
		return nil, err
	}
	f := w.Format
	cc := f.Model.colorChannels()
	idx := make([]int, 0, 4)
	for c := 0; c < cc; c++ {
		idx = append(idx, c)
	}
	if f.HasAlpha() {
		idx = append(idx, cc)
	}
	nc := f.Channels()
	pw, ph := w.Rect.Dx(), w.Rect.Dy()
	out := make([]*Image, len(idx))
	for k, ch := range idx {
		pl := NewPixmap(image.Rect(0, 0, pw, ph), PixelFormat{Gray, f.Sample, AlphaNone})
		for y := 0; y < ph; y++ {
			switch f.Sample {
			case Uint8:
				for x := 0; x < pw; x++ {
					pl.Pix8[y*pl.Stride+x] = w.Pix8[y*w.Stride+x*nc+ch]
				}
			case Uint16:
				for x := 0; x < pw; x++ {
					pl.Pix16[y*pl.Stride+x] = w.Pix16[y*w.Stride+x*nc+ch]
				}
			default:
				for x := 0; x < pw; x++ {
					pl.PixF[y*pl.Stride+x] = w.PixF[y*w.Stride+x*nc+ch]
				}
			}
		}
		out[k] = NewImage(pl)
	}
	return out, nil
}

// CombineChannels is the inverse of [SplitChannels]: one to four gray images
// of the same size and sample type become gray, gray with alpha, RGB or RGBA.
func CombineChannels(channels ...*Image) (*Image, error) {
	if len(channels) < 1 || len(channels) > 4 {
		return nil, fmt.Errorf("%w: combine takes one to four channels", ErrOperation)
	}
	pls := make([]*Pixmap, len(channels))
	for i, ch := range channels {
		if ch == nil || len(ch.Frames) == 0 {
			return nil, fmt.Errorf("%w: channel %d has no pixels", ErrOperation, i)
		}
		p := FromImage(ch.Frames[0].Image)
		if p == nil || p.Format.Model != Gray || p.Format.HasAlpha() {
			return nil, fmt.Errorf("%w: channel %d is not a gray image without alpha", ErrOperation, i)
		}
		if i > 0 && (p.Rect.Dx() != pls[0].Rect.Dx() || p.Rect.Dy() != pls[0].Rect.Dy() || p.Format.Sample != pls[0].Format.Sample) {
			return nil, fmt.Errorf("%w: channel %d differs in size or sample type", ErrOperation, i)
		}
		pls[i] = p
	}
	n := len(pls)
	f := PixelFormat{RGB, pls[0].Format.Sample, AlphaNone}
	switch n {
	case 1:
		f.Model = Gray
	case 2:
		f.Model, f.Alpha = Gray, AlphaStraight
	case 4:
		f.Alpha = AlphaStraight
	}
	w, h := pls[0].Rect.Dx(), pls[0].Rect.Dy()
	out := NewPixmap(image.Rect(0, 0, w, h), f)
	nc := f.Channels()
	for k, p := range pls {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				switch f.Sample {
				case Uint8:
					out.Pix8[y*out.Stride+x*nc+k] = p.Pix8[y*p.Stride+x]
				case Uint16:
					out.Pix16[y*out.Stride+x*nc+k] = p.Pix16[y*p.Stride+x]
				default:
					out.PixF[y*out.Stride+x*nc+k] = p.PixF[y*p.Stride+x]
				}
			}
		}
	}
	return NewImage(out), nil
}
