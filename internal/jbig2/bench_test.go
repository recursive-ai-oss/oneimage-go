package jbig2

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func benchStream(b *testing.B, name string) {
	data, err := os.ReadFile(filepath.Join("testdata", "streams", name+".jb2e"))
	if err != nil {
		b.Fatal(err)
	}
	globals, _ := os.ReadFile(filepath.Join("testdata", "streams", name+".jb2g"))
	// Correctness first: the page must be the one recorded as confirmed.
	list, err := os.ReadFile(filepath.Join("testdata", "streams", "expected.tsv"))
	if err != nil {
		b.Fatal(err)
	}
	var want string
	for _, ln := range strings.Split(string(list), "\n") {
		if f := strings.Split(ln, "\t"); f[0] == name {
			want = f[1] + "\t" + f[2]
		}
	}
	pg, err := Decode(data, globals, nil)
	if err != nil {
		b.Fatal(err)
	}
	if got := fmt.Sprintf("%dx%d\t%x", pg.Width, pg.Height, sha256.Sum256(pg.Data)); got != want {
		b.Fatalf("got %s want %s", got, want)
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode(data, globals, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// A Huffman symbol dictionary whose collective bitmap passes 65 KB.
func BenchmarkDecodeLargeSymbolDictionary(b *testing.B) {
	benchStream(b, "jbig2-huffman-dictionary-bmsize-65808-and-up")
}

// A text region over refinement-coded symbols.
func BenchmarkDecodeTextRefinement(b *testing.B) {
	benchStream(b, "jbig2-huffman-text-refinement-b15-template-0")
}
