package vp8

import (
	"errors"
	"math"
)

// ErrTooLarge reports a frame whose first partition cannot be described in
// the 19 bits the frame tag allows.
var ErrTooLarge = errors.New("VP8 frame too large to encode")

// Source is a YUV 4:2:0 picture whose planes are padded to whole macroblocks
// (the padding repeats the edge pixels).
type Source struct {
	Width, Height     int
	Y, U, V           []byte
	YStride, UVStride int
}

// EncodeOptions controls the lossy encoder.
type EncodeOptions struct {
	// Quality is 0 (smallest) to 100 (best).
	Quality int
	// Effort is 0 (fastest) to 6 (best compression).
	Effort int
	// FilterStrength is the loop filter strength 0..100, or -1 to pick the
	// level that gives the best PSNR.
	FilterStrength int
	// Sharpness is the loop filter sharpness 0..7.
	Sharpness int
	// Segments is the number of quantizer segments, 1 to 4. Macroblocks are
	// grouped by how busy they are, and busier groups are quantized more
	// coarsely (flat areas show quantization error more).
	Segments int
	// SNS is the strength 0..100 of that spread: the quantizer index of the
	// busiest segment is raised, and the flattest lowered, by up to SNS*16/100.
	SNS int
	// Workers caps the goroutines the encoder uses (0 means GOMAXPROCS); the
	// output does not depend on it.
	Workers int
}

// NewSource converts RGBA pixels (straight alpha, rows stride bytes apart) to
// padded YUV 4:2:0. Chroma averages the four pixels of each 2x2 block, weighted
// by alpha when weightAlpha is set so transparent pixels do not bleed colour.
func NewSource(rgba []byte, stride, w, h int, weightAlpha bool, workers int) *Source {
	mbw, mbh := (w+15)>>4, (h+15)>>4
	s := &Source{Width: w, Height: h, YStride: mbw * 16, UVStride: mbw * 8}
	s.Y = make([]byte, s.YStride*mbh*16)
	s.U = make([]byte, s.UVStride*mbh*8)
	s.V = make([]byte, s.UVStride*mbh*8)
	// Rows are independent, so bands of macroblock rows go to separate
	// goroutines, each converting the luma and then the chroma of its band.
	luma := func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := rgba[min(y, h-1)*stride:]
			out := s.Y[y*s.YStride : (y+1)*s.YStride]
			for x := 0; x < w; x++ {
				p := row[x*4 : x*4+3 : x*4+3]
				out[x] = byte((16839*int(p[0]) + 33059*int(p[1]) + 6420*int(p[2]) + 1<<15 + 16<<16) >> 16)
			}
			// The padding repeats the last pixel.
			for x := w; x < len(out); x++ {
				out[x] = out[w-1]
			}
		}
	}
	chroma := func(lo, hi int) {
		for y := lo; y < hi; y++ {
			r0 := rgba[min(2*y, h-1)*stride:]
			r1 := rgba[min(2*y+1, h-1)*stride:]
			x := 0
			if !weightAlpha {
				// Whole 2x2 blocks without alpha weighting: the four pixels sum
				// directly (the weighted form below divides by four of four).
				ur := s.U[y*s.UVStride : y*s.UVStride+mbw*8]
				vr := s.V[y*s.UVStride : y*s.UVStride+mbw*8]
				for ; x < w/2; x++ {
					p := r0[8*x : 8*x+8 : 8*x+8]
					q := r1[8*x : 8*x+8 : 8*x+8]
					rs := int(p[0]) + int(p[4]) + int(q[0]) + int(q[4])
					gs := int(p[1]) + int(p[5]) + int(q[1]) + int(q[5])
					bs := int(p[2]) + int(p[6]) + int(q[2]) + int(q[6])
					ur[x] = clip255((-9719*rs - 19081*gs + 28800*bs + 128<<18 + 1<<17) >> 18)
					vr[x] = clip255((28800*rs - 24116*gs - 4684*bs + 128<<18 + 1<<17) >> 18)
				}
			}
			for ; x < mbw*8; x++ {
				x0, x1 := min(2*x, w-1)*4, min(2*x+1, w-1)*4
				var rs, gs, bs, as int
				for _, p := range [4][]byte{r0[x0 : x0+4 : x0+4], r0[x1 : x1+4 : x1+4], r1[x0 : x0+4 : x0+4], r1[x1 : x1+4 : x1+4]} {
					r, g, b := int(p[0]), int(p[1]), int(p[2])
					if weightAlpha {
						a := int(p[3])
						rs, gs, bs, as = rs+r*a, gs+g*a, bs+b*a, as+a
					} else {
						rs, gs, bs, as = rs+r, gs+g, bs+b, as+1
					}
				}
				if as == 0 { // fully transparent block: use the plain average
					rs, gs, bs = 0, 0, 0
					for _, p := range [4][]byte{r0[x0 : x0+4 : x0+4], r0[x1 : x1+4 : x1+4], r1[x0 : x0+4 : x0+4], r1[x1 : x1+4 : x1+4]} {
						rs, gs, bs = rs+int(p[0]), gs+int(p[1]), bs+int(p[2])
					}
					as = 4
				}
				// as scales the sums; bring them to a sum of four pixels.
				rs, gs, bs = rs*4/as, gs*4/as, bs*4/as
				s.U[y*s.UVStride+x] = clip255((-9719*rs - 19081*gs + 28800*bs + 128<<18 + 1<<17) >> 18)
				s.V[y*s.UVStride+x] = clip255((28800*rs - 24116*gs - 4684*bs + 128<<18 + 1<<17) >> 18)
			}
		}
	}
	parallelRows(workers, mbh, w*h, func(lo, hi int) {
		luma(lo*16, hi*16)
		chroma(lo*8, hi*8)
	})
	return s
}

// quantizer steps of one frame
type quantSet struct {
	index      int
	y1, y2, uv [2]int32
	lambda     float32
}

// qualityToIndex maps the 0..100 quality scale to a quantizer index.
func qualityToIndex(quality int) int {
	if quality < 0 {
		quality = 0
	}
	if quality > 100 {
		quality = 100
	}
	c := float64(quality) / 100
	lin := c * 2 / 3
	if c >= 0.75 {
		lin = 2*c - 1
	}
	v := math.Cbrt(lin)
	return int(math.Round(127 * (1 - v)))
}

func newQuantSet(index int) quantSet {
	q := quantSet{index: index}
	ac := func(i int) int32 { return acQLookup[clampQ(i)] }
	dc := func(i int) int32 { return dcQLookup[clampQ(i)] }
	q.y1 = [2]int32{dc(index), ac(index)}
	y2ac := ac(index) * 155 / 100
	if y2ac < 8 {
		y2ac = 8
	}
	q.y2 = [2]int32{dc(index) * 2, y2ac}
	uvdc := dc(index + uvDCDelta)
	if uvdc > 132 {
		uvdc = 132
	}
	q.uv = [2]int32{uvdc, ac(index)}
	l := float32(q.y1[1])
	q.lambda = lamScale * l * l
	return q
}

// Tuning constants of the mode decision.
// uvDCDelta lowers the chroma DC step: flat colour areas then keep their
// colour more exactly for few extra bits.
const uvDCDelta = -4

const (
	lamScale = 0.02 // Lagrangian multiplier relative to the squared AC step
	biasDC   = 0.5
	biasAC   = 0.42
)

type encMB struct {
	ymode, uvmode uint8
	bmodes        [16]uint8
	lv            [25][16]int16 // levels in token order
	nonzero       bool          // the decoder will see a nonzero coefficient
	empty         bool          // no block has a token, so the macroblock can be skipped
}

type encoder struct {
	work
	opt        EncodeOptions
	src        *Source
	w, h       int
	mbw, mbh   int
	q          quantSet
	qs         [4]quantSet // per segment
	nseg       int
	seg        []uint8 // segment of every macroblock
	q0         int     // frame quantizer index; segment deltas are relative to it
	mbs        []encMB
	aboveModes [][4]uint8
	leftModes  [4]uint8

	// Token statistics are counted as each macroblock is finished: tokAbove
	// (shared; the wavefront order makes each column's entry final before the
	// row below reads it) and tokLeft give the contexts, tokStats is this
	// worker's tally. Empty macroblocks are counted as skipped, which is what
	// the frame does whenever any macroblock is empty.
	tokAbove [][9]uint8
	tokLeft  [9]uint8
	tokStats *[1056][2]uint32
	tokSink  tokSink
	tokRows  [][]uint16 // recorded token decisions of every macroblock row
	rowGuess int        // length of this worker's last row record, to size the next
}

// Encode compresses src as one key frame and returns the VP8 chunk payload.
func Encode(src *Source, opt EncodeOptions) ([]byte, error) {
	_, data, err := encodeFrame(src, opt)
	return data, err
}

func encodeFrame(src *Source, opt EncodeOptions) (*encoder, []byte, error) {
	if opt.Effort < 0 {
		opt.Effort = 0
	}
	if opt.Effort > 6 {
		opt.Effort = 6
	}
	e := &encoder{opt: opt, src: src, w: src.Width, h: src.Height}
	e.mbw, e.mbh = (e.w+15)>>4, (e.h+15)>>4
	base := qualityToIndex(opt.Quality)
	e.q = newQuantSet(base)
	e.work.mbw = e.mbw
	e.f = &Frame{Width: e.w, Height: e.h, YStride: e.mbw * 16, UVStride: e.mbw * 8}
	e.f.Y = make([]byte, e.f.YStride*e.mbh*16)
	e.f.U = make([]byte, e.f.UVStride*e.mbh*8)
	e.f.V = make([]byte, e.f.UVStride*e.mbh*8)
	e.mbs = make([]encMB, e.mbw*e.mbh)
	e.q0 = base
	e.assignSegments(base)
	e.aboveModes = make([][4]uint8, e.mbw)
	for i := range e.aboveModes {
		e.aboveModes[i] = [4]uint8{bDC, bDC, bDC, bDC}
	}
	// Macroblocks are encoded in a wavefront: each needs its left, upper and
	// upper-right neighbours reconstructed, and nothing else. Every worker
	// goroutine encodes whole rows with its own copy of the scratch state, so
	// the bytes are those of raster order.
	nw := wavefrontWorkers(e.opt.Workers, e.mbw, e.mbh)
	e.tokAbove = make([][9]uint8, e.mbw)
	e.tokRows = make([][]uint16, e.mbh)
	clones := make([]*encoder, nw)
	for i := range clones {
		c := *e
		c.tokStats = new([1056][2]uint32)
		c.tokSink = tokSink{stats: c.tokStats}
		clones[i] = &c
	}
	wavefront(e.opt.Workers, e.mbw, e.mbh, func(mx, my int) {
		c := clones[my%nw]
		if mx == 0 {
			c.leftModes = [4]uint8{bDC, bDC, bDC, bDC}
		}
		c.q = c.qs[c.seg[my*c.mbw+mx]]
		c.encodeMB(mx, my)
		if mx == 0 {
			c.tokLeft = [9]uint8{}
			c.tokSink.rec = make([]uint16, 0, c.rowGuess+c.rowGuess/8+64)
		}
		emitMBTokens(&c.tokSink, &defaultCoeffProbs, &c.mbs[my*c.mbw+mx], &c.tokAbove[mx], &c.tokLeft, true)
		if mx == c.mbw-1 {
			e.tokRows[my] = c.tokSink.rec
			c.rowGuess = len(c.tokSink.rec)
			c.tokSink.rec = nil
		}
	})
	e.tokStats = new([1056][2]uint32)
	for _, c := range clones {
		for i := range c.tokStats {
			e.tokStats[i][0] += c.tokStats[i][0]
			e.tokStats[i][1] += c.tokStats[i][1]
		}
	}
	level, simple := e.chooseFilter()
	data, err := e.write(level, simple)
	return e, data, err
}
