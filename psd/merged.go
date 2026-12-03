package psd

import (
	"encoding/binary"
	"math"
	"runtime"
	"sync"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/par"
)

// samples is the decoded content of one raster: its colour channels (as
// planes of big-endian samples), an optional transparency plane, and what is
// needed to read them.
type samples struct {
	mode    ColorMode
	depth   int // 1, 8, 16 or 32
	w, h    int
	ch      [][]byte
	alpha   []byte
	palette []byte
	profile *oneimage.Profile // the CMYK profile, nil for the generic one
}

// baseChannels is how many colour channels a mode has.
func baseChannels(m ColorMode) int {
	switch m {
	case ModeRGB, ModeLab:
		return 3
	case ModeCMYK:
		return 4
	}
	return 1
}

// sampleDepth is the depth of the pixels the reader produces: 8, 16 or 32.
func sampleDepth(depth int) int {
	if depth == 1 {
		return 8
	}
	return depth
}

func f32at(p []byte, i int) float32 { return math.Float32frombits(binary.BigEndian.Uint32(p[i*4:])) }

func clamp01(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// expandBitmap turns a 1-bit plane (1 is black) into an 8-bit gray plane.
func expandBitmap(plane []byte, w, h int) []byte {
	rb := (w + 7) / 8
	out := make([]byte, w*h)
	for y := 0; y < h; y++ {
		row := plane[y*rb : (y+1)*rb]
		o := out[y*w : (y+1)*w]
		for x := range o {
			if (row[x>>3]>>(7-uint(x&7)))&1 == 0 {
				o[x] = 255
			}
		}
	}
	return out
}

// toRGB brings every mode to gray or RGB planes with the same depth class:
// it returns channel planes (1 gray or 3 RGB) and the sample depth (8, 16,
// 32), converting indexed, CMYK and Lab on the way.
func (s *samples) toRGB() (planes [][]byte, depth int, err error) {
	n := s.w * s.h
	depth = sampleDepth(s.depth)
	switch s.mode {
	case ModeBitmap:
		return [][]byte{expandBitmap(s.ch[0], s.w, s.h)}, 8, nil
	case ModeIndexed:
		if len(s.palette) != 768 {
			return nil, 0, fmtErr("an indexed document needs a 768-byte palette")
		}
		if depth != 8 {
			return nil, 0, unsupportedErr("indexed colour at more than 8 bits")
		}
		out := [3][]byte{make([]byte, n), make([]byte, n), make([]byte, n)}
		for i, v := range s.ch[0] {
			out[0][i], out[1][i], out[2][i] = s.palette[v], s.palette[256+int(v)], s.palette[512+int(v)]
		}
		return out[:], 8, nil
	case ModeCMYK:
		return s.cmykToRGB()
	case ModeLab:
		return s.labToRGB()
	}
	return s.ch, depth, nil
}

func (s *samples) cmykToRGB() ([][]byte, int, error) {
	n := s.w * s.h
	d := sampleDepth(s.depth)
	var pm *oneimage.Pixmap
	r := image16rect(s.w, s.h)
	if d == 8 {
		pm = oneimage.NewPixmap(r, oneimage.CMYK8)
		for c := 0; c < 4; c++ {
			for i := 0; i < n; i++ {
				pm.Pix8[i*4+c] = ^s.ch[c][i] // stored inverted: 255 is no ink
			}
		}
	} else {
		pm = oneimage.NewPixmap(r, oneimage.CMYK16)
		for c := 0; c < 4; c++ {
			for i := 0; i < n; i++ {
				var v uint16
				if d == 16 {
					v = binary.BigEndian.Uint16(s.ch[c][i*2:])
				} else {
					v = uint16(clamp01(f32at(s.ch[c], i))*65535 + 0.5)
				}
				pm.Pix16[i*4+c] = ^v
			}
		}
		d = 16
	}
	src := s.profile
	if src == nil {
		src = oneimage.GenericCMYK()
	}
	rgb, err := pm.ConvertColor(src, oneimage.SRGB())
	if err != nil {
		return nil, 0, err
	}
	// CMYK documents deliver 8-bit RGB whatever their depth.
	out := [3][]byte{make([]byte, n), make([]byte, n), make([]byte, n)}
	for c := 0; c < 3; c++ {
		if d == 8 {
			for i := 0; i < n; i++ {
				out[c][i] = rgb.Pix8[i*3+c]
			}
		} else {
			for i := 0; i < n; i++ {
				out[c][i] = uint8((uint32(rgb.Pix16[i*3+c])*255 + 32767) / 65535)
			}
		}
	}
	return out[:], 8, nil
}

func (s *samples) labToRGB() ([][]byte, int, error) {
	n := s.w * s.h
	d := sampleDepth(s.depth)
	pm := oneimage.NewPixmap(image16rect(s.w, s.h), oneimage.LabF32)
	for i := 0; i < n; i++ {
		var l, a, b float32
		switch d {
		case 8:
			l, a, b = float32(s.ch[0][i])*100/255, float32(s.ch[1][i])-128, float32(s.ch[2][i])-128
		case 16:
			l = float32(binary.BigEndian.Uint16(s.ch[0][i*2:])) * 100 / 65535
			a = (float32(binary.BigEndian.Uint16(s.ch[1][i*2:])) - 32768) / 256
			b = (float32(binary.BigEndian.Uint16(s.ch[2][i*2:])) - 32768) / 256
		default:
			l, a, b = f32at(s.ch[0], i), f32at(s.ch[1], i), f32at(s.ch[2], i)
		}
		pm.PixF[i*3], pm.PixF[i*3+1], pm.PixF[i*3+2] = l, a, b
	}
	rgb, err := pm.ConvertColor(oneimage.LabD50(), oneimage.SRGB())
	if err != nil {
		return nil, 0, err
	}
	if rgb.Format.Sample != oneimage.Float32 {
		if rgb, err = rgb.Convert(oneimage.RGBF32); err != nil {
			return nil, 0, err
		}
	}
	// A Lab document keeps its depth: 8 and 16 bits stay, floats stay floats.
	out := [3][]byte{make([]byte, n*d/8), make([]byte, n*d/8), make([]byte, n*d/8)}
	for c := 0; c < 3; c++ {
		for i := 0; i < n; i++ {
			v := clamp01(rgb.PixF[i*3+c])
			switch d {
			case 8:
				out[c][i] = uint8(v*255 + 0.5)
			case 16:
				binary.BigEndian.PutUint16(out[c][i*2:], uint16(v*65535+0.5))
			default:
				binary.BigEndian.PutUint32(out[c][i*4:], math.Float32bits(v))
			}
		}
	}
	return out[:], d, nil
}

// interleave packs planes (nil entries become fill) into one pixmap of k
// channels at the given sample depth. Row bands are packed on several
// goroutines; each writes only its own pixels.
func interleave(planes [][]byte, w, h, depth int, f oneimage.PixelFormat, fill []float32) *oneimage.Pixmap {
	pm := oneimage.NewPixmap(image16rect(w, h), f)
	k := len(planes)
	par.Rows(0, h, int64(w)*int64(h)*int64(k), func(lo, hi int) {
		i0, i1 := lo*w, hi*w
		switch depth {
		case 8:
			if k == 4 && planes[0] != nil && planes[1] != nil && planes[2] != nil && planes[3] != nil {
				// The usual RGBA case: one four-byte store per pixel.
				p0, p1, p2, p3 := planes[0][i0:i1], planes[1][i0:i1], planes[2][i0:i1], planes[3][i0:i1]
				dst := pm.Pix8[i0*4 : i1*4]
				for i := range p0 {
					*(*[4]byte)(dst[i*4:]) = [4]byte{p0[i], p1[i], p2[i], p3[i]}
				}
				break
			}
			if k == 3 && planes[0] != nil && planes[1] != nil && planes[2] != nil {
				p0, p1, p2 := planes[0][i0:i1], planes[1][i0:i1], planes[2][i0:i1]
				dst := pm.Pix8[i0*3 : i1*3]
				for i := range p0 {
					*(*[3]byte)(dst[i*3:]) = [3]byte{p0[i], p1[i], p2[i]}
				}
				break
			}
			for c, p := range planes {
				if p == nil {
					v := uint8(fill[c]*255 + 0.5)
					for i := i0; i < i1; i++ {
						pm.Pix8[i*k+c] = v
					}
					continue
				}
				p = p[i0:i1]
				dst := pm.Pix8[i0*k+c : i1*k]
				switch k {
				case 1:
					copy(pm.Pix8[i0:i1], p)
				case 2:
					for i, v := range p {
						dst[i*2] = v
					}
				case 3:
					for i, v := range p {
						dst[i*3] = v
					}
				default:
					for i, v := range p {
						dst[i*4] = v
					}
				}
			}
		case 16:
			for c, p := range planes {
				if p == nil {
					v := uint16(fill[c]*65535 + 0.5)
					for i := i0; i < i1; i++ {
						pm.Pix16[i*k+c] = v
					}
					continue
				}
				p = p[:w*h*2]
				for i := i0; i < i1; i++ {
					pm.Pix16[i*k+c] = binary.BigEndian.Uint16(p[i*2:])
				}
			}
		default:
			for c, p := range planes {
				if p == nil {
					for i := i0; i < i1; i++ {
						pm.PixF[i*k+c] = fill[c]
					}
					continue
				}
				p = p[:w*h*4]
				for i := i0; i < i1; i++ {
					pm.PixF[i*k+c] = f32at(p, i)
				}
			}
		}
	})
	return pm
}

// pixmap builds the raster. With rgba set the result is always NRGBA at the
// sample depth (the layer model's formats); otherwise it is the smallest
// gray or RGB format that holds the content. unmatte removes the white
// matte Photoshop blends a merged image's transparency with.
func (s *samples) pixmap(rgba, unmatte bool) (*oneimage.Pixmap, error) {
	planes, d, err := s.toRGB()
	if err != nil {
		return nil, err
	}
	gray := len(planes) == 1
	if d != sampleDepth(s.depth) && s.alpha != nil {
		s.alpha = convertDepth(s.alpha, sampleDepth(s.depth), d, s.w*s.h)
	}
	var alpha []byte
	hasAlpha := s.alpha != nil
	if hasAlpha {
		alpha = s.alpha
		if s.depth == 1 {
			return nil, unsupportedErr("transparency in a bitmap document")
		}
	}
	if gray && (rgba || d == 32) {
		planes = [][]byte{planes[0], planes[0], planes[0]}
		gray = false
	}
	if rgba && !hasAlpha {
		hasAlpha = true // opaque: filled below
	}
	all := append([][]byte(nil), planes...)
	if hasAlpha {
		all = append(all, alpha)
	}
	var f oneimage.PixelFormat
	switch {
	case gray && !hasAlpha:
		f = map[int]oneimage.PixelFormat{8: oneimage.Gray8, 16: oneimage.Gray16}[d]
	case gray:
		f = map[int]oneimage.PixelFormat{8: oneimage.GrayAlpha8, 16: oneimage.GrayAlpha16}[d]
	case !hasAlpha:
		f = map[int]oneimage.PixelFormat{8: oneimage.RGB8, 16: oneimage.RGB16, 32: oneimage.RGBF32}[d]
	default:
		f = map[int]oneimage.PixelFormat{8: oneimage.NRGBA8, 16: oneimage.NRGBA16, 32: oneimage.NRGBAF32}[d]
	}
	fill := []float32{0, 0, 0, 1}
	if len(all) <= 2 {
		fill = []float32{0, 1}
	}
	pm := interleave(all, s.w, s.h, d, f, fill)
	if alpha != nil && unmatte {
		unmatteWhite(pm, len(planes))
	}
	return pm, nil
}

// unmatteWhite turns colours blended with white into straight colours:
// (stored - white*(1-a)) / a, with colour 0 under zero alpha.
func unmatteWhite(pm *oneimage.Pixmap, colors int) {
	h := pm.Rect.Dy()
	par.Rows(0, h, int64(len(pm.Pix8)+len(pm.Pix16)), func(lo, hi int) {
		unmatteRows(pm, colors, lo, hi)
	})
}

// unmatteRows is unmatteWhite for rows lo to hi.
func unmatteRows(pm *oneimage.Pixmap, colors, lo, hi int) {
	k := pm.Format.Channels()
	w := pm.Rect.Dx()
	switch {
	case pm.Pix8 != nil:
		for i := lo * w * k; i+k <= min(len(pm.Pix8), hi*w*k); i += k {
			a := int(pm.Pix8[i+k-1])
			if a == 255 {
				continue
			}
			for c := 0; c < colors; c++ {
				if a == 0 {
					pm.Pix8[i+c] = 0
					continue
				}
				v := (float64(pm.Pix8[i+c]) - 255*(1-float64(a)/255)) / (float64(a) / 255)
				pm.Pix8[i+c] = uint8(max(0, min(255, int(v+0.5))))
			}
		}
	case pm.Pix16 != nil:
		for i := lo * w * k; i+k <= min(len(pm.Pix16), hi*w*k); i += k {
			a := float64(pm.Pix16[i+k-1]) / 65535
			if a == 1 {
				continue
			}
			for c := 0; c < colors; c++ {
				if a == 0 {
					pm.Pix16[i+c] = 0
					continue
				}
				v := (float64(pm.Pix16[i+c]) - 65535*(1-a)) / a
				pm.Pix16[i+c] = uint16(max(0, min(65535, int(v+0.5))))
			}
		}
	case pm.PixF != nil:
		for i := lo * w * k; i+k <= min(len(pm.PixF), hi*w*k); i += k {
			a := pm.PixF[i+k-1]
			if a >= 1 {
				continue
			}
			for c := 0; c < colors; c++ {
				if !(a > 0) {
					pm.PixF[i+c] = 0
					continue
				}
				pm.PixF[i+c] = (pm.PixF[i+c] - (1 - a)) / a
			}
		}
	}
}

// decodePlanes decodes several channels, in parallel (on at most par
// goroutines) when they are large.
func decodePlanes(par, n int, big bool, fn func(i int) ([]byte, error)) ([][]byte, error) {
	out := make([][]byte, n)
	errs := make([]error, n)
	par = parWorkers(par)
	if !big || n < 2 || par == 1 {
		for i := range out {
			if out[i], errs[i] = fn(i); errs[i] != nil {
				return nil, errs[i]
			}
		}
		return out, nil
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(par, n))
	if par > 0 {
		sem = make(chan struct{}, par)
	}
	for i := range out {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			out[i], errs[i] = fn(i)
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}
	return out, nil
}

// convertDepth rescales a plane of 8, 16 or 32-bit samples to another depth.
func convertDepth(p []byte, from, to, n int) []byte {
	out := make([]byte, n*to/8)
	for i := 0; i < n; i++ {
		var v float64
		switch from {
		case 8:
			v = float64(p[i]) / 255
		case 16:
			v = float64(binary.BigEndian.Uint16(p[i*2:])) / 65535
		default:
			v = float64(clamp01(f32at(p, i)))
		}
		switch to {
		case 8:
			out[i] = uint8(v*255 + 0.5)
		case 16:
			binary.BigEndian.PutUint16(out[i*2:], uint16(v*65535+0.5))
		default:
			binary.BigEndian.PutUint32(out[i*4:], math.Float32bits(float32(v)))
		}
	}
	return out
}

// parWorkers turns a per-call cap into a goroutine count: positive values are
// used as given, 0 is the process-wide setting and a negative value is
// runtime.GOMAXPROCS.
func parWorkers(n int) int {
	switch {
	case n > 0:
		return n
	case n < 0:
		return runtime.GOMAXPROCS(0)
	}
	return oneimage.Parallelism()
}
