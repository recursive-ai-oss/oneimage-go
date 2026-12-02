package oneimage

import (
	"image"
	"image/color"
	"math"
)

// toneEachPixel calls fn for every pixel of a working pixmap, in row order.
func toneEachPixel(p *Pixmap, fn func(px *[4]float64)) {
	w, h := p.Rect.Dx(), p.Rect.Dy()
	buf := make([][4]float64, w)
	for y := 0; y < h; y++ {
		toneLoad(p, y, buf)
		for i := range buf {
			fn(&buf[i])
		}
	}
}

// toneLuma8 is the 8-bit luma of a pixel: BT.709 weights over the channels
// rounded to 8 bits, rounded half up.
func toneLuma8(px *[4]float64) (r, g, b, y float64) {
	r, g, b = math.Floor(px[0]*255+0.5), math.Floor(px[1]*255+0.5), math.Floor(px[2]*255+0.5)
	y = math.Floor(0.2126*r + 0.7152*g + 0.0722*b + 0.5)
	return
}

// AutoLevel stretches the luminance histogram over the full range, like a
// global histogram equalization of the 8-bit BT.709 luma. By default
// ([WithSyncChannels] true) each pixel's colour is scaled by the gain the
// curve gives its luma, which keeps hue; otherwise every channel is mapped
// through the curve on its own. The result is RGB. Alpha is unchanged.
func AutoLevel(opts ...OpOption) Op {
	c := newOpConfig(opts)
	sync := !c.x.noSync
	return &pixOp{name: "auto_level", params: opParams(Param{"sync_channels", sync}),
		prep: func(p *Pixmap) (func(*[4]float64), PixelFormat, bool, error) {
			var hist [256]float64
			var n float64
			toneEachPixel(p, func(px *[4]float64) {
				_, _, _, y := toneLuma8(px)
				hist[int(y)]++
				n++
			})
			var curve [256]float64
			var cdf, cmin float64
			first := true
			for i, hv := range hist {
				cdf += hv
				if hv > 0 && first {
					cmin, first = cdf, false
				}
				curve[i] = cdf
			}
			if n == cmin {
				curve = [256]float64{}
			} else {
				for i := range curve {
					curve[i] = toneClamp((curve[i]-cmin)/(n-cmin)) * 255
				}
			}
			return func(px *[4]float64) {
				r, g, b, y := toneLuma8(px)
				if sync {
					yf := 0.2126*r + 0.7152*g + 0.0722*b
					gain := 0.0
					if yf > 0 {
						gain = curve[int(y)] / math.Max(yf, 1e-9)
					}
					px[0] = math.Min(255, math.Floor(r*gain+0.5)) / 255
					px[1] = math.Min(255, math.Floor(g*gain+0.5)) / 255
					px[2] = math.Min(255, math.Floor(b*gain+0.5)) / 255
					return
				}
				px[0], px[1], px[2] = curve[int(r)]/255, curve[int(g)]/255, curve[int(b)]/255
			}, toneFormat(p.Format, RGB, p.Format.HasAlpha()), false, nil
		}}
}

type adaptiveThresholdOp struct {
	limit        float64
	upper, lower color.Color
}

// AdaptiveThreshold binarises by comparing each pixel with the mean of its
// neighbourhood (Bradley's method): a pixel whose 8-bit luma is at or below
// limit (0..1) times the mean of the window around it becomes the lower
// colour, otherwise the upper one. The window reaches s−2 pixels before and
// s+1 after the pixel, inclusive, clipped at the edge, with s = max(1, width/16).
// [WithColors] sets the colours (default white above, black below). The
// result is RGBA.
func AdaptiveThreshold(limit float64, opts ...OpOption) Op {
	c := newOpConfig(opts)
	return &adaptiveThresholdOp{limit: limit, upper: c.x.upper, lower: c.x.lower}
}

func (o *adaptiveThresholdOp) Name() string { return "adaptive_threshold" }
func (o *adaptiveThresholdOp) Params() []Param {
	return opParams(Param{"upper", opColorParam(o.upper, [4]int{255, 255, 255, 255})},
		Param{"lower", opColorParam(o.lower, [4]int{0, 0, 0, 255})}, Param{"limit", o.limit})
}

func (o *adaptiveThresholdOp) Apply(img *Image) (*Image, error) {
	if !(o.limit >= 0 && o.limit <= 1) {
		return nil, toneBad("limit must lie in 0..1")
	}
	up := opColorParam(o.upper, [4]int{255, 255, 255, 255})
	lo := opColorParam(o.lower, [4]int{0, 0, 0, 255})
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		w, _, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		pw, ph := w.Rect.Dx(), w.Rect.Dy()
		// Integral image of the 8-bit luma: window sums in four reads.
		integ := make([]float64, (pw+1)*(ph+1))
		lum := make([]float64, pw*ph)
		buf := make([][4]float64, pw)
		for y := 0; y < ph; y++ {
			toneLoad(w, y, buf)
			var run float64
			for x := range buf {
				_, _, _, l := toneLuma8(&buf[x])
				lum[y*pw+x] = l
				run += l
				integ[(y+1)*(pw+1)+x+1] = integ[y*(pw+1)+x+1] + run
			}
		}
		s := max(1, pw/16)
		dst := NewPixmap(image.Rect(0, 0, pw, ph), toneFormat(w.Format, RGB, true))
		out := make([][4]float64, pw)
		for y := 0; y < ph; y++ {
			y0, y1 := max(0, y-(s-2)), min(ph-1, y+(s+1))
			for x := 0; x < pw; x++ {
				x0, x1 := max(0, x-(s-2)), min(pw-1, x+(s+1))
				sum := integ[(y1+1)*(pw+1)+x1+1] - integ[y0*(pw+1)+x1+1] - integ[(y1+1)*(pw+1)+x0] + integ[y0*(pw+1)+x0]
				mean := sum / float64((x1-x0+1)*(y1-y0+1))
				c := up
				if lum[y*pw+x] <= o.limit*mean {
					c = lo
				}
				out[x] = [4]float64{float64(c[0]) / 255, float64(c[1]) / 255, float64(c[2]) / 255, float64(c[3]) / 255}
			}
			toneStore(dst, y, out)
		}
		return dst, nil
	})
}

type equalizeOp struct {
	method EqualizeMethod
	levels int
	clip   bool
	limit  float64
	tiles  int
}

// HistogramEqualization spreads the luminance histogram so the image uses
// the whole range. The luma (BT.709, rounded to the sample range) is binned
// into [WithEqualization] levels (default 256), each pixel gets the value
// (cdf − cdfMin)/(n − cdfMin) of its cumulative histogram scaled to full
// range, and the result is that value on all three colour channels (a gray
// image stays gray). A single occupied bin maps to 0. Alpha is unchanged.
//
// [WithEqualizeMethod] selects [EqualizeGlobal] (default), or the adaptive
// methods that equalize per tile (interpolated between tiles) or per sliding
// window; adaptive methods take at most 4096 levels. [WithClipLimit] clips
// every bin to a limit (default 350) and spreads the excess evenly.
func HistogramEqualization(opts ...OpOption) Op {
	c := newOpConfig(opts)
	o := &equalizeOp{method: c.x.eqMethod, levels: c.x.eqLevels, clip: c.x.eqClip, limit: c.x.eqLimit, tiles: c.x.eqTiles}
	if o.levels == 0 {
		o.levels = 256
	}
	if o.tiles == 0 {
		o.tiles = 8
	}
	if !c.x.eqLimitSet {
		o.limit = 350
	}
	return o
}

func (o *equalizeOp) Name() string { return "histogram_equalization" }
func (o *equalizeOp) Params() []Param {
	return opParams(Param{"method", o.method.String()}, Param{"luminance_levels", o.levels}, Param{"clip_histogram", o.clip},
		Param{"clip_limit", o.limit}, Param{"tiles", o.tiles})
}

// toneEqMap turns a histogram into the mapping bin -> output value in 0..full.
func toneEqMap(hist []float64, n float64, clip bool, limit float64, full float64, out []float64) {
	levels := len(hist)
	if clip {
		var excess float64
		for _, v := range hist {
			if v > limit {
				excess += v - limit
			}
		}
		for i, v := range hist {
			hist[i] = math.Min(v, limit) + excess/float64(levels)
		}
	}
	var cdf, cmin float64
	first := true
	for i, v := range hist {
		cdf += v
		if v > 0 && first {
			cmin, first = cdf, false
		}
		out[i] = cdf
	}
	for i := range out {
		if n == cmin {
			out[i] = 0
		} else {
			out[i] = math.Floor(toneClamp((out[i]-cmin)/(n-cmin))*full + 0.5)
		}
	}
}

func (o *equalizeOp) Apply(img *Image) (*Image, error) {
	if o.levels < 2 || o.levels > 65536 {
		return nil, toneBad("luminance levels must lie in 2..65536")
	}
	if o.clip && o.limit < 1 {
		return nil, toneBad("the clip limit must be at least 1")
	}
	if o.method != EqualizeGlobal && (o.levels > 4096 || o.tiles < 1 || o.tiles > 64) {
		return nil, toneBad("adaptive equalization takes at most 4096 levels and 1..64 tiles")
	}
	return opMapFrames(img, func(p *Pixmap) (*Pixmap, error) {
		w, restore, err := toneWorking(p)
		if err != nil {
			return nil, err
		}
		pw, ph := w.Rect.Dx(), w.Rect.Dy()
		full := 255.0
		if w.Format.Sample != Uint8 {
			full = 65535
		}
		bins := make([]int32, pw*ph)
		alpha := make([]float64, pw*ph)
		buf := make([][4]float64, pw)
		for y := 0; y < ph; y++ {
			toneLoad(w, y, buf)
			for x := range buf {
				r, g, b := math.Floor(buf[x][0]*full+0.5), math.Floor(buf[x][1]*full+0.5), math.Floor(buf[x][2]*full+0.5)
				lum := math.Floor((2126*r + 7152*g + 722*b + 5000) / 10000)
				bins[y*pw+x] = int32(math.Floor(lum/full*float64(o.levels-1) + 0.5))
				alpha[y*pw+x] = buf[x][3]
			}
		}
		vals := make([]float64, pw*ph) // output value in 0..full
		switch o.method {
		case EqualizeGlobal:
			hist := make([]float64, o.levels)
			for _, b := range bins {
				hist[b]++
			}
			m := make([]float64, o.levels)
			toneEqMap(hist, float64(len(bins)), o.clip, o.limit, full, m)
			for i, b := range bins {
				vals[i] = m[b]
			}
		case EqualizeAdaptiveTile:
			toneEqTiles(bins, vals, pw, ph, o, full)
		default:
			toneEqWindow(bins, vals, pw, ph, o, full)
		}
		model := RGB
		if w.Format.Model == Gray {
			model = Gray
		}
		dst := NewPixmap(image.Rect(0, 0, pw, ph), toneFormat(w.Format, model, w.Format.HasAlpha()))
		out := make([][4]float64, pw)
		for y := 0; y < ph; y++ {
			for x := range out {
				v := vals[y*pw+x] / full
				out[x] = [4]float64{v, v, v, alpha[y*pw+x]}
			}
			toneStore(dst, y, out)
		}
		return restore(dst)
	})
}

// toneEqTiles equalizes each tile of a tiles-by-tiles grid on its own and
// blends the four nearest tile mappings bilinearly between tile centres.
func toneEqTiles(bins []int32, vals []float64, w, h int, o *equalizeOp, full float64) {
	tx, ty := min(o.tiles, w), min(o.tiles, h)
	maps := make([][]float64, tx*ty)
	for j := 0; j < ty; j++ {
		for i := 0; i < tx; i++ {
			x0, x1, y0, y1 := w*i/tx, w*(i+1)/tx, h*j/ty, h*(j+1)/ty
			hist := make([]float64, o.levels)
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					hist[bins[y*w+x]]++
				}
			}
			m := make([]float64, o.levels)
			toneEqMap(hist, float64((x1-x0)*(y1-y0)), o.clip, o.limit, full, m)
			maps[j*tx+i] = m
		}
	}
	tw, th := float64(w)/float64(tx), float64(h)/float64(ty)
	for y := 0; y < h; y++ {
		fy := (float64(y)+0.5)/th - 0.5
		j0 := int(math.Floor(fy))
		wy := fy - float64(j0)
		j1 := min(j0+1, ty-1)
		j0 = max(j0, 0)
		for x := 0; x < w; x++ {
			fx := (float64(x)+0.5)/tw - 0.5
			i0 := int(math.Floor(fx))
			wx := fx - float64(i0)
			i1 := min(i0+1, tx-1)
			i0 = max(i0, 0)
			b := bins[y*w+x]
			top := maps[j0*tx+i0][b]*(1-wx) + maps[j0*tx+i1][b]*wx
			bot := maps[j1*tx+i0][b]*(1-wx) + maps[j1*tx+i1][b]*wx
			vals[y*w+x] = math.Floor(top*(1-wy) + bot*wy + 0.5)
		}
	}
}

// toneEqWindow equalizes each pixel against the histogram of the window
// around it, kept incrementally along each row.
func toneEqWindow(bins []int32, vals []float64, w, h int, o *equalizeOp, full float64) {
	r := max(2, min(w, h)/(2*o.tiles))
	for y := 0; y < h; y++ {
		y0, y1 := max(0, y-r), min(h-1, y+r)
		hist := make([]float64, o.levels)
		var n float64
		add := func(x int, sign float64) {
			for yy := y0; yy <= y1; yy++ {
				hist[bins[yy*w+x]] += sign
			}
			n += sign * float64(y1-y0+1)
		}
		for x := 0; x <= min(w-1, r); x++ {
			add(x, 1)
		}
		for x := 0; x < w; x++ {
			if x > 0 {
				if x+r < w {
					add(x+r, 1)
				}
				if x-r-1 >= 0 {
					add(x-r-1, -1)
				}
			}
			b := int(bins[y*w+x])
			var cdf, cmin float64
			first := true
			wh := hist
			if o.clip {
				wh = append([]float64(nil), hist...)
				var excess float64
				for _, v := range wh {
					if v > o.limit {
						excess += v - o.limit
					}
				}
				for i, v := range wh {
					wh[i] = math.Min(v, o.limit) + excess/float64(o.levels)
				}
			}
			var at float64
			for i, v := range wh {
				cdf += v
				if v > 0 && first {
					cmin, first = cdf, false
				}
				if i == b {
					at = cdf
				}
			}
			if n == cmin {
				vals[y*w+x] = 0
			} else {
				vals[y*w+x] = math.Floor(toneClamp((at-cmin)/(n-cmin))*full + 0.5)
			}
		}
	}
}
