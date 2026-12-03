package pdf

import (
	"math"
	"sort"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage/internal/geom"
)

// Tiling patterns (8.7.3). The cell is drawn once into a tile: the area of one
// step (XStep by YStep) starting at the cell's box, at the resolution the page
// shows it. A cell whose box is larger than the step overlaps its neighbours,
// so the copies that reach into the tile are drawn into it too, as many as
// Limits.MaxPatternCopies allows. The tile then repeats over the area, sampled
// through the inverse of the pattern matrix.

// absMaxPatternCopies bounds the copies of a cell drawn into one tile when the
// limit has been removed.
const absMaxPatternCopies = 1 << 16

// absMaxTilePixels bounds the pixels of one tile whatever the limits say.
const absMaxTilePixels = 1 << 24

type tileKey struct {
	pat    *device.Pattern
	tw, th int
	tint   [3]float32
}

// tileSource gives the colour of a repeated tile at the pixels of the frame.
type tileSource struct {
	pic *picture
	inv geom.Matrix // frame pixels to tile pixels (not yet wrapped)
}

func (d *pageDevice) tileSource(pat *device.Pattern, c device.Color) *tileSource {
	if pat.Cell == nil {
		return nil
	}
	bw, bh := pat.BBox.Width(), pat.BBox.Height()
	xs, ys := math.Abs(pat.XStep), math.Abs(pat.YStep)
	if !(bw > 0) || !(bh > 0) || !(xs > 0) || !(ys > 0) || math.IsInf(bw+bh+xs+ys, 0) || !pat.BBox.IsFinite() {
		return nil
	}
	m := d.matrix(pat.Matrix)
	inv, ok := m.Invert()
	if !ok {
		return nil
	}
	sx, sy := math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3])
	side := d.cfg.limits.MaxPatternTileSide
	if side <= 0 {
		side = 1 << 14
	}
	tw := int(math.Max(1, math.Min(float64(side), math.Round(xs*sx))))
	th := int(math.Max(1, math.Min(float64(side), math.Round(ys*sy))))
	for int64(tw)*int64(th) > absMaxTilePixels {
		tw, th = max(1, tw/2), max(1, th/2)
	}
	var tint [3]float32
	if pat.PaintType == 2 {
		tint = d.colours.rgb(c.TintColor())
	}
	key := tileKey{pat, tw, th, tint}
	pic, ok := d.g.tiles[key]
	if !ok {
		pic = d.renderTile(pat, tw, th, tint)
		if d.err != nil || pic == nil {
			return nil
		}
		if d.g.tiles == nil {
			d.g.tiles = map[tileKey]*picture{}
		}
		n := int64(tw) * int64(th)
		if lim := d.cfg.limits.MaxCachedPixels; lim > 0 && d.g.tilePixels+n > lim {
			clear(d.g.tiles)
			d.g.tilePixels = 0
		}
		d.g.tiles[key] = pic
		d.g.tilePixels += n
	}
	// Frame pixel -> pattern space -> tile pixel.
	to := geom.Matrix{float64(tw) / xs, 0, 0, float64(th) / ys,
		-pat.BBox.X0 * float64(tw) / xs, -pat.BBox.Y0 * float64(th) / ys}
	return &tileSource{pic: pic, inv: inv.Mul(to)}
}

// renderTile draws the cell of pat into a tw by th tile. An uncoloured
// pattern's cell is drawn in one colour; the tile takes the shape of what was
// drawn and paints it in the tint.
func (d *pageDevice) renderTile(pat *device.Pattern, tw, th int, tint [3]float32) *picture {
	xs, ys := math.Abs(pat.XStep), math.Abs(pat.YStep)
	bw, bh := pat.BBox.Width(), pat.BBox.Height()
	t := d.subDevice(tw, th, geom.Identity)
	if t == nil {
		return nil
	}
	t.BeginPage(&device.Page{Width: float64(tw), Height: float64(th)})
	// The copies whose box reaches the tile [0, xs) x [0, ys): offsets i*xs
	// with i*xs < xs and bw + i*xs > 0.
	ni, nj := math.Max(1, math.Ceil(bw/xs)), math.Max(1, math.Ceil(bh/ys)) // copies across and down
	maxCopies := d.cfg.limits.MaxPatternCopies
	if maxCopies <= 0 || maxCopies > absMaxPatternCopies {
		maxCopies = absMaxPatternCopies
	}
	type off struct{ i, j int }
	var offs []off
	if ni > float64(maxCopies) || nj > float64(maxCopies) || ni*nj > float64(maxCopies) {
		// Keep the copies nearest the cell itself: the cell, then the ring of
		// copies around it, and so on outwards; they are drawn in row order.
		ni, nj = math.Min(ni, absMaxPatternCopies), math.Min(nj, absMaxPatternCopies)
		mi, mj := int(ni)-1, int(nj)-1 // the farthest copy is at -mi, -mj
		for r := 0; len(offs) < maxCopies && (r <= mi || r <= mj); r++ {
			if r <= mi {
				for j := -min(r, mj); j <= 0 && len(offs) < maxCopies; j++ {
					offs = append(offs, off{-r, j})
				}
			}
			if r <= mj && r > 0 {
				for i := -min(r-1, mi); i <= 0 && len(offs) < maxCopies; i++ {
					offs = append(offs, off{i, -r})
				}
			}
		}
		sort.Slice(offs, func(a, b int) bool {
			if offs[a].j != offs[b].j {
				return offs[a].j < offs[b].j
			}
			return offs[a].i < offs[b].i
		})
	} else {
		for j := 1 - int(nj); j <= 0; j++ {
			for i := 1 - int(ni); i <= 0; i++ {
				offs = append(offs, off{i, j})
			}
		}
	}
	to := geom.Matrix{float64(tw) / xs, 0, 0, float64(th) / ys,
		-pat.BBox.X0 * float64(tw) / xs, -pat.BBox.Y0 * float64(th) / ys}
	for _, o := range offs {
		t.post = geom.Matrix{1, 0, 0, 1, float64(o.i) * xs, float64(o.j) * ys}.Mul(to)
		pat.Cell.Replay(t, nil)
		if t.err != nil {
			d.fail(t.err)
			return nil
		}
	}
	t.flushShapes()
	pix := t.base.pix
	if pat.PaintType == 2 {
		r, g, b := colourByte(float64(tint[0])), colourByte(float64(tint[1])), colourByte(float64(tint[2]))
		for i := 0; i+3 < len(pix); i += 4 {
			pix[i], pix[i+1], pix[i+2] = r, g, b
		}
	}
	return &picture{w: tw, h: th, pix: pix}
}

func (s *tileSource) fillRow(y, x0 int, dst []float32) {
	p := s.pic
	fy := float64(y) + 0.5
	for i := 0; i < len(dst)/4; i++ {
		tx, ty := s.inv.Apply(float64(x0+i)+0.5, fy)
		c := bilinearWrap(p.pix, p.w, p.h, tx, ty)
		copy(dst[4*i:4*i+4], c[:])
	}
}

// bilinearWrap reads the tile at (sx, sy) as bilinear does, with the tile
// repeating in both directions.
func bilinearWrap(pix []uint8, w, h int, sx, sy float64) [4]float32 {
	fx, fy := sx-0.5, sy-0.5
	x0f, y0f := math.Floor(fx), math.Floor(fy)
	tx, ty := float32(fx-x0f), float32(fy-y0f)
	wrap := func(v float64, n int) int {
		r := int(math.Mod(v, float64(n)))
		if r < 0 {
			r += n
		}
		return r
	}
	x0, y0 := wrap(x0f, w), wrap(y0f, h)
	x1, y1 := x0+1, y0+1
	if x1 == w {
		x1 = 0
	}
	if y1 == h {
		y1 = 0
	}
	var acc [4]float32
	add := func(x, y int, wt float32) {
		if wt == 0 {
			return
		}
		q := pix[4*(y*w+x) : 4*(y*w+x)+4 : 4*(y*w+x)+4]
		a := float32(q[3]) * (1.0 / 255)
		acc[0] += wt * a * float32(q[0])
		acc[1] += wt * a * float32(q[1])
		acc[2] += wt * a * float32(q[2])
		acc[3] += wt * a
	}
	add(x0, y0, (1-tx)*(1-ty))
	add(x1, y0, tx*(1-ty))
	add(x0, y1, (1-tx)*ty)
	add(x1, y1, tx*ty)
	if !(acc[3] > 0) {
		return [4]float32{}
	}
	k := 1 / (acc[3] * 255)
	return [4]float32{acc[0] * k, acc[1] * k, acc[2] * k, min(acc[3], 1)}
}
