package oneimage

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
)

const bmpName = "bmp"

func init() {
	RegisterFormat(Format{
		Name:       bmpName,
		MIMEType:   "image/bmp",
		Extensions: []string{".bmp", ".dib"},
		Sniff:      func(head []byte) bool { return bytes.HasPrefix(head, []byte("BM")) },
		Decoder:    bmpDecoder{},
		Encoder:    bmpEncoder{},
		NewOptions: func() any { return new(BMPOptions) },
	})
}

func bmpFormatErr(msg string, args ...any) error { return formatErr(bmpName, msg, args...) }

// BMPInfo holds the facts a BMP file states about itself. Decoding fills it in
// [Image.Details] and [Info.Details].
type BMPInfo struct {
	// HeaderSize is the size of the info header: 12 (core), 16 or 64 (OS/2 2.x),
	// 40, 52, 56, 108 (version 4) or 124 (version 5).
	HeaderSize int
	// BitsPerPixel is 1, 4, 8, 16, 24 or 32.
	BitsPerPixel int
	// Compression is the stored value: 0 uncompressed, 1 RLE8, 2 RLE4,
	// 3 bit fields, 6 bit fields with alpha.
	Compression uint32
	// TopDown reports that rows are stored from the top (negative height).
	TopDown bool
	// PaletteEntries is the number of colours in the colour table.
	PaletteEntries int
	// Masks are the red, green, blue and alpha channel masks of a bit-field
	// image, zero where there are none.
	Masks [4]uint32
}

// BMP compression values.
const (
	bmpRGB            = 0
	bmpRLE8           = 1
	bmpRLE4           = 2
	bmpBitfields      = 3
	bmpJPEG           = 4
	bmpPNG            = 5
	bmpAlphaBitfields = 6
)

// dibHeader is a parsed bitmap info header with the layout it implies.
type dibHeader struct {
	hs        int
	w, h      int // h is the absolute height
	topDown   bool
	bpp       int
	comp      uint32
	entries   int // colour table entries present
	entrySize int // 3 or 4
	palOff    int // offset of the colour table
	masks     [4]uint32
	bitfields bool
	hasAlpha  bool // an alpha mask is in force
	declared  int  // colour table entries the header declares (for the offset)
	dataOff   int  // where pixel data begins when the container does not say
	icc       []byte
}

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// parseDIB reads the info header at hdr[0:] and the layout around it. When
// ico is set the height is the doubled height of an icon entry.
func parseDIB(hdr []byte, lim Limits, ico bool) (*dibHeader, error) {
	if len(hdr) < 4 {
		return nil, bmpFormatErr("data ends inside the info header")
	}
	d := &dibHeader{hs: int(le32(hdr))}
	switch d.hs {
	case 12, 16, 40, 52, 56, 64, 108, 124:
	default:
		return nil, bmpFormatErr("unknown info header size %d", d.hs)
	}
	if len(hdr) < d.hs {
		return nil, bmpFormatErr("data ends inside the info header")
	}
	var h int64
	if d.hs == 12 {
		d.w, h = int(binary.LittleEndian.Uint16(hdr[4:])), int64(binary.LittleEndian.Uint16(hdr[6:]))
		d.bpp = int(binary.LittleEndian.Uint16(hdr[10:]))
		d.entrySize = 3
		switch d.bpp {
		case 1, 4, 8, 24:
		default:
			return nil, bmpFormatErr("%d bits per pixel is not a bitmap depth", d.bpp)
		}
	} else {
		w := int64(int32(le32(hdr[4:])))
		h = int64(int32(le32(hdr[8:])))
		if w < 0 {
			return nil, bmpFormatErr("negative width")
		}
		d.w = int(w)
		d.bpp = int(binary.LittleEndian.Uint16(hdr[14:]))
		switch d.bpp {
		case 1, 4, 8, 16, 24, 32:
		default:
			return nil, bmpFormatErr("%d bits per pixel is not a bitmap depth", d.bpp)
		}
		d.entrySize = 4
		if d.hs >= 40 {
			d.comp = le32(hdr[16:])
			d.declared = int(le32(hdr[32:]))
		}
	}
	if h < 0 {
		d.topDown = true
		h = -h
	}
	if ico {
		h /= 2
	}
	if d.w == 0 || h == 0 {
		return nil, bmpFormatErr("the bitmap has no pixels")
	}
	if h > 1<<31 || d.w > 1<<31 {
		return nil, &LimitError{Format: bmpName, Limit: "dimension", Value: max(h, int64(d.w)), Max: int64(lim.MaxDimension)}
	}
	d.h = int(h)
	switch d.comp {
	case bmpRGB, bmpBitfields, bmpAlphaBitfields:
	case bmpRLE8:
		if d.bpp != 8 {
			return nil, bmpFormatErr("RLE8 needs 8 bits per pixel, not %d", d.bpp)
		}
	case bmpRLE4:
		if d.bpp != 4 {
			return nil, bmpFormatErr("RLE4 needs 4 bits per pixel, not %d", d.bpp)
		}
	case bmpJPEG, bmpPNG:
		return nil, &UnsupportedError{Format: bmpName, Feature: "JPEG or PNG compressed bitmaps"}
	default:
		return nil, bmpFormatErr("unknown compression %d", d.comp)
	}
	d.bitfields = d.comp == bmpBitfields || d.comp == bmpAlphaBitfields
	if d.bitfields && d.bpp != 16 && d.bpp != 32 {
		return nil, bmpFormatErr("bit fields need 16 or 32 bits per pixel, not %d", d.bpp)
	}
	pos := d.hs
	// Channel masks: after a 40-byte (or OS/2) header, or inside the longer ones.
	if d.bitfields {
		n := 3
		if d.comp == bmpAlphaBitfields {
			n = 4
		}
		switch {
		case d.hs >= 52:
			for i := 0; i < 3; i++ {
				d.masks[i] = le32(hdr[40+4*i:])
			}
			if d.hs >= 56 {
				d.masks[3] = le32(hdr[52:])
			}
			if d.comp == bmpAlphaBitfields && d.hs < 56 {
				return nil, bmpFormatErr("alpha bit fields need an alpha mask")
			}
		default:
			if len(hdr) < pos+4*n {
				return nil, bmpFormatErr("data ends inside the channel masks")
			}
			for i := 0; i < n; i++ {
				d.masks[i] = le32(hdr[pos+4*i:])
			}
			pos += 4 * n
		}
	} else if d.bpp == 16 {
		d.masks = [4]uint32{0x7C00, 0x03E0, 0x001F, 0}
	} else if d.bpp == 32 {
		d.masks = [4]uint32{0xFF0000, 0xFF00, 0xFF, 0}
	}
	if d.bpp == 16 || d.bpp == 32 {
		lim := uint32(0xFFFFFFFF)
		if d.bpp == 16 {
			lim = 0xFFFF
		}
		for i := range d.masks {
			d.masks[i] &= lim
		}
	}
	d.hasAlpha = d.masks[3] != 0
	// Colour table.
	if d.bpp <= 8 {
		d.entries = 1 << uint(d.bpp)
		if d.hs >= 40 && d.declared > 0 && d.declared < d.entries {
			d.entries = d.declared
		}
	} else if d.hs >= 40 && d.declared > 0 {
		d.entries = min(d.declared, 256)
	}
	d.palOff = pos
	tab := d.entries * d.entrySize
	if d.bpp <= 8 {
		if len(hdr) < pos+tab {
			return nil, bmpFormatErr("data ends inside the colour table")
		}
	} else if len(hdr) < pos+tab {
		tab = max(0, len(hdr)-pos) / d.entrySize * d.entrySize
		d.entries = tab / d.entrySize
	}
	d.dataOff = pos + tab
	// A version 5 header can point at an embedded ICC profile.
	if d.hs == 124 && le32(hdr[56:]) == 0x4D424544 { // LCS_PROFILE_EMBEDDED, 'MBED'
		off, n := int64(le32(hdr[112:])), int64(le32(hdr[116:]))
		if n > 0 && off >= 124 && off+n <= int64(len(hdr)) && n <= lim.MaxMetadataBytes {
			d.icc = hdr[off : off+n]
		}
	}
	return d, nil
}

type bmpDecoder struct{}

func (bmpDecoder) Capabilities() Capabilities { return 0 }

func (bmpDecoder) Identify(data []byte, lim Limits) (Info, error) {
	lim = lim.Resolved()
	hdr, _, err := bmpFileHeader(data)
	if err != nil {
		return Info{}, err
	}
	d, err := parseDIB(hdr, lim, false)
	if err != nil {
		return Info{}, err
	}
	if err := lim.CheckFrame(bmpName, d.w, d.h); err != nil {
		return Info{}, err
	}
	return Info{
		Format: bmpName, Width: d.w, Height: d.h, NumFrames: 1, BitDepth: 8,
		HasAlpha: d.hasAlpha, HasICC: len(d.icc) > 0, Details: d.info(),
		Metadata: Metadata{ICC: append([]byte(nil), d.icc...)},
	}, nil
}

func (d *dibHeader) info() *BMPInfo {
	bi := &BMPInfo{HeaderSize: d.hs, BitsPerPixel: d.bpp, Compression: d.comp, TopDown: d.topDown, Masks: d.masks}
	if d.bpp <= 8 {
		bi.PaletteEntries = d.entries
	}
	if !d.bitfields {
		bi.Masks = [4]uint32{}
	}
	return bi
}

// bmpFileHeader checks the 14-byte file header and returns the rest of the
// file and the offset of the pixel data within it.
func bmpFileHeader(data []byte) (hdr []byte, pixOff int, err error) {
	if len(data) < 2 || data[0] != 'B' || data[1] != 'M' {
		return nil, 0, bmpFormatErr("bad signature")
	}
	if len(data) < 14 {
		return nil, 0, bmpFormatErr("data ends inside the file header")
	}
	off := int64(le32(data[10:]))
	return data[14:], int(min(off, int64(len(data))+1)) - 14, nil
}

func (bmpDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	lim := req.Limits.Resolved()
	hdr, pixOff, err := bmpFileHeader(data)
	if err != nil {
		return nil, err
	}
	d, err := parseDIB(hdr, lim, false)
	if err != nil {
		return nil, err
	}
	if pixOff > len(hdr) {
		return nil, bmpFormatErr("the pixel data starts past the end of the file")
	}
	if pixOff < 0 {
		return nil, bmpFormatErr("the pixel data starts inside the file header")
	}
	res, err := decodeDIB(hdr, d, pixOff, lim, false, req.KeepIndexed)
	if err != nil {
		return nil, err
	}
	img := &Image{Format: bmpName, Frames: []Frame{{Image: res.img}}, Details: d.info()}
	if len(d.icc) > 0 {
		img.Metadata.ICC = append([]byte(nil), d.icc...)
	}
	return img, nil
}

type dibResult struct {
	img    image.Image
	opaque bool
}

// scaleChannel scales an n-bit value to 8 bits by rounding to nearest, the
// PNG specification's sample scaling: (v*255 + max/2) / max.
type chanExtract struct {
	mask  uint32
	shift uint
	max   uint32
	lut   []uint8
}

func newChan(mask uint32) chanExtract {
	if mask == 0 {
		return chanExtract{}
	}
	c := chanExtract{mask: mask}
	for mask&1 == 0 {
		mask >>= 1
		c.shift++
	}
	c.max = mask
	if c.max <= 1<<16-1 {
		c.lut = make([]uint8, c.max+1)
		for v := uint64(0); v <= uint64(c.max); v++ {
			c.lut[v] = uint8((v*255 + uint64(c.max)/2) / uint64(c.max))
		}
	}
	return c
}

func (c *chanExtract) get(px uint32) uint8 {
	if c.mask == 0 {
		return 0
	}
	v := (px & c.mask) >> c.shift
	if c.lut != nil {
		return c.lut[v]
	}
	return uint8((uint64(v)*255 + uint64(c.max)/2) / uint64(c.max))
}

// decodeDIB decodes the pixels of a bitmap whose info header is at hdr[0:].
// pixOff is where the pixel data begins in hdr, or -1 for "right after the
// colour table" (icons). With ico set the AND mask after the pixels gives the
// alpha, and the height is already the half the icon entry stores.
func decodeDIB(hdr []byte, d *dibHeader, pixOff int, lim Limits, ico, keepIndexed bool) (*dibResult, error) {
	if pixOff < 0 {
		pixOff = d.dataOff
	}
	if err := lim.CheckFrame(bmpName, d.w, d.h); err != nil {
		return nil, err
	}
	w, h := d.w, d.h
	px := hdr[min(pixOff, len(hdr)):]
	rle := d.comp == bmpRLE8 || d.comp == bmpRLE4
	stride := (int64(w)*int64(d.bpp) + 31) / 32 * 4
	if rle {
		// Each two-byte code paints at most 255 pixels; a frame with more
		// pixels than the data can give is either damaged or a bomb.
		if float64(int64(w)*int64(h)) > lim.MaxExpansionRatio*float64(len(px))+4096 {
			return nil, &LimitError{Format: bmpName, Limit: "expansion ratio", Value: int64(w) * int64(h), Max: int64(lim.MaxExpansionRatio * float64(len(px)))}
		}
	} else if stride*int64(h) > int64(len(px)) {
		return nil, bmpFormatErr("data ends inside the pixel data")
	}
	// The output frame is the biggest buffer: one byte a pixel when kept
	// indexed, four with alpha (or the icon's mask), else three.
	frameBPP := 3
	switch {
	case d.bpp <= 8 && keepIndexed && !ico:
		frameBPP = 1
	case d.hasAlpha || ico:
		frameBPP = 4
	}
	if err := lim.CheckFrameBytes(bmpName, w, h, frameBPP); err != nil {
		return nil, err
	}
	// Colour table.
	var pal [256][3]uint8
	for i := range d.entries {
		if i >= 256 {
			break
		}
		e := hdr[d.palOff+i*d.entrySize:]
		pal[i] = [3]uint8{e[2], e[1], e[0]}
	}
	srcRow := func(r int) int { // stored row r (0 = first in the file) to output row
		if d.topDown {
			return r
		}
		return h - 1 - r
	}
	res := &dibResult{opaque: true}
	if d.bpp <= 8 {
		idx := make([]uint8, w*h)
		if rle {
			if err := bmpRLE(idx, px, w, h, d.comp == bmpRLE4, d.topDown); err != nil {
				return nil, err
			}
		} else {
			for r := 0; r < h; r++ {
				row := px[int64(r)*stride:]
				dst := idx[srcRow(r)*w : srcRow(r)*w+w]
				switch d.bpp {
				case 8:
					copy(dst, row[:w])
				case 4:
					for x := range dst {
						if x&1 == 0 {
							dst[x] = row[x/2] >> 4
						} else {
							dst[x] = row[x/2] & 15
						}
					}
				case 1:
					for x := range dst {
						dst[x] = row[x/8] >> (7 - uint(x&7)) & 1
					}
				}
			}
		}
		// Entries past the table are opaque black (pal is zero there).
		if keepIndexed && !ico {
			n := 1 << uint(d.bpp)
			p := make(color.Palette, n)
			for i := range p {
				p[i] = color.NRGBA{pal[i][0], pal[i][1], pal[i][2], 255}
			}
			pi := image.NewPaletted(image.Rect(0, 0, w, h), p)
			copy(pi.Pix, idx)
			res.img = pi
			return res, nil
		}
		pm := NewPixmap(image.Rect(0, 0, w, h), RGB8)
		for i, v := range idx {
			c := pal[v]
			pm.Pix8[3*i], pm.Pix8[3*i+1], pm.Pix8[3*i+2] = c[0], c[1], c[2]
		}
		res.img = pm
		if ico {
			return bmpIcoMask(res, pm, hdr, pixOff, stride, d)
		}
		return res, nil
	}
	hasAlpha := d.hasAlpha
	icoAlpha := ico && d.bpp == 32 && !d.bitfields
	f := RGB8
	if hasAlpha || icoAlpha {
		f = NRGBA8
	}
	pm := NewPixmap(image.Rect(0, 0, w, h), f)
	ch := f.Channels()
	switch d.bpp {
	case 24:
		for r := 0; r < h; r++ {
			row := px[int64(r)*stride:]
			dst := pm.Pix8[srcRow(r)*pm.Stride:]
			for x := 0; x < w; x++ {
				dst[3*x], dst[3*x+1], dst[3*x+2] = row[3*x+2], row[3*x+1], row[3*x]
			}
		}
	case 16, 32:
		cr, cg, cb, ca := newChan(d.masks[0]), newChan(d.masks[1]), newChan(d.masks[2]), newChan(d.masks[3])
		bytesPP := d.bpp / 8
		for r := 0; r < h; r++ {
			row := px[int64(r)*stride:]
			dst := pm.Pix8[srcRow(r)*pm.Stride:]
			for x := 0; x < w; x++ {
				var v uint32
				if bytesPP == 2 {
					v = uint32(binary.LittleEndian.Uint16(row[2*x:]))
				} else {
					v = binary.LittleEndian.Uint32(row[4*x:])
				}
				o := ch * x
				dst[o], dst[o+1], dst[o+2] = cr.get(v), cg.get(v), cb.get(v)
				if hasAlpha {
					dst[o+3] = ca.get(v)
				} else if icoAlpha {
					dst[o+3] = uint8(v >> 24)
				}
			}
		}
	}
	res.img = pm
	if ico {
		return bmpIcoMask(res, pm, hdr, pixOff, stride, d)
	}
	return res, nil
}

// bmpIcoMask applies the AND mask that follows an icon's pixels (ICO files:
// set bits are transparent, rows padded to 4 bytes). A 32-bit bitmap with any
// non-zero alpha byte keeps its own alpha and the mask is ignored. The colour
// under a masked pixel is kept with alpha 0.
func bmpIcoMask(res *dibResult, pm *Pixmap, hdr []byte, pixOff int, stride int64, d *dibHeader) (*dibResult, error) {
	w, h := d.w, d.h
	if pm.Format.HasAlpha() {
		for i := 3; i < len(pm.Pix8); i += 4 {
			if pm.Pix8[i] != 0 {
				return res, nil
			}
		}
	}
	maskStride := (int64(w) + 31) / 32 * 4
	start := int64(pixOff) + stride*int64(h)
	if start+maskStride*int64(h) > int64(len(hdr)) {
		return nil, bmpFormatErr("data ends inside the icon's AND mask")
	}
	mask := hdr[start:]
	rgba := pm
	if !pm.Format.HasAlpha() {
		rgba = NewPixmap(pm.Rect, NRGBA8)
		for i := 0; i < w*h; i++ {
			rgba.Pix8[4*i], rgba.Pix8[4*i+1], rgba.Pix8[4*i+2], rgba.Pix8[4*i+3] = pm.Pix8[3*i], pm.Pix8[3*i+1], pm.Pix8[3*i+2], 255
		}
	}
	anyMasked := false
	for r := 0; r < h; r++ {
		out := r
		if !d.topDown {
			out = h - 1 - r
		}
		row := mask[int64(r)*maskStride:]
		dst := rgba.Pix8[out*rgba.Stride:]
		for x := 0; x < w; x++ {
			if row[x/8]>>(7-uint(x&7))&1 != 0 {
				dst[4*x+3] = 0
				anyMasked = true
			} else {
				dst[4*x+3] = 255
			}
		}
	}
	if !anyMasked && !pm.Format.HasAlpha() {
		return res, nil
	}
	res.img = rgba
	return res, nil
}

// bmpRLE decodes RLE8 or RLE4 data (BMP documentation, "Bitmap compression")
// into one index per pixel in stored-row order, then flips to top-down when the
// bitmap is bottom-up. Pixels the data skips stay at index 0. Runs that leave a
// row are cut at its end.
func bmpRLE(idx, data []byte, w, h int, rle4, topDown bool) error {
	x, y := 0, 0
	put := func(v byte) {
		if x < w && y < h {
			idx[y*w+x] = v
		}
		x++
	}
	p := 0
	for p < len(data) {
		if p+1 >= len(data) {
			return bmpFormatErr("data ends inside an RLE code")
		}
		n, v := int(data[p]), data[p+1]
		p += 2
		if n > 0 {
			if !rle4 {
				for i := 0; i < n; i++ {
					put(v)
				}
			} else {
				for i := 0; i < n; i++ {
					if i&1 == 0 {
						put(v >> 4)
					} else {
						put(v & 15)
					}
				}
			}
			continue
		}
		switch v {
		case 0:
			x, y = 0, y+1
		case 1:
			p = len(data)
		case 2:
			if p+1 >= len(data) {
				return bmpFormatErr("data ends inside an RLE delta")
			}
			x += int(data[p])
			y += int(data[p+1])
			p += 2
		default:
			cnt := int(v)
			nb := cnt
			if rle4 {
				nb = (cnt + 1) / 2
			}
			if p+nb > len(data) {
				return bmpFormatErr("data ends inside an RLE run")
			}
			for i := 0; i < cnt; i++ {
				if !rle4 {
					put(data[p+i])
				} else if i&1 == 0 {
					put(data[p+i/2] >> 4)
				} else {
					put(data[p+i/2] & 15)
				}
			}
			p += nb + nb&1
		}
	}
	if !topDown {
		tmp := make([]byte, w)
		for a, b := 0, h-1; a < b; a, b = a+1, b-1 {
			copy(tmp, idx[a*w:a*w+w])
			copy(idx[a*w:a*w+w], idx[b*w:b*w+w])
			copy(idx[b*w:b*w+w], tmp)
		}
	}
	return nil
}
