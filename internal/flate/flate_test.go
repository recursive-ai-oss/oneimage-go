package flate_test

import (
	"bytes"
	stdflate "compress/flate"
	stdzlib "compress/zlib"
	"errors"
	"io"
	"math/rand"
	"testing"

	"recursiveai.org/go/oneimage/internal/flate"
)

func corpus() map[string][]byte {
	rng := rand.New(rand.NewSource(1))
	random := make([]byte, 200000)
	rng.Read(random)
	text := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog. "), 5000)
	// Image-like rows: smooth gradient with noise.
	img := make([]byte, 300000)
	for i := range img {
		img[i] = byte(i/3 + rng.Intn(4))
	}
	zeros := make([]byte, 1<<20)
	mixed := append(append([]byte{}, random[:50000]...), text[:90000]...)
	mixed = append(mixed, zeros[:70000]...)
	return map[string][]byte{
		"empty": {}, "one": {7}, "random": random, "text": text, "image": img, "zeros": zeros, "mixed": mixed,
		"short": []byte("abcabcabcabcabcabcabc"),
	}
}

func inflateAll(t *testing.T, comp []byte, zl bool) ([]byte, error) {
	var r *flate.Reader
	if zl {
		r = flate.NewZlibReader(bytes.NewReader(comp))
	} else {
		r = flate.NewReader(bytes.NewReader(comp))
	}
	return io.ReadAll(r)
}

func TestRoundTripOwn(t *testing.T) {
	for name, data := range corpus() {
		for level := 0; level <= 9; level++ {
			for _, zl := range []bool{false, true} {
				var buf bytes.Buffer
				var w *flate.Writer
				if zl {
					w = flate.NewZlibWriter(&buf, level)
				} else {
					w = flate.NewWriter(&buf, level)
				}
				// Write in odd chunk sizes to exercise buffering.
				for p := data; len(p) > 0; {
					n := min(len(p), 7777)
					w.Write(p[:n])
					p = p[n:]
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				got, err := inflateAll(t, buf.Bytes(), zl)
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("%s level %d zlib=%v: err=%v len=%d want %d", name, level, zl, err, len(got), len(data))
				}
			}
		}
	}
}

// Our streams must be readable by the standard library, and ours must read
// the standard library's.
func TestInteropWithStdlib(t *testing.T) {
	for name, data := range corpus() {
		for _, level := range []int{1, 4, 6, 9} {
			var buf bytes.Buffer
			w := flate.NewZlibWriter(&buf, level)
			w.Write(data)
			w.Close()
			got, err := io.ReadAll(mustZlib(t, buf.Bytes()))
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("std reads ours %s/%d: %v", name, level, err)
			}
		}
		for _, level := range []int{-2, 0, 1, 5, 9} {
			var buf bytes.Buffer
			w, _ := stdflate.NewWriter(&buf, level)
			w.Write(data)
			w.Close()
			got, err := inflateAll(t, buf.Bytes(), false)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("we read std %s/%d: %v", name, level, err)
			}
		}
	}
}

func mustZlib(t *testing.T, b []byte) io.Reader {
	r, err := stdzlib.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Small inputs with high byte values use the fixed Huffman code's 9-bit symbols.
func TestSmallInputs(t *testing.T) {
	for n := 0; n < 300; n++ {
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(i*37 + 140)
		}
		for _, level := range []int{0, 1, 6} {
			var buf bytes.Buffer
			w := flate.NewZlibWriter(&buf, level)
			w.Write(data[:n/2])
			w.Write(data[n/2:])
			w.Close()
			got, err := io.ReadAll(mustZlib(t, buf.Bytes()))
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("n=%d level %d: err=%v", n, level, err)
			}
		}
	}
}

func TestDeterministic(t *testing.T) {
	data := corpus()["mixed"]
	var a, b bytes.Buffer
	for _, buf := range []*bytes.Buffer{&a, &b} {
		w := flate.NewZlibWriter(buf, 6)
		w.Write(data)
		w.Close()
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("same input, different bytes")
	}
}

func TestZlibTrailer(t *testing.T) {
	data := corpus()["text"]
	var buf bytes.Buffer
	w := flate.NewZlibWriter(&buf, 6)
	w.Write(data)
	w.Close()
	good := buf.Bytes()

	bad := append([]byte{}, good...)
	bad[len(bad)-1] ^= 1
	if _, err := inflateAll(t, bad, true); !errors.Is(err, flate.ErrChecksum) {
		t.Fatalf("bad trailer: %v", err)
	}
	// A missing trailer after complete data is accepted and reported.
	r := flate.NewZlibReader(bytes.NewReader(good[:len(good)-4]))
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, data) || !r.TrailerMissing() {
		t.Fatalf("missing trailer: err=%v missing=%v", err, r.TrailerMissing())
	}
	// Cut inside the data is an error.
	if _, err := inflateAll(t, good[:len(good)/2], true); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated: %v", err)
	}
}

func TestLimits(t *testing.T) {
	zeros := make([]byte, 50<<20)
	var buf bytes.Buffer
	w := flate.NewWriter(&buf, 6)
	w.Write(zeros)
	w.Close()
	r := flate.NewReader(bytes.NewReader(buf.Bytes()))
	r.SetLimits(1<<20, 0)
	if _, err := io.Copy(io.Discard, r); !errors.Is(err, flate.ErrLimit) {
		t.Fatalf("byte cap: %v", err)
	}
	r = flate.NewReader(bytes.NewReader(buf.Bytes()))
	r.SetLimits(0, 100)
	if n, err := io.Copy(io.Discard, r); !errors.Is(err, flate.ErrLimit) || n > 10<<20 {
		t.Fatalf("ratio cap: %d %v", n, err)
	}
}

func TestCorruptInput(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	data := corpus()["image"]
	var buf bytes.Buffer
	w := flate.NewZlibWriter(&buf, 6)
	w.Write(data)
	w.Close()
	for i := 0; i < 300; i++ {
		c := append([]byte{}, buf.Bytes()...)
		for j := 0; j < 1+rng.Intn(4); j++ {
			c[rng.Intn(len(c))] ^= byte(1 << rng.Intn(8))
		}
		r := flate.NewZlibReader(bytes.NewReader(c))
		r.SetLimits(1<<24, 1100)
		io.Copy(io.Discard, r) // must not panic or hang
	}
}

func FuzzInflate(f *testing.F) {
	for _, d := range corpus() {
		var buf bytes.Buffer
		w := flate.NewWriter(&buf, 6)
		w.Write(d[:min(len(d), 3000)])
		w.Close()
		f.Add(buf.Bytes())
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		r := flate.NewReader(bytes.NewReader(in))
		r.SetLimits(1<<22, 1100)
		a, errA := io.ReadAll(r)
		r2 := flate.NewReader(&oneByte{b: in})
		r2.SetLimits(1<<22, 1100)
		b, errB := io.ReadAll(r2)
		if !bytes.Equal(a, b) || (errA == nil) != (errB == nil) {
			t.Fatalf("result depends on read sizes: %d/%v vs %d/%v", len(a), errA, len(b), errB)
		}
		// Whatever decodes must agree with the standard library.
		if errA == nil {
			ref, err := io.ReadAll(stdflate.NewReader(bytes.NewReader(in)))
			if err != nil || !bytes.Equal(ref, a) {
				t.Fatalf("differs from reference: %v", err)
			}
		}
	})
}

type oneByte struct {
	b []byte
}

func (o *oneByte) Read(p []byte) (int, error) {
	if len(o.b) == 0 {
		return 0, io.EOF
	}
	p[0] = o.b[0]
	o.b = o.b[1:]
	return 1, nil
}

func benchData() []byte { return corpus()["image"] }

func BenchmarkInflate(b *testing.B) {
	data := bytes.Repeat(benchData(), 8)
	var buf bytes.Buffer
	w := flate.NewWriter(&buf, 6)
	w.Write(data)
	w.Close()
	comp := buf.Bytes()
	r := flate.NewReader(nil)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		r.Reset(bytes.NewReader(comp), false)
		io.Copy(io.Discard, r)
	}
}

func BenchmarkInflateStd(b *testing.B) {
	data := bytes.Repeat(benchData(), 8)
	var buf bytes.Buffer
	w := flate.NewWriter(&buf, 6)
	w.Write(data)
	w.Close()
	comp := buf.Bytes()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		io.Copy(io.Discard, stdflate.NewReader(bytes.NewReader(comp)))
	}
}

func BenchmarkDeflate(b *testing.B) {
	for _, level := range []int{1, 6, 9} {
		b.Run(string(rune('0'+level)), func(b *testing.B) {
			data := bytes.Repeat(benchData(), 4)
			w := flate.NewWriter(io.Discard, level)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				w.Reset(io.Discard, level, false)
				w.Write(data)
				w.Close()
			}
		})
	}
}

// RFC 1951 3.2.7 allows a lone distance code only as one bit; a single code of
// any other length is an incomplete code, which zlib and the standard library
// refuse.
func TestIncompleteSingleCodeRefused(t *testing.T) {
	in := []byte("\xed\xca\xc9\x11\x80 \x14\x05\xc1T^\x04\xe4\x04\x88\xbb~Eq\x8b\xde2\n/s.\xde000000000000000000")
	r := flate.NewReader(bytes.NewReader(in))
	if _, err := io.ReadAll(r); err == nil {
		t.Fatal("a lone distance code longer than one bit was accepted")
	}
}
