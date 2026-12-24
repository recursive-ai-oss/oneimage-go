package oneimage

import "testing"

// A refinement scan costs one step per block of an end-of-band run that has
// nothing to refine, and none per coefficient: the run is passed over up to
// the next block with a non-zero coefficient in the band or the next restart
// interval.
func TestJPEGSkipEndOfBandRun(t *testing.T) {
	c := &jpegComp{pbw: 101, nz: make([]uint64, 101*100)}
	c.nz[7*101+3] = 1 << 5 // block 703 of a scan 100 blocks wide
	c.nz[9*101] = 1 << 40  // block 900, outside the band below
	for _, k := range []struct {
		ah, ri, from, run, stop int
	}{
		{ah: 0, from: 1, run: 32767, stop: 10000},
		{ah: 1, from: 1, run: 32767, stop: 703},
		{ah: 1, from: 704, run: 32767, stop: 10000},
		{ah: 1, from: 704, run: 50, stop: 754},
		{ah: 1, ri: 64, from: 1, run: 32767, stop: 64},
		{ah: 1, ri: 64, from: 64, run: 32767, stop: 64},
	} {
		sc := &jpegScan{comps: []*jpegComp{c}, ss: 1, se: 20, ah: k.ah, eobrun: k.run}
		stop := sc.skipRun(k.from, 10000, k.ri, 100)
		if stop != k.stop || sc.eobrun != k.run-(stop-k.from) {
			t.Errorf("%+v: stopped at %d with %d left of the run", k, stop, sc.eobrun)
		}
	}
}
