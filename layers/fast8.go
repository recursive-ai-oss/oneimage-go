package layers

import (
	"encoding/binary"
	"image"

	"recursiveai.org/go/oneimage"
)

// The 8-bit tile path. A document of 8-bit RGBA layers drawn with the normal
// mode, no mask, style or clipping (the usual flatten) keeps its tile as
// bytes instead of floats. The float path rounds every layer's result to
// eight bits, so a backdrop pixel is always k/255 for a byte k, and the
// expressions below evaluate the same float32 operations on the same
// values: the result is the same bit for bit, with a quarter of the memory
// traffic and, over runs with the same source alpha and backdrop alpha,
// table lookups in place of the multiplications.
//
// Every product that feeds a sum is wrapped in float32(...) here and in the
// float path (render.go). Go may fuse x*y+z into one fused multiply-add on
// some architectures (arm64, and amd64 built for GOAMD64=v3) and not on
// others; an explicit conversion forces the product to round first, so the
// byte path, its tables, the float path and the fused pass give the same
// bytes on every platform.

// l8tab holds the products of one (source alpha, backdrop alpha) pair for
// every byte value: a[s] is the source term and b[d] the backdrop term.
type l8tab struct {
	a, b   [256]float32
	sa, ia float32
	valid  bool
}

// l8full maps (source byte, backdrop byte) to the result byte for one
// (source alpha, backdrop alpha) pair. Building one costs about as much as
// drawing 64K pixels the long way, so a pair gets one only once that many
// pixels have been drawn with it.
type l8full struct {
	sa, ia float32
	seen   int
	tbl    *[65536]uint8
}

// l8state is what a render goroutine keeps across rows and tiles: the
// factor tables of the last pair, and result tables for the pairs a
// document's layers use over and over (one per layer in a flat stack).
type l8state struct {
	tab  l8tab
	full [24]l8full
	next int
	last int // index of the entry that matched last
	// The table of the last run, for the next row of the same layer.
	mTbl       *[65536]uint8
	mSa8, mDa8 uint8
	mOp        float32
	mQao       uint8
}

// fullFor returns the result table for the pair, once it is worth building,
// else nil. cnt pixels are about to be drawn with it.
func (s *l8state) fullFor(sa, ia, k float32, ao float32, cnt int) *[65536]uint8 {
	// Rows of a layer come one after another with the same pair: the entry
	// that matched last is tried first.
	for n := 0; n <= len(s.full); n++ {
		i := s.last
		if n > 0 {
			i = n - 1
		}
		e := &s.full[i]
		if e.sa != sa || e.ia != ia || e.seen == 0 {
			continue
		}
		s.last = i
		e.seen += cnt
		if e.tbl == nil && e.seen >= 1<<16 {
			e.tbl = new([65536]uint8)
			for sv := 0; sv < 256; sv++ {
				as := float32(float32(sv) * (1.0 / 255) * sa)
				row := e.tbl[sv<<8 : sv<<8+256 : sv<<8+256]
				for dv := range row {
					v := as + float32(float32(dv)*(1.0/255)*ia)
					if ao != 1 {
						v *= k
					}
					row[dv] = l8q(v)
				}
			}
		}
		return e.tbl
	}
	// a pair not seen yet takes the oldest slot (its table is dropped)
	s.full[s.next] = l8full{sa: sa, ia: ia, seen: cnt}
	s.next = (s.next + 1) % len(s.full)
	return nil
}

// l8q rounds a 0..1 value to a byte, half up, as the float path does.
func l8q(v float32) uint8 {
	x := int32(float32(v*255) + 0.5)
	if x < 0 {
		x = 0
	}
	if x > 255 {
		x = 255
	}
	return uint8(x)
}

// fast8Eligible reports whether every layer the tile needs can take the byte
// path.
func (c *lctx) fast8Eligible() bool {
	sn := c.sn
	if sn.format.Sample != oneimage.Uint8 || sn.format.Channels() != 4 || sn.linear {
		return false
	}
	for _, n := range sn.nodes {
		if !n.visible || n.opacity <= 0 {
			continue // draws nothing, whatever else it is
		}
		// A layer with no fill opacity still draws its style, so the style is
		// looked at before the opacity.
		if n.kind != KindPixel || n.clip || n.mask != nil || n.blend != oneimage.BlendNormal || n.hasStyle() {
			return false
		}
	}
	return true
}

// background8 is the document background as bytes; a fully transparent
// background is all zeros.
func (sn *DocumentSnapshot) background8() [4]uint8 {
	var bg [4]uint8
	for i := range bg {
		v := sn.bg[i]
		switch {
		case !(v > 0):
		case v >= 1:
			bg[i] = 255
		default:
			bg[i] = uint8(int32(float32(v*255) + 0.5))
		}
	}
	if bg[3] == 0 {
		bg = [4]uint8{}
	}
	return bg
}

// computeTile8 folds the layers over the background for tile tr into buf
// (tile-sized, 4 bytes a pixel). It reports false, with buf unusable, when a
// layer turns out not to be 8-bit RGBA.
func (c *lctx) computeTile8(tr image.Rectangle, buf []uint8) bool {
	return c.computeTile8Rows(tr, buf, tr.Dx()*4)
}

// computeTile8Rows is computeTile8 into rows of stride bytes, so a tile can
// be drawn straight into the output; buf starts at the tile's first pixel.
func (c *lctx) computeTile8Rows(tr image.Rectangle, buf []uint8, stride int) bool {
	sn := c.sn
	c.rect, c.w, c.h = tr, tr.Dx(), tr.Dy()
	bg := sn.background8()
	for y := 0; y < c.h; y++ {
		row := buf[y*stride : y*stride+c.w*4]
		if bg == [4]uint8{} {
			clear(row)
		} else {
			for i := 0; i < len(row); i += 4 {
				row[i], row[i+1], row[i+2], row[i+3] = bg[0], bg[1], bg[2], bg[3]
			}
		}
	}
	// rows draws the layers one at a time over rows y0 to y1 of the tile.
	rows := func(y0, y1 int) bool {
		for _, n := range sn.nodes {
			if !n.visible || n.opacity <= 0 || !c.reaches(n) {
				continue
			}
			op := n.eff()
			if op <= 0 {
				continue
			}
			pm := sn.doc.spill.pageIn(n.pix)
			if pm.Pix8 == nil || pm.Format.Channels() != 4 {
				return false
			}
			ov := tr.Intersect(image.Rect(n.x, n.y, n.x+n.w, n.y+n.h))
			if ov.Empty() {
				continue
			}
			cnt := ov.Dx()
			for y := max(ov.Min.Y, tr.Min.Y+y0); y < min(ov.Max.Y, tr.Min.Y+y1); y++ {
				src := pm.Pix8[(y-n.y)*pm.Stride+(ov.Min.X-n.x)*4:]
				dst := buf[(y-tr.Min.Y)*stride+(ov.Min.X-tr.Min.X)*4:]
				c.l8.row(dst[:cnt*4:cnt*4], src[:cnt*4:cnt*4], op)
			}
		}
		return true
	}
	if plan, ok := c.fusedPlan(tr, bg); ok {
		c.fusedTile(tr, buf, stride, bg, &plan, func(y int) { rows(y, y+1) })
		return true
	}
	return rows(0, c.h)
}

// row draws one row of source pixels over dst with normal source-over.
// Pixels with the same source alpha and backdrop alpha share their factors,
// so the row is cut into runs of such pixels and each run is drawn with the
// factors worked out once, through tables when the run is long enough.
func (s *l8state) row(dst, src []uint8, op float32) {
	n := len(src) &^ 3
	sp, dp := src[:n], dst[:n]
	for len(sp) >= 4 && len(dp) >= 4 {
		sa8, da8 := sp[3], dp[3]
		if s.mTbl != nil && sa8 == s.mSa8 && da8 == s.mDa8 && op == s.mOp && len(sp) >= 4*64 {
			if i := lutRun(dp, sp, s.mTbl, sa8, da8, s.mQao); i > 0 {
				sp, dp = sp[i:], dp[i:]
				continue
			}
		}
		sa := float32(sa8) * (1.0 / 255)
		if sa > 0 {
			sa = float32(sa * op) // rounded here so it is never fused into the sum below
		}
		if sa <= 0 {
			// nothing to draw while the source stays transparent
			for len(sp) >= 4 && len(dp) >= 4 && sp[3] == sa8 {
				sp, dp = sp[4:], dp[4:]
			}
			continue
		}
		lab := float32(da8) * (1.0 / 255)
		ia := float32(lab * (1 - sa))
		ao := sa + ia
		if ao <= 0 {
			for len(sp) >= 4 && len(dp) >= 4 && sp[3] == sa8 && dp[3] == da8 {
				dp[0], dp[1], dp[2], dp[3] = 0, 0, 0, 0
				sp, dp = sp[4:], dp[4:]
			}
			continue
		}
		k := 1 / ao
		qao := l8q(ao)
		if len(sp) >= 4*64 {
			if f := s.fullFor(sa, ia, k, ao, len(sp)/4); f != nil {
				i := lutRun(dp, sp, f, sa8, da8, qao)
				s.mTbl, s.mSa8, s.mDa8, s.mOp, s.mQao = f, sa8, da8, op, qao
				sp, dp = sp[i:], dp[i:]
				continue
			}
			t := &s.tab
			if !t.valid || t.sa != sa || t.ia != ia {
				for v := 0; v < 256; v++ {
					t.a[v] = float32(v) * (1.0 / 255) * sa
					t.b[v] = float32(v) * (1.0 / 255) * ia
				}
				t.valid, t.sa, t.ia = true, sa, ia
			}
			a, b := &t.a, &t.b
			for len(sp) >= 4 && len(dp) >= 4 && sp[3] == sa8 && dp[3] == da8 {
				v0 := a[sp[0]] + b[dp[0]]
				v1 := a[sp[1]] + b[dp[1]]
				v2 := a[sp[2]] + b[dp[2]]
				if ao != 1 {
					v0, v1, v2 = v0*k, v1*k, v2*k
				}
				dp[0], dp[1], dp[2], dp[3] = l8q(v0), l8q(v1), l8q(v2), qao
				sp, dp = sp[4:], dp[4:]
			}
			continue
		}
		for len(sp) >= 4 && len(dp) >= 4 && sp[3] == sa8 && dp[3] == da8 {
			for c := 0; c < 3; c++ {
				v := float32(float32(sp[c])*(1.0/255)*sa) + float32(float32(dp[c])*(1.0/255)*ia)
				if ao != 1 {
					v *= k
				}
				dp[c] = l8q(v)
			}
			dp[3] = qao
			sp, dp = sp[4:], dp[4:]
		}
	}
}

// lutRun draws pixels with the result table f while both sides keep the run's
// alphas (sa8 and da8, which the first pixel has), and returns how many bytes
// it drew.
func lutRun(dp, sp []uint8, f *[65536]uint8, sa8, da8, qao uint8) int {
	n4 := min(len(sp), len(dp)) &^ 3
	i := 0
	// Two pixels a step while both have the run's alphas: one
	// 64-bit load on each side checks them together.
	sm := uint64(sa8)<<24 | uint64(sa8)<<56
	dm := uint64(da8)<<24 | uint64(da8)<<56
	q := uint64(qao)<<24 | uint64(qao)<<56
	for ; i+8 <= n4; i += 8 {
		sw := binary.LittleEndian.Uint64(sp[i : i+8])
		dw := binary.LittleEndian.Uint64(dp[i : i+8])
		if sw&0xff000000ff000000 != sm || dw&0xff000000ff000000 != dm {
			break
		}
		r := uint64(f[uint16(sw&0xff)<<8|uint16(dw&0xff)]) |
			uint64(f[uint16(sw>>8&0xff)<<8|uint16(dw>>8&0xff)])<<8 |
			uint64(f[uint16(sw>>16&0xff)<<8|uint16(dw>>16&0xff)])<<16 |
			uint64(f[uint16(sw>>32&0xff)<<8|uint16(dw>>32&0xff)])<<32 |
			uint64(f[uint16(sw>>40&0xff)<<8|uint16(dw>>40&0xff)])<<40 |
			uint64(f[uint16(sw>>48&0xff)<<8|uint16(dw>>48&0xff)])<<48 | q
		binary.LittleEndian.PutUint64(dp[i:i+8], r)
	}
	for ; i < n4; i += 4 {
		sw := binary.LittleEndian.Uint32(sp[i : i+4])
		dw := binary.LittleEndian.Uint32(dp[i : i+4])
		if uint8(sw>>24) != sa8 || uint8(dw>>24) != da8 {
			break
		}
		r := uint32(f[uint16(sw&0xff)<<8|uint16(dw&0xff)]) |
			uint32(f[uint16(sw>>8&0xff)<<8|uint16(dw>>8&0xff)])<<8 |
			uint32(f[uint16(sw>>16&0xff)<<8|uint16(dw>>16&0xff)])<<16 |
			uint32(qao)<<24
		binary.LittleEndian.PutUint32(dp[i:i+4], r)
	}
	return i
}
