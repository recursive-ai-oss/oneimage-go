package metafile_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/metafile"
)

// fillsEMF is a side by side picture whose n records each fill all of it.
func fillsEMF(side, n int) []byte {
	le := binary.LittleEndian
	rec := func(b []byte, t uint32, v ...int) []byte {
		b = le.AppendUint32(le.AppendUint32(b, t), uint32(8+4*len(v)))
		for _, x := range v {
			b = le.AppendUint32(b, uint32(x))
		}
		return b
	}
	b := rec(nil, 1, 0, 0, side-1, side-1, 0, 0, side*26, side*26, 0x464D4520, 0x10000, 0, 0, 1, 0, 0, 0, 1920, 1080, 508, 286)
	b = rec(b, 37, 0x80000004) // select the black brush
	for range n {
		b = rec(b, 43, 0, 0, side, side) // rectangle
	}
	b = rec(b, 14, 0, 16, 20)
	le.PutUint32(b[48:], uint32(len(b)))
	le.PutUint32(b[52:], uint32(n+3))
	return b
}

func TestPaintPasses(t *testing.T) {
	for _, c := range []struct {
		side, n, passes int
		refused         bool
	}{
		{4000, 40, 2, true},
		{64, 40, 2, false}, // within the free pixels
		{4000, 40, -1, false},
	} {
		if c.passes < 0 && testing.Short() {
			continue
		}
		d, err := metafile.Parse(fillsEMF(c.side, c.n), metafile.WithLimits(metafile.Limits{MaxPaintPasses: c.passes}))
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.Render()
		var le *oneimage.LimitError
		if got := errors.As(err, &le) && le.Limit == "painted pixels"; got != c.refused || (!c.refused && err != nil) {
			t.Errorf("%+v: error %v", c, err)
		}
	}
}
