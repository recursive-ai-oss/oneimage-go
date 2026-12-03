// Package par runs independent ranges of work on several goroutines.
package par

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// MinCost is the least estimated work (in simple operations) worth spreading
// over goroutines.
const MinCost = 1 << 16

// active counts the goroutines Rows has started and not yet finished. A call
// made from inside one of them (a band that draws a shape, itself in bands)
// would otherwise start its workers on top of the busy ones: it takes only
// the share of GOMAXPROCS that is still free.
var active atomic.Int64

// Rows calls fn over [0, n) split into contiguous ranges, on at most workers
// goroutines (0 means runtime.GOMAXPROCS) when cost (an estimate of the total
// work) is large enough and cores are free. The ranges never overlap, so as
// long as fn writes only inside its own range the result does not depend on
// the number of goroutines.
func Rows(workers, n int, cost int64, fn func(lo, hi int)) {
	procs := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = procs
	}
	workers = min(workers, n)
	if workers >= 2 && cost >= MinCost {
		workers = min(workers, max(1, procs-int(active.Load())))
	}
	if workers < 2 || cost < MinCost {
		fn(0, n)
		return
	}
	active.Add(int64(workers))
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo, hi := n*w/workers, n*(w+1)/workers
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer active.Add(-1)
			fn(lo, hi)
		}()
	}
	wg.Wait()
}
