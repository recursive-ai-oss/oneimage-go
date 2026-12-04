package pdf

import (
	"errors"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
	"recursiveai.org/go/oneimage/internal/shape"
)

// Plain fills and strokes (one colour, normal blend, no soft mask) are not
// painted when the interpreter asks for them. They wait in a queue, and the
// queue is worked off before anything else touches the surface:
//
//   - the outlines of the queued shapes are flattened, stroked, merged and
//     sorted into raster bands on several goroutines, a shape each;
//   - the bands of the page are then painted on several goroutines, a band
//     each, and every band takes the shapes in the order they were drawn.
//
// A pixel belongs to one band and gets its shapes in drawing order, so the
// result does not depend on how many goroutines there are or how they were
// scheduled.

const (
	// batchStripRows is the height of a raster band, and so the unit of
	// painting work. A shape's edges are cut at band boundaries, so smaller
	// strips balance better and larger ones cut fewer edges.
	batchStripRows = 64
	// batchMaxJobs is how many shapes wait in the queue.
	batchMaxJobs = 128
	// batchMaxPoints bounds the input points the queue holds on to.
	batchMaxPoints = 1 << 20
	// batchEdgeBudget is the edges a wave keeps in memory at once (32 bytes
	// each); shapes past it wait for the next wave.
	batchEdgeBudget = 1 << 21
	// batchMaxWorkers is the most goroutines a page uses.
	batchMaxWorkers = 8
)

// shapeJob is one queued fill or stroke.
type shapeJob struct {
	g      geom.Path   // the path in user space
	m      geom.Matrix // user space to frame pixels
	rule   raster.Rule
	stroke bool
	style  geom.Style

	p    paint // always a solid colour
	clip clipMask
	surf *surface

	r        *raster.Rasterizer // set when the shape covers pixels
	err      error
	prepared bool
}

// batchWorker is the buffers one goroutine keeps from wave to wave.
type batchWorker struct {
	sc  shape.Scratch
	rz  raster.Scratch
	cov []float32
	col []float32
}

// batchable reports whether a shape painted with p can wait in the queue.
func (d *pageDevice) batchable(p *paint) bool {
	return d.err == nil && (p.src == nil || concurrentSource(p.src)) && p.simple() && !d.g.special
}

// concurrentSource reports whether the colours of s can be asked for by
// several goroutines at once: it only reads what it was made from.
func concurrentSource(s rowSource) bool {
	switch s.(type) {
	case *pictureSource:
		return true
	}
	return false
}

// queueShape adds j, to be painted with p under the clip in force.
func (d *pageDevice) queueShape(j shapeJob, p *paint) {
	c := d.topClip()
	if c.box.Empty() {
		return
	}
	j.p, j.clip, j.surf = *p, *c, d.surf
	d.jobs = append(d.jobs, j)
	d.jobPoints += len(j.g.Pts)
	if len(d.jobs) >= batchMaxJobs || d.jobPoints >= batchMaxPoints {
		d.startShapes()
	}
}

// workerCount is the goroutines this page paints with: the call's parallelism
// ([oneimage.WithParallelism]), at most batchMaxWorkers.
func (d *pageDevice) workerCount() int { return max(1, min(d.cfg.parallel, batchMaxWorkers)) }

// startShapes hands the queued shapes to goroutines that paint them while the
// interpreter goes on, after the previous batch is done (the shapes of one
// batch come after those of the batches before it).
func (d *pageDevice) startShapes() {
	d.waitShapes()
	if len(d.jobs) == 0 {
		return
	}
	jobs := d.jobs
	d.jobs, d.jobPoints = nil, 0
	done := make(chan error, 1)
	d.pending = done
	go func() { done <- d.paintQueued(jobs) }()
}

// waitShapes waits for the batch under way and records its error.
func (d *pageDevice) waitShapes() {
	if d.pending == nil {
		return
	}
	err := <-d.pending
	d.pending = nil
	if err != nil {
		d.fail(err)
	}
}

// flushShapes paints the queued shapes and returns when every one is on the
// surface. Everything that reads or writes the surface calls it first.
func (d *pageDevice) flushShapes() {
	d.startShapes()
	d.waitShapes()
}

// paintQueued paints jobs wave by wave and returns the first limit error.
func (d *pageDevice) paintQueued(jobs []shapeJob) error {
	for len(jobs) > 0 {
		n, err := d.batchWave(jobs)
		if err != nil {
			return err
		}
		jobs = jobs[n:]
	}
	return nil
}

// batchWave prepares and paints a first part of jobs, and returns how many it
// took (at least one).
func (d *pageDevice) batchWave(jobs []shapeJob) (int, error) {
	nw := min(d.workerCount(), len(jobs))
	for len(d.workers) < nw {
		d.workers = append(d.workers, &batchWorker{})
	}
	workers := d.workers[:nw]

	// Prepare: one shape at a time per goroutine, in order of claiming.
	var next, edges atomic.Int64
	var over atomic.Bool
	run(nw, func(w int) {
		wk := workers[w]
		for {
			i := int(next.Add(1)) - 1
			if i >= len(jobs) {
				return
			}
			// Past the edge budget only the first shape of the wave is made.
			if i > 0 && over.Load() {
				continue
			}
			j := &jobs[i]
			d.prepareShape(j, wk)
			j.prepared = true
			if j.r != nil && edges.Add(int64(j.r.Edges())) > batchEdgeBudget {
				over.Store(true)
			}
		}
	})
	k := 0
	for k < len(jobs) && jobs[k].prepared {
		k++
	}
	for i := k; i < len(jobs); i++ {
		if r := jobs[i].r; r != nil {
			r.Release()
		}
		jobs[i].r, jobs[i].err, jobs[i].prepared = nil, nil, false
	}
	stop := -1
	for i := 0; i < k; i++ {
		if jobs[i].err != nil {
			stop = i
			break
		}
	}
	paintJobs := jobs[:k]
	if stop >= 0 {
		paintJobs = jobs[:stop]
	}
	paintShapes(paintJobs, workers)
	for i := 0; i < k; i++ {
		if r := jobs[i].r; r != nil {
			r.Release()
			jobs[i].r = nil
		}
	}
	if stop >= 0 {
		return len(jobs), jobs[stop].err
	}
	return k, nil
}

// prepareShape builds the rasteriser of j.
func (d *pageDevice) prepareShape(j *shapeJob, wk *batchWorker) {
	var fl geom.Flat
	var err error
	if j.stroke {
		fl, err = shape.StrokeFlat(j.g, j.style, j.m, flatTolerance, d.w, d.h, 1, &wk.sc)
	} else {
		fl, err = shape.FillFlat(j.g, j.m, flatTolerance, d.w, d.h, &wk.sc)
	}
	if err != nil || len(fl.Figs) == 0 {
		return
	}
	r, err := raster.New(&fl, d.w, d.h, batchStripRows, j.rule, true)
	if err != nil {
		if errors.Is(err, raster.ErrTooLarge) {
			j.err = limitErr("edges of one shape", 0, raster.MaxEdges)
		}
		return
	}
	if r.Empty() {
		r.Release()
		return
	}
	j.r = r
	wk.sc.Trim(1 << 18)
	j.g = geom.Path{}
}

// paintShapes paints the prepared shapes of jobs, band by band.
func paintShapes(jobs []shapeJob, workers []*batchWorker) {
	first, end := -1, -1
	for i := range jobs {
		if jobs[i].r == nil {
			continue
		}
		f, e := jobs[i].r.Bands()
		if first < 0 || f < first {
			first = f
		}
		end = max(end, e)
	}
	if first < 0 {
		return
	}
	nw := min(len(workers), end-first)
	var next atomic.Int64
	next.Store(int64(first))
	run(nw, func(w int) {
		wk := workers[w]
		for {
			b := int(next.Add(1)) - 1
			if b >= end {
				return
			}
			for i := range jobs {
				paintBand(&jobs[i], b, wk)
			}
		}
	})
}

// paintBand paints band b of the shape j.
func paintBand(j *shapeJob, b int, wk *batchWorker) {
	if j.r == nil {
		return
	}
	if f, e := j.r.Bands(); b < f || b >= e {
		return
	}
	bh := j.r.BH
	box := j.clip.box
	if box.Max.Y <= b*bh || box.Min.Y >= (b+1)*bh {
		return
	}
	// A copy shares the edges, which are only read, and takes the worker's
	// buffers for the rows it computes.
	rc := *j.r
	rc.ResetScratch()
	rc.SetScratch(wk.rz)
	need := bh * (rc.X1 - rc.X0)
	if cap(wk.cov) < need {
		wk.cov = make([]float32, need)
	}
	s, p := j.surf, &j.p
	coverageBand(&rc, b, box, j.clip.mask, wk.cov[:need], func(y, x0 int, cov []float32, live, full []uint64) {
		o := ((y-s.oy)*s.w + x0 - s.ox) * 4
		row := s.pix[o : o+len(cov)*4]
		if p.src == nil {
			compositeSolid(row, cov, p, live, full)
			return
		}
		if cap(wk.col) < 4*len(cov) {
			wk.col = make([]float32, 4*len(cov))
		}
		compositeSource(row, cov, wk.col[:4*len(cov)], y, x0, p)
	})
	wk.rz = rc.Scratch()
}

// run calls fn(0..n-1), each on a goroutine of its own (the last on the
// caller's), and waits for all of them.
func run(n int, fn func(w int)) {
	if n <= 1 {
		fn(0)
		return
	}
	var wg sync.WaitGroup
	for w := 1; w < n; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(w)
		}()
	}
	fn(0)
	wg.Wait()
}
