package oneimage

import (
	"bytes"
	"sync/atomic"
)

// Restart intervals (T.81 B.2.4.4, F.1.2.3) reset the DC predictors and end on
// a byte boundary followed by an RSTm marker, so the intervals of a baseline
// scan can be entropy-decoded side by side. The marker positions are found by
// a byte search first; any irregularity (a missing or misnumbered marker, an
// interval that errors) leaves the scan to the sequential decoder, which then
// reports exactly what it always reported.

// jpegRestartMinMCUs is the scan size below which the sequential path wins.
const jpegRestartMinMCUs = 2048

// jpegRestartBounds returns the byte ranges of the first n entropy-coded
// intervals starting at pos, and ok=false when the data does not hold n
// intervals separated by RST0..RST7 in sequence.
func jpegRestartBounds(data []byte, pos, n int) (starts, ends []int, ok bool) {
	starts = make([]int, 0, n)
	ends = make([]int, 0, n)
	starts = append(starts, pos)
	p := pos
	for len(ends) < n {
		i := bytes.IndexByte(data[p:], 0xFF)
		if i < 0 {
			p = len(data)
			break
		}
		p += i
		q := p + 1
		for q < len(data) && data[q] == 0xFF {
			q++
		}
		if q >= len(data) {
			p = len(data)
			break
		}
		m := data[q]
		switch {
		case m == 0:
			p = q + 1
		case m >= 0xD0 && m <= 0xD7:
			if int(m-0xD0) != (len(ends))&7 {
				return nil, nil, false
			}
			ends = append(ends, p)
			if len(ends) < n {
				starts = append(starts, q+1)
			}
			p = q + 1
		default:
			// Another marker ends the scan's data.
			goto done
		}
	}
done:
	if len(ends) < n {
		// The last interval runs to the marker (or end of file) found.
		ends = append(ends, p)
	}
	if len(ends) != n || len(starts) != n {
		return nil, nil, false
	}
	return starts, ends, true
}

// scanRestartParallel decodes a sequential Huffman scan interval by interval
// on several goroutines. It reports false, having changed nothing the
// sequential decoder does not rewrite, when the scan must take the sequential
// path.
func (d *jpegDec) scanRestartParallel(sc *jpegScan, mcuW, mcuH int, single bool) bool {
	total := mcuW * mcuH
	ri := d.restart
	if d.prog || d.arith || ri <= 0 || total < jpegRestartMinMCUs || ri >= total {
		return false
	}
	n := (total + ri - 1) / ri
	if n < 2 {
		return false
	}
	starts, ends, ok := jpegRestartBounds(d.data, d.pos, n)
	if !ok {
		return false
	}
	var failed atomic.Bool
	parallelRows(d.par, n, int64(total)*64, func(lo, hi int) {
		w := jpegRestartWorker{d: d, sc: sc}
		for i := lo; i < hi && !failed.Load(); i++ {
			if !w.interval(i, n, starts[i], ends[i], mcuW, total, single) {
				failed.Store(true)
				return
			}
		}
	})
	if failed.Load() {
		return false
	}
	d.pos = ends[n-1]
	for _, c := range sc.comps {
		c.scanID++
	}
	d.scans++
	return true
}

// jpegRestartWorker holds one goroutine's decoding state: the predictors and
// block buffer that a sequential scan keeps in the components and the scan.
type jpegRestartWorker struct {
	d    *jpegDec
	sc   *jpegScan
	pred [4]int
	blk  [64]int16
}

// interval decodes restart interval i (of n) from data[start:end]; false means
// the interval is not clean and the scan has to be redone sequentially.
func (w *jpegRestartWorker) interval(i, n, start, end, mcuW, total int, single bool) bool {
	d, sc := w.d, w.sc
	r := jpegBits{data: d.data[start:end:end]}
	w.pred = [4]int{}
	m0 := i * d.restart
	m1 := min(m0+d.restart, total)
	for mcu := m0; mcu < m1; mcu++ {
		my, mx := mcu/mcuW, mcu%mcuW
		if mx == 0 && d.cancelled() != nil {
			return false // the sequential pass reports the cancellation
		}
		if single {
			if !w.block(&r, 0, sc.comps[0], mx, my) {
				return false
			}
		} else {
			for si, c := range sc.comps {
				for v := 0; v < c.v; v++ {
					for h := 0; h < c.h; h++ {
						if !w.block(&r, si, c, mx*c.h+h, my*c.v+v) {
							return false
						}
					}
				}
			}
		}
		if r.overrun() {
			return false
		}
	}
	if i < n-1 {
		// The sequential decoder wants the interval used up to the marker.
		if r.n-r.fake >= 8 || (r.marker == 0 && r.pos < len(r.data)) {
			return false
		}
	}
	return true
}

// block decodes one baseline block (T.81 F.2.2) and runs its inverse DCT.
func (w *jpegRestartWorker) block(r *jpegBits, si int, c *jpegComp, bx, by int) bool {
	d, sc := w.d, w.sc
	blk := &w.blk
	*blk = [64]int16{}
	t, ok := r.decode(&d.dcHuff[sc.dcT[si]])
	if !ok || t > 15 {
		return false
	}
	if t != 0 {
		w.pred[si] += jpegExtend(r.bits(t), t)
	}
	blk[0] = int16(w.pred[si])
	ac := &d.acHuff[sc.acT[si]]
	last := 0
	for k := 1; k < 64; {
		rs, ok := r.decode(ac)
		if !ok {
			return false
		}
		s, run := rs&15, rs>>4
		if s == 0 {
			if run != 15 {
				break
			}
			k += 16
			continue
		}
		k += run
		if k > 63 {
			return false
		}
		blk[jpegNatural[k]] = int16(jpegExtend(r.bits(s), s))
		last = k
		k++
	}
	if bx < c.nbx0 || bx >= c.nbx1 || by < c.nby0 || by >= c.nby1 {
		return true
	}
	d.transform(c, bx, by, blk, last)
	return true
}
