package par

import (
	"runtime"
	"sync/atomic"
	"testing"
)

type countTask struct{ hits []atomic.Int32 }

func (c *countTask) Range(lo, hi int) {
	for i := lo; i < hi; i++ {
		c.hits[i].Add(1)
	}
}

// Every index is visited exactly once, whatever the split.
func TestRunVisitsEachIndexOnce(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(6))
	for _, n := range []int{1, 2, 3, 7, 64, 1000} {
		for _, workers := range []int{0, 1, 2, 5, 100} {
			c := &countTask{hits: make([]atomic.Int32, n)}
			Run(workers, n, MinCost, c)
			for i := range c.hits {
				if c.hits[i].Load() != 1 {
					t.Fatalf("n=%d workers=%d: index %d visited %d times", n, workers, i, c.hits[i].Load())
				}
			}
		}
	}
}

type nestTask struct {
	inner *countTask
	seen  atomic.Int32
}

func (n *nestTask) Range(lo, hi int) {
	for i := lo; i < hi; i++ {
		Run(0, len(n.inner.hits), MinCost, n.inner)
		n.seen.Add(1)
	}
}

// A range that itself spreads work cannot starve: every caller does its own
// share, so the outer ranges finish even when every helper is busy.
func TestRunNestedCompletes(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	n := &nestTask{inner: &countTask{hits: make([]atomic.Int32, 50)}}
	Run(0, 40, MinCost, n)
	if n.seen.Load() != 40 {
		t.Fatalf("ran %d outer indices, want 40", n.seen.Load())
	}
	for i := range n.inner.hits {
		if n.inner.hits[i].Load() != 40 {
			t.Fatalf("inner index %d visited %d times, want 40", i, n.inner.hits[i].Load())
		}
	}
}

// Spreading work over goroutines allocates nothing once the workers exist.
func TestRunAllocatesNothing(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector allocates for itself")
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	c := &countTask{hits: make([]atomic.Int32, 64)}
	Run(0, 64, MinCost, c) // start the workers
	if n := testing.AllocsPerRun(100, func() { Run(0, 64, MinCost, c) }); n != 0 {
		t.Fatalf("%v allocations per Run, want 0", n)
	}
}
