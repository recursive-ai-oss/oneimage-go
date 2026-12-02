package metafile

import (
	"encoding/binary"
	"errors"
	"image/color"
)

// DIB is a device-independent bitmap as a metafile stores it: a header, an
// optional colour table and the pixel bits, which are decoded on request.
type DIB struct {
	// Width and Height are the bitmap's size in pixels (Height is positive
	// whichever way the rows run).
	Width, Height int
	// BitCount is 1, 4, 8, 16, 24 or 32.
	BitCount int
	// Compression is the BI_* value: 0 RGB, 1 RLE8, 2 RLE4, 3 bit fields.
	Compression int
	// TopDown reports that the first row of Bits is the top row.
	TopDown bool
	// Palette holds the colour table entries as 0xAARRGGBB with the alpha
	// byte forced to 0xFF.
	Palette []uint32
	// Bits is the pixel data, rows padded to 4 bytes (or RLE codes).
	Bits []byte

	masks [4]uint32 // red, green, blue, alpha for bit-field bitmaps
}

var errDIB = errors.New("unreadable bitmap")

// parseDIB reads a BITMAPINFO (header and colour table) and its bits. maxPixels
// bounds Width*Height before anything is allocated.
func parseDIB(info, bits []byte, maxPixels int64) (*DIB, error) {
	if len(info) < 12 {
		return nil, errDIB
	}
	hs := int(binary.LittleEndian.Uint32(info))
	d := &DIB{}
	var clrUsed uint32
	switch {
	case hs == 12:
		d.Width = int(binary.LittleEndian.Uint16(info[4:]))
		h := int(int16(binary.LittleEndian.Uint16(info[6:])))
		d.BitCount = int(binary.LittleEndian.Uint16(info[10:]))
		d.Height, d.TopDown = h, false
		if h < 0 {
			d.Height, d.TopDown = -h, true
		}
	case hs >= 40 && len(info) >= hs:
		w := int64(int32(binary.LittleEndian.Uint32(info[4:])))
		h := int64(int32(binary.LittleEndian.Uint32(info[8:])))
		d.BitCount = int(binary.LittleEndian.Uint16(info[14:]))
		d.Compression = int(binary.LittleEndian.Uint32(info[16:]))
		clrUsed = binary.LittleEndian.Uint32(info[32:])
		if h < 0 {
			h, d.TopDown = -h, true
		}
		if w < 0 || w > 1<<24 || h > 1<<24 {
			return nil, errDIB
		}
		d.Width, d.Height = int(w), int(h)
	default:
		return nil, errDIB
	}
	if d.Width <= 0 || d.Height <= 0 {
		return nil, errDIB
	}
	if int64(d.Width)*int64(d.Height) > maxPixels {
		return nil, &dibLimit{int64(d.Width) * int64(d.Height)}
	}
	switch d.BitCount {
	case 1, 4, 8, 16, 24, 32:
	default:
		return nil, errDIB
	}
	switch d.Compression {
	case 0, 3:
	case 1:
		if d.BitCount != 8 {
			return nil, errDIB
		}
	case 2:
		if d.BitCount != 4 {
			return nil, errDIB
		}
	default:
		return nil, errDIB // JPEG and PNG compressed DIBs are not read
	}
	off := hs
	if d.Compression == 3 && (d.BitCount == 16 || d.BitCount == 32) {
		if hs >= 52 {
			for i := 0; i < 3; i++ {
				d.masks[i] = binary.LittleEndian.Uint32(info[40+4*i:])
			}
			if hs >= 56 {
				d.masks[3] = binary.LittleEndian.Uint32(info[52:])
			}
		} else {
			if len(info) < hs+12 {
				return nil, errDIB
			}
			for i := 0; i < 3; i++ {
				d.masks[i] = binary.LittleEndian.Uint32(info[hs+4*i:])
			}
			off += 12
		}
	} else if d.Compression == 3 {
		return nil, errDIB
	} else if d.Compression == 0 && d.BitCount == 16 {
		d.masks = [4]uint32{0x7C00, 0x03E0, 0x001F, 0}
	}
	if hs == 40 && d.Compression == 3 {
		off = hs + 12
	}
	if d.BitCount <= 8 {
		n := 1 << d.BitCount
		if clrUsed != 0 && int(clrUsed) < n {
			n = int(clrUsed)
		}
		entry := 4
		if hs == 12 {
			entry = 3
		}
		if avail := (len(info) - off) / entry; avail < n {
			n = avail
		}
		if n < 0 {
			n = 0
		}
		d.Palette = make([]uint32, n)
		for i := range d.Palette {
			p := info[off+i*entry:]
			d.Palette[i] = 0xFF000000 | uint32(p[2])<<16 | uint32(p[1])<<8 | uint32(p[0])
		}
	}
	d.Bits = bits
	stride := ((int64(d.Width)*int64(d.BitCount) + 31) / 32) * 4
	if d.Compression == 0 || d.Compression == 3 {
		if need := stride * int64(d.Height); int64(len(bits)) < need {
			// A truncated bitmap draws the rows it has.
			d.Height = int(int64(len(bits)) / stride)
			if d.Height == 0 {
				return nil, errDIB
			}
			if !d.TopDown {
				// bottom-up rows are stored last-row-first; fewer rows means
				// the top of the picture is missing, which RGBA pads with black.
				d.Height = int(int64(len(bits)) / stride)
			}
		}
	}
	return d, nil
}

type dibLimit struct{ pixels int64 }

func (e *dibLimit) Error() string { return "bitmap exceeds the pixel limit" }

// RGBA decodes the bitmap to Width*Height*4 bytes of straight RGBA, top row
// first. With useAlpha the fourth byte of a 32-bit bitmap is alpha (a
// premultiplied colour is divided out) and bit-field alpha masks are honoured;
// without it every pixel is opaque.
func (d *DIB) RGBA(useAlpha bool) []byte {
	w, h := d.Width, d.Height
	out := make([]byte, w*h*4)
	if d.Compression == 1 || d.Compression == 2 {
		idx := d.rleIndices()
		for i, v := range idx {
			c := d.palColor(int(v))
			out[i*4], out[i*4+1], out[i*4+2], out[i*4+3] = byte(c>>16), byte(c>>8), byte(c), 0xFF
		}
		// pixels the RLE stream never reached stay transparent black in GDI;
		// they are marked 0x100 in idx and left zero here.
		for i, v := range idx {
			if v > 0xFF {
				out[i*4], out[i*4+1], out[i*4+2], out[i*4+3] = 0, 0, 0, 0
			}
		}
		return out
	}
	stride := ((w*d.BitCount + 31) / 32) * 4
	for y := 0; y < h; y++ {
		sy := y
		if !d.TopDown {
			sy = h - 1 - y
		}
		if (sy+1)*stride > len(d.Bits) {
			continue
		}
		row := d.Bits[sy*stride : (sy+1)*stride]
		o := out[y*w*4 : (y+1)*w*4]
		switch d.BitCount {
		case 1, 4, 8:
			for x := 0; x < w; x++ {
				var v int
				switch d.BitCount {
				case 1:
					v = int(row[x>>3]>>(7-uint(x&7))) & 1
				case 4:
					v = int(row[x>>1]>>(4*uint(1-x&1))) & 15
				default:
					v = int(row[x])
				}
				c := d.palColor(v)
				o[x*4], o[x*4+1], o[x*4+2], o[x*4+3] = byte(c>>16), byte(c>>8), byte(c), 0xFF
			}
		case 16:
			m := d.masks
			for x := 0; x < w; x++ {
				v := uint32(row[x*2]) | uint32(row[x*2+1])<<8
				o[x*4], o[x*4+1], o[x*4+2], o[x*4+3] = maskScale(v, m[0]), maskScale(v, m[1]), maskScale(v, m[2]), 0xFF
				if useAlpha && m[3] != 0 {
					o[x*4+3] = maskScale(v, m[3])
				}
			}
		case 24:
			for x := 0; x < w; x++ {
				o[x*4], o[x*4+1], o[x*4+2], o[x*4+3] = row[x*3+2], row[x*3+1], row[x*3], 0xFF
			}
		case 32:
			for x := 0; x < w; x++ {
				v := binary.LittleEndian.Uint32(row[x*4:])
				b, g, r, a := row[x*4], row[x*4+1], row[x*4+2], row[x*4+3]
				if d.Compression == 3 {
					m := d.masks
					r, g, b = maskScale(v, m[0]), maskScale(v, m[1]), maskScale(v, m[2])
					if m[3] != 0 {
						a = maskScale(v, m[3])
					}
				}
				if useAlpha {
					// A premultiplied colour is divided out; a pixel with no alpha keeps its colour bytes.
					if a != 0 && a != 255 {
						r, g, b = unpremul(r, a), unpremul(g, a), unpremul(b, a)
					}
					o[x*4], o[x*4+1], o[x*4+2], o[x*4+3] = r, g, b, a
				} else {
					o[x*4], o[x*4+1], o[x*4+2], o[x*4+3] = r, g, b, 0xFF
				}
			}
		}
	}
	return out
}

func unpremul(c, a byte) byte {
	v := (uint32(c)*255 + uint32(a)/2) / uint32(a)
	if v > 255 {
		v = 255
	}
	return byte(v)
}

func (d *DIB) palColor(i int) uint32 {
	if i < len(d.Palette) {
		return d.Palette[i]
	}
	return 0xFF000000
}

// maskScale extracts the bit field m from v and widens it to 8 bits.
func maskScale(v, m uint32) byte {
	if m == 0 {
		return 0
	}
	shift := uint(0)
	for m>>shift&1 == 0 {
		shift++
	}
	f := (v & m) >> shift
	max := m >> shift
	if max == 0 {
		return 0
	}
	return byte((f*255 + max/2) / max)
}

// rleIndices expands RLE4 or RLE8 data to one palette index per pixel, top
// row first; 0x100 marks a pixel the stream skipped or never reached.
func (d *DIB) rleIndices() []uint16 {
	w, h := d.Width, d.Height
	idx := make([]uint16, w*h)
	for i := range idx {
		idx[i] = 0x100
	}
	x, y := 0, 0 // y counts from the bottom row for bottom-up bitmaps
	put := func(v int) {
		if x < w && y < h {
			ry := y
			if !d.TopDown {
				ry = h - 1 - y
			}
			idx[ry*w+x] = uint16(v)
		}
		x++
	}
	b := d.Bits
	for i := 0; i+1 < len(b) && y < h; {
		n, v := int(b[i]), int(b[i+1])
		i += 2
		if n > 0 {
			for k := 0; k < n; k++ {
				if d.Compression == 2 {
					if k&1 == 0 {
						put(v >> 4)
					} else {
						put(v & 15)
					}
				} else {
					put(v)
				}
			}
			continue
		}
		switch v {
		case 0:
			x, y = 0, y+1
		case 1:
			return idx
		case 2:
			if i+1 >= len(b) {
				return idx
			}
			x, y = x+int(b[i]), y+int(b[i+1])
			i += 2
		default:
			cnt := v
			bytes := cnt
			if d.Compression == 2 {
				bytes = (cnt + 1) / 2
			}
			if i+bytes > len(b) {
				return idx
			}
			for k := 0; k < cnt; k++ {
				if d.Compression == 2 {
					c := b[i+k/2]
					if k&1 == 0 {
						put(int(c >> 4))
					} else {
						put(int(c & 15))
					}
				} else {
					put(int(b[i+k]))
				}
			}
			i += bytes
			if bytes&1 == 1 {
				i++
			}
		}
	}
	return idx
}

func nrgba(c uint32) color.NRGBA {
	return color.NRGBA{R: byte(c), G: byte(c >> 8), B: byte(c >> 16), A: 255}
}
