// Package ccitt decodes the bilevel fax codings TIFF uses: the modified Huffman
// run-length coding (TIFF 6.0 section 10), Group 3 one- and two-dimensional
// coding (ITU-T T.4) and Group 4 (ITU-T T.6).
//
// Output is one bit per pixel, most significant bit first, rows padded to
// whole bytes. A white run is written as 0 bits and a black run as 1 bits;
// the caller maps that onto the file's photometric interpretation. Data that
// is stored least-significant bit first (TIFF FillOrder 2) must be bit
// reversed by the caller before decoding.
package ccitt

import "errors"

// Mode selects the coding.
type Mode uint8

const (
	// ModifiedHuffman is TIFF compression 2: one-dimensional rows, each
	// starting on a byte boundary, with no end-of-line codes.
	ModifiedHuffman Mode = iota
	// Group3OneD is T.4 one-dimensional coding. Rows may be preceded by
	// end-of-line codes and fill bits, which are skipped.
	Group3OneD
	// Group3TwoD is T.4 two-dimensional coding: every row is preceded by an
	// end-of-line code and a tag bit saying whether it is coded on its own
	// (1) or against the previous row (0).
	Group3TwoD
	// Group4 is T.6: every row is coded against the previous one, with no
	// end-of-line codes.
	Group4
)

// Errors reported by Decode.
var (
	// ErrData: the data is not valid for its coding.
	ErrData = errors.New("ccitt: invalid data")
	// ErrShort: the data ends before all rows are decoded.
	ErrShort = errors.New("ccitt: data ends before the last row")
	// ErrUnsupported: the data uses T.6's uncompressed mode extension.
	ErrUnsupported = errors.New("ccitt: uncompressed mode is not supported")
)

// RowBytes returns the size in bytes of one decoded row of the given width.
func RowBytes(width int) int { return (width + 7) / 8 }

type decoder struct {
	src   []byte
	pos   int // bit position
	nbits int
	w     int
}

// peek returns the next n (at most 24) bits, zero padded past the end.
func (d *decoder) peek(n int) uint32 {
	byteIx := d.pos >> 3
	var v uint32
	for i := 0; i < 4; i++ {
		v <<= 8
		if byteIx+i < len(d.src) {
			v |= uint32(d.src[byteIx+i])
		}
	}
	v <<= uint(d.pos & 7)
	return v >> uint(32-n)
}

func (d *decoder) bitAt(p int) uint8 { return d.src[p>>3] >> uint(7-p&7) & 1 }

// skipEOL consumes an end-of-line code (at least 11 zero bits, any number of
// fill zeros, then a one) when one starts here.
func (d *decoder) skipEOL() bool {
	p := d.pos
	z := 0
	for p < d.nbits {
		// Skip whole zero bytes quickly while byte aligned.
		if p&7 == 0 && d.src[p>>3] == 0 {
			p += 8
			z += 8
			continue
		}
		if d.bitAt(p) != 0 {
			break
		}
		p++
		z++
	}
	if p < d.nbits && z >= 11 {
		d.pos = p + 1
		return true
	}
	return false
}

// run reads one complete run length (make-up codes then a terminating code)
// of the given colour (0 white, 1 black).
func (d *decoder) run(color int, limit int) (int, error) {
	total := 0
	tab := &whiteTab
	if color == 1 {
		tab = &blackTab
	}
	for {
		e := tab[d.peek(blackBits)]
		if e.n == 0 {
			return 0, ErrData
		}
		if d.pos+int(e.n) > d.nbits {
			return 0, ErrShort
		}
		d.pos += int(e.n)
		total += int(e.run)
		if total > limit {
			return 0, ErrData
		}
		if e.run < 64 {
			return total, nil
		}
	}
}

// row1D decodes a one-dimensional row into cur (changing elements) and
// returns it.
func (d *decoder) row1D(cur []int) ([]int, error) {
	x, color := 0, 0
	for x < d.w {
		r, err := d.run(color, d.w-x)
		if err != nil {
			return cur, err
		}
		x += r
		cur = append(cur, x)
		color ^= 1
	}
	return cur, nil
}

// row2D decodes a row coded against ref (changing elements padded with width
// sentinels).
func (d *decoder) row2D(ref, cur []int) ([]int, error) {
	a0, color, bi := -1, 0, 0
	w := d.w
	for a0 < w {
		for bi > 0 && ref[bi-1] > a0 {
			bi--
		}
		for ref[bi] <= a0 || bi&1 != color {
			bi++
		}
		b1, b2 := ref[bi], ref[bi+1]
		e := modeTab[d.peek(modeBits)]
		if e.n == 0 || e.m == modeBad {
			return cur, ErrData
		}
		if d.pos+int(e.n) > d.nbits {
			return cur, ErrShort
		}
		d.pos += int(e.n)
		var a1 int
		switch e.m {
		case modePass:
			a0 = b2
			continue
		case modeHoriz:
			start := a0
			if start < 0 {
				start = 0
			}
			r1, err := d.run(color, w-start)
			if err != nil {
				return cur, err
			}
			r2, err := d.run(color^1, w-start-r1)
			if err != nil {
				return cur, err
			}
			cur = append(cur, start+r1, start+r1+r2)
			a0 = start + r1 + r2
			continue
		case modeExt:
			return cur, ErrUnsupported
		case modeV0:
			a1 = b1
		case modeVR1:
			a1 = b1 + 1
		case modeVR2:
			a1 = b1 + 2
		case modeVR3:
			a1 = b1 + 3
		case modeVL1:
			a1 = b1 - 1
		case modeVL2:
			a1 = b1 - 2
		case modeVL3:
			a1 = b1 - 3
		}
		if a1 > w || a1 < 0 || (a1 <= a0 && a0 >= 0) {
			return cur, ErrData
		}
		cur = append(cur, a1)
		a0 = a1
		color ^= 1
	}
	return cur, nil
}

// Decode decodes rows rows of width pixels from src into dst, which must hold
// rows*RowBytes(width) bytes and is overwritten. A damaged stream, or one that
// ends early, returns an error; dst then holds the rows decoded so far.
func Decode(dst, src []byte, width, rows int, m Mode) error {
	_, err := decode(dst, src, width, rows, m)
	return err
}

// DecodeG4Used decodes Group 4 data as Decode does and also reports how many
// bytes it consumed: the rows, an end-of-facsimile-block code if one follows
// (T.6 section 2.4.1.1), and the padding up to the next byte boundary. JBIG2's
// MMR bitmaps need this to find where the next one starts.
func DecodeG4Used(dst, src []byte, width, rows int) (int, error) {
	d, err := decode(dst, src, width, rows, Group4)
	if err != nil {
		return 0, err
	}
	if d.pos+24 <= d.nbits && d.peek(24) == 0x001001 {
		d.pos += 24
	}
	return (d.pos + 7) >> 3, nil
}

func decode(dst, src []byte, width, rows int, m Mode) (*decoder, error) {
	rb := RowBytes(width)
	if width <= 0 || rows < 0 || len(dst) < rows*rb {
		return nil, ErrData
	}
	for i := range dst[:rows*rb] {
		dst[i] = 0
	}
	d := &decoder{src: src, nbits: len(src) * 8, w: width}
	ref := make([]int, 0, 64)
	cur := make([]int, 0, 64)
	ref = padRef(ref[:0], width)
	for y := 0; y < rows; y++ {
		var err error
		cur = cur[:0]
		switch m {
		case ModifiedHuffman:
			d.pos = (d.pos + 7) &^ 7
			cur, err = d.row1D(cur)
		case Group3OneD:
			d.skipEOL()
			cur, err = d.row1D(cur)
		case Group3TwoD:
			if !d.skipEOL() {
				if d.pos >= d.nbits {
					return d, ErrShort
				}
				return d, ErrData
			}
			if d.pos >= d.nbits {
				return d, ErrShort
			}
			tag := d.bitAt(d.pos)
			d.pos++
			if tag == 1 {
				cur, err = d.row1D(cur)
			} else {
				cur, err = d.row2D(ref, cur)
			}
		case Group4:
			cur, err = d.row2D(ref, cur)
		}
		if err != nil {
			return d, err
		}
		paintRow(dst[y*rb:(y+1)*rb], cur, width)
		ref = padRef(ref[:0], width)[:0]
		for _, v := range cur {
			if v < width {
				ref = append(ref, v)
			}
		}
		ref = append(ref, width, width, width, width)
	}
	return d, nil
}

func padRef(ref []int, w int) []int { return append(ref, w, w, w, w) }

// paintRow sets the black runs described by the changing elements cur
// (white to black at even indexes, black to white at odd ones).
func paintRow(row []byte, cur []int, w int) {
	for i := 0; i < len(cur); i += 2 {
		x0 := cur[i]
		x1 := w
		if i+1 < len(cur) && cur[i+1] < w {
			x1 = cur[i+1]
		}
		if x0 >= w || x1 <= x0 {
			continue
		}
		setBits(row, x0, x1)
	}
}

func setBits(row []byte, x0, x1 int) {
	for x0 < x1 && x0&7 != 0 {
		row[x0>>3] |= 0x80 >> uint(x0&7)
		x0++
	}
	for x0+8 <= x1 {
		row[x0>>3] = 0xff
		x0 += 8
	}
	for x0 < x1 {
		row[x0>>3] |= 0x80 >> uint(x0&7)
		x0++
	}
}
