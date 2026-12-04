package icc

import (
	"errors"
	"math"
	"sync"
)

// Intent is an ICC rendering intent (ICC.1 clause 4.14 and 6.3.4).
type Intent uint8

// The four rendering intents.
const (
	Perceptual Intent = iota
	RelativeColorimetric
	Saturation
	AbsoluteColorimetric
)

// lutIndex is the A2B/B2A tag number an intent reads: absolute colorimetric
// uses the relative table (ICC.1 clause 6.3.4.2).
func (i Intent) lutIndex() int {
	switch i {
	case Perceptual:
		return 0
	case Saturation:
		return 2
	}
	return 1
}

// ErrNoTable is returned when a profile is asked to convert in a direction it
// has no data for (for example a destination with only an A2B table).
var ErrNoTable = errors.New("icc: profile has no table for this direction")

// Transform converts device values of one profile to device values of
// another. It is immutable and safe for concurrent use.
type Transform struct {
	Src, Dst  *Profile
	Intent    Intent
	BPC       bool // black point compensation actually applied
	NIn, NOut int

	srcIdx, dstIdx int
	scale, offset  [3]float64 // XYZ adjustment between the profiles
	adjust         bool

	// Fast kernel for RGB matrix profile to RGB matrix profile.
	mm      *matrixKernel
	dinv    Mat3         // inverse colorants of a matrix destination
	inv     [3]*InvTable // inverse curves of a matrix or gray destination
	lin8    [3][256]float32
	haveLin bool

	gridOnce sync.Once
	grid     *grid
}

type matrixKernel struct {
	m   [3][3]float64
	off [3]float64
}

// NewTransform builds the conversion src -> dst. bpc requests black point
// compensation; it is ignored for absolute colorimetric intent, as ICC.1
// defines that intent by white points alone.
func NewTransform(src, dst *Profile, intent Intent, bpc bool) (*Transform, error) {
	if intent > AbsoluteColorimetric {
		intent = RelativeColorimetric
	}
	t := &Transform{Src: src, Dst: dst, Intent: intent, NIn: src.Channels(), NOut: dst.Channels()}
	if src.Space == SpaceLab && !src.HasLUT() {
		t.NIn = 3
	}
	t.srcIdx, t.dstIdx = pickTable(src.a2b[:], intent), pickTable(dst.b2a[:], intent)
	if src.HasLUT() && t.srcIdx < 0 {
		return nil, ErrNoTable
	}
	if dst.HasLUT() || dst.Space == SpaceCMYK {
		if t.dstIdx < 0 {
			return nil, ErrNoTable
		}
	}
	// A v4 destination always compensates black for the perceptual and
	// saturation intents: those tables are defined against the reference
	// medium's black (ICC.1 clause 6.3.2), so the flag cannot turn it off.
	if (intent == Perceptual || intent == Saturation) && dst.Major >= 4 {
		bpc = true
	}
	t.scale = [3]float64{1, 1, 1}
	switch {
	case intent == AbsoluteColorimetric:
		for i := 0; i < 3; i++ {
			t.scale[i] = src.White[i] / dst.White[i]
		}
		t.adjust = true
	case bpc:
		bs, bd := blackPoint(src, intent), blackPoint(dst, intent)
		for i := 0; i < 3; i++ {
			if d := D50[i] - bs[i]; d > 1e-9 {
				t.scale[i] = (D50[i] - bd[i]) / d
				t.offset[i] = bd[i] - t.scale[i]*bs[i]
			}
		}
		t.BPC = bs != bd
		t.adjust = t.BPC
	}
	if dst.IsMatrix() || dst.IsGrayTRC() {
		n := 1
		if dst.IsMatrix() {
			n = 3
			t.dinv, _ = dst.colorants.Inverse()
		}
		for i := 0; i < n; i++ {
			t.inv[i] = dst.invTable(i)
		}
	}
	if src.IsMatrix() && dst.IsMatrix() {
		sm := src.colorants
		di, _ := dst.colorants.Inverse()
		var sc Mat3
		for i := 0; i < 3; i++ {
			sc[i][i] = t.scale[i]
		}
		a := sc.Mul(&sm)
		k := di.Mul(&a)
		off := di.Apply(t.offset)
		t.mm = &matrixKernel{m: k, off: off}
	}
	if src.IsMatrix() || src.IsGrayTRC() {
		n := 1
		if src.IsMatrix() {
			n = 3
		}
		for c := 0; c < n; c++ {
			for i := 0; i < 256; i++ {
				t.lin8[c][i] = float32(src.trc[c].Eval(float64(i) / 255))
			}
		}
		t.haveLin = true
	}
	return t, nil
}

func (p *Profile) invTable(i int) *InvTable {
	if p.invCache[i] == nil {
		p.invCache[i] = NewInvTable(p.trc[i])
	}
	return p.invCache[i]
}

// pickTable returns the index of the table for an intent, falling back to
// the first one present (ICC.1 clause 8.10.2: a missing tag is replaced by
// the perceptual one).
func pickTable(l []*LUT, intent Intent) int {
	i := intent.lutIndex()
	if l[i] != nil {
		return i
	}
	if l[0] != nil {
		return 0
	}
	for j := range l {
		if l[j] != nil {
			return j
		}
	}
	return -1
}

// blackPoint finds the PCS black of a profile for an intent. A v4 profile's
// perceptual and saturation intents use the reference medium's black
// (ICC.1 clause 6.3.2); otherwise it is the darkest device colour's PCS value
// made neutral and no lighter than L* 50.
func blackPoint(p *Profile, intent Intent) [3]float64 {
	if p.Space == SpaceLab && !p.HasLUT() {
		return [3]float64{}
	}
	if p.Major >= 4 && (intent == Perceptual || intent == Saturation) && p.HasLUT() {
		return perceptualBlack
	}
	var in [4]float64
	if p.Space == SpaceCMYK {
		in = [4]float64{1, 1, 1, 1}
	}
	idx := pickTable(p.a2b[:], RelativeColorimetric)
	if p.HasLUT() && idx < 0 {
		return [3]float64{}
	}
	bi := pickTable(p.b2a[:], Perceptual)
	if p.Class == ClassOutput && p.Space == SpaceCMYK && intent == RelativeColorimetric && bi >= 0 {
		// An output profile's total ink limit keeps the darkest printable colour
		// away from all inks at 100%: take what the profile itself prints for
		// the darkest colour its perceptual table is defined for, by a round
		// trip through its perceptual tables. In a v4 profile that colour is the
		// reference medium's black (ICC.1 clause 6.3.2); a PCS value of zero
		// lies below it, outside what the table describes, and would print
		// darker than the profile's own black.
		var dev, pin [4]float64
		start := [3]float64{}
		if p.Major >= 4 {
			start = perceptualBlack
		}
		p.encodePCS(p.b2a[bi], start, &pin)
		p.b2a[bi].Eval(&pin, &dev)
		for i := range dev {
			dev[i] = clamp01(dev[i])
		}
		in = dev
		idx = pickTable(p.a2b[:], Perceptual)
	}
	xyz := p.devToXYZ(&in, idx)
	lab := XYZToLab(xyz)
	lab[1], lab[2] = 0, 0
	if lab[0] > 50 {
		lab[0] = 50
	}
	if lab[0] < 0 {
		lab[0] = 0
	}
	return LabToXYZ(lab)
}

// PCS encodings of look-up tables (ICC.1 clauses 10.8.x and F.3).
func (p *Profile) decodePCS(l *LUT, v *[4]float64) [3]float64 {
	if p.PCS == SpaceXYZ {
		const k = 65535.0 / 32768.0
		return [3]float64{v[0] * k, v[1] * k, v[2] * k}
	}
	if l.kind == lutKind16 {
		return LabToXYZ([3]float64{v[0] * 65535 / 65280 * 100, v[1]*65535/256 - 128, v[2]*65535/256 - 128})
	}
	return LabToXYZ([3]float64{v[0] * 100, v[1]*255 - 128, v[2]*255 - 128})
}

func (p *Profile) encodePCS(l *LUT, xyz [3]float64, v *[4]float64) {
	if p.PCS == SpaceXYZ {
		const k = 32768.0 / 65535.0
		v[0], v[1], v[2] = xyz[0]*k, xyz[1]*k, xyz[2]*k
		return
	}
	lab := XYZToLab(xyz)
	if l.kind == lutKind16 {
		v[0] = lab[0] / 100 * 65280 / 65535
		v[1] = (lab[1] + 128) * 256 / 65535
		v[2] = (lab[2] + 128) * 256 / 65535
		return
	}
	v[0] = lab[0] / 100
	v[1] = (lab[1] + 128) / 255
	v[2] = (lab[2] + 128) / 255
}

// devToXYZ converts device values (0..1; Lab natural units) to PCS XYZ.
func (p *Profile) devToXYZ(in *[4]float64, idx int) [3]float64 {
	switch {
	case p.HasLUT():
		l := p.a2b[idx]
		var out [4]float64
		l.Eval(in, &out)
		return p.decodePCS(l, &out)
	case p.Space == SpaceLab:
		return LabToXYZ([3]float64{in[0], in[1], in[2]})
	case p.hasMatrix:
		lin := [3]float64{p.trc[0].Eval(in[0]), p.trc[1].Eval(in[1]), p.trc[2].Eval(in[2])}
		return p.colorants.Apply(lin)
	}
	y := p.trc[0].Eval(in[0])
	return [3]float64{D50[0] * y, y, D50[2] * y}
}

// xyzToDev converts PCS XYZ to device values. fast uses sampled inverse
// curves for matrix and gray destinations (accurate far below a 16-bit step).
func (t *Transform) xyzToDev(xyz [3]float64, out *[4]float64, fast bool) {
	p := t.Dst
	switch {
	case p.HasLUT() || p.Space == SpaceCMYK:
		l := p.b2a[t.dstIdx]
		var in [4]float64
		p.encodePCS(l, xyz, &in)
		l.Eval(&in, out)
	case p.Space == SpaceLab:
		lab := XYZToLab(xyz)
		out[0], out[1], out[2] = lab[0], lab[1], lab[2]
	case p.hasMatrix:
		lin := t.dinv.Apply(xyz)
		for i := 0; i < 3; i++ {
			if fast {
				out[i] = t.inv[i].Eval(lin[i])
			} else {
				out[i] = p.trc[i].Inverse(clamp01(lin[i]))
			}
		}
	default:
		if fast {
			out[0] = t.inv[0].Eval(xyz[1])
		} else {
			out[0] = p.trc[0].Inverse(clamp01(xyz[1]))
		}
	}
}

// Eval converts one pixel of device values. exact selects closed-form inverse
// curves (for float results); otherwise sampled inverses are used.
func (t *Transform) Eval(in *[4]float64, out *[4]float64, exact bool) {
	xyz := t.Src.devToXYZ(in, t.srcIdx)
	if t.adjust {
		for i := 0; i < 3; i++ {
			xyz[i] = xyz[i]*t.scale[i] + t.offset[i]
		}
	}
	t.xyzToDev(xyz, out, !exact)
}

// matrixPixel is the fused kernel for matrix profiles in both positions.
func (t *Transform) matrixPixel(l0, l1, l2 float64, out *[3]float64) {
	k := t.mm
	for i := 0; i < 3; i++ {
		v := k.m[i][0]*l0 + k.m[i][1]*l1 + k.m[i][2]*l2 + k.off[i]
		out[i] = t.inv[i].Eval(v)
	}
}

// Row8 converts n pixels of 8-bit samples. Pixel i's colour channels are read
// from src[i*ss:] and written to dst[i*ds:]; other bytes (alpha) are left to
// the caller. The destination must not be a Lab profile.
func (t *Transform) Row8(dst []uint8, ds int, src []uint8, ss int, n int) {
	if n <= 0 {
		return
	}
	_ = src[(n-1)*ss+t.NIn-1]
	_ = dst[(n-1)*ds+t.NOut-1]
	if t.mm != nil && t.haveLin {
		var o [3]float64
		for i := 0; i < n; i++ {
			s := src[i*ss : i*ss+3]
			t.matrixPixel(float64(t.lin8[0][s[0]]), float64(t.lin8[1][s[1]]), float64(t.lin8[2][s[2]]), &o)
			d := dst[i*ds : i*ds+3]
			d[0], d[1], d[2] = uint8(o[0]*255+0.5), uint8(o[1]*255+0.5), uint8(o[2]*255+0.5)
		}
		return
	}
	var in, out [4]float64
	for i := 0; i < n; i++ {
		s := src[i*ss : i*ss+t.NIn]
		for c := range s {
			in[c] = float64(s[c]) / 255
		}
		t.Eval(&in, &out, false)
		d := dst[i*ds : i*ds+t.NOut]
		for c := range d {
			d[c] = uint8(clamp01(out[c])*255 + 0.5)
		}
	}
}

// Row16 is Row8 for 16-bit samples.
func (t *Transform) Row16(dst []uint16, ds int, src []uint16, ss int, n int) {
	if n <= 0 {
		return
	}
	_ = src[(n-1)*ss+t.NIn-1]
	_ = dst[(n-1)*ds+t.NOut-1]
	var in, out [4]float64
	for i := 0; i < n; i++ {
		s := src[i*ss : i*ss+t.NIn]
		for c := range s {
			in[c] = float64(s[c]) / 65535
		}
		t.Eval(&in, &out, false)
		d := dst[i*ds : i*ds+t.NOut]
		for c := range d {
			d[c] = uint16(clamp01(out[c])*65535 + 0.5)
		}
	}
}

// RowF32 is Row8 for float32 samples. Device values are 0..1 (Lab natural
// units for a Lab profile). Results are not clamped for Lab destinations; for
// the others they are limited to the device range, as ICC.1 defines.
func (t *Transform) RowF32(dst []float32, ds int, src []float32, ss int, n int) {
	if n <= 0 {
		return
	}
	_ = src[(n-1)*ss+t.NIn-1]
	_ = dst[(n-1)*ds+t.NOut-1]
	var in, out [4]float64
	for i := 0; i < n; i++ {
		s := src[i*ss : i*ss+t.NIn]
		for c := range s {
			v := float64(s[c])
			if math.IsNaN(v) {
				v = 0
			}
			in[c] = v
		}
		if t.Src.Space != SpaceLab || t.Src.HasLUT() {
			for c := 0; c < t.NIn; c++ {
				in[c] = clamp01(in[c])
			}
		}
		t.Eval(&in, &out, true)
		d := dst[i*ds : i*ds+t.NOut]
		for c := range d {
			d[c] = float32(out[c])
		}
	}
}
