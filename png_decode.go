package oneimage

import (
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"time"

	"recursiveai.org/go/oneimage/internal/flate"
)

// pngDecoder reads PNG and APNG.
//
// Pixels come out as stored: gAMA, cHRM, sRGB, iCCP and cICP are reported and
// not applied. Gray of 1, 2 and 4 bits is scaled to 8 bits with the integer
// 255/(2^n-1); a palette is expanded (to RGB, or NRGBA when tRNS is present)
// unless [DecodeRequest.KeepIndexed] asks for an *image.Paletted; a tRNS colour
// key becomes alpha 0 on matching pixels, compared at the stored depth. Adam7
// images decode to the same pixels as the non-interlaced image.
//
// An APNG gives one frame per animation frame, composited onto the full
// canvas as NRGBA (8 or 16 bits by the file's depth) after dispose and blend
// ops, with Delay from delay_num/delay_den (a zero denominator means 100)
// rounded to whole milliseconds. The default image counts as a frame only when
// an fcTL chunk precedes it.
//
// Checks: every chunk's CRC; chunk order (IHDR first, IEND last, IDAT
// consecutive, PLTE and tRNS before IDAT); duplicate chunks; APNG sequence
// numbers; a wrong zlib trailer is an error, a missing or cut-short one after
// complete image data is accepted; data after the image inside the zlib
// stream is ignored.
type pngDecoder struct{}

func (pngDecoder) Capabilities() Capabilities { return 0 }

func (pngDecoder) Identify(data []byte, lim Limits) (Info, error) {
	lim = lim.Resolved()
	f, err := parsePNG(data, lim, pngParseOpts{})
	if err != nil {
		return Info{}, err
	}
	info := Info{
		Format:    pngName,
		Width:     f.hdr.w,
		Height:    f.hdr.h,
		NumFrames: 1,
		BitDepth:  8,
		HasAlpha:  f.hdr.ct == 4 || f.hdr.ct == 6 || f.hasTRNS,
		HasICC:    f.hasICC,
		HasExif:   f.hasEXIF,
		HasXMP:    f.hasXMP,
		Metadata:  f.meta,
	}
	if f.hdr.depth == 16 {
		info.BitDepth = 16
	}
	if f.hasACTL {
		info.NumFrames = len(f.frames)
		info.LoopCount = clampPlays(f.numPlay)
		for _, fr := range f.frames {
			info.FrameInfo = append(info.FrameInfo, FrameInfo{Width: f.hdr.w, Height: f.hdr.h, Delay: apngDelay(fr.ctl.delayNum, fr.ctl.delayDen)})
		}
	}
	pi := f.info
	info.Details = &pi
	return info, nil
}

func clampPlays(n uint32) int {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(n)
}

func (pngDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	return decodePNG(data, req, pngParseOpts{})
}

func decodePNG(data []byte, req *DecodeRequest, o pngParseOpts) (*Image, error) {
	lim := req.Limits.Resolved()
	f, err := parsePNG(data, lim, o)
	if err != nil {
		return nil, err
	}
	w := &pngWork{f: f, lim: lim, par: workersFor(req.Parallelism), frameLimit: req.FrameLimit, input: len(data), cancelled: req.cancelled}
	img := &Image{Format: pngName, Metadata: f.meta}
	pi := f.info
	img.Details = &pi
	if !f.hasACTL {
		out, err := w.decodeImage(f.hdr, f.idat, f.idatSize, false, req.KeepIndexed)
		if err != nil {
			return nil, err
		}
		img.Frames = []Frame{{Image: out}}
		return img, nil
	}
	if err := w.decodeAnimation(img); err != nil {
		return nil, err
	}
	return img, nil
}

// pngWork holds what one decode reuses across frames.
type pngWork struct {
	f   *pngFile
	lim Limits
	// par is the goroutine cap of the call (see DecodeRequest.Parallelism).
	par int
	zr  *flate.Reader
	// input is the size of the file.
	input int
	// cancelled reports that the call's context is done.
	cancelled func() error
	// frameLimit, when positive, stops an animation after that many frames.
	frameLimit int
}

// segReader reads consecutive byte slices as one stream.
type segReader struct {
	segs [][]byte
}

func (s *segReader) Read(p []byte) (int, error) {
	for len(s.segs) > 0 && len(s.segs[0]) == 0 {
		s.segs = s.segs[1:]
	}
	if len(s.segs) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.segs[0])
	s.segs[0] = s.segs[0][n:]
	return n, nil
}

func pngOutFormat(h pngHeader, hasTRNS, expand bool) PixelFormat {
	s := Uint8
	if h.depth == 16 {
		s = Uint16
	}
	if expand {
		return PixelFormat{RGB, s, AlphaStraight}
	}
	alpha := AlphaNone
	if hasTRNS {
		alpha = AlphaStraight
	}
	switch h.ct {
	case 0:
		return PixelFormat{Gray, s, alpha}
	case 2:
		return PixelFormat{RGB, s, alpha}
	case 3:
		return PixelFormat{RGB, Uint8, alpha}
	case 4:
		return PixelFormat{Gray, s, AlphaStraight}
	}
	return PixelFormat{RGB, s, AlphaStraight}
}

// pngUnpacker turns one unfiltered scanline into output pixels.
type pngUnpacker struct {
	ct, depth uint8
	outCh     int
	hasKey    bool
	key       [3]uint32
	pal       [256][4]uint8
	palN      int
	scale     uint32
	indexOnly bool
}

func newPNGUnpacker(f *pngFile, h pngHeader, outCh int, indexOnly bool) *pngUnpacker {
	u := &pngUnpacker{ct: h.ct, depth: h.depth, outCh: outCh, indexOnly: indexOnly, scale: 1}
	if h.depth < 8 && h.ct == 0 {
		u.scale = 255 / (1<<h.depth - 1)
	}
	switch h.ct {
	case 0:
		if f.hasTRNS {
			u.hasKey = true
			u.key[0] = be16(f.trns)
		}
	case 2:
		if f.hasTRNS {
			u.hasKey = true
			u.key = [3]uint32{be16(f.trns), be16(f.trns[2:]), be16(f.trns[4:])}
		}
	case 3:
		u.palN = len(f.plte) / 3
		for i := 0; i < u.palN; i++ {
			u.pal[i] = [4]uint8{f.plte[3*i], f.plte[3*i+1], f.plte[3*i+2], 255}
			if f.hasTRNS && i < len(f.trns) {
				u.pal[i][3] = f.trns[i]
			}
		}
	}
	return u
}

var errPaletteIndex = errors.New("palette index outside PLTE")

// sample extracts sample i of a scanline of depth d <= 8.
func sample(raw []byte, i int, d uint) uint32 {
	if d == 8 {
		return uint32(raw[i])
	}
	off := uint(i) * d
	return uint32(raw[off>>3]>>(8-d-off&7)) & (1<<d - 1)
}

func (u *pngUnpacker) unpack8(dst, raw []byte, n int) error {
	oc := u.outCh
	d := uint(u.depth)
	switch u.ct {
	case 0:
		if d == 8 && !u.hasKey && oc == 1 {
			copy(dst[:n], raw[:n])
			return nil
		}
		for i := 0; i < n; i++ {
			v := sample(raw, i, d)
			g := uint8(v * u.scale)
			a := uint8(255)
			if u.hasKey && v == u.key[0] {
				a = 0
			}
			switch oc {
			case 1:
				dst[i] = g
			case 2:
				dst[2*i], dst[2*i+1] = g, a
			default:
				dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = g, g, g, a
			}
		}
	case 2:
		if !u.hasKey && oc == 3 {
			copy(dst[:3*n], raw[:3*n])
			return nil
		}
		for i := 0; i < n; i++ {
			r, g, b := raw[3*i], raw[3*i+1], raw[3*i+2]
			if oc == 3 {
				dst[3*i], dst[3*i+1], dst[3*i+2] = r, g, b
				continue
			}
			a := uint8(255)
			if u.hasKey && uint32(r) == u.key[0] && uint32(g) == u.key[1] && uint32(b) == u.key[2] {
				a = 0
			}
			dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = r, g, b, a
		}
	case 3:
		for i := 0; i < n; i++ {
			idx := int(sample(raw, i, d))
			if idx >= u.palN {
				return errPaletteIndex
			}
			if u.indexOnly {
				dst[i] = uint8(idx)
				continue
			}
			p := &u.pal[idx]
			if oc == 3 {
				dst[3*i], dst[3*i+1], dst[3*i+2] = p[0], p[1], p[2]
			} else {
				dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = p[0], p[1], p[2], p[3]
			}
		}
	case 4:
		if oc == 2 {
			copy(dst[:2*n], raw[:2*n])
			return nil
		}
		for i := 0; i < n; i++ {
			g, a := raw[2*i], raw[2*i+1]
			dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = g, g, g, a
		}
	default:
		copy(dst[:4*n], raw[:4*n])
	}
	return nil
}

func (u *pngUnpacker) unpack16(dst []uint16, raw []byte, n int) {
	oc := u.outCh
	rd := func(i int) uint16 { return uint16(raw[2*i])<<8 | uint16(raw[2*i+1]) }
	switch u.ct {
	case 0:
		for i := 0; i < n; i++ {
			g := rd(i)
			a := uint16(0xffff)
			if u.hasKey && uint32(g) == u.key[0] {
				a = 0
			}
			switch oc {
			case 1:
				dst[i] = g
			case 2:
				dst[2*i], dst[2*i+1] = g, a
			default:
				dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = g, g, g, a
			}
		}
	case 2:
		for i := 0; i < n; i++ {
			r, g, b := rd(3*i), rd(3*i+1), rd(3*i+2)
			if oc == 3 {
				dst[3*i], dst[3*i+1], dst[3*i+2] = r, g, b
				continue
			}
			a := uint16(0xffff)
			if u.hasKey && uint32(r) == u.key[0] && uint32(g) == u.key[1] && uint32(b) == u.key[2] {
				a = 0
			}
			dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = r, g, b, a
		}
	case 4:
		for i := 0; i < n; i++ {
			g, a := rd(2*i), rd(2*i+1)
			if oc == 2 {
				dst[2*i], dst[2*i+1] = g, a
			} else {
				dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = g, g, g, a
			}
		}
	default:
		for i := 0; i < 4*n; i++ {
			dst[i] = rd(i)
		}
	}
}

// pngUnfilter reverses a scanline filter in place (PNG 3rd ed. section 9.2).
// prev is the previous unfiltered scanline (zeros for the first).
func pngUnfilter(ft byte, cur, prev []byte, bpp int) error {
	n := len(cur)
	prev = prev[:n]
	switch ft {
	case 0:
	case 1:
		for i := bpp; i < n; i++ {
			cur[i] += cur[i-bpp]
		}
	case 2:
		for i := 0; i < n; i++ {
			cur[i] += prev[i]
		}
	case 3:
		for i := 0; i < bpp && i < n; i++ {
			cur[i] += prev[i] >> 1
		}
		for i := bpp; i < n; i++ {
			cur[i] += byte((uint(cur[i-bpp]) + uint(prev[i])) >> 1)
		}
	case 4:
		for i := 0; i < bpp && i < n; i++ {
			cur[i] += prev[i] // the left and upper-left neighbours are 0, so Paeth picks the one above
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
			cur[i] += byte(p)
		}
	default:
		return pngFormatErr("filter type %d", ft)
	}
	return nil
}

// decodeImage decodes one zlib stream of scanlines into an image of hdr's
// size. With expand the result is always NRGBA (APNG frames).
func (w *pngWork) decodeImage(h pngHeader, segs [][]byte, segSize int, expand, keepIdx bool) (image.Image, error) {
	f, lim := w.f, w.lim
	if err := lim.CheckFrame(pngName, h.w, h.h); err != nil {
		return nil, err
	}
	raw := pngRawSize(h.w, h.h, h.ct, h.depth, h.interlaced)
	// The compressed data is already in memory, so a header claiming far more
	// pixels than the data could ever hold fails before anything is allocated.
	if float64(raw) > lim.MaxExpansionRatio*float64(segSize)+1<<16 {
		return nil, &LimitError{Format: pngName, Limit: "expansion ratio", Value: raw, Max: int64(lim.MaxExpansionRatio)}
	}
	keepIdx = keepIdx && h.ct == 3 && !expand
	out := pngOutFormat(h, f.hasTRNS, expand)
	frameBPP := out.BytesPerPixel()
	if keepIdx {
		frameBPP = 1
	}
	if err := lim.CheckFrameBytes(pngName, h.w, h.h, frameBPP); err != nil {
		return nil, err
	}
	outCh := out.Channels()
	var pm *Pixmap
	var pal *image.Paletted
	if keepIdx {
		outCh = 1
		pal = image.NewPaletted(image.Rect(0, 0, h.w, h.h), pngPalette(f))
	} else {
		pm = NewPixmap(image.Rect(0, 0, h.w, h.h), out)
	}
	u := newPNGUnpacker(f, h, outCh, keepIdx)

	if w.zr == nil {
		w.zr = flate.NewZlibReader(nil)
	}
	zr := w.zr
	zr.Reset(&segReader{segs: append([][]byte(nil), segs...)}, true)
	zr.SetLimits(raw+1<<20, lim.MaxExpansionRatio)

	bitsPP := pngChannels(h.ct) * int(h.depth)
	bpp := max(1, bitsPP/8)
	passes := [][4]int{{0, 0, 1, 1}}
	if h.interlaced {
		passes = adam7[:]
	}
	var bufA, bufB, tmp8 []byte
	var tmp16 []uint16
	for _, p := range passes {
		x0, y0, dx, dy := p[0], p[1], p[2], p[3]
		if h.w <= x0 || h.h <= y0 {
			continue
		}
		pw := (h.w - x0 + dx - 1) / dx
		ph := (h.h - y0 + dy - 1) / dy
		rowBytes := (pw*bitsPP + 7) / 8
		if cap(bufA) < rowBytes+1 {
			bufA, bufB = make([]byte, rowBytes+1), make([]byte, rowBytes+1)
		}
		cur, prev := bufA[:rowBytes+1], bufB[:rowBytes+1]
		clear(prev)
		if h.interlaced {
			if keepIdx || out.Sample == Uint8 {
				tmp8 = grow8(tmp8, pw*outCh)
			} else {
				tmp16 = grow16(tmp16, pw*outCh)
			}
		}
		// process stores the unfiltered scanline r of this pass.
		process := func(r int, line []byte) error {
			y := y0 + r*dy
			switch {
			case keepIdx:
				dst := tmp8
				if !h.interlaced {
					dst = pal.Pix[y*pal.Stride : y*pal.Stride+pw]
				}
				if err := u.unpack8(dst, line, pw); err != nil {
					return pngFormatErr("%v", err)
				}
				if h.interlaced {
					for i := 0; i < pw; i++ {
						pal.Pix[y*pal.Stride+x0+i*dx] = tmp8[i]
					}
				}
			case out.Sample == Uint8:
				dst := tmp8
				if !h.interlaced {
					dst = pm.Pix8[y*pm.Stride : y*pm.Stride+pw*outCh]
				}
				if err := u.unpack8(dst, line, pw); err != nil {
					return pngFormatErr("%v", err)
				}
				if h.interlaced {
					row := pm.Pix8[y*pm.Stride:]
					for i := 0; i < pw; i++ {
						o := (x0 + i*dx) * outCh
						copy(row[o:o+outCh], tmp8[i*outCh:i*outCh+outCh])
					}
				}
			default:
				dst := tmp16
				if !h.interlaced {
					dst = pm.Pix16[y*pm.Stride : y*pm.Stride+pw*outCh]
				}
				u.unpack16(dst, line, pw)
				if h.interlaced {
					row := pm.Pix16[y*pm.Stride:]
					for i := 0; i < pw; i++ {
						o := (x0 + i*dx) * outCh
						copy(row[o:o+outCh], tmp16[i*outCh:i*outCh+outCh])
					}
				}
			}
			return nil
		}
		if !h.interlaced && w.par > 1 && int64(ph)*int64(rowBytes+1) >= pngPipelineMin {
			if err := pngPipeline(zr, ph, rowBytes, bpp, w.mapReadErr, process); err != nil {
				return nil, err
			}
			continue
		}
		for r := 0; r < ph; r++ {
			if _, err := io.ReadFull(zr, cur); err != nil {
				return nil, w.mapReadErr(err)
			}
			if err := pngUnfilter(cur[0], cur[1:], prev[1:], bpp); err != nil {
				return nil, err
			}
			if err := process(r, cur[1:]); err != nil {
				return nil, err
			}
			cur, prev = prev, cur
		}
	}
	// The image data is complete. Read to the end of the zlib stream to check
	// its trailer: a wrong checksum is an error, a missing one is not.
	if _, err := io.Copy(io.Discard, io.LimitReader(zr, 1<<22)); errors.Is(err, flate.ErrChecksum) {
		return nil, pngFormatErr("zlib checksum mismatch")
	}
	if keepIdx {
		return pal, nil
	}
	return pm, nil
}

func grow8(b []byte, n int) []byte {
	if cap(b) < n {
		return make([]byte, n)
	}
	return b[:n]
}

func grow16(b []uint16, n int) []uint16 {
	if cap(b) < n {
		return make([]uint16, n)
	}
	return b[:n]
}

func (w *pngWork) mapReadErr(err error) error {
	switch {
	case errors.Is(err, flate.ErrLimit):
		return &LimitError{Format: pngName, Limit: "expansion ratio", Max: int64(w.lim.MaxExpansionRatio)}
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return pngFormatErr("image data is shorter than the image")
	case errors.Is(err, flate.ErrChecksum):
		return pngFormatErr("zlib checksum mismatch")
	}
	return pngFormatErr("damaged zlib stream")
}

func pngPalette(f *pngFile) color.Palette {
	n := len(f.plte) / 3
	pal := make(color.Palette, n)
	for i := range pal {
		a := uint8(255)
		if f.hasTRNS && i < len(f.trns) {
			a = f.trns[i]
		}
		pal[i] = color.NRGBA{R: f.plte[3*i], G: f.plte[3*i+1], B: f.plte[3*i+2], A: a}
	}
	return pal
}

// decodeAnimation composites every frame onto the canvas (APNG specification
// section 4.7.2: dispose and blend ops).
func (w *pngWork) decodeAnimation(img *Image) error {
	f, lim := w.f, w.lim
	hdr := f.hdr
	if err := lim.CheckTotal(pngName, len(f.frames), hdr.w, hdr.h); err != nil {
		return err
	}
	// The canvas is as large as the image stored in IDAT, whether or not that
	// image is a frame, so check its size against the IDAT data once.
	raw := pngRawSize(hdr.w, hdr.h, hdr.ct, hdr.depth, hdr.interlaced)
	if float64(raw) > lim.MaxExpansionRatio*float64(f.idatSize)+1<<16 {
		return &LimitError{Format: pngName, Limit: "expansion ratio", Value: raw, Max: int64(lim.MaxExpansionRatio)}
	}
	fmtRGBA := PixelFormat{RGB, Uint8, AlphaStraight}
	full := uint64(255)
	if hdr.depth == 16 {
		fmtRGBA.Sample = Uint16
		full = 65535
	}
	if err := lim.CheckFrameBytes(pngName, hdr.w, hdr.h, fmtRGBA.BytesPerPixel()); err != nil {
		return err
	}
	kept := len(f.frames)
	if w.frameLimit > 0 {
		kept = min(kept, w.frameLimit)
	}
	if err := lim.checkFramesBytes(pngName, int64(kept)*int64(hdr.w)*int64(hdr.h)*int64(fmtRGBA.BytesPerPixel()), w.input); err != nil {
		return err
	}
	canvas := NewPixmap(image.Rect(0, 0, hdr.w, hdr.h), fmtRGBA)
	img.LoopCount = clampPlays(f.numPlay)
	var saved *Pixmap // canvas region to restore for dispose PREVIOUS
	var prevCtl pngFrameCtl
	havePrev := false
	prevDispose := uint8(0)
	for i := range f.frames {
		if err := w.cancelled(); err != nil {
			return err
		}
		fr := &f.frames[i]
		c := fr.ctl
		// Dispose the previous frame before drawing this one.
		if havePrev {
			switch prevDispose {
			case 1:
				clearRect(canvas, prevCtl)
			case 2:
				restoreRect(canvas, saved, prevCtl)
			}
		}
		segs, size := fr.data, fr.size
		if i == 0 && f.defaultIsFrame {
			segs, size = f.idat, f.idatSize
		}
		fh := pngHeader{w: c.w, h: c.h, depth: hdr.depth, ct: hdr.ct, interlaced: hdr.interlaced}
		pix, err := w.decodeImage(fh, segs, size, true, false)
		if err != nil {
			return err
		}
		frame := pix.(*Pixmap)
		dispose := c.dispose
		if i == 0 && dispose == 2 {
			dispose = 1 // on the first frame PREVIOUS acts as BACKGROUND
		}
		if dispose == 2 {
			saved = copyRect(canvas, c)
		}
		if hdr.depth == 16 {
			compose(canvas.Pix16, frame.Pix16, canvas.Stride, frame.Stride, c, c.blend == 1, full)
		} else {
			compose(canvas.Pix8, frame.Pix8, canvas.Stride, frame.Stride, c, c.blend == 1, full)
		}
		img.Frames = append(img.Frames, Frame{Image: canvas.Clone(), Delay: apngDelay(c.delayNum, c.delayDen)})
		prevCtl, prevDispose, havePrev = c, dispose, true
		if w.frameLimit > 0 && len(img.Frames) >= w.frameLimit {
			break
		}
	}
	return nil
}

// apngDelay is delay_num/delay_den seconds in whole milliseconds, ties to
// even; a zero denominator means 100 (APNG specification, fcTL).
func apngDelay(num, den uint16) time.Duration {
	d := int64(den)
	if d == 0 {
		d = 100
	}
	n := int64(num) * 1000
	q, r := n/d, n%d
	if 2*r > d || (2*r == d && q&1 == 1) {
		q++
	}
	return time.Duration(q) * time.Millisecond
}

func clearRect(p *Pixmap, c pngFrameCtl) {
	ch := p.Format.Channels()
	for r := 0; r < c.h; r++ {
		o := (c.y+r)*p.Stride + c.x*ch
		if p.Pix8 != nil {
			clear(p.Pix8[o : o+c.w*ch])
		} else {
			clear(p.Pix16[o : o+c.w*ch])
		}
	}
}

func copyRect(p *Pixmap, c pngFrameCtl) *Pixmap {
	q := NewPixmap(image.Rect(0, 0, c.w, c.h), p.Format)
	ch := p.Format.Channels()
	for r := 0; r < c.h; r++ {
		o := (c.y+r)*p.Stride + c.x*ch
		if p.Pix8 != nil {
			copy(q.Pix8[r*q.Stride:], p.Pix8[o:o+c.w*ch])
		} else {
			copy(q.Pix16[r*q.Stride:], p.Pix16[o:o+c.w*ch])
		}
	}
	return q
}

func restoreRect(p, saved *Pixmap, c pngFrameCtl) {
	ch := p.Format.Channels()
	for r := 0; r < c.h; r++ {
		o := (c.y+r)*p.Stride + c.x*ch
		if p.Pix8 != nil {
			copy(p.Pix8[o:o+c.w*ch], saved.Pix8[r*saved.Stride:])
		} else {
			copy(p.Pix16[o:o+c.w*ch], saved.Pix16[r*saved.Stride:])
		}
	}
}

// compose draws a frame onto the canvas rectangle. Blend op SOURCE replaces
// the rectangle; OVER composites NRGBA with the Porter-Duff
// "over" formula, rounding to nearest (the specification leaves the rounding
// open).
func compose[T uint8 | uint16](canvas, frame []T, cstride, fstride int, c pngFrameCtl, over bool, full uint64) {
	for r := 0; r < c.h; r++ {
		dst := canvas[(c.y+r)*cstride+c.x*4:][:c.w*4]
		src := frame[r*fstride:][:c.w*4]
		if !over {
			copy(dst, src)
			continue
		}
		for i := 0; i < len(src); i += 4 {
			sa := uint64(src[i+3])
			switch sa {
			case 0:
				continue
			case full:
				dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i], src[i+1], src[i+2], src[i+3]
				continue
			}
			da := uint64(dst[i+3])
			oa := sa*full + da*(full-sa)
			for k := 0; k < 3; k++ {
				dst[i+k] = T((uint64(src[i+k])*sa*full + uint64(dst[i+k])*da*(full-sa) + oa/2) / oa)
			}
			dst[i+3] = T((oa + full/2) / full)
		}
	}
}

// pngPipelineMin is the raw size from which inflating and unfiltering run on
// separate goroutines.
const pngPipelineMin = 1 << 19

// pngPipeline reads the ph scanlines of a non-interlaced image from zr on a
// goroutine, in batches, while this goroutine unfilters them and hands each
// to process. Only this goroutine touches the output; the reader runs ahead
// by a few batches. An error while reading is reported after the rows before
// it have been processed, as when the two ran in turn.
func pngPipeline(zr io.Reader, ph, rowBytes, bpp int, mapErr func(error) error, process func(r int, line []byte) error) error {
	type batch struct {
		buf  []byte
		rows int
		err  error
	}
	stride := rowBytes + 1
	per := max(1, (128<<10)/stride)
	free := make(chan []byte, 4)
	for i := 0; i < cap(free); i++ {
		free <- make([]byte, per*stride)
	}
	full := make(chan batch, cap(free))
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(full)
		for r := 0; r < ph; {
			var buf []byte
			select {
			case buf = <-free:
			case <-stop:
				return
			}
			n := min(per, ph-r)
			got, err := io.ReadFull(zr, buf[:n*stride])
			rows := got / stride
			full <- batch{buf: buf, rows: rows, err: err}
			if err != nil {
				return
			}
			r += n
		}
	}()
	finish := func() {
		close(stop)
		for range full { // let a blocked sender go
		}
		<-done
	}
	last := make([]byte, stride) // the previous batch's final row; zero above the image
	r := 0
	for b := range full {
		for i := 0; i < b.rows; i++ {
			cur := b.buf[i*stride : (i+1)*stride]
			prev := last
			if i > 0 {
				prev = b.buf[(i-1)*stride : i*stride]
			}
			if err := pngUnfilter(cur[0], cur[1:], prev[1:], bpp); err != nil {
				finish()
				return err
			}
			if err := process(r, cur[1:]); err != nil {
				finish()
				return err
			}
			r++
		}
		if b.rows > 0 {
			copy(last, b.buf[(b.rows-1)*stride:b.rows*stride])
		}
		if b.err != nil {
			finish()
			return mapErr(b.err)
		}
		free <- b.buf
	}
	<-done
	return nil
}
