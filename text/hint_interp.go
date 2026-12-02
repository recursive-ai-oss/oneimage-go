package text

import (
	"errors"
	"math"
)

// A TrueType instruction interpreter for grid-fitting glyphs at one size, in
// the backward-compatible rendering mode of interpreter version 40 as used
// for grey-scale text: the instructions run in full and GETINFO reports
// version 40, but a point moves only along y, and none moves once both IUP
// instructions have run; delta instructions move only points that an earlier
// instruction already moved in y. Font programs are untrusted: stack, storage,
// control values, twilight points and function tables are bounded by maxp and
// fixed caps, every point and index is checked, and the instruction count of
// every program is limited. Any violation aborts the program, and the caller
// draws the glyph unhinted.
//
// References: Microsoft's OpenType specification, "The TrueType Instruction
// Set" and "TrueType Instruction Set Reference"; Apple's TrueType Reference
// Manual.

var errHint = errors.New("text: font program failed")

const (
	hintMaxCall     = 32      // call depth
	hintMaxStack    = 1 << 14 // stack cap
	hintMaxStore    = 1 << 14
	hintMaxCVT      = 1 << 16
	hintMaxTwilight = 1 << 12
	hintMaxFuncs    = 1 << 12
	hintMaxLoop     = 0xFFFF
)

const (
	tagOn     = 1
	tagTouchX = 8
	tagTouchY = 16
)

type vec struct{ x, y int32 }

// hzone is a set of points: the glyph outline or the twilight zone.
type hzone struct {
	org, cur []vec
	tags     []uint8
	ends     []int // last point index of every contour
	n        int
}

func newHZone(n int) *hzone {
	return &hzone{org: make([]vec, n), cur: make([]vec, n), tags: make([]uint8, n), n: n}
}

func (z *hzone) clone() *hzone {
	return &hzone{org: append([]vec(nil), z.org...), cur: append([]vec(nil), z.cur...), tags: append([]uint8(nil), z.tags...), ends: z.ends, n: z.n}
}

type hgs struct {
	rp0, rp1, rp2 int
	pv, fv, dv    vec // F2Dot14 unit vectors; dv is the dual projection vector
	loop          int
	minDist       int32
	round         uint8
	period        int32 // super rounding
	phase         int32
	threshold     int32
	autoFlip      bool
	cvtCutin      int32
	swCutin       int32
	swValue       int32
	deltaBase     int32
	deltaShift    int32
	instruct      int32
	zp0, zp1, zp2 int // 0 twilight, 1 glyph
}

const (
	rndGrid uint8 = iota
	rndHalf
	rndDouble
	rndDown
	rndUp
	rndOff
	rndSuper
	rndSuper45
)

func hintDefaultGS() hgs {
	return hgs{
		pv: vec{0x4000, 0}, fv: vec{0x4000, 0}, dv: vec{0x4000, 0}, loop: 1, minDist: 64, round: rndGrid,
		period: 64, autoFlip: true, cvtCutin: 68, deltaBase: 9, deltaShift: 3, zp0: 1, zp1: 1, zp2: 1,
	}
}

type hintFunc struct {
	prog       int // 0 fpgm, 1 prep
	start, end int
	ok         bool
}

type hintFrame struct {
	retProg int
	retIP   int
	fn      *hintFunc
	count   int
}

// interp runs programs against one size.
type interp struct {
	hf       *hintFace
	scale    int64 // 26.6 units per font unit, 16.16
	ppem     int32
	stack    []int32
	cvt      []int32
	storage  []int32
	twilight *hzone
	glyph    *hzone
	zones    [2]*hzone
	gs       hgs
	defGS    hgs
	funcs    []hintFunc
	idefs    map[int]hintFunc
	progs    [3][]byte // fpgm, prep, the glyph program
	frames   []hintFrame
	steps    *int // remaining instruction budget (shared per top-level glyph)
	local    int  // remaining budget of the running program
	inGlyph  bool
	allowDef bool
	iupX     bool
	iupY     bool
	bad      bool
	maxStack int
}

func (it *interp) fail() { it.bad = true }

func (it *interp) push(v int32) {
	if len(it.stack) >= it.maxStack {
		it.fail()
		return
	}
	it.stack = append(it.stack, v)
}

func (it *interp) pop() int32 {
	n := len(it.stack)
	if n == 0 {
		it.fail()
		return 0
	}
	v := it.stack[n-1]
	it.stack = it.stack[:n-1]
	return v
}

func (it *interp) charge(n int) {
	if n < 0 {
		n = 0
	}
	it.local -= n
	*it.steps -= n
	if it.local < 0 || *it.steps < 0 {
		it.fail()
	}
}

// ---- arithmetic on 26.6 and F2Dot14 values

func mulDiv(a, b, c int32) int32 {
	if c == 0 {
		return 0x7FFFFFFF
	}
	n := int64(a) * int64(b)
	neg := (n < 0) != (c < 0)
	if n < 0 {
		n = -n
	}
	d := int64(c)
	if d < 0 {
		d = -d
	}
	r := (n + d/2) / d
	if neg {
		r = -r
	}
	return clampI32(r)
}

func mulDivNoRound(a, b, c int32) int32 {
	if c == 0 {
		return 0x7FFFFFFF
	}
	n := int64(a) * int64(b)
	neg := (n < 0) != (c < 0)
	if n < 0 {
		n = -n
	}
	d := int64(c)
	if d < 0 {
		d = -d
	}
	r := n / d
	if neg {
		r = -r
	}
	return clampI32(r)
}

func clampI32(v int64) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	if v < math.MinInt32 {
		return math.MinInt32
	}
	return int32(v)
}

func absI32(v int32) int32 {
	if v < 0 {
		if v == math.MinInt32 {
			return math.MaxInt32
		}
		return -v
	}
	return v
}

// scaleFU scales a font-unit value to 26.6 with the size's 16.16 factor,
// rounding to nearest with ties away from zero.
func (it *interp) scaleFU(v int32) int32 {
	n := int64(v) * it.scale
	neg := n < 0
	if neg {
		n = -n
	}
	n = (n + 0x8000) >> 16
	if neg {
		n = -n
	}
	return clampI32(n)
}

func (it *interp) project(dx, dy int32) int32 {
	return clampI32((int64(dx)*int64(it.gs.pv.x) + int64(dy)*int64(it.gs.pv.y) + 0x2000) >> 14)
}

func (it *interp) dualProject(dx, dy int32) int32 {
	return clampI32((int64(dx)*int64(it.gs.dv.x) + int64(dy)*int64(it.gs.dv.y) + 0x2000) >> 14)
}

func unitVec(x, y int32) (vec, bool) {
	if x == 0 && y == 0 {
		return vec{}, false
	}
	l := math.Sqrt(float64(x)*float64(x) + float64(y)*float64(y))
	return vec{int32(math.Round(float64(x) / l * 16384)), int32(math.Round(float64(y) / l * 16384))}, true
}

func (it *interp) roundVal(d int32) int32 {
	switch it.gs.round {
	case rndOff:
		return d
	case rndGrid:
		if d >= 0 {
			return (d + 32) &^ 63
		}
		v := -((-d + 32) &^ 63)
		return v
	case rndHalf:
		if d >= 0 {
			return (d &^ 63) + 32
		}
		return -((-d &^ 63) + 32)
	case rndDouble:
		if d >= 0 {
			return (d + 16) &^ 31
		}
		return -((-d + 16) &^ 31)
	case rndDown:
		if d >= 0 {
			return d &^ 63
		}
		return -((-d) &^ 63)
	case rndUp:
		if d >= 0 {
			return (d + 63) &^ 63
		}
		return -((-d + 63) &^ 63)
	}
	g := &it.gs
	p := g.period
	if p <= 0 {
		return d
	}
	if d >= 0 {
		v := (d - g.phase + g.threshold) / p * p
		if d-g.phase+g.threshold < 0 {
			v = 0
		}
		v += g.phase
		if v < 0 {
			v = g.phase
		}
		return v
	}
	t := g.threshold - g.phase - d
	v := t / p * p
	if t < 0 {
		v = 0
	}
	v = -v - g.phase
	if v > 0 {
		v = -g.phase
	}
	return v
}

// ---- moves

// moveAlong moves point i of zone z by the projected distance d along the
// freedom vector.
func (it *interp) moveAlong(z *hzone, i int, d int32) {
	f, p := it.gs.fv, it.gs.pv
	v := int32((int64(f.x)*int64(p.x) + int64(f.y)*int64(p.y)) >> 14)
	if absI32(v) < 0x400 {
		return
	}
	var dx, dy int32
	if f.x != 0 {
		dx = mulDiv(d, f.x, v)
	}
	if f.y != 0 {
		dy = mulDiv(d, f.y, v)
	}
	it.shiftPoint(z, i, dx, dy, f.x != 0, f.y != 0)
}

// shiftPoint moves a point and records the touch. In the backward-compatible
// mode of a glyph program a point of the outline moves only in y, and not at
// all after both IUP instructions have run.
func (it *interp) shiftPoint(z *hzone, i int, dx, dy int32, tx, ty bool) {
	if it.inGlyph && z == it.glyph {
		if tx {
			z.tags[i] |= tagTouchX
		}
		if ty {
			z.tags[i] |= tagTouchY
		}
		if it.iupX && it.iupY {
			return
		}
		z.cur[i].y += dy
		return
	}
	if tx {
		z.cur[i].x += dx
		z.tags[i] |= tagTouchX
	}
	if ty {
		z.cur[i].y += dy
		z.tags[i] |= tagTouchY
	}
}

func (it *interp) zone(n int) *hzone { return it.zones[n&1] }

// chk validates a point index in a zone.
func (it *interp) chk(z *hzone, i int32) bool {
	if i < 0 || int(i) >= z.n {
		it.fail()
		return false
	}
	return true
}

func (it *interp) setZone(v int32) int {
	if v != 0 && v != 1 {
		it.fail()
		return 1
	}
	return int(v)
}

func (it *interp) cvtAt(i int32) int32 {
	if i < 0 || int(i) >= len(it.cvt) {
		it.fail()
		return 0
	}
	return it.cvt[i]
}

// skipTo scans forward from ip over the instruction stream (push data
// included) for one of the stops at nesting level 0; it returns the index just
// after the stop and which opcode ended it.
func hintSkip(code []byte, ip int, elseStops bool) (int, byte, bool) {
	depth := 0
	for ip < len(code) {
		op := code[ip]
		ip += hintInsLen(code, ip)
		switch op {
		case 0x58: // IF
			depth++
		case 0x1B: // ELSE
			if depth == 0 && elseStops {
				return ip, op, true
			}
		case 0x59: // EIF
			if depth == 0 {
				return ip, op, true
			}
			depth--
		}
	}
	return ip, 0, false
}

// hintInsLen returns the length of the instruction at ip, push data included.
func hintInsLen(code []byte, ip int) int {
	op := code[ip]
	switch {
	case op == 0x40:
		if ip+1 < len(code) {
			return 2 + int(code[ip+1])
		}
		return 2
	case op == 0x41:
		if ip+1 < len(code) {
			return 2 + 2*int(code[ip+1])
		}
		return 2
	case op >= 0xB0 && op <= 0xB7:
		return 2 + int(op-0xB0)
	case op >= 0xB8 && op <= 0xBF:
		return 1 + 2*(int(op-0xB8)+1)
	}
	return 1
}

var errBudget = errors.New("text: font program budget")

// run executes code until it ends. budget is the instruction allowance of this
// program.
func (it *interp) run(prog int, budget int) error {
	it.local = budget
	it.frames = it.frames[:0]
	cp := prog
	cur := it.progs[cp]
	ip := 0
	for {
		if it.bad {
			return errHint
		}
		if ip >= len(cur) {
			if len(it.frames) > 0 {
				// A function that runs off its end ends like ENDF.
				fr := it.frames[len(it.frames)-1]
				it.frames = it.frames[:len(it.frames)-1]
				cp, ip = fr.retProg, fr.retIP
				cur = it.progs[cp]
				continue
			}
			return nil
		}
		it.charge(1)
		if it.bad {
			return errHint
		}
		start := ip
		op := cur[ip]
		ip++
		switch {
		case op >= 0xB0 && op <= 0xB7: // PUSHB
			n := int(op-0xB0) + 1
			if ip+n > len(cur) {
				return errHint
			}
			for k := 0; k < n; k++ {
				it.push(int32(cur[ip+k]))
			}
			ip += n
			continue
		case op >= 0xB8 && op <= 0xBF: // PUSHW
			n := int(op-0xB8) + 1
			if ip+2*n > len(cur) {
				return errHint
			}
			for k := 0; k < n; k++ {
				it.push(int32(int16(uint16(cur[ip+2*k])<<8 | uint16(cur[ip+2*k+1]))))
			}
			ip += 2 * n
			continue
		case op >= 0xC0 && op <= 0xDF:
			it.mdrp(op)
			continue
		case op >= 0xE0:
			it.mirp(op)
			continue
		}
		switch op {
		case 0x40: // NPUSHB
			if ip >= len(cur) {
				return errHint
			}
			n := int(cur[ip])
			ip++
			if ip+n > len(cur) {
				return errHint
			}
			for k := 0; k < n; k++ {
				it.push(int32(cur[ip+k]))
			}
			ip += n
		case 0x41: // NPUSHW
			if ip >= len(cur) {
				return errHint
			}
			n := int(cur[ip])
			ip++
			if ip+2*n > len(cur) {
				return errHint
			}
			for k := 0; k < n; k++ {
				it.push(int32(int16(uint16(cur[ip+2*k])<<8 | uint16(cur[ip+2*k+1]))))
			}
			ip += 2 * n
		case 0x00, 0x01: // SVTCA
			v := axisVec(op & 1)
			it.gs.pv, it.gs.fv, it.gs.dv = v, v, v
		case 0x02, 0x03:
			v := axisVec(op & 1)
			it.gs.pv, it.gs.dv = v, v
		case 0x04, 0x05:
			it.gs.fv = axisVec(op & 1)
		case 0x06, 0x07, 0x08, 0x09: // SPVTL, SFVTL
			p1, p2 := it.pop(), it.pop()
			it.lineVec(op, p1, p2, false)
		case 0x86, 0x87: // SDPVTL
			p1, p2 := it.pop(), it.pop()
			it.lineVec(op, p1, p2, true)
		case 0x0A: // SPVFS
			y, x := it.pop(), it.pop()
			if v, ok := unitVec(int32(int16(x)), int32(int16(y))); ok {
				it.gs.pv, it.gs.dv = v, v
			} else {
				it.fail()
			}
		case 0x0B: // SFVFS
			y, x := it.pop(), it.pop()
			if v, ok := unitVec(int32(int16(x)), int32(int16(y))); ok {
				it.gs.fv = v
			} else {
				it.fail()
			}
		case 0x0C:
			it.push(it.gs.pv.x)
			it.push(it.gs.pv.y)
		case 0x0D:
			it.push(it.gs.fv.x)
			it.push(it.gs.fv.y)
		case 0x0E:
			it.gs.fv = it.gs.pv
		case 0x0F:
			it.isect()
		case 0x10:
			it.gs.rp0 = int(it.pop())
		case 0x11:
			it.gs.rp1 = int(it.pop())
		case 0x12:
			it.gs.rp2 = int(it.pop())
		case 0x13:
			it.gs.zp0 = it.setZone(it.pop())
		case 0x14:
			it.gs.zp1 = it.setZone(it.pop())
		case 0x15:
			it.gs.zp2 = it.setZone(it.pop())
		case 0x16:
			z := it.setZone(it.pop())
			it.gs.zp0, it.gs.zp1, it.gs.zp2 = z, z, z
		case 0x17: // SLOOP
			n := it.pop()
			if n < 1 || n > hintMaxLoop {
				it.fail()
			} else {
				it.gs.loop = int(n)
			}
		case 0x18:
			it.gs.round = rndGrid
		case 0x19:
			it.gs.round = rndHalf
		case 0x1A:
			it.gs.minDist = it.pop()
		case 0x1B: // ELSE reached while executing the true branch
			next, _, ok := hintSkip(cur, ip, false)
			if !ok {
				return errHint
			}
			ip = next
		case 0x1C: // JMPR
			off := int(it.pop())
			ip = start + off
			if off == 0 || ip < 0 || ip > len(cur) {
				return errHint
			}
		case 0x78, 0x79: // JROT, JROF
			e, off := it.pop(), int(it.pop())
			if (op == 0x78) == (e != 0) {
				ip = start + off
				if off == 0 || ip < 0 || ip > len(cur) {
					return errHint
				}
			}
		case 0x1D:
			it.gs.cvtCutin = it.pop()
		case 0x1E:
			it.gs.swCutin = it.pop()
		case 0x1F:
			it.gs.swValue = it.scaleFU(it.pop())
		case 0x20:
			v := it.pop()
			it.push(v)
			it.push(v)
		case 0x21:
			it.pop()
		case 0x22:
			it.stack = it.stack[:0]
		case 0x23:
			a, b := it.pop(), it.pop()
			it.push(a)
			it.push(b)
		case 0x24:
			it.push(int32(len(it.stack)))
		case 0x25: // CINDEX
			k := int(it.pop())
			if k < 1 || k > len(it.stack) {
				it.fail()
			} else {
				it.push(it.stack[len(it.stack)-k])
			}
		case 0x26: // MINDEX
			k := int(it.pop())
			if k < 1 || k > len(it.stack) {
				it.fail()
			} else {
				i := len(it.stack) - k
				v := it.stack[i]
				copy(it.stack[i:], it.stack[i+1:])
				it.stack[len(it.stack)-1] = v
			}
		case 0x27: // ALIGNPTS
			p1, p2 := it.pop(), it.pop()
			z0, z1 := it.zone(it.gs.zp0), it.zone(it.gs.zp1)
			if it.chk(z1, p1) && it.chk(z0, p2) {
				d := it.project(z0.cur[p2].x-z1.cur[p1].x, z0.cur[p2].y-z1.cur[p1].y) / 2
				it.moveAlong(z1, int(p1), d)
				it.moveAlong(z0, int(p2), -d)
			}
		case 0x29: // UTP
			p := it.pop()
			z := it.zone(it.gs.zp0)
			if it.chk(z, p) {
				var mask uint8 = 0xFF
				if it.gs.fv.x != 0 {
					mask &^= tagTouchX
				}
				if it.gs.fv.y != 0 {
					mask &^= tagTouchY
				}
				z.tags[p] &= mask
			}
		case 0x2A, 0x2B: // LOOPCALL, CALL
			f := int(it.pop())
			count := 1
			if op == 0x2A {
				count = int(it.pop())
				if count < 0 || count > hintMaxLoop {
					it.fail()
					break
				}
				it.charge(count)
			}
			if it.bad || count == 0 {
				break
			}
			fn, ok := it.function(f)
			if !ok || len(it.frames) >= hintMaxCall {
				return errHint
			}
			it.frames = append(it.frames, hintFrame{retProg: cp, retIP: ip, fn: fn, count: count})
			cp, ip = fn.prog, fn.start
			cur = it.progs[cp][:fn.end+1]
		case 0x2C: // FDEF
			f := int(it.pop())
			if !it.allowDef || f < 0 || f >= hintMaxFuncs {
				return errHint
			}
			end := hintFindEndf(cur, ip)
			if end < 0 {
				return errHint
			}
			if f >= len(it.funcs) {
				it.funcs = append(it.funcs, make([]hintFunc, f+1-len(it.funcs))...)
			}
			it.funcs[f] = hintFunc{prog: cp, start: ip, end: end, ok: true}
			ip = end + 1
		case 0x89: // IDEF
			opc := int(it.pop())
			if !it.allowDef || opc < 0 || opc > 255 || len(it.idefs) > 256 {
				return errHint
			}
			end := hintFindEndf(cur, ip)
			if end < 0 {
				return errHint
			}
			if it.idefs == nil {
				it.idefs = map[int]hintFunc{}
			}
			it.idefs[opc] = hintFunc{prog: cp, start: ip, end: end, ok: true}
			ip = end + 1
		case 0x2D: // ENDF
			if len(it.frames) == 0 {
				return errHint
			}
			fr := &it.frames[len(it.frames)-1]
			fr.count--
			if fr.count > 0 {
				ip = fr.fn.start
				break
			}
			cp, ip = fr.retProg, fr.retIP
			cur = it.progs[cp]
			it.frames = it.frames[:len(it.frames)-1]
		case 0x2E, 0x2F: // MDAP
			p := it.pop()
			z := it.zone(it.gs.zp0)
			if it.chk(z, p) {
				var d int32
				if op&1 != 0 {
					cur := it.project(z.cur[p].x, z.cur[p].y)
					d = it.roundVal(cur) - cur
				}
				it.moveAlong(z, int(p), d)
				it.gs.rp0, it.gs.rp1 = int(p), int(p)
			}
		case 0x30, 0x31:
			it.iup(op & 1)
		case 0x32, 0x33:
			it.shp(op & 1)
		case 0x34, 0x35:
			it.shc(op & 1)
		case 0x36, 0x37:
			it.shz(op & 1)
		case 0x38:
			it.shpix()
		case 0x39:
			it.ip()
		case 0x3A, 0x3B:
			it.msirp(op & 1)
		case 0x3C:
			it.alignrp()
		case 0x3D:
			it.gs.round = rndDouble
		case 0x3E, 0x3F:
			it.miap(op & 1)
		case 0x42: // WS
			v, i := it.pop(), int(it.pop())
			if i < 0 || i >= len(it.storage) {
				it.fail()
			} else {
				it.storage[i] = v
			}
		case 0x43:
			i := int(it.pop())
			if i < 0 || i >= len(it.storage) {
				it.fail()
			} else {
				it.push(it.storage[i])
			}
		case 0x44: // WCVTP
			v, i := it.pop(), it.pop()
			if i < 0 || int(i) >= len(it.cvt) {
				it.fail()
			} else {
				it.cvt[i] = v
			}
		case 0x45:
			it.push(it.cvtAt(it.pop()))
		case 0x70: // WCVTF
			v, i := it.pop(), it.pop()
			if i < 0 || int(i) >= len(it.cvt) {
				it.fail()
			} else {
				it.cvt[i] = it.scaleFU(v)
			}
		case 0x46, 0x47: // GC
			p := it.pop()
			z := it.zone(it.gs.zp2)
			if it.chk(z, p) {
				if op&1 == 0 {
					it.push(it.project(z.cur[p].x, z.cur[p].y))
				} else {
					it.push(it.dualProject(z.org[p].x, z.org[p].y))
				}
			}
		case 0x48: // SCFS
			v, p := it.pop(), it.pop()
			z := it.zone(it.gs.zp2)
			if it.chk(z, p) {
				c := it.project(z.cur[p].x, z.cur[p].y)
				it.moveAlong(z, int(p), v-c)
				if it.gs.zp2 == 0 {
					z.org[p] = z.cur[p]
				}
			}
		case 0x49, 0x4A: // MD
			k, l := it.pop(), it.pop()
			z1, z0 := it.zone(it.gs.zp1), it.zone(it.gs.zp0)
			if it.chk(z1, k) && it.chk(z0, l) {
				if op == 0x49 {
					it.push(it.project(z0.cur[l].x-z1.cur[k].x, z0.cur[l].y-z1.cur[k].y))
				} else {
					it.push(it.dualProject(z0.org[l].x-z1.org[k].x, z0.org[l].y-z1.org[k].y))
				}
			}
		case 0x4B, 0x4C:
			it.push(it.ppem)
		case 0x4D:
			it.gs.autoFlip = true
		case 0x4E:
			it.gs.autoFlip = false
		case 0x4F: // DEBUG
			it.pop()
		case 0x50, 0x51, 0x52, 0x53, 0x54, 0x55:
			b, a := it.pop(), it.pop()
			var r bool
			switch op {
			case 0x50:
				r = a < b
			case 0x51:
				r = a <= b
			case 0x52:
				r = a > b
			case 0x53:
				r = a >= b
			case 0x54:
				r = a == b
			default:
				r = a != b
			}
			it.push(b2i(r))
		case 0x56:
			it.push(b2i(it.roundVal(it.pop())&127 == 64))
		case 0x57:
			it.push(b2i(it.roundVal(it.pop())&127 == 0))
		case 0x58: // IF
			if it.pop() == 0 {
				next, stop, ok := hintSkip(cur, ip, true)
				if !ok {
					return errHint
				}
				_ = stop
				ip = next
			}
		case 0x59:
		case 0x5A:
			b, a := it.pop(), it.pop()
			it.push(b2i(a != 0 && b != 0))
		case 0x5B:
			b, a := it.pop(), it.pop()
			it.push(b2i(a != 0 || b != 0))
		case 0x5C:
			it.push(b2i(it.pop() == 0))
		case 0x5D, 0x71, 0x72:
			it.deltap(op)
		case 0x73, 0x74, 0x75:
			it.deltac(op)
		case 0x5E:
			v := it.pop()
			if v < 0 || v > 0xFFFF {
				it.fail()
			} else {
				it.gs.deltaBase = v
			}
		case 0x5F:
			v := it.pop()
			if v < 0 || v > 6 {
				it.fail()
			} else {
				it.gs.deltaShift = v
			}
		case 0x60:
			b, a := it.pop(), it.pop()
			it.push(clampI32(int64(a) + int64(b)))
		case 0x61:
			b, a := it.pop(), it.pop()
			it.push(clampI32(int64(a) - int64(b)))
		case 0x62: // DIV
			b, a := it.pop(), it.pop()
			if b == 0 {
				it.fail()
			} else {
				it.push(mulDivNoRound(a, 64, b))
			}
		case 0x63:
			b, a := it.pop(), it.pop()
			it.push(mulDiv(a, b, 64))
		case 0x64:
			it.push(absI32(it.pop()))
		case 0x65:
			it.push(-it.pop())
		case 0x66:
			it.push(it.pop() &^ 63)
		case 0x67:
			it.push(clampI32(int64(it.pop()+63) &^ 63))
		case 0x68, 0x69, 0x6A, 0x6B:
			it.push(it.roundVal(it.pop()))
		case 0x6C, 0x6D, 0x6E, 0x6F:
		case 0x76, 0x77:
			it.sround(op == 0x77, it.pop())
		case 0x7A:
			it.gs.round = rndOff
		case 0x7C:
			it.gs.round = rndUp
		case 0x7D:
			it.gs.round = rndDown
		case 0x7E, 0x7F: // SANGW, AA
			it.pop()
		case 0x80: // FLIPPT
			it.flipPoints()
		case 0x81, 0x82: // FLIPRGON, FLIPRGOFF
			hi, lo := it.pop(), it.pop()
			z := it.glyph
			if lo < 0 || hi < lo || int(hi) >= z.n {
				it.fail()
			} else if !(it.iupX && it.iupY) {
				it.charge(int(hi-lo) + 1)
				for i := lo; i <= hi && !it.bad; i++ {
					if op == 0x81 {
						z.tags[i] |= tagOn
					} else {
						z.tags[i] &^= tagOn
					}
				}
			}
		case 0x85: // SCANCTRL
			it.pop()
		case 0x8D: // SCANTYPE
			it.pop()
		case 0x88: // GETINFO
			it.push(it.getInfo(it.pop()))
		case 0x8A: // ROLL
			a, b, c := it.pop(), it.pop(), it.pop()
			it.push(b)
			it.push(a)
			it.push(c)
		case 0x8B:
			b, a := it.pop(), it.pop()
			it.push(max(a, b))
		case 0x8C:
			b, a := it.pop(), it.pop()
			it.push(min(a, b))
		case 0x8E: // INSTCTRL
			sel, v := it.pop(), it.pop()
			if sel < 1 || sel > 3 {
				break
			}
			bit := int32(1) << (sel - 1)
			if v != 0 && v != bit {
				break
			}
			if sel != 3 && it.inGlyph {
				break
			}
			it.gs.instruct = it.gs.instruct&^bit | v
		default:
			// A font may define the instruction itself.
			fn, ok := it.idefs[int(op)]
			if !ok || len(it.frames) >= hintMaxCall {
				return errHint
			}
			it.frames = append(it.frames, hintFrame{retProg: cp, retIP: ip, fn: &fn, count: 1})
			cp, ip = fn.prog, fn.start
			cur = it.progs[cp][:fn.end+1]
		}
	}
}

func b2i(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

func axisVec(a byte) vec {
	if a == 0 {
		return vec{0, 0x4000}
	}
	return vec{0x4000, 0}
}

func hintFindEndf(code []byte, ip int) int {
	for ip < len(code) {
		if code[ip] == 0x2D {
			return ip
		}
		if code[ip] == 0x2C || code[ip] == 0x89 {
			return -1 // no nested definitions
		}
		ip += hintInsLen(code, ip)
	}
	return -1
}

func (it *interp) function(f int) (*hintFunc, bool) {
	if f < 0 || f >= len(it.funcs) || !it.funcs[f].ok {
		return nil, false
	}
	return &it.funcs[f], true
}

func (it *interp) sround(is45 bool, n int32) {
	g := &it.gs
	var period int32
	switch (n >> 6) & 3 {
	case 0:
		period = 32
	case 1:
		period = 64
	case 2:
		period = 128
	default:
		period = 64
	}
	if is45 {
		period = period * 181 / 256 * 2 / 1
		period = []int32{45, 91, 181, 91}[(n>>6)&3]
		g.round = rndSuper45
	} else {
		g.round = rndSuper
	}
	g.period = period
	g.phase = []int32{0, period / 4, period / 2, period * 3 / 4}[(n>>4)&3]
	if t := n & 15; t == 0 {
		g.threshold = period - 1
	} else {
		g.threshold = (t - 4) * period / 8
	}
}

func (it *interp) getInfo(sel int32) int32 {
	var r int32
	if sel&1 != 0 {
		r = 40
	}
	if sel&32 != 0 {
		r |= 1 << 12 // grey-scale rendering
	}
	if sel&64 != 0 {
		r |= 1 << 13 // ClearType-style rendering
	}
	if sel&1024 != 0 {
		r |= 1 << 17 // sub-pixel positioned
	}
	if sel&2048 != 0 {
		r |= 1 << 18 // symmetrical smoothing
	}
	if sel&4096 != 0 {
		r |= 1 << 19 // grey ClearType
	}
	return r
}

// lineVec implements SPVTL, SFVTL and SDPVTL.
func (it *interp) lineVec(op byte, p1, p2 int32, dual bool) {
	z1, z2 := it.zone(it.gs.zp1), it.zone(it.gs.zp2)
	if !it.chk(z2, p1) || !it.chk(z1, p2) {
		return
	}
	var ax, ay int32
	if dual {
		ax, ay = z1.org[p2].x-z2.org[p1].x, z1.org[p2].y-z2.org[p1].y
		v, ok := unitVec(ax, ay)
		if !ok {
			v, ax, ay = vec{0x4000, 0}, 0x4000, 0
		}
		if op&1 != 0 {
			v = vec{-v.y, v.x}
		}
		it.gs.dv = v
		ax, ay = z1.cur[p2].x-z2.cur[p1].x, z1.cur[p2].y-z2.cur[p1].y
	} else {
		ax, ay = z1.cur[p2].x-z2.cur[p1].x, z1.cur[p2].y-z2.cur[p1].y
	}
	v, ok := unitVec(ax, ay)
	if !ok {
		v = vec{0x4000, 0}
	}
	if op&1 != 0 {
		v = vec{-v.y, v.x}
	}
	switch op {
	case 0x06, 0x07, 0x86, 0x87:
		it.gs.pv = v
		if !dual {
			it.gs.dv = v
		}
	default:
		it.gs.fv = v
	}
}

func (it *interp) flipPoints() {
	z := it.glyph
	n := it.gs.loop
	it.gs.loop = 1
	it.charge(n)
	for ; n > 0 && !it.bad; n-- {
		p := it.pop()
		if it.chk(z, p) && !(it.iupX && it.iupY) {
			z.tags[p] ^= tagOn
		}
	}
}

func (it *interp) isect() {
	b1, b0, a1, a0, p := it.pop(), it.pop(), it.pop(), it.pop(), it.pop()
	zp, z0, z1 := it.zone(it.gs.zp2), it.zone(it.gs.zp0), it.zone(it.gs.zp1)
	if !it.chk(zp, p) || !it.chk(z1, a0) || !it.chk(z1, a1) || !it.chk(z0, b0) || !it.chk(z0, b1) {
		return
	}
	dbx, dby := int64(z0.cur[b1].x-z0.cur[b0].x), int64(z0.cur[b1].y-z0.cur[b0].y)
	dax, day := int64(z1.cur[a1].x-z1.cur[a0].x), int64(z1.cur[a1].y-z1.cur[a0].y)
	dx, dy := int64(z0.cur[b0].x-z1.cur[a0].x), int64(z0.cur[b0].y-z1.cur[a0].y)
	zp.tags[p] |= tagTouchX | tagTouchY
	disc := dax*dby - day*dbx
	var rx, ry int64
	if disc == 0 {
		rx = (int64(z1.cur[a0].x) + int64(z1.cur[a1].x) + int64(z0.cur[b0].x) + int64(z0.cur[b1].x)) / 4
		ry = (int64(z1.cur[a0].y) + int64(z1.cur[a1].y) + int64(z0.cur[b0].y) + int64(z0.cur[b1].y)) / 4
	} else {
		val := dx*dby - dy*dbx
		rx = int64(z1.cur[a0].x) + val*dax/disc
		ry = int64(z1.cur[a0].y) + val*day/disc
	}
	if it.inGlyph && zp == it.glyph {
		if !(it.iupX && it.iupY) {
			zp.cur[p].y = clampI32(ry)
		}
		return
	}
	zp.cur[p] = vec{clampI32(rx), clampI32(ry)}
}

// refPoint returns the reference of SHP, SHC and SHZ and the displacement it
// has been moved by along the freedom vector.
func (it *interp) shiftRef(a byte) (dx, dy int32, ok bool) {
	var z *hzone
	var rp int
	if a == 0 {
		z, rp = it.zone(it.gs.zp1), it.gs.rp2
	} else {
		z, rp = it.zone(it.gs.zp0), it.gs.rp1
	}
	if rp < 0 || rp >= z.n {
		it.fail()
		return 0, 0, false
	}
	d := it.project(z.cur[rp].x-z.org[rp].x, z.cur[rp].y-z.org[rp].y)
	f, p := it.gs.fv, it.gs.pv
	v := int32((int64(f.x)*int64(p.x) + int64(f.y)*int64(p.y)) >> 14)
	if absI32(v) < 0x400 {
		return 0, 0, true
	}
	if f.x != 0 {
		dx = mulDiv(d, f.x, v)
	}
	if f.y != 0 {
		dy = mulDiv(d, f.y, v)
	}
	return dx, dy, true
}

func (it *interp) shp(a byte) {
	dx, dy, ok := it.shiftRef(a)
	n := it.gs.loop
	it.gs.loop = 1
	it.charge(n)
	z := it.zone(it.gs.zp2)
	for ; n > 0 && !it.bad; n-- {
		p := it.pop()
		if ok && it.chk(z, p) {
			it.shiftPoint(z, int(p), dx, dy, it.gs.fv.x != 0, it.gs.fv.y != 0)
		}
	}
}

func (it *interp) shc(a byte) {
	c := it.pop()
	dx, dy, ok := it.shiftRef(a)
	z := it.zone(it.gs.zp2)
	if !ok {
		return
	}
	var first, last int
	if it.gs.zp2 == 0 {
		first, last = 0, z.n-1
	} else {
		if c < 0 || int(c) >= len(z.ends) {
			it.fail()
			return
		}
		if c > 0 {
			first = z.ends[c-1] + 1
		}
		last = z.ends[c]
	}
	refZ, rp := it.zone(it.gs.zp1), it.gs.rp2
	if a != 0 {
		refZ, rp = it.zone(it.gs.zp0), it.gs.rp1
	}
	it.charge(last - first + 1)
	for i := first; i <= last && i < z.n && !it.bad; i++ {
		if z == refZ && i == rp {
			continue
		}
		it.shiftPoint(z, i, dx, dy, it.gs.fv.x != 0, it.gs.fv.y != 0)
	}
}

func (it *interp) shz(a byte) {
	zn := it.pop()
	if zn != 0 && zn != 1 {
		it.fail()
		return
	}
	dx, dy, ok := it.shiftRef(a)
	if !ok {
		return
	}
	z := it.zone(int(zn))
	refZ, rp := it.zone(it.gs.zp1), it.gs.rp2
	if a != 0 {
		refZ, rp = it.zone(it.gs.zp0), it.gs.rp1
	}
	end := z.n
	if int(zn) == 1 && end >= 4 {
		end -= 4 // the phantom points stay
	}
	it.charge(end)
	for i := 0; i < end && !it.bad; i++ {
		if z == refZ && i == rp {
			continue
		}
		it.shiftPoint(z, i, dx, dy, it.gs.fv.x != 0, it.gs.fv.y != 0)
	}
}

func (it *interp) shpix() {
	amt := it.pop()
	f := it.gs.fv
	dx, dy := mulDiv(amt, f.x, 0x4000), mulDiv(amt, f.y, 0x4000)
	n := it.gs.loop
	it.gs.loop = 1
	it.charge(n)
	z := it.zone(it.gs.zp2)
	for ; n > 0 && !it.bad; n-- {
		p := it.pop()
		if !it.chk(z, p) {
			continue
		}
		if it.inGlyph && z == it.glyph && z.tags[p]&tagTouchY == 0 {
			continue
		}
		it.shiftPoint(z, int(p), dx, dy, f.x != 0, f.y != 0)
	}
}

func (it *interp) ip() {
	n := it.gs.loop
	it.gs.loop = 1
	it.charge(n)
	z0, z1, z2 := it.zone(it.gs.zp0), it.zone(it.gs.zp1), it.zone(it.gs.zp2)
	if it.gs.rp1 < 0 || it.gs.rp1 >= z0.n || it.gs.rp2 < 0 || it.gs.rp2 >= z1.n {
		it.fail()
		return
	}
	ob := z0.org[it.gs.rp1]
	cb := z0.cur[it.gs.rp1]
	oldRange := it.dualProject(z1.org[it.gs.rp2].x-ob.x, z1.org[it.gs.rp2].y-ob.y)
	curRange := it.project(z1.cur[it.gs.rp2].x-cb.x, z1.cur[it.gs.rp2].y-cb.y)
	for ; n > 0 && !it.bad; n-- {
		p := it.pop()
		if !it.chk(z2, p) {
			continue
		}
		od := it.dualProject(z2.org[p].x-ob.x, z2.org[p].y-ob.y)
		cd := it.project(z2.cur[p].x-cb.x, z2.cur[p].y-cb.y)
		nd := od
		if od != 0 && oldRange != 0 {
			nd = mulDiv(od, curRange, oldRange)
		}
		it.moveAlong(z2, int(p), nd-cd)
	}
}

func (it *interp) msirp(a byte) {
	d, p := it.pop(), it.pop()
	z0, z1 := it.zone(it.gs.zp0), it.zone(it.gs.zp1)
	if !it.chk(z1, p) || !it.chk(z0, int32(it.gs.rp0)) {
		return
	}
	rp := it.gs.rp0
	if it.gs.zp1 == 0 {
		z1.org[p] = z0.org[rp]
		z1.cur[p] = z1.org[p]
	}
	cd := it.project(z1.cur[p].x-z0.cur[rp].x, z1.cur[p].y-z0.cur[rp].y)
	it.moveAlong(z1, int(p), d-cd)
	it.gs.rp1 = it.gs.rp0
	it.gs.rp2 = int(p)
	if a != 0 {
		it.gs.rp0 = int(p)
	}
}

func (it *interp) alignrp() {
	n := it.gs.loop
	it.gs.loop = 1
	it.charge(n)
	z0, z1 := it.zone(it.gs.zp0), it.zone(it.gs.zp1)
	if !it.chk(z0, int32(it.gs.rp0)) {
		return
	}
	rp := it.gs.rp0
	for ; n > 0 && !it.bad; n-- {
		p := it.pop()
		if it.chk(z1, p) {
			d := it.project(z1.cur[p].x-z0.cur[rp].x, z1.cur[p].y-z0.cur[rp].y)
			it.moveAlong(z1, int(p), -d)
		}
	}
}

func (it *interp) miap(a byte) {
	ci, p := it.pop(), it.pop()
	z := it.zone(it.gs.zp0)
	if !it.chk(z, p) {
		return
	}
	d := it.cvtAt(ci)
	if it.bad {
		return
	}
	if it.gs.zp0 == 0 {
		z.org[p] = vec{mulDiv(d, it.gs.fv.x, 0x4000), mulDiv(d, it.gs.fv.y, 0x4000)}
		z.cur[p] = z.org[p]
	}
	od := it.project(z.cur[p].x, z.cur[p].y)
	if a != 0 {
		if absI32(d-od) > it.gs.cvtCutin {
			d = od
		}
		d = it.roundVal(d)
	}
	it.moveAlong(z, int(p), d-od)
	it.gs.rp0, it.gs.rp1 = int(p), int(p)
}

func (it *interp) minDistance(orgDist, d int32) int32 {
	m := it.gs.minDist
	if orgDist >= 0 {
		if d < m {
			d = m
		}
	} else if d > -m {
		d = -m
	}
	return d
}

func (it *interp) mdrp(op byte) {
	p := it.pop()
	z0, z1 := it.zone(it.gs.zp0), it.zone(it.gs.zp1)
	rp := it.gs.rp0
	if !it.chk(z1, p) || !it.chk(z0, int32(rp)) {
		return
	}
	od := it.dualProject(z1.org[p].x-z0.org[rp].x, z1.org[p].y-z0.org[rp].y)
	if absI32(od-it.gs.swValue) < it.gs.swCutin {
		if od >= 0 {
			od = it.gs.swValue
		} else {
			od = -it.gs.swValue
		}
	}
	cd := it.project(z1.cur[p].x-z0.cur[rp].x, z1.cur[p].y-z0.cur[rp].y)
	d := od
	if op&4 != 0 {
		d = it.roundVal(od)
	}
	if op&8 != 0 {
		d = it.minDistance(od, d)
	}
	it.moveAlong(z1, int(p), d-cd)
	it.gs.rp1 = it.gs.rp0
	it.gs.rp2 = int(p)
	if op&16 != 0 {
		it.gs.rp0 = int(p)
	}
}

func (it *interp) mirp(op byte) {
	ci, p := it.pop(), it.pop()
	z0, z1 := it.zone(it.gs.zp0), it.zone(it.gs.zp1)
	rp := it.gs.rp0
	if !it.chk(z1, p) || !it.chk(z0, int32(rp)) {
		return
	}
	var cd int32
	if ci != -1 {
		cd = it.cvtAt(ci)
	}
	if it.bad {
		return
	}
	if absI32(cd-it.gs.swValue) < it.gs.swCutin {
		if cd >= 0 {
			cd = it.gs.swValue
		} else {
			cd = -it.gs.swValue
		}
	}
	if it.gs.zp1 == 0 {
		z1.org[p] = vec{z0.org[rp].x + mulDiv(cd, it.gs.fv.x, 0x4000), z0.org[rp].y + mulDiv(cd, it.gs.fv.y, 0x4000)}
		z1.cur[p] = z1.org[p]
	}
	od := it.dualProject(z1.org[p].x-z0.org[rp].x, z1.org[p].y-z0.org[rp].y)
	curd := it.project(z1.cur[p].x-z0.cur[rp].x, z1.cur[p].y-z0.cur[rp].y)
	if it.gs.autoFlip && (od^cd) < 0 {
		cd = -cd
	}
	if it.gs.zp0 == it.gs.zp1 && absI32(cd-od) > it.gs.cvtCutin {
		cd = od
	}
	d := cd
	if op&4 != 0 {
		d = it.roundVal(cd)
	}
	if op&8 != 0 {
		d = it.minDistance(od, d)
	}
	it.moveAlong(z1, int(p), d-curd)
	it.gs.rp1 = it.gs.rp0
	if op&16 != 0 {
		it.gs.rp0 = int(p)
	}
	it.gs.rp2 = int(p)
}

// deltaMagnitude decodes the argument byte of a DELTA instruction for the
// current size: the step in 26.6 units, or ok false when it does not apply.
func (it *interp) deltaMagnitude(arg int32, set int32) (int32, bool) {
	ppem := (arg>>4)&15 + it.gs.deltaBase + 16*set
	if ppem != it.ppem {
		return 0, false
	}
	m := arg&15 - 8
	if m >= 0 {
		m++
	}
	sh := 6 - it.gs.deltaShift
	if sh < 0 {
		return 0, false
	}
	return m * (1 << sh), true
}

func (it *interp) deltap(op byte) {
	n := int(it.pop())
	set := int32(0)
	if op == 0x71 {
		set = 1
	} else if op == 0x72 {
		set = 2
	}
	if n < 0 || n > hintMaxLoop {
		it.fail()
		return
	}
	it.charge(n)
	z := it.zone(it.gs.zp0)
	for ; n > 0 && !it.bad; n-- {
		p, arg := it.pop(), it.pop()
		if !it.chk(z, p) {
			continue
		}
		m, ok := it.deltaMagnitude(arg, set)
		if !ok {
			continue
		}
		if it.inGlyph && z == it.glyph && z.tags[p]&tagTouchY == 0 {
			continue
		}
		it.moveAlong(z, int(p), m)
	}
}

func (it *interp) deltac(op byte) {
	n := int(it.pop())
	set := int32(op - 0x73)
	if n < 0 || n > hintMaxLoop {
		it.fail()
		return
	}
	it.charge(n)
	for ; n > 0 && !it.bad; n-- {
		c, arg := it.pop(), it.pop()
		if c < 0 || int(c) >= len(it.cvt) {
			it.fail()
			return
		}
		if m, ok := it.deltaMagnitude(arg, set); ok {
			it.cvt[c] += m
		}
	}
}

// iup interpolates the untouched points of every contour between the touched
// ones, along x (a = 1) or y.
func (it *interp) iup(a byte) {
	if !it.inGlyph {
		return
	}
	if it.iupX && it.iupY {
		return
	}
	if a != 0 {
		it.iupX = true
		return // points never move in x in this mode, so there is nothing to interpolate
	}
	it.iupY = true
	z := it.glyph
	it.charge(z.n)
	first := 0
	for _, end := range z.ends {
		if end >= z.n || end < first {
			it.fail()
			return
		}
		iupContour(z, first, end)
		first = end + 1
	}
}

func iupContour(z *hzone, first, last int) {
	n := last - first + 1
	// Find the first touched point.
	start := -1
	for i := first; i <= last; i++ {
		if z.tags[i]&tagTouchY != 0 {
			start = i
			break
		}
	}
	if start < 0 {
		return
	}
	prev := start
	for k := 1; k <= n; k++ {
		i := first + (start-first+k)%n
		if z.tags[i]&tagTouchY == 0 && k < n {
			continue
		}
		// i is the next touched point (the first again at k == n).
		iupSpan(z, first, last, prev, i)
		prev = i
	}
}

func iupSpan(z *hzone, first, last, t1, t2 int) {
	next := func(i int) int {
		if i++; i > last {
			i = first
		}
		return i
	}
	o1, c1 := z.org[t1].y, z.cur[t1].y
	if t1 == t2 {
		// A single touched point shifts its whole contour.
		for j := next(t1); j != t1; j = next(j) {
			z.cur[j].y = z.org[j].y + (c1 - o1)
		}
		return
	}
	o2, c2 := z.org[t2].y, z.cur[t2].y
	lo, hi, clo, chi := o1, o2, c1, c2
	if lo > hi {
		lo, hi, clo, chi = o2, o1, c2, c1
	}
	for j := next(t1); j != t2; j = next(j) {
		o := z.org[j].y
		switch {
		case o <= lo:
			z.cur[j].y = o + (clo - lo)
		case o >= hi:
			z.cur[j].y = o + (chi - hi)
		default:
			z.cur[j].y = clo + mulDiv(o-lo, chi-clo, hi-lo)
		}
	}
}
