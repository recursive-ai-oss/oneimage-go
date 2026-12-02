package jpx

// Inverse discrete wavelet transforms (T.800 Annex F): the reversible 5-3
// filter on int32 and the irreversible 9-7 filter on float32.

const (
	dwtAlpha = -1.586134342059924
	dwtBeta  = -0.052980118572961
	dwtGamma = 0.882911075530934
	dwtDelta = 0.443506852043971
	dwtK     = 1.230174104914001
)

// mirror reflects index i into [0, n) about the end samples (F.3.7).
func mirror(i, n int) int {
	if i < 0 {
		return -i
	}
	if i >= n {
		return 2*(n-1) - i
	}
	return i
}

// resLevel describes the size of resolution r and of the one below it.
type resLevel struct {
	w, h   int // size of this resolution
	lw, lh int // size of the next lower resolution (the LL part)
	px, py int // parity of the first coordinate (x0&1, y0&1)
}

// idwt53 undoes the decomposition in buf (row stride stride) level by level
// from the lowest resolution up to the last entry of levels.
func idwt53(buf []int32, stride int, levels []resLevel, tmp *dwtScratch) {
	for _, lv := range levels {
		if lv.w == 0 || lv.h == 0 {
			continue
		}
		row := tmp.i32(lv.w)
		for y := 0; y < lv.h; y++ {
			r := buf[y*stride : y*stride+lv.w]
			interleave(row, r, lv.lw, lv.px)
			lift53(row, lv.px)
			copy(r, row)
		}
		// Vertical: gather rows in interleaved order, lift whole rows.
		work := tmp.i32w(lv.w * lv.h)
		for j := 0; j < lv.h; j++ {
			src := vertSource(j, lv.lh, lv.py)
			copy(work[j*lv.w:(j+1)*lv.w], buf[src*stride:src*stride+lv.w])
		}
		lift53Rows(work, lv.w, lv.h, lv.py)
		for j := 0; j < lv.h; j++ {
			copy(buf[j*stride:j*stride+lv.w], work[j*lv.w:(j+1)*lv.w])
		}
	}
}

// vertSource is the row of the subband layout that holds interleaved row j:
// low-pass rows come first, then high-pass rows.
func vertSource(j, lh, par int) int {
	if (j+par)&1 == 0 {
		return (j + 1 - par) / 2
	}
	return lh + (j+par)/2
}

func interleave[T int32 | float32](dst, src []T, nl, par int) {
	n := len(dst)
	li, hi := 0, nl
	for i := 0; i < n; i++ {
		if (i+par)&1 == 0 {
			dst[i] = src[li]
			li++
		} else {
			dst[i] = src[hi]
			hi++
		}
	}
}

func lift53(x []int32, par int) {
	n := len(x)
	if n == 1 {
		if par == 1 {
			x[0] /= 2
		}
		return
	}
	for i := 0; i < n; i++ {
		if (i+par)&1 == 0 {
			x[i] -= (x[mirror(i-1, n)] + x[mirror(i+1, n)] + 2) >> 2
		}
	}
	for i := 0; i < n; i++ {
		if (i+par)&1 == 1 {
			x[i] += (x[mirror(i-1, n)] + x[mirror(i+1, n)]) >> 1
		}
	}
}

func lift53Rows(w []int32, width, n, par int) {
	if n == 1 {
		if par == 1 {
			for i := range w[:width] {
				w[i] /= 2
			}
		}
		return
	}
	row := func(i int) []int32 { m := mirror(i, n); return w[m*width : (m+1)*width] }
	for i := 0; i < n; i++ {
		if (i+par)&1 == 0 {
			a, b, c := row(i-1), row(i+1), w[i*width:(i+1)*width]
			for k := range c {
				c[k] -= (a[k] + b[k] + 2) >> 2
			}
		}
	}
	for i := 0; i < n; i++ {
		if (i+par)&1 == 1 {
			a, b, c := row(i-1), row(i+1), w[i*width:(i+1)*width]
			for k := range c {
				c[k] += (a[k] + b[k]) >> 1
			}
		}
	}
}

// idwt97 is idwt53 for the irreversible filter.
func idwt97(buf []float32, stride int, levels []resLevel, tmp *dwtScratch) {
	for _, lv := range levels {
		if lv.w == 0 || lv.h == 0 {
			continue
		}
		row := tmp.f32(lv.w)
		for y := 0; y < lv.h; y++ {
			r := buf[y*stride : y*stride+lv.w]
			interleave(row, r, lv.lw, lv.px)
			lift97(row, lv.px)
			copy(r, row)
		}
		work := tmp.f32w(lv.w * lv.h)
		for j := 0; j < lv.h; j++ {
			src := vertSource(j, lv.lh, lv.py)
			copy(work[j*lv.w:(j+1)*lv.w], buf[src*stride:src*stride+lv.w])
		}
		lift97Rows(work, lv.w, lv.h, lv.py)
		for j := 0; j < lv.h; j++ {
			copy(buf[j*stride:j*stride+lv.w], work[j*lv.w:(j+1)*lv.w])
		}
	}
}

func lift97(x []float32, par int) {
	n := len(x)
	if n == 1 {
		if par == 1 {
			x[0] = float32(x[0] * 0.5)
		}
		return
	}
	for i := 0; i < n; i++ {
		if (i+par)&1 == 0 {
			x[i] = float32(x[i] * dwtK)
		} else {
			x[i] = float32(x[i] * (1 / dwtK))
		}
	}
	step := func(parity int, c float32) {
		for i := 0; i < n; i++ {
			if (i+par)&1 == parity {
				t := float32(c * (x[mirror(i-1, n)] + x[mirror(i+1, n)]))
				x[i] -= t
			}
		}
	}
	step(0, dwtDelta)
	step(1, dwtGamma)
	step(0, dwtBeta)
	step(1, dwtAlpha)
}

func lift97Rows(w []float32, width, n, par int) {
	if n == 1 {
		if par == 1 {
			for i := range w[:width] {
				w[i] = float32(w[i] * 0.5)
			}
		}
		return
	}
	for i := 0; i < n; i++ {
		c := w[i*width : (i+1)*width]
		k := float32(dwtK)
		if (i+par)&1 == 1 {
			k = float32(1 / dwtK)
		}
		for j := range c {
			c[j] = float32(c[j] * k)
		}
	}
	row := func(i int) []float32 { m := mirror(i, n); return w[m*width : (m+1)*width] }
	step := func(parity int, coef float32) {
		for i := 0; i < n; i++ {
			if (i+par)&1 == parity {
				a, b, c := row(i-1), row(i+1), w[i*width:(i+1)*width]
				for j := range c {
					t := float32(coef * (a[j] + b[j]))
					c[j] -= t
				}
			}
		}
	}
	step(0, dwtDelta)
	step(1, dwtGamma)
	step(0, dwtBeta)
	step(1, dwtAlpha)
}

// dwtScratch holds reusable buffers for the transforms.
type dwtScratch struct {
	a32, b32 []int32
	af, bf   []float32
}

func (s *dwtScratch) i32(n int) []int32 {
	if cap(s.a32) < n {
		s.a32 = make([]int32, n)
	}
	return s.a32[:n]
}
func (s *dwtScratch) i32w(n int) []int32 {
	if cap(s.b32) < n {
		s.b32 = make([]int32, n)
	}
	return s.b32[:n]
}
func (s *dwtScratch) f32(n int) []float32 {
	if cap(s.af) < n {
		s.af = make([]float32, n)
	}
	return s.af[:n]
}
func (s *dwtScratch) f32w(n int) []float32 {
	if cap(s.bf) < n {
		s.bf = make([]float32, n)
	}
	return s.bf[:n]
}
