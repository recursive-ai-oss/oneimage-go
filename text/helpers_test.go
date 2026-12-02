package text

import (
	"encoding/binary"
	"os"
	"testing"
)

func readTestFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// corruptTable overwrites the body of a table of a single-face sfnt with fill.
func corruptTable(t testing.TB, font []byte, tag string, fill byte) {
	t.Helper()
	n := int(binary.BigEndian.Uint16(font[4:]))
	for i := 0; i < n; i++ {
		e := font[12+16*i:]
		if string(e[:4]) == tag {
			off, ln := int(binary.BigEndian.Uint32(e[8:])), int(binary.BigEndian.Uint32(e[12:]))
			for j := off; j < off+ln && j < len(font); j++ {
				font[j] = fill
			}
			return
		}
	}
	t.Fatalf("no %s table", tag)
}

func loadTestFont(t testing.TB, path string, size float64) *Font {
	t.Helper()
	c := NewFontCollection()
	fam, err := c.Add(readTestFile(t, path))
	if err != nil {
		t.Fatal(err)
	}
	f, err := fam.Font(size, StyleRegular)
	if err != nil {
		t.Fatal(err)
	}
	return f
}
