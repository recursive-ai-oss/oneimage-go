package vp8

import (
	"bytes"
	"math/rand"
	"testing"
)

// refBoolWriter is the boolean encoder of RFC 6386 section 7.3, one bit of
// normalisation at a time.
type refBoolWriter struct{ boolWriter }

func (w *refBoolWriter) bit(prob uint8, v int) {
	split := 1 + (((w.rng - 1) * uint32(prob)) >> 8)
	if v != 0 {
		w.bottom += split
		w.rng -= split
	} else {
		w.rng = split
	}
	w.normalizeSlow()
}

func TestBoolWriterMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	for iter := 0; iter < 200; iter++ {
		a, b := newBoolWriter(), &refBoolWriter{*newBoolWriter()}
		n := 1 + rng.Intn(4000)
		skew := rng.Intn(4)
		for i := 0; i < n; i++ {
			p := uint8(1 + rng.Intn(255))
			if skew == 1 {
				p = uint8(250 + rng.Intn(6))
			} else if skew == 2 {
				p = uint8(1 + rng.Intn(6))
			}
			v := rng.Intn(2)
			if skew == 3 && rng.Intn(8) != 0 {
				v = 1
			}
			a.bit(p, v)
			b.bit(p, v)
		}
		if !bytes.Equal(a.finish(), b.finish()) {
			t.Fatalf("iteration %d: output differs from the reference encoder", iter)
		}
	}
}
