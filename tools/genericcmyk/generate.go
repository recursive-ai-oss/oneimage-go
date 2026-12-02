package main

import (
	"math"
	"sort"
)

// Stats reports how well the generated profile reproduces the data.
type Stats struct {
	ModelMean, ModelMax float64
	TableMean, TableMax float64
}

const (
	a2bGrid = 17
	b2aGrid = 33
	tac     = 3.0 // total ink limit of the Lab to CMYK table
)

// Generate builds the profile bytes from the measured patches.
func Generate(ps []patch) ([]byte, Stats, error) {
	var st Stats
	m, err := fit(ps)
	if err != nil {
		return nil, st, err
	}
	var paper [3]float64
	for _, p := range ps {
		if p.cmyk == [4]float64{} {
			paper = labToXYZ(p.lab)
		}
	}
	// What the model misses at the measured patches.
	resid := make([][3]float64, len(ps))
	for i, p := range ps {
		l := m.lab(p.cmyk)
		resid[i] = [3]float64{p.lab[0] - l[0], p.lab[1] - l[1], p.lab[2] - l[2]}
		d := dE(l, p.lab)
		st.ModelMean += d / float64(len(ps))
		st.ModelMax = math.Max(st.ModelMax, d)
	}
	const sigma, eps0 = 0.14, 0.15
	correction := func(c [4]float64) [3]float64 {
		var sum [3]float64
		wsum := 0.0
		for i, p := range ps {
			d2 := 0.0
			for k := 0; k < 4; k++ {
				d := c[k] - p.cmyk[k]
				d2 += d * d
			}
			if d2 > 16*sigma*sigma {
				continue
			}
			w := math.Exp(-d2 / (2 * sigma * sigma))
			wsum += w
			for k := 0; k < 3; k++ {
				sum[k] += w * resid[i][k]
			}
		}
		for k := range sum {
			sum[k] /= wsum + eps0
		}
		return sum
	}
	// A2B nodes: Lab relative to the paper white (ICC.1 clause 6.3.2: PCS values
	// are the measured XYZ scaled so the media white becomes the PCS white).
	n := a2bGrid
	tab := make([][3]float64, n*n*n*n)
	idx := func(i0, i1, i2, i3 int) int { return ((i0*n+i1)*n+i2)*n + i3 }
	for i0 := 0; i0 < n; i0++ {
		for i1 := 0; i1 < n; i1++ {
			for i2 := 0; i2 < n; i2++ {
				for i3 := 0; i3 < n; i3++ {
					c := [4]float64{float64(i0) / 16, float64(i1) / 16, float64(i2) / 16, float64(i3) / 16}
					l := m.lab(c)
					cr := correction(c)
					la := [3]float64{l[0] + cr[0], l[1] + cr[1], l[2] + cr[2]}
					xa := labToXYZ(la)
					xr := [3]float64{xa[0] * d50[0] / paper[0], xa[1] * d50[1] / paper[1], xa[2] * d50[2] / paper[2]}
					tab[idx(i0, i1, i2, i3)] = xyzToLab(xr)
				}
			}
		}
	}
	// Round the table to the 16-bit legacy Lab encoding it is stored in, so the
	// B2A search and the statistics see what the profile will say.
	for i := range tab {
		tab[i] = decodeLab(encodeLab(tab[i]))
	}
	interp := func(c [4]float64) [3]float64 {
		var pos [4]float64
		var lo [4]int
		for k := 0; k < 4; k++ {
			p := math.Min(1, math.Max(0, c[k])) * float64(n-1)
			i := int(p)
			if i > n-2 {
				i = n - 2
			}
			lo[k], pos[k] = i, p-float64(i)
		}
		var out [3]float64
		for corner := 0; corner < 16; corner++ {
			w := 1.0
			var ix [4]int
			for k := 0; k < 4; k++ {
				if corner>>k&1 == 1 {
					w *= pos[k]
					ix[k] = lo[k] + 1
				} else {
					w *= 1 - pos[k]
					ix[k] = lo[k]
				}
			}
			if w == 0 {
				continue
			}
			v := tab[idx(ix[0], ix[1], ix[2], ix[3])]
			out[0] += w * v[0]
			out[1] += w * v[1]
			out[2] += w * v[2]
		}
		return out
	}
	for _, p := range ps {
		lr := interp(p.cmyk)
		xr := labToXYZ(lr)
		xa := [3]float64{xr[0] * paper[0] / d50[0], xr[1] * paper[1] / d50[1], xr[2] * paper[2] / d50[2]}
		d := dE(xyzToLab(xa), p.lab)
		st.TableMean += d / float64(len(ps))
		st.TableMax = math.Max(st.TableMax, d)
	}

	// B2A: for every Lab node find inks inside the ink limit, with the black
	// ink following lightness and chroma (a medium grey component replacement).
	g := b2aGrid
	b2a := make([][4]float64, g*g*g)
	for i0 := 0; i0 < g; i0++ {
		for i1 := 0; i1 < g; i1++ {
			for i2 := 0; i2 < g; i2++ {
				lab := decodeLabNode(float64(i0)/float64(g-1), float64(i1)/float64(g-1), float64(i2)/float64(g-1))
				b2a[(i0*g+i1)*g+i2] = invert(interp, lab)
			}
		}
	}
	return writeProfile(paper, tab, b2a), st, nil
}

// decodeLabNode maps a 16-bit legacy Lab encoding position 0..1 to Lab.
func decodeLabNode(l, a, b float64) [3]float64 {
	return [3]float64{l * 65535 / 65280 * 100, a*65535/256 - 128, b*65535/256 - 128}
}

func encodeLab(lab [3]float64) [3]uint16 {
	q := func(v float64) uint16 { return uint16(math.Min(65535, math.Max(0, math.Round(v)))) }
	return [3]uint16{q(lab[0] / 100 * 65280), q((lab[1] + 128) * 256), q((lab[2] + 128) * 256)}
}

func decodeLab(e [3]uint16) [3]float64 {
	return [3]float64{float64(e[0]) / 65280 * 100, float64(e[1])/256 - 128, float64(e[2])/256 - 128}
}

// invert finds device inks whose table colour is closest to the target.
func invert(interp func([4]float64) [3]float64, target [3]float64) [4]float64 {
	chroma := math.Hypot(target[1], target[2])
	s := math.Min(1, math.Max(0, (78-target[0])/(78-12)))
	s = s * s * (3 - 2*s)
	kt := s * (1 - 0.7*math.Min(1, chroma/100)) * 0.95
	cost := func(x []float64) float64 {
		var c [4]float64
		sum := 0.0
		pen := 0.0
		for i := 0; i < 4; i++ {
			v := x[i]
			if v < 0 {
				pen += -v * 100
				v = 0
			} else if v > 1 {
				pen += (v - 1) * 100
				v = 1
			}
			c[i] = v
			sum += v
		}
		if sum > tac {
			pen += (sum - tac) * 60
		}
		return dE(interp(c), target) + pen
	}
	best := []float64{0, 0, 0, kt}
	bestCost := math.Inf(1)
	for _, k := range []float64{kt, math.Max(0, kt-0.25), math.Min(1, kt+0.25)} {
		for ci := 0; ci < 9; ci++ {
			for mi := 0; mi < 9; mi++ {
				for yi := 0; yi < 9; yi++ {
					x := []float64{float64(ci) / 8, float64(mi) / 8, float64(yi) / 8, k}
					if c := cost(x); c < bestCost {
						bestCost, best = c, x
					}
				}
			}
		}
	}
	x := nelderMead(cost, best, 0.07, 120)
	var out [4]float64
	for i := range out {
		out[i] = math.Min(1, math.Max(0, x[i]))
	}
	// Enforce the ink limit exactly by scaling the colour inks down.
	if s := out[0] + out[1] + out[2] + out[3]; s > tac {
		f := (tac - out[3]) / (s - out[3])
		if f < 0 {
			f = 0
		}
		for i := 0; i < 3; i++ {
			out[i] *= f
		}
	}
	return out
}

func nelderMead(f func([]float64) float64, start []float64, step float64, iters int) []float64 {
	n := len(start)
	pts := make([][]float64, n+1)
	vals := make([]float64, n+1)
	pts[0] = append([]float64(nil), start...)
	for i := 0; i < n; i++ {
		p := append([]float64(nil), start...)
		p[i] += step
		pts[i+1] = p
	}
	for i := range pts {
		vals[i] = f(pts[i])
	}
	order := func() {
		ix := make([]int, len(pts))
		for i := range ix {
			ix[i] = i
		}
		sort.SliceStable(ix, func(a, b int) bool { return vals[ix[a]] < vals[ix[b]] })
		np := make([][]float64, len(pts))
		nv := make([]float64, len(pts))
		for i, j := range ix {
			np[i], nv[i] = pts[j], vals[j]
		}
		pts, vals = np, nv
	}
	for it := 0; it < iters; it++ {
		order()
		cen := make([]float64, n)
		for i := 0; i < n; i++ {
			for d := 0; d < n; d++ {
				cen[d] += pts[i][d] / float64(n)
			}
		}
		mk := func(t float64) []float64 {
			p := make([]float64, n)
			for d := 0; d < n; d++ {
				p[d] = cen[d] + t*(pts[n][d]-cen[d])
			}
			return p
		}
		r := mk(-1)
		fr := f(r)
		switch {
		case fr < vals[0]:
			e := mk(-2)
			if fe := f(e); fe < fr {
				pts[n], vals[n] = e, fe
			} else {
				pts[n], vals[n] = r, fr
			}
		case fr < vals[n-1]:
			pts[n], vals[n] = r, fr
		default:
			var c []float64
			if fr < vals[n] {
				c = mk(-0.5)
			} else {
				c = mk(0.5)
			}
			if fc := f(c); fc < math.Min(fr, vals[n]) {
				pts[n], vals[n] = c, fc
			} else {
				for i := 1; i <= n; i++ {
					for d := 0; d < n; d++ {
						pts[i][d] = pts[0][d] + 0.5*(pts[i][d]-pts[0][d])
					}
					vals[i] = f(pts[i])
				}
			}
		}
	}
	order()
	return pts[0]
}
