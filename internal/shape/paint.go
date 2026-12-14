package shape

import (
	"encoding/binary"

	"recursiveai.org/go/oneimage/internal/raster"
)

// BlendPixel8 composites the colour cs (alpha as, already scaled by the
// opacity) over the NRGBA pixel d with coverage c.
func BlendPixel8(d []uint8, cs *[4]float32, as, c float32) {
	if as >= 1 && c >= 1 {
		d[0], d[1], d[2], d[3] = Byte8(cs[0]), Byte8(cs[1]), Byte8(cs[2]), 255
		return
	}
	if d[3] == 0 {
		// Over a transparent pixel the result is the source colour at
		// alpha c*as; the general formula below reaches the same bytes
		// through a multiply and a divide by the same factor.
		a := c * as
		if !(a > 0) {
			return
		}
		d[0], d[1], d[2], d[3] = Byte8(cs[0]), Byte8(cs[1]), Byte8(cs[2]), Byte8(a)
		return
	}
	if c >= 1 && d[3] == 255 && as > 0 {
		// A translucent colour fully covering an opaque pixel composites as
		// 8-bit premultiplied source-over (Compositing and Blending 1,
		// section 5.1): the source and the attenuated backdrop are each
		// rounded to a byte, so a stack of translucent layers lands on the
		// same bytes as an engine that stores them that way.
		pa := Byte8(as)
		inv := 255 - uint32(pa)
		for k := 0; k < 3; k++ {
			ps := uint32(Byte8(cs[k] * as))
			d[k] = uint8(min(ps+(uint32(d[k])*inv+127)/255, 255))
		}
		return
	}
	ab := float32(d[3]) * (1.0 / 255)
	ao := as + ab*(1-as)
	a := ab + c*(ao-ab)
	if !(a > 0) {
		d[0], d[1], d[2], d[3] = 0, 0, 0, 0
		return
	}
	wb := ab * (1 - as)
	inv := 1 / a
	for k := 0; k < 3; k++ {
		cb := float32(d[k]) * (1.0 / 255)
		pb := cb * ab
		co := as*cs[k] + wb*cb
		d[k] = Byte8((pb + c*(co-pb)) * inv)
	}
	d[3] = Byte8(a)
}

// Byte8 rounds a 0..1 value to a byte, half up, clamping.
func Byte8(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

// SolidRow lays the solid colour cs (alpha as, already scaled by the
// opacity) over a row of NRGBA bytes, one coverage value a pixel.
func SolidRow(row []uint8, cov []float32, cs *[4]float32, as float32) {
	// Under a solid colour a fully covered pixel is a function of the pixel
	// beneath it alone, and flat areas repeat the same pixel, so the result
	// for the previous one is reused when the pixel is the same again.
	var memoIn, memoOut uint32
	memo := false
	n := min(len(cov), len(row)/4)
	// An opaque colour over full coverage is the colour itself.
	opaque := as >= 1
	var solid uint32
	if opaque {
		solid = uint32(Byte8(cs[0])) | uint32(Byte8(cs[1]))<<8 | uint32(Byte8(cs[2]))<<16 | 255<<24
	}
	for i := 0; i < n; i++ {
		c := cov[i]
		if c <= 0 {
			continue
		}
		d := row[4*i : 4*i+4 : 4*i+4]
		if opaque && c >= 1 {
			binary.LittleEndian.PutUint32(d, solid)
			continue
		}
		if c == 1 {
			in := binary.LittleEndian.Uint32(d)
			if memo && in == memoIn {
				binary.LittleEndian.PutUint32(d, memoOut)
				continue
			}
			BlendPixel8(d, cs, as, c)
			memoIn, memoOut, memo = in, binary.LittleEndian.Uint32(d), true
			continue
		}
		BlendPixel8(d, cs, as, c)
	}
}

// SolidLive is SolidRow for a row whose coverage is known to be zero outside
// the blocks set in live (the bits of [raster.Rasterizer.Live]); row and cov
// start at the same column. Neighbouring blocks are painted as one run. When
// the colour is opaque, the blocks set in full (the bits of
// [raster.Rasterizer.Full], or nil) are all coverage 1 and are stored without
// looking at cov.
func SolidLive(row []uint8, cov []float32, live, full []uint64, cs *[4]float32, as float32) {
	nw := len(cov)
	nblk := (nw + 2 + 1<<raster.BlockShift - 1) >> raster.BlockShift
	if as < 1 {
		full = nil
	}
	var solid uint32
	if full != nil {
		solid = uint32(Byte8(cs[0])) | uint32(Byte8(cs[1]))<<8 | uint32(Byte8(cs[2]))<<16 | 255<<24
	}
	for b := 0; b < nblk; {
		if live[b>>6]>>(b&63)&1 == 0 {
			b++
			continue
		}
		if full != nil && full[b>>6]>>(b&63)&1 != 0 {
			e := b + 1
			for e < nblk && full[e>>6]>>(e&63)&1 != 0 {
				e++
			}
			lo, hi := b<<raster.BlockShift, min(e<<raster.BlockShift, nw)
			for i := lo; i < hi; i++ {
				binary.LittleEndian.PutUint32(row[4*i:], solid)
			}
			b = e
			continue
		}
		e := b + 1
		for e < nblk && live[e>>6]>>(e&63)&1 != 0 && (full == nil || full[e>>6]>>(e&63)&1 == 0) {
			e++
		}
		lo, hi := b<<raster.BlockShift, min(e<<raster.BlockShift, nw)
		if lo < hi {
			SolidRow(row[4*lo:4*hi], cov[lo:hi], cs, as)
		}
		b = e
	}
}
