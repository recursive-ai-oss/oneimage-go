package jbig2

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// readPBM parses a binary PBM (P4) and returns its size and packed rows.
func readPBM(b []byte) (w, h int, data []byte, ok bool) {
	if !bytes.HasPrefix(b, []byte("P4")) {
		return
	}
	pos := 2
	var nums []int
	for len(nums) < 2 {
		for pos < len(b) && (b[pos] == ' ' || b[pos] == '\n' || b[pos] == '\r' || b[pos] == '\t') {
			pos++
		}
		if pos < len(b) && b[pos] == '#' {
			for pos < len(b) && b[pos] != '\n' {
				pos++
			}
			continue
		}
		n := 0
		start := pos
		for pos < len(b) && b[pos] >= '0' && b[pos] <= '9' {
			n = n*10 + int(b[pos]-'0')
			pos++
		}
		if pos == start {
			return
		}
		nums = append(nums, n)
	}
	pos++ // the single whitespace after the height
	return nums[0], nums[1], b[pos:], true
}

// witnessEqual reports whether the witness bitmap equals the page, or its
// exact inverse when invert is set (the PDF image dictionary then carries
// /Decode [1 0] or /ImageMask, which a renderer applies and the raw decoder
// does not).
func witnessEqual(pg *Page, wit []byte, invert bool) bool {
	w, h, d, ok := readPBM(wit)
	if !ok || w != pg.Width || h != pg.Height {
		return false
	}
	if bytes.Equal(d, pg.Data) {
		return true
	}
	if !invert {
		return false
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if pg.Bit(x, y) == d[y*pg.Stride+x>>3]>>(7-uint(x&7))&1 {
				return false
			}
		}
	}
	return true
}

// TestWitnessCorpus decodes every stream of a directory written by
// tools/jbig2witness/extract_reference.py and compares the page bit for bit with
// three independent references: poppler's pdfimages, Ghostscript, and the
// expected raster our conformance suite holds (which PDFium also reproduces).
// A stream must equal at least one of them; the counts are logged.
func TestWitnessCorpus(t *testing.T) {
	dir := os.Getenv("ONEIMAGE_JBIG2_CORPUS")
	if dir == "" {
		t.Skip("ONEIMAGE_JBIG2_CORPUS names no witness corpus (see tools/jbig2witness)")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.jb2e"))
	if len(files) == 0 {
		t.Skip("no corpus")
	}
	sort.Strings(files)
	var tsv strings.Builder
	var all3, matched, unsupported int
	var perWitness [3]int
	for _, f := range files {
		base := strings.TrimSuffix(f, ".jb2e")
		name := filepath.Base(base)
		data, _ := os.ReadFile(f)
		globals, _ := os.ReadFile(base + ".jb2g")
		_, invert := os.Stat(base + ".invert")
		pg, err := Decode(data, globals, nil)
		if err != nil {
			if strings.Contains(name, "extended-template") && errors.Is(err, ErrUnsupported) {
				unsupported++
				fmt.Fprintf(&tsv, "%s\tunsupported\t-\t-\n", name)
				continue
			}
			t.Errorf("%s: %v", name, err)
			continue
		}
		hits := 0
		var who strings.Builder
		for i, ext := range []string{".poppler.pbm", ".gs.pbm", ".suite.pbm"} {
			wit, err := os.ReadFile(base + ext)
			if err == nil && witnessEqual(pg, wit, invert == nil) {
				hits++
				perWitness[i]++
				who.WriteString([]string{"poppler ", "gs ", "suite "}[i])
			}
		}
		fmt.Fprintf(&tsv, "%s\t%dx%d\t%x\t%s\n", name, pg.Width, pg.Height, sha256.Sum256(pg.Data), strings.TrimSpace(who.String()))
		switch {
		case hits == 3:
			all3++
		case hits > 0:
			matched++
		default:
			t.Errorf("%s: differs from every witness", name)
		}
	}
	if out := os.Getenv("ONEIMAGE_JBIG2_WRITE_TSV"); out != "" {
		os.WriteFile(out, []byte(tsv.String()), 0o644)
	}
	t.Logf("%d streams: all three witnesses agree %d, at least one %d, left out as unsupported %d; "+
		"matches per witness: poppler %d, ghostscript %d, suite raster %d",
		len(files), all3, matched, unsupported, perWitness[0], perWitness[1], perWitness[2])
}

// TestEmbeddedStreams checks the committed streams (testdata/streams) against the
// page hashes recorded when each was confirmed by the witnesses; the tab
// separated list names, per stream, the witnesses that agreed.
func TestEmbeddedStreams(t *testing.T) {
	list, err := os.ReadFile(filepath.Join("testdata", "streams", "expected.tsv"))
	if err != nil {
		t.Skip("no committed streams")
	}
	lines := strings.Split(strings.TrimSpace(string(list)), "\n")
	for _, ln := range lines {
		f := strings.Split(ln, "\t")
		base := filepath.Join("testdata", "streams", f[0])
		data, err := os.ReadFile(base + ".jb2e")
		if err != nil {
			t.Errorf("%s: %v", f[0], err)
			continue
		}
		globals, _ := os.ReadFile(base + ".jb2g")
		pg, err := Decode(data, globals, nil)
		if f[1] == "unsupported" {
			if !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s: want ErrUnsupported, got %v", f[0], err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", f[0], err)
			continue
		}
		got := fmt.Sprintf("%dx%d\t%x", pg.Width, pg.Height, sha256.Sum256(pg.Data))
		if got != f[1]+"\t"+f[2] {
			t.Errorf("%s: got %s, want %s\t%s", f[0], got, f[1], f[2])
		}
	}
}
