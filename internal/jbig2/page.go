package jbig2

// Page is a decoded page: one bit per pixel, most significant bit first,
// rows padded to whole bytes with zero bits. 1 is black, the sense T.88 uses;
// a PDF consumer applies /Decode and /ImageMask itself.
type Page struct {
	Width, Height int
	// Stride is the length of one row in bytes.
	Stride int
	Data   []byte
}

// Bit returns the pixel at (x, y), 0 outside the page.
func (p *Page) Bit(x, y int) byte {
	if uint(x) >= uint(p.Width) || uint(y) >= uint(p.Height) {
		return 0
	}
	return p.Data[y*p.Stride+x>>3] >> (7 - uint(x&7)) & 1
}

// pageBuf is the page under construction.
type pageBuf struct {
	w, h        int
	stride      int
	bits        []byte
	defPixel    byte
	growable    bool // height was unknown
	stripeEnd   int  // rows known complete from end-of-stripe segments
	haveStripes bool
}

// growTo makes room for h rows of an unknown-height page.
func (pg *pageBuf) growTo(h int, lim *Limits) error {
	if h <= pg.h {
		return nil
	}
	if h > lim.MaxDimension || int64(h)*int64(pg.w) > lim.MaxPagePixels {
		return limitErr("page grows beyond the limit")
	}
	need := h * pg.stride
	old := len(pg.bits)
	if need > cap(pg.bits) {
		nb := make([]byte, need, need+need/4)
		copy(nb, pg.bits)
		pg.bits = nb
	} else {
		pg.bits = pg.bits[:need]
	}
	if pg.defPixel != 0 {
		for i := old; i < need; i++ {
			pg.bits[i] = 0xFF
		}
	} else {
		for i := old; i < need; i++ {
			pg.bits[i] = 0
		}
	}
	pg.h = h
	return nil
}

func (pg *pageBuf) get(x, y int) byte {
	return pg.bits[y*pg.stride+x>>3] >> (7 - uint(x&7)) & 1
}

func (pg *pageBuf) set(x, y int, v byte) {
	i := y*pg.stride + x>>3
	m := byte(0x80) >> uint(x&7)
	if v != 0 {
		pg.bits[i] |= m
	} else {
		pg.bits[i] &^= m
	}
}

// compose combines a region bitmap onto the page at (x, y).
func (pg *pageBuf) compose(bm *bitmap, x, y int, op int) {
	for sy := 0; sy < bm.h; sy++ {
		py := y + sy
		if py < 0 || py >= pg.h {
			continue
		}
		for sx := 0; sx < bm.w; sx++ {
			px := x + sx
			if px < 0 || px >= pg.w {
				continue
			}
			s := bm.pix[sy*bm.w+sx]
			switch op {
			case 0:
				if s != 0 {
					pg.set(px, py, 1)
				}
			case 1:
				if s == 0 {
					pg.set(px, py, 0)
				}
			case 2:
				if s != 0 {
					pg.set(px, py, pg.get(px, py)^1)
				}
			case 3:
				pg.set(px, py, 1^pg.get(px, py)^s)
			default:
				pg.set(px, py, s)
			}
		}
	}
}

// extract copies a rectangle of the page into a bitmap.
func (pg *pageBuf) extract(bd *budget, x, y, w, h int) (*bitmap, error) {
	bm, err := bd.alloc(w, h, false)
	if err != nil {
		return nil, err
	}
	for sy := 0; sy < h; sy++ {
		py := y + sy
		if py < 0 || py >= pg.h {
			continue
		}
		for sx := 0; sx < w; sx++ {
			px := x + sx
			if px < 0 || px >= pg.w {
				continue
			}
			bm.pix[sy*w+sx] = pg.get(px, py)
		}
	}
	return bm, nil
}
