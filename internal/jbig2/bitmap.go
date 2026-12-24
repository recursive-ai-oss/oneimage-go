package jbig2

// bitmap is a bilevel image held one byte per pixel (0 or 1): the decoding
// procedures read neighbouring pixels at every step, and a byte per pixel
// keeps that simple. The page itself is packed (see page.go).
type bitmap struct {
	w, h int
	pix  []byte
}

func (b *bitmap) get(x, y int) byte {
	if uint(x) < uint(b.w) && uint(y) < uint(b.h) {
		return b.pix[y*b.w+x]
	}
	return 0
}

// budget tracks the work a stream may still ask for.
type budget struct {
	lim       Limits
	decoded   int64
	retained  int64
	instances int64
	placed    int64
}

// count adds n to the symbol instances of the stream.
func (bd *budget) count(n int) error {
	bd.instances += int64(n)
	if bd.instances > bd.lim.MaxInstances {
		return limitErr("too many symbol instances")
	}
	return nil
}

// place counts the pixels of n bitmaps about to be drawn, each of size
// pixels. A few bytes can name many large ones over the same place.
func (bd *budget) place(n, size int64) error {
	if size > 0 && n > (bd.lim.MaxPlacedPixels-bd.placed)/size {
		return limitErr("too many pixels placed")
	}
	bd.placed += n * size
	return nil
}

// alloc returns a zeroed bitmap, refusing sizes beyond the limits before
// allocating. symbol selects the per-symbol pixel bound; regions are bound by
// the page limit.
func (bd *budget) alloc(w, h int, symbol bool) (*bitmap, error) {
	if w < 0 || h < 0 {
		return nil, formatErr("negative bitmap size")
	}
	n := int64(w) * int64(h)
	max := bd.lim.MaxPagePixels
	if symbol {
		max = bd.lim.MaxSymbolPixels
	}
	if n > max {
		return nil, limitErr("bitmap is too large")
	}
	bd.decoded += n
	if bd.decoded > bd.lim.MaxDecodedPixels {
		return nil, limitErr("total decoded pixels exceed the limit")
	}
	return &bitmap{w: w, h: h, pix: make([]byte, n)}, nil
}

// combine draws src onto dst with its top left at (x, y) using operator op
// (0 OR, 1 AND, 2 XOR, 3 XNOR, 4 REPLACE), ignoring what falls outside dst.
func combine(dst, src *bitmap, x, y int, op int) {
	for sy := 0; sy < src.h; sy++ {
		dy := y + sy
		if dy < 0 || dy >= dst.h {
			continue
		}
		x0, x1 := 0, src.w
		if x < 0 {
			x0 = -x
		}
		if x+x1 > dst.w {
			x1 = dst.w - x
		}
		if x0 >= x1 {
			continue
		}
		s := src.pix[sy*src.w+x0 : sy*src.w+x1]
		d := dst.pix[dy*dst.w+x+x0 : dy*dst.w+x+x1]
		switch op {
		case 0:
			for i, v := range s {
				d[i] |= v
			}
		case 1:
			for i, v := range s {
				d[i] &= v
			}
		case 2:
			for i, v := range s {
				d[i] ^= v
			}
		case 3:
			for i, v := range s {
				d[i] = 1 ^ d[i] ^ v
			}
		default:
			copy(d, s)
		}
	}
}
