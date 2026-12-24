package oneimage

import (
	"image"
	"image/color"
	"math"
	"sync"
	"sync/atomic"
)

// The TIFF decoder: validates one directory into a tiffPage, then decodes its
// strips or tiles (in parallel; each writes its own part of the output, so
// the result never depends on scheduling) and converts the samples to a
// Pixmap.

// tiffPage is a validated directory ready to decode.
type tiffPage struct {
	TIFFPage
	f   *tiffFile
	ifd *tiffIFD

	ns          int // samples per pixel in the file
	bps         int
	float       bool
	fmt         PixelFormat
	oc          int // channels of fmt
	nColor      int // colour channels of fmt (palette: 3)
	alphaSample int // file sample holding alpha, -1 when none
	assoc       bool
	invert      bool
	pal         [][3]uint8
	keepIndexed bool

	offs, cnts *tiffEntry
	across     int // tile columns (1 for strips)
	down       int // tile rows or strips per plane
	planes     int
	chunkW     int // tile width, or the image width for strips
	chunkH     int // tile length or rows per strip

	fillOrder int
	t4, t6    uint64
	jtables   []byte
	oldJPEG   []byte // the interchange stream of old-style JPEG, or nil
	lim       Limits

	lutC, lutA []uint16
	direct     bool // rows of the file are already the output samples
}

func (p *tiffPage) perPlane() int { return p.across * p.down }

// parseTIFFPage validates directory ifd and works out how to decode it.
func parseTIFFPage(f *tiffFile, ifd *tiffIFD, lim Limits, keepIndexed bool) (*tiffPage, error) {
	p := &tiffPage{f: f, ifd: ifd, lim: lim}
	w := f.scalar(ifd, tagImageWidth, 0)
	h := f.scalar(ifd, tagImageLength, 0)
	if ifd.find(tagImageWidth) == nil || ifd.find(tagImageLength) == nil {
		return nil, tiffFormatErr("the image width or length tag is missing")
	}
	if w == 0 || h == 0 {
		return nil, tiffFormatErr("the image is empty")
	}
	if w > uint64(lim.MaxDimension) {
		return nil, &LimitError{Format: tiffName, Limit: "width", Value: int64(min(w, math.MaxInt32)), Max: int64(lim.MaxDimension)}
	}
	if h > uint64(lim.MaxDimension) {
		return nil, &LimitError{Format: tiffName, Limit: "height", Value: int64(min(h, math.MaxInt32)), Max: int64(lim.MaxDimension)}
	}
	if err := lim.CheckFrame(tiffName, int(w), int(h)); err != nil {
		return nil, err
	}
	p.Width, p.Height = int(w), int(h)
	comp := f.scalar(ifd, tagCompression, 1)
	if comp > math.MaxUint16 {
		return nil, tiffUnsupported("compression code")
	}
	p.Compression = TIFFCompression(comp)
	switch p.Compression {
	case TIFFCompressionNone, TIFFCompressionCCITTRLE, TIFFCompressionGroup3, TIFFCompressionGroup4,
		TIFFCompressionLZW, TIFFCompressionOldJPEG, TIFFCompressionJPEG, TIFFCompressionDeflate,
		TIFFCompressionDeflateOld, TIFFCompressionPackBits:
	default:
		return nil, tiffUnsupported("compression " + p.Compression.String())
	}
	p.ns = int(f.scalar(ifd, tagSamplesPerPixel, 1))
	if p.ns < 1 || p.ns > 64 {
		return nil, tiffFormatErr("%d samples per pixel", p.ns)
	}

	// Bits per sample and sample format: every sample must be alike.
	bpsE := ifd.find(tagBitsPerSample)
	p.bps = 1
	sfE := ifd.find(tagSampleFormat)
	sf := 1
	if bpsE != nil {
		if bpsE.raw == nil || bpsE.count == 0 {
			return nil, tiffFormatErr("the bits-per-sample tag lies outside the file")
		}
		if bpsE.count != 1 && bpsE.count < uint64(p.ns) {
			return nil, tiffFormatErr("%d bits-per-sample values for %d samples", bpsE.count, p.ns)
		}
		first, _ := f.uint(bpsE, 0)
		for i := uint64(1); i < uint64(p.ns) && i < bpsE.count; i++ {
			if v, _ := f.uint(bpsE, i); v != first {
				return nil, tiffUnsupported("samples of different sizes")
			}
		}
		if first == 0 {
			return nil, tiffFormatErr("a sample size of zero bits")
		}
		if first > 64 {
			return nil, tiffUnsupported("sample size over 64 bits")
		}
		p.bps = int(first)
	}
	if sfE != nil && sfE.raw != nil {
		first, _ := f.uint(sfE, 0)
		for i := uint64(1); i < uint64(p.ns) && i < sfE.count; i++ {
			if v, _ := f.uint(sfE, i); v != first {
				return nil, tiffUnsupported("samples of different formats")
			}
		}
		sf = int(first)
	}
	p.SampleFormat = sf
	p.BitsPerSample, p.SamplesPerPixel = p.bps, p.ns
	switch sf {
	case 1, 4: // unsigned integer; "undefined" data is read as unsigned
		if p.bps > 16 {
			return nil, tiffUnsupported("integer samples over 16 bits")
		}
	case 2:
		return nil, tiffUnsupported("signed integer samples")
	case 3:
		if p.bps != 32 {
			return nil, tiffUnsupported("floating-point samples of other than 32 bits")
		}
		p.float = true
	default:
		return nil, tiffUnsupported("sample format")
	}

	// Photometric interpretation, with the defaults of the common cases.
	ph := -1
	if e := ifd.find(tagPhotometric); e != nil {
		v, ok := f.uint(e, 0)
		if !ok {
			return nil, tiffFormatErr("the photometric tag is unreadable")
		}
		ph = int(min(v, 1<<20))
	} else {
		switch {
		case p.Compression == TIFFCompressionCCITTRLE || p.Compression == TIFFCompressionGroup3 || p.Compression == TIFFCompressionGroup4:
			ph = 0
		case p.ns == 1:
			ph = 1
		case p.ns == 3:
			ph = 2
		default:
			return nil, tiffFormatErr("the photometric interpretation is missing")
		}
	}
	p.Photometric = ph
	isJPEG := p.Compression == TIFFCompressionJPEG || p.Compression == TIFFCompressionOldJPEG

	need := 1 // samples the colour model needs
	switch ph {
	case 0, 1:
		p.nColor = 1
		p.invert = ph == 0
	case 2:
		need, p.nColor = 3, 3
	case 3:
		if p.float || p.bps > 8 {
			return nil, tiffUnsupported("palette images of more than 8 bits")
		}
		p.nColor = 3
	case 5:
		need, p.nColor = 4, 4
		if v := f.scalar(ifd, tagInkSet, 1); v != 1 {
			return nil, tiffUnsupported("ink sets other than CMYK")
		}
	case 6:
		if !isJPEG {
			return nil, tiffUnsupported("YCbCr without JPEG compression")
		}
		need, p.nColor = 3, 3
	case 8, 9, 10:
		return nil, tiffUnsupported("CIELab")
	default:
		return nil, tiffUnsupported("photometric interpretation")
	}
	if p.ns < need {
		return nil, tiffFormatErr("%d samples per pixel for photometric interpretation %d", p.ns, ph)
	}

	// Extra samples: the first one is alpha when it says so; others are dropped.
	p.ExtraSamples = -1
	p.alphaSample = -1
	if p.ns > need {
		if e := ifd.find(tagExtraSamples); e != nil && e.raw != nil && e.count > 0 {
			v, _ := f.uint(e, 0)
			p.ExtraSamples = int(v)
			if v == 1 || v == 2 {
				p.alphaSample = need
				p.assoc = v == 1
			}
		}
	}
	// A palette is read through a ColorMap of 3 << bps entries.
	if ph == 3 {
		cm := ifd.find(tagColorMap)
		n := 1 << uint(p.bps)
		if cm == nil || cm.raw == nil || cm.typ != tiffShort || cm.count < uint64(3*n) {
			return nil, tiffFormatErr("the palette has no complete colour map")
		}
		p.pal = make([][3]uint8, n)
		for i := 0; i < n; i++ {
			for c := 0; c < 3; c++ {
				v := uint32(f.bo.Uint16(cm.raw[2*(c*n+i):]))
				p.pal[i][c] = uint8((v*255 + 32767) / 65535)
			}
		}
	}

	// Output format.
	var sample SampleType
	switch {
	case p.float:
		sample = Float32
	case p.bps <= 8 || ph == 3:
		sample = Uint8
	default:
		sample = Uint16
	}
	var model ColorModel
	switch ph {
	case 0, 1:
		model = Gray
	case 5:
		model = CMYK
	default:
		model = RGB
	}
	alpha := AlphaNone
	if p.alphaSample >= 0 {
		alpha = AlphaStraight
	}
	p.keepIndexed = keepIndexed && ph == 3 && alpha == AlphaNone
	if p.keepIndexed {
		p.fmt = Gray8
		p.nColor = 1
	} else {
		p.fmt = PixelFormat{model, sample, alpha}
	}
	p.oc = p.fmt.Channels()
	if n := int64(p.Width) * int64(p.Height) * int64(p.oc); n > math.MaxInt32*8 {
		return nil, &LimitError{Format: tiffName, Limit: "samples per frame", Value: n, Max: math.MaxInt32 * 8}
	}

	// Planar configuration.
	planar := f.scalar(ifd, tagPlanarConfig, 1)
	if planar != 1 && planar != 2 {
		return nil, tiffFormatErr("planar configuration %d", planar)
	}
	p.Planar = planar == 2 && p.ns > 1
	p.planes = 1
	if p.Planar {
		p.planes = p.ns
	}
	if isJPEG && p.bps != 8 {
		return nil, tiffUnsupported("JPEG-compressed samples of other than 8 bits")
	}

	pred := int(f.scalar(ifd, tagPredictor, 1))
	p.Predictor = pred
	if p.Compression != TIFFCompressionLZW && p.Compression != TIFFCompressionDeflate && p.Compression != TIFFCompressionDeflateOld {
		p.Predictor = 1 // not defined for other compressions: readers ignore it
	}
	switch p.Predictor {
	case 1:
	case 2:
		if p.bps != 8 && p.bps != 16 {
			return nil, tiffUnsupported("the horizontal predictor on samples of other than 8 or 16 bits")
		}
	case 3:
		if !p.float {
			return nil, tiffUnsupported("the floating-point predictor on integer samples")
		}
	default:
		return nil, tiffUnsupported("predictor")
	}
	if p.Compression >= TIFFCompressionGroup3 && p.Compression <= TIFFCompressionGroup4 || p.Compression == TIFFCompressionCCITTRLE {
		if p.bps != 1 || p.ns != 1 {
			return nil, tiffFormatErr("CCITT data needs one 1-bit sample per pixel")
		}
	}

	p.fillOrder = int(f.scalar(ifd, tagFillOrder, 1))
	if p.fillOrder != 1 && p.fillOrder != 2 {
		return nil, tiffFormatErr("fill order %d", p.fillOrder)
	}
	p.t4 = f.scalar(ifd, tagT4Options, 0)
	p.t6 = f.scalar(ifd, tagT6Options, 0)
	if p.t6&2 != 0 && p.Compression == TIFFCompressionGroup4 {
		return nil, tiffUnsupported("CCITT uncompressed mode")
	}
	o := int(f.scalar(ifd, tagOrientation, 1))
	if o < 1 || o > 8 {
		o = 1
	}
	p.Orientation = o
	p.XResolution = f.rational(ifd.find(tagXResolution))
	p.YResolution = f.rational(ifd.find(tagYResolution))
	if e := ifd.find(tagResolutionUnit); e != nil {
		p.ResolutionUnit = int(f.scalar(ifd, tagResolutionUnit, 2))
	}

	// Strips or tiles.
	tw, tl := ifd.find(tagTileWidth), ifd.find(tagTileLength)
	if tw != nil || tl != nil {
		if tw == nil || tl == nil {
			return nil, tiffFormatErr("tile width or length is missing")
		}
		p.Tiled = true
		a, _ := f.uint(tw, 0)
		b, _ := f.uint(tl, 0)
		if a == 0 || b == 0 || a > uint64(lim.MaxDimension) || b > uint64(lim.MaxDimension) {
			return nil, tiffFormatErr("tile size %d x %d", a, b)
		}
		p.chunkW, p.chunkH = int(a), int(b)
		p.TileWidth, p.TileLength = p.chunkW, p.chunkH
		p.across = (p.Width + p.chunkW - 1) / p.chunkW
		p.down = (p.Height + p.chunkH - 1) / p.chunkH
		p.offs, p.cnts = ifd.find(tagTileOffsets), ifd.find(tagTileByteCounts)
	} else {
		rps := f.scalar(ifd, tagRowsPerStrip, uint64(p.Height))
		if rps == 0 {
			return nil, tiffFormatErr("rows per strip is zero")
		}
		if rps > uint64(p.Height) {
			rps = uint64(p.Height)
		}
		p.chunkW, p.chunkH = p.Width, int(rps)
		p.RowsPerStrip = p.chunkH
		p.across = 1
		p.down = (p.Height + p.chunkH - 1) / p.chunkH
		p.offs, p.cnts = ifd.find(tagStripOffsets), ifd.find(tagStripByteCounts)
	}
	total := int64(p.across) * int64(p.down) * int64(p.planes)
	if p.Compression == TIFFCompressionOldJPEG && p.offs == nil {
		// Old-style JPEG may be one interchange stream with no strip tags.
		return p.parseOldJPEG()
	}
	if p.offs == nil || p.offs.raw == nil {
		return nil, tiffFormatErr("the strip or tile offsets are missing")
	}
	if int64(p.offs.count) < total {
		return nil, tiffFormatErr("%d strips or tiles are stored, %d are needed", p.offs.count, total)
	}
	if p.cnts == nil || p.cnts.raw == nil {
		if p.Compression != TIFFCompressionNone || total != 1 {
			return nil, tiffFormatErr("the strip or tile byte counts are missing")
		}
	} else if int64(p.cnts.count) < total {
		return nil, tiffFormatErr("%d byte counts are stored, %d are needed", p.cnts.count, total)
	}
	// Tiles wider or taller than the image are decoded only as far as the
	// image needs, but their size must still be reasonable.
	if p.Tiled {
		if err := lim.CheckFrame(tiffName, p.chunkW, min(p.chunkH, p.Height)); err != nil {
			return nil, err
		}
	}
	if p.Compression == TIFFCompressionJPEG {
		if e := ifd.find(tagJPEGTables); e != nil && e.raw != nil {
			p.jtables = e.raw
		}
	}
	if p.Compression == TIFFCompressionOldJPEG {
		if _, err := p.parseOldJPEG(); err != nil {
			return nil, err
		}
	}
	p.buildLUTs()
	return p, nil
}

// parseOldJPEG notes the interchange stream of an old-style JPEG page. Only
// files whose strips or interchange data are complete JPEG streams are read.
func (p *tiffPage) parseOldJPEG() (*tiffPage, error) {
	f := p.f
	off, ok := f.uint(p.ifd.find(tagJPEGInterchange), 0)
	if !ok {
		if p.offs != nil {
			return p, nil // strips that carry their own JPEG streams
		}
		return nil, tiffUnsupported("old-style JPEG without an interchange stream")
	}
	if off >= uint64(len(f.data)) {
		return nil, tiffFormatErr("the JPEG interchange stream lies outside the file")
	}
	end := uint64(len(f.data))
	if n, ok := f.uint(p.ifd.find(tagJPEGInterchangeLn), 0); ok && n > 0 && n <= end-off {
		end = off + n
	}
	if p.Tiled || p.planes > 1 {
		return nil, tiffUnsupported("old-style JPEG in tiles or separate planes")
	}
	p.oldJPEG = f.data[off:end]
	p.across, p.down, p.chunkW, p.chunkH = 1, 1, p.Width, p.Height
	p.buildLUTs()
	return p, nil
}

// buildLUTs prepares the sample scaling tables: values of bps bits are
// scaled to the full range of the output by v*max/(2^bps-1), rounded; a
// WhiteIsZero gray channel is inverted on the way.
func (p *tiffPage) buildLUTs() {
	p.lutC, p.lutA = nil, nil
	p.direct = false
	if p.float || p.bps > 16 {
		return
	}
	maxIn := uint32(1)<<uint(p.bps) - 1
	outMax := uint32(255)
	if p.bps > 8 {
		outMax = 65535
	}
	mk := func(invert bool) []uint16 {
		if (p.bps == 8 || p.bps == 16) && !invert {
			return nil
		}
		t := make([]uint16, maxIn+1)
		for v := uint32(0); v <= maxIn; v++ {
			x := v
			if invert {
				x = maxIn - v
			}
			t[v] = uint16((x*outMax + maxIn/2) / maxIn)
		}
		return t
	}
	if p.keepIndexed {
		p.direct = p.bps == 8
		return
	}
	p.lutC = mk(p.invert)
	p.lutA = mk(false)
	p.direct = p.planes == 1 && (p.bps == 8 || p.bps == 16) && p.lutC == nil && p.lutA == nil &&
		(p.pal == nil || p.keepIndexed) && p.ns == p.oc && (p.alphaSample < 0 || p.alphaSample == p.nColor)
}

// outRect is the part of the page to decode.
func (p *tiffPage) bounds() image.Rectangle { return image.Rect(0, 0, p.Width, p.Height) }

// tiffWork is the scratch state of one decoding goroutine.
type tiffWork struct {
	raw   []byte
	tmp   []byte
	vals  []uint16
	fvals []float32
	lz    tiffLZW
	zr    tiffZlib
	jbuf  []byte
}

// tiffJob names one strip or tile of one plane.
type tiffJob struct{ plane, ty, tx int }

// precheck verifies, before any pixel memory is reserved, that every strip or
// tile to be decoded lies inside the file and could plausibly hold the data
// the directory claims, so that a tiny file cannot make the decoder allocate
// for an image it does not contain.
func (p *tiffPage) precheck(jobs []tiffJob) error {
	if p.oldJPEG != nil {
		return nil
	}
	// The most a coding can expand: Deflate stays under 1032:1, PackBits under
	// 64:1, and LZW under about 2750:1. Fax and JPEG data have no fixed ratio
	// and are bounded by the frame limits alone.
	ratio := 0.0
	switch p.Compression {
	case TIFFCompressionDeflate, TIFFCompressionDeflateOld, TIFFCompressionPackBits:
		ratio = p.lim.MaxExpansionRatio
	case TIFFCompressionLZW:
		ratio = max(p.lim.MaxExpansionRatio, 2800)
	}
	for _, j := range jobs {
		y0 := j.ty * p.chunkH
		rows := min(p.chunkH, p.Height-y0)
		nsc := p.ns
		if p.planes > 1 {
			nsc = 1
		}
		rawLen := (p.chunkW*nsc*p.bps + 7) / 8 * rows
		span, err := p.chunkSpan(j.plane*p.perPlane()+j.ty*p.across+j.tx, rawLen)
		if err != nil {
			return err
		}
		if p.Compression == TIFFCompressionNone && len(span) < rawLen {
			return tiffFormatErr("a strip or tile holds %d bytes, %d are needed", len(span), rawLen)
		}
		if ratio > 0 && float64(rawLen) > ratio*float64(len(span))+1<<16 {
			return &LimitError{Format: tiffName, Limit: "expansion ratio", Max: int64(ratio)}
		}
		if err := p.countStripBytes(len(span)); err != nil {
			return err
		}
	}
	return nil
}

// tiffFreeStripBytes is what one call may read from strips and tiles whatever
// the file's size.
const tiffFreeStripBytes = 64 << 20

// countStripBytes counts one strip or tile to be decoded. Strips may name the
// same bytes, and each is read in full, so that a small file could have
// gigabytes read; a sound file holds each strip once. It is off when
// MaxExpansionRatio is.
func (p *tiffPage) countStripBytes(n int) error {
	if p.lim.MaxExpansionRatio >= noRatioCap {
		return nil
	}
	// An uncompressed strip costs what it puts out.
	if p.Compression == TIFFCompressionNone {
		return nil
	}
	if p.Compression == TIFFCompressionJPEG {
		n += len(p.jtables)
	}
	p.f.stripBytes += int64(n)
	if m := max(tiffFreeStripBytes, 4*int64(len(p.f.data))); p.f.stripBytes > m {
		return &LimitError{Format: tiffName, Limit: "strip bytes", Value: p.f.stripBytes, Max: m}
	}
	return nil
}

// decode decodes the part of the page inside region (page coordinates)
// into a new image whose bounds start at the origin.
func (p *tiffPage) decode(region image.Rectangle) (image.Image, error) {
	var jobs []tiffJob
	for pl := 0; pl < p.planes; pl++ {
		if p.planes > 1 && !p.planeUsed(pl) {
			continue
		}
		for ty := 0; ty < p.down; ty++ {
			y0 := ty * p.chunkH
			if y0+p.chunkH <= region.Min.Y || y0 >= region.Max.Y {
				continue
			}
			for tx := 0; tx < p.across; tx++ {
				x0 := tx * p.chunkW
				if x0+p.chunkW <= region.Min.X || x0 >= region.Max.X {
					continue
				}
				jobs = append(jobs, tiffJob{pl, ty, tx})
			}
		}
	}
	if err := p.precheck(jobs); err != nil {
		return nil, err
	}
	if err := p.lim.CheckFrameBytes(tiffName, region.Dx(), region.Dy(), p.fmt.BytesPerPixel()); err != nil {
		return nil, err
	}
	pm := NewPixmap(image.Rect(0, 0, region.Dx(), region.Dy()), p.fmt)
	workers := min(len(jobs), min(p.f.par, 8))
	if int64(region.Dx())*int64(region.Dy()) < 1<<16 {
		workers = min(workers, 1)
	}
	errs := make([]error, len(jobs))
	var next atomic.Int64
	var failed atomic.Bool
	run := func() {
		w := &tiffWork{}
		for {
			i := int(next.Add(1) - 1)
			if i >= len(jobs) || failed.Load() {
				return
			}
			j := jobs[i]
			if err := p.decodeChunk(w, pm, region, j.plane, j.ty, j.tx); err != nil {
				errs[i] = err
				failed.Store(true)
				return
			}
		}
	}
	if workers <= 1 {
		run()
	} else {
		var wg sync.WaitGroup
		for k := 0; k < workers; k++ {
			wg.Add(1)
			go func() { defer wg.Done(); run() }()
		}
		wg.Wait()
	}
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	if p.assoc {
		tiffUnassociate(p.f.par, pm)
	}
	if p.keepIndexed {
		pal := make(color.Palette, len(p.pal))
		for i, c := range p.pal {
			pal[i] = color.NRGBA{R: c[0], G: c[1], B: c[2], A: 255}
		}
		return &image.Paletted{Pix: pm.Pix8, Stride: pm.Stride, Rect: pm.Rect, Palette: pal}, nil
	}
	return pm, nil
}

// planeUsed reports whether a plane of a planar file contributes to the output.
func (p *tiffPage) planeUsed(pl int) bool {
	if p.pal != nil {
		return pl == 0 || pl == p.alphaSample
	}
	return pl < p.nColor || pl == p.alphaSample
}

// chunkSpan returns the file bytes of chunk index ci.
func (p *tiffPage) chunkSpan(ci int, rawLen int) ([]byte, error) {
	f := p.f
	off, ok := f.uint(p.offs, uint64(ci))
	if !ok {
		return nil, tiffFormatErr("strip or tile %d has no offset", ci)
	}
	var cnt uint64
	if p.cnts != nil {
		cnt, ok = f.uint(p.cnts, uint64(ci))
		if !ok {
			return nil, tiffFormatErr("strip or tile %d has no byte count", ci)
		}
	} else {
		cnt = uint64(rawLen)
	}
	size := uint64(len(f.data))
	if off > size || cnt > size-off {
		return nil, tiffFormatErr("strip or tile %d lies outside the file", ci)
	}
	return f.data[off : off+cnt], nil
}

func (p *tiffPage) decodeChunk(w *tiffWork, pm *Pixmap, region image.Rectangle, plane, ty, tx int) error {
	x0, y0 := tx*p.chunkW, ty*p.chunkH
	cw := p.chunkW
	rows := min(p.chunkH, p.Height-y0) // rows of the image this chunk covers
	nsc := p.ns
	if p.planes > 1 {
		nsc = 1
	}
	rowBytes := (cw*nsc*p.bps + 7) / 8
	rawLen := rowBytes * rows
	ci := plane*p.perPlane() + ty*p.across + tx
	var span []byte
	if p.oldJPEG == nil {
		var err error
		if span, err = p.chunkSpan(ci, rawLen); err != nil {
			return err
		}
	}
	buf, err := w.decompress(p, span, rawLen, rowBytes*p.chunkH, cw, rows, nsc, rowBytes)
	if err != nil {
		return err
	}
	if p.Predictor != 1 {
		if err := p.unpredict(w, buf, rows, cw, nsc); err != nil {
			return err
		}
	}
	// Rows and columns of the chunk inside the region.
	ya, yb := max(y0, region.Min.Y), min(y0+rows, region.Max.Y)
	xa, xb := max(x0, region.Min.X), min(x0+cw, p.Width, region.Max.X)
	if ya >= yb || xa >= xb {
		return nil
	}
	conv := tiffConv{p: p, w: w, nsc: nsc, plane: plane}
	for y := ya; y < yb; y++ {
		src := buf[(y-y0)*rowBytes : (y-y0+1)*rowBytes]
		conv.row(pm, src, xa-x0, xb-x0, x0-region.Min.X, y-region.Min.Y, cw)
	}
	return nil
}

// tiffUnassociate divides premultiplied colour out of a pixmap whose alpha was
// stored associated (TIFF 6.0 section 18: ExtraSamples 1), rounding to
// nearest; fully transparent pixels become colour 0.
func tiffUnassociate(par int, pm *Pixmap) {
	f := pm.Format
	oc := f.Channels()
	nc := oc - 1
	w := pm.Rect.Dx()
	parallelRows(par, pm.Rect.Dy(), int64(pm.Rect.Dy())*int64(w)*4, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			switch f.Sample {
			case Uint8:
				row := pm.Pix8[y*pm.Stride : y*pm.Stride+w*oc]
				if oc == 4 && opaqueRGBA(row) {
					continue // alpha 255 leaves the colour as stored
				}
				for i := 0; i < len(row); i += oc {
					a := uint32(row[i+nc])
					for c := 0; c < nc; c++ {
						if a == 0 {
							row[i+c] = 0
						} else if a != 255 {
							row[i+c] = uint8(min(255, (uint32(row[i+c])*255+a/2)/a))
						}
					}
				}
			case Uint16:
				row := pm.Pix16[y*pm.Stride : y*pm.Stride+w*oc]
				for i := 0; i < len(row); i += oc {
					a := uint32(row[i+nc])
					for c := 0; c < nc; c++ {
						if a == 0 {
							row[i+c] = 0
						} else if a != 65535 {
							row[i+c] = uint16(min(65535, (uint32(row[i+c])*65535+a/2)/a))
						}
					}
				}
			case Float32:
				row := pm.PixF[y*pm.Stride : y*pm.Stride+w*oc]
				for i := 0; i < len(row); i += oc {
					a := row[i+nc]
					for c := 0; c < nc; c++ {
						if a == 0 {
							row[i+c] = 0
						} else {
							row[i+c] /= a
						}
					}
				}
			}
		}
	})
}
