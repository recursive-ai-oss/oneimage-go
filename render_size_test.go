package oneimage

import (
	"errors"
	"testing"
)

func TestFitRenderSize(t *testing.T) {
	for _, c := range []struct {
		nw, nh   float64
		rw, rh   int
		ew, eh   int
		wantFail bool
	}{
		{40, 20, 0, 0, 40, 20, false},
		{40.2, 20.5, 0, 0, 41, 21, false},
		{40, 20, 100, 0, 100, 50, false},
		{40, 20, 0, 10, 20, 10, false},
		{40, 20, 7, 0, 7, 4, false},
		{40, 20, 9, 9, 9, 9, false},
		{1000, 1, 10, 0, 10, 1, false},
		{0, 0, 5, 0, 5, 5, false},
		{40, 20, -1, 0, 0, 0, true},
		{40, 20, 0, -3, 0, 0, true},
	} {
		w, h, err := FitRenderSize(c.nw, c.nh, c.rw, c.rh)
		if c.wantFail {
			if !errors.Is(err, ErrOperation) {
				t.Errorf("FitRenderSize(%v, %v, %d, %d) error = %v, want ErrOperation", c.nw, c.nh, c.rw, c.rh, err)
			}
			continue
		}
		if err != nil || w != c.ew || h != c.eh {
			t.Errorf("FitRenderSize(%v, %v, %d, %d) = %d, %d, %v; want %d, %d", c.nw, c.nh, c.rw, c.rh, w, h, err, c.ew, c.eh)
		}
	}
}
