// Command genericcmyk generates the generic CMYK profile of oneimage from the
// FOGRA39 characterization data (ISO 12647-2, coated paper) published by
// Fogra. The profile is the library's own: a Yule-Nielsen modified
// Neugebauer model of the printing process is fitted to the measured patches
// (dot-gain curves per ink and the n factor), a smooth correction of what the
// model misses is added at the table nodes, and the result is written as an
// ICC v2 output profile with a 17-point CMYK to Lab table (A2B) and a
// 33-point Lab to CMYK table (B2A) with a 300% total ink limit.
//
// Usage: genericcmyk [-data FOGRA39.txt] [-o generic_cmyk.icc]
package main

import (
	"bufio"
	"flag"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

func main() {
	data := flag.String("data", "data/FOGRA39.txt", "FOGRA39 characterization data")
	out := flag.String("o", "../../internal/icc/data/generic_cmyk.icc", "output profile")
	quiet := flag.Bool("q", false, "no statistics")
	flag.Parse()
	f, err := os.Open(*data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	patches, err := readData(f)
	f.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	icc, st, err := Generate(patches)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !*quiet {
		fmt.Printf("patches %d: model mean dE76 %.2f max %.2f; table mean %.2f max %.2f\n",
			len(patches), st.ModelMean, st.ModelMax, st.TableMean, st.TableMax)
	}
	if err := os.WriteFile(*out, icc, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Patch is one measured colour: ink percentages and CIE Lab (D50).
type patch struct {
	cmyk [4]float64 // 0..1
	lab  [3]float64
}

func readData(f *os.File) ([]patch, error) {
	var fields []string
	var ps []patch
	sc := bufio.NewScanner(f)
	in, inFmt := false, false
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		switch {
		case ln == "BEGIN_DATA_FORMAT":
			inFmt = true
		case ln == "END_DATA_FORMAT":
			inFmt = false
		case ln == "BEGIN_DATA":
			in = true
		case ln == "END_DATA":
			in = false
		case inFmt:
			fields = strings.Fields(ln)
		case in:
			v := strings.Fields(ln)
			if len(v) != len(fields) {
				return nil, fmt.Errorf("bad data line %q", ln)
			}
			col := map[string]float64{}
			for i, name := range fields {
				x, err := strconv.ParseFloat(v[i], 64)
				if err != nil {
					return nil, err
				}
				col[name] = x
			}
			ps = append(ps, patch{
				cmyk: [4]float64{col["CMYK_C"] / 100, col["CMYK_M"] / 100, col["CMYK_Y"] / 100, col["CMYK_K"] / 100},
				lab:  [3]float64{col["LAB_L"], col["LAB_A"], col["LAB_B"]},
			})
		}
	}
	if len(ps) == 0 {
		return nil, fmt.Errorf("no data")
	}
	return ps, sc.Err()
}

// ---- colour maths ----------------------------------------------------------

var d50 = [3]float64{0.9642, 1.0, 0.8249}

func xyzToLab(xyz [3]float64) [3]float64 {
	f := func(t float64) float64 {
		if t > 216.0/24389.0 {
			return math.Cbrt(t)
		}
		return (841.0/108.0)*t + 4.0/29.0
	}
	fx, fy, fz := f(xyz[0]/d50[0]), f(xyz[1]/d50[1]), f(xyz[2]/d50[2])
	return [3]float64{116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)}
}

func labToXYZ(lab [3]float64) [3]float64 {
	g := func(t float64) float64 {
		if t > 6.0/29.0 {
			return t * t * t
		}
		return (108.0 / 841.0) * (t - 4.0/29.0)
	}
	fy := (lab[0] + 16) / 116
	return [3]float64{d50[0] * g(fy+lab[1]/500), d50[1] * g(fy), d50[2] * g(fy-lab[2]/200)}
}

func dE(a, b [3]float64) float64 {
	return math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
}

// ---- the printing model ----------------------------------------------------

var knotX = [9]float64{0, 0.1, 0.2, 0.3, 0.4, 0.55, 0.7, 0.85, 1}

type model struct {
	knot [4][9]float64
	n    float64
	prim [16][3]float64 // XYZ of the 16 solid-ink combinations
}

func (m *model) coverage(ch int, v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	i := 0
	for i < 7 && v > knotX[i+1] {
		i++
	}
	t := (v - knotX[i]) / (knotX[i+1] - knotX[i])
	return m.knot[ch][i] + (m.knot[ch][i+1]-m.knot[ch][i])*t
}

func (m *model) xyz(c [4]float64) [3]float64 {
	var a [4]float64
	for i := range a {
		a[i] = m.coverage(i, c[i])
	}
	inv := 1 / m.n
	var s [3]float64
	for i := 0; i < 16; i++ {
		w := 1.0
		for ch := 0; ch < 4; ch++ {
			if i>>ch&1 == 1 {
				w *= a[ch]
			} else {
				w *= 1 - a[ch]
			}
		}
		if w == 0 {
			continue
		}
		for k := 0; k < 3; k++ {
			s[k] += w * math.Pow(m.prim[i][k], inv)
		}
	}
	for k := range s {
		s[k] = math.Pow(s[k], m.n)
	}
	return s
}

func (m *model) lab(c [4]float64) [3]float64 { return xyzToLab(m.xyz(c)) }

// fit builds the model from the patches.
func fit(ps []patch) (*model, error) {
	m := &model{n: 2}
	found := 0
	for _, p := range ps {
		idx, ok := 0, true
		for ch := 0; ch < 4; ch++ {
			switch p.cmyk[ch] {
			case 0:
			case 1:
				idx |= 1 << ch
			default:
				ok = false
			}
		}
		if ok && m.prim[idx] == [3]float64{} {
			m.prim[idx] = labToXYZ(p.lab)
			found++
		}
	}
	if found != 16 {
		return nil, fmt.Errorf("found %d of the 16 solid-ink patches", found)
	}
	for ch := 0; ch < 4; ch++ {
		for i := range knotX {
			m.knot[ch][i] = knotX[i]
		}
	}
	// Parameters: 7 interior knots per ink, then n.
	get := func() []float64 {
		p := make([]float64, 0, 29)
		for ch := 0; ch < 4; ch++ {
			p = append(p, m.knot[ch][1:8]...)
		}
		return append(p, m.n)
	}
	set := func(p []float64) {
		for ch := 0; ch < 4; ch++ {
			for i := 0; i < 7; i++ {
				m.knot[ch][i+1] = math.Min(1, math.Max(0, p[ch*7+i]))
			}
		}
		m.n = math.Min(6, math.Max(1, p[28]))
	}
	resid := func(p []float64) []float64 {
		set(p)
		r := make([]float64, 0, 3*len(ps))
		for _, q := range ps {
			l := m.lab(q.cmyk)
			r = append(r, l[0]-q.lab[0], l[1]-q.lab[1], l[2]-q.lab[2])
		}
		return r
	}
	p := get()
	lambda := 1e-2
	cur := resid(p)
	cost := dot(cur, cur)
	np := len(p)
	for it := 0; it < 80; it++ {
		// Numeric Jacobian.
		J := make([][]float64, len(cur))
		for i := range J {
			J[i] = make([]float64, np)
		}
		for j := 0; j < np; j++ {
			q := append([]float64(nil), p...)
			h := 1e-5
			q[j] += h
			r := resid(q)
			for i := range r {
				J[i][j] = (r[i] - cur[i]) / h
			}
		}
		A := make([][]float64, np)
		g := make([]float64, np)
		for a := 0; a < np; a++ {
			A[a] = make([]float64, np)
			for b := 0; b < np; b++ {
				s := 0.0
				for i := range J {
					s += J[i][a] * J[i][b]
				}
				A[a][b] = s
			}
			s := 0.0
			for i := range J {
				s += J[i][a] * cur[i]
			}
			g[a] = -s
		}
		improved := false
		for try := 0; try < 12; try++ {
			B := make([][]float64, np)
			for a := range B {
				B[a] = append([]float64(nil), A[a]...)
				B[a][a] += lambda * (A[a][a] + 1e-9)
			}
			d := solve(B, g)
			if d == nil {
				lambda *= 10
				continue
			}
			q := make([]float64, np)
			for i := range q {
				q[i] = p[i] + d[i]
			}
			r := resid(q)
			c := dot(r, r)
			if c < cost {
				p, cur, cost = q, r, c
				lambda = math.Max(lambda/3, 1e-7)
				improved = true
				break
			}
			lambda *= 4
		}
		if !improved {
			break
		}
	}
	set(p)
	return m, nil
}

func dot(a, b []float64) float64 {
	s := 0.0
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

// solve solves A x = b by Gaussian elimination with partial pivoting.
func solve(A [][]float64, b []float64) []float64 {
	n := len(b)
	M := make([][]float64, n)
	for i := range M {
		M[i] = append(append([]float64(nil), A[i]...), b[i])
	}
	for c := 0; c < n; c++ {
		p := c
		for r := c + 1; r < n; r++ {
			if math.Abs(M[r][c]) > math.Abs(M[p][c]) {
				p = r
			}
		}
		if math.Abs(M[p][c]) < 1e-14 {
			return nil
		}
		M[c], M[p] = M[p], M[c]
		for r := c + 1; r < n; r++ {
			f := M[r][c] / M[c][c]
			for k := c; k <= n; k++ {
				M[r][k] -= f * M[c][k]
			}
		}
	}
	x := make([]float64, n)
	for i := n - 1; i >= 0; i-- {
		s := M[i][n]
		for k := i + 1; k < n; k++ {
			s -= M[i][k] * x[k]
		}
		x[i] = s / M[i][i]
	}
	return x
}
