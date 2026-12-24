package oneimage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneimage/internal/vp8"
	"recursiveai.org/go/oneimage/internal/vp8l"
)

// WebPInfo is what a decoded WebP image reports in [Image.Details] and
// [Info.Details].
type WebPInfo struct {
	// Lossless is true when every frame is VP8L.
	Lossless bool
	// Animated is true when the file has the animation flag.
	Animated bool
	// Background is the ANIM chunk's background colour. Decoding does not
	// use it: frames are composed on a transparent canvas, as libwebp's
	// animation decoder does.
	Background color.NRGBA
}

const webpName = "webp"

func init() {
	RegisterFormat(Format{
		Name:       webpName,
		MIMEType:   "image/webp",
		Extensions: []string{".webp"},
		Sniff: func(head []byte) bool {
			return len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP"))
		},
		Decoder:    webpDecoder{},
		Encoder:    webpEncoder{},
		NewOptions: func() any { return new(WebPOptions) },
	})
}

func webpErr(msg string, args ...any) error { return formatErr(webpName, msg, args...) }

// webpFrameErr is wrapWebP for a frame decode that ran under the frame-byte
// limit: when the decoder stopped because of that cap (capped), the error says
// so.
func webpFrameErr(err error, capped bool, fr *webpFrame, lim Limits) error {
	if capped && (errors.Is(err, vp8l.ErrBudget) || errors.Is(err, vp8.ErrOverLimit)) {
		return &LimitError{Format: webpName, Limit: "frame bytes", Value: int64(fr.w) * int64(fr.h) * 4, Max: lim.MaxFrameBytes}
	}
	return wrapWebP(err)
}

// wrapWebP turns an error from an internal codec into a FormatError.
func wrapWebP(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, vp8l.ErrBudget) {
		return &LimitError{Format: webpName, Limit: "expansion ratio", Max: 64 * int64(DefaultLimits().MaxExpansionRatio)}
	}
	if errors.Is(err, vp8.ErrInvalid) || errors.Is(err, vp8l.ErrInvalid) {
		return &FormatError{Format: webpName, Msg: err.Error()}
	}
	return err
}

func fourCC(s string) uint32 { return binary.LittleEndian.Uint32([]byte(s)) }

var (
	ccVP8X = fourCC("VP8X")
	ccVP8  = fourCC("VP8 ")
	ccVP8L = fourCC("VP8L")
	ccALPH = fourCC("ALPH")
	ccANIM = fourCC("ANIM")
	ccANMF = fourCC("ANMF")
	ccICCP = fourCC("ICCP")
	ccEXIF = fourCC("EXIF")
	ccXMP  = fourCC("XMP ")
)

// VP8X flag bits (RFC 9649 section 2.7).
const (
	vp8xAnimation = 0x02
	vp8xXMP       = 0x04
	vp8xExif      = 0x08
	vp8xAlpha     = 0x10
	vp8xICC       = 0x20
)

// webpFrame is one still image or animation frame found in the container.
type webpFrame struct {
	alph     []byte
	data     []byte // VP8 or VP8L bitstream
	lossless bool
	w, h     int // from the bitstream
	hasAlpha bool

	// animation frame placement (ANMF only)
	x, y     int
	fw, fh   int
	duration time.Duration
	blend    bool // alpha-blend onto the canvas
	dispose  bool // dispose to background afterwards
}

type webpFile struct {
	extended                bool
	flags                   byte
	cw, ch                  int // canvas
	animated                bool
	hasANIM                 bool
	background              color.NRGBA
	loops                   int
	frames                  []webpFrame
	icc, exif, xmp          []byte
	hasICC, hasExif, hasXMP bool
}

type chunkReader struct {
	data []byte
	pos  int
}

// next returns the next chunk's FourCC and payload. A missing padding byte
// after the last chunk is tolerated.
func (c *chunkReader) next() (cc uint32, payload []byte, err error) {
	if len(c.data)-c.pos < 8 {
		return 0, nil, webpErr("truncated chunk header")
	}
	cc = binary.LittleEndian.Uint32(c.data[c.pos:])
	size := int64(binary.LittleEndian.Uint32(c.data[c.pos+4:]))
	start := int64(c.pos) + 8
	if start+size > int64(len(c.data)) {
		return 0, nil, webpErr("chunk %q extends past the end of the file", string(c.data[c.pos:c.pos+4]))
	}
	payload = c.data[start : start+size]
	c.pos = int(start + size + size&1)
	if c.pos > len(c.data) {
		c.pos = len(c.data)
	}
	return cc, payload, nil
}

func (c *chunkReader) done() bool { return c.pos >= len(c.data) }

// parseWebP walks the container (RFC 9649 section 2) and collects frames and
// metadata without decoding any pixels.
func parseWebP(data []byte, lim Limits) (*webpFile, error) {
	if len(data) < 12 {
		return nil, webpErr("file shorter than a RIFF header")
	}
	if !bytes.Equal(data[:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")) {
		return nil, webpErr("not a RIFF WebP file")
	}
	riff := int64(binary.LittleEndian.Uint32(data[4:]))
	if riff < 12-8+8 {
		return nil, webpErr("RIFF size %d is too small", riff)
	}
	if riff+8 > int64(len(data)) {
		return nil, webpErr("file is truncated: RIFF size %d, %d bytes present", riff, len(data)-8)
	}
	data = data[:riff+8]
	cr := &chunkReader{data: data, pos: 12}
	f := &webpFile{}
	var metaBytes int64
	addMeta := func(b []byte) error {
		metaBytes += int64(len(b))
		if metaBytes > lim.MaxMetadataBytes {
			return &LimitError{Format: webpName, Limit: "metadata bytes", Value: metaBytes, Max: lim.MaxMetadataBytes}
		}
		return nil
	}
	first := true
	var pendingAlpha []byte
	var haveImage bool
	for !cr.done() {
		cc, p, err := cr.next()
		if err != nil {
			return nil, err
		}
		if first {
			first = false
			switch cc {
			case ccVP8X:
				if len(p) < 10 {
					return nil, webpErr("VP8X chunk too short")
				}
				f.extended = true
				f.flags = p[0]
				f.cw = int(p[4]) | int(p[5])<<8 | int(p[6])<<16 + 1
				f.ch = int(p[7]) | int(p[8])<<8 | int(p[9])<<16 + 1
				f.animated = f.flags&vp8xAnimation != 0
				continue
			case ccVP8, ccVP8L:
				// simple file: handled below
			default:
				return nil, webpErr("first chunk is %q, not an image", string(data[12:16]))
			}
		}
		switch cc {
		case ccICCP:
			if !f.hasICC {
				f.hasICC = true
				if err := addMeta(p); err != nil {
					return nil, err
				}
				f.icc = p
			}
		case ccEXIF:
			if !f.hasExif {
				f.hasExif = true
				if err := addMeta(p); err != nil {
					return nil, err
				}
				f.exif = p
			}
		case ccXMP:
			if !f.hasXMP {
				f.hasXMP = true
				if err := addMeta(p); err != nil {
					return nil, err
				}
				f.xmp = p
			}
		case ccANIM:
			if len(p) < 6 {
				return nil, webpErr("ANIM chunk too short")
			}
			f.hasANIM = true
			f.background = color.NRGBA{R: p[2], G: p[1], B: p[0], A: p[3]}
			f.loops = int(binary.LittleEndian.Uint16(p[4:]))
		case ccANMF:
			if !f.animated {
				continue
			}
			if !f.hasANIM {
				return nil, webpErr("ANMF chunk before ANIM")
			}
			fr, err := parseANMF(p)
			if err != nil {
				return nil, err
			}
			if fr.x+fr.fw > f.cw || fr.y+fr.fh > f.ch {
				return nil, webpErr("animation frame lies outside the canvas")
			}
			if len(f.frames)+1 > lim.MaxFrames {
				return nil, &LimitError{Format: webpName, Limit: "frames", Value: int64(len(f.frames) + 1), Max: int64(lim.MaxFrames)}
			}
			f.frames = append(f.frames, fr)
		case ccALPH:
			if !f.animated && pendingAlpha == nil {
				pendingAlpha = p
			}
		case ccVP8, ccVP8L:
			if f.animated || haveImage {
				continue
			}
			fr, err := parseBitstream(cc, p, pendingAlpha)
			if err != nil {
				return nil, err
			}
			f.frames = append(f.frames, fr)
			haveImage = true
		}
	}
	if f.animated {
		if !f.hasANIM {
			return nil, webpErr("animation flag set but no ANIM chunk")
		}
		if len(f.frames) == 0 {
			return nil, webpErr("animation without frames")
		}
		return f, nil
	}
	if !haveImage {
		return nil, webpErr("no image data")
	}
	fr := &f.frames[0]
	if !f.extended {
		f.cw, f.ch = fr.w, fr.h
	} else if f.cw != fr.w || f.ch != fr.h {
		return nil, webpErr("canvas size %dx%d differs from the bitstream's %dx%d", f.cw, f.ch, fr.w, fr.h)
	}
	return f, nil
}

func parseBitstream(cc uint32, p, alph []byte) (webpFrame, error) {
	fr := webpFrame{data: p, lossless: cc == ccVP8L}
	if fr.lossless {
		h, err := vp8l.ReadHeader(p)
		if err != nil {
			return fr, wrapWebP(err)
		}
		fr.w, fr.h, fr.hasAlpha = h.Width, h.Height, h.HasAlpha
	} else {
		h, err := vp8.ParseHeader(p)
		if err != nil {
			return fr, wrapWebP(err)
		}
		fr.w, fr.h = h.Width, h.Height
		fr.alph = alph
		fr.hasAlpha = alph != nil
	}
	return fr, nil
}

func parseANMF(p []byte) (webpFrame, error) {
	if len(p) < 16 {
		return webpFrame{}, webpErr("ANMF chunk too short")
	}
	u24 := func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }
	x, y := 2*u24(p[0:]), 2*u24(p[3:])
	fw, fh := u24(p[6:])+1, u24(p[9:])+1
	dur := u24(p[12:])
	flags := p[15]
	cr := &chunkReader{data: p, pos: 16}
	var alph []byte
	var fr webpFrame
	found := false
	for !cr.done() {
		cc, pl, err := cr.next()
		if err != nil {
			return fr, err
		}
		switch cc {
		case ccALPH:
			if !found && alph == nil {
				alph = pl
			}
		case ccVP8, ccVP8L:
			if found {
				continue
			}
			fr, err = parseBitstream(cc, pl, alph)
			if err != nil {
				return fr, err
			}
			found = true
		}
	}
	if !found {
		return fr, webpErr("animation frame without image data")
	}
	if fr.w != fw || fr.h != fh {
		return fr, webpErr("animation frame size %dx%d differs from its bitstream's %dx%d", fw, fh, fr.w, fr.h)
	}
	fr.x, fr.y, fr.fw, fr.fh = x, y, fw, fh
	fr.duration = time.Duration(dur) * time.Millisecond
	fr.dispose = flags&1 != 0
	fr.blend = flags&2 == 0
	return fr, nil
}

type webpDecoder struct{}

func (webpDecoder) Capabilities() Capabilities { return 0 }

func (webpDecoder) Identify(data []byte, lim Limits) (Info, error) {
	lim = lim.Resolved()
	f, err := parseWebP(data, lim)
	if err != nil {
		return Info{}, err
	}
	if err := lim.CheckFrame(webpName, f.cw, f.ch); err != nil {
		return Info{}, err
	}
	info := Info{
		Format:    webpName,
		Width:     f.cw,
		Height:    f.ch,
		NumFrames: len(f.frames),
		BitDepth:  8,
		HasICC:    f.hasICC,
		HasExif:   f.hasExif,
		HasXMP:    f.hasXMP,
		HasAlpha:  f.flags&vp8xAlpha != 0,
		Metadata:  Metadata{ICC: f.icc, Exif: f.exif, XMP: f.xmp},
	}
	for i := range f.frames {
		info.FrameInfo = append(info.FrameInfo, FrameInfo{Width: f.cw, Height: f.ch, Delay: f.frames[i].duration})
	}
	for i := range f.frames {
		if f.frames[i].hasAlpha {
			info.HasAlpha = true
		}
	}
	if f.animated {
		info.LoopCount = f.loops
		info.HasAlpha = true
	}
	info.Details = f.details()
	return info, nil
}

func (f *webpFile) details() *WebPInfo {
	d := &WebPInfo{Lossless: true, Animated: f.animated, Background: f.background}
	for i := range f.frames {
		if !f.frames[i].lossless {
			d.Lossless = false
		}
	}
	return d
}

func (webpDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	lim := req.Limits.Resolved()
	par := workersFor(req.Parallelism)
	f, err := parseWebP(data, lim)
	if err != nil {
		return nil, err
	}
	if err := lim.CheckFrame(webpName, f.cw, f.ch); err != nil {
		return nil, err
	}
	if err := lim.CheckTotal(webpName, len(f.frames), f.cw, f.ch); err != nil {
		return nil, err
	}
	img := &Image{Format: webpName, Details: f.details()}
	img.Metadata = Metadata{ICC: f.icc, Exif: f.exif, XMP: f.xmp}
	if !f.animated {
		pm, err := decodeWebPFrame(&f.frames[0], lim, par)
		if err != nil {
			return nil, err
		}
		img.Frames = []Frame{{Image: pm}}
		return img, nil
	}
	img.LoopCount = f.loops
	if err := lim.CheckFrameBytes(webpName, f.cw, f.ch, 4); err != nil {
		return nil, err
	}
	frames := f.frames
	if req.FrameLimit > 0 && req.FrameLimit < len(frames) {
		frames = frames[:req.FrameLimit]
	}
	if err := lim.checkFramesBytes(webpName, int64(len(frames))*int64(f.cw)*int64(f.ch)*4, len(data)); err != nil {
		return nil, err
	}
	canvas := NewPixmap(image.Rect(0, 0, f.cw, f.ch), NRGBA8)
	for i := range frames {
		if err := req.cancelled(); err != nil {
			return nil, err
		}
		fr := &f.frames[i]
		if err := lim.CheckFrame(webpName, fr.w, fr.h); err != nil {
			return nil, err
		}
		pm, err := decodeWebPFrame(fr, lim, par)
		if err != nil {
			return nil, err
		}
		webpCompose(canvas, pm, fr)
		img.Frames = append(img.Frames, Frame{Image: canvas.Clone(), Delay: fr.duration})
		if fr.dispose {
			webpClearRect(canvas, fr.x, fr.y, fr.fw, fr.fh)
		}
	}
	return img, nil
}

func webpClearRect(c *Pixmap, x0, y0, w, h int) {
	for y := y0; y < y0+h; y++ {
		row := c.Pix8[y*c.Stride+x0*4 : y*c.Stride+(x0+w)*4]
		for i := range row {
			row[i] = 0
		}
	}
}

// compose draws a decoded frame onto the canvas. With blending, a pixel is
// combined with the canvas by non-premultiplied "over" (RFC 9649 section
// 2.7.1.1); without it the frame's pixels replace the canvas's.
func webpCompose(c, fr *Pixmap, f *webpFrame) {
	for y := 0; y < f.fh; y++ {
		var src []byte
		if fr.Format.HasAlpha() {
			src = fr.Pix8[y*fr.Stride : y*fr.Stride+f.fw*4]
		}
		dst := c.Pix8[(f.y+y)*c.Stride+f.x*4 : (f.y+y)*c.Stride+(f.x+f.fw)*4]
		if src == nil { // opaque frame
			row := fr.Pix8[y*fr.Stride : y*fr.Stride+f.fw*3]
			for x := 0; x < f.fw; x++ {
				dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = row[3*x], row[3*x+1], row[3*x+2], 255
			}
			continue
		}
		if !f.blend {
			copy(dst, src)
			continue
		}
		for x := 0; x < f.fw; x++ {
			s := src[4*x : 4*x+4]
			d := dst[4*x : 4*x+4]
			switch sa := int(s[3]); sa {
			case 255:
				copy(d, s)
			case 0:
			default:
				da := int(d[3])
				back := (da*(255-sa) + 127) / 255
				oa := sa + back
				if oa == 0 {
					d[0], d[1], d[2], d[3] = 0, 0, 0, 0
					continue
				}
				for k := 0; k < 3; k++ {
					d[k] = byte((int(s[k])*sa + int(d[k])*back + oa/2) / oa)
				}
				d[3] = byte(oa)
			}
		}
	}
}

// decodeWebPFrame decodes one VP8 or VP8L image (with its ALPH chunk) to RGB
// or, when it has transparency, NRGBA.
func decodeWebPFrame(fr *webpFrame, lim Limits, par int) (*Pixmap, error) {
	if err := lim.CheckFrame(webpName, fr.w, fr.h); err != nil {
		return nil, err
	}
	rect := image.Rect(0, 0, fr.w, fr.h)
	if fr.lossless {
		// The decoder's ARGB buffer grows with the pixels decoded, four bytes
		// each, so a pixel budget of MaxFrameBytes/4 keeps it (and the RGBA
		// output made from it) within the limit without failing a truncated
		// file with a header that merely declares too much.
		budget, capped := webpBudget(len(fr.data), lim), false
		if c := lim.MaxFrameBytes / 4; c < budget {
			budget, capped = c, true
		}
		_, pix, err := vp8l.Decode(fr.data, budget, par)
		if err != nil {
			return nil, webpFrameErr(err, capped, fr, lim)
		}
		n := len(pix)
		var translucent atomic.Bool
		parallelRows(par, n, int64(n), func(lo, hi int) {
			for _, p := range pix[lo:hi] {
				if p>>24 != 255 {
					translucent.Store(true)
					return
				}
			}
		})
		if !translucent.Load() {
			pm := NewPixmap(rect, RGB8)
			parallelRows(par, n, int64(n)*2, func(lo, hi int) {
				out := pm.Pix8[3*lo : 3*hi]
				for i, p := range pix[lo:hi] {
					o := out[3*i : 3*i+3 : 3*i+3]
					o[0], o[1], o[2] = byte(p>>16), byte(p>>8), byte(p)
				}
			})
			return pm, nil
		}
		pm := NewPixmap(rect, NRGBA8)
		parallelRows(par, n, int64(n)*2, func(lo, hi int) {
			out := pm.Pix8[4*lo : 4*hi]
			for i, p := range pix[lo:hi] {
				o := out[4*i : 4*i+4 : 4*i+4]
				o[0], o[1], o[2], o[3] = byte(p>>16), byte(p>>8), byte(p), byte(p>>24)
			}
		})
		return pm, nil
	}
	// The planes take 1.5 bytes a pixel and the RGB output three, so planes of
	// half the frame-byte limit hold the output within it; alpha adds a fourth.
	frame, err := vp8.Decode(fr.data, par, lim.MaxFrameBytes/2)
	if err != nil {
		return nil, webpFrameErr(err, true, fr, lim)
	}
	bpp := 3
	if fr.alph != nil {
		bpp = 4
	}
	if err := lim.CheckFrameBytes(webpName, fr.w, fr.h, bpp); err != nil {
		return nil, err
	}
	if fr.alph == nil {
		pm := NewPixmap(rect, RGB8)
		frame.ToRGB(pm.Pix8, pm.Stride, 3)
		return pm, nil
	}
	alpha, err := decodeAlphaPlane(fr.alph, fr.w, fr.h, lim, par)
	if err != nil {
		return nil, err
	}
	pm := NewPixmap(rect, NRGBA8)
	frame.ToRGB(pm.Pix8, pm.Stride, 4)
	for i, a := range alpha {
		pm.Pix8[4*i+3] = a
	}
	return pm, nil
}

// decodeAlphaPlane decodes an ALPH chunk (RFC 9649 section 2.7.1.2) into a
// w*h plane of alpha values.
func decodeAlphaPlane(p []byte, w, h int, lim Limits, par int) ([]byte, error) {
	if len(p) < 1 {
		return nil, webpErr("empty ALPH chunk")
	}
	comp, filter := p[0]&3, p[0]>>2&3
	var plane []byte
	switch comp {
	case 0:
		if len(p)-1 < w*h {
			return nil, webpErr("ALPH chunk holds %d of %d alpha values", len(p)-1, w*h)
		}
		plane = append([]byte(nil), p[1:1+w*h]...)
	case 1:
		var err error
		plane, err = vp8l.DecodeAlpha(p[1:], w, h, min(webpBudget(len(p), lim), lim.MaxFrameBytes/4), par)
		if err != nil {
			return nil, wrapWebP(err)
		}
	default:
		return nil, webpErr("unknown alpha compression method %d", comp)
	}
	unfilterAlpha(plane, w, h, filter)
	return plane, nil
}

// unfilterAlpha undoes the alpha prediction filters.
func unfilterAlpha(a []byte, w, h int, filter byte) {
	if filter == 0 {
		return
	}
	for y := 0; y < h; y++ {
		row := a[y*w : (y+1)*w]
		var up []byte
		if y > 0 {
			up = a[(y-1)*w : y*w]
		}
		switch filter {
		case 1: // horizontal
			if y > 0 {
				row[0] += up[0]
			}
			for x := 1; x < w; x++ {
				row[x] += row[x-1]
			}
		case 2: // vertical
			if y == 0 {
				for x := 1; x < w; x++ {
					row[x] += row[x-1]
				}
			} else {
				for x := 0; x < w; x++ {
					row[x] += up[x]
				}
			}
		case 3: // gradient
			if y == 0 {
				for x := 1; x < w; x++ {
					row[x] += row[x-1]
				}
				continue
			}
			row[0] += up[0]
			for x := 1; x < w; x++ {
				v := int(row[x-1]) + int(up[x]) - int(up[x-1])
				if v < 0 {
					v = 0
				} else if v > 255 {
					v = 255
				}
				row[x] += byte(v)
			}
		}
	}
}

// webpFreeBytes is the decoded size up to which a lossless stream may expand
// without limit: a flat picture legitimately takes a few bytes however large.
const webpFreeBytes = 64 << 20

// webpBudget is the number of pixels a lossless stream of n bytes may decode
// to: webpFreeBytes of 32-bit pixels, or 64 x MaxExpansionRatio bytes of
// output per input byte when that is more. A prefix code with one symbol costs
// no bits, so a few bytes can declare a picture of any size; without a bound a
// 30-byte file could ask for gigabytes. Limits.MaxExpansionRatio raises it.
func webpBudget(n int, lim Limits) int64 {
	b := float64(64) * lim.MaxExpansionRatio * float64(n) / 4
	if b < webpFreeBytes/4 {
		return webpFreeBytes / 4
	}
	if b > 1<<40 {
		return 1 << 40
	}
	return int64(b)
}
