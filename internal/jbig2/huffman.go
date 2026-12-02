package jbig2

// Huffman tables of T.88 Annex B: the standard tables, custom tables from
// table segments, and the bit reader the Huffman variants share.

type lineKind uint8

const (
	lineNormal lineKind = iota
	lineLower           // the "-infinity ... low" line: value = low - 32 bits
	lineUpper           // the "high ... +infinity" line: value = low + 32 bits
	lineOOB
)

type huffLine struct {
	low      int64
	prefLen  uint8
	rangeLen uint8
	kind     lineKind
}

// huffTable is a prefix code in canonical form (B.3): codes of one length
// are consecutive, in line order.
type huffTable struct {
	lines  []huffLine
	sorted []int32 // line indexes ordered by (prefix length, line order)
	first  [33]uint32
	start  [33]int32 // index into sorted of the first code of each length
	count  [33]int32
	maxLen int
}

// newHuffTable assigns prefix codes to lines (B.3).
func newHuffTable(lines []huffLine) *huffTable {
	t := &huffTable{lines: lines}
	for _, l := range lines {
		if l.prefLen > 0 {
			t.count[l.prefLen]++
			if int(l.prefLen) > t.maxLen {
				t.maxLen = int(l.prefLen)
			}
		}
	}
	var idx int32
	var code uint32
	for n := 1; n <= t.maxLen; n++ {
		code = (code + uint32(t.count[n-1])) << 1
		if n == 1 {
			code = 0
		}
		t.first[n] = code
		t.start[n] = idx
		idx += t.count[n]
	}
	t.sorted = make([]int32, 0, idx)
	for n := 1; n <= t.maxLen; n++ {
		for i, l := range lines {
			if int(l.prefLen) == n {
				t.sorted = append(t.sorted, int32(i))
			}
		}
	}
	return t
}

// bitReader reads bits most significant first from a byte slice.
type bitReader struct {
	data []byte
	pos  int // bit position
	over bool
}

func (r *bitReader) bit() uint32 {
	i := r.pos >> 3
	if i >= len(r.data) {
		r.over = true
		return 0
	}
	b := uint32(r.data[i]>>(7-uint(r.pos&7))) & 1
	r.pos++
	return b
}

func (r *bitReader) bits(n int) uint32 {
	var v uint32
	for ; n > 0; n-- {
		v = v<<1 | r.bit()
	}
	return v
}

func (r *bitReader) align() { r.pos = (r.pos + 7) &^ 7 }

func (r *bitReader) bytePos() int { return r.pos >> 3 }

// decode reads one value; oob is set for the out-of-band line. ok is false
// when the bits match no code or the data ends.
func (t *huffTable) decode(r *bitReader) (v int64, oob, ok bool) {
	var code uint32
	for n := 1; n <= t.maxLen; n++ {
		code = code<<1 | r.bit()
		if r.over {
			return 0, false, false
		}
		if t.count[n] > 0 && code >= t.first[n] && code-t.first[n] < uint32(t.count[n]) {
			l := &t.lines[t.sorted[t.start[n]+int32(code-t.first[n])]]
			switch l.kind {
			case lineOOB:
				return 0, true, true
			case lineLower:
				return l.low - int64(r.bits(32)), false, !r.over
			case lineUpper:
				return l.low + int64(r.bits(32)), false, !r.over
			}
			return l.low + int64(r.bits(int(l.rangeLen))), false, !r.over
		}
	}
	return 0, false, false
}

// stdTable describes a standard table as printed in B.5: the normal lines
// as (low, prefix length, range length), then the lower and upper range
// prefix lengths and the out-of-band prefix length (0 when absent).
type stdTable struct {
	lines              [][3]int64
	lower, upper, oob  uint8
	lowerLow, upperLow int64
}

var stdTables = [16]*stdTable{
	1: {lines: [][3]int64{{0, 1, 4}, {16, 2, 8}, {272, 3, 16}}, upper: 3, upperLow: 65808},
	2: {lines: [][3]int64{{0, 1, 0}, {1, 2, 0}, {2, 3, 0}, {3, 4, 3}, {11, 5, 6}}, upper: 6, upperLow: 75, oob: 6},
	3: {lines: [][3]int64{{-256, 8, 8}, {0, 1, 0}, {1, 2, 0}, {2, 3, 0}, {3, 4, 3}, {11, 5, 6}},
		lower: 8, lowerLow: -257, upper: 7, upperLow: 75, oob: 6},
	4: {lines: [][3]int64{{1, 1, 0}, {2, 2, 0}, {3, 3, 0}, {4, 4, 3}, {12, 5, 6}}, upper: 5, upperLow: 76},
	5: {lines: [][3]int64{{-255, 7, 8}, {1, 1, 0}, {2, 2, 0}, {3, 3, 0}, {4, 4, 3}, {12, 5, 6}},
		lower: 7, lowerLow: -256, upper: 6, upperLow: 76},
	6: {lines: [][3]int64{{-2048, 5, 10}, {-1024, 4, 9}, {-512, 4, 8}, {-256, 4, 7}, {-128, 5, 6}, {-64, 5, 5},
		{-32, 4, 5}, {0, 2, 7}, {128, 3, 7}, {256, 3, 8}, {512, 4, 9}, {1024, 4, 10}},
		lower: 6, lowerLow: -2049, upper: 6, upperLow: 2048},
	7: {lines: [][3]int64{{-1024, 4, 9}, {-512, 3, 8}, {-256, 4, 7}, {-128, 5, 6}, {-64, 5, 5}, {-32, 4, 5},
		{0, 4, 5}, {32, 5, 5}, {64, 5, 6}, {128, 4, 7}, {256, 3, 8}, {512, 3, 9}, {1024, 3, 10}},
		lower: 5, lowerLow: -1025, upper: 5, upperLow: 2048},
	8: {lines: [][3]int64{{-15, 8, 3}, {-7, 9, 1}, {-5, 8, 1}, {-3, 9, 0}, {-2, 7, 0}, {-1, 4, 0}, {0, 2, 1},
		{2, 5, 0}, {3, 6, 0}, {4, 3, 4}, {20, 6, 1}, {22, 4, 4}, {38, 4, 5}, {70, 5, 6}, {134, 5, 7},
		{262, 6, 7}, {390, 7, 8}, {646, 6, 10}},
		lower: 9, lowerLow: -16, upper: 9, upperLow: 1670, oob: 2},
	9: {lines: [][3]int64{{-31, 8, 4}, {-15, 9, 2}, {-11, 8, 2}, {-7, 9, 1}, {-5, 7, 1}, {-3, 4, 1}, {-1, 3, 1},
		{1, 3, 1}, {3, 5, 1}, {5, 6, 1}, {7, 3, 5}, {39, 6, 2}, {43, 4, 5}, {75, 4, 6}, {139, 5, 7},
		{267, 5, 8}, {523, 6, 8}, {779, 7, 9}, {1291, 6, 11}},
		lower: 9, lowerLow: -32, upper: 9, upperLow: 3339, oob: 2},
	10: {lines: [][3]int64{{-21, 7, 4}, {-5, 8, 0}, {-4, 7, 0}, {-3, 5, 0}, {-2, 2, 2}, {2, 5, 0}, {3, 6, 0},
		{4, 7, 0}, {5, 8, 0}, {6, 2, 6}, {70, 5, 5}, {102, 6, 5}, {134, 6, 6}, {198, 6, 7}, {326, 6, 8},
		{582, 6, 9}, {1094, 6, 10}, {2118, 7, 11}},
		lower: 8, lowerLow: -22, upper: 8, upperLow: 4166, oob: 2},
	11: {lines: [][3]int64{{1, 1, 0}, {2, 2, 1}, {4, 4, 0}, {5, 4, 1}, {7, 5, 1}, {9, 5, 2}, {13, 6, 2},
		{17, 7, 2}, {21, 7, 3}, {29, 7, 4}, {45, 7, 5}, {77, 7, 6}}, upper: 7, upperLow: 141},
	12: {lines: [][3]int64{{1, 1, 0}, {2, 2, 0}, {3, 3, 1}, {5, 5, 0}, {6, 5, 1}, {8, 6, 1}, {10, 7, 0},
		{11, 7, 1}, {13, 7, 2}, {17, 7, 3}, {25, 7, 4}, {41, 8, 5}}, upper: 8, upperLow: 73},
	13: {lines: [][3]int64{{1, 1, 0}, {2, 3, 0}, {3, 4, 0}, {4, 5, 0}, {5, 4, 1}, {7, 3, 3}, {15, 6, 1},
		{17, 6, 2}, {21, 6, 3}, {29, 6, 4}, {45, 6, 5}, {77, 7, 6}}, upper: 7, upperLow: 141},
	14: {lines: [][3]int64{{-2, 3, 0}, {-1, 3, 0}, {0, 1, 0}, {1, 3, 0}, {2, 3, 0}}},
	15: {lines: [][3]int64{{-24, 7, 4}, {-8, 6, 2}, {-4, 5, 1}, {-2, 4, 0}, {-1, 3, 0}, {0, 1, 0}, {1, 3, 0},
		{2, 4, 0}, {3, 5, 1}, {5, 6, 2}, {9, 7, 4}},
		lower: 7, lowerLow: -25, upper: 7, upperLow: 25},
}

var stdCache [16]*huffTable

// standardTable returns standard table B.n (1 to 15).
func standardTable(n int) *huffTable {
	if stdCache[n] != nil {
		return stdCache[n]
	}
	s := stdTables[n]
	var lines []huffLine
	for _, l := range s.lines {
		lines = append(lines, huffLine{low: l[0], prefLen: uint8(l[1]), rangeLen: uint8(l[2])})
	}
	lines = append(lines, huffLine{low: s.lowerLow, prefLen: s.lower, rangeLen: 32, kind: lineLower})
	lines = append(lines, huffLine{low: s.upperLow, prefLen: s.upper, rangeLen: 32, kind: lineUpper})
	if s.oob != 0 {
		lines = append(lines, huffLine{prefLen: s.oob, kind: lineOOB})
	}
	stdCache[n] = newHuffTable(lines)
	return stdCache[n]
}

// parseCustomTable decodes a code table segment (B.2). maxLines bounds the
// number of lines before anything is allocated for them.
func parseCustomTable(data []byte, maxLines int) (*huffTable, error) {
	if len(data) < 9 {
		return nil, formatErr("code table segment is too short")
	}
	flags := data[0]
	oob := flags&1 != 0
	ps := int(flags>>1&7) + 1
	rs := int(flags>>4&7) + 1
	low := int64(int32(be32(data[1:])))
	high := int64(int32(be32(data[5:])))
	if low > high {
		return nil, formatErr("code table lowest value exceeds its highest")
	}
	r := &bitReader{data: data[9:]}
	var lines []huffLine
	cur := low
	for cur < high {
		if len(lines) >= maxLines {
			return nil, limitErr("code table has too many lines")
		}
		pl := r.bits(ps)
		rl := r.bits(rs)
		if r.over {
			return nil, formatErr("code table segment ends early")
		}
		if rl > 32 {
			return nil, formatErr("code table range length over 32 bits")
		}
		lines = append(lines, huffLine{low: cur, prefLen: uint8(pl), rangeLen: uint8(rl)})
		cur += int64(1) << rl
	}
	lines = append(lines, huffLine{low: low - 1, prefLen: uint8(r.bits(ps)), rangeLen: 32, kind: lineLower})
	lines = append(lines, huffLine{low: high, prefLen: uint8(r.bits(ps)), rangeLen: 32, kind: lineUpper})
	if oob {
		lines = append(lines, huffLine{prefLen: uint8(r.bits(ps)), kind: lineOOB})
	}
	if r.over {
		return nil, formatErr("code table segment ends early")
	}
	for _, l := range lines {
		if l.prefLen > 32 {
			return nil, formatErr("code table prefix length over 32")
		}
	}
	return newHuffTable(lines), nil
}
