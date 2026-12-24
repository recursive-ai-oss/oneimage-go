package jpx

import (
	"cmp"
	"slices"
)

// Packet progression (T.800 B.12): the order in which the packets of a tile
// follow one another.

// packetSlot is a component and resolution of a tile that has precincts, and
// so packets.
type packetSlot struct {
	c, r, order int
	res         *resolution
}

// packets calls fn for every packet of the tile in codestream order.
//
// A progression order change (B.12.2) goes over the packets of its range that
// have not been read yet. Up to 65535 layers, 33 resolutions and hundreds of
// components may be declared by a few bytes, most of them without a single
// precinct, and the order may change thousands of times in thousands of
// tiles, so the loops visit only what has precincts and start at the first
// layer not yet read.
func (td *tileDecoder) packets(fn func(c, r, p, l int) (bool, error)) error {
	entries := td.poc
	if len(entries) == 0 {
		entries = []pocEntry{{rs: 0, cs: 0, lye: td.layers, re: 33, ce: len(td.comps), prog: td.prog}}
	}
	maxRes := 0
	for _, tc := range td.comps {
		if tc.cod.levels+1 > maxRes {
			maxRes = tc.cod.levels + 1
		}
	}
	// live holds what still has packets to read, by resolution then component.
	var live []packetSlot
	for r := 0; r < maxRes; r++ {
		for c, tc := range td.comps {
			if r <= tc.cod.levels && tc.res[r].pw*tc.res[r].ph > 0 {
				live = append(live, packetSlot{c, r, len(live), tc.res[r]})
			}
		}
	}
	var visited int64
	limit := td.cs.lim.MaxPackets
	stop := false
	emit := func(c, r, p, l int) error {
		res := td.comps[c].res[r]
		if res.sent == nil {
			res.sent = make([]uint16, res.pw*res.ph)
		}
		if l < int(res.sent[p]) {
			return nil
		}
		res.sent[p] = uint16(l + 1)
		if l+1 == td.layers {
			res.full++
		}
		visited++
		td.cs.walkLeft--
		if visited > limit || td.cs.walkLeft < 0 {
			return limitErr("progression visits too many packets")
		}
		cont, err := fn(c, r, p, l)
		if err != nil {
			return err
		}
		if !cont {
			stop = true
		}
		return nil
	}
	steps := map[pocEntry][2]int64{}
	var sel []packetSlot
	for _, e := range entries {
		live = slices.DeleteFunc(live, func(s packetSlot) bool { return s.res.full == s.res.pw*s.res.ph })
		if len(live) == 0 || stop {
			break
		}
		if td.cs.walkLeft -= int64(len(live)); td.cs.walkLeft < 0 {
			return limitErr("progression changes order too often")
		}
		td.cs.steps += int64(len(live))
		lye := min(e.lye, td.layers)
		re := min(e.re, maxRes)
		ce := min(e.ce, len(td.comps))
		sel = sel[:0]
		for _, s := range live {
			if s.r >= e.rs && s.r < re && s.c >= e.cs && s.c < ce {
				sel = append(sel, s)
			}
		}
		if len(sel) == 0 {
			continue
		}
		switch e.prog {
		case 0: // LRCP
			if err := td.layered(sel, lye, emit, &stop); err != nil {
				return err
			}
		case 1: // RLCP
			for i := 0; i < len(sel) && !stop; {
				j := i + 1
				for j < len(sel) && sel[j].r == sel[i].r {
					j++
				}
				if err := td.layered(sel[i:j], lye, emit, &stop); err != nil {
					return err
				}
				i = j
			}
		default:
			if err := td.positional(e, re, ce, sel, steps, &visited, limit, emit, &stop); err != nil {
				return err
			}
		}
	}
	return nil
}

// layered reads the layers below lye of the slots, one layer after another and
// within a layer in the order given. A slot joins at the first layer it lacks.
func (td *tileDecoder) layered(slots []packetSlot, lye int, emit func(c, r, p, l int) error, stop *bool) error {
	var waiting []packetSlot
	for _, s := range slots {
		if s.res.low < lye {
			waiting = append(waiting, s)
		}
	}
	if len(waiting) == 0 {
		return nil
	}
	slices.SortStableFunc(waiting, func(a, b packetSlot) int { return a.res.low - b.res.low })
	active := make([]packetSlot, 0, len(waiting))
	for l := waiting[0].res.low; l < lye && !*stop; l++ {
		n := 0
		for n < len(waiting) && waiting[n].res.low <= l {
			n++
		}
		if n > 0 {
			active = append(active, waiting[:n]...)
			waiting = waiting[n:]
			slices.SortFunc(active, func(a, b packetSlot) int { return a.order - b.order })
		}
		for _, s := range active {
			td.cs.steps++
			for p := 0; p < s.res.pw*s.res.ph && !*stop; p++ {
				if err := emit(s.c, s.r, p, l); err != nil {
					return err
				}
			}
			if *stop {
				return nil
			}
			s.res.low = l + 1
		}
	}
	return nil
}

// positional runs the progressions that walk the reference grid (RPCL, PCRL
// and CPRL).
func (td *tileDecoder) positional(e pocEntry, re, ce int, sel []packetSlot, steps map[pocEntry][2]int64,
	visited *int64, limit int64, emit func(c, r, p, l int) error, stop *bool) error {
	lye := min(e.lye, td.layers)
	// The smallest precinct step on the reference grid bounds the walk. It is
	// taken over the whole range, once for each range.
	key := pocEntry{rs: e.rs, cs: e.cs, re: re, ce: ce}
	step, ok := steps[key]
	if !ok {
		if td.cs.walkLeft -= int64(max(0, ce-e.cs)); td.cs.walkLeft < 0 {
			return limitErr("progression changes order too often")
		}
		step = [2]int64{1 << 40, 1 << 40}
		for c := e.cs; c < ce; c++ {
			tc := td.comps[c]
			for r := e.rs; r < re && r <= tc.cod.levels; r++ {
				res := tc.res[r]
				sc := uint(tc.cod.levels - r)
				step[0] = min(step[0], int64(td.cs.siz.comps[c].dx)<<(uint(res.ppx)+sc))
				step[1] = min(step[1], int64(td.cs.siz.comps[c].dy)<<(uint(res.ppy)+sc))
			}
		}
		steps[key] = step
	}
	stepX, stepY := step[0], step[1]
	// at returns the precinct of component c, resolution r that starts at or
	// covers (x, y), or -1.
	at := func(c, r int, x, y int64) int {
		td.cs.walkLeft--
		tc := td.comps[c]
		if r > tc.cod.levels {
			return -1
		}
		res := tc.res[r]
		if res.pw == 0 || res.ph == 0 {
			return -1
		}
		sc := uint(tc.cod.levels - r)
		dx, dy := int64(td.cs.siz.comps[c].dx), int64(td.cs.siz.comps[c].dy)
		sx, sy := int64(1)<<(uint(res.ppx)+sc), int64(1)<<(uint(res.ppy)+sc)
		okY := y%(dy*sy) == 0 || (y == int64(td.ty0) && (int64(res.y0)<<sc)%sy != 0)
		okX := x%(dx*sx) == 0 || (x == int64(td.tx0) && (int64(res.x0)<<sc)%sx != 0)
		if !okX || !okY {
			return -1
		}
		px := ceilDiv64(x, dx<<sc)>>uint(res.ppx) - int64(res.x0>>uint(res.ppx))
		py := ceilDiv64(y, dy<<sc)>>uint(res.ppy) - int64(res.y0>>uint(res.ppy))
		if px < 0 || py < 0 || px >= int64(res.pw) || py >= int64(res.ph) {
			return -1
		}
		return int(py)*res.pw + int(px)
	}
	walk := func(fn func(x, y int64) error) error {
		for y := int64(td.ty0); y < int64(td.ty1) && !*stop; y += stepY - y%stepY {
			for x := int64(td.tx0); x < int64(td.tx1) && !*stop; x += stepX - x%stepX {
				*visited++
				if *visited > limit || td.cs.walkLeft < 0 {
					return limitErr("progression visits too many positions")
				}
				if err := fn(x, y); err != nil {
					return err
				}
			}
		}
		return nil
	}
	layers := func(c, r, p int) error {
		first := 0
		if sent := td.comps[c].res[r].sent; sent != nil {
			first = int(sent[p])
		}
		for l := first; l < lye && !*stop; l++ {
			td.cs.steps++
			if err := emit(c, r, p, l); err != nil {
				return err
			}
		}
		return nil
	}
	// visit reads the packets of the precinct of s at (x, y), if it has one.
	visit := func(s packetSlot, x, y int64) error {
		td.cs.steps++
		if p := at(s.c, s.r, x, y); p >= 0 {
			return layers(s.c, s.r, p)
		}
		return nil
	}
	each := func(group []packetSlot) error {
		return walk(func(x, y int64) error {
			for _, s := range group {
				if err := visit(s, x, y); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if e.prog == 2 { // RPCL
		for i := 0; i < len(sel) && !*stop; {
			j := i + 1
			for j < len(sel) && sel[j].r == sel[i].r {
				j++
			}
			if err := each(sel[i:j]); err != nil {
				return err
			}
			i = j
		}
		return nil
	}
	// PCRL and CPRL go by component first.
	slices.SortStableFunc(sel, func(a, b packetSlot) int { return cmp.Compare(a.c, b.c) })
	if e.prog == 3 { // PCRL
		return each(sel)
	}
	for i := 0; i < len(sel) && !*stop; { // CPRL
		j := i + 1
		for j < len(sel) && sel[j].c == sel[i].c {
			j++
		}
		if err := each(sel[i:j]); err != nil {
			return err
		}
		i = j
	}
	return nil
}

func ceilDiv64(a, b int64) int64 { return (a + b - 1) / b }
