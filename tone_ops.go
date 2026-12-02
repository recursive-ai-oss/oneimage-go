package oneimage

import (
	"math"
	"sort"
)

// BrightnessContrast changes brightness and contrast, each in -1..1 (0 is no
// change). Values outside the range fail with [ErrOperation]. Options:
// [WithLinear] (default false: the stored values), [WithBrightnessMode]
// (default [BrightnessLinear]).
func BrightnessContrast(brightness, contrast float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(false)
	mode := c.x.bcMode
	o := toneCurveOp("brightness_contrast", opParams(Param{"brightness", brightness}, Param{"contrast", contrast},
		Param{"linear", lin}, Param{"mode", mode.String()}), nil, lin, ChannelAll)
	if !(brightness >= -1 && brightness <= 1 && contrast >= -1 && contrast <= 1) {
		o.err = toneBad("brightness and contrast must lie in -1..1")
		return o
	}
	var f func(float64) float64
	switch mode {
	case BrightnessPhotoshopLegacy:
		c8 := math.Trunc(contrast * 255)
		bb := brightness * 150
		f = func(v float64) float64 {
			v *= 255
			var out float64
			if contrast >= 0 {
				out = 255/(255-c8)*(v+bb-127) + 127
			} else {
				out = (255+c8)/255*(v-127) + 127 + bb
			}
			return out / 255
		}
	case BrightnessPhotoshopSmooth:
		// Photoshop's current mode bends the tone curve: a quadratic bow for
		// brightness, then a soft contrast slope about the middle (the legacy
		// slope to the power 0.2). An approximation fitted to stored
		// composites; the exact curve is not published.
		c8 := math.Trunc(contrast * 255)
		var k float64
		if contrast >= 0 {
			k = 255 / (255 - c8)
		} else {
			k = (255 + c8) / 255
		}
		slope := math.Pow(k, 0.2)
		f = func(v float64) float64 {
			v = math.Min(math.Max(v, 0), 1)
			v += 1.7 * brightness * v * (1 - v)
			return (v-0.5)*slope + 0.5
		}
	default:
		k := math.Tan((math.Min(contrast, 0.9999) + 1) * math.Pi / 4)
		f = func(v float64) float64 { return (v-0.5)*k + 0.5 + brightness }
	}
	fn := toneWrap(f, lin)
	o.curves = [3]toneCurveFn{fn, fn, fn}
	return o
}

// Exposure scales colour by 2^stops, in -16..16. The default space is linear
// light ([WithLinear] changes it).
func Exposure(stops float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(true)
	o := toneCurveOp("exposure", opParams(Param{"stops", stops}, Param{"linear", lin}), func(v float64) float64 {
		return v * math.Exp2(stops)
	}, lin, ChannelAll)
	if !(stops >= -16 && stops <= 16) {
		o.err = toneBad("stops must lie in -16..16")
	}
	return o
}

// Gamma applies the power 1/gamma to colour, gamma in (0, 100]; values above 1
// brighten. The default space is the stored values ([WithLinear] changes it).
func Gamma(gamma float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(false)
	o := toneCurveOp("gamma", opParams(Param{"gamma", gamma}, Param{"linear", lin}), func(v float64) float64 {
		if v > 0 {
			return math.Pow(v, 1/gamma)
		}
		return 0
	}, lin, ChannelAll)
	if !(gamma > 0 && gamma <= 100) {
		o.err = toneBad("gamma must lie in (0, 100]")
	}
	return o
}

// Levels maps inBlack..inWhite to outBlack..outWhite through a gamma, all in
// 0..1 with inBlack below inWhite and gamma above 0. [WithChannel] limits it
// to one channel of an RGB image; [WithLinear] chooses linear light (default
// false).
func Levels(inBlack, inWhite, gamma, outBlack, outWhite float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(false)
	o := toneCurveOp("levels", opParams(Param{"in_black", inBlack}, Param{"in_white", inWhite}, Param{"gamma", gamma},
		Param{"out_black", outBlack}, Param{"out_white", outWhite}, Param{"channel", c.x.channel.String()}, Param{"linear", lin}),
		func(v float64) float64 {
			n := math.Pow(toneClamp((v-inBlack)/(inWhite-inBlack)), 1/gamma)
			return outBlack + n*(outWhite-outBlack)
		}, lin, c.x.channel)
	if !(0 <= inBlack && inBlack < inWhite && inWhite <= 1 && outBlack >= 0 && outBlack <= 1 && outWhite >= 0 && outWhite <= 1 && gamma > 0) {
		o.err = toneBad("levels out of range")
	}
	return o
}

// Curves maps colour through a curve drawn through points (x, y in 0..1, at
// least two, distinct x). Below the first and above the last point the curve
// is flat. [WithCurveInterpolation], [WithChannel] and [WithLinear] (default
// false) adjust it.
func Curves(points []PointF, opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(false)
	flat := make([]float64, 0, 2*len(points))
	for _, p := range points {
		flat = append(flat, p.X, p.Y)
	}
	fn, err := toneCurveEval(points, c.x.curve)
	o := toneCurveOp("curves", opParams(Param{"points", flat}, Param{"channel", c.x.channel.String()},
		Param{"interpolation", c.x.curve.String()}, Param{"linear", lin}), fn, lin, c.x.channel)
	if err != nil {
		o.err = err
		o.curves = [3]toneCurveFn{}
	}
	return o
}

func toneCurveEval(points []PointF, interp CurveInterpolation) (func(float64) float64, error) {
	pts := append([]PointF(nil), points...)
	sort.Slice(pts, func(i, j int) bool { return pts[i].X < pts[j].X })
	n := len(pts)
	if n < 2 {
		return nil, toneBad("a curve needs at least two points")
	}
	xs, ys := make([]float64, n), make([]float64, n)
	for i, p := range pts {
		if !(p.X >= 0 && p.X <= 1 && p.Y >= 0 && p.Y <= 1) || (i > 0 && p.X == pts[i-1].X) {
			return nil, toneBad("curve points need distinct x and coordinates in 0..1")
		}
		xs[i], ys[i] = p.X, p.Y
	}
	var seg func(x float64, i int) float64
	if interp == CurveMonotone {
		d := make([]float64, n-1)
		for i := range d {
			d[i] = (ys[i+1] - ys[i]) / (xs[i+1] - xs[i])
		}
		m := make([]float64, n)
		m[0], m[n-1] = d[0], d[n-2]
		for i := 1; i < n-1; i++ {
			m[i] = (d[i-1] + d[i]) / 2
		}
		for i := 0; i < n-1; i++ {
			if d[i] == 0 {
				m[i], m[i+1] = 0, 0
				continue
			}
			a, b := m[i]/d[i], m[i+1]/d[i]
			if s := a*a + b*b; s > 9 {
				t := 3 / math.Sqrt(s)
				m[i], m[i+1] = t*a*d[i], t*b*d[i]
			}
		}
		seg = func(x float64, i int) float64 {
			h := xs[i+1] - xs[i]
			t := (x - xs[i]) / h
			t2, t3 := t*t, t*t*t
			return (2*t3-3*t2+1)*ys[i] + (t3-2*t2+t)*h*m[i] + (-2*t3+3*t2)*ys[i+1] + (t3-t2)*h*m[i+1]
		}
	} else {
		// Natural cubic spline: second derivative zero at both ends; the
		// tridiagonal system for the inner second derivatives is solved by
		// forward elimination and back substitution.
		h := make([]float64, n-1)
		for i := range h {
			h[i] = xs[i+1] - xs[i]
		}
		M := make([]float64, n)
		if n > 2 {
			diag, rhs := make([]float64, n), make([]float64, n)
			for i := 1; i < n-1; i++ {
				diag[i] = 2 * (h[i-1] + h[i])
				rhs[i] = 6 * ((ys[i+1]-ys[i])/h[i] - (ys[i]-ys[i-1])/h[i-1])
			}
			for i := 2; i < n-1; i++ {
				w := h[i-1] / diag[i-1]
				diag[i] -= w * h[i-1]
				rhs[i] -= w * rhs[i-1]
			}
			M[n-2] = rhs[n-2] / diag[n-2]
			for i := n - 3; i >= 1; i-- {
				M[i] = (rhs[i] - h[i]*M[i+1]) / diag[i]
			}
		}
		seg = func(x float64, i int) float64 {
			a, b := xs[i+1]-x, x-xs[i]
			return (M[i]*a*a*a+M[i+1]*b*b*b)/(6*h[i]) + (ys[i]/h[i]-M[i]*h[i]/6)*a + (ys[i+1]/h[i]-M[i+1]*h[i]/6)*b
		}
	}
	return func(v float64) float64 {
		switch {
		case v <= xs[0]:
			return ys[0]
		case v >= xs[n-1]:
			return ys[n-1]
		}
		i := sort.SearchFloat64s(xs, v)
		if xs[i] != v {
			i--
		}
		if i > n-2 {
			i = n - 2
		}
		return seg(v, i)
	}, nil
}

// Invert replaces each colour value by its complement. Alpha is unchanged.
// [WithLinear] chooses linear light (default false).
func Invert(opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(false)
	return toneCurveOp("invert", opParams(Param{"linear", lin}), func(v float64) float64 { return 1 - v }, lin, ChannelAll)
}

// Posterize reduces each colour channel to levels values (2..65536).
// [WithPosterizeMode] selects the levels (default [PosterizeNearest]) and
// [WithLinear] the space (default false).
func Posterize(levels int, opts ...OpOption) Op {
	c := newOpConfig(opts)
	lin := c.linearOr(false)
	n := float64(levels)
	mode := c.x.posterMode
	o := &lutOp{name: "posterize", params: opParams(Param{"levels", levels}, Param{"mode", mode.String()}, Param{"linear", lin})}
	if levels < 2 || levels > 65536 {
		o.err = toneBad("levels must lie in 2..65536")
		return o
	}
	var f toneCurveFn
	if mode == PosterizeNearest {
		f = toneWrap(func(v float64) float64 { return math.Floor(v*(n-1)+0.5) / (n - 1) }, lin)
	} else {
		f = toneWrap(func(v float64) float64 { return math.Min(math.Floor(v*n), n-1) / (n - 1) }, lin)
		if !lin {
			// 8-bit samples use whole-number buckets of the stored value.
			o.alt8 = [3]toneCurveFn{}
			g := func(v float64) float64 {
				s := math.Floor(v*255 + 0.5)
				k := math.Floor(s * n / 256)
				return math.Floor(k*255/(n-1)) / 255
			}
			o.alt8 = [3]toneCurveFn{g, g, g}
		}
	}
	o.curves = [3]toneCurveFn{f, f, f}
	return o
}
