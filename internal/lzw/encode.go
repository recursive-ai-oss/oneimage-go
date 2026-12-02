package lzw

// Append LZW-encodes src and appends the result to dst. The output starts with
// a clear code and ends with the end code, as GIF requires; the table is
// cleared whenever it fills, so every decoder can follow it. The result depends
// only on src and cfg.
func Append(dst, src []byte, cfg Config) ([]byte, error) {
	lw := cfg.LitWidth
	if lw < 2 || lw > 8 {
		return dst, ErrConfig
	}
	clear := 1 << lw
	eoi := clear + 1
	early := 0
	if cfg.EarlyChange {
		early = 1
	}
	// TIFF 6.0 section 13: with early change the table is cleared once entry
	// 4093 is assigned, so the widest code is never needed.
	limit := tabSize
	if cfg.EarlyChange {
		limit = tabSize - 2
	}
	w := bitWriter{out: dst, msb: cfg.Order == MSB}
	var tab hashTable
	tab.reset()
	width := lw + 1
	next := clear + 2
	w.put(clear, width)
	if len(src) == 0 {
		w.put(eoi, width)
		return w.finish(), nil
	}
	cur := int(src[0])
	for _, b := range src[1:] {
		if code, ok := tab.get(cur, b); ok {
			cur = code
			continue
		}
		w.put(cur, width)
		// The decoder has as many entries now as we had before adding this
		// one, so the width for the next code follows from next as it is.
		if next+early >= 1<<uint(width) && width < maxWidth {
			width++
		}
		if next < limit {
			tab.put(cur, b, next)
			next++
		} else {
			w.put(clear, width)
			tab.reset()
			width = lw + 1
			next = clear + 2
		}
		cur = int(b)
	}
	w.put(cur, width)
	if next+early >= 1<<uint(width) && width < maxWidth {
		width++
	}
	w.put(eoi, width)
	return w.finish(), nil
}

type bitWriter struct {
	out []byte
	acc uint64
	n   int
	msb bool
}

func (w *bitWriter) put(code, width int) {
	if w.msb {
		w.acc = w.acc<<uint(width) | uint64(code)
		w.n += width
		for w.n >= 8 {
			w.out = append(w.out, byte(w.acc>>uint(w.n-8)))
			w.n -= 8
		}
		w.acc &= 1<<uint(w.n) - 1
		return
	}
	w.acc |= uint64(code) << uint(w.n)
	w.n += width
	for w.n >= 8 {
		w.out = append(w.out, byte(w.acc))
		w.acc >>= 8
		w.n -= 8
	}
}

func (w *bitWriter) finish() []byte {
	if w.n > 0 {
		if w.msb {
			w.out = append(w.out, byte(w.acc<<uint(8-w.n)))
		} else {
			w.out = append(w.out, byte(w.acc))
		}
	}
	return w.out
}

// hashTable maps (prefix code, byte) to the code of that string. Open
// addressing over a power-of-two table at most half full.
type hashTable struct {
	keys [1 << 13]uint32 // prefix<<8 | byte, plus one; 0 is empty
	vals [1 << 13]uint16
}

func (t *hashTable) reset() { t.keys = [1 << 13]uint32{} }

func hashKey(k uint32) uint32 { return (k * 0x9E3779B1) >> 19 }

func (t *hashTable) get(prefix int, b byte) (int, bool) {
	k := uint32(prefix)<<8 | uint32(b) + 1
	for i := hashKey(k); ; i = (i + 1) & (1<<13 - 1) {
		switch t.keys[i] {
		case k:
			return int(t.vals[i]), true
		case 0:
			return 0, false
		}
	}
}

func (t *hashTable) put(prefix int, b byte, code int) {
	k := uint32(prefix)<<8 | uint32(b) + 1
	i := hashKey(k)
	for t.keys[i] != 0 {
		i = (i + 1) & (1<<13 - 1)
	}
	t.keys[i] = k
	t.vals[i] = uint16(code)
}
