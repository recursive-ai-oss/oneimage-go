package vp8

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// parallelRows runs fn over [0, n) in contiguous ranges on several goroutines
// when the job is big enough to pay for them. The ranges never overlap, so
// the result is the same whatever the number of goroutines.
func parallelRows(workers, n int, cost int, fn func(lo, hi int)) {
	if workers < 1 {
		workers = runtime.GOMAXPROCS(0)
	}
	workers = min(workers, n)
	if workers < 2 || cost < 1<<16 {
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

// wavefront calls fn for every macroblock (mx, my) so that each call comes
// after the calls for (mx-1, my) and for (0..mx+1, my-1): the order the loop
// filter needs, since filtering a macroblock's top edge changes the bottom
// rows of the one above, which its right neighbour has already edited.
// Rows go to workers round-robin and a row waits on the progress of the row
// above. It falls back to raster order for small frames or one processor.
func wavefront(workers, mbw, mbh int, fn func(mx, my int)) {
	workers = wavefrontWorkers(workers, mbw, mbh)
	if workers < 2 || mbw*mbh < 256 {
		for my := 0; my < mbh; my++ {
			for mx := 0; mx < mbw; mx++ {
				fn(mx, my)
			}
		}
		return
	}
	progress := make([]atomic.Int32, mbh) // macroblocks finished in each row
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for my := w; my < mbh; my += workers {
				for mx := 0; mx < mbw; mx++ {
					if my > 0 {
						need := int32(min(mx+2, mbw))
						for progress[my-1].Load() < need {
							runtime.Gosched()
						}
					}
					fn(mx, my)
					progress[my].Store(int32(mx + 1))
				}
			}
		}()
	}
	wg.Wait()
}

// wavefrontWorkers is how many goroutines wavefront uses: each row starts two
// macroblocks behind the one above, so a worker beyond one per two columns has
// no row it can start.
func wavefrontWorkers(workers, mbw, mbh int) int {
	if workers < 1 {
		workers = runtime.GOMAXPROCS(0)
	}
	return max(1, min(workers, mbh, mbw/2+1))
}
