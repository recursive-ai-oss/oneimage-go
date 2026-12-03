package icc

import (
	"runtime"
	"sync"
)

// grid is a precomputed device-to-device table for 8- and 16-bit data: the
// whole conversion sampled on a regular grid of the source's channels (17
// points per channel for four, 33 for three) and interpolated tetrahedrally.
// It trades a bounded interpolation error for speed on large images; small
// images use the exact path.
type grid struct {
	nin, nout, n int
	stride       [4]int
	data         []float32
	// Per 8-bit input value and channel: the node offset of the cell and the
	// fraction inside it, so the 8-bit kernels do no per-pixel float to int
	// conversion of positions.
	off8 [4][256]int
	fr8  [4][256]float32
}

// gridThreshold is the number of pixels from which Row8Fast and Row16Fast are
// worth their build cost; callers choose with it (see UseGrid).
const gridThreshold = 1 << 18

// UseGrid reports whether converting n pixels should use the precomputed grid
// (Row8Fast, Row16Fast) rather than the exact path.
func (t *Transform) UseGrid(n int) bool {
	return n >= gridThreshold && t.mm == nil && t.NIn >= 3 && t.Src.Space != SpaceLab
}

func (t *Transform) getGrid() *grid {
	t.gridOnce.Do(func() {
		g := &grid{nin: t.NIn, nout: t.NOut, n: 33}
		if t.NIn == 4 {
			g.n = 17
		}
		total := g.nout
		for i := g.nin - 1; i >= 0; i-- {
			g.stride[i] = total
			total *= g.n
		}
		g.data = make([]float32, total)
		last := float32(g.n - 1)
		for c := 0; c < g.nin; c++ {
			for v := 0; v < 256; v++ {
				x := float32(float32(float32(v)*(1.0/255)) * last)
				i := int(x)
				if i > g.n-2 {
					i = g.n - 2
				}
				g.off8[c][v] = i * g.stride[c]
				g.fr8[c][v] = x - float32(i)
			}
		}
		slabs := g.n
		workers := runtime.GOMAXPROCS(0)
		if workers > 8 {
			workers = 8
		}
		var wg sync.WaitGroup
		next := make(chan int, slabs)
		for i := 0; i < slabs; i++ {
			next <- i
		}
		close(next)
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i0 := range next {
					t.fillSlab(g, i0)
				}
			}()
		}
		wg.Wait()
		t.grid = g
	})
	return t.grid
}

// fillSlab computes the nodes whose first channel index is i0.
func (t *Transform) fillSlab(g *grid, i0 int) {
	var in, out [4]float64
	f := 1 / float64(g.n-1)
	in[0] = float64(i0) * f
	var rec func(d int, off int)
	rec = func(d int, off int) {
		if d == g.nin {
			t.Eval(&in, &out, false)
			for k := 0; k < g.nout; k++ {
				g.data[off+k] = float32(clamp01(out[k]))
			}
			return
		}
		for i := 0; i < g.n; i++ {
			in[d] = float64(i) * f
			rec(d+1, off+i*g.stride[d])
		}
	}
	rec(1, i0*g.stride[0])
}

// eval interpolates the grid at fractional positions p (0..1 per channel).
func (g *grid) eval(p *[4]float32, out *[4]float32) {
	var idx [4]int
	var fr [4]float32
	last := float32(g.n - 1)
	for d := 0; d < g.nin; d++ {
		x := float32(p[d] * last)
		i := int(x)
		if i > g.n-2 {
			i = g.n - 2
		}
		idx[d] = i
		fr[d] = x - float32(i)
	}
	if g.nin == 3 {
		g.tetra(idx[0]*g.stride[0]+idx[1]*g.stride[1]+idx[2]*g.stride[2], fr[0], fr[1], fr[2], out)
		return
	}
	base := idx[1]*g.stride[1] + idx[2]*g.stride[2] + idx[3]*g.stride[3]
	var lo, hi [4]float32
	g.tetra(idx[0]*g.stride[0]+base, fr[1], fr[2], fr[3], &lo)
	g.tetra((idx[0]+1)*g.stride[0]+base, fr[1], fr[2], fr[3], &hi)
	for k := 0; k < g.nout; k++ {
		out[k] = lo[k] + float32((hi[k]-lo[k])*fr[0])
	}
}

// tetra interpolates one cell tetrahedrally over the last three inputs.
func (g *grid) tetra(o int, fx, fy, fz float32, out *[4]float32) {
	s0, s1, s2 := g.stride[g.nin-3], g.stride[g.nin-2], g.stride[g.nin-1]
	d := g.data
	for k := 0; k < g.nout; k++ {
		c000 := d[o+k]
		c111 := d[o+s0+s1+s2+k]
		var v float32
		switch {
		case fx >= fy && fy >= fz:
			c100, c110 := d[o+s0+k], d[o+s0+s1+k]
			v = c000 + float32(fx*(c100-c000)) + float32(fy*(c110-c100)) + float32(fz*(c111-c110))
		case fx >= fz && fz > fy:
			c100, c101 := d[o+s0+k], d[o+s0+s2+k]
			v = c000 + float32(fx*(c100-c000)) + float32(fz*(c101-c100)) + float32(fy*(c111-c101))
		case fz > fx && fx >= fy:
			c001, c101 := d[o+s2+k], d[o+s0+s2+k]
			v = c000 + float32(fz*(c001-c000)) + float32(fx*(c101-c001)) + float32(fy*(c111-c101))
		case fy > fx && fx >= fz:
			c010, c110 := d[o+s1+k], d[o+s0+s1+k]
			v = c000 + float32(fy*(c010-c000)) + float32(fx*(c110-c010)) + float32(fz*(c111-c110))
		case fy >= fz && fz > fx:
			c010, c011 := d[o+s1+k], d[o+s1+s2+k]
			v = c000 + float32(fy*(c010-c000)) + float32(fz*(c011-c010)) + float32(fx*(c111-c011))
		default:
			c001, c011 := d[o+s2+k], d[o+s1+s2+k]
			v = c000 + float32(fz*(c001-c000)) + float32(fy*(c011-c001)) + float32(fx*(c111-c011))
		}
		out[k] = v
	}
}

// Row8Fast is Row8 through the precomputed grid. Results are within a few
// levels of Row8 where the profile's tables are strongly curved and equal to
// it where they are smooth. The grid is built on first use.
func (t *Transform) Row8Fast(dst []uint8, ds int, src []uint8, ss int, n int) {
	if n <= 0 {
		return
	}
	_ = src[(n-1)*ss+t.NIn-1]
	_ = dst[(n-1)*ds+t.NOut-1]
	g := t.getGrid()
	if g.nin == 4 && g.nout == 3 {
		g.row8x4to3(dst, ds, src, ss, n)
		return
	}
	var p [4]float32
	var out [4]float32
	for i := 0; i < n; i++ {
		s := src[i*ss : i*ss+g.nin]
		for c := range s {
			p[c] = float32(s[c]) * (1.0 / 255)
		}
		g.eval(&p, &out)
		d := dst[i*ds : i*ds+g.nout]
		for c := range d {
			d[c] = uint8(float32(out[c]*255) + 0.5)
		}
	}
}

// Row16Fast is Row16 through the precomputed grid.
func (t *Transform) Row16Fast(dst []uint16, ds int, src []uint16, ss int, n int) {
	if n <= 0 {
		return
	}
	_ = src[(n-1)*ss+t.NIn-1]
	_ = dst[(n-1)*ds+t.NOut-1]
	g := t.getGrid()
	var p [4]float32
	var out [4]float32
	for i := 0; i < n; i++ {
		s := src[i*ss : i*ss+g.nin]
		for c := range s {
			p[c] = float32(s[c]) * (1.0 / 65535)
		}
		g.eval(&p, &out)
		d := dst[i*ds : i*ds+g.nout]
		for c := range d {
			d[c] = uint16(float32(out[c]*65535) + 0.5)
		}
	}
}

// row8x4to3 is the 8-bit four-channel to three-channel case (CMYK to RGB),
// the hot one for print files. It computes what eval does, with the same
// float operations in the same order, so results are identical; the saving is
// one lookup per channel instead of float arithmetic, one branch for the
// tetrahedron shared by both halves of the cell, and corners read as triples.
func (g *grid) row8x4to3(dst []uint8, ds int, src []uint8, ss int, n int) {
	d := g.data
	s0, s1, s2 := g.stride[1], g.stride[2], g.stride[3]
	hiStep := g.stride[0]
	for i := 0; i < n; i++ {
		s := src[i*ss : i*ss+4 : i*ss+4]
		base := g.off8[1][s[1]] + g.off8[2][s[2]] + g.off8[3][s[3]]
		lo := g.off8[0][s[0]] + base
		f0 := g.fr8[0][s[0]]
		fx, fy, fz := g.fr8[1][s[1]], g.fr8[2][s[2]], g.fr8[3][s[3]]
		// Visit order of the tetrahedron: the corner after each step, and
		// the fractions in descending order (ties as in tetra).
		var a, b int
		var w1, w2, w3 float32
		switch {
		case fx >= fy && fy >= fz:
			a, b, w1, w2, w3 = s0, s0+s1, fx, fy, fz
		case fx >= fz && fz > fy:
			a, b, w1, w2, w3 = s0, s0+s2, fx, fz, fy
		case fz > fx && fx >= fy:
			a, b, w1, w2, w3 = s2, s2+s0, fz, fx, fy
		case fy > fx && fx >= fz:
			a, b, w1, w2, w3 = s1, s1+s0, fy, fx, fz
		case fy >= fz && fz > fx:
			a, b, w1, w2, w3 = s1, s1+s2, fy, fz, fx
		default:
			a, b, w1, w2, w3 = s2, s2+s1, fz, fy, fx
		}
		c := s0 + s1 + s2
		var r [3]float32
		for half := 0; half < 2; half++ {
			o := lo + half*hiStep
			p0 := d[o : o+3 : o+3]
			pa := d[o+a : o+a+3 : o+a+3]
			pb := d[o+b : o+b+3 : o+b+3]
			pc := d[o+c : o+c+3 : o+c+3]
			if half == 0 {
				for k := 0; k < 3; k++ {
					r[k] = p0[k] + float32(w1*(pa[k]-p0[k])) + float32(w2*(pb[k]-pa[k])) + float32(w3*(pc[k]-pb[k]))
				}
			} else {
				for k := 0; k < 3; k++ {
					h := p0[k] + float32(w1*(pa[k]-p0[k])) + float32(w2*(pb[k]-pa[k])) + float32(w3*(pc[k]-pb[k]))
					r[k] = r[k] + float32((h-r[k])*f0)
				}
			}
		}
		o := dst[i*ds : i*ds+3 : i*ds+3]
		o[0] = uint8(float32(r[0]*255) + 0.5)
		o[1] = uint8(float32(r[1]*255) + 0.5)
		o[2] = uint8(float32(r[2]*255) + 0.5)
	}
}
