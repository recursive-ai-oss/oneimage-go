package boolean

import (
	"errors"
	"testing"

	"recursiveai.org/go/oneimage/internal/geom"
)

// manyCrossing is n thin contours that all cross one another, as the outline
// of a stroke that runs over itself again and again does.
func manyCrossing(n int) *geom.Flat {
	var fl geom.Flat
	for i := range n {
		x0, x1 := float64(i*7919%1200), float64(i*104729%1200)
		start := len(fl.Pts) / 2
		fl.Pts = append(fl.Pts, x0, 0, x0+1, 0, x1+1, 700, x1, 700)
		fl.Figs = append(fl.Figs, geom.Fig{Start: start, End: start + 4, Closed: true})
	}
	return &fl
}

// An outline whose crossings grow with the square of its edges is given up
// before they are all found.
func TestResolveStrokeGivesUpOnCrossings(t *testing.T) {
	_, w, err := ResolveStroke(manyCrossing(2000))
	if !errors.Is(err, ErrLimit) || w.Crossings > StrokeCrossings+1 {
		t.Fatalf("got %d crossings and %v, want to give up after %d", w.Crossings, err, StrokeCrossings)
	}
	res, w, err := ResolveStroke(manyCrossing(20))
	if err != nil || len(res.Figs) == 0 || w.Crossings == 0 {
		t.Fatalf("a few crossings: %d contours, %+v, %v", len(res.Figs), w, err)
	}
}
