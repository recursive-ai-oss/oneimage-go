// Package quant reduces RGBA images to a palette of at most 256 colours. It is
// deterministic: the same pixels and limit always give the same palette and
// the same index for every colour.
package quant

import "sort"

// Cell key layout: 5 bits each of red, green and blue and 4 of alpha. Colours
// that share a cell are treated as one when the palette is chosen, so the
// working set is bounded (2^19 cells) however many distinct colours an image
// has; the palette colours themselves are cell means, so no precision is lost
// on average.
const (
	cellBits    = 19
	numCells    = 1 << cellBits
	transparent = numCells // pseudo-cell for alpha 0
)

func cellKey(r, g, b, a uint8) int {
	if a == 0 {
		return transparent
	}
	return int(r>>3)<<14 | int(g>>3)<<9 | int(b>>3)<<4 | int(a>>4)
}

// Palette is the result of Build.
type Palette struct {
	// Colors are straight-alpha RGBA entries. When the source had fully
	// transparent pixels, the entry at Transparent is (0, 0, 0, 0).
	Colors [][4]uint8
	// Transparent is the index of the fully transparent entry, or -1.
	Transparent int
	cell        []uint8 // cell key -> palette index
}

// Index returns the palette index nearest to the colour. Only colours that were
// in the images given to Build are meaningful.
func (p *Palette) Index(r, g, b, a uint8) uint8 {
	if a == 0 && p.Transparent >= 0 {
		return uint8(p.Transparent)
	}
	return p.cell[cellKey(r, g, b, a)]
}

type cellStat struct {
	key   int
	count uint64
	sum   [4]uint64
	mean  [4]float64
}

// Build chooses at most maxColors (2 to 256) colours for the images, each a
// tight RGBA buffer of straight alpha. Fully transparent pixels share one
// entry whatever their colour.
func Build(maxColors int, images ...[]uint8) *Palette {
	if maxColors < 2 {
		maxColors = 2
	}
	if maxColors > 256 {
		maxColors = 256
	}
	count := make([]uint32, numCells+1)
	sums := make([]uint64, 4*(numCells+1))
	for _, pix := range images {
		for i := 0; i+3 < len(pix); i += 4 {
			r, g, b, a := pix[i], pix[i+1], pix[i+2], pix[i+3]
			k := cellKey(r, g, b, a)
			count[k]++
			s := sums[4*k : 4*k+4]
			s[0] += uint64(r)
			s[1] += uint64(g)
			s[2] += uint64(b)
			s[3] += uint64(a)
		}
	}
	p := &Palette{Transparent: -1, cell: make([]uint8, numCells)}
	budget := maxColors
	if count[transparent] > 0 {
		budget--
	}
	var cells []cellStat
	for k := 0; k < numCells; k++ {
		if count[k] == 0 {
			continue
		}
		c := cellStat{key: k, count: uint64(count[k])}
		for j := 0; j < 4; j++ {
			c.sum[j] = sums[4*k+j]
			c.mean[j] = float64(c.sum[j]) / float64(c.count)
		}
		cells = append(cells, c)
	}
	boxes := medianCut(cells, budget)
	for _, bx := range boxes {
		var sum [4]float64
		var n float64
		for _, c := range bx {
			for j := 0; j < 4; j++ {
				sum[j] += float64(c.sum[j])
			}
			n += float64(c.count)
		}
		var col [4]uint8
		for j := 0; j < 4; j++ {
			col[j] = uint8(sum[j]/n + 0.5)
		}
		if col[3] == 0 {
			col[3] = 1 // a non-transparent cell never rounds to fully transparent
		}
		p.Colors = append(p.Colors, col)
	}
	if count[transparent] > 0 {
		p.Transparent = len(p.Colors)
		p.Colors = append(p.Colors, [4]uint8{})
	}
	// Every occupied cell takes the nearest palette entry to its mean.
	opaqueN := len(p.Colors)
	if p.Transparent >= 0 {
		opaqueN--
	}
	for i := range cells {
		c := &cells[i]
		best, bd := 0, 1e300
		for j := 0; j < opaqueN; j++ {
			var d float64
			for k := 0; k < 4; k++ {
				e := c.mean[k] - float64(p.Colors[j][k])
				d += e * e
			}
			if d < bd {
				best, bd = j, d
			}
		}
		p.cell[c.key] = uint8(best)
	}
	return p
}

// medianCut splits the cells into at most n boxes, always splitting the box
// with the largest weighted variance along its widest channel at the weighted
// median.
func medianCut(cells []cellStat, n int) [][]cellStat {
	if n < 1 || len(cells) == 0 {
		return nil
	}
	type box struct {
		cells []cellStat
		score float64
		axis  int
	}
	eval := func(cs []cellStat) (score float64, axis int) {
		var tot float64
		var mean [4]float64
		for _, c := range cs {
			w := float64(c.count)
			tot += w
			for j := 0; j < 4; j++ {
				mean[j] += w * c.mean[j]
			}
		}
		var vr [4]float64
		for _, c := range cs {
			w := float64(c.count)
			for j := 0; j < 4; j++ {
				d := c.mean[j] - mean[j]/tot
				vr[j] += w * d * d
			}
		}
		for j := 0; j < 4; j++ {
			score += vr[j]
			if vr[j] > vr[axis] {
				axis = j
			}
		}
		return
	}
	s, a := eval(cells)
	boxes := []box{{cells, s, a}}
	for len(boxes) < n {
		// Pick the splittable box with the highest score (first on ties).
		bi := -1
		for i, b := range boxes {
			if len(b.cells) > 1 && (bi < 0 || b.score > boxes[bi].score) {
				bi = i
			}
		}
		if bi < 0 || boxes[bi].score <= 0 {
			break
		}
		b := boxes[bi]
		ax := b.axis
		sort.SliceStable(b.cells, func(i, j int) bool {
			if b.cells[i].mean[ax] != b.cells[j].mean[ax] {
				return b.cells[i].mean[ax] < b.cells[j].mean[ax]
			}
			return b.cells[i].key < b.cells[j].key
		})
		var total uint64
		for _, c := range b.cells {
			total += c.count
		}
		var acc uint64
		cut := 1
		for i, c := range b.cells {
			acc += c.count
			if 2*acc >= total {
				cut = i + 1
				break
			}
		}
		if cut >= len(b.cells) {
			cut = len(b.cells) - 1
		}
		l, r := b.cells[:cut], b.cells[cut:]
		ls, la := eval(l)
		rs, ra := eval(r)
		boxes[bi] = box{l, ls, la}
		boxes = append(boxes, box{r, rs, ra})
	}
	out := make([][]cellStat, len(boxes))
	for i, b := range boxes {
		out[i] = b.cells
	}
	return out
}
