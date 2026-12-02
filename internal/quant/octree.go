package quant

import "sort"

type octLeaf struct {
	id  uint32 // top `level` bits of each channel, interleaved
	n   uint64
	sum [3]uint64
}

// Octree chooses at most maxColors colours for the opaque pixels of the RGBA
// buffers with the octree method: pixels fill a colour tree of depth 6 (6 bits
// per channel), then the least-populated groups of sibling leaves are merged
// into their parent, deepest level first, until few enough leaves remain. A
// leaf's colour is the mean of its pixels. The result is deterministic.
func Octree(maxColors int, images ...[]uint8) []RGB {
	if maxColors < 1 {
		return nil
	}
	if maxColors > 256 {
		maxColors = 256
	}
	const depth = 6
	cells := map[uint32]*octLeaf{}
	for _, pix := range images {
		for i := 0; i+3 < len(pix); i += 4 {
			if pix[i+3] < OpaqueAlpha {
				continue
			}
			r, g, b := uint32(pix[i]), uint32(pix[i+1]), uint32(pix[i+2])
			var id uint32
			for j := 7; j > 7-depth; j-- {
				id = id<<3 | (r>>uint(j))&1<<2 | (g>>uint(j))&1<<1 | (b>>uint(j))&1
			}
			c := cells[id]
			if c == nil {
				c = &octLeaf{id: id}
				cells[id] = c
			}
			c.n++
			c.sum[0] += uint64(r)
			c.sum[1] += uint64(g)
			c.sum[2] += uint64(b)
		}
	}
	if len(cells) == 0 {
		return nil
	}
	var levels [depth + 1][]octLeaf
	for _, c := range cells {
		levels[depth] = append(levels[depth], *c)
	}
	byID := func(l []octLeaf) {
		sort.Slice(l, func(i, j int) bool { return l[i].id < l[j].id })
	}
	byID(levels[depth])
	total := len(levels[depth])
	for lv := depth; lv >= 1 && total > maxColors; lv-- {
		cur := levels[lv]
		// Groups of siblings are consecutive because cur is sorted by id.
		type group struct {
			from, to int
			n        uint64
		}
		var groups []group
		for i := 0; i < len(cur); {
			j := i
			var n uint64
			for j < len(cur) && cur[j].id>>3 == cur[i].id>>3 {
				n += cur[j].n
				j++
			}
			groups = append(groups, group{i, j, n})
			i = j
		}
		order := make([]int, len(groups))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(a, b int) bool { return groups[order[a]].n < groups[order[b]].n })
		merged := make([]bool, len(cur))
		for _, gi := range order {
			if total <= maxColors {
				break
			}
			g := groups[gi]
			p := octLeaf{id: cur[g.from].id >> 3}
			for k := g.from; k < g.to; k++ {
				p.n += cur[k].n
				for c := 0; c < 3; c++ {
					p.sum[c] += cur[k].sum[c]
				}
				merged[k] = true
			}
			levels[lv-1] = append(levels[lv-1], p)
			total -= g.to - g.from - 1
		}
		var keep []octLeaf
		for k, l := range cur {
			if !merged[k] {
				keep = append(keep, l)
			}
		}
		levels[lv] = keep
		byID(levels[lv-1])
	}
	var out []RGB
	for lv := depth; lv >= 0; lv-- {
		for _, l := range levels[lv] {
			out = append(out, RGB{
				uint8((l.sum[0] + l.n/2) / l.n),
				uint8((l.sum[1] + l.n/2) / l.n),
				uint8((l.sum[2] + l.n/2) / l.n),
			})
		}
	}
	return out
}
