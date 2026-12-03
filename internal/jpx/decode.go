// Package jpx decodes JPEG 2000 Part 1 images (ITU-T T.800), the codec PDF
// files use for /JPXDecode.
//
// It is decode-only. [Decode] takes a JP2 file or a raw codestream and
// returns an [Image] of 16-bit sample planes, one per channel, after the
// palette, channel definitions and the sYCC to sRGB conversion. [Identify]
// reads the headers only. [DecodeComponents] returns the component planes as
// coded, for conformance work.
//
// Everything Part 1 defines for decoding is supported: all five progression
// orders and progression order changes, tiles and tile-parts, precincts,
// layers, packed packet headers (PPM, PPT), SOP and EPH markers, every
// code-block style (bypass, reset, termination on each pass, vertically
// causal, predictable termination, segmentation symbols), the reversible
// 5-3 and irreversible 9-7 wavelets, RCT and ICT, region of interest by
// max-shift, 1 to 16 bits per sample signed or unsigned, subsampled
// components, palettes, channel definitions, ICC and enumerated colour
// spaces, reduced-resolution decoding and region decoding. Part 2 extensions
// are ignored.
//
// Lossless (5-3) streams decode bit-exactly. Lossy (9-7) output is computed
// in single precision with every operation rounded on its own, so it is the
// same on every platform. A coefficient whose last bit-planes are missing is
// reconstructed at the middle of its uncertainty interval.
//
// Entry points for a PDF /JPXDecode filter: [Identify] reads size, component
// count, depths and colour space from the headers without decoding tiles, so
// a caller can check its own limits first; [Decode] returns the finished
// channels (a palette applied, channels ordered by their definitions, sYCC
// converted to RGB), each with its depth, which the PDF side maps to the
// image dictionary's /ColorSpace, /Decode and soft mask. When the dictionary
// names a colour space, the file's own colour specification is only advice:
// [Image.ColorSpace] and [Image.ICC] report it. [Options.Reduce] decodes a
// small version of a large page image without the cost of the full one.
//
// Damaged or truncated tile data decodes as far as it goes and sets
// [Image.Damaged]; with [Options.Strict] it is an [ErrFormat] error instead.
// Streams that ask for more than [Limits] allow fail with [ErrLimit].
package jpx

import (
	"context"
	"math"
)

// Options selects what Decode produces.
type Options struct {
	// Reduce drops this many of the finest wavelet levels: the image is
	// halved in each dimension per level. It is clamped to what the
	// stream has.
	Reduce int
	// Region, when not the zero Rect, limits decoding to the tiles that touch it
	// (in pixels of the reduced output); the planes then cover the region
	// only. The zero value decodes everything.
	Region Rect
	// Strict makes damaged data an error rather than a partial image.
	Strict bool
	// Limits bounds the work; nil means DefaultLimits.
	Limits *Limits
	// Context, when set, stops the decode early: it is checked between tiles
	// and between code-blocks, and the decode returns the context's error.
	Context context.Context
}

// Rect is a pixel rectangle, X0 and Y0 inclusive, X1 and Y1 exclusive.
type Rect struct{ X0, Y0, X1, Y1 int }

func (r Rect) empty() bool { return r.X1 <= r.X0 || r.Y1 <= r.Y0 }

// set reports whether the rectangle asks for a window; the zero Rect asks for
// the whole image, any other empty one for nothing.
func (r Rect) set() bool { return r != Rect{} }

// ColorSpace is the colour space the file declares.
type ColorSpace int

// Colour spaces.
const (
	ColorUnknown ColorSpace = iota
	ColorSRGB
	ColorGray
	ColorCMYK
	ColorICC // a restricted ICC profile is in Image.ICC
	ColorOther
)

// ChannelKind says what a channel holds.
type ChannelKind int

// Channel kinds, from the channel definitions box.
const (
	ChannelColor ChannelKind = iota
	ChannelAlpha
	ChannelPremultipliedAlpha
	ChannelOther
)

// Channel is one plane of output samples.
type Channel struct {
	// Depth is the bit depth of the values in Pix.
	Depth int
	// Signed is set when the codestream sample was signed; Pix then holds
	// the value plus 1<<(Depth-1), so it is unsigned and order preserving.
	Signed bool
	Kind   ChannelKind
	// Assoc is the 1-based colour channel an alpha channel belongs to, 0
	// for the whole image.
	Assoc int
	// Pix holds Width*Height samples in row order.
	Pix []uint16
}

// Image is a decoded image.
type Image struct {
	// Width and Height are the size of every channel in Pix.
	Width, Height int
	Channels      []Channel
	ColorSpace    ColorSpace
	// ICC is the embedded profile when ColorSpace is ColorICC.
	ICC []byte
	// Damaged is set when tile data was cut short or damaged.
	Damaged bool
	// Reduce is the reduction that was applied.
	Reduce int
	// Origin is the position of the first pixel in the reduced image,
	// non-zero for region decodes.
	OriginX, OriginY int
}

// Info is what Identify reads from the headers.
type Info struct {
	Width, Height int
	Components    int
	Depths        []int
	Signed        []bool
	Tiles         int
	// MaxReduce is the number of reduction levels the stream has.
	MaxReduce  int
	Layers     int
	ColorSpace ColorSpace
	HasAlpha   bool
	Palette    bool
}

func limitsOf(o *Options) Limits {
	if o != nil && o.Limits != nil {
		return o.Limits.withDefaults()
	}
	return DefaultLimits()
}

func openStream(data []byte, lim Limits, strict bool) (*jp2Info, *codestream, error) {
	info, err := parseJP2(data, &lim)
	if err != nil {
		return nil, nil, err
	}
	cs := &codestream{lim: lim}
	if err := cs.parse(info.codestream, strict); err != nil {
		return nil, nil, err
	}
	return info, cs, nil
}

// Identify reads the size and structure of a stream without decoding any
// tile data.
func Identify(data []byte, lim *Limits) (*Info, error) {
	l := DefaultLimits()
	if lim != nil {
		l = lim.withDefaults()
	}
	info, err := parseJP2(data, &l)
	if err != nil {
		return nil, err
	}
	cs := &codestream{lim: l}
	// Only the main header: parse tolerates a missing tile section.
	if err := cs.parse(info.codestream, false); err != nil {
		return nil, err
	}
	s := &cs.siz
	out := &Info{Width: s.x1 - s.x0, Height: s.y1 - s.y0, Components: len(s.comps), Tiles: s.ntx * s.nty,
		Layers: cs.main.layers, Palette: info.palette != nil}
	out.MaxReduce = 33
	for i, c := range s.comps {
		out.Depths = append(out.Depths, c.depth)
		out.Signed = append(out.Signed, c.signed)
		out.MaxReduce = min(out.MaxReduce, cs.resolveCodMain(i).levels)
	}
	out.ColorSpace = colorSpaceOf(info)
	for _, d := range info.cdef {
		if d.typ == 1 || d.typ == 2 {
			out.HasAlpha = true
		}
	}
	return out, nil
}

func (cs *codestream) resolveCodMain(c int) codParams {
	if v, ok := cs.main.coc[c]; ok {
		return v
	}
	return cs.main.cod
}

func colorSpaceOf(info *jp2Info) ColorSpace {
	if info.icc != nil {
		return ColorICC
	}
	switch info.enumCS {
	case 16, 18:
		return ColorSRGB
	case 17:
		return ColorGray
	case 12:
		return ColorCMYK
	case 0:
		return ColorUnknown
	}
	return ColorOther
}

// Component is one decoded component at its own sampling.
type Component struct {
	// Width and Height of the plane; X0 and Y0 are its origin on the
	// component grid at the chosen reduction.
	Width, Height int
	X0, Y0        int
	// DX and DY are the sampling factors against the reference grid.
	DX, DY int
	Depth  int
	Signed bool
	// Samples holds the values, level shifted back to the coded range:
	// 0 to 2^Depth-1 when unsigned, -2^(Depth-1) to 2^(Depth-1)-1 when
	// signed.
	Samples []int32
}

func (cs *codestream) decodeComponents(o *Options, reduce int, region Rect) ([]*Component, []*plane, bool, error) {
	s := &cs.siz
	strict := o != nil && o.Strict
	if o != nil {
		cs.ctx = o.Context
	}
	minDx, minDy := s.comps[0].dx, s.comps[0].dy
	for _, c := range s.comps {
		minDx, minDy = min(minDx, c.dx), min(minDy, c.dy)
	}
	var planes []*plane
	var comps []*Component
	var total int64
	for _, c := range s.comps {
		cx0, cy0 := ceilDiv(s.x0, c.dx), ceilDiv(s.y0, c.dy)
		cx1, cy1 := ceilDiv(s.x1, c.dx), ceilDiv(s.y1, c.dy)
		p := &plane{
			fx0: ceilDiv(cx0, 1<<uint(reduce)), fy0: ceilDiv(cy0, 1<<uint(reduce)),
			fx1: ceilDiv(cx1, 1<<uint(reduce)), fy1: ceilDiv(cy1, 1<<uint(reduce)),
		}
		p.x0, p.y0, p.x1, p.y1 = p.fx0, p.fy0, p.fx1, p.fy1
		if region.set() {
			// Region is in output pixels; map it onto this component.
			rx0, ry0 := region.X0*minDx/c.dx-1, region.Y0*minDy/c.dy-1
			rx1, ry1 := ceilDiv(region.X1*minDx, c.dx)+1, ceilDiv(region.Y1*minDy, c.dy)+1
			p.x0, p.y0 = max(p.fx0, p.fx0+rx0), max(p.fy0, p.fy0+ry0)
			p.x1, p.y1 = min(p.fx1, p.fx0+rx1), min(p.fy1, p.fy0+ry1)
			if p.x1 < p.x0 {
				p.x1 = p.x0
			}
			if p.y1 < p.y0 {
				p.y1 = p.y0
			}
		}
		n := int64(p.x1-p.x0) * int64(p.y1-p.y0)
		total += n
		if total*4 > cs.lim.MaxWorkingBytes {
			return nil, nil, false, limitErr("output planes need too much memory")
		}
		planes = append(planes, p)
		comps = append(comps, &Component{Width: p.x1 - p.x0, Height: p.y1 - p.y0, X0: p.x0, Y0: p.y0,
			DX: c.dx, DY: c.dy, Depth: c.depth, Signed: c.signed})
	}
	// The sample memory is reserved once the first tile's structure has passed
	// its own limit checks, so a few bytes of header cannot make us reserve
	// the whole image for nothing.
	allocated := false
	reserve := func() {
		if !allocated {
			allocated = true
			for i, p := range planes {
				p.data = make([]int32, (p.x1-p.x0)*(p.y1-p.y0))
				comps[i].Samples = p.data
			}
		}
	}
	cs.initBudgets()
	damaged := cs.damaged
	for _, idx := range cs.order {
		ti := cs.tiles[idx]
		// A tile outside the region is skipped before its structure is laid out.
		var skip func(*tileDecoder) bool
		if region.set() {
			skip = func(td *tileDecoder) bool { return !td.touches(region, reduce, minDx, minDy) }
		}
		if err := cs.cancelled(); err != nil {
			return nil, nil, false, err
		}
		td, err := cs.newTileDecoderIf(idx, ti, reduce, strict, skip)
		if err != nil {
			return nil, nil, false, err
		}
		if td == nil {
			continue
		}
		reserve()
		if err := td.decode(planes); err != nil {
			return nil, nil, false, err
		}
		damaged = damaged || td.damaged
	}
	reserve()
	return comps, planes, damaged, nil
}

// touches reports whether the tile can cover part of the region (in output
// pixels of the reduced image).
func (td *tileDecoder) touches(r Rect, reduce, minDx, minDy int) bool {
	sc := 1 << uint(reduce)
	x0 := ceilDiv(ceilDiv(td.tx0, minDx), sc)
	x1 := ceilDiv(ceilDiv(td.tx1, minDx), sc)
	y0 := ceilDiv(ceilDiv(td.ty0, minDy), sc)
	y1 := ceilDiv(ceilDiv(td.ty1, minDy), sc)
	ox := ceilDiv(ceilDiv(td.cs.siz.x0, minDx), sc)
	oy := ceilDiv(ceilDiv(td.cs.siz.y0, minDy), sc)
	return x1-ox+1 > r.X0 && x0-ox-1 < r.X1 && y1-oy+1 > r.Y0 && y0-oy-1 < r.Y1
}

func clampReduce(cs *codestream, want int) int {
	if want < 0 {
		want = 0
	}
	for i := range cs.siz.comps {
		want = min(want, cs.resolveCodMain(i).levels)
	}
	return want
}

// DecodeComponents returns the component planes as coded, without palette,
// channel definitions or colour conversion, and whether data was damaged.
func DecodeComponents(data []byte, o *Options) ([]*Component, bool, error) {
	lim := limitsOf(o)
	_, cs, err := openStream(data, lim, o != nil && o.Strict)
	if err != nil {
		return nil, false, err
	}
	if err := cs.checkBudget(len(data)); err != nil {
		return nil, false, err
	}
	red := 0
	var region Rect
	if o != nil {
		red = clampReduce(cs, o.Reduce)
		region = o.Region
	}
	comps, _, damaged, err := cs.decodeComponents(o, red, region)
	return comps, damaged, err
}

func (cs *codestream) checkBudget(inputLen int) error {
	var samples int64
	for _, c := range cs.siz.comps {
		samples += int64(ceilDiv(cs.siz.x1, c.dx)-ceilDiv(cs.siz.x0, c.dx)) * int64(ceilDiv(cs.siz.y1, c.dy)-ceilDiv(cs.siz.y0, c.dy))
	}
	if samples > max(4<<20, cs.lim.MaxExpansion*int64(inputLen)) {
		return limitErr("image declares too many samples for its data")
	}
	return nil
}

// Decode decodes a JP2 file or raw codestream.
func Decode(data []byte, o *Options) (*Image, error) {
	lim := limitsOf(o)
	info, cs, err := openStream(data, lim, o != nil && o.Strict)
	if err != nil {
		return nil, err
	}
	if err := cs.checkBudget(len(data)); err != nil {
		return nil, err
	}
	red := 0
	var region Rect
	if o != nil {
		red = clampReduce(cs, o.Reduce)
		region = o.Region
	}
	comps, planes, damaged, err := cs.decodeComponents(o, red, region)
	if err != nil {
		return nil, err
	}
	return cs.assemble(info, comps, planes, red, region, damaged)
}

// assemble applies the palette, channel definitions and colour conversion and
// brings every channel to the output grid.
func (cs *codestream) assemble(info *jp2Info, comps []*Component, planes []*plane, red int, region Rect, damaged bool) (*Image, error) {
	s := &cs.siz
	minDx, minDy := s.comps[0].dx, s.comps[0].dy
	for _, c := range s.comps {
		minDx, minDy = min(minDx, c.dx), min(minDy, c.dy)
	}
	sc := 1 << uint(red)
	// Output grid: the finest component grid at this reduction.
	ox0 := ceilDiv(ceilDiv(s.x0, minDx), sc)
	oy0 := ceilDiv(ceilDiv(s.y0, minDy), sc)
	ox1 := ceilDiv(ceilDiv(s.x1, minDx), sc)
	oy1 := ceilDiv(ceilDiv(s.y1, minDy), sc)
	W, H := ox1-ox0, oy1-oy0
	rx0, ry0, rx1, ry1 := 0, 0, W, H
	if region.set() {
		rx0, ry0 = max(0, region.X0), max(0, region.Y0)
		rx1, ry1 = min(W, region.X1), min(H, region.Y1)
		if rx1 < rx0 {
			rx1 = rx0
		}
		if ry1 < ry0 {
			ry1 = ry0
		}
	}
	ow, oh := rx1-rx0, ry1-ry0
	if int64(ow)*int64(oh)*int64(len(comps))*2 > cs.lim.MaxWorkingBytes {
		return nil, limitErr("output needs too much memory")
	}
	// resample brings component ci onto the output grid, returning values.
	resample := func(ci int) []int32 {
		pl, c := planes[ci], s.comps[ci]
		out := make([]int32, ow*oh)
		pw := pl.x1 - pl.x0
		for y := 0; y < oh; y++ {
			sy := (oy0+ry0+y)*minDy/c.dy - pl.y0
			sy = min(max(sy, 0), pl.y1-pl.y0-1)
			for x := 0; x < ow; x++ {
				sx := (ox0+rx0+x)*minDx/c.dx - pl.x0
				sx = min(max(sx, 0), pw-1)
				if pw > 0 && pl.y1 > pl.y0 {
					out[y*ow+x] = pl.data[sy*pw+sx]
				}
			}
		}
		return out
	}
	type chn struct {
		vals   []int32
		depth  int
		signed bool
	}
	var chans []chn
	if info.palette != nil && len(info.cmap) > 0 {
		cache := map[int][]int32{}
		get := func(ci int) []int32 {
			if v, ok := cache[ci]; ok {
				return v
			}
			v := resample(ci)
			cache[ci] = v
			return v
		}
		for _, m := range info.cmap {
			if m.comp >= len(comps) {
				return nil, formatErr("component mapping names a missing component")
			}
			src := get(m.comp)
			if m.mtyp == 0 {
				chans = append(chans, chn{src, s.comps[m.comp].depth, s.comps[m.comp].signed})
				continue
			}
			p := info.palette
			if m.pcol >= p.cols {
				return nil, formatErr("component mapping names a missing palette column")
			}
			out := make([]int32, len(src))
			base := int32(0)
			if s.comps[m.comp].signed {
				base = 1 << uint(s.comps[m.comp].depth-1)
			}
			for i, v := range src {
				idx := int(v + base)
				idx = min(max(idx, 0), p.entries-1)
				out[i] = p.values[idx*p.cols+m.pcol]
			}
			chans = append(chans, chn{out, p.depths[m.pcol], p.signed[m.pcol]})
		}
	} else {
		for ci := range comps {
			chans = append(chans, chn{resample(ci), s.comps[ci].depth, s.comps[ci].signed})
		}
	}
	img := &Image{Width: ow, Height: oh, ColorSpace: colorSpaceOf(info), ICC: info.icc, Damaged: damaged,
		Reduce: red, OriginX: rx0, OriginY: ry0}
	// Convert to unsigned 16-bit planes.
	for _, c := range chans {
		pix := make([]uint16, len(c.vals))
		off := int32(0)
		if c.signed {
			off = 1 << uint(c.depth-1)
		}
		for i, v := range c.vals {
			pix[i] = uint16(v + off)
		}
		img.Channels = append(img.Channels, Channel{Depth: c.depth, Signed: c.signed, Pix: pix})
	}
	// Channel definitions: kinds, and colour channels ordered by association.
	if len(info.cdef) > 0 {
		order := make([]int, 0, len(img.Channels))
		colour := map[int]int{}
		for _, d := range info.cdef {
			if d.chan_ >= len(img.Channels) {
				continue
			}
			ch := &img.Channels[d.chan_]
			switch d.typ {
			case 0:
				ch.Kind = ChannelColor
				colour[d.assoc] = d.chan_
			case 1:
				ch.Kind, ch.Assoc = ChannelAlpha, d.assoc
			case 2:
				ch.Kind, ch.Assoc = ChannelPremultipliedAlpha, d.assoc
			default:
				ch.Kind = ChannelOther
			}
		}
		used := map[int]bool{}
		for a := 1; a <= len(img.Channels); a++ {
			if ci, ok := colour[a]; ok && !used[ci] {
				order = append(order, ci)
				used[ci] = true
			}
		}
		for ci := range img.Channels {
			if !used[ci] {
				order = append(order, ci)
			}
		}
		if len(order) == len(img.Channels) {
			re := make([]Channel, len(order))
			for i, ci := range order {
				re[i] = img.Channels[ci]
			}
			img.Channels = re
		}
	}
	if info.enumCS == 18 && len(img.Channels) >= 3 {
		syccToRGB(img)
		img.ColorSpace = ColorSRGB
	}
	return img, nil
}

// syccToRGB converts the first three channels from sYCC (T.800 I.5.3.7).
func syccToRGB(img *Image) {
	y, cb, cr := &img.Channels[0], &img.Channels[1], &img.Channels[2]
	if len(y.Pix) != len(cb.Pix) || len(y.Pix) != len(cr.Pix) || y.Depth != cb.Depth || y.Depth != cr.Depth {
		return
	}
	mid := float64(int(1) << uint(y.Depth-1))
	maxv := float64(int(1)<<uint(y.Depth) - 1)
	cl := func(v float64) uint16 { return uint16(math.Min(math.Max(math.Floor(v+0.5), 0), maxv)) }
	for i := range y.Pix {
		yy, b, r := float64(y.Pix[i]), float64(cb.Pix[i])-mid, float64(cr.Pix[i])-mid
		y.Pix[i] = cl(yy + 1.402*r)
		cb.Pix[i] = cl(yy - 0.344136*b - 0.714136*r)
		cr.Pix[i] = cl(yy + 1.772*b)
	}
}
