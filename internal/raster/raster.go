// Package raster turns flattened outlines into coverage: exact-area
// anti-aliased coverage (the signed-area accumulation method) or the
// pixel-centre inside test, with the non-zero and even-odd rules.
package raster

import (
	"errors"
	"math"
	"slices"
	"sync"

	"recursiveai.org/go/oneimage/internal/geom"
)

// Rule is a fill rule.
type Rule uint8

// Fill rules.
const (
	NonZero Rule = iota
	EvenOdd
)

// ErrTooLarge is returned when a shape needs more edges than the bound.
var ErrTooLarge = errors.New("raster: shape exceeds the edge bound")

// MaxEdges bounds the edges one rasterizer holds after clipping and band
// splitting.
const MaxEdges = 1 << 25

type edge struct{ x0, y0, x1, y1 float64 }

// Rasterizer holds the clipped, band-sorted edges of one shape. Rows are
// produced band by band so memory stays proportional to the shape's width,
// not to the canvas.
type Rasterizer struct {
	W, H           int
	X0, Y0, X1, Y1 int // pixel bounds of the coverage (empty when X1 <= X0)
	BH             int // band height; bands are aligned to multiples of BH
	rule           Rule
	aa             bool
	bands          [][]edge // indexed by band number minus first
	backing        []edge   // the memory the bands are cut from
	counts         []int    // per band, while the first (counting) pass runs
	bandsMem       [][]edge // storage of bands and counts, kept across Reset
	countsMem      []int
	counting       bool
	firstBand      int
	acc            []float64
	xs             []xing
	live           []uint64
	nbw            int
	nlive          int // words of liveness bits; the full-block bits follow them
	liveOK         bool
}

type xing struct {
	x float64
	d int
}

// New clips the figures of fl (device coordinates, every figure treated as
// closed) to a w by h canvas and sorts the edges into bands of bh rows.
func New(fl *geom.Flat, w, h, bh int, rule Rule, aa bool) (*Rasterizer, error) {
	r := new(Rasterizer)
	if err := r.Reset(fl, w, h, bh, rule, aa); err != nil {
		return nil, err
	}
	return r, nil
}

// Reset is New into an existing rasterizer, which keeps the memory of its
// earlier shapes for this one: a caller that fills many small shapes in turn
// allocates only when one outgrows the last. The rasterizer must not be in use
// by another goroutine, and copies of it made before are invalid afterwards.
// On an error r holds nothing useful.
func (r *Rasterizer) Reset(fl *geom.Flat, w, h, bh int, rule Rule, aa bool) error {
	bandsMem, countsMem, backing := r.bandsMem, r.countsMem, r.backing[:0]
	*r = Rasterizer{W: w, H: h, BH: bh, rule: rule, aa: aa, bandsMem: bandsMem, countsMem: countsMem, backing: backing}
	if w <= 0 || h <= 0 || bh <= 0 {
		return nil
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i := 0; i+1 < len(fl.Pts); i += 2 {
		x, y := fl.Pts[i], fl.Pts[i+1]
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	if !(minX <= maxX) {
		return nil
	}
	fw, fh := float64(w), float64(h)
	if maxX <= 0 || minX >= fw || maxY <= 0 || minY >= fh {
		// wholly outside: nothing, except that a shape left of the canvas can
		// still only cover pixels to its right, which it does not reach
		return nil
	}
	r.X0 = int(math.Floor(math.Max(0, minX)))
	r.X1 = int(math.Ceil(math.Min(fw, maxX)))
	r.Y0 = int(math.Floor(math.Max(0, minY)))
	r.Y1 = int(math.Ceil(math.Min(fh, maxY)))
	if r.X1 <= r.X0 || r.Y1 <= r.Y0 {
		r.X1, r.Y1 = r.X0, r.Y0
		return nil
	}
	r.firstBand = r.Y0 / bh
	nb := (r.Y1-1)/bh - r.firstBand + 1
	if cap(r.bandsMem) < nb {
		r.bandsMem = make([][]edge, nb)
	}
	r.bands = r.bandsMem[:nb]
	clear(r.bands)
	// Two passes: the first only counts the edges of each band, so the second
	// fills slices of exactly the right size. Growing them by appends would
	// hold up to twice the memory of a shape with millions of edges.
	if cap(r.countsMem) < nb {
		r.countsMem = make([]int, nb)
	}
	r.counts = r.countsMem[:nb]
	clear(r.counts)
	r.counting = true
	for pass := 0; pass < 2; pass++ {
		total := 0
		for _, f := range fl.Figs {
			pts := fl.Points(f)
			n := len(pts) / 2
			if n < 2 {
				continue
			}
			px, py := pts[2*n-2], pts[2*n-1]
			for i := 0; i < n; i++ {
				x, y := pts[2*i], pts[2*i+1]
				if err := r.add(px, py, x, y, &total); err != nil {
					return err
				}
				px, py = x, y
			}
		}
		if pass == 0 {
			// One block for every band, cut into the exact sizes counted.
			sum := 0
			for _, n := range r.counts {
				sum += n
			}
			if cap(r.backing) >= sum {
				r.backing = r.backing[:sum]
			} else {
				r.backing = getEdges(sum)
			}
			off := 0
			for b, n := range r.counts {
				r.bands[b] = r.backing[off : off : off+n]
				off += n
			}
			r.counting = false
			r.counts = nil
		}
	}
	return nil
}

// add clips one edge to the canvas (x folded onto the left border, dropped
// beyond the right one) and appends the pieces to their bands.
func (r *Rasterizer) add(x0, y0, x1, y1 float64, total *int) error {
	if y0 == y1 {
		return nil
	}
	fw, fh := float64(r.W), float64(r.H)
	// clip in y to the canvas
	if y0 < 0 || y0 > fh || y1 < 0 || y1 > fh {
		if (y0 <= 0 && y1 <= 0) || (y0 >= fh && y1 >= fh) {
			return nil
		}
		ox, oy, dx, dy := x0, y0, x1-x0, y1-y0
		if y0 < 0 {
			x0, y0 = ox+dx*(0-oy)/dy, 0
		} else if y0 > fh {
			x0, y0 = ox+dx*(fh-oy)/dy, fh
		}
		if y1 < 0 {
			x1, y1 = ox+dx*(0-oy)/dy, 0
		} else if y1 > fh {
			x1, y1 = ox+dx*(fh-oy)/dy, fh
		}
		if y0 == y1 {
			return nil
		}
	}
	// split in x at 0 and at W
	type piece struct{ x0, y0, x1, y1 float64 }
	var buf [3]piece
	ps := buf[:0]
	// The cuts are taken in the order the edge meets them: an edge running
	// left has to meet the right border first, or its first piece would
	// span the whole canvas and keep a slope it does not have.
	cuts := [2]float64{0, fw}
	if x1 < x0 {
		cuts = [2]float64{fw, 0}
	}
	cx0, cy0 := x0, y0
	for _, c := range cuts {
		if (cx0 < c && x1 > c) || (cx0 > c && x1 < c) {
			t := (c - cx0) / (x1 - cx0)
			cy := cy0 + (y1-cy0)*t
			ps = append(ps, piece{cx0, cy0, c, cy})
			cx0, cy0 = c, cy
		}
	}
	ps = append(ps, piece{cx0, cy0, x1, y1})
	for _, p := range ps {
		// pieces lie wholly on one side of each cut now
		mx := (p.x0 + p.x1) / 2
		if mx >= fw {
			continue
		}
		a, b, c, d := p.x0, p.y0, p.x1, p.y1
		if mx <= 0 {
			a, c = 0, 0
		} else {
			a, c = math.Min(math.Max(a, 0), fw), math.Min(math.Max(c, 0), fw)
		}
		if err := r.addToBands(a, b, c, d, total); err != nil {
			return err
		}
	}
	return nil
}

func (r *Rasterizer) addToBands(x0, y0, x1, y1 float64, total *int) error {
	if y0 == y1 {
		return nil
	}
	// Cut the edge walking downwards; an upward edge keeps its direction by
	// storing every piece reversed (the winding comes from the direction).
	up := y0 > y1
	if up {
		x0, y0, x1, y1 = x1, y1, x0, y0
	}
	bh := float64(r.BH)
	b0 := int(y0/bh) - r.firstBand
	b1 := int(y1/bh) - r.firstBand
	if y1 == math.Floor(y1/bh)*bh && b1 > b0 {
		b1-- // ends exactly on a band boundary
	}
	b0 = max(b0, 0)
	b1 = min(b1, len(r.bands)-1)
	put := func(b int, ax, ay, bx, by float64) error {
		if *total++; *total > MaxEdges {
			return ErrTooLarge
		}
		if r.counting {
			r.counts[b]++
			return nil
		}
		if up {
			ax, ay, bx, by = bx, by, ax, ay
		}
		r.bands[b] = append(r.bands[b], edge{ax, ay, bx, by})
		return nil
	}
	if b0 == b1 {
		return put(b0, x0, y0, x1, y1)
	}
	dx, dy := x1-x0, y1-y0
	cx, cy := x0, y0
	for b := b0; b <= b1; b++ {
		ey, ex := y1, x1
		if b != b1 {
			ey = float64(b+1+r.firstBand) * bh
			ex = x0 + dx*(ey-y0)/dy
		}
		if err := put(b, cx, cy, ex, ey); err != nil {
			return err
		}
		cx, cy = ex, ey
	}
	return nil
}

// edgePool keeps the edge blocks of released rasterisers for the next shapes.
// A block is written before it is read, so reuse changes no result.
var edgePool sync.Pool

// maxPooledEdges bounds the block kept for reuse (8 MiB), so one huge shape
// does not leave its memory behind.
const maxPooledEdges = 1 << 18

func getEdges(n int) []edge {
	if n == 0 {
		return nil
	}
	if v, ok := edgePool.Get().(*[]edge); ok {
		if cap(*v) >= n {
			return (*v)[:n]
		}
		edgePool.Put(v)
	}
	return make([]edge, n)
}

// Release hands the rasteriser's edge memory back for reuse by later shapes.
// The rasteriser, and any copy of it, must not be used afterwards; one that
// is never released is simply left to the garbage collector.
func (r *Rasterizer) Release() {
	if c := r.backing; cap(c) > 0 && cap(c) <= maxPooledEdges {
		edgePool.Put(&c)
	}
	r.backing, r.bands, r.bandsMem = nil, nil, nil
}

// Edges is the number of edges the rasteriser holds after clipping and band
// splitting: a measure of the memory it keeps.
func (r *Rasterizer) Edges() int { return len(r.backing) }

// Empty reports whether the shape covers no pixel of the canvas.
func (r *Rasterizer) Empty() bool { return r.X1 <= r.X0 || r.Y1 <= r.Y0 }

// Bands returns the first and one-past-last band numbers with coverage.
func (r *Rasterizer) Bands() (first, end int) {
	if r.Empty() {
		return 0, 0
	}
	return r.firstBand, r.firstBand + len(r.bands)
}

// Rows computes the coverage of band b into dst and returns the pixel rows
// [y0, y1) it holds. dst must have (X1-X0) * BH elements; row k of the band
// starts at k*(X1-X0). Values are 0..1. A band without edges yields zeros.
func (r *Rasterizer) Rows(b int, dst []float32) (y0, y1 int) {
	nw := r.X1 - r.X0
	y0 = max(b*r.BH, r.Y0)
	y1 = min((b+1)*r.BH, r.Y1)
	rows := y1 - y0
	if rows <= 0 {
		return y0, y0
	}
	out := dst[:rows*nw]
	clear(out)
	edges := r.bands[b-r.firstBand]
	r.liveOK = false
	if len(edges) == 0 {
		if r.aa {
			r.ensureLive(rows, (((nw+2)+1<<BlockShift-1)>>BlockShift+63)>>6)
		}
		return
	}
	if r.aa {
		r.rowsAA(edges, y0, rows, nw, out)
	} else {
		r.rowsCentre(edges, y0, rows, nw, out)
	}
	return
}

// BlockShift is the log2 of the number of columns one liveness bit covers.
const BlockShift = 5

// rowsAA accumulates signed areas into a difference array per row and sums
// them into coverage. The array stays all zero between calls: only the blocks
// of columns an edge touched are summed cell by cell and cleared again, and
// the stretches between them are constant (zero, or the coverage the last
// edge left behind), so a sparse shape costs what it touches, not the width of
// its box. The blocks that can hold coverage are recorded for [Rasterizer.Live].
func (r *Rasterizer) rowsAA(edges []edge, y0, rows, nw int, out []float32) {
	aw := nw + 2
	need := rows * aw
	if cap(r.acc) < need {
		// grow by doubling: shapes of growing width would otherwise
		// allocate a new buffer for each one
		r.acc = make([]float64, max(need, 2*cap(r.acc)))
	}
	acc := r.acc[:need]
	nblk := (aw + 1<<BlockShift - 1) >> BlockShift
	nbw := (nblk + 63) >> 6
	dirty := r.ensureLive(rows, nbw)
	ox := float64(r.X0)
	for _, e := range edges {
		dir := 1.0
		xa, ya, xb, yb := e.x0, e.y0, e.x1, e.y1
		if ya > yb {
			xa, ya, xb, yb = xb, yb, xa, ya
			dir = -1
		}
		slope := (xb - xa) / (yb - ya)
		rFirst := int(math.Floor(ya))
		rLast := int(math.Ceil(yb)) - 1
		if rFirst < y0 {
			rFirst = y0
		}
		if rLast > y0+rows-1 {
			rLast = y0 + rows - 1
		}
		for row := rFirst; row <= rLast; row++ {
			sy, ey := float64(row), float64(row+1)
			if ya > sy {
				sy = ya
			}
			if yb < ey {
				ey = yb
			}
			dy := ey - sy
			if dy <= 0 {
				continue
			}
			sx := xa + (sy-ya)*slope - ox
			ex := xa + (ey-ya)*slope - ox
			k := row - y0
			lo, hi := accumulate(acc[k*aw:(k+1)*aw], sx, ex, dy*dir)
			if hi >= lo {
				dw := dirty[k*nbw : (k+1)*nbw]
				for b := lo >> BlockShift; b <= hi>>BlockShift; b++ {
					dw[b>>6] |= 1 << (b & 63)
				}
			}
		}
	}
	for k := 0; k < rows; k++ {
		a := acc[k*aw : (k+1)*aw]
		o := out[k*nw : (k+1)*nw]
		dw := dirty[k*nbw : (k+1)*nbw]
		fw := r.live[r.nlive+k*nbw : r.nlive+(k+1)*nbw]
		s := 0.0
		for b := 0; b < nblk; b++ {
			lo := b << BlockShift
			hi := min(lo+1<<BlockShift, aw)
			end := min(hi, nw)
			if dw[b>>6]>>(b&63)&1 == 0 {
				// Nothing was added here: the sum, and so the coverage, is constant.
				if c := r.coverOf(s); c != 0 && lo < end {
					for i := lo; i < end; i++ {
						o[i] = c
					}
					dw[b>>6] |= 1 << (b & 63)
					if c == 1 {
						fw[b>>6] |= 1 << (b & 63)
					}
				}
				continue
			}
			if r.rule == NonZero {
				// Two slices of the same length let the compiler drop the
				// bounds checks inside the loop.
				var ab []float64
				var ob []float32
				if lo < end { // the last block can start past the output
					ab, ob = a[lo:end], o[lo:end]
				}
				ob = ob[:len(ab)]
				for i, v := range ab {
					s += v
					// Plain compares, no else: the compiler turns these into
					// conditional moves, which an edge pixel's coverage of any
					// size would otherwise mispredict. The upper snap also
					// caps sums above 1.
					c := math.Abs(s)
					if c < 1e-6 {
						c = 0
					}
					if c > 1-1e-6 {
						c = 1
					}
					ob[i] = float32(c)
				}
			} else {
				for i := lo; i < end; i++ {
					s += a[i]
					o[i] = r.coverOf(s)
				}
			}
			clear(a[lo:hi])
		}
	}
}

// coverOf is the coverage of a running sum under the fill rule.
func (r *Rasterizer) coverOf(s float64) float32 {
	if r.rule == NonZero {
		c := math.Abs(s)
		if c > 1 {
			c = 1
		} else if c < 1e-6 {
			c = 0
		} else if c > 1-1e-6 {
			c = 1
		}
		return float32(c)
	}
	t := math.Mod(math.Abs(s), 2)
	if t > 1 {
		t = 2 - t
	}
	if t < 1e-6 {
		t = 0
	} else if t > 1-1e-6 {
		t = 1
	}
	return float32(t)
}

// ensureLive sizes and clears the liveness bits of a band of rows.
func (r *Rasterizer) ensureLive(rows, nbw int) []uint64 {
	need := rows * nbw
	if cap(r.live) < 2*need {
		r.live = make([]uint64, 2*need)
	}
	r.live = r.live[:2*need]
	clear(r.live)
	r.nbw = nbw
	r.nlive = need
	r.liveOK = true
	return r.live[:need]
}

// Live returns the liveness bits of row k of the band Rows last computed: bit b
// is set when the columns [b<<BlockShift, (b+1)<<BlockShift) may hold
// coverage; the other columns of the row are zero. It returns nil when the
// band was not computed with coverage areas (then every column may be set).
func (r *Rasterizer) Live(k int) []uint64 {
	if !r.liveOK || (k+1)*r.nbw > r.nlive {
		return nil
	}
	return r.live[k*r.nbw : (k+1)*r.nbw]
}

// Full returns, for row k of the band Rows last computed, the bits of the
// blocks whose columns all have coverage exactly 1 (a subset of the blocks
// [Rasterizer.Live] has set), or nil when Live would.
func (r *Rasterizer) Full(k int) []uint64 {
	if !r.liveOK || (k+1)*r.nbw > r.nlive {
		return nil
	}
	return r.live[r.nlive+k*r.nbw : r.nlive+(k+1)*r.nbw]
}

// accumulate adds one edge piece inside a pixel row, running from x sx at the
// top to ex at the bottom with signed height d, to the row's difference
// array. The coverage of pixel j is d times the area of the pixel to the
// right of the edge: with G the integral of the edge's cumulative position
// distribution, c(j) = d*(G(j+1)-G(j)) and the stored value is c(j)-c(j-1).
func accumulate(row []float64, sx, ex, d float64) (lo, hi int) {
	xl, xr := sx, ex
	if xl > xr {
		xl, xr = xr, xl
	}
	if xl < 0 {
		xl = 0
	}
	if xr < 0 {
		xr = 0
	}
	n := len(row)
	i := int(xl)
	if i >= n-1 {
		i = n - 2
		if i < 0 {
			return 0, -1
		}
	}
	w := xr - xl
	if w < 1e-9 {
		f := xl - float64(i)
		row[i] += d * (1 - f)
		row[i+1] += d * f
		return i, i + 1
	}
	gOf := func(x float64) float64 {
		switch {
		case x <= xl:
			return 0
		case x < xr:
			return (x - xl) * (x - xl) / (2 * w)
		}
		return x - (xl+xr)/2
	}
	last := int(math.Ceil(xr))
	if last >= n {
		last = n - 1
	}
	gPrev, gCur := gOf(float64(i-1)), gOf(float64(i))
	for j := i; j <= last; j++ {
		gNext := gOf(float64(j + 1))
		row[j] += d * (gNext - 2*gCur + gPrev)
		gPrev, gCur = gCur, gNext
	}
	return i, last
}

func (r *Rasterizer) rowsCentre(edges []edge, y0, rows, nw int, out []float32) {
	ox := float64(r.X0)
	for k := 0; k < rows; k++ {
		cy := float64(y0+k) + 0.5
		xs := r.xs[:0]
		for _, e := range edges {
			xa, ya, xb, yb := e.x0, e.y0, e.x1, e.y1
			d := 1
			if ya > yb {
				xa, ya, xb, yb = xb, yb, xa, ya
				d = -1
			}
			if cy < ya || cy >= yb {
				continue
			}
			xs = append(xs, xing{xa + (cy-ya)*(xb-xa)/(yb-ya) - ox, d})
		}
		r.xs = xs
		if len(xs) == 0 {
			continue
		}
		slices.SortFunc(xs, func(a, b xing) int {
			switch {
			case a.x < b.x:
				return -1
			case a.x > b.x:
				return 1
			}
			return 0
		})
		o := out[k*nw : (k+1)*nw]
		wind := 0
		for i, c := range xs {
			wind += c.d
			if (r.rule == EvenOdd && wind&1 == 0) || (r.rule == NonZero && wind == 0) {
				continue
			}
			// pixels whose centre is in [c.x, next.x)
			from := int(math.Ceil(c.x - 0.5))
			to := nw
			if i+1 < len(xs) {
				to = int(math.Ceil(xs[i+1].x - 0.5))
			}
			from, to = max(from, 0), min(to, nw)
			for p := from; p < to; p++ {
				o[p] = 1
			}
		}
	}
}

// ResetScratch drops the buffers Rows reuses, so a shallow copy of r can run
// Rows on another goroutine while sharing the (read-only) edge lists.
func (r *Rasterizer) ResetScratch() { r.acc, r.xs, r.live, r.liveOK = nil, nil, nil, false }

// Scratch is the buffers Rows reuses between shapes. The accumulation buffer
// must be all zero whenever it is handed over, which Rows guarantees for the
// one it returns.
type Scratch struct {
	Acc  []float64
	Live []uint64
	xs   []xing
}

// SetScratch hands Rows buffers to reuse, and Scratch returns the (possibly
// regrown) buffers afterwards.
func (r *Rasterizer) SetScratch(s Scratch) { r.acc, r.live, r.xs = s.Acc, s.Live, s.xs }

// Scratch returns the buffers for reuse.
func (r *Rasterizer) Scratch() Scratch { return Scratch{r.acc, r.live, r.xs} }
