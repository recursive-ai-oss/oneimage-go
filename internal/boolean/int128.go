package boolean

import (
	"math"
	"math/big"
	"math/bits"
)

// i128 is a signed 128-bit integer, enough for the products of two 36-bit
// coordinate differences and their sums, so every predicate is exact.
type i128 struct {
	hi int64
	lo uint64
}

func mul128(a, b int64) i128 {
	neg := (a < 0) != (b < 0)
	ua, ub := uint64(a), uint64(b)
	if a < 0 {
		ua = -ua
	}
	if b < 0 {
		ub = -ub
	}
	hi, lo := bits.Mul64(ua, ub)
	if neg {
		lo = ^lo + 1
		hi = ^hi
		if lo == 0 {
			hi++
		}
	}
	return i128{int64(hi), lo}
}

func (x i128) neg() i128 {
	lo := ^x.lo + 1
	hi := ^x.hi
	if lo == 0 {
		hi++
	}
	return i128{hi, lo}
}

func (x i128) add(y i128) i128 {
	lo, c := bits.Add64(x.lo, y.lo, 0)
	return i128{x.hi + y.hi + int64(c), lo}
}

func (x i128) sub(y i128) i128 { return x.add(y.neg()) }

func (x i128) cmp(y i128) int {
	switch {
	case x.hi < y.hi:
		return -1
	case x.hi > y.hi:
		return 1
	case x.lo < y.lo:
		return -1
	case x.lo > y.lo:
		return 1
	}
	return 0
}

func (x i128) sign() int {
	switch {
	case x.hi < 0:
		return -1
	case x.hi == 0 && x.lo == 0:
		return 0
	}
	return 1
}

func (x i128) float() float64 {
	if x.hi < 0 {
		n := x.neg()
		return -(float64(n.hi)*18446744073709551616.0 + float64(n.lo))
	}
	return float64(x.hi)*18446744073709551616.0 + float64(x.lo)
}

func (x i128) big() *big.Int {
	r := new(big.Int).SetInt64(x.hi)
	r.Lsh(r, 64)
	return r.Add(r, new(big.Int).SetUint64(x.lo))
}

// cross returns the sign of ax*by - ay*bx exactly.
func crossSign(ax, ay, bx, by int64) int {
	// float filter: each product is below 2^72, so its rounding error is below
	// 2^19; a difference larger than that cannot change sign.
	f := float64(ax)*float64(by) - float64(ay)*float64(bx)
	if f > 1<<21 {
		return 1
	}
	if f < -(1 << 21) {
		return -1
	}
	return mul128(ax, by).cmp(mul128(ay, bx))
}

// orient is the sign of the cross product (b-a) x (c-a): positive when c lies
// to the left of a->b in the y-down plane's orientation used throughout
// (see the package comment of the sweep).
func orient(a, b, c pt) int {
	return crossSign(b.x-a.x, b.y-a.y, c.x-a.x, c.y-a.y)
}

// roundDiv returns floor(num/den + 1/2) for den != 0, exactly.
func roundDiv(num, den *big.Int) int64 {
	d := new(big.Int).Set(den)
	n := new(big.Int).Lsh(num, 1)
	if d.Sign() < 0 {
		d.Neg(d)
		n.Neg(n)
	}
	n.Add(n, d)
	d.Lsh(d, 1)
	q := new(big.Int).Div(n, d) // Euclidean: floor for a positive divisor
	return q.Int64()
}

func nearlyHalf(f float64) bool {
	fr := f - math.Floor(f)
	return math.Abs(fr-0.5) < 1e-3
}
