package oneimage

import (
	"fmt"
	"image"
	"io"

	"recursiveai.org/go/oneimage/internal/lzw"
	"recursiveai.org/go/oneimage/internal/quant"
)

// GIFOptions configures the GIF encoder. The zero value is the default.
type GIFOptions struct {
	// MaxColors bounds the palette of a frame, 2 to 256; 0 means 256. A
	// transparent entry counts toward it.
	MaxColors int
	// Dither spreads the error of a reduction to MaxColors or to a fixed
	// palette; the default is Floyd–Steinberg. A frame that fits its palette
	// exactly is never dithered.
	Dither Dither
	// Quantizer chooses the palette of a frame that has more colours than fit;
	// the default is Wu's. The fixed-palette quantizers always use their own
	// palette, which must fit MaxColors.
	Quantizer Quantizer
	// FrameDifferencing stores each frame after the first as the smallest
	// rectangle that changes the screen. The decoded animation is the same;
	// the file is smaller. A frame that changes nothing becomes a one-pixel
	// frame so that it keeps its delay.
	FrameDifferencing bool
	// StripMetadata leaves out the ICC profile and XMP packet that would
	// otherwise be carried over from the image.
	StripMetadata bool
}

// gifEncoder writes GIF89a.
//
// Every frame of the image becomes a GIF frame (all must have the same size, at
// most 65535 by 65535); Frame.Delay is rounded to hundredths of a second
// (clamped to 655.35 s). Pixels with alpha below 128 are transparent, the rest
// opaque: GIF has no partial transparency and the alpha of the others is
// dropped. A frame with at most MaxColors colours (a transparent entry counted)
// is written exactly. Otherwise the palette comes from GIFOptions.Quantizer
// and the pixels are mapped with GIFOptions.Dither.
//
// Palettes: the first frame's palette is the global table; a later frame reuses
// it when it contains all the frame's colours (or, for a frame that must be
// reduced, when it is within twice the error of the frame's own palette, or a
// mean squared error of 24) and otherwise carries a local table. Animations keep a
// spare transparent entry in their global palette when there is room.
// Transparent pixels never take or give dither error.
//
// Frames are drawn "leave in place". Where a frame makes an opaque pixel
// transparent again, the frame before it is written as a whole screen with
// "restore to background" disposal, so any animation is reproduced exactly.
//
// A loop count of 0 writes a NETSCAPE2.0 forever; 1 writes no extension (one
// play); n writes n plays. A single frame writes no loop extension. The ICC
// profile and XMP packet of the image are written as application extensions
// unless StripMetadata is set. Output depends only on the image and options.
type gifEncoder struct{}

// EncodeGIF writes img as GIF; an animation for an *Image with several frames.
// opts may be nil for the defaults. It is Encode with the "gif" format.
func EncodeGIF(w io.Writer, img image.Image, opts *GIFOptions) error {
	if img == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	return Encode(w, img, gifName, opts)
}

func (gifEncoder) Encode(w io.Writer, img *Image, opts any, _ *EncodeRequest) error {
	var o GIFOptions
	switch v := opts.(type) {
	case nil:
	case *GIFOptions:
		if v != nil {
			o = *v
		}
	case GIFOptions:
		o = v
	default:
		return errOptions(gifName, opts)
	}
	if o.MaxColors == 0 {
		o.MaxColors = 256
	}
	if o.MaxColors < 2 || o.MaxColors > 256 {
		return fmt.Errorf("%w: GIF MaxColors %d is outside 2..256", ErrOperation, o.MaxColors)
	}
	if !o.Dither.Valid() || o.Quantizer > QuantizerWerner {
		return fmt.Errorf("%w: unknown GIF dither or quantizer", ErrOperation)
	}
	if fp := o.Quantizer.fixedPalette(); fp != nil && len(fp)+1 > o.MaxColors {
		return fmt.Errorf("%w: the %s palette has %d colours and a transparent entry, more than MaxColors %d", ErrOperation, o.Quantizer, len(fp), o.MaxColors)
	}
	if len(img.Frames) == 0 {
		return fmt.Errorf("%w: image has no frames", ErrOperation)
	}
	e := &gifEnc{opts: o, img: img, par: img.par}
	if err := e.load(); err != nil {
		return err
	}
	e.plan()
	out := e.assemble()
	_, err := w.Write(out)
	return err
}

// gifPal is a palette under construction: opaque colours, then at most one
// transparent entry.
type gifPal struct {
	colors  []quant.RGB
	nOpaque int
	trans   int // index of the transparent entry, or -1
	lookup  colourMap
}

func rgbKey(r, g, b uint8) uint32 { return uint32(r)<<16 | uint32(g)<<8 | uint32(b) }

func newGIFPal(opaque []quant.RGB, withTrans bool) *gifPal {
	p := &gifPal{colors: append([]quant.RGB(nil), opaque...), nOpaque: len(opaque), trans: -1}
	for i, c := range opaque {
		p.lookup.add(rgbKey(c[0], c[1], c[2]), uint8(i))
	}
	if withTrans {
		p.trans = len(p.colors)
		p.colors = append(p.colors, quant.RGB{})
	}
	return p
}

// tableBits is the smallest b of at least 1 for which 1<<b entries hold n.
func tableBits(n int) int {
	b := 1
	for 1<<uint(b) < n {
		b++
	}
	return b
}

// gifOutFrame is one frame ready to be written.
type gifOutFrame struct {
	rect     image.Rectangle
	idx      []uint8
	pal      *gifPal
	local    bool
	trans    int // palette index not drawn, or -1
	disposal GIFDisposal
	delayCS  int
}

type gifEnc struct {
	par    int // goroutine cap for this encode
	opts   GIFOptions
	img    *Image
	w, h   int
	pix    [][]uint8 // tight NRGBA per frame
	frames []gifOutFrame
	global *gifPal
}

func (e *gifEnc) load() error {
	n := len(e.img.Frames)
	for i, f := range e.img.Frames {
		if f.Image == nil {
			return fmt.Errorf("%w: frame %d has no pixels", ErrOperation, i)
		}
	}
	// Frames convert independently of each other.
	type loaded struct {
		pix  []uint8
		w, h int
		err  error
	}
	res := make([]loaded, n)
	size := int64(1)
	if b := e.img.Frames[0].Image.Bounds(); b.Dx() > 0 && b.Dy() > 0 {
		size = int64(b.Dx()) * int64(b.Dy())
	}
	parallelRows(e.par, n, int64(n)*size*4, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			r := &res[i]
			r.pix, r.w, r.h, r.err = straightRGBA(e.img.Frames[i].Image)
		}
	})
	for i, r := range res {
		if r.err != nil {
			return r.err
		}
		if i == 0 {
			e.w, e.h = r.w, r.h
			if r.w < 1 || r.h < 1 || r.w > 65535 || r.h > 65535 {
				return fmt.Errorf("%w: GIF images are 1 to 65535 pixels on a side, not %dx%d", ErrOperation, r.w, r.h)
			}
		} else if r.w != e.w || r.h != e.h {
			return fmt.Errorf("%w: frame %d is %dx%d, the first is %dx%d", ErrOperation, i, r.w, r.h, e.w, e.h)
		}
		e.pix = append(e.pix, r.pix)
	}
	return nil
}

// opaqueToTransparent reports whether any pixel is visible in a and not in b.
func opaqueToTransparent(a, b []uint8) bool {
	for i := 3; i < len(a); i += 4 {
		if a[i] >= quant.OpaqueAlpha && b[i] < quant.OpaqueAlpha {
			return true
		}
	}
	return false
}

// changedRect is the bounding box of the pixels of cur that are visible and
// differ from base (nil base: a blank screen).
func changedRect(cur, base []uint8, w, h int) image.Rectangle {
	r := image.Rectangle{Min: image.Point{X: w, Y: h}}
	for y := 0; y < h; y++ {
		row := cur[4*w*y : 4*w*(y+1)]
		for x := 0; x < w; x++ {
			p := row[4*x : 4*x+4]
			if p[3] < quant.OpaqueAlpha {
				continue
			}
			if base != nil {
				q := base[4*(w*y+x) : 4*(w*y+x)+4]
				if q[3] >= quant.OpaqueAlpha && q[0] == p[0] && q[1] == p[1] && q[2] == p[2] {
					continue
				}
			}
			r.Min.X, r.Min.Y = min(r.Min.X, x), min(r.Min.Y, y)
			r.Max.X, r.Max.Y = max(r.Max.X, x+1), max(r.Max.Y, y+1)
		}
	}
	if r.Max.X == 0 {
		return image.Rectangle{}
	}
	return r
}

func crop(pix []uint8, w int, r image.Rectangle) []uint8 {
	out := make([]uint8, 0, 4*r.Dx()*r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		out = append(out, pix[4*(y*w+r.Min.X):4*(y*w+r.Max.X)]...)
	}
	return out
}

// scanColours lists the distinct opaque colours of an RGBA buffer in order of
// first appearance and whether any pixel is transparent. It stops with exact
// false as soon as more than limit colours are seen.
func scanColours(pix []uint8, limit int) (cols []quant.RGB, trans, exact bool) {
	var seen colourMap
	var last uint32 = 1 << 24
	exact = true
	for i := 0; i+3 < len(pix); i += 4 {
		if pix[i+3] < quant.OpaqueAlpha {
			trans = true
			if !exact {
				return cols, trans, false
			}
			continue
		}
		if !exact {
			continue
		}
		k := rgbKey(pix[i], pix[i+1], pix[i+2])
		if k == last {
			continue
		}
		last = k
		if _, ok := seen.get(k); ok {
			continue
		}
		if len(cols) == limit {
			exact = false // keep scanning: a transparent pixel still matters
			continue
		}
		seen.add(k, 0)
		cols = append(cols, quant.RGB{pix[i], pix[i+1], pix[i+2]})
	}
	return cols, trans, exact
}

// meanSqErr is the mean squared RGB distance from the opaque pixels to their
// nearest palette colour.
func meanSqErr(pix []uint8, pal []quant.RGB) float64 {
	m := quant.NewMapper(pal)
	var sum float64
	var n int
	for i := 0; i+3 < len(pix); i += 4 {
		if pix[i+3] < quant.OpaqueAlpha {
			continue
		}
		c := pal[m.Nearest(int(pix[i]), int(pix[i+1]), int(pix[i+2]))]
		dr, dg, db := float64(int(pix[i])-int(c[0])), float64(int(pix[i+1])-int(c[1])), float64(int(pix[i+2])-int(c[2]))
		sum += dr*dr + dg*dg + db*db
		n++
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func (e *gifEnc) plan() {
	n := len(e.img.Frames)
	animated := n > 1
	needClear := make([]bool, n+1)
	for i := 1; i < n; i++ {
		needClear[i] = opaqueToTransparent(e.pix[i-1], e.pix[i])
	}
	full := image.Rect(0, 0, e.w, e.h)
	fixed := e.opts.Quantizer.fixedPalette()
	if fixed != nil {
		e.global = newGIFPal(fixed, true)
	}
	e.frames = make([]gifOutFrame, n)
	doFrame := func(i int) {
		var base []uint8
		if i > 0 && !needClear[i] {
			base = e.pix[i-1]
		}
		forceFull := i+1 < n && needClear[i+1]
		rect := full
		if e.opts.FrameDifferencing && !forceFull {
			rect = changedRect(e.pix[i], base, e.w, e.h)
		}
		of := gifOutFrame{rect: rect}
		switch {
		case forceFull:
			of.disposal = GIFDisposalBackground
		case animated:
			of.disposal = GIFDisposalKeep
		}
		ms := e.img.Frames[i].Delay.Milliseconds()
		of.delayCS = int(min(max((ms+5)/10, 0), 65535))
		if rect.Empty() {
			e.emptyFrame(&of, i)
		} else {
			tight := e.pix[i]
			if rect != full {
				tight = crop(e.pix[i], e.w, rect)
			}
			e.paletteFrame(&of, tight, i, animated)
		}
		e.frames[i] = of
	}
	// The first frame fixes the global palette; the others only read it, so
	// they plan side by side.
	doFrame(0)
	parallelRows(e.par, n-1, int64(n)*int64(e.w)*int64(e.h)*4, func(lo, hi int) {
		for i := lo + 1; i < hi+1; i++ {
			doFrame(i)
		}
	})
}

// emptyFrame writes a frame that changes nothing as one pixel at the top left:
// the colour already there, or a transparent pixel.
func (e *gifEnc) emptyFrame(of *gifOutFrame, i int) {
	of.rect = image.Rect(0, 0, 1, 1)
	of.trans = -1
	p := e.pix[i][:4]
	if p[3] >= quant.OpaqueAlpha {
		of.pal = newGIFPal([]quant.RGB{{p[0], p[1], p[2]}}, false)
		of.idx = []uint8{0}
	} else {
		of.pal = newGIFPal([]quant.RGB{{0, 0, 0}}, true)
		of.idx = []uint8{uint8(of.pal.trans)}
		of.trans = of.pal.trans
	}
	of.local = true
	if e.global == nil {
		// Never happens for frames after the first; the first frame's palette
		// becomes the global table, so make this one global too.
		e.global, of.local = of.pal, false
	}
}

// paletteFrame chooses the palette of a frame, maps its pixels to indices and
// records them in of.
func (e *gifEnc) paletteFrame(of *gifOutFrame, tight []uint8, i int, animated bool) {
	w, h := of.rect.Dx(), of.rect.Dy()
	maxc := e.opts.MaxColors
	cols, tr, exact := scanColours(tight, maxc)
	if tr && exact && len(cols) == maxc {
		exact = false // no room left for the transparent entry
	}
	var pal *gifPal
	idx := make([]uint8, w*h)
	fixed := e.opts.Quantizer.fixedPalette() != nil
	g := e.global
	usable := func(p *gifPal) bool { return p != nil && (!tr || p.trans >= 0) }
	switch {
	case fixed:
		pal = e.global
	case exact:
		if g != nil && usable(g) {
			ok := true
			for _, c := range cols {
				if _, in := g.lookup.get(rgbKey(c[0], c[1], c[2])); !in {
					ok = false
					break
				}
			}
			if ok {
				pal = g
			}
		}
		if pal == nil {
			// The first frame of an animation keeps a spare transparent entry
			// for later frames when it fits.
			spare := g == nil && animated && len(cols) < maxc
			pal = newGIFPal(cols, tr || spare)
		}
	default:
		limit := maxc
		reserve := tr || (g == nil && animated)
		if reserve {
			limit--
		}
		own := e.reduce(limit, tight)
		if g != nil && usable(g) {
			errOwn := meanSqErr(tight, own)
			errG := meanSqErr(tight, g.colors[:g.nOpaque])
			if errG <= max2(2*errOwn, 24) {
				pal = g
			}
		}
		if pal == nil {
			pal = newGIFPal(own, reserve)
		}
	}
	if pal.nOpaque == 0 {
		// Nothing visible: every pixel is the transparent index.
		pal = newGIFPal([]quant.RGB{{0, 0, 0}}, true)
	}
	of.pal = pal
	of.trans = -1
	if tr {
		of.trans = pal.trans
	}
	if exact && !fixed {
		for p := 0; p < w*h; p++ {
			px := tight[4*p : 4*p+4]
			if px[3] < quant.OpaqueAlpha {
				idx[p] = uint8(pal.trans)
			} else {
				idx[p], _ = pal.lookup.get(rgbKey(px[0], px[1], px[2]))
			}
		}
	} else {
		trans := uint8(0)
		if pal.trans >= 0 {
			trans = uint8(pal.trans)
		}
		ditherIndices(idx, tight, 4*w, w, h, pal.colors[:pal.nOpaque], e.opts.Dither, trans)
	}
	of.idx = idx
	if e.global == nil {
		e.global = pal
	}
	of.local = pal != e.global
}

func max2(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func (e *gifEnc) reduce(limit int, tight []uint8) []quant.RGB {
	var cols []quant.RGB
	switch e.opts.Quantizer {
	case QuantizerOctree:
		cols = quant.Octree(limit, tight)
	default:
		cols = quant.Wu(limit, tight)
	}
	if len(cols) == 0 {
		cols = []quant.RGB{{0, 0, 0}}
	}
	return cols
}

func put16(b []byte, v int) []byte { return append(b, byte(v), byte(v>>8)) }

func gifTable(b []byte, p *gifPal) []byte {
	n := 1 << uint(tableBits(len(p.colors)))
	for i := 0; i < n; i++ {
		var c quant.RGB
		if i < len(p.colors) {
			c = p.colors[i]
		}
		b = append(b, c[0], c[1], c[2])
	}
	return b
}

func (e *gifEnc) assemble() []byte {
	var b []byte
	b = append(b, "GIF89a"...)
	b = put16(b, e.w)
	b = put16(b, e.h)
	gp := e.global
	b = append(b, 0x80|7<<4|byte(tableBits(len(gp.colors))-1), 0, 0)
	b = gifTable(b, gp)
	n := len(e.frames)
	if n > 1 {
		switch lc := e.img.LoopCount; {
		case lc == 0:
			b = append(b, 0x21, 0xFF, 11)
			b = append(b, "NETSCAPE2.0"...)
			b = append(b, 3, 1, 0, 0, 0)
		case lc >= 2:
			b = append(b, 0x21, 0xFF, 11)
			b = append(b, "NETSCAPE2.0"...)
			b = append(b, 3, 1)
			b = put16(b, min(lc-1, 65535))
			b = append(b, 0)
		}
	}
	if !e.opts.StripMetadata {
		if icc := e.img.Metadata.ICC; len(icc) > 0 {
			b = append(b, 0x21, 0xFF, 11)
			b = append(b, "ICCRGBG1012"...)
			b = gifBlocks(b, icc)
		}
		if xmp := e.img.Metadata.XMP; len(xmp) > 0 {
			b = append(b, 0x21, 0xFF, 11)
			b = append(b, "XMP DataXMP"...)
			b = append(b, xmp...)
			b = append(b, 1)
			for v := 255; v >= 0; v-- {
				b = append(b, byte(v))
			}
			b = append(b, 0)
		}
	}
	// Frames compress independently; the bytes are joined in frame order.
	lzwData := make([][]byte, n)
	parallelRows(e.par, n, int64(n)*int64(e.w)*int64(e.h)*8, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			f := &e.frames[i]
			minCode := max(2, tableBits(len(f.pal.colors)))
			lzwData[i], _ = lzw.Append(nil, f.idx, lzw.Config{LitWidth: minCode})
		}
	})
	for i := range e.frames {
		f := &e.frames[i]
		if n > 1 || f.trans >= 0 {
			b = append(b, 0x21, 0xF9, 4)
			flags := byte(f.disposal) << 2
			t := byte(0)
			if f.trans >= 0 {
				flags |= 1
				t = byte(f.trans)
			}
			b = append(b, flags)
			b = put16(b, f.delayCS)
			b = append(b, t, 0)
		}
		b = append(b, 0x2C)
		b = put16(b, f.rect.Min.X)
		b = put16(b, f.rect.Min.Y)
		b = put16(b, f.rect.Dx())
		b = put16(b, f.rect.Dy())
		bits := tableBits(len(f.pal.colors))
		if f.local {
			b = append(b, 0x80|byte(bits-1))
			b = gifTable(b, f.pal)
		} else {
			b = append(b, 0)
		}
		minCode := max(2, tableBits(len(f.pal.colors)))
		b = append(b, byte(minCode))
		b = gifBlocks(b, lzwData[i])
	}
	return append(b, 0x3B)
}

// gifBlocks appends data as sub-blocks of at most 255 bytes and the terminator.
func gifBlocks(b, data []byte) []byte {
	for len(data) > 0 {
		n := min(len(data), 255)
		b = append(b, byte(n))
		b = append(b, data[:n]...)
		data = data[n:]
	}
	return append(b, 0)
}

// colourMap maps up to 256 packed RGB colours to a palette index, by open
// addressing in a table of 1024 slots (never more than a quarter full).
type colourMap struct {
	keys [1024]uint32 // key+1; 0 marks an empty slot
	vals [1024]uint8
}

func colourSlot(k uint32) uint32 { return (k * 0x9E3779B1) >> 22 }

func (m *colourMap) get(k uint32) (uint8, bool) {
	for i := colourSlot(k); ; i = (i + 1) & 1023 {
		switch m.keys[i] {
		case k + 1:
			return m.vals[i], true
		case 0:
			return 0, false
		}
	}
}

// add records k unless it is already present, so the first index wins.
func (m *colourMap) add(k uint32, v uint8) {
	i := colourSlot(k)
	for ; m.keys[i] != 0; i = (i + 1) & 1023 {
		if m.keys[i] == k+1 {
			return
		}
	}
	m.keys[i], m.vals[i] = k+1, v
}
