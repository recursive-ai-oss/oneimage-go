package icc

import (
	"crypto/md5"
	"encoding/binary"
	"math"
	"unicode/utf16"
)

// CurveSpec describes a transfer curve to write: a parametric type 0..4 with
// its parameters, or the identity when Para is nil.
type CurveSpec struct {
	Type   int
	Params []float64
}

// Linear is the identity curve.
var Linear = CurveSpec{Type: -1}

// SRGBCurve is the IEC 61966-2-1 transfer function as a type 3 parametric
// curve (ICC.1 clause 10.18).
var SRGBCurve = CurveSpec{3, []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.04045}}

// BT2020Curve is the ITU-R BT.2020 transfer function.
var BT2020Curve = CurveSpec{3, []float64{1 / 0.45, 1 / 1.099, 0.099 / 1.099, 1 / 4.5, 0.081}}

// Gamma returns a pure power curve.
func Gamma(g float64) CurveSpec { return CurveSpec{0, []float64{g}} }

type tagBlob struct {
	sig  string
	data []byte
}

func be32(b []byte, v uint32) { binary.BigEndian.PutUint32(b, v) }

func fix(v float64) uint32 { return uint32(int32(math.Round(v * 65536))) }

func xyzTag(v [3]float64) []byte {
	b := make([]byte, 20)
	copy(b, "XYZ ")
	for i := 0; i < 3; i++ {
		be32(b[8+4*i:], fix(v[i]))
	}
	return b
}

func textTag(s string) []byte {
	u := utf16.Encode([]rune(s))
	n := 2 * len(u)
	b := make([]byte, 28+n)
	copy(b, "mluc")
	be32(b[8:], 1)
	be32(b[12:], 12)
	copy(b[16:], "enUS")
	be32(b[20:], uint32(n))
	be32(b[24:], 28)
	for i, c := range u {
		binary.BigEndian.PutUint16(b[28+2*i:], c)
	}
	return b
}

func curveTag(c CurveSpec) []byte {
	if c.Type < 0 {
		b := make([]byte, 12)
		copy(b, "curv")
		return b
	}
	b := make([]byte, 12+4*len(c.Params))
	copy(b, "para")
	binary.BigEndian.PutUint16(b[8:], uint16(c.Type))
	for i, p := range c.Params {
		be32(b[12+4*i:], fix(p))
	}
	return b
}

// assemble writes a profile of ICC version major.minor from tags. Tags with
// identical data share one block, which keeps compact profiles small.
func assemble(major int, class, space, pcs string, intent uint32, tags []tagBlob) []byte {
	n := len(tags)
	off := 128 + 4 + 12*n
	type placed struct{ off, size int }
	var body []byte
	pos := make([]placed, n)
	seen := map[string]int{}
	for i, t := range tags {
		if o, ok := seen[string(t.data)]; ok {
			pos[i] = placed{o, len(t.data)}
			continue
		}
		o := off + len(body)
		seen[string(t.data)] = o
		pos[i] = placed{o, len(t.data)}
		body = append(body, t.data...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	b := make([]byte, off+len(body))
	be32(b[0:], uint32(len(b)))
	b[8] = byte(major)
	if major >= 4 {
		b[9] = 0x30
	} else {
		b[9] = 0x20
	}
	copy(b[12:], class)
	copy(b[16:], space)
	copy(b[20:], pcs)
	// Fixed date so identical input gives identical bytes.
	binary.BigEndian.PutUint16(b[24:], 2024)
	binary.BigEndian.PutUint16(b[26:], 1)
	binary.BigEndian.PutUint16(b[28:], 1)
	copy(b[36:], "acsp")
	be32(b[64:], intent)
	be32(b[68:], fix(D50[0]))
	be32(b[72:], fix(D50[1]))
	be32(b[76:], fix(D50[2]))
	be32(b[128:], uint32(n))
	for i, t := range tags {
		e := b[132+12*i:]
		copy(e, t.sig)
		be32(e[4:], uint32(pos[i].off))
		be32(e[8:], uint32(pos[i].size))
	}
	copy(b[off:], body)
	if major >= 4 {
		// Profile ID: MD5 of the profile with flags, intent and ID zeroed (ICC.1 clause 7.2.18).
		c := append([]byte(nil), b...)
		for i := 44; i < 48; i++ {
			c[i] = 0
		}
		for i := 64; i < 68; i++ {
			c[i] = 0
		}
		sum := md5.Sum(c)
		copy(b[84:], sum[:])
	}
	return b
}

// BuildMatrix writes a v4 RGB matrix/TRC display profile whose colorant
// columns are cols (D50-relative XYZ). A compact profile carries only the
// description, white point, colorants and one shared curve.
func BuildMatrix(desc string, cols Mat3, c CurveSpec, compact bool) []byte {
	tags := []tagBlob{{"desc", textTag(desc)}}
	if !compact {
		tags = append(tags, tagBlob{"cprt", textTag("CC0 1.0 Universal")})
	}
	tags = append(tags, tagBlob{"wtpt", xyzTag(D50)})
	for i, n := range []string{"rXYZ", "gXYZ", "bXYZ"} {
		tags = append(tags, tagBlob{n, xyzTag([3]float64{cols[0][i], cols[1][i], cols[2][i]})})
	}
	for _, n := range []string{"rTRC", "gTRC", "bTRC"} {
		tags = append(tags, tagBlob{n, curveTag(c)})
	}
	return assemble(4, "mntr", "RGB ", "XYZ ", 1, tags)
}

// BuildGray writes a v4 gray profile with one transfer curve.
func BuildGray(desc string, c CurveSpec) []byte {
	return assemble(4, "mntr", "GRAY", "XYZ ", 1, []tagBlob{
		{"desc", textTag(desc)}, {"cprt", textTag("CC0 1.0 Universal")},
		{"wtpt", xyzTag(D50)}, {"kTRC", curveTag(c)},
	})
}

// BuildLab writes the profile of CIE Lab (D50) as a device space: no tables.
func BuildLab(desc string) []byte {
	return assemble(4, "spac", "Lab ", "Lab ", 1, []tagBlob{
		{"desc", textTag(desc)}, {"cprt", textTag("CC0 1.0 Universal")}, {"wtpt", xyzTag(D50)},
	})
}

// Spec returns the curve of channel i as a CurveSpec when it is a gamma or
// parametric curve or the identity; ok is false for table curves.
func (c *Curve) Spec() (CurveSpec, bool) {
	switch c.kind {
	case curveIdentity:
		return Linear, true
	case curvePara:
		n := [5]int{1, 3, 4, 5, 7}[c.ptype]
		return CurveSpec{int(c.ptype), append([]float64(nil), c.p[:n]...)}, true
	}
	return CurveSpec{}, false
}
