package oneimage

import (
	"fmt"
	"math"
)

// Histogram is the count of samples per bin for each channel of an image.
type Histogram struct {
	// Bins is the number of bins per channel.
	Bins int
	// PixelCount is the number of pixels counted (all of them, or the ones
	// with alpha above 0 under [SkipTransparent]).
	PixelCount int
	// Channels holds one slice of Bins counts per channel: red, green, blue
	// (or the single gray channel), then alpha when the image has it.
	Channels [][]uint64
}

// ChannelStats summarises one channel, in sample units (0..255 at 8 bits,
// 0..65535 at 16).
type ChannelStats struct {
	// Count is the number of samples counted.
	Count int
	// Min is the smallest sample.
	Min float64
	// Max is the largest sample.
	Max float64
	// Mean and StdDev are the average and the population standard deviation.
	Mean, StdDev float64
}

// Statistics is the per-channel summary of an image.
type Statistics struct {
	// PixelCount is the number of pixels counted.
	PixelCount int
	// FullScale is the largest sample value: 255, or 65535 for 16-bit and
	// float images.
	FullScale float64
	// Channels is ordered like [Histogram.Channels].
	Channels []ChannelStats
}

// AnalysisOption adjusts [Image.Histogram] and [Image.Statistics].
type AnalysisOption func(*analysisConfig)

type analysisConfig struct {
	skip  bool
	frame int
}

// SkipTransparent leaves out pixels whose alpha is 0 (images without alpha
// are unaffected).
func SkipTransparent() AnalysisOption { return func(c *analysisConfig) { c.skip = true } }

// OfFrame analyses frame n instead of the first.
func OfFrame(n int) AnalysisOption { return func(c *analysisConfig) { c.frame = n } }

// analysisSamples returns the integer samples of one frame as straight
// values: the channel planes, the depth's full scale, and which pixels count.
func (m *Image) analysisSamples(opts []AnalysisOption) (planes [][]uint32, keep []bool, full uint32, err error) {
	var c analysisConfig
	for _, o := range opts {
		o(&c)
	}
	if m == nil || c.frame < 0 || c.frame >= len(m.Frames) {
		return nil, nil, 0, fmt.Errorf("%w: no such frame", ErrOperation)
	}
	src := FromImage(m.Frames[c.frame].Image)
	if src == nil {
		return nil, nil, 0, fmt.Errorf("%w: frame has no pixels", ErrOperation)
	}
	w, _, err := toneWorking(src)
	if err != nil {
		return nil, nil, 0, err
	}
	f := w.Format
	full = 255
	if f.Sample != Uint8 {
		full = 65535
	}
	nc := f.Channels()
	pw, ph := w.Rect.Dx(), w.Rect.Dy()
	planes = make([][]uint32, nc)
	for i := range planes {
		planes[i] = make([]uint32, pw*ph)
	}
	for y := 0; y < ph; y++ {
		for x := 0; x < pw; x++ {
			o := y*w.Stride + x*nc
			for ch := 0; ch < nc; ch++ {
				var v uint32
				switch f.Sample {
				case Uint8:
					v = uint32(w.Pix8[o+ch])
				case Uint16:
					v = uint32(w.Pix16[o+ch])
				default:
					v = uint32(toneClamp(float64(w.PixF[o+ch]))*65535 + 0.5)
				}
				planes[ch][y*pw+x] = v
			}
		}
	}
	if c.skip && f.HasAlpha() {
		keep = make([]bool, pw*ph)
		for i, a := range planes[nc-1] {
			keep[i] = a != 0
		}
	}
	return planes, keep, full, nil
}

// Histogram counts the samples of a frame in bins equal-width bins per
// channel (1 to 65536); a sample v of a depth with full scale F falls in bin
// v·bins/(F+1) (rounded down). Colour is the straight value.
func (m *Image) Histogram(bins int, opts ...AnalysisOption) (*Histogram, error) {
	if bins < 1 || bins > 65536 {
		return nil, fmt.Errorf("%w: bins must lie in 1..65536", ErrOperation)
	}
	planes, keep, full, err := m.analysisSamples(opts)
	if err != nil {
		return nil, err
	}
	h := &Histogram{Bins: bins, Channels: make([][]uint64, len(planes))}
	scale := uint64(full) + 1
	n := 0
	for i := range planes[0] {
		if keep == nil || keep[i] {
			n++
		}
	}
	h.PixelCount = n
	for c, pl := range planes {
		counts := make([]uint64, bins)
		for i, v := range pl {
			if keep == nil || keep[i] {
				counts[uint64(v)*uint64(bins)/scale]++
			}
		}
		h.Channels[c] = counts
	}
	return h, nil
}

// Statistics computes count, minimum, maximum, mean and standard deviation of
// every channel of a frame (colour as the straight value). Sums are exact
// integers, so the result does not depend on how the work is split. A channel
// with no counted pixels reports zeros.
func (m *Image) Statistics(opts ...AnalysisOption) (*Statistics, error) {
	planes, keep, full, err := m.analysisSamples(opts)
	if err != nil {
		return nil, err
	}
	s := &Statistics{FullScale: float64(full), Channels: make([]ChannelStats, len(planes))}
	for c, pl := range planes {
		var n, sum uint64
		lo, hi := uint32(math.MaxUint32), uint32(0)
		for i, v := range pl {
			if keep != nil && !keep[i] {
				continue
			}
			n++
			sum += uint64(v)
			lo, hi = min(lo, v), max(hi, v)
		}
		cs := ChannelStats{Count: int(n)}
		if n > 0 {
			mean := float64(sum) / float64(n)
			var ss float64
			for i, v := range pl {
				if keep != nil && !keep[i] {
					continue
				}
				d := float64(v) - mean
				ss += d * d
			}
			cs.Min, cs.Max, cs.Mean, cs.StdDev = float64(lo), float64(hi), mean, math.Sqrt(ss/float64(n))
		}
		s.Channels[c] = cs
		s.PixelCount = int(n)
	}
	return s, nil
}
