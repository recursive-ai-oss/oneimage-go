package oneimage

import (
	"context"
	"fmt"
	"image"
	"math"
)

// Filters work on a float32 plane of premultiplied colour (in linear light
// when asked), the form resizing uses, and write the result back through the
// same packing. An image without alpha has no alpha channel in the plane, so
// a constant edge (transparent black) darkens it.

type filtPlane struct {
	w, h int
	spec resizeSpec
	pix  []float32
}

func (pl *filtPlane) row(y int) []float32 {
	n := pl.w * pl.spec.nc
	return pl.pix[y*n : (y+1)*n : (y+1)*n]
}

func newFiltPlane(w, h int, spec resizeSpec) *filtPlane {
	return &filtPlane{w: w, h: h, spec: spec, pix: make([]float32, w*h*spec.nc)}
}

// filtLoad unpacks p into a plane; back packs a plane (of the same shape)
// into a pixmap in p's format.
func filtLoad(ctx context.Context, par int, p *Pixmap, linear bool) (pl *filtPlane, back func(*filtPlane) (*Pixmap, error), err error) {
	resizeInitLUTs()
	q, converted, err := resizeStraight(p)
	if err != nil {
		return nil, nil, err
	}
	spec := newResizeSpec(q.Format, linear)
	w, h := q.Rect.Dx(), q.Rect.Dy()
	pl = newFiltPlane(w, h, spec)
	opRows(ctx, h, resizeWorkers(par, h, int64(w)*int64(h)*4), func(lo, hi int) {
		for y := lo; y < hi; y++ {
			resizeUnpackRow(q, y+q.Rect.Min.Y, spec, pl.row(y))
		}
	})
	back = func(r *filtPlane) (*Pixmap, error) {
		out := NewPixmap(image.Rect(0, 0, w, h), q.Format)
		opRows(ctx, h, resizeWorkers(par, h, int64(w)*int64(h)*4), func(lo, hi int) {
			for y := lo; y < hi; y++ {
				resizePackRow(out, y, r.row(y), spec)
			}
		})
		if converted {
			return out.Convert(p.Format)
		}
		return out, nil
	}
	return pl, back, nil
}

// filtIndex maps a coordinate outside 0..n-1 by the edge mode; -1 means
// transparent (the constant edge).
func filtIndex(i, n int, e Edge) int {
	if i >= 0 && i < n {
		return i
	}
	switch e {
	case EdgeClamp:
		if i < 0 {
			return 0
		}
		return n - 1
	case EdgeMirror:
		m := i % (2 * n)
		if m < 0 {
			m += 2 * n
		}
		if m >= n {
			m = 2*n - 1 - m
		}
		return m
	case EdgeWrap:
		m := i % n
		if m < 0 {
			m += n
		}
		return m
	}
	return -1
}

func filtCheckEdge(e Edge) error {
	if e == EdgeWrap {
		return toneBad("filters do not support the wrap edge mode")
	}
	return nil
}

// filtTable is a separable pass: output i is the sum of weights over the
// source samples start[i]..start[i]+len-1, with the taps that fall outside
// the image folded back by the edge mode (or dropped for the constant edge).
type filtTable struct {
	start []int32
	off   []int32 // index into w of output i's first weight
	w     []float32
}

const filtMaxTable = 1 << 26

// filtBuildTable builds the pass for an axis of n samples and a kernel of
// 2r+1 weights.
func filtBuildTable(n int, k []float64, e Edge) (*filtTable, error) {
	r := len(k) / 2
	span := min(2*r+1, n)
	if int64(n)*int64(span) > filtMaxTable {
		return nil, fmt.Errorf("%w: the filter is too wide for this image", ErrLimit)
	}
	t := &filtTable{start: make([]int32, n), off: make([]int32, n), w: make([]float32, 0, n*span)}
	acc := make([]float64, n)
	for i := 0; i < n; i++ {
		lo, hi := n, -1
		for j := -r; j <= r; j++ {
			s := filtIndex(i+j, n, e)
			if s < 0 {
				continue
			}
			acc[s] += k[j+r]
			lo, hi = min(lo, s), max(hi, s)
		}
		t.start[i], t.off[i] = int32(max(lo, 0)), int32(len(t.w))
		for s := lo; s <= hi; s++ {
			t.w = append(t.w, float32(acc[s]))
			acc[s] = 0
		}
	}
	return t, nil
}

func (t *filtTable) taps(i int) (start int, w []float32) {
	end := len(t.w)
	if i+1 < len(t.off) {
		end = int(t.off[i+1])
	}
	return int(t.start[i]), t.w[t.off[i]:end]
}

// filtGaussKernel is the normalised Gaussian of standard deviation sigma over
// ±ceil(3 sigma) (at least 1).
func filtGaussKernel(sigma float64) []float64 {
	r := max(1, int(math.Ceil(3*sigma)))
	k := make([]float64, 2*r+1)
	var sum float64
	for i := range k {
		d := float64(i - r)
		k[i] = math.Exp(-d * d / (2 * sigma * sigma))
		sum += k[i]
	}
	for i := range k {
		k[i] /= sum
	}
	return k
}

// filtPassX applies a horizontal pass.
func filtPassX(ctx context.Context, par int, src *filtPlane, t *filtTable) *filtPlane {
	dst := newFiltPlane(src.w, src.h, src.spec)
	nc := src.spec.nc
	opRows(ctx, src.h, resizeWorkers(par, src.h, int64(src.w)*int64(src.h)*int64(len(t.w))/int64(max(src.w, 1))), func(lo, hi int) {
		y := lo
		if nc == 4 {
			// Two rows share each tap table, giving the CPU eight independent
			// sums to work on; every sum still runs in tap order.
			for ; y+2 <= hi; y += 2 {
				s, d := src.row(y), dst.row(y)
				s2, d2 := src.row(y+1), dst.row(y+1)
				for x := 0; x < src.w; x++ {
					st, w := t.taps(x)
					var a0, a1, a2, a3, b0, b1, b2, b3 float32
					q := s[st*4 : (st+len(w))*4]
					q2 := s2[st*4 : (st+len(w))*4]
					for k, wk := range w {
						a0 += wk * q[k*4]
						a1 += wk * q[k*4+1]
						a2 += wk * q[k*4+2]
						a3 += wk * q[k*4+3]
						b0 += wk * q2[k*4]
						b1 += wk * q2[k*4+1]
						b2 += wk * q2[k*4+2]
						b3 += wk * q2[k*4+3]
					}
					o, o2 := d[x*4:x*4+4], d2[x*4:x*4+4]
					o[0], o[1], o[2], o[3] = a0, a1, a2, a3
					o2[0], o2[1], o2[2], o2[3] = b0, b1, b2, b3
				}
			}
		}
		for ; y < hi; y++ {
			s, d := src.row(y), dst.row(y)
			for x := 0; x < src.w; x++ {
				st, w := t.taps(x)
				o := d[x*nc : x*nc+nc]
				switch nc {
				case 4:
					var a0, a1, a2, a3 float32
					q := s[st*4 : (st+len(w))*4]
					for k, wk := range w {
						a0 += wk * q[k*4]
						a1 += wk * q[k*4+1]
						a2 += wk * q[k*4+2]
						a3 += wk * q[k*4+3]
					}
					o[0], o[1], o[2], o[3] = a0, a1, a2, a3
				case 3:
					var a0, a1, a2 float32
					q := s[st*3 : (st+len(w))*3]
					for k, wk := range w {
						a0 += wk * q[k*3]
						a1 += wk * q[k*3+1]
						a2 += wk * q[k*3+2]
					}
					o[0], o[1], o[2] = a0, a1, a2
				default:
					for c := 0; c < nc; c++ {
						var a float32
						for k, wk := range w {
							a += wk * s[(st+k)*nc+c]
						}
						o[c] = a
					}
				}
			}
		}
	})
	return dst
}

// filtPassY applies a vertical pass.
func filtPassY(ctx context.Context, par int, src *filtPlane, t *filtTable) *filtPlane {
	dst := newFiltPlane(src.w, src.h, src.spec)
	opRows(ctx, src.h, resizeWorkers(par, src.h, int64(src.w)*int64(src.h)*int64(len(t.w))/int64(max(src.h, 1))), func(lo, hi int) {
		for y := lo; y < hi; y++ {
			st, w := t.taps(y)
			d := dst.row(y)
			// Four source rows per sweep over d keep the same left-to-right
			// sum for every sample while loading and storing d a quarter as often.
			k := 0
			for ; k+4 <= len(w); k += 4 {
				w0, w1, w2, w3 := w[k], w[k+1], w[k+2], w[k+3]
				s0, s1, s2, s3 := src.row(st + k)[:len(d)], src.row(st + k + 1)[:len(d)], src.row(st + k + 2)[:len(d)], src.row(st + k + 3)[:len(d)]
				for i := range d {
					a := d[i]
					a += w0 * s0[i]
					a += w1 * s1[i]
					a += w2 * s2[i]
					a += w3 * s3[i]
					d[i] = a
				}
			}
			for ; k < len(w); k++ {
				s := src.row(st + k)
				s = s[:len(d)]
				wk := w[k]
				for i := range d {
					d[i] += wk * s[i]
				}
			}
		}
	})
	return dst
}

// filtSeparable runs kx along x then ky along y; a nil kernel skips its axis.
func filtSeparable(ctx context.Context, par int, pl *filtPlane, kx, ky []float64, e Edge) (*filtPlane, error) {
	if kx != nil {
		t, err := filtBuildTable(pl.w, kx, e)
		if err != nil {
			return nil, err
		}
		pl = filtPassX(ctx, par, pl, t)
	}
	if ky != nil {
		t, err := filtBuildTable(pl.h, ky, e)
		if err != nil {
			return nil, err
		}
		pl = filtPassY(ctx, par, pl, t)
	}
	return pl, nil
}

// filtCorrelate applies the kernel (rows of odd length, odd row count, not
// flipped) to every channel of the plane; the result is not clamped.
func filtCorrelate(ctx context.Context, par int, pl *filtPlane, kern [][]float64, e Edge) *filtPlane {
	kh, kw := len(kern), len(kern[0])
	cy, cx := kh/2, kw/2
	nc := pl.spec.nc
	dst := newFiltPlane(pl.w, pl.h, pl.spec)
	xi := make([]int, pl.w+2*cx)
	for i := range xi {
		xi[i] = filtIndex(i-cx, pl.w, e)
	}
	opRows(ctx, pl.h, resizeWorkers(par, pl.h, int64(pl.w)*int64(pl.h)*int64(kh*kw)), func(lo, hi int) {
		acc := make([]float32, nc)
		for y := lo; y < hi; y++ {
			d := dst.row(y)
			for x := 0; x < pl.w; x++ {
				for c := range acc {
					acc[c] = 0
				}
				for j := 0; j < kh; j++ {
					sy := filtIndex(y+j-cy, pl.h, e)
					if sy < 0 {
						continue
					}
					s := pl.row(sy)
					for i := 0; i < kw; i++ {
						w := float32(kern[j][i])
						if w == 0 {
							continue
						}
						sx := xi[x+i]
						if sx < 0 {
							continue
						}
						for c := 0; c < nc; c++ {
							acc[c] += w * s[sx*nc+c]
						}
					}
				}
				copy(d[x*nc:x*nc+nc], acc)
			}
		}
	})
	return dst
}
