package jbig2

import (
	"encoding/binary"
	"errors"
	"testing"
)

// halftoneStream is a page of one halftone region whose grid x grid cells all
// lie at its corner, each drawing a pw x pw pattern.
func halftoneStream(grid, pw int) []byte {
	be := binary.BigEndian
	seg := func(out []byte, num, typ byte, refs []byte, data []byte) []byte {
		out = append(out, 0, 0, 0, num, typ, byte(len(refs)<<5))
		out = append(append(out, refs...), 1)
		return append(be.AppendUint32(out, uint32(len(data))), data...)
	}
	words := func(v ...uint32) []byte {
		var b []byte
		for _, x := range v {
			b = be.AppendUint32(b, x)
		}
		return b
	}
	ones := func(n int) []byte {
		b := make([]byte, (n+7)/8)
		for i := range b {
			b[i] = 0xff
		}
		return b
	}
	s := seg(nil, 0, 48, nil, append(words(255, 255, 0, 0), 0, 0, 0))
	pattern := append([]byte{1, byte(pw), byte(pw)}, words(1)...)
	s = seg(s, 1, 16, []byte{}, append(pattern, ones(pw)...))
	region := append(append(words(255, 255, 0, 0), 0, 1), words(uint32(grid), uint32(grid), 0, 0, 0)...)
	return seg(s, 2, 22, []byte{1}, append(region, ones(grid)...))
}

// Patterns drawn over one another without end are refused.
func TestPlacedPixels(t *testing.T) {
	_, err := Decode(halftoneStream(64, 255), nil, &Limits{MaxPlacedPixels: 1 << 20})
	if !errors.Is(err, ErrLimit) {
		t.Errorf("error %v", err)
	}
	if _, err := Decode(halftoneStream(64, 255), nil, nil); err != nil {
		t.Errorf("within the limit: %v", err)
	}
	if _, err := Decode(halftoneStream(4096, 255), nil, nil); !errors.Is(err, ErrLimit) {
		t.Errorf("by default: %v", err)
	}
}
