package ccitt

import (
	"math/rand"
	"strings"
	"testing"
)

// The code tables must be prefix free: no code is the start of another in the
// same colour.
func TestTablesPrefixFree(t *testing.T) {
	check := func(name string, groups ...[]code) {
		var all []string
		runs := map[int]bool{}
		for _, g := range groups {
			for _, c := range g {
				all = append(all, c.bits)
				if runs[c.run] {
					t.Errorf("%s: run %d appears twice", name, c.run)
				}
				runs[c.run] = true
			}
		}
		for i, a := range all {
			for j, b := range all {
				if i != j && strings.HasPrefix(b, a) {
					t.Errorf("%s: %s is a prefix of %s", name, a, b)
				}
			}
		}
		// 64 terminating + 27 make-up + 13 extended codes.
		if len(all) != 104 {
			t.Errorf("%s: %d codes, want 104", name, len(all))
		}
	}
	check("white", whiteCodes, extCodes)
	check("black", blackCodes, extCodes)
}

// encoder for tests: one bit string per call.
type bitw struct {
	out  []byte
	nbit int
}

func (b *bitw) put(s string) {
	for i := 0; i < len(s); i++ {
		if b.nbit%8 == 0 {
			b.out = append(b.out, 0)
		}
		if s[i] == '1' {
			b.out[len(b.out)-1] |= 0x80 >> uint(b.nbit%8)
		}
		b.nbit++
	}
}

func lookup(cs []code, run int) string {
	for _, c := range cs {
		if c.run == run {
			return c.bits
		}
	}
	panic("no code")
}

func putRun(b *bitw, color, run int) {
	cs := whiteCodes
	if color == 1 {
		cs = blackCodes
	}
	for run >= 2560 {
		b.put(lookup(extCodes, 2560))
		run -= 2560
	}
	if run >= 1792 {
		m := run / 64 * 64
		b.put(lookup(extCodes, m))
		run -= m
	} else if run >= 64 {
		m := run / 64 * 64
		b.put(lookup(cs, m))
		run -= m
	}
	b.put(lookup(cs, run))
}

func rowRuns(bits []bool) []int {
	var runs []int
	color := false
	n := 0
	for _, v := range bits {
		if v == color {
			n++
		} else {
			runs = append(runs, n)
			n = 1
			color = v
		}
	}
	return append(runs, n)
}

func TestModifiedHuffmanAndG3RoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, w := range []int{1, 9, 200, 1729, 2600, 5000} {
		rows := 6
		img := make([][]bool, rows)
		for y := range img {
			img[y] = make([]bool, w)
			v := rng.Intn(2) == 0
			for x := 0; x < w; {
				n := 1 + rng.Intn(3+rng.Intn(w))
				for i := 0; i < n && x < w; i++ {
					img[y][x] = v
					x++
				}
				v = !v
			}
		}
		for _, m := range []Mode{ModifiedHuffman, Group3OneD} {
			var b bitw
			for _, row := range img {
				if m == Group3OneD {
					b.put("000000000001")
				} else if b.nbit%8 != 0 {
					b.nbit += 8 - b.nbit%8
					for len(b.out)*8 < b.nbit {
						b.out = append(b.out, 0)
					}
				}
				for i, r := range rowRuns(row) {
					putRun(&b, i&1, r)
				}
			}
			dst := make([]byte, rows*RowBytes(w))
			if err := Decode(dst, b.out, w, rows, m); err != nil {
				t.Fatalf("w=%d mode=%d: %v", w, m, err)
			}
			for y := range img {
				for x := range img[y] {
					got := dst[y*RowBytes(w)+x/8]>>uint(7-x%8)&1 == 1
					if got != img[y][x] {
						t.Fatalf("w=%d mode=%d: pixel (%d,%d) wrong", w, m, x, y)
					}
				}
			}
		}
	}
}

func TestG4AllWhiteAndTruncated(t *testing.T) {
	// Eight all-white rows of width 16: V0 each.
	var b bitw
	for i := 0; i < 8; i++ {
		b.put("1")
	}
	dst := make([]byte, 16)
	if err := Decode(dst, b.out, 16, 8, Group4); err != nil {
		t.Fatal(err)
	}
	if err := Decode(dst, b.out, 16, 9, Group4); err == nil {
		t.Fatal("expected an error for a missing row")
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte{0x26, 0xa0, 0x00}, uint8(7), uint8(3), uint8(3))
	f.Add([]byte{0x00, 0x1b, 0xff, 0xaa, 0x55}, uint8(40), uint8(5), uint8(1))
	f.Add([]byte{0xff, 0x00, 0x10, 0x01}, uint8(200), uint8(9), uint8(2))
	f.Fuzz(func(t *testing.T, data []byte, w, rows, mode uint8) {
		wd, rs := int(w)+1, int(rows)%32
		dst := make([]byte, rs*RowBytes(wd))
		_ = Decode(dst, data, wd, rs, Mode(mode%4))
	})
}

// pix returns the colour of pixel x of a row, with the pixel before the row
// white (T.6 section 2.1).
func pix(row []bool, x int) bool {
	if x < 0 {
		return false
	}
	return row[x]
}

// encodeG4Row appends row coded against ref with the rules of T.6 section
// 2.2, written from the recommendation's definitions of a0, a1, a2, b1, b2.
func encodeG4Row(b *bitw, row, ref []bool) {
	w := len(row)
	a0, color := -1, false
	for a0 < w {
		a1 := w
		for x := a0 + 1; x < w; x++ {
			if row[x] != color {
				a1 = x
				break
			}
		}
		a2 := w
		for x := a1 + 1; x < w; x++ {
			if row[x] == color {
				a2 = x
				break
			}
		}
		// b1: first changing element of ref right of a0 whose colour is
		// opposite to a0's.
		b1 := w
		for x := a0 + 1; x < w; x++ {
			if ref[x] != pix(ref, x-1) && ref[x] != color {
				b1 = x
				break
			}
		}
		b2 := w
		for x := b1 + 1; x < w; x++ {
			if ref[x] != pix(ref, x-1) {
				b2 = x
				break
			}
		}
		switch d := a1 - b1; {
		case b2 < a1:
			b.put("0001")
			a0 = b2
		case d >= -3 && d <= 3:
			b.put(map[int]string{0: "1", 1: "011", 2: "000011", 3: "0000011", -1: "010", -2: "000010", -3: "0000010"}[d])
			a0 = a1
			color = !color
		default:
			start := max(a0, 0)
			b.put("001")
			c := 0
			if color {
				c = 1
			}
			putRun(b, c, a1-start)
			putRun(b, 1-c, a2-a1)
			a0 = a2
		}
	}
}

func TestGroup4RoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for iter := 0; iter < 200; iter++ {
		w, rows := 1+rng.Intn(120), 1+rng.Intn(12)
		if iter%20 == 0 {
			w = 1700 + rng.Intn(1200)
		}
		img := make([][]bool, rows)
		for y := range img {
			img[y] = make([]bool, w)
			switch {
			case y > 0 && rng.Intn(3) > 0: // a near copy of the row above
				copy(img[y], img[y-1])
				for k := rng.Intn(4); k > 0; k-- {
					img[y][rng.Intn(w)] = rng.Intn(2) == 0
				}
			default:
				v := rng.Intn(2) == 0
				for x := 0; x < w; {
					n := 1 + rng.Intn(1+rng.Intn(w))
					for i := 0; i < n && x < w; i++ {
						img[y][x] = v
						x++
					}
					v = !v
				}
			}
		}
		var b bitw
		ref := make([]bool, w)
		for _, row := range img {
			encodeG4Row(&b, row, ref)
			ref = row
		}
		dst := make([]byte, rows*RowBytes(w))
		if err := Decode(dst, b.out, w, rows, Group4); err != nil {
			t.Fatalf("iteration %d (w=%d rows=%d): %v", iter, w, rows, err)
		}
		for y := range img {
			for x := range img[y] {
				if got := dst[y*RowBytes(w)+x/8]>>uint(7-x%8)&1 == 1; got != img[y][x] {
					t.Fatalf("iteration %d (w=%d): pixel (%d,%d) is %v, want %v", iter, w, x, y, got, img[y][x])
				}
			}
		}
	}
}
