package oneimage

import "image"

// Conversion of the decoded component planes to pixels: chroma upsampling
// (libjpeg's triangle filter for 2:1, replication otherwise) and the colour
// transform of JFIF (T.871) and Adobe's APP14 note.

type jpegColor uint8

const (
	jcGray jpegColor = iota
	jcRGB
	jcYCbCr
	jcCMYK
	jcYCCK
)

func (d *jpegDec) colorSpace() jpegColor {
	if d.tiffMode {
		switch len(d.comps) {
		case 1:
			return jcGray
		case 3:
			if d.tiffRGB {
				return jcRGB
			}
			return jcYCbCr
		}
		return jcCMYK
	}
	switch len(d.comps) {
	case 1:
		return jcGray
	case 3:
		switch {
		case d.jfif != nil:
			return jcYCbCr
		case d.adobe:
			if d.adobeTfm == 0 {
				return jcRGB
			}
			return jcYCbCr
		case d.comps[0].id == 'R' && d.comps[1].id == 'G' && d.comps[2].id == 'B':
			return jcRGB
		}
		return jcYCbCr
	}
	if d.adobe && d.adobeTfm != 0 {
		return jcYCCK
	}
	return jcCMYK
}

func (d *jpegDec) output() (*Pixmap, error) {
	cs := d.colorSpace()
	var pf PixelFormat
	switch cs {
	case jcGray:
		pf = Gray8
		if d.prec > 8 {
			pf = Gray16
		}
	case jcRGB, jcYCbCr:
		pf = RGB8
		if d.prec > 8 {
			pf = RGB16
		}
	default:
		pf = CMYK8
	}
	rw, rh := d.region.Dx(), d.region.Dy()
	if err := d.lim.CheckFrameBytes(jpegName, rw, rh, pf.BytesPerPixel()); err != nil {
		return nil, err
	}
	pm := NewPixmap(image.Rect(0, 0, rw, rh), pf)
	if d.prec > 8 {
		var planes [4][]uint16
		for i := range d.comps {
			planes[i] = d.comps[i].p16
		}
		jpegOutput(d, cs, planes, pm.Pix16, pm.Stride, 12)
	} else {
		var planes [4][]uint8
		for i := range d.comps {
			planes[i] = d.comps[i].p8
		}
		jpegOutput(d, cs, planes, pm.Pix8, pm.Stride, 8)
	}
	return pm, nil
}

func jpegOutput[T jpegSample](d *jpegDec, cs jpegColor, planes [4][]T, dst []T, stride int, bits uint) {
	n := len(d.comps)
	x0, x1 := d.region.Min.X, d.region.Max.X
	rw := x1 - x0
	fancy := d.scale < 8
	center := int32(1) << (bits - 1)
	maxv := int32(1)<<bits - 1
	inverted := d.adobe
	// Output rows only read the planes, so bands of rows run side by side.
	rh := d.region.Dy()
	parallelRows(d.lim.Parallelism, rh, int64(rh)*int64(rw)*int64(n), func(lo, hi int) {
		var rows [4][]T
		for i := 0; i < n; i++ {
			rows[i] = make([]T, rw, rw+1) // one spare: upsampling writes whole pairs
		}
		tmp := make([]int32, rw/2+4+d.comps[0].cw)
		for y := d.region.Min.Y + lo; y < d.region.Min.Y+hi; y++ {
			for i := 0; i < n; i++ {
				c := &d.comps[i]
				jpegUpRow(c, planes[i], y, x0, x1, rows[i], tmp, fancy)
			}
			out := dst[(y-d.region.Min.Y)*stride : (y-d.region.Min.Y)*stride+rw*outChannels(cs)]
			switch cs {
			case jcGray:
				if bits == 8 {
					copy(out, rows[0])
				} else {
					for x, v := range rows[0] {
						out[x] = T(uint32(v)<<4 | uint32(v)>>8)
					}
				}
			case jcRGB:
				if bits == 8 {
					interleave3(any(out).([]uint8), any(rows[0]).([]uint8), any(rows[1]).([]uint8), any(rows[2]).([]uint8))
					continue
				}
				for x := 0; x < rw; x++ {
					r, g, b := int32(rows[0][x]), int32(rows[1][x]), int32(rows[2][x])
					out[3*x], out[3*x+1], out[3*x+2] = T(widen(r, bits)), T(widen(g, bits)), T(widen(b, bits))
				}
			case jcYCbCr:
				if bits == 8 {
					ycc8Row(any(out).([]uint8), any(rows[0]).([]uint8), any(rows[1]).([]uint8), any(rows[2]).([]uint8))
					continue
				}
				for x := 0; x < rw; x++ {
					r, g, b := yccToRGB(int32(rows[0][x]), int32(rows[1][x])-center, int32(rows[2][x])-center, maxv)
					out[3*x], out[3*x+1], out[3*x+2] = T(widen(r, bits)), T(widen(g, bits)), T(widen(b, bits))
				}
			case jcCMYK:
				for x := 0; x < rw; x++ {
					c, m, yy, k := int32(rows[0][x]), int32(rows[1][x]), int32(rows[2][x]), int32(rows[3][x])
					if inverted {
						c, m, yy, k = 255-c, 255-m, 255-yy, 255-k
					}
					out[4*x], out[4*x+1], out[4*x+2], out[4*x+3] = T(c), T(m), T(yy), T(k)
				}
			case jcYCCK:
				// Y, Cb, Cr give the inverted C, M, Y as 255 minus RGB, so the
				// ink amounts are R, G and B themselves.
				for x := 0; x < rw; x++ {
					r, g, b := yccToRGB(int32(rows[0][x]), int32(rows[1][x])-center, int32(rows[2][x])-center, maxv)
					k := 255 - int32(rows[3][x])
					out[4*x], out[4*x+1], out[4*x+2], out[4*x+3] = T(r), T(g), T(b), T(k)
				}
			}
		}
	})
}

func outChannels(cs jpegColor) int {
	switch cs {
	case jcGray:
		return 1
	case jcRGB, jcYCbCr:
		return 3
	}
	return 4
}

// widen maps a sample of the given depth to the pixmap's: 8 bits as is, 12
// bits to 16 as v*16 + v/256 so that 4095 becomes 65535.
func widen(v int32, bits uint) int32 {
	if bits == 8 {
		return v
	}
	return v<<4 | v>>8
}

// yccToRGB is the YCbCr to RGB conversion of JFIF (T.871 7), in 16-bit fixed
// point with rounding; cb and cr are already centred.
func yccToRGB(y, cb, cr, maxv int32) (r, g, b int32) {
	r = y + (91881*cr+32768)>>16
	g = y + (-22554*cb-46802*cr+32768)>>16
	b = y + (116130*cb+32768)>>16
	return clampI32(r, maxv), clampI32(g, maxv), clampI32(b, maxv)
}

// jpegUpRow produces output columns x0..x1 of output row y of one component.
func jpegUpRow[T jpegSample](c *jpegComp, plane []T, y, x0, x1 int, dst []T, tmp []int32, fancy bool) {
	rowAt := func(r int) []T {
		if r < 0 {
			r = 0
		} else if r >= c.ch {
			r = c.ch - 1
		}
		return plane[r*c.pstride : r*c.pstride+c.cw]
	}
	switch {
	case c.hf == 1 && c.vf == 1:
		copy(dst, rowAt(y)[x0:x1])
	case fancy && c.hf == 2 && c.vf == 1 && c.cw > 2:
		src := rowAt(y)
		last := c.cw - 1
		if x0 == 0 && x1 >= 2*c.cw-1 {
			up2h(dst, src)
			break
		}
		for x := x0; x < x1; x++ {
			i := x >> 1
			if x&1 == 0 {
				im := max(i-1, 0)
				dst[x-x0] = T((3*int32(src[i]) + int32(src[im]) + 1) >> 2)
			} else {
				ip := min(i+1, last)
				dst[x-x0] = T((3*int32(src[i]) + int32(src[ip]) + 2) >> 2)
			}
		}
	case fancy && c.hf == 2 && c.vf == 2 && c.cw > 2:
		i := y >> 1
		o := i + 1
		if y&1 == 0 {
			o = i - 1
		}
		r0, r1 := rowAt(i), rowAt(o)
		jlo := max(0, x0>>1-1)
		jhi := min(c.cw-1, (x1-1)>>1+1)
		cs := tmp[:jhi-jlo+1]
		for j := jlo; j <= jhi; j++ {
			cs[j-jlo] = 3*int32(r0[j]) + int32(r1[j])
		}
		if x0 == 0 && x1 >= 2*c.cw-1 {
			up2hv(dst, cs)
			break
		}
		last := c.cw - 1
		for x := x0; x < x1; x++ {
			j := x >> 1
			if x&1 == 0 {
				jm := max(j-1, 0)
				dst[x-x0] = T((3*cs[j-jlo] + cs[jm-jlo] + 8) >> 4)
			} else {
				jp := min(j+1, last)
				dst[x-x0] = T((3*cs[j-jlo] + cs[jp-jlo] + 7) >> 4)
			}
		}
	case fancy && c.hf == 1 && c.vf == 2:
		i := y >> 1
		o := i + 1
		bias := int32(2)
		if y&1 == 0 {
			o = i - 1
			bias = 1
		}
		r0, r1 := rowAt(i), rowAt(o)
		for x := x0; x < x1; x++ {
			dst[x-x0] = T((3*int32(r0[x]) + int32(r1[x]) + bias) >> 2)
		}
	default:
		r := rowAt(y / c.vf)
		last := c.cw - 1
		for x := x0; x < x1; x++ {
			dst[x-x0] = r[min(x/c.hf, last)]
		}
	}
}

// Tables of the 8-bit YCbCr to RGB conversion, the 16-bit fixed-point products
// of yccToRGB for every possible chroma value.
var yccCrR, yccCbB, yccCrG, yccCbG [256]int32

func init() {
	for i := range yccCrR {
		x := int32(i) - 128
		yccCrR[i] = (91881*x + 32768) >> 16
		yccCbB[i] = (116130*x + 32768) >> 16
		yccCrG[i] = -46802 * x
		yccCbG[i] = -22554*x + 32768
	}
}

func clamp8(v int32) uint8 {
	if uint32(v) > 255 {
		if v < 0 {
			return 0
		}
		return 255
	}
	return uint8(v)
}

// ycc8Row converts one row of 8-bit YCbCr to interleaved RGB.
func ycc8Row(out, yy, cb, cr []uint8) {
	n := len(yy)
	cb, cr = cb[:n], cr[:n]
	out = out[:3*n]
	for x := 0; x < n; x++ {
		y, u, v := int32(yy[x]), cb[x], cr[x]
		o := out[3*x : 3*x+3 : 3*x+3]
		o[0] = clamp8(y + yccCrR[v])
		o[1] = clamp8(y + (yccCbG[u]+yccCrG[v])>>16)
		o[2] = clamp8(y + yccCbB[u])
	}
}

func interleave3(out, r, g, b []uint8) {
	n := len(r)
	g, b = g[:n], b[:n]
	out = out[:3*n]
	for x := 0; x < n; x++ {
		o := out[3*x : 3*x+3 : 3*x+3]
		o[0], o[1], o[2] = r[x], g[x], b[x]
	}
}

// up2h doubles a row with the triangle filter (libjpeg's h2v1 fancy
// upsampling); dst holds exactly 2*len(src) samples. The first and last
// outputs replicate the edge sample.
func up2h[T jpegSample](dst, src []T) {
	n := len(src)
	dst = dst[:2*n]
	dst[0] = src[0]
	dst[1] = T((3*int32(src[0]) + int32(src[1]) + 2) >> 2)
	for j := 1; j < n-1; j++ {
		v := 3 * int32(src[j])
		dst[2*j] = T((v + int32(src[j-1]) + 1) >> 2)
		dst[2*j+1] = T((v + int32(src[j+1]) + 2) >> 2)
	}
	dst[2*n-2] = T((3*int32(src[n-1]) + int32(src[n-2]) + 1) >> 2)
	dst[2*n-1] = src[n-1]
}

// up2hv is the h2v2 case: cs holds 3*near+far for each source column, and
// every output is (3*this + neighbour + 8 or 7) / 16, the ends replicating.
func up2hv[T jpegSample](dst []T, cs []int32) {
	n := len(cs)
	dst = dst[:2*n]
	dst[0] = T((4*cs[0] + 8) >> 4)
	dst[1] = T((3*cs[0] + cs[1] + 7) >> 4)
	for j := 1; j < n-1; j++ {
		v := 3 * cs[j]
		dst[2*j] = T((v + cs[j-1] + 8) >> 4)
		dst[2*j+1] = T((v + cs[j+1] + 7) >> 4)
	}
	dst[2*n-2] = T((3*cs[n-1] + cs[n-2] + 8) >> 4)
	dst[2*n-1] = T((4*cs[n-1] + 7) >> 4)
}
