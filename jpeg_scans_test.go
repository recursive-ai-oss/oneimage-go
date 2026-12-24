package oneimage_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"recursiveai.org/go/oneimage"
)

// jpegManyScans builds a progressive 64x64 gray file with one DC scan and then
// ac scans that each end the band of all 64 blocks at once, so that a scan of
// a few bytes still goes over the whole picture.
func jpegManyScans(ac int) []byte {
	seg := func(out []byte, marker byte, body ...byte) []byte {
		out = append(out, 0xFF, marker)
		out = binary.BigEndian.AppendUint16(out, uint16(len(body)+2))
		return append(out, body...)
	}
	huff := func(class, symbol byte) []byte {
		b := make([]byte, 18)
		b[0], b[1], b[17] = class<<4, 1, symbol // one code, one bit long
		return b
	}
	out := []byte{0xFF, 0xD8}
	q := make([]byte, 65)
	for i := 1; i < len(q); i++ {
		q[i] = 16
	}
	out = seg(out, 0xDB, q...)
	out = seg(out, 0xC2, 8, 0, 64, 0, 64, 1, 1, 0x11, 0)
	out = seg(out, 0xC4, huff(0, 0)...)
	out = seg(out, 0xC4, huff(1, 0x60)...) // end of band for 64 blocks and more
	out = seg(out, 0xDA, 1, 1, 0, 0, 0, 0)
	out = append(out, make([]byte, 8)...)
	for range ac {
		out = seg(out, 0xDA, 1, 1, 0, 1, 63, 0)
		out = append(out, 0x01) // the code, six length bits of zero, padding
	}
	return append(out, 0xFF, 0xD9)
}

func TestJPEGScanPassLimit(t *testing.T) {
	for _, c := range []struct {
		scans, max int
		ok         bool
	}{
		{100, 0, true},
		{101, 0, false},
		{10000, 0, false},
		{101, 101, true},
		{10000, -1, true},
		{3, 2, false},
	} {
		_, err := oneimage.DecodeBytes(jpegManyScans(c.scans-1), oneimage.WithLimits(oneimage.Limits{MaxScanPasses: c.max}))
		if c.ok {
			if err != nil {
				t.Errorf("%d scans, limit %d: %v", c.scans, c.max, err)
			}
			continue
		}
		var le *oneimage.LimitError
		if !errors.As(err, &le) || le.Limit != "scan passes" || le.Value != le.Max+1 {
			t.Errorf("%d scans, limit %d: got %v, want the scan pass limit at the first pass too many", c.scans, c.max, err)
		}
	}
}
