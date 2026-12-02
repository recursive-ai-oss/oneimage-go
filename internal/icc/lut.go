package icc

import (
	"encoding/binary"
	"errors"
)

// clut is a multidimensional table of up to four inputs. The first input
// varies slowest (ICC.1 clause 10.12, 10.10).
type clut struct {
	nin, nout int
	grid      [4]int
	stride    [4]int // floats between neighbours along each input
	data      []float32
}

func (t *clut) eval(in *[4]float64, out *[4]float64) {
	var idx [4]int
	var fr [4]float64
	for d := 0; d < t.nin; d++ {
		g := t.grid[d]
		p := clamp01(in[d]) * float64(g-1)
		i := int(p)
		if i > g-2 {
			i = g - 2
		}
		idx[d] = i
		fr[d] = p - float64(i)
	}
	switch t.nin {
	case 1:
		o := idx[0] * t.stride[0]
		for k := 0; k < t.nout; k++ {
			a := float64(t.data[o+k])
			out[k] = a + (float64(t.data[o+t.stride[0]+k])-a)*fr[0]
		}
	case 3:
		t.trilinear(idx[0]*t.stride[0]+idx[1]*t.stride[1]+idx[2]*t.stride[2], fr[0], fr[1], fr[2], out)
	case 4:
		base := idx[1]*t.stride[1] + idx[2]*t.stride[2] + idx[3]*t.stride[3]
		var lo, hi [4]float64
		t.trilinear(idx[0]*t.stride[0]+base, fr[1], fr[2], fr[3], &lo)
		t.trilinear((idx[0]+1)*t.stride[0]+base, fr[1], fr[2], fr[3], &hi)
		for k := 0; k < t.nout; k++ {
			out[k] = lo[k] + (hi[k]-lo[k])*fr[0]
		}
	}
}

// trilinear interpolates the cell at data offset o over the last three
// inputs. Multilinear interpolation is what the double-precision pipeline of
// ICC pipeline arithmetic does in double precision; tetrahedral grids are an
// optimisation that agrees with it to within the table's own curvature.
func (t *clut) trilinear(o int, fx, fy, fz float64, out *[4]float64) {
	s0, s1, s2 := t.stride[t.nin-3], t.stride[t.nin-2], t.stride[t.nin-1]
	d := t.data
	for k := 0; k < t.nout; k++ {
		c000 := float64(d[o+k])
		c001 := float64(d[o+s2+k])
		c010 := float64(d[o+s1+k])
		c011 := float64(d[o+s1+s2+k])
		c100 := float64(d[o+s0+k])
		c101 := float64(d[o+s0+s2+k])
		c110 := float64(d[o+s0+s1+k])
		c111 := float64(d[o+s0+s1+s2+k])
		c00 := c000 + (c100-c000)*fx
		c01 := c001 + (c101-c001)*fx
		c10 := c010 + (c110-c010)*fx
		c11 := c011 + (c111-c011)*fx
		c0 := c00 + (c10-c00)*fy
		c1 := c01 + (c11-c01)*fy
		out[k] = c0 + (c1-c0)*fz
	}
}

const (
	stCurves = iota
	stMatrix
	stCLUT
)

type stage struct {
	kind   int
	curves []*Curve
	m      [12]float64 // 3x3 then offsets
	t      *clut
}

// LUT is a device<->PCS pipeline of ICC.1 clauses 10.8 to 10.12 (lut8,
// lut16, lutAToB, lutBToA), evaluated on values normalised to 0..1.
type LUT struct {
	NIn, NOut int
	kind      int // lutKind*
	stages    []stage
}

const (
	lutKind8 = iota + 1
	lutKind16
	lutKindMAB
)

// Eval runs the pipeline on normalised input channels.
func (l *LUT) Eval(in *[4]float64, out *[4]float64) {
	v := *in
	for i := range l.stages {
		s := &l.stages[i]
		switch s.kind {
		case stCurves:
			for c, cv := range s.curves {
				v[c] = cv.EvalExt(v[c])
			}
		case stMatrix:
			x, y, z := v[0], v[1], v[2]
			v[0] = clamp01(s.m[0]*x + s.m[1]*y + s.m[2]*z + s.m[9])
			v[1] = clamp01(s.m[3]*x + s.m[4]*y + s.m[5]*z + s.m[10])
			v[2] = clamp01(s.m[6]*x + s.m[7]*y + s.m[8]*z + s.m[11])
		case stCLUT:
			var o [4]float64
			s.t.eval(&v, &o)
			v = o
		}
	}
	*out = v
}

var errLUT = errors.New("icc: malformed lookup table")

// ErrUnsupportedLUT marks a table this implementation does not evaluate (more
// than four channels).
var ErrUnsupportedLUT = errors.New("icc: unsupported lookup table")

func s15f16(b []byte) float64 { return float64(int32(binary.BigEndian.Uint32(b))) / 65536 }

// parseCLUT reads grid data of 1 or 2 bytes per entry.
func parseCLUT(b []byte, nin, nout int, grid []int, prec int) (*clut, error) {
	t := &clut{nin: nin, nout: nout}
	n := int64(nout)
	for i := nin - 1; i >= 0; i-- {
		g := grid[i]
		if g < 2 {
			return nil, errLUT
		}
		t.grid[i] = g
		t.stride[i] = int(n)
		n *= int64(g)
		if n > 1<<28 {
			return nil, errLUT
		}
	}
	if int64(len(b)) < n*int64(prec) {
		return nil, errLUT
	}
	t.data = make([]float32, n)
	if prec == 1 {
		for i := range t.data {
			t.data[i] = float32(b[i]) / 255
		}
	} else {
		for i := range t.data {
			t.data[i] = float32(binary.BigEndian.Uint16(b[2*i:])) / 65535
		}
	}
	return t, nil
}

func tableCurve16(b []byte, n int) *Curve {
	t := make([]float64, n)
	for i := range t {
		t[i] = float64(binary.BigEndian.Uint16(b[2*i:])) / 65535
	}
	return TableCurve(t)
}

// parseLUT8or16 reads 'mft1' and 'mft2'. xyzIn is true for tables whose input
// is XYZ (B2A with an XYZ PCS), the only case where the matrix is used.
func parseLUT8or16(b []byte, xyzIn bool) (*LUT, error) {
	if len(b) < 48 {
		return nil, errLUT
	}
	nin, nout, g := int(b[8]), int(b[9]), int(b[10])
	if nin < 1 || nout < 1 || nin > 4 || nout > 4 {
		if nin > 15 || nout > 15 || nin < 1 || nout < 1 {
			return nil, errLUT
		}
		return nil, ErrUnsupportedLUT
	}
	if nin == 2 || (nin != 1 && nin != 3 && nin != 4) {
		return nil, ErrUnsupportedLUT
	}
	l := &LUT{NIn: nin, NOut: nout, kind: lutKind8}
	if xyzIn && nin == 3 {
		st := stage{kind: stMatrix}
		for i := 0; i < 9; i++ {
			st.m[i] = s15f16(b[12+4*i:])
		}
		if st.m != [12]float64{1, 0, 0, 0, 1, 0, 0, 0, 1} {
			l.stages = append(l.stages, st)
		}
	}
	grid := make([]int, nin)
	for i := range grid {
		grid[i] = g
	}
	var inCurves, outCurves []*Curve
	var t *clut
	var err error
	if string(b[:4]) == "mft1" {
		pos := 48
		need := int64(256)*int64(nin) + int64(256)*int64(nout)
		cl := int64(nout)
		for i := 0; i < nin; i++ {
			cl *= int64(g)
			if cl > 1<<28 {
				return nil, errLUT
			}
		}
		if int64(len(b)-pos) < need+cl {
			return nil, errLUT
		}
		for c := 0; c < nin; c++ {
			tab := make([]float64, 256)
			for i := range tab {
				tab[i] = float64(b[pos+c*256+i]) / 255
			}
			inCurves = append(inCurves, TableCurve(tab))
		}
		pos += 256 * nin
		t, err = parseCLUT(b[pos:], nin, nout, grid, 1)
		if err != nil {
			return nil, err
		}
		pos += int(cl)
		for c := 0; c < nout; c++ {
			tab := make([]float64, 256)
			for i := range tab {
				tab[i] = float64(b[pos+c*256+i]) / 255
			}
			outCurves = append(outCurves, TableCurve(tab))
		}
	} else {
		l.kind = lutKind16
		if len(b) < 52 {
			return nil, errLUT
		}
		ni, no := int(binary.BigEndian.Uint16(b[48:])), int(binary.BigEndian.Uint16(b[50:]))
		if ni < 2 || no < 2 {
			return nil, errLUT
		}
		pos := 52
		cl := int64(nout)
		for i := 0; i < nin; i++ {
			cl *= int64(g)
			if cl > 1<<28 {
				return nil, errLUT
			}
		}
		need := 2 * (int64(ni)*int64(nin) + cl + int64(no)*int64(nout))
		if int64(len(b)-pos) < need {
			return nil, errLUT
		}
		for c := 0; c < nin; c++ {
			inCurves = append(inCurves, tableCurve16(b[pos+2*c*ni:], ni))
		}
		pos += 2 * ni * nin
		t, err = parseCLUT(b[pos:], nin, nout, grid, 2)
		if err != nil {
			return nil, err
		}
		pos += 2 * int(cl)
		for c := 0; c < nout; c++ {
			outCurves = append(outCurves, tableCurve16(b[pos+2*c*no:], no))
		}
	}
	l.stages = append(l.stages, stage{kind: stCurves, curves: inCurves}, stage{kind: stCLUT, t: t}, stage{kind: stCurves, curves: outCurves})
	return l, nil
}

// parseCurveSet reads n consecutive curve elements, each padded to 4 bytes.
func parseCurveSet(b []byte, n int) ([]*Curve, error) {
	cs := make([]*Curve, 0, n)
	pos := 0
	for i := 0; i < n; i++ {
		if pos > len(b) {
			return nil, errLUT
		}
		c, used, err := ParseCurve(b[pos:])
		if err != nil {
			return nil, err
		}
		cs = append(cs, c)
		pos += (used + 3) &^ 3
	}
	return cs, nil
}

// parseMAB reads 'mAB ' (A2B) and 'mBA ' (B2A).
func parseMAB(b []byte) (*LUT, error) {
	if len(b) < 32 {
		return nil, errLUT
	}
	a2b := string(b[:4]) == "mAB "
	nin, nout := int(b[8]), int(b[9])
	if nin < 1 || nout < 1 || nin > 15 || nout > 15 {
		return nil, errLUT
	}
	if (nin != 1 && nin != 3 && nin != 4) || (nout != 1 && nout != 3 && nout != 4) {
		return nil, ErrUnsupportedLUT
	}
	off := func(i int) (int, error) {
		o := int(binary.BigEndian.Uint32(b[i:]))
		if o != 0 && (o < 32 || o >= len(b)) {
			return 0, errLUT
		}
		return o, nil
	}
	oB, e1 := off(12)
	oM, e2 := off(16)
	oMC, e3 := off(20)
	oC, e4 := off(24)
	oA, e5 := off(28)
	if err := errors.Join(e1, e2, e3, e4, e5); err != nil {
		return nil, errLUT
	}
	l := &LUT{NIn: nin, NOut: nout, kind: lutKindMAB}
	// Channel counts of the curve sets by position in the pipeline.
	cntA, cntM, cntB := nin, nout, nout
	if !a2b {
		cntA, cntM, cntB = nout, nin, nin
	}
	var aS, mS, bS stage
	var haveA, haveM, haveB, haveMat, haveC bool
	var err error
	if oA != 0 {
		aS.kind = stCurves
		if aS.curves, err = parseCurveSet(b[oA:], cntA); err != nil {
			return nil, err
		}
		haveA = true
	}
	if oMC != 0 {
		mS.kind = stCurves
		if mS.curves, err = parseCurveSet(b[oMC:], cntM); err != nil {
			return nil, err
		}
		haveM = true
	}
	if oB != 0 {
		bS.kind = stCurves
		if bS.curves, err = parseCurveSet(b[oB:], cntB); err != nil {
			return nil, err
		}
		haveB = true
	}
	var mat stage
	if oM != 0 {
		if len(b)-oM < 48 || (a2b && nout != 3) || (!a2b && nin != 3) {
			return nil, errLUT
		}
		mat.kind = stMatrix
		for i := 0; i < 12; i++ {
			mat.m[i] = s15f16(b[oM+4*i:])
		}
		haveMat = true
	}
	var cl stage
	if oC != 0 {
		if len(b)-oC < 20 {
			return nil, errLUT
		}
		grid := make([]int, nin)
		for i := 0; i < nin; i++ {
			grid[i] = int(b[oC+i])
		}
		prec := int(b[oC+16])
		if prec != 1 && prec != 2 {
			return nil, errLUT
		}
		t, err := parseCLUT(b[oC+20:], nin, nout, grid, prec)
		if err != nil {
			return nil, err
		}
		cl = stage{kind: stCLUT, t: t}
		haveC = true
	} else if nin != nout {
		return nil, errLUT
	}
	if a2b {
		if haveA {
			l.stages = append(l.stages, aS)
		}
		if haveC {
			l.stages = append(l.stages, cl)
		}
		if haveM {
			l.stages = append(l.stages, mS)
		}
		if haveMat {
			l.stages = append(l.stages, mat)
		}
		if haveB {
			l.stages = append(l.stages, bS)
		}
	} else {
		if haveB {
			l.stages = append(l.stages, bS)
		}
		if haveMat {
			l.stages = append(l.stages, mat)
		}
		if haveM {
			l.stages = append(l.stages, mS)
		}
		if haveC {
			l.stages = append(l.stages, cl)
		}
		if haveA {
			l.stages = append(l.stages, aS)
		}
	}
	return l, nil
}

// ParseCurve reads a 'curv' or 'para' element and returns the curve and the
// bytes it occupies.
func ParseCurve(b []byte) (*Curve, int, error) {
	if len(b) < 12 {
		return nil, 0, errLUT
	}
	switch string(b[:4]) {
	case "curv":
		n := int64(binary.BigEndian.Uint32(b[8:]))
		if n > int64(len(b)-12)/2 {
			return nil, 0, errLUT
		}
		switch n {
		case 0:
			return IdentityCurve(), 12, nil
		case 1:
			if len(b) < 14 {
				return nil, 0, errLUT
			}
			g := float64(binary.BigEndian.Uint16(b[12:])) / 256
			return GammaCurve(g), 14, nil
		}
		return tableCurve16(b[12:], int(n)), 12 + 2*int(n), nil
	case "para":
		typ := int(binary.BigEndian.Uint16(b[8:]))
		counts := [5]int{1, 3, 4, 5, 7}
		if typ > 4 {
			return nil, 0, errLUT
		}
		n := counts[typ]
		if len(b) < 12+4*n {
			return nil, 0, errLUT
		}
		p := make([]float64, n)
		for i := range p {
			p[i] = s15f16(b[12+4*i:])
		}
		return ParaCurve(typ, p...), 12 + 4*n, nil
	}
	return nil, 0, errLUT
}
