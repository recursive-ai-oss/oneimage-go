package brotli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecodeVectors(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.br")
	if len(files) == 0 {
		t.Fatal("no vectors")
	}
	for _, f := range files {
		name := strings.SplitN(filepath.Base(f), ".", 2)[0]
		want, err := os.ReadFile("testdata/" + name + ".raw")
		if err != nil {
			t.Fatal(err)
		}
		src, _ := os.ReadFile(f)
		got, err := Decode(src, 1<<26)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: output differs (got %d bytes, want %d)", f, len(got), len(want))
		}
	}
}

func TestDecodeLimit(t *testing.T) {
	src, _ := os.ReadFile("testdata/zeros.q9.br")
	if _, err := Decode(src, 1000); !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
}

func TestDecodeTruncated(t *testing.T) {
	src, _ := os.ReadFile("testdata/mixed.q9.br")
	for n := 0; n < len(src); n += 7 {
		if _, err := Decode(src[:n], 1<<26); err == nil {
			t.Fatalf("truncated at %d decoded", n)
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, n := range []string{"text.q4", "mixed.q9", "html.q11", "one.q0"} {
		b, _ := os.ReadFile("testdata/" + n + ".br")
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		out, err := Decode(b, 1<<22)
		out2, err2 := Decode(b, 1<<22)
		if (err == nil) != (err2 == nil) || !bytes.Equal(out, out2) {
			t.Fatal("not deterministic")
		}
	})
}
