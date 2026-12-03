package jpx

// Packet progression (T.800 B.12): the order in which the packets of a tile
// follow one another.

// packets calls fn for every packet of the tile in codestream order.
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
	for _, e := range entries {
		lye := min(e.lye, td.layers)
		re := min(e.re, maxRes)
		ce := min(e.ce, len(td.comps))
		npr := func(c, r int) int {
			if r > td.comps[c].cod.levels {
				return 0
			}
			res := td.comps[c].res[r]
			return res.pw * res.ph
		}
		switch e.prog {
		case 0: // LRCP
			for l := 0; l < lye && !stop; l++ {
				for r := e.rs; r < re && !stop; r++ {
					for c := e.cs; c < ce && !stop; c++ {
						for p := 0; p < npr(c, r) && !stop; p++ {
							if err := emit(c, r, p, l); err != nil {
								return err
							}
						}
					}
				}
			}
		case 1: // RLCP
			for r := e.rs; r < re && !stop; r++ {
				for l := 0; l < lye && !stop; l++ {
					for c := e.cs; c < ce && !stop; c++ {
						for p := 0; p < npr(c, r) && !stop; p++ {
							if err := emit(c, r, p, l); err != nil {
								return err
							}
						}
					}
				}
			}
		default:
			if err := td.positional(e, re, ce, &visited, limit, emit, &stop); err != nil {
				return err
			}
		}
		if stop {
			break
		}
	}
	return nil
}

// positional runs the progressions that walk the reference grid (RPCL, PCRL
// and CPRL).
func (td *tileDecoder) positional(e pocEntry, re, ce int, visited *int64, limit int64,
	emit func(c, r, p, l int) error, stop *bool) error {
	lye := min(e.lye, td.layers)
	// The smallest precinct step on the reference grid bounds the walk.
	stepX, stepY := int64(1)<<40, int64(1)<<40
	for c := e.cs; c < ce; c++ {
		tc := td.comps[c]
		for r := e.rs; r < re && r <= tc.cod.levels; r++ {
			res := tc.res[r]
			sc := uint(tc.cod.levels - r)
			stepX = min(stepX, int64(td.cs.siz.comps[c].dx)<<(uint(res.ppx)+sc))
			stepY = min(stepY, int64(td.cs.siz.comps[c].dy)<<(uint(res.ppy)+sc))
		}
	}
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
		for l := 0; l < lye && !*stop; l++ {
			if err := emit(c, r, p, l); err != nil {
				return err
			}
		}
		return nil
	}
	switch e.prog {
	case 2: // RPCL
		for r := e.rs; r < re && !*stop; r++ {
			err := walk(func(x, y int64) error {
				for c := e.cs; c < ce; c++ {
					if p := at(c, r, x, y); p >= 0 {
						if err := layers(c, r, p); err != nil {
							return err
						}
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
	case 3: // PCRL
		return walk(func(x, y int64) error {
			for c := e.cs; c < ce; c++ {
				for r := e.rs; r < re; r++ {
					if p := at(c, r, x, y); p >= 0 {
						if err := layers(c, r, p); err != nil {
							return err
						}
					}
				}
			}
			return nil
		})
	default: // CPRL
		for c := e.cs; c < ce && !*stop; c++ {
			err := walk(func(x, y int64) error {
				for r := e.rs; r < re; r++ {
					if p := at(c, r, x, y); p >= 0 {
						if err := layers(c, r, p); err != nil {
							return err
						}
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func ceilDiv64(a, b int64) int64 { return (a + b - 1) / b }
