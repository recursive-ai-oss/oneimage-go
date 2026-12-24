package oneimage_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"recursiveai.org/go/oneimage"
)

// jpegManyScans builds a progressive gray file of side x side pixels with one DC scan and then
// ac scans that each end the band of all blocks with a few end-of-band runs, so that a scan of
// a few bytes still goes over the whole picture.
func jpegManyScans(side, ac int) []byte {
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
	out = seg(out, 0xC2, 8, byte(side>>8), byte(side), byte(side>>8), byte(side), 1, 1, 0x11, 0)
	out = seg(out, 0xC4, huff(0, 0)...)
	out = seg(out, 0xC4, huff(1, 0xE0)...) // end of band for 16384 blocks and more
	out = seg(out, 0xDA, 1, 1, 0, 0, 0, 0)
	blocks := (side / 8) * (side / 8)
	out = append(out, make([]byte, blocks/8)...)
	for range ac {
		out = seg(out, 0xDA, 1, 1, 0, 1, 63, 0)
		out = append(out, make([]byte, 8)...) // four times the code and 14 length bits of zero
	}
	return append(out, 0xFF, 0xD9)
}

func TestJPEGScanPassLimit(t *testing.T) {
	for _, c := range []struct {
		side, scans, max int
		ok               bool
	}{
		// 65536 blocks: the multiple decides.
		{2048, 100, 0, true},
		{2048, 101, 0, false},
		{2048, 101, 101, true},
		{2048, 1000, -1, true},
		{2048, 1000, 0, false},
		// 16384 blocks: 100 passes are below the 1<<22 blocks any file may cost.
		{1024, 256, 0, true},
		{1024, 257, 0, false},
		{1024, 257, 2, false},
		{64, 10000, 0, true},
	} {
		lim := oneimage.Limits{MaxJPEGScanPasses: c.max, MaxExpansionRatio: -1}
		_, err := oneimage.DecodeBytes(jpegManyScans(c.side, c.scans-1), oneimage.WithLimits(lim))
		if c.ok {
			if err != nil {
				t.Errorf("%+v: %v", c, err)
			}
			continue
		}
		var le *oneimage.LimitError
		if !errors.As(err, &le) || le.Limit != "scan passes" {
			t.Errorf("%+v: got %v, want the scan pass limit", c, err)
		}
	}
}
