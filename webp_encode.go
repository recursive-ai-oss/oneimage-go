package oneimage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"time"

	"recursiveai.org/go/oneimage/internal/vp8"
	"recursiveai.org/go/oneimage/internal/vp8l"
)

// WebPOff, as the value of a [WebPOptions] field, means an explicit zero
// where the field's zero value selects the default.
const WebPOff = -1

// WebPExact says whether the colour of fully transparent pixels is kept.
type WebPExact uint8

const (
	// WebPExactDefault keeps it for lossless output and lets lossy output
	// replace it.
	WebPExactDefault WebPExact = iota
	// WebPExactOn keeps the colour of fully transparent pixels.
	WebPExactOn
	// WebPExactOff lets the encoder replace the colour of fully transparent
	// pixels with whatever compresses best.
	WebPExactOff
)

// WebPOptions configures the WebP encoder. The zero value gives lossy output
// at quality 75 and effort 4.
type WebPOptions struct {
	// Lossless writes VP8L (bit-exact) instead of VP8.
	Lossless bool
	// Quality is the lossy quality 1 to 100 (0 means 75; WebPOff means 0). For
	// lossless output it is ignored: the result is always exact.
	Quality int
	// Effort is the search effort 1 to 6 (0 means 4; WebPOff means 0). Higher
	// efforts try more modes and configurations and give smaller files.
	Effort int
	// Exact controls the colour under fully transparent pixels.
	Exact WebPExact
	// FilterStrength is the lossy loop filter strength 1 to 100. 0 picks the
	// strength that gives the best PSNR; WebPOff turns the filter off.
	FilterStrength int
	// FilterSharpness is the lossy loop filter sharpness 0 to 7.
	FilterSharpness int
	// Segments is the number of lossy quantizer segments, 1 to 4 (0 means 4).
	Segments int
	// SNS is the strength 1 to 100 with which segments differ in quantizer
	// (0 means 50; WebPOff means 0, which makes every macroblock use the same
	// quantizer).
	SNS int
	// StripMetadata leaves out the ICC profile, Exif and XMP of the image.
	StripMetadata bool
}

// webpEncoder writes lossy (VP8) or lossless (VP8L) WebP.
//
// Pixels are converted to straight 8-bit RGBA first (colour is not managed).
// A lossy image with transparency stores alpha losslessly in an ALPH chunk,
// with the prediction filter that compresses it best. Several frames make an
// animation: the first frame is full canvas and later frames cover the
// smallest rectangle that changes the picture, are not blended and dispose to
// nothing, so decoding reproduces each frame (exactly, when lossless). Frame
// delays are whole milliseconds up to 2^24-1; LoopCount is the ANIM loop count
// (0 forever, at most 65535). The ICC profile, Exif and XMP of the image are
// written unless StripMetadata is set. Output is deterministic.
type webpEncoder struct{}

// EncodeWebP writes img as WebP. opts may be nil for the defaults.
func EncodeWebP(w io.Writer, img image.Image, opts *WebPOptions) error {
	if img == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	return Encode(w, img, webpName, opts)
}

type webpFrameData struct {
	// image chunks (ALPH, then VP8 or VP8L)
	chunks   []byte
	hasAlpha bool
	// placement
	x, y, w, h int
	delay      time.Duration
}

const webpMaxDim = 1 << 14

func (webpEncoder) Encode(w io.Writer, img *Image, opts any, _ *EncodeRequest) error {
	var o WebPOptions
	switch v := opts.(type) {
	case nil:
	case *WebPOptions:
		if v != nil {
			o = *v
		}
	case WebPOptions:
		o = v
	default:
		return errOptions(webpName, opts)
	}
	if len(img.Frames) == 0 {
		return fmt.Errorf("%w: image has no frames", ErrOperation)
	}
	quality, effort := 75, 4
	if o.Quality != 0 {
		quality = o.Quality
		if quality == WebPOff {
			quality = 0
		}
	}
	if o.Effort != 0 {
		effort = o.Effort
		if effort == WebPOff {
			effort = 0
		}
	}
	if quality < 0 || quality > 100 || effort < 0 || effort > 6 || o.FilterStrength < -1 || o.FilterStrength > 100 ||
		o.FilterSharpness < 0 || o.FilterSharpness > 7 || o.Segments < 0 || o.Segments > 4 || o.SNS < -1 || o.SNS > 100 || o.Exact > WebPExactOff {
		return fmt.Errorf("%w: WebP option out of range", ErrOperation)
	}
	exact := o.Exact == WebPExactOn || (o.Exact == WebPExactDefault && o.Lossless)
	fstrength := -1
	switch {
	case o.FilterStrength == WebPOff:
		fstrength = 0
	case o.FilterStrength > 0:
		fstrength = o.FilterStrength
	}
	enc := &webpEnc{par: img.par, o: o, quality: quality, effort: effort, exact: exact, fstrength: fstrength}

	// Frames as NRGBA.
	var frames []*Pixmap
	for i := range img.Frames {
		pm := FromImage(img.Frames[i].Image)
		if pm == nil {
			return fmt.Errorf("%w: frame %d has no pixels", ErrOperation, i)
		}
		if pm.Format == RGBA8 && !hasTransparency(pm) {
			// Straight and premultiplied colour are the same where alpha is 255,
			// so an opaque frame is used as it is.
			frames = append(frames, &Pixmap{Rect: pm.Rect, Format: NRGBA8, Stride: pm.Stride, Pix8: pm.Pix8})
			continue
		}
		q, err := pm.Convert(NRGBA8)
		if err != nil {
			return err
		}
		frames = append(frames, q)
	}
	cw, ch := frames[0].Rect.Dx(), frames[0].Rect.Dy()
	if cw <= 0 || ch <= 0 || cw > webpMaxDim-1 || ch > webpMaxDim-1 {
		return fmt.Errorf("%w: WebP images are at most 16383 x 16383", ErrOperation)
	}
	for i, f := range frames {
		if f.Rect.Dx() != cw || f.Rect.Dy() != ch {
			return fmt.Errorf("%w: frame %d is %dx%d, not %dx%d", ErrOperation, i, f.Rect.Dx(), f.Rect.Dy(), cw, ch)
		}
	}
	hasAlpha := false
	for _, f := range frames {
		if hasTransparency(f) {
			hasAlpha = true
			break
		}
	}

	var body bytes.Buffer
	animated := len(frames) > 1
	if !animated {
		fd, err := enc.encodeFrame(frames[0], 0, 0, cw, ch)
		if err != nil {
			return err
		}
		body.Write(fd.chunks)
	} else {
		prev := (*Pixmap)(nil)
		for i, f := range frames {
			x0, y0, x1, y1 := 0, 0, cw, ch
			if prev != nil {
				var ok bool
				x0, y0, x1, y1, ok = webpChangedRect(prev, f, exact)
				if !ok {
					x0, y0, x1, y1 = 0, 0, 1, 1
				}
			}
			fd, err := enc.encodeFrame(f, x0, y0, x1-x0, y1-y0)
			if err != nil {
				return err
			}
			fd.delay = img.Frames[i].Delay
			writeANMF(&body, fd, x0, y0, x1-x0, y1-y0)
			prev = f
		}
	}

	var meta Metadata
	if !o.StripMetadata {
		meta = img.Metadata
	}
	extended := animated || hasAlpha || len(meta.ICC) > 0 || len(meta.Exif) > 0 || len(meta.XMP) > 0
	// A single frame with alpha in a lossy file needs VP8X; so does any
	// metadata.
	var out bytes.Buffer
	out.WriteString("RIFF\x00\x00\x00\x00WEBP")
	if extended {
		var flags byte
		if animated {
			flags |= vp8xAnimation
		}
		if hasAlpha {
			flags |= vp8xAlpha
		}
		if len(meta.ICC) > 0 {
			flags |= vp8xICC
		}
		if len(meta.Exif) > 0 {
			flags |= vp8xExif
		}
		if len(meta.XMP) > 0 {
			flags |= vp8xXMP
		}
		var p [10]byte
		p[0] = flags
		put24(p[4:], cw-1)
		put24(p[7:], ch-1)
		writeChunk(&out, ccVP8X, p[:])
	}
	if len(meta.ICC) > 0 {
		writeChunk(&out, ccICCP, meta.ICC)
	}
	if animated {
		var p [6]byte
		binary.LittleEndian.PutUint16(p[4:], uint16(min(max(img.LoopCount, 0), 65535)))
		writeChunk(&out, ccANIM, p[:])
	}
	out.Write(body.Bytes())
	if len(meta.Exif) > 0 {
		writeChunk(&out, ccEXIF, meta.Exif)
	}
	if len(meta.XMP) > 0 {
		writeChunk(&out, ccXMP, meta.XMP)
	}
	b := out.Bytes()
	if len(b)-8 > 1<<32-2 {
		return fmt.Errorf("%w: WebP file exceeds 4 GiB", ErrOperation)
	}
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	_, err := w.Write(b)
	return err
}

func put24(b []byte, v int) { b[0], b[1], b[2] = byte(v), byte(v>>8), byte(v>>16) }

func writeChunk(w *bytes.Buffer, cc uint32, p []byte) {
	var h [8]byte
	binary.LittleEndian.PutUint32(h[:], cc)
	binary.LittleEndian.PutUint32(h[4:], uint32(len(p)))
	w.Write(h[:])
	w.Write(p)
	if len(p)&1 != 0 {
		w.WriteByte(0)
	}
}

func writeANMF(w *bytes.Buffer, fd *webpFrameData, x, y, fw, fh int) {
	var p []byte
	hdr := make([]byte, 16)
	put24(hdr[0:], x/2)
	put24(hdr[3:], y/2)
	put24(hdr[6:], fw-1)
	put24(hdr[9:], fh-1)
	ms := int(fd.delay / time.Millisecond)
	put24(hdr[12:], min(max(ms, 0), 1<<24-1))
	hdr[15] = 0x02 // do not blend; do not dispose
	p = append(hdr, fd.chunks...)
	writeChunk(w, ccANMF, p)
}

func hasTransparency(p *Pixmap) bool {
	return !rectOpaque(p, 0, 0, p.Rect.Dx(), p.Rect.Dy())
}

// rectOpaque reports whether every pixel of the w x h rectangle at (x, y) of an
// 8-bit RGBA pixmap has alpha 255. It reads two pixels per load.
func rectOpaque(p *Pixmap, x, y, w, h int) bool {
	const alphas = 0xff000000ff000000
	for r := 0; r < h; r++ {
		o := (y+r)*p.Stride + 4*x
		row := p.Pix8[o : o+4*w]
		i := 0
		for ; i+8 <= len(row); i += 8 {
			if binary.LittleEndian.Uint64(row[i:])&alphas != alphas {
				return false
			}
		}
		for i += 3; i < len(row); i += 4 {
			if row[i] != 255 {
				return false
			}
		}
	}
	return true
}

// webpChangedRect returns the smallest rectangle, with an even origin, that holds
// every pixel that differs between two frames.
func webpChangedRect(a, b *Pixmap, exact bool) (x0, y0, x1, y1 int, ok bool) {
	w, h := a.Rect.Dx(), a.Rect.Dy()
	x0, y0, x1, y1 = w, h, 0, 0
	for y := 0; y < h; y++ {
		ra := a.Pix8[y*a.Stride : y*a.Stride+4*w]
		rb := b.Pix8[y*b.Stride : y*b.Stride+4*w]
		for x := 0; x < w; x++ {
			pa, pb := ra[4*x:4*x+4], rb[4*x:4*x+4]
			if pa[0] == pb[0] && pa[1] == pb[1] && pa[2] == pb[2] && pa[3] == pb[3] {
				continue
			}
			if !exact && pa[3] == 0 && pb[3] == 0 {
				continue
			}
			x0, y0 = min(x0, x), min(y0, y)
			x1, y1 = max(x1, x+1), max(y1, y+1)
		}
	}
	if x1 == 0 {
		return 0, 0, 0, 0, false
	}
	return x0 &^ 1, y0 &^ 1, x1, y1, true
}

type webpEnc struct {
	par       int // goroutine cap for this encode
	o         WebPOptions
	quality   int
	effort    int
	exact     bool
	fstrength int
}

// encodeFrame encodes the rectangle (x, y, w, h) of a frame.
func (e *webpEnc) encodeFrame(f *Pixmap, x, y, w, h int) (*webpFrameData, error) {
	fd := &webpFrameData{x: x, y: y, w: w, h: h}
	hasAlpha := !rectOpaque(f, x, y, w, h)
	fd.hasAlpha = hasAlpha
	// Opaque lossy pixels are read in place. Anything else works on a tight
	// copy of the rectangle: lossless and alpha code index it by pixel, and
	// transparent pixels are repainted.
	rgba, stride := f.Pix8[y*f.Stride+4*x:], f.Stride
	if hasAlpha || e.o.Lossless {
		rgba, stride = make([]byte, 4*w*h), 4*w
		for r := 0; r < h; r++ {
			copy(rgba[4*w*r:4*w*(r+1)], f.Pix8[(y+r)*f.Stride+4*x:(y+r)*f.Stride+4*(x+w)])
		}
		if hasAlpha && !e.exact {
			smoothTransparent(rgba, w, h)
		}
	}
	var buf bytes.Buffer
	if e.o.Lossless {
		pix := make([]uint32, w*h)
		for i := range pix {
			p := rgba[4*i:]
			pix[i] = uint32(p[3])<<24 | uint32(p[0])<<16 | uint32(p[1])<<8 | uint32(p[2])
		}
		writeChunk(&buf, ccVP8L, vp8l.Encode(pix, w, h, vp8l.Options{Effort: e.effort, Workers: workersFor(e.par)}))
		fd.chunks = buf.Bytes()
		return fd, nil
	}
	if hasAlpha {
		alpha := make([]byte, w*h)
		for i := range alpha {
			alpha[i] = rgba[4*i+3]
		}
		writeChunk(&buf, ccALPH, encodeAlphaPlane(alpha, w, h, e.effort, workersFor(e.par)))
	}
	src := vp8.NewSource(rgba, stride, w, h, hasAlpha, workersFor(e.par))
	data, err := e.encodeLossy(src, rgba, stride, w, h)
	if err != nil {
		if errors.Is(err, vp8.ErrTooLarge) {
			return nil, fmt.Errorf("%w: image is too large for one lossy WebP frame", ErrOperation)
		}
		return nil, err
	}
	writeChunk(&buf, ccVP8, data)
	fd.chunks = buf.Bytes()
	return fd, nil
}

// smoothTransparent gives fully transparent pixels the colour of a
// neighbour, which compresses better than arbitrary colour.
func smoothTransparent(rgba []byte, w, h int) {
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := rgba[4*(y*w+x) : 4*(y*w+x)+4]
			if p[3] != 0 {
				continue
			}
			switch {
			case x > 0:
				copy(p[:3], rgba[4*(y*w+x-1):])
			case y > 0:
				copy(p[:3], rgba[4*((y-1)*w+x):])
			default:
				p[0], p[1], p[2] = 0, 0, 0
			}
		}
	}
}

// encodeAlphaPlane builds the payload of an ALPH chunk: a header byte and the
// plane, losslessly compressed with the best prediction filter (or raw).
func encodeAlphaPlane(a []byte, w, h, effort, workers int) []byte {
	best := append([]byte{0}, a...) // raw
	filters := []byte{0, 1, 2, 3}
	if effort == 0 {
		filters = filters[:1]
	}
	for _, f := range filters {
		pl := filterAlpha(a, w, h, f)
		pix := make([]uint32, len(pl))
		for i, v := range pl {
			pix[i] = 0xff000000 | uint32(v)<<8
		}
		s := vp8l.EncodeStream(pix, w, h, vp8l.Options{Effort: effort, Workers: workers})
		if len(s)+1 < len(best) {
			best = append([]byte{f<<2 | 1}, s...)
		}
	}
	return best
}

// filterAlpha applies the alpha prediction filter of RFC 9649 section 2.7.1.2.
func filterAlpha(a []byte, w, h int, filter byte) []byte {
	if filter == 0 {
		return a
	}
	out := make([]byte, len(a))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			var pred int
			switch {
			case x == 0 && y == 0:
				pred = 0
			case filter == 1:
				if x == 0 {
					pred = int(a[i-w])
				} else {
					pred = int(a[i-1])
				}
			case filter == 2:
				if y == 0 {
					pred = int(a[i-1])
				} else {
					pred = int(a[i-w])
				}
			default:
				switch {
				case y == 0:
					pred = int(a[i-1])
				case x == 0:
					pred = int(a[i-w])
				default:
					pred = int(a[i-1]) + int(a[i-w]) - int(a[i-w-1])
					if pred < 0 {
						pred = 0
					} else if pred > 255 {
						pred = 255
					}
				}
			}
			out[i] = a[i] - byte(pred)
		}
	}
	return out
}

// encodeLossy runs the VP8 encoder. A picture of at most sixteen pixels costs
// a few dozen bytes whatever the quantizer, so it is raised until the
// reconstruction is within about half a level of the source.
func (e *webpEnc) encodeLossy(src *vp8.Source, rgba []byte, stride, w, h int) ([]byte, error) {
	q := e.quality
	segs, sns := 4, 50
	if e.o.Segments > 0 {
		segs = e.o.Segments
	}
	switch {
	case e.o.SNS == WebPOff:
		sns = 0
	case e.o.SNS > 0:
		sns = e.o.SNS
	}
	for {
		data, err := vp8.Encode(src, vp8.EncodeOptions{
			Quality: q, Effort: e.effort, FilterStrength: e.fstrength, Sharpness: e.o.FilterSharpness,
			Segments: segs, SNS: sns, Workers: e.par,
		})
		if err != nil || w*h > 16 || q >= 100 || e.effort == 0 {
			return data, err
		}
		fr, err := vp8.Decode(data, e.par, 0)
		if err != nil {
			return data, nil
		}
		out := make([]byte, 3*w*h)
		fr.ToRGB(out, 3*w, 3)
		se := 0
		for i := 0; i < w*h; i++ {
			for k := 0; k < 3; k++ {
				d := int(out[3*i+k]) - int(rgba[i/w*stride+4*(i%w)+k])
				se += d * d
			}
		}
		if 2*se <= 3*w*h { // mean squared error at most 0.5
			return data, nil
		}
		q += 10
		if q > 100 {
			q = 100
		}
	}
}
