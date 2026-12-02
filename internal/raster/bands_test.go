package raster

import "testing"

// Every band holds exactly its edges: no spare capacity from growing by
// appends, which would double the memory of a shape with millions of edges.
func TestBandsAreExactlySized(t *testing.T) {
	var pts []float64
	for i := 0; i < 3000; i++ {
		pts = append(pts, float64(i%50)+1, float64(i%47)+1)
	}
	r, err := New(flatPoly(pts...), 64, 64, 8, NonZero, true)
	if err != nil {
		t.Fatal(err)
	}
	edges := 0
	for b, es := range r.bands {
		if cap(es) != len(es) {
			t.Errorf("band %d: capacity %d for %d edges", b, cap(es), len(es))
		}
		edges += len(es)
	}
	if edges < 3000 {
		t.Errorf("only %d edges kept", edges)
	}
}
