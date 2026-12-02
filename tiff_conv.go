package oneimage

import (
	"encoding/binary"
	"math"
)

// Conversion of decoded TIFF sample rows to the output pixmap (TIFF 6.0
// section 6 for the colour models, section 8 for the colour map).

type tiffConv struct {
	p     *tiffPage
	w     *tiffWork
	nsc   int // samples per pixel in the chunk's rows
	plane int
}

// tiffUnpack reads count samples of bps bits (1 to 16) starting at bit
// position start of src, most significant bit first, into vals.
func tiffUnpack(vals []uint16, src []byte, start, count, bps int, bo binary.ByteOrder) {
	switch bps {
	case 8:
		s := src[start/8 : start/8+count]
		for i, v := range s {
			vals[i] = uint16(v)
		}
	case 16:
		s := src[start/8 : start/8+2*count]
		for i := range vals[:count] {
			vals[i] = bo.Uint16(s[2*i:])
		}
	case 1, 2, 4:
		mask := byte(1)<<uint(bps) - 1
		for i := 0; i < count; i++ {
			bit := start + i*bps
			vals[i] = uint16(src[bit>>3] >> uint(8-bps-bit&7) & mask)
		}
	default:
		for i := 0; i < count; i++ {
			bit := start + i*bps
			var v uint32
			for got := 0; got < bps; {
				b := uint32(src[bit>>3])
				avail := 8 - bit&7
				take := min(avail, bps-got)
				v = v<<uint(take) | b>>uint(avail-take)&(1<<uint(take)-1)
				got += take
				bit += take
			}
			vals[i] = uint16(v)
		}
	}
}

func (c *tiffConv) row(pm *Pixmap, src []byte, ca, cb, dx, dy, cw int) {
	p := c.p
	n := cb - ca
	oc := p.oc
	if p.float {
		c.rowFloat(pm, src, ca, cb, dx, dy)
		return
	}
	if p.direct {
		switch {
		case p.bps == 8:
			o := dy*pm.Stride + (dx+ca)*oc
			copy(pm.Pix8[o:o+n*oc], src[ca*oc:cb*oc])
			return
		case p.bps == 16:
			o := dy*pm.Stride + (dx+ca)*oc
			s := src[ca*oc*2 : cb*oc*2]
			d := pm.Pix16[o : o+n*oc]
			bo := p.f.bo
			for i := range d {
				d[i] = bo.Uint16(s[2*i:])
			}
			return
		}
	}
	nsc := c.nsc
	if cap(c.w.vals) < n*nsc {
		c.w.vals = make([]uint16, n*nsc)
	}
	vals := c.w.vals[:n*nsc]
	tiffUnpack(vals, src, ca*nsc*p.bps, n*nsc, p.bps, p.f.bo)
	o := dy*pm.Stride + (dx+ca)*oc
	if pm.Pix8 != nil {
		tiffScatter(c, pm.Pix8[o:o+n*oc], vals, n)
	} else {
		tiffScatter(c, pm.Pix16[o:o+n*oc], vals, n)
	}
}

func tiffLut(l []uint16, v uint16) uint16 {
	if l == nil {
		return v
	}
	return l[v]
}

func tiffScatter[T uint8 | uint16](c *tiffConv, dst []T, vals []uint16, n int) {
	p := c.p
	oc := p.oc
	nsc := c.nsc
	if p.planes > 1 {
		// One plane: its samples go to one channel (or the palette colours).
		switch {
		case p.pal != nil && c.plane == 0:
			for i := 0; i < n; i++ {
				col := &p.pal[vals[i]]
				dst[i*oc], dst[i*oc+1], dst[i*oc+2] = T(col[0]), T(col[1]), T(col[2])
			}
		case c.plane == p.alphaSample:
			for i := 0; i < n; i++ {
				dst[i*oc+oc-1] = T(tiffLut(p.lutA, vals[i]))
			}
		case c.plane < p.nColor && p.pal == nil:
			for i := 0; i < n; i++ {
				dst[i*oc+c.plane] = T(tiffLut(p.lutC, vals[i]))
			}
		}
		return
	}
	for i := 0; i < n; i++ {
		v := vals[i*nsc : i*nsc+nsc]
		d := dst[i*oc : i*oc+oc]
		if p.pal != nil && !p.keepIndexed {
			col := &p.pal[v[0]]
			d[0], d[1], d[2] = T(col[0]), T(col[1]), T(col[2])
		} else {
			for k := 0; k < p.nColor; k++ {
				d[k] = T(tiffLut(p.lutC, v[k]))
			}
		}
		if p.alphaSample >= 0 {
			d[oc-1] = T(tiffLut(p.lutA, v[p.alphaSample]))
		}
	}
}

func (c *tiffConv) rowFloat(pm *Pixmap, src []byte, ca, cb, dx, dy int) {
	p := c.p
	n := cb - ca
	oc := p.oc
	nsc := c.nsc
	if cap(c.w.fvals) < n*nsc {
		c.w.fvals = make([]float32, n*nsc)
	}
	fv := c.w.fvals[:n*nsc]
	var bo binary.ByteOrder = p.f.bo
	if p.Predictor == 3 {
		bo = binary.BigEndian // the byte planes of Technical Note 3 are most significant first
	}
	s := src[ca*nsc*4 : cb*nsc*4]
	for i := range fv {
		fv[i] = math.Float32frombits(bo.Uint32(s[4*i:]))
	}
	o := dy*pm.Stride + (dx+ca)*oc
	dst := pm.PixF[o : o+n*oc]
	if p.planes > 1 {
		ch := -1
		switch {
		case c.plane == p.alphaSample:
			ch = oc - 1
		case c.plane < p.nColor:
			ch = c.plane
		}
		if ch >= 0 {
			for i := 0; i < n; i++ {
				dst[i*oc+ch] = fv[i]
			}
		}
		return
	}
	for i := 0; i < n; i++ {
		for k := 0; k < p.nColor; k++ {
			dst[i*oc+k] = fv[i*nsc+k]
		}
		if p.alphaSample >= 0 {
			dst[i*oc+oc-1] = fv[i*nsc+p.alphaSample]
		}
	}
}
