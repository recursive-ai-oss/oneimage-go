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

// active counts the helper goroutines a call has asked for and not yet seen
// finish. A call made from inside a range (a band that draws a shape, itself
// in bands) would otherwise ask for workers on top of the busy ones: it takes
// only the share of GOMAXPROCS that is still free.
var active atomic.Int64

// Task is work over a range of [0, n). Range must write only inside [lo, hi),
// so that the result does not depend on how many goroutines share the work.
type Task interface{ Range(lo, hi int) }

// Rows calls fn over [0, n) split into contiguous ranges, on at most workers
// goroutines (0 means runtime.GOMAXPROCS) when cost (an estimate of the total
// work) is large enough and cores are free. The ranges never overlap, so as
// long as fn writes only inside its own range the result does not depend on
// the number of goroutines.
func Rows(workers, n int, cost int64, fn func(lo, hi int)) {
	Run(workers, n, cost, funcTask(fn))
}

type funcTask func(lo, hi int)

func (f funcTask) Range(lo, hi int) { f(lo, hi) }

// Run is Rows for a Task. A caller that keeps its task between calls makes
// the whole call allocate nothing once the worker goroutines exist.
func Run(workers, n int, cost int64, t Task) {
	procs := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = procs
	}
	workers = min(workers, n, 1<<15)
	if workers >= 2 && cost >= MinCost {
		workers = min(workers, max(1, procs-int(active.Load())))
	}
	if workers < 2 || cost < MinCost {
		t.Range(0, n)
		return
	}
	j := getJob()
	j.task, j.n = t, n
	// remaining counts the chunks not yet finished, plus one for the caller
	// still being in its claim loop; whoever takes it to zero ends the wait.
	j.remaining.Store(int32(workers) + 1)
	gen := j.state.Load()>>32 + 1
	j.state.Store(gen<<32 | uint64(workers)<<16)
	helpers := startWorkers(workers - 1)
	sent := 0
	for i := 0; i < helpers; i++ {
		select {
		case tokens <- token{j, gen}:
			sent++
		default:
		}
	}
	active.Add(int64(sent))
	j.help(gen)
	if j.remaining.Add(-1) != 0 {
		<-j.done
	}
	active.Add(-int64(sent))
	j.task = nil
	putJob(j)
}

// job is one Run in flight. state packs the generation (high 32 bits), the
// number of chunks (next 16) and the next chunk to claim (low 16), so a token
// left in the queue after its run ended, or after the job was reused, claims
// nothing and reads nothing else of the job.
type job struct {
	task      Task
	n         int
	state     atomic.Uint64
	remaining atomic.Int32
	done      chan struct{}
}

// help claims and runs chunks of generation gen until none are left.
func (j *job) help(gen uint64) {
	for {
		s := j.state.Load()
		chunks, c := int(s>>16&0xffff), int(s&0xffff)
		if s>>32 != gen || c >= chunks {
			return
		}
		if !j.state.CompareAndSwap(s, s+1) {
			continue
		}
		// The claim succeeded in this generation, so the caller is still
		// waiting for this chunk and the job's fields are stable.
		t, lo, hi := j.task, j.n*c/chunks, j.n*(c+1)/chunks
		t.Range(lo, hi)
		if j.remaining.Add(-1) == 0 {
			j.done <- struct{}{}
		}
	}
}

type token struct {
	j   *job
	gen uint64
}

// tokens carries invitations to help a job. A full queue just means the
// caller does more of the work itself.
var tokens = make(chan token, 256)

var (
	poolMu  sync.Mutex
	started int
	free    []*job
)

func startWorkers(want int) int {
	max := runtime.GOMAXPROCS(0) - 1
	want = min(want, max)
	poolMu.Lock()
	for started < want {
		started++
		go worker()
	}
	poolMu.Unlock()
	return want
}

func worker() {
	for t := range tokens {
		t.j.help(t.gen)
	}
}

func getJob() *job {
	poolMu.Lock()
	defer poolMu.Unlock()
	if n := len(free); n > 0 {
		j := free[n-1]
		free = free[:n-1]
		return j
	}
	return &job{done: make(chan struct{}, 1)}
}

func putJob(j *job) {
	poolMu.Lock()
	if len(free) < 64 {
		free = append(free, j)
	}
	poolMu.Unlock()
}
