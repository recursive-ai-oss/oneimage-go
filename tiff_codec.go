package oneimage

import (
	"bytes"
	"errors"
	"io"

	"recursiveai.org/go/oneimage/internal/ccitt"
	"recursiveai.org/go/oneimage/internal/flate"
	"recursiveai.org/go/oneimage/internal/lzw"
)

// Decompression of strips and tiles, and undoing the predictors.

type tiffLZW struct{ d lzw.Decoder }

type tiffZlib struct {
	r *flate.Reader
	b bytes.Reader
}

var tiffBitRev [256]byte

func init() {
	for i := range tiffBitRev {
		var r byte
		for b := 0; b < 8; b++ {
			if i&(1<<uint(b)) != 0 {
				r |= 0x80 >> uint(b)
			}
		}
		tiffBitRev[i] = r
	}
}

func (w *tiffWork) rawBuf(n int) []byte {
	if cap(w.raw) < n {
		w.raw = make([]byte, n)
	}
	return w.raw[:n]
}

// decompress returns the rawLen bytes of rows rows (each rowBytes long) that
// the chunk span holds.
func (w *tiffWork) decompress(p *tiffPage, span []byte, rawLen, fullLen, cw, rows, nsc, rowBytes int) ([]byte, error) {
	data := span
	if p.Compression == TIFFCompressionNone && len(data) > rawLen {
		data = data[:rawLen]
	}
	if p.fillOrder == 2 {
		// FillOrder 2: the bits of every byte are stored in reverse (TIFF 6.0 section 8).
		if cap(w.tmp) < len(data) {
			w.tmp = make([]byte, len(data))
		}
		t := w.tmp[:len(data)]
		for i, b := range data {
			t[i] = tiffBitRev[b]
		}
		data = t
	}
	switch p.Compression {
	case TIFFCompressionNone:
		if len(data) < rawLen {
			return nil, tiffFormatErr("a strip or tile holds %d bytes, %d are needed", len(data), rawLen)
		}
		return data[:rawLen], nil
	case TIFFCompressionPackBits:
		dst := w.rawBuf(rawLen)
		if err := tiffPackBits(dst, data); err != nil {
			return nil, err
		}
		return dst, nil
	case TIFFCompressionLZW:
		dst := w.rawBuf(rawLen)
		// TIFF 6.0 section 13: new-style data starts with a clear code, 9 bits
		// 100000000 packed most significant bit first (bytes 0x80 0x0.). Older
		// files pack codes least significant bit first, starting 0x00 0b.......1.
		cfg := lzw.Config{LitWidth: 8, Order: lzw.MSB, EarlyChange: true}
		if len(data) >= 2 && data[0] == 0 && data[1]&1 != 0 {
			cfg = lzw.Config{LitWidth: 8, Order: lzw.LSB}
		}
		n, err := w.lz.d.Decode(dst, data, cfg)
		if err != nil || n < rawLen {
			return nil, &FormatError{Format: tiffName, Msg: "LZW data is damaged or too short", Err: err}
		}
		return dst, nil
	case TIFFCompressionDeflate, TIFFCompressionDeflateOld:
		return w.inflate(p, data, rawLen, fullLen)
	case TIFFCompressionCCITTRLE, TIFFCompressionGroup3, TIFFCompressionGroup4:
		dst := w.rawBuf(rawLen)
		m := ccitt.ModifiedHuffman
		switch p.Compression {
		case TIFFCompressionGroup3:
			m = ccitt.Group3OneD
			if p.t4&1 != 0 {
				m = ccitt.Group3TwoD
			}
		case TIFFCompressionGroup4:
			m = ccitt.Group4
		}
		if err := ccitt.Decode(dst, data, cw, rows, m); err != nil {
			if errors.Is(err, ccitt.ErrUnsupported) {
				return nil, tiffUnsupported("CCITT uncompressed mode")
			}
			return nil, &FormatError{Format: tiffName, Msg: "CCITT data is damaged", Err: err}
		}
		// Black runs are 1 bits and white runs 0 bits whatever the photometric
		// interpretation says, as in libtiff: the interpretation then decides
		// what those sample values look like.
		return dst, nil
	case TIFFCompressionJPEG, TIFFCompressionOldJPEG:
		return w.jpegChunk(p, data, rawLen, cw, rows, nsc, rowBytes)
	}
	return nil, tiffUnsupported("compression " + p.Compression.String())
}

func (w *tiffWork) inflate(p *tiffPage, data []byte, rawLen, fullLen int) ([]byte, error) {
	dst := w.rawBuf(rawLen)
	z := &w.zr
	z.b.Reset(data)
	if z.r == nil {
		z.r = flate.NewZlibReader(&z.b)
	} else {
		z.r.Reset(&z.b, true)
	}
	// A tile that overhangs the image holds more rows than are needed.
	z.r.SetLimits(int64(fullLen)+1, p.lim.MaxExpansionRatio)
	n, err := io.ReadFull(z.r, dst)
	if err != nil {
		switch {
		case errors.Is(err, flate.ErrLimit):
			return nil, &LimitError{Format: tiffName, Limit: "expansion ratio", Max: int64(p.lim.MaxExpansionRatio)}
		case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
			return nil, tiffFormatErr("Deflate data ends after %d of %d bytes", n, rawLen)
		}
		return nil, &FormatError{Format: tiffName, Msg: "Deflate data is damaged", Err: err}
	}
	// Reading on checks the Adler-32 trailer when the stream ends here; a
	// stream with more data than needed is accepted.
	var one [1]byte
	if _, err := z.r.Read(one[:]); rawLen == fullLen && errors.Is(err, flate.ErrChecksum) {
		return nil, &FormatError{Format: tiffName, Msg: "Deflate checksum does not match", Err: err}
	}
	return dst, nil
}

// tiffPackBits decodes PackBits (TIFF 6.0 section 9) into dst, which it must
// fill exactly; extra input is ignored.
func tiffPackBits(dst, src []byte) error {
	i, o := 0, 0
	for o < len(dst) {
		if i >= len(src) {
			return tiffFormatErr("PackBits data ends after %d of %d bytes", o, len(dst))
		}
		n := int(int8(src[i]))
		i++
		switch {
		case n >= 0: // n+1 literal bytes
			c := n + 1
			if i+c > len(src) {
				return tiffFormatErr("PackBits literal run overruns the data")
			}
			c = min(c, len(dst)-o)
			copy(dst[o:], src[i:i+c])
			o += c
			i += n + 1
		case n != -128: // 1-n copies of the next byte
			if i >= len(src) {
				return tiffFormatErr("PackBits repeat run overruns the data")
			}
			c := min(1-n, len(dst)-o)
			b := src[i]
			i++
			for k := 0; k < c; k++ {
				dst[o+k] = b
			}
			o += c
		}
	}
	return nil
}

// unpredict undoes the predictor (TIFF 6.0 section 14, Technical Note 3) on
// rows rows of a chunk, in place.
func (p *tiffPage) unpredict(w *tiffWork, buf []byte, rows, cw, nsc int) error {
	rb := (cw*nsc*p.bps + 7) / 8
	switch p.Predictor {
	case 2:
		if p.bps == 8 {
			for y := 0; y < rows; y++ {
				row := buf[y*rb : y*rb+cw*nsc]
				for i := nsc; i < len(row); i++ {
					row[i] += row[i-nsc]
				}
			}
			return nil
		}
		bo := p.f.bo
		for y := 0; y < rows; y++ {
			row := buf[y*rb : y*rb+cw*nsc*2]
			for i := 2 * nsc; i < len(row); i += 2 {
				bo.PutUint16(row[i:], bo.Uint16(row[i:])+bo.Uint16(row[i-2*nsc:]))
			}
		}
	case 3:
		n := cw * nsc
		if cap(w.tmp) < 4*n {
			w.tmp = make([]byte, 4*n)
		}
		tmp := w.tmp[:4*n]
		for y := 0; y < rows; y++ {
			row := buf[y*rb : y*rb+4*n]
			// Differencing runs over the whole row of byte planes with a
			// stride of one pixel; the planes hold the bytes of each float
			// from the most significant down.
			for i := nsc; i < len(row); i++ {
				row[i] += row[i-nsc]
			}
			for k := 0; k < n; k++ {
				tmp[4*k], tmp[4*k+1], tmp[4*k+2], tmp[4*k+3] = row[k], row[n+k], row[2*n+k], row[3*n+k]
			}
			copy(row, tmp)
		}
	}
	return nil
}

// jpegChunk decodes one strip or tile of JPEG data (TIFF Technical Note 2,
// new style) into 8-bit interleaved samples.
func (w *tiffWork) jpegChunk(p *tiffPage, data []byte, rawLen, cw, rows, nsc, rowBytes int) ([]byte, error) {
	stream := data
	if p.oldJPEG != nil {
		stream = p.oldJPEG
	} else if len(p.jtables) >= 4 && len(data) >= 2 && data[0] == 0xFF && data[1] == 0xD8 {
		// The tables stream is SOI, tables, EOI; the strip is SOI, frame and
		// scans, EOI. Joined they form a complete file.
		t := p.jtables
		if t[len(t)-2] == 0xFF && t[len(t)-1] == 0xD9 {
			t = t[:len(t)-2]
		}
		w.jbuf = append(append(w.jbuf[:0], t...), data[2:]...)
		stream = w.jbuf
	}
	// The chunks of a TIFF are already decoded in parallel.
	d := newJPEGDec(stream, p.lim, 1, nil)
	d.tiffRGB = p.Photometric != 6
	d.tiffMode = true
	d.excessPool = &p.f.jpegExcess
	pm, err := d.decode()
	if err != nil {
		return nil, err
	}
	if pm.Format.Sample != Uint8 || (p.oldJPEG == nil && pm.Format.Channels() != nsc) {
		return nil, tiffFormatErr("JPEG data has %d components of %d bits, the directory says %d samples of 8 bits",
			pm.Format.Channels(), pm.Format.BitDepth(), nsc)
	}
	if p.oldJPEG != nil {
		// The whole page is one stream: hand its rows over as they are.
		if pm.Rect.Dx() != p.Width || pm.Rect.Dy() != p.Height || pm.Format.Channels() != p.ns {
			return nil, tiffFormatErr("the JPEG interchange stream does not match the directory")
		}
		return pm.Pix8, nil
	}
	if pm.Rect.Dx() < cw || pm.Rect.Dy() < rows {
		return nil, tiffFormatErr("a JPEG strip or tile of %dx%d is smaller than the %dx%d it must fill",
			pm.Rect.Dx(), pm.Rect.Dy(), cw, rows)
	}
	dst := w.rawBuf(rawLen)
	for y := 0; y < rows; y++ {
		copy(dst[y*rowBytes:(y+1)*rowBytes], pm.Pix8[y*pm.Stride:])
	}
	return dst, nil
}
