// Package par runs independent ranges of work on several goroutines.
package par

import (
	"runtime"
	"sync"
)

// MinCost is the least estimated work (in simple operations) worth spreading
// over goroutines.
const MinCost = 1 << 16

// Rows calls fn over [0, n) split into contiguous ranges, on several
// goroutines when cost (an estimate of the total work) is large enough. The
// ranges never overlap, so as long as fn writes only inside its own range the
// result does not depend on the number of goroutines.
func Rows(n int, cost int64, fn func(lo, hi int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	if workers < 2 || cost < MinCost {
		fn(0, n)
		return
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo, hi := n*w/workers, n*(w+1)/workers
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(lo, hi)
		}()
	}
	wg.Wait()
}
