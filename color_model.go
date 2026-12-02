package oneimage

// colorRead64 reads the sample at offset o in its nominal range: integers scale to
// 0..1, halves and floats are taken as stored.
func (p *Pixmap) colorRead64(o int) float64 {
	switch p.Format.Sample {
	case Uint8:
		return float64(p.Pix8[o]) / 255
	case Uint16:
		return float64(p.Pix16[o]) / 65535
	case Float16:
		return float64(halfToFloat32(p.Pix16[o]))
	}
	return float64(p.PixF[o])
}

// colorWrite64 stores v: integers round half up and clamp, floats keep the value.
func (p *Pixmap) colorWrite64(o int, v float64) {
	switch p.Format.Sample {
	case Uint8:
		p.Pix8[o] = uint8(colorClamp01(v)*255 + 0.5)
	case Uint16:
		p.Pix16[o] = uint16(colorClamp01(v)*65535 + 0.5)
	case Float16:
		p.Pix16[o] = float32ToHalf(float32(v))
	default:
		p.PixF[o] = float32(v)
	}
}

func colorClamp01(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// labScale maps between a Lab channel in natural units and the 0..1 range an
// integer or half sample holds (ICC v4 encoding: L/100, (a+128)/255).
func colorLabToUnit(c int, v float64) float64 {
	if c == 0 {
		return v / 100
	}
	return (v + 128) / 255
}

func colorLabFromUnit(c int, v float64) float64 {
	if c == 0 {
		return v * 100
	}
	return v*255 - 128
}

// convertManaged converts between formats when a CMYK or Lab model is on
// either side. Between models it goes through the default profiles of both
// (relative colorimetric intent, black point compensation on), so CMYK and
// Lab give colour-managed results; gray and RGB meet in the profiles' common
// space, not by Rec. 709 luma. Within one model only the sample type and the
// alpha mode change.
func (p *Pixmap) convertManaged(f PixelFormat) (*Pixmap, error) {
	if p.Format.Model == f.Model {
		return p.convertSameModel(f), nil
	}
	mid := p
	if p.Format.Sample != Float32 || p.Format.Alpha == AlphaPremultiplied {
		mf := PixelFormat{p.Format.Model, Float32, p.Format.Alpha}
		if mf.Alpha == AlphaPremultiplied {
			mf.Alpha = AlphaStraight
		}
		mid = p.convertSameModel(mf)
	}
	src, dst := DefaultProfile(p.Format.Model), DefaultProfile(f.Model)
	q, err := mid.ConvertColor(src, dst)
	if err != nil {
		return nil, err
	}
	// q is Float32 in the target model with the source's alpha mode.
	return q.convertSameModel(f), nil
}

// convertSameModel changes sample type and alpha mode only.
func (p *Pixmap) convertSameModel(f PixelFormat) *Pixmap {
	if p.Format == f {
		return p
	}
	q := NewPixmap(p.Rect, f)
	sf := p.Format
	n := sf.Model.colorChannels()
	sc, dc := sf.Channels(), f.Channels()
	w, h := p.Rect.Dx(), p.Rect.Dy()
	lab := sf.Model == Lab
	for y := 0; y < h; y++ {
		so, do := y*p.Stride, y*q.Stride
		for x := 0; x < w; x++ {
			sb, db := so+x*sc, do+x*dc
			a := 1.0
			if sf.HasAlpha() {
				a = p.colorRead64(sb + n)
			}
			for c := 0; c < n; c++ {
				v := p.colorRead64(sb + c)
				if lab && sf.Sample != Float32 {
					v = colorLabFromUnit(c, v)
				}
				if sf.Alpha == AlphaPremultiplied {
					if a > 0 {
						v /= a
					} else {
						v = 0
					}
				}
				if f.Alpha == AlphaPremultiplied {
					v *= a
				}
				if lab && f.Sample != Float32 {
					v = colorLabToUnit(c, v)
				}
				q.colorWrite64(db+c, v)
			}
			if f.HasAlpha() {
				q.colorWrite64(db+n, a)
			}
		}
	}
	return q
}
