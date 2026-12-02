package main

import (
	"encoding/binary"
	"math"
)

type tagBlob struct {
	sig  string
	data []byte
}

func fix(v float64) uint32 { return uint32(int32(math.Round(v * 65536))) }

func xyzTag(v [3]float64) []byte {
	b := make([]byte, 20)
	copy(b, "XYZ ")
	for i := 0; i < 3; i++ {
		binary.BigEndian.PutUint32(b[8+4*i:], fix(v[i]))
	}
	return b
}

// descTag is the v2 textDescriptionType (ICC.1:2001-04 clause 6.5.17).
func descTag(s string) []byte {
	n := len(s) + 1
	b := make([]byte, 12+n+4+4+2+1+67)
	copy(b, "desc")
	binary.BigEndian.PutUint32(b[8:], uint32(n))
	copy(b[12:], s)
	return b
}

func textTag(s string) []byte {
	b := make([]byte, 8+len(s)+1)
	copy(b, "text")
	copy(b[8:], s)
	return b
}

// lut16 writes an mft2 table (ICC.1:2001-04 clause 6.5.10) with identity 2-entry
// input and output curves.
func lut16(in, out, grid int, clut []uint16) []byte {
	b := make([]byte, 52+2*2*in+2*len(clut)+2*2*out)
	copy(b, "mft2")
	b[8], b[9], b[10] = byte(in), byte(out), byte(grid)
	id := [9]float64{1, 0, 0, 0, 1, 0, 0, 0, 1}
	for i, v := range id {
		binary.BigEndian.PutUint32(b[12+4*i:], fix(v))
	}
	binary.BigEndian.PutUint16(b[48:], 2)
	binary.BigEndian.PutUint16(b[50:], 2)
	pos := 52
	for c := 0; c < in; c++ {
		binary.BigEndian.PutUint16(b[pos+2:], 65535)
		pos += 4
	}
	for _, v := range clut {
		binary.BigEndian.PutUint16(b[pos:], v)
		pos += 2
	}
	for c := 0; c < out; c++ {
		binary.BigEndian.PutUint16(b[pos+2:], 65535)
		pos += 4
	}
	return b
}

func writeProfile(paper [3]float64, a2b [][3]float64, b2a [][4]float64) []byte {
	var ac []uint16
	for _, l := range a2b {
		e := encodeLab(l)
		ac = append(ac, e[0], e[1], e[2])
	}
	var bc []uint16
	for _, c := range b2a {
		for _, v := range c {
			bc = append(bc, uint16(math.Round(math.Min(1, math.Max(0, v))*65535)))
		}
	}
	a := lut16(4, 3, a2bGrid, ac)
	b := lut16(3, 4, b2aGrid, bc)
	tags := []tagBlob{
		{"A2B0", a}, {"A2B1", a}, {"A2B2", a},
		{"B2A0", b}, {"B2A1", b}, {"B2A2", b},
		{"cprt", textTag("CC0 1.0 Universal")},
		{"desc", descTag("Generic CMYK (from FOGRA39 characterization data)")},
		{"wtpt", xyzTag(paper)},
	}
	return assemble(tags)
}

// assemble lays out a v2.4 output profile; tags with equal data share a block.
func assemble(tags []tagBlob) []byte {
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
	binary.BigEndian.PutUint32(b[0:], uint32(len(b)))
	b[8], b[9] = 2, 0x40
	copy(b[12:], "prtr")
	copy(b[16:], "CMYK")
	copy(b[20:], "Lab ")
	binary.BigEndian.PutUint16(b[24:], 2024)
	binary.BigEndian.PutUint16(b[26:], 1)
	binary.BigEndian.PutUint16(b[28:], 1)
	copy(b[36:], "acsp")
	binary.BigEndian.PutUint32(b[64:], 1)
	binary.BigEndian.PutUint32(b[68:], fix(d50[0]))
	binary.BigEndian.PutUint32(b[72:], fix(d50[1]))
	binary.BigEndian.PutUint32(b[76:], fix(d50[2]))
	binary.BigEndian.PutUint32(b[128:], uint32(n))
	for i, t := range tags {
		e := b[132+12*i:]
		copy(e, t.sig)
		binary.BigEndian.PutUint32(e[4:], uint32(pos[i].off))
		binary.BigEndian.PutUint32(e[8:], uint32(pos[i].size))
	}
	copy(b[off:], body)
	return b
}
