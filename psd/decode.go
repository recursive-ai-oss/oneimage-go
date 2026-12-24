package psd

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"math"
	"sync"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/par"
	"recursiveai.org/go/oneimage/layers"
)

func image16rect(w, h int) image.Rectangle { return image.Rect(0, 0, w, h) }

// Details are the facts of a PSD or PSB file, carried as
// [oneimage.Image.Details] and [oneimage.Info.Details].
type Details struct {
	// ColorMode is the document's colour mode.
	ColorMode ColorMode
	// SourceBitDepth is the stored bit depth: 1, 8, 16 or 32.
	SourceBitDepth int
	// Large reports a PSB (8-byte lengths, up to 300,000 pixels a side).
	Large bool
	// Channels is the number of channels the header declares.
	Channels int
	// Profile is the embedded ICC profile when it parses as one, else nil.
	Profile []byte
}

// validProfile returns b when it is the readable CMYK or Lab profile of a
// file in that colour mode. The source profile is the one the colour
// conversion needs; an RGB or gray file's embedded profile stays in the
// metadata only.
func validProfile(mode ColorMode, b []byte) []byte {
	if b == nil || (mode != ModeCMYK && mode != ModeLab) {
		return nil
	}
	if _, err := oneimage.ParseProfile(b); err != nil {
		return nil
	}
	return b
}

// errNoComposite says the merged image section is missing or too short; the
// layers then stand in for it.
var errNoComposite = errors.New("psd: no usable merged image")

// The format the package registers: the default limits, white matte removed
// from a merged image with transparency.
func init() { oneimage.RegisterFormat(NewFormat()) }

// NewFormat returns the PSD format for registries of your own
// ([oneimage.NewRegistry]). Of the read options it uses [WithLimits], which
// bounds the reader (zero fields are the defaults), and [WithKeepMatte]; the
// others configure [Parse] and are ignored here (a decode takes its image
// limits, parallelism and context from the [oneimage.DecodeRequest]). By
// default the format removes the white matte Photoshop blends a merged
// image's transparency with, so the result has straight alpha.
func NewFormat(opts ...ReadOption) oneimage.Format {
	var cfg readConfig
	for _, o := range opts {
		if o != nil {
			o(&cfg)
		}
	}
	return oneimage.Format{
		Name:       Name,
		MIMEType:   "image/vnd.adobe.photoshop",
		Extensions: []string{".psd", ".psb"},
		Sniff:      sniff,
		Decoder:    Decoder{Limits: cfg.lim, KeepMatte: cfg.keepMatte},
		Encoder:    encoder{},
		NewOptions: func() any { return new(EncodeOptions) },
	}
}

func sniff(head []byte) bool {
	return len(head) >= 6 && string(head[:4]) == "8BPS" && head[4] == 0 && (head[5] == 1 || head[5] == 2)
}

// Decoder reads the merged image of a PSD or PSB. It is the decoder of the
// format [NewFormat] returns, which a program can reach through
// [oneimage.Format.Decoder] to see how the format was configured. Its zero
// value uses the default limits and removes the white matte.
type Decoder struct {
	// Limits bound the reader; zero fields are the defaults.
	Limits Limits
	// KeepMatte returns the stored samples of a merged image with
	// transparency (colours blended with white) instead of straight colours.
	KeepMatte bool
}

// Capabilities reports none: the whole merged image is decoded.
func (Decoder) Capabilities() oneimage.Capabilities { return 0 }

// Identify reads the header, resources and layer-and-mask structure of data
// and reports the merged image's size, depth, colour mode and ICC profile
// (in [Details]) without decoding pixels. Structure limits come from d.Limits
// and the size limits from lim.
func (d Decoder) Identify(data []byte, lim oneimage.Limits) (oneimage.Info, error) {
	lim = lim.Resolved()
	p, err := parseContainer(data, d.Limits.Resolved(), lim, false)
	if err != nil {
		return oneimage.Info{}, err
	}
	depth := 8
	if p.hdr.depth == 16 {
		depth = 16
	}
	if p.hdr.mode == ModeLab && p.hdr.depth == 32 {
		depth = 8
	}
	alpha := p.alphaFirst && p.hdr.channels > baseChannels(p.hdr.mode) && p.hdr.mode != ModeBitmap
	icc := iccOf(p.resources)
	return oneimage.Info{Format: Name, Width: p.hdr.w, Height: p.hdr.h, NumFrames: 1, BitDepth: depth, HasAlpha: alpha,
		HasICC: len(icc) > 0, Metadata: oneimage.Metadata{ICC: icc},
		Details: &Details{ColorMode: p.hdr.mode, SourceBitDepth: p.hdr.depth, Large: p.hdr.large, Channels: p.hdr.channels,
			Profile: validProfile(p.hdr.mode, icc)}}, nil
}

// iccOf returns the ICC profile resource (id 1039).
func iccOf(rs []Resource) []byte {
	for _, r := range rs {
		if r.ID == 1039 && len(r.Data) > 0 {
			return r.Data
		}
	}
	return nil
}

// xmpOf, exifOf return the XMP (1060) and Exif (1058) resources.
func resourceData(rs []Resource, id int) []byte {
	for _, r := range rs {
		if r.ID == id && len(r.Data) > 0 {
			return r.Data
		}
	}
	return nil
}

// Decode decodes the merged image of data (or, for a file without one, the
// flattened layers) at the size the file declares. The request's context,
// limits and parallelism apply; its region and render-size hints are ignored.
func (d Decoder) Decode(data []byte, req *oneimage.DecodeRequest) (*oneimage.Image, error) {
	var lim oneimage.Limits
	ctx, par := context.Background(), 0
	if req != nil {
		lim, par = req.Limits, req.Parallelism
		if req.Context != nil {
			ctx = req.Context
		}
	}
	lim = lim.Resolved()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := parseContainer(data, d.Limits.Resolved(), lim, false)
	if err != nil {
		return nil, err
	}
	p.par = par
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pm, ok, err := p.mergedRLEFast(d.Limits.Resolved(), lim, !d.KeepMatte); ok || err != nil {
		if err != nil {
			return nil, err
		}
		return p.mergedImage(pm), nil
	}
	s, err := p.mergedSamples(d.Limits.Resolved(), lim)
	if errors.Is(err, errNoComposite) {
		return d.fromLayers(ctx, data, lim, par)
	}
	if err != nil {
		return nil, err
	}
	s.profile = cmykProfile(p.resources)
	pm, err := s.pixmap(false, !d.KeepMatte)
	if err != nil {
		return nil, err
	}
	return p.mergedImage(pm), nil
}

// mergedImage wraps the merged raster with the file's details and metadata.
func (p *parsed) mergedImage(pm *oneimage.Pixmap) *oneimage.Image {
	img := &oneimage.Image{Format: Name, Frames: []oneimage.Frame{{Image: pm}},
		Details: &Details{ColorMode: p.hdr.mode, SourceBitDepth: p.hdr.depth, Large: p.hdr.large, Channels: p.hdr.channels,
			Profile: validProfile(p.hdr.mode, iccOf(p.resources))}}
	img.Metadata.ICC = iccOf(p.resources)
	img.Metadata.XMP = resourceData(p.resources, 1060)
	img.Metadata.Exif = exifTIFF(resourceData(p.resources, 1058))
	return img
}

// exifTIFF returns the TIFF stream of an Exif resource (which holds it bare,
// or after the "Exif\0\0" prefix).
func exifTIFF(b []byte) []byte {
	if len(b) >= 6 && string(b[:4]) == "Exif" {
		b = b[6:]
	}
	if len(b) >= 4 && (string(b[:2]) == "II" || string(b[:2]) == "MM") {
		return b
	}
	return nil
}

// cmykProfile returns the embedded profile when it is a CMYK profile.
func cmykProfile(rs []Resource) *oneimage.Profile {
	b := iccOf(rs)
	if b == nil {
		return nil
	}
	pr, err := oneimage.ParseProfile(b)
	if err != nil || pr.Model() != oneimage.CMYK {
		return nil
	}
	return pr
}

// fromLayers renders the layered document when the file has no merged image.
func (d Decoder) fromLayers(ctx context.Context, data []byte, lim oneimage.Limits, par int) (*oneimage.Image, error) {
	f, err := ParseContext(ctx, data, WithLimits(d.Limits), WithImageLimits(lim), WithParallelism(par), onceOnly)
	if err != nil {
		return nil, err
	}
	if f.doc.Root().Len() == 0 {
		return nil, fmtErr("the file has no merged image and no layers")
	}
	if err := checkPaint(f.doc, d.Limits.Resolved().MaxPaintPasses); err != nil {
		return nil, err
	}
	img, err := f.doc.RenderContext(ctx)
	if err != nil {
		return nil, err
	}
	img.Format = Name
	img.Details = &Details{ColorMode: f.mode, SourceBitDepth: f.depth, Large: f.large, Profile: f.profile}
	img.Metadata.ICC = f.profile
	return img, nil
}

// mergedSamples decodes the image data section: the colour channels and,
// for a negative layer count, the transparency channel.
// mergedLayout is what the image data section declares, checked against the
// limits before anything is allocated.
type mergedLayout struct {
	need     int // channels read: the colour channels plus transparency
	hasAlpha bool
	code     int    // compression code
	data     []byte // the data after the code
	rb       int    // bytes per row of one channel
	plane    int64  // bytes of one channel
}

func (p *parsed) mergedLayout(lim Limits, ilim oneimage.Limits) (mergedLayout, error) {
	h := p.hdr
	base := baseChannels(h.mode)
	if h.channels < base {
		return mergedLayout{}, fmtErr("the header declares %d channels, fewer than the colour mode needs", h.channels)
	}
	need := base
	hasAlpha := p.alphaFirst && h.channels > base && h.mode != ModeBitmap
	if hasAlpha {
		need++
	}
	d := p.image
	if len(d) < 2 {
		return mergedLayout{}, errNoComposite
	}
	code := int(binary.BigEndian.Uint16(d))
	d = d[2:]
	rb := rowBytes(h.w, h.depth)
	plane := int64(rb) * int64(h.h)
	if plane > lim.MaxChannelBytes {
		return mergedLayout{}, limitErr("channel bytes", plane, lim.MaxChannelBytes)
	}
	if plane*int64(need) > lim.MaxDecodedChannelBytes {
		return mergedLayout{}, limitErr("decoded channel bytes", plane*int64(need), lim.MaxDecodedChannelBytes)
	}
	if err := ilim.CheckFrameBytes(Name, h.w, h.h, need*max(h.depth/8, 1)); err != nil {
		return mergedLayout{}, err
	}
	return mergedLayout{need, hasAlpha, code, d, rb, plane}, nil
}

func (p *parsed) mergedSamples(lim Limits, ilim oneimage.Limits) (*samples, error) {
	h := p.hdr
	base := baseChannels(h.mode)
	lay, err := p.mergedLayout(lim, ilim)
	if err != nil {
		return nil, err
	}
	need, hasAlpha, code, d, rb, plane := lay.need, lay.hasAlpha, lay.code, lay.data, lay.rb, lay.plane
	big := int64(h.w)*int64(h.h) >= 1<<18
	var planes [][]byte
	switch code {
	case 0:
		if int64(len(d)) < plane*int64(need) {
			return nil, errNoComposite
		}
		for c := 0; c < need; c++ {
			planes = append(planes, d[int64(c)*plane:int64(c+1)*plane:int64(c+1)*plane])
		}
	case 1:
		cs := 2
		if h.large {
			cs = 4
		}
		rows := int64(h.channels) * int64(h.h)
		if int64(len(d)) < rows*int64(cs) {
			return nil, fmtErr("the run-length image data ends inside its row counts")
		}
		pos := rows * int64(cs)
		starts := make([]int64, need+1)
		starts[0] = pos
		for c := 0; c < need; c++ {
			for y := 0; y < h.h; y++ {
				i := int64(c*h.h+y) * int64(cs)
				var n int64
				if h.large {
					n = int64(binary.BigEndian.Uint32(d[i:]))
				} else {
					n = int64(binary.BigEndian.Uint16(d[i:]))
				}
				pos += n
				if pos > int64(len(d)) {
					return nil, fmtErr("a run-length row runs past the image data")
				}
			}
			starts[c+1] = pos
		}
		planes, err = decodePlanes(p.par, need, big, func(c int) ([]byte, error) {
			out := make([]byte, plane)
			// Row offsets first (the counts were checked above), then row
			// bands on several goroutines; the error of the lowest failing
			// row is the one returned.
			offs := make([]int64, h.h+1)
			offs[0] = starts[c]
			for y := 0; y < h.h; y++ {
				i := int64(c*h.h+y) * int64(cs)
				var n int64
				if h.large {
					n = int64(binary.BigEndian.Uint32(d[i:]))
				} else {
					n = int64(binary.BigEndian.Uint16(d[i:]))
				}
				offs[y+1] = offs[y] + n
			}
			var mu sync.Mutex
			badRow, bad := h.h, error(nil)
			par.Rows(max(1, parWorkers(p.par)/need), h.h, plane, func(lo, hi int) {
				for y := lo; y < hi; y++ {
					if err := unpackBits(out[int64(y)*int64(rb):int64(y+1)*int64(rb)], d[offs[y]:offs[y+1]]); err != nil {
						mu.Lock()
						if y < badRow {
							badRow, bad = y, err
						}
						mu.Unlock()
						return
					}
				}
			})
			if bad != nil {
				return nil, bad
			}
			return out, nil
		})
		if err != nil {
			return nil, err
		}
	case 2, 3:
		all := make([]byte, plane*int64(need))
		if err := inflateExact(all, d, ilim.MaxExpansionRatio); err != nil {
			return nil, err
		}
		for c := 0; c < need; c++ {
			pl := all[int64(c)*plane : int64(c+1)*plane : int64(c+1)*plane]
			if code == 3 {
				undoPrediction(pl, h.w, h.h, h.depth)
			}
			planes = append(planes, pl)
		}
	default:
		return nil, fmtErr("unknown compression code %d", code)
	}
	s := &samples{mode: h.mode, depth: h.depth, w: h.w, h: h.h, ch: planes[:base], palette: p.colorData}
	if hasAlpha {
		s.alpha = planes[base]
	}
	if h.mode == ModeIndexed && len(p.colorData) != 768 {
		return nil, fmtErr("an indexed document needs a 768-byte palette")
	}
	return s, nil
}

var _ io.Reader

// paintFreePixels is what flattening may paint whatever the canvas's size.
const paintFreePixels = 1 << 29

// checkPaint adds up what flattening the layers of doc paints: a small file
// may hold thousands of layers that each cover a large canvas.
func checkPaint(doc *layers.Document, passes int) error {
	canvas := doc.Bounds()
	size := int64(canvas.Dx()) * int64(canvas.Dy())
	limit := int64(math.MaxInt64)
	if int64(passes) <= limit/size {
		limit = max(paintFreePixels, int64(passes)*size)
	}
	var painted int64
	// walk returns the box of what the group's layers cover.
	var walk func(g *layers.GroupLayer) image.Rectangle
	walk = func(g *layers.GroupLayer) image.Rectangle {
		var box image.Rectangle
		for _, l := range g.Layers() {
			if !l.Visible() || painted > limit {
				continue
			}
			area := canvas
			switch t := l.(type) {
			case *layers.PixelLayer:
				r := t.Pixels().Rect
				area = r.Sub(r.Min).Add(t.Offset()).Intersect(canvas)
			case *layers.GroupLayer:
				area = walk(t)
			}
			n := int64(area.Dx()) * int64(area.Dy())
			times := int64(1)
			if st := l.Style(); st != nil {
				times += int64(len(st.Effects))
			}
			painted += n * times
			box = box.Union(area)
		}
		return box
	}
	walk(doc.Root())
	if painted > limit {
		return limitErr("painted pixels", painted, limit)
	}
	return nil
}
