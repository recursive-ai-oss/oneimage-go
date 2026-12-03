package psd

import (
	"encoding/binary"
	"sync"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/par"
)

// unmatteLUT8[a][c] is colour c blended with white under alpha a, turned back
// into a straight colour: (c - 255(1-a/255)) / (a/255), rounded and clamped.
// The table is built with the same arithmetic unmatteRows uses, so both give
// the same bytes.
var (
	unmatteLUT8     *[256][256]uint8
	unmatteLUT8Once sync.Once
)

func unmatteTable() *[256][256]uint8 {
	unmatteLUT8Once.Do(func() {
		t := new([256][256]uint8)
		for a := 1; a < 255; a++ {
			for c := 0; c < 256; c++ {
				v := (float64(c) - 255*(1-float64(a)/255)) / (float64(a) / 255)
				t[a][c] = uint8(max(0, min(255, int(v+0.5))))
			}
		}
		for c := 0; c < 256; c++ {
			t[255][c] = uint8(c)
		}
		unmatteLUT8 = t
	})
	return unmatteLUT8
}

// mergedRLEFast reads the usual large case, an 8-bit RGB merged image stored
// as PackBits rows, straight into the interleaved pixmap: each worker unpacks
// one row of every channel into a small scratch buffer and writes the pixels
// (removing the white matte on the way) while the row is still in cache.
// ok is false when the file is not that case and the general path applies.
func (p *parsed) mergedRLEFast(lim Limits, ilim oneimage.Limits, unmatte bool) (pm *oneimage.Pixmap, ok bool, err error) {
	h := p.hdr
	if h.mode != ModeRGB || h.depth != 8 || len(p.image) < 2 || binary.BigEndian.Uint16(p.image) != 1 || h.channels < 3 {
		return nil, false, nil
	}
	if int64(h.w)*int64(h.h) < 1<<18 {
		return nil, false, nil // small images take the general path
	}
	lay, err := p.mergedLayout(lim, ilim)
	if err != nil {
		return nil, true, err
	}
	need := lay.need
	cs := 2
	if h.large {
		cs = 4
	}
	d := lay.data
	rows := int64(h.channels) * int64(h.h)
	if int64(len(d)) < rows*int64(cs) {
		return nil, true, fmtErr("the run-length image data ends inside its row counts")
	}
	// Row offsets of every channel, checked against the data as they grow.
	offs := make([]int64, need*(h.h+1))
	pos := rows * int64(cs)
	for c := 0; c < need; c++ {
		o := offs[c*(h.h+1) : (c+1)*(h.h+1)]
		o[0] = pos
		for y := 0; y < h.h; y++ {
			i := int64(c*h.h+y) * int64(cs)
			var n int64
			if h.large {
				n = int64(binary.BigEndian.Uint32(d[i:]))
			} else {
				n = int64(binary.BigEndian.Uint16(d[i:]))
			}
			pos += n
			if pos > int64(len(d)) {
				return nil, true, fmtErr("a run-length row runs past the image data")
			}
			o[y+1] = pos
		}
	}
	f := oneimage.RGB8
	if lay.hasAlpha {
		f = oneimage.NRGBA8
	}
	pm = oneimage.NewPixmap(image16rect(h.w, h.h), f)
	k := f.Channels()
	w, rb := h.w, lay.rb
	var lut *[256][256]uint8
	if lay.hasAlpha && unmatte {
		lut = unmatteTable()
	}
	var mu sync.Mutex
	badRow, bad := h.h, error(nil)
	par.Rows(parWorkers(p.par), h.h, lay.plane*int64(need), func(lo, hi int) {
		scratch := make([]byte, need*rb)
		for y := lo; y < hi; y++ {
			var rowErr error
			for c := 0; c < need && rowErr == nil; c++ {
				o := offs[c*(h.h+1):]
				rowErr = unpackBits(scratch[c*rb:(c+1)*rb], d[o[y]:o[y+1]])
			}
			if rowErr != nil {
				mu.Lock()
				if y < badRow {
					badRow, bad = y, rowErr
				}
				mu.Unlock()
				return
			}
			r, g, b := scratch[:w], scratch[rb:rb+w], scratch[2*rb:2*rb+w]
			dst := pm.Pix8[y*w*k : (y+1)*w*k]
			if !lay.hasAlpha {
				psdPackRGB(dst, r, g, b)
			} else {
				psdPackRGBA(dst, r, g, b, scratch[3*rb:3*rb+w], lut)
			}
		}
	})
	if bad != nil {
		return nil, true, bad
	}
	return pm, true, nil
}

// psdPackRGB interleaves three rows into dst (three bytes a pixel).
func psdPackRGB(dst, r, g, b []byte) {
	n := len(r)
	g, b = g[:n], b[:n]
	for x := 0; x < n; x++ {
		d := dst[:3]
		d[0], d[1], d[2] = r[x], g[x], b[x]
		dst = dst[3:]
	}
}

// psdPackRGBA interleaves four rows into dst (four bytes a pixel). With a
// table, colours are taken back from the white matte under partial alpha.
func psdPackRGBA(dst, r, g, b, a []byte, lut *[256][256]uint8) {
	n := len(r)
	g, b, a = g[:n], b[:n], a[:n]
	if lut == nil {
		for x := 0; x < n; x++ {
			d := dst[:4]
			d[0], d[1], d[2], d[3] = r[x], g[x], b[x], a[x]
			dst = dst[4:]
		}
		return
	}
	for x := 0; x < n; x++ {
		d := dst[:4]
		dst = dst[4:]
		switch al := a[x]; al {
		case 255:
			d[0], d[1], d[2], d[3] = r[x], g[x], b[x], 255
		case 0:
			d[0], d[1], d[2], d[3] = 0, 0, 0, 0
		default:
			t := &lut[al]
			d[0], d[1], d[2], d[3] = t[r[x]], t[g[x]], t[b[x]], al
		}
	}
}
