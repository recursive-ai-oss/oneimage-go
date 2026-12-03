package oneimage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"io"
	"sort"
	"time"

	"recursiveai.org/go/oneimage/internal/flate"
	"recursiveai.org/go/oneimage/internal/quant"
)

// PNGColor selects how the encoder chooses the PNG colour type.
type PNGColor uint8

const (
	// PNGColorAuto writes truecolour or gray as supplied, except that an 8-bit
	// RGB or NRGBA image of at most 256 distinct colours becomes a palette
	// image. The pixels read back are identical either way.
	PNGColorAuto PNGColor = iota
	// PNGColorTruecolor never writes a palette: the colour type follows the
	// pixel format (gray, gray+alpha, RGB or NRGBA).
	PNGColorTruecolor
	// PNGColorIndexed always writes a palette. An image of more than
	// MaxColors colours is reduced with a median-cut quantizer (16-bit samples
	// are first rounded to 8 bits); fewer colours are kept exactly.
	PNGColorIndexed
)

// PNGFilter selects the scanline filter.
type PNGFilter uint8

const (
	// PNGFilterAdaptive picks, per scanline, the filter with the smallest sum
	// of absolute values (the heuristic PNG 3rd ed. section 12.8 suggests).
	// Palette and sub-byte images use no filter.
	PNGFilterAdaptive PNGFilter = iota
	// PNGFilterNone, PNGFilterSub, PNGFilterUp, PNGFilterAverage and
	// PNGFilterPaeth use that filter type on every scanline.
	PNGFilterNone
	// PNGFilterSub predicts each byte from the one to its left.
	PNGFilterSub
	// PNGFilterUp predicts each byte from the one above.
	PNGFilterUp
	// PNGFilterAverage predicts from the mean of the left and upper bytes.
	PNGFilterAverage
	// PNGFilterPaeth predicts with the Paeth predictor (PNG section 9.4).
	PNGFilterPaeth
)

// Deflate compression levels for [PNGOptions.Compression].
const (
	// PNGNoCompression stores the data uncompressed.
	PNGNoCompression = -1
	// PNGDefaultCompression is level 6. It is the value 0, so a zero
	// PNGOptions uses it.
	PNGDefaultCompression = 0
	// PNGBestSpeed is level 1; PNGBestCompression is level 9.
	PNGBestSpeed       = 1
	PNGBestCompression = 9
)

// PNGOptions configures the PNG encoder. The zero value is the default.
type PNGOptions struct {
	// Color chooses the colour type; the default is PNGColorAuto.
	Color PNGColor
	// Compression is the deflate level: PNGNoCompression (stored), 0 for the
	// default (6), or 1 to 9. Other values are an error.
	Compression int
	// Filter is the scanline filter; the default is PNGFilterAdaptive.
	Filter PNGFilter
	// MaxColors bounds the palette for PNGColorIndexed, 2 to 256; 0 means 256.
	MaxColors int
	// StripMetadata leaves out the ICC profile, Exif, XMP, text chunks and
	// colour chunks that would otherwise be carried over from the image.
	StripMetadata bool
}

// pngEncoder writes PNG and, for more than one frame, APNG.
//
// Samples are written as supplied: 8 or 16 bits, gray or RGB, with alpha when
// the pixel format has it (premultiplied input is converted to straight alpha,
// float input is rounded to 16 bits). When frames differ in format the widest
// of them is used. Animations store each frame after the first as the
// smallest rectangle that changes the canvas, with dispose op NONE and blend op
// SOURCE, so decoding reproduces every frame exactly; the loop count is
// Image.LoopCount and a frame's delay is rounded to whole milliseconds. The
// first frame is also the default image, so non-animating decoders see it.
//
// Carried over from the image: ICC profile (iCCP), Exif (eXIf), XMP and text
// chunks, and, when Details is a *PNGInfo, gAMA, cHRM, sRGB and cICP. Text
// entries with an invalid keyword are skipped. Output is deterministic.
type pngEncoder struct{}

// EncodePNG writes img as PNG (APNG when it has several frames). opts may be
// nil for the defaults. It is Encode with the "png" format.
func EncodePNG(w io.Writer, img image.Image, opts *PNGOptions) error {
	if img == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	return Encode(w, img, pngName, opts)
}

func (pngEncoder) Encode(w io.Writer, img *Image, opts any, _ *EncodeRequest) error {
	var o PNGOptions
	switch v := opts.(type) {
	case nil:
	case *PNGOptions:
		if v != nil {
			o = *v
		}
	case PNGOptions:
		o = v
	default:
		return errOptions(pngName, opts)
	}
	if o.Compression < PNGNoCompression || o.Compression > PNGBestCompression {
		return fmt.Errorf("%w: PNG compression level %d is outside -1..9", ErrOperation, o.Compression)
	}
	if o.MaxColors < 0 || o.MaxColors == 1 || o.MaxColors > 256 {
		return fmt.Errorf("%w: PNG MaxColors %d is outside 2..256", ErrOperation, o.MaxColors)
	}
	if o.Color > PNGColorIndexed || o.Filter > PNGFilterPaeth {
		return fmt.Errorf("%w: unknown PNG option value", ErrOperation)
	}
	if len(img.Frames) == 0 {
		return fmt.Errorf("%w: image has no frames", ErrOperation)
	}
	e := &pngEnc{opts: o, img: img, par: img.par}
	if err := e.prepare(); err != nil {
		return err
	}
	return e.write(w)
}

// pngRaster is one frame in output sample layout: one byte per 8-bit sample,
// two (big-endian) per 16-bit sample, or one index byte per pixel when indexed.
type pngRaster struct {
	pix []byte
}

type pngEnc struct {
	par    int // goroutine cap for this encode
	opts   PNGOptions
	img    *Image
	w, h   int
	format PixelFormat // normalised sample format of the frames
	frames []*Pixmap

	indexed bool
	palette [][4]uint8
	idxBits int // bits per index for indexed output

	// Output layout.
	colorType uint8
	depth     uint8
	pxBytes   int // bytes per pixel in a raster
	rasters   []pngRaster
}

func (e *pngEnc) prepare() error {
	img := e.img
	e.frames = make([]*Pixmap, len(img.Frames))
	target := PixelFormat{Model: Gray, Sample: Uint8, Alpha: AlphaNone}
	for i, f := range img.Frames {
		pm := FromImage(f.Image)
		if pm == nil {
			return fmt.Errorf("%w: frame %d has no image", ErrOperation, i)
		}
		e.frames[i] = pm
		if i == 0 {
			e.w, e.h = pm.Rect.Dx(), pm.Rect.Dy()
		} else if pm.Rect.Dx() != e.w || pm.Rect.Dy() != e.h {
			return fmt.Errorf("%w: frame %d is %dx%d, frame 0 is %dx%d", ErrOperation, i, pm.Rect.Dx(), pm.Rect.Dy(), e.w, e.h)
		}
		if e.w == 0 || e.h == 0 {
			return fmt.Errorf("%w: empty image", ErrOperation)
		}
		if e.w > 0x7fffffff || e.h > 0x7fffffff {
			return &LimitError{Format: pngName, Limit: "dimension", Value: int64(max(e.w, e.h)), Max: 0x7fffffff}
		}
		fm := pm.Format
		if fm.Model != Gray && fm.Model != RGB {
			return &UnsupportedError{Format: pngName, Feature: "encoding " + fm.Model.String() + " pixels (convert to gray or RGB first)"}
		}
		if fm.Model == RGB {
			target.Model = RGB
		}
		if fm.Sample != Uint8 {
			target.Sample = Uint16
		}
		if fm.HasAlpha() {
			target.Alpha = AlphaStraight
		}
	}
	e.format = target
	for i, pm := range e.frames {
		c, err := pm.Convert(target)
		if err != nil {
			return err
		}
		e.frames[i] = c
	}

	if e.opts.Color != PNGColorTruecolor {
		if err := e.tryPalette(); err != nil {
			return err
		}
	}
	if !e.indexed {
		e.depth = uint8(target.Sample.Bits())
		switch {
		case target.Model == Gray && !target.HasAlpha():
			e.colorType = 0
		case target.Model == Gray:
			e.colorType = 4
		case !target.HasAlpha():
			e.colorType = 2
		default:
			e.colorType = 6
		}
		e.pxBytes = target.Channels() * target.Sample.Bits() / 8
		e.rasters = make([]pngRaster, len(e.frames))
		for i, pm := range e.frames {
			e.rasters[i] = pngRaster{pix: e.rasterOf(pm)}
		}
	}
	return nil
}

// rasterOf lays a normalised pixmap out as PNG sample bytes.
func (e *pngEnc) rasterOf(pm *Pixmap) []byte {
	ch := pm.Format.Channels()
	rowSamples := e.w * ch
	if pm.Pix8 != nil {
		if pm.Stride == rowSamples && len(pm.Pix8) == rowSamples*e.h {
			return pm.Pix8
		}
		out := make([]byte, rowSamples*e.h)
		for y := 0; y < e.h; y++ {
			copy(out[y*rowSamples:], pm.Pix8[y*pm.Stride:y*pm.Stride+rowSamples])
		}
		return out
	}
	out := make([]byte, 2*rowSamples*e.h)
	for y := 0; y < e.h; y++ {
		src := pm.Pix16[y*pm.Stride : y*pm.Stride+rowSamples]
		dst := out[y*2*rowSamples:]
		for i, v := range src {
			dst[2*i], dst[2*i+1] = byte(v>>8), byte(v)
		}
	}
	return out
}

// tryPalette decides whether to write a palette and, if so, builds it and the
// index rasters.
func (e *pngEnc) tryPalette() error {
	forced := e.opts.Color == PNGColorIndexed
	if !forced && (e.format.Model == Gray || e.format.Sample != Uint8) {
		return nil
	}
	maxColors := e.opts.MaxColors
	if maxColors == 0 {
		maxColors = 256
	}
	rgba := make([][]uint8, len(e.frames))
	for i, pm := range e.frames {
		c, err := pm.Convert(NRGBA8)
		if err != nil {
			return err
		}
		rgba[i] = tightRGBA8(c)
	}
	// Exact palette when the colours fit, in order of first appearance.
	limit := maxColors
	if !forced {
		limit = 256
	}
	seen := map[uint32]int{}
	var order []uint32
	exact := true
scan:
	for _, pix := range rgba {
		for i := 0; i+3 < len(pix); i += 4 {
			// PNG keeps the colour of fully transparent pixels, so they stay distinct.
			k := binary.BigEndian.Uint32(pix[i:])
			if _, ok := seen[k]; !ok {
				if len(order) == limit {
					exact = false
					break scan
				}
				seen[k] = len(order)
				order = append(order, k)
			}
		}
	}
	var colors [][4]uint8
	var index func(r, g, b, a uint8) int
	switch {
	case exact:
		for _, k := range order {
			colors = append(colors, [4]uint8{uint8(k >> 24), uint8(k >> 16), uint8(k >> 8), uint8(k)})
		}
		index = func(r, g, b, a uint8) int {
			return seen[uint32(r)<<24|uint32(g)<<16|uint32(b)<<8|uint32(a)]
		}
	case forced:
		pal := quant.Build(maxColors, rgba...)
		colors = pal.Colors
		index = func(r, g, b, a uint8) int { return int(pal.Index(r, g, b, a)) }
	default:
		return nil
	}
	// Entries with alpha below 255 go first so the tRNS chunk stays short.
	perm := make([]int, len(colors))
	for i := range perm {
		perm[i] = i
	}
	sort.SliceStable(perm, func(a, b int) bool {
		return colors[perm[a]][3] < 255 && colors[perm[b]][3] == 255
	})
	newIdx := make([]int, len(colors))
	e.palette = make([][4]uint8, len(colors))
	for n, old := range perm {
		newIdx[old] = n
		e.palette[n] = colors[old]
	}
	e.indexed = true
	e.colorType = 3
	e.pxBytes = 1
	switch n := len(e.palette); {
	case n <= 2:
		e.idxBits = 1
	case n <= 4:
		e.idxBits = 2
	case n <= 16:
		e.idxBits = 4
	default:
		e.idxBits = 8
	}
	e.depth = uint8(e.idxBits)
	e.rasters = make([]pngRaster, len(e.frames))
	for i, pix := range rgba {
		out := make([]byte, e.w*e.h)
		var lastKey uint32 = 1 // never a real key: alpha 1 with colour 0 is possible, so also track validity
		valid := false
		var lastIdx byte
		for p := 0; p < len(out); p++ {
			r, g, b, a := pix[4*p], pix[4*p+1], pix[4*p+2], pix[4*p+3]
			k := uint32(r)<<24 | uint32(g)<<16 | uint32(b)<<8 | uint32(a)
			if !valid || k != lastKey {
				lastKey, lastIdx, valid = k, byte(newIdx[index(r, g, b, a)]), true
			}
			out[p] = lastIdx
		}
		e.rasters[i] = pngRaster{pix: out}
	}
	return nil
}

func tightRGBA8(p *Pixmap) []uint8 {
	w4 := p.Rect.Dx() * 4
	if p.Stride == w4 && len(p.Pix8) == w4*p.Rect.Dy() {
		return p.Pix8
	}
	out := make([]uint8, w4*p.Rect.Dy())
	for y := 0; y < p.Rect.Dy(); y++ {
		copy(out[y*w4:], p.Pix8[y*p.Stride:y*p.Stride+w4])
	}
	return out
}

// pngChunkWriter writes chunks with their CRCs and remembers the first error.
type pngChunkWriter struct {
	w   io.Writer
	err error
	buf []byte
}

func (c *pngChunkWriter) chunk(typ string, parts ...[]byte) {
	if c.err != nil {
		return
	}
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	c.buf = binary.BigEndian.AppendUint32(c.buf[:0], uint32(n))
	c.buf = append(c.buf, typ...)
	for _, p := range parts {
		c.buf = append(c.buf, p...)
	}
	c.buf = binary.BigEndian.AppendUint32(c.buf, crc32.Checksum(c.buf[4:], crcTable))
	_, c.err = c.w.Write(c.buf)
}

// dataSink turns the compressed stream into IDAT or fdAT chunks.
type dataSink struct {
	c   *pngChunkWriter
	typ string
	seq *uint32 // non-nil for fdAT
	buf []byte
}

const idatChunkSize = 1 << 16

func (s *dataSink) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		k := min(len(p), idatChunkSize-len(s.buf))
		s.buf = append(s.buf, p[:k]...)
		p = p[k:]
		if len(s.buf) == idatChunkSize {
			s.flush()
		}
	}
	return n, s.c.err
}

func (s *dataSink) flush() {
	if len(s.buf) == 0 {
		return
	}
	if s.seq != nil {
		var q [4]byte
		binary.BigEndian.PutUint32(q[:], *s.seq)
		*s.seq++
		s.c.chunk(s.typ, q[:], s.buf)
	} else {
		s.c.chunk(s.typ, s.buf)
	}
	s.buf = s.buf[:0]
}

func (e *pngEnc) write(w io.Writer) error {
	cw := &pngChunkWriter{w: w}
	if _, err := w.Write(pngSignature); err != nil {
		return err
	}
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:], uint32(e.w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(e.h))
	ihdr[8], ihdr[9] = e.depth, e.colorType
	cw.chunk("IHDR", ihdr[:])

	e.writeMetadataBefore(cw)
	if e.indexed {
		plte := make([]byte, 0, 3*len(e.palette))
		ntrns := 0
		for i, c := range e.palette {
			plte = append(plte, c[0], c[1], c[2])
			if c[3] != 255 {
				ntrns = i + 1
			}
		}
		cw.chunk("PLTE", plte)
		if ntrns > 0 {
			trns := make([]byte, ntrns)
			for i := range trns {
				trns[i] = e.palette[i][3]
			}
			cw.chunk("tRNS", trns)
		}
	}
	animated := len(e.frames) > 1
	if animated {
		var a [8]byte
		binary.BigEndian.PutUint32(a[0:], uint32(len(e.frames)))
		binary.BigEndian.PutUint32(a[4:], uint32(max(e.img.LoopCount, 0)))
		cw.chunk("acTL", a[:])
	}
	e.writeMetadataText(cw)

	level := e.opts.Compression
	switch level {
	case PNGNoCompression:
		level = flate.NoCompression
	case PNGDefaultCompression:
		level = flate.DefaultCompression
	}
	var zw *flate.Writer
	if level == flate.NoCompression {
		zw = flate.NewZlibWriter(io.Discard, level)
	}

	var seq uint32
	for i := range e.frames {
		rect := image.Rect(0, 0, e.w, e.h)
		if i > 0 {
			rect = e.changedRect(i)
		}
		if animated {
			var f [26]byte
			binary.BigEndian.PutUint32(f[0:], seq)
			seq++
			binary.BigEndian.PutUint32(f[4:], uint32(rect.Dx()))
			binary.BigEndian.PutUint32(f[8:], uint32(rect.Dy()))
			binary.BigEndian.PutUint32(f[12:], uint32(rect.Min.X))
			binary.BigEndian.PutUint32(f[16:], uint32(rect.Min.Y))
			num, den := apngDelayFields(e.img.Frames[i].Delay)
			binary.BigEndian.PutUint16(f[20:], num)
			binary.BigEndian.PutUint16(f[22:], den)
			// Dispose op NONE (0) and blend op SOURCE (0) are the zero bytes.
			cw.chunk("fcTL", f[:])
		}
		sink := &dataSink{c: cw, typ: "IDAT"}
		if i > 0 {
			sink.typ, sink.seq = "fdAT", &seq
		}
		var err error
		if zw != nil {
			zw.Reset(sink, level, true)
			e.writeRows(zw, e.rasters[i].pix, rect)
			err = zw.Close()
		} else {
			pw := flate.NewParallel(sink, level, true, e.par)
			e.writeRowBands(pw, e.rasters[i].pix, rect)
			err = pw.Close()
		}
		if err != nil && cw.err == nil {
			cw.err = err
		}
		sink.flush()
		if cw.err != nil {
			return cw.err
		}
	}
	cw.chunk("IEND")
	return cw.err
}

// apngDelayFields stores a delay as milliseconds over 1000, or whole seconds
// when the milliseconds do not fit 16 bits.
func apngDelayFields(d time.Duration) (num, den uint16) {
	ms := int64((d + 500*time.Microsecond) / time.Millisecond)
	if ms < 0 {
		ms = 0
	}
	if ms <= 65535 {
		return uint16(ms), 1000
	}
	s := (ms + 500) / 1000
	if s > 65535 {
		s = 65535
	}
	return uint16(s), 1
}

// changedRect returns the smallest rectangle in which frame i differs from
// frame i-1; an identical frame gives a single pixel, since fcTL cannot be
// empty.
func (e *pngEnc) changedRect(i int) image.Rectangle {
	a, b := e.rasters[i-1].pix, e.rasters[i].pix
	px := e.pxBytes
	rowLen := e.w * px
	minY, maxY := -1, -1
	for y := 0; y < e.h; y++ {
		if !bytes.Equal(a[y*rowLen:(y+1)*rowLen], b[y*rowLen:(y+1)*rowLen]) {
			if minY < 0 {
				minY = y
			}
			maxY = y
		}
	}
	if minY < 0 {
		return image.Rect(0, 0, 1, 1)
	}
	minX, maxX := e.w, -1
	for y := minY; y <= maxY; y++ {
		ra, rb := a[y*rowLen:(y+1)*rowLen], b[y*rowLen:(y+1)*rowLen]
		for x := 0; x < minX; x++ {
			if !bytes.Equal(ra[x*px:(x+1)*px], rb[x*px:(x+1)*px]) {
				minX = x
				break
			}
		}
		for x := e.w - 1; x > maxX; x-- {
			if !bytes.Equal(ra[x*px:(x+1)*px], rb[x*px:(x+1)*px]) {
				maxX = x
				break
			}
		}
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}

// writeRows filters and compresses the scanlines of rect.
func (e *pngEnc) writeRows(zw *flate.Writer, pix []byte, rect image.Rectangle) {
	w, h := rect.Dx(), rect.Dy()
	bitsPP := e.pxBytes * 8
	if e.indexed {
		bitsPP = e.idxBits
	}
	rowBytes := (w*bitsPP + 7) / 8
	bpp := max(1, bitsPP/8)
	cur := make([]byte, rowBytes)
	prev := make([]byte, rowBytes)
	var cand [5][]byte
	for i := range cand {
		cand[i] = make([]byte, rowBytes+1)
	}
	srcRow := e.w * e.pxBytes
	for r := 0; r < h; r++ {
		src := pix[(rect.Min.Y+r)*srcRow+rect.Min.X*e.pxBytes:][:w*e.pxBytes]
		if e.indexed && e.idxBits < 8 {
			clear(cur)
			per := 8 / e.idxBits
			for x, v := range src {
				cur[x/per] |= v << (8 - e.idxBits*(x%per+1))
			}
		} else {
			copy(cur, src)
		}
		out := e.filterRow(cur, prev, bpp, &cand)
		zw.Write(out)
		cur, prev = prev, cur
	}
}

// writeRowBands filters the scanlines of rect in bands of about one deflate
// chunk and hands each band to p, which compresses earlier bands while later
// ones are still being filtered. A band's rows depend only on the raster, so
// the bytes are the same however the work is scheduled.
func (e *pngEnc) writeRowBands(p *flate.Parallel, pix []byte, rect image.Rectangle) {
	w, h := rect.Dx(), rect.Dy()
	bitsPP := e.pxBytes * 8
	if e.indexed {
		bitsPP = e.idxBits
	}
	rowBytes := (w*bitsPP + 7) / 8
	bpp := max(1, bitsPP/8)
	srcRow := e.w * e.pxBytes
	packed := e.indexed && e.idxBits < 8
	// rowAt returns scanline r as PNG sample bytes. Whole-byte rasters are
	// used in place; packed indexed rows are built into scratch.
	rowAt := func(r int, scratch []byte) []byte {
		src := pix[(rect.Min.Y+r)*srcRow+rect.Min.X*e.pxBytes:][:w*e.pxBytes]
		if !packed {
			return src
		}
		clear(scratch)
		per := 8 / e.idxBits
		for x, v := range src {
			scratch[x/per] |= v << (8 - e.idxBits*(x%per+1))
		}
		return scratch
	}
	bandRows := max(1, flate.ChunkSize/(rowBytes+1))
	for lo := 0; lo < h; lo += bandRows {
		hi := min(lo+bandRows, h)
		p.Submit(func() []byte {
			out := make([]byte, 0, (hi-lo)*(rowBytes+1))
			var scratchA, scratchB []byte
			if packed {
				scratchA, scratchB = make([]byte, rowBytes), make([]byte, rowBytes)
			}
			var cand [5][]byte
			for i := range cand {
				cand[i] = make([]byte, rowBytes+1)
			}
			prev := make([]byte, rowBytes) // the row above the image is zero
			if lo > 0 {
				prev = rowAt(lo-1, scratchA)
			}
			for r := lo; r < hi; r++ {
				cur := rowAt(r, scratchB)
				out = append(out, e.filterRow(cur, prev, bpp, &cand)...)
				prev = cur
				scratchA, scratchB = scratchB, scratchA
			}
			return out
		}, hi == h)
	}
}

// absTab is the cost of a filtered byte for the adaptive filter choice: its
// magnitude when read as a signed value (PNG 3rd ed. section 12.8).
var absTab = func() (t [256]uint8) {
	for i := range t {
		if i < 128 {
			t[i] = uint8(i)
		} else {
			t[i] = uint8(256 - i)
		}
	}
	return
}()

// filterRow applies the configured filter (or picks one) and returns the
// scanline with its filter byte.
func (e *pngEnc) filterRow(cur, prev []byte, bpp int, cand *[5][]byte) []byte {
	var ft int
	switch e.opts.Filter {
	case PNGFilterNone:
		ft = 0
	case PNGFilterSub:
		ft = 1
	case PNGFilterUp:
		ft = 2
	case PNGFilterAverage:
		ft = 3
	case PNGFilterPaeth:
		ft = 4
	default:
		if e.indexed || e.depth < 8 {
			ft = 0
			break
		}
		best, bestSum := 0, -1
		for t := 0; t < 5; t++ {
			sum := filterSum(t, cur, prev, bpp, cand[t])
			if bestSum < 0 || sum < bestSum {
				best, bestSum = t, sum
			}
		}
		return cand[best]
	}
	applyFilter(ft, cur, prev, bpp, cand[0])
	return cand[0]
}

// filterSum is applyFilter that also returns the sum of the filtered bytes'
// magnitudes, in one pass.
func filterSum(ft int, cur, prev []byte, bpp int, out []byte) int {
	out[0] = byte(ft)
	n := len(cur)
	o := out[1 : 1+n]
	prev = prev[:n]
	sum := 0
	switch ft {
	case 0:
		copy(o, cur)
		for _, v := range cur {
			sum += int(absTab[v])
		}
	case 1:
		k := min(bpp, n)
		copy(o[:k], cur)
		for _, v := range cur[:k] {
			sum += int(absTab[v])
		}
		for i := bpp; i < n; i++ {
			v := cur[i] - cur[i-bpp]
			o[i] = v
			sum += int(absTab[v])
		}
	case 2:
		for i, c := range cur {
			v := c - prev[i]
			o[i] = v
			sum += int(absTab[v])
		}
	case 3:
		for i := 0; i < n && i < bpp; i++ {
			v := cur[i] - prev[i]>>1
			o[i] = v
			sum += int(absTab[v])
		}
		for i := bpp; i < n; i++ {
			v := cur[i] - byte((uint(cur[i-bpp])+uint(prev[i]))>>1)
			o[i] = v
			sum += int(absTab[v])
		}
	default:
		for i := 0; i < n && i < bpp; i++ {
			v := cur[i] - prev[i]
			o[i] = v
			sum += int(absTab[v])
		}
		for i := bpp; i < n; i++ {
			a, b, c := int(cur[i-bpp]), int(prev[i]), int(prev[i-bpp])
			pa, pb, pc := b-c, a-c, a+b-2*c
			if pa < 0 {
				pa = -pa
			}
			if pb < 0 {
				pb = -pb
			}
			if pc < 0 {
				pc = -pc
			}
			p := a
			if pb < pa {
				pa, p = pb, b
			}
			if pc < pa {
				p = c
			}
			v := cur[i] - byte(p)
			o[i] = v
			sum += int(absTab[v])
		}
	}
	return sum
}

// applyFilter writes the filter byte and the filtered scanline to out
// (PNG 3rd ed. section 9.2).
func applyFilter(ft int, cur, prev []byte, bpp int, out []byte) {
	out[0] = byte(ft)
	o := out[1:]
	n := len(cur)
	switch ft {
	case 0:
		copy(o, cur)
	case 1:
		copy(o[:min(bpp, n)], cur)
		for i := bpp; i < n; i++ {
			o[i] = cur[i] - cur[i-bpp]
		}
	case 2:
		for i := 0; i < n; i++ {
			o[i] = cur[i] - prev[i]
		}
	case 3:
		for i := 0; i < n && i < bpp; i++ {
			o[i] = cur[i] - prev[i]>>1
		}
		for i := bpp; i < n; i++ {
			o[i] = cur[i] - byte((uint(cur[i-bpp])+uint(prev[i]))>>1)
		}
	default:
		for i := 0; i < n && i < bpp; i++ {
			o[i] = cur[i] - prev[i]
		}
		for i := bpp; i < n; i++ {
			a, b, c := int(cur[i-bpp]), int(prev[i]), int(prev[i-bpp])
			pa, pb, pc := b-c, a-c, a+b-2*c
			if pa < 0 {
				pa = -pa
			}
			if pb < 0 {
				pb = -pb
			}
			if pc < 0 {
				pc = -pc
			}
			p := a
			if pb < pa {
				pa, p = pb, b
			}
			if pc < pa {
				p = c
			}
			o[i] = cur[i] - byte(p)
		}
	}
}

// writeMetadataBefore writes the colour chunks that must precede PLTE and IDAT.
func (e *pngEnc) writeMetadataBefore(cw *pngChunkWriter) {
	if e.opts.StripMetadata {
		return
	}
	pi, _ := e.img.Details.(*PNGInfo)
	if pi != nil {
		if pi.CICP != nil {
			cw.chunk("cICP", pi.CICP[:])
		}
		if pi.SRGBIntent != nil {
			cw.chunk("sRGB", []byte{*pi.SRGBIntent})
		}
	}
	if len(e.img.Metadata.ICC) > 0 {
		cw.chunk("iCCP", []byte("ICC profile\x00\x00"), zlibBytes(e.img.Metadata.ICC))
	}
	if pi != nil {
		if pi.Gamma != nil {
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], *pi.Gamma)
			cw.chunk("gAMA", b[:])
		}
		if pi.Chromaticities != nil {
			var b [32]byte
			for i, v := range pi.Chromaticities {
				binary.BigEndian.PutUint32(b[4*i:], v)
			}
			cw.chunk("cHRM", b[:])
		}
	}
}

// writeMetadataText writes Exif, XMP and text chunks (before IDAT, after
// PLTE, where PNG allows them).
func (e *pngEnc) writeMetadataText(cw *pngChunkWriter) {
	if e.opts.StripMetadata {
		return
	}
	m := &e.img.Metadata
	if len(m.Exif) > 0 {
		cw.chunk("eXIf", m.Exif)
	}
	for _, t := range m.Text {
		kw := utf8ToLatin1(t.Keyword)
		if len(kw) < 1 || len(kw) > 79 || bytes.IndexByte(kw, 0) >= 0 {
			continue
		}
		latin := isLatin1(t.Text) && !bytes.ContainsRune([]byte(t.Text), 0)
		switch {
		case t.International || !latin:
			var flag byte
			text := []byte(t.Text)
			if t.Compressed {
				flag = 1
				text = zlibBytes(text)
			}
			cw.chunk("iTXt", kw, []byte{0, flag, 0}, []byte(t.Language), []byte{0}, []byte(t.TranslatedKeyword), []byte{0}, text)
		case t.Compressed:
			cw.chunk("zTXt", kw, []byte{0, 0}, zlibBytes(utf8ToLatin1(t.Text)))
		default:
			cw.chunk("tEXt", kw, []byte{0}, utf8ToLatin1(t.Text))
		}
	}
	if len(m.XMP) > 0 {
		cw.chunk("iTXt", []byte(xmpKeyword), []byte{0, 0, 0, 0, 0}, m.XMP)
	}
}

func isLatin1(s string) bool {
	for _, r := range s {
		if r > 0xff {
			return false
		}
	}
	return true
}

func zlibBytes(b []byte) []byte {
	var buf bytes.Buffer
	zw := flate.NewZlibWriter(&buf, 9)
	zw.Write(b)
	zw.Close()
	return buf.Bytes()
}
