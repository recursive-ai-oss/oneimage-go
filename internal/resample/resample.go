// Package resample builds the weight tables that separable resampling uses.
//
// A table says, for every output sample of one axis, which input samples
// contribute and with what weight. Positions use pixel centres: output sample
// o covers the input interval [o*s, (o+1)*s) with s = in/out, and a kernel
// widens by s when shrinking so every input sample is seen. Taps that fall
// beyond either edge are folded onto the edge sample (edge replication) and
// each row of weights sums to one.
package resample

import "math"

// Filter names a reconstruction kernel.
type Filter uint8

// The kernels. Bilinear is the triangle filter; Box averages the covered
// interval exactly; Nearest picks the sample whose cell holds the centre.
const (
	Nearest Filter = iota + 1
	Box
	Bilinear
	CatmullRom
	Mitchell
	Lanczos2
	Lanczos3
	Lanczos5
	Lanczos8
	Hermite
	Robidoux
	RobidouxSharp
	Spline
	Welch
)

// Constants of the Robidoux cubics (Keys family, B and C as published by
// Nicolas Robidoux).
var (
	robidouxB      = 12 / (19 + 9*math.Sqrt2)
	robidouxC      = 113 / (58 + 216*math.Sqrt2)
	robidouxSharpB = 6 / (13 + 7*math.Sqrt2)
	robidouxSharpC = 7 / (2 + 12*math.Sqrt2)
)

// Support returns the radius of the kernel in input samples at scale 1.
func Support(f Filter) float64 {
	switch f {
	case Nearest:
		return 0
	case Box:
		return 0.5
	case Bilinear, Hermite:
		return 1
	case CatmullRom, Mitchell, Robidoux, RobidouxSharp, Spline, Lanczos2:
		return 2
	case Lanczos3, Welch:
		return 3
	case Lanczos5:
		return 5
	case Lanczos8:
		return 8
	}
	return 2
}

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	px := math.Pi * x
	return math.Sin(px) / px
}

// cubic is the Mitchell-Netravali family with parameters b and c.
func cubic(b, c, x float64) float64 {
	x = math.Abs(x)
	switch {
	case x < 1:
		return ((12-9*b-6*c)*x*x*x + (-18+12*b+6*c)*x*x + (6 - 2*b)) / 6
	case x < 2:
		return ((-b-6*c)*x*x*x + (6*b+30*c)*x*x + (-12*b-48*c)*x + (8*b + 24*c)) / 6
	}
	return 0
}

// Kernel evaluates the kernel of f at distance x (in input samples at scale
// 1). It is zero beyond Support(f).
func Kernel(f Filter, x float64) float64 {
	ax := math.Abs(x)
	switch f {
	case Bilinear:
		if ax < 1 {
			return 1 - ax
		}
		return 0
	case Hermite:
		if ax < 1 {
			return 2*ax*ax*ax - 3*ax*ax + 1
		}
		return 0
	case CatmullRom:
		return cubic(0, 0.5, x)
	case Mitchell:
		return cubic(1.0/3, 1.0/3, x)
	case Robidoux:
		return cubic(robidouxB, robidouxC, x)
	case RobidouxSharp:
		return cubic(robidouxSharpB, robidouxSharpC, x)
	case Spline:
		return cubic(1, 0, x)
	case Lanczos2:
		return lanczos(2, ax)
	case Lanczos3:
		return lanczos(3, ax)
	case Lanczos5:
		return lanczos(5, ax)
	case Lanczos8:
		return lanczos(8, ax)
	case Welch:
		if ax < 3 {
			return sinc(ax) * (1 - (ax/3)*(ax/3))
		}
		return 0
	case Box:
		if ax < 0.5 {
			return 1
		}
		return 0
	}
	return 0
}

func lanczos(n, ax float64) float64 {
	if ax >= n {
		return 0
	}
	return sinc(ax) * sinc(ax/n)
}

// Table holds the weights of one axis: output sample o reads Count[o] input
// samples starting at Start[o], with weights W[Off[o] : Off[o]+Count[o]].
type Table struct {
	Start, Count, Off []int32
	W                 []float32
	// MaxCount is the largest Count.
	MaxCount int
}

// Identity returns the table that copies n samples.
func Identity(n int) *Table {
	t := &Table{Start: make([]int32, n), Count: make([]int32, n), Off: make([]int32, n), W: make([]float32, n), MaxCount: 1}
	for i := range t.Start {
		t.Start[i], t.Count[i], t.Off[i], t.W[i] = int32(i), 1, int32(i), 1
	}
	return t
}

// New builds the table that resamples nIn samples to nOut with filter f.
// Both must be positive; the caller bounds them.
func New(nIn, nOut int, f Filter) *Table { return NewSpan(nIn, float64(nIn), nOut, f) }

// NewSpan is New for input samples that together cover span units rather
// than nIn: the last sample of a box-reduced row can be a partial block, so
// the span is a little less than the sample count and the scale stays true to
// the source geometry. Taps beyond the last sample fold onto it.
func NewSpan(nIn int, span float64, nOut int, f Filter) *Table {
	scale := span / float64(nOut)
	t := &Table{Start: make([]int32, nOut), Count: make([]int32, nOut), Off: make([]int32, nOut)}
	switch f {
	case Nearest:
		t.W = make([]float32, nOut)
		t.MaxCount = 1
		for o := 0; o < nOut; o++ {
			j := int(math.Floor((float64(o) + 0.5) * scale))
			if j > nIn-1 {
				j = nIn - 1
			}
			t.Start[o], t.Count[o], t.Off[o], t.W[o] = int32(j), 1, int32(o), 1
		}
		return t
	case Box:
		newBox(t, nIn, nOut, scale)
		return t
	}
	fs := math.Max(scale, 1)
	radius := Support(f) * fs
	taps := int(math.Ceil(radius*2)) + 2
	raw := make([]float64, taps)
	fold := make([]float64, taps)
	for o := 0; o < nOut; o++ {
		c := (float64(o) + 0.5) * scale
		j0 := int(math.Floor(c - radius))
		var sum float64
		for k := range raw {
			d := float64(j0+k) + 0.5 - c
			w := 0.0
			if math.Abs(d) < radius {
				w = Kernel(f, d/fs)
			}
			raw[k] = w
			sum += w
		}
		if sum == 0 || math.IsNaN(sum) {
			j := clampInt(int(math.Floor(c)), 0, nIn-1)
			t.add(o, j, []float64{1})
			continue
		}
		lo := clampInt(j0, 0, nIn-1)
		hi := clampInt(j0+taps-1, 0, nIn-1)
		n := hi - lo + 1
		for k := 0; k < n; k++ {
			fold[k] = 0
		}
		for k, w := range raw {
			fold[clampInt(j0+k, 0, nIn-1)-lo] += w / sum
		}
		t.add(o, lo, fold[:n])
	}
	return t
}

func newBox(t *Table, nIn, nOut int, scale float64) {
	taps := int(math.Ceil(scale)) + 1
	ws := make([]float64, 0, taps)
	for o := 0; o < nOut; o++ {
		lo, hi := float64(o)*scale, float64(o+1)*scale
		j0 := int(math.Floor(lo + 1e-12))
		ws = ws[:0]
		var sum float64
		for k := 0; k < taps; k++ {
			j := float64(j0 + k)
			ov := math.Min(hi, j+1) - math.Max(lo, j)
			if ov < 0 {
				ov = 0
			}
			ws = append(ws, ov)
			sum += ov
		}
		// Taps past the last input sample fold onto it.
		start := clampInt(j0, 0, nIn-1)
		end := clampInt(j0+taps-1, 0, nIn-1)
		fold := make([]float64, end-start+1)
		for k, w := range ws {
			fold[clampInt(j0+k, 0, nIn-1)-start] += w / sum
		}
		t.add(o, start, fold)
	}
}

func (t *Table) add(o, start int, w []float64) {
	t.Start[o] = int32(start)
	t.Count[o] = int32(len(w))
	t.Off[o] = int32(len(t.W))
	for _, v := range w {
		t.W = append(t.W, float32(v))
	}
	if len(w) > t.MaxCount {
		t.MaxCount = len(w)
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
