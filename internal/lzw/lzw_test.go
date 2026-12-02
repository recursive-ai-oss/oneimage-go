package lzw

import (
	"bytes"
	stdlzw "compress/lzw"
	"io"
	"math/rand"
	"testing"
)

func sample(rng *rand.Rand, n, alphabet int) []byte {
	b := make([]byte, n)
	for i := range b {
		if i > 8 && rng.Intn(3) == 0 {
			b[i] = b[i-1-rng.Intn(8)]
		} else {
			b[i] = byte(rng.Intn(alphabet))
		}
	}
	return b
}

func TestRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	var d Decoder
	for _, order := range []Order{LSB, MSB} {
		for _, early := range []bool{false, true} {
			for lw := 2; lw <= 8; lw++ {
				for _, n := range []int{0, 1, 2, 100, 5000, 70000} {
					src := sample(rng, n, 1<<lw)
					cfg := Config{LitWidth: lw, Order: order, EarlyChange: early}
					enc, err := Append(nil, src, cfg)
					if err != nil {
						t.Fatal(err)
					}
					got := make([]byte, n)
					m, err := d.Decode(got, enc, cfg)
					if n == 0 {
						if m != 0 {
							t.Fatalf("empty: got %d bytes", m)
						}
						continue
					}
					if err != nil || m != n || !bytes.Equal(got, src) {
						t.Fatalf("order %d early %v lw %d n %d: m=%d err=%v", order, early, lw, n, m, err)
					}
				}
			}
		}
	}
}

// The standard library's coder is the independent witness for GIF's variant
// (LSB) and TIFF's (MSB, with its early change).
func TestAgainstStdlib(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	var d Decoder
	for _, c := range []struct {
		order Order
		std   stdlzw.Order
	}{{LSB, stdlzw.LSB}, {MSB, stdlzw.MSB}} {
		for lw := 2; lw <= 8; lw++ {
			src := sample(rng, 60000, 1<<lw)
			// Their stream, our decoder (their MSB mode has no early change).
			var buf bytes.Buffer
			zw := stdlzw.NewWriter(&buf, c.std, lw)
			zw.Write(src)
			zw.Close()
			got := make([]byte, len(src))
			n, err := d.Decode(got, buf.Bytes(), Config{LitWidth: lw, Order: c.order})
			if err != nil || n != len(src) || !bytes.Equal(got, src) {
				t.Fatalf("decode std stream order %d lw %d: n=%d err=%v", c.order, lw, n, err)
			}
			// Our stream, their decoder.
			enc, _ := Append(nil, src, Config{LitWidth: lw, Order: c.order})
			out, err := io.ReadAll(stdlzw.NewReader(bytes.NewReader(enc), c.std, lw))
			if err != nil || !bytes.Equal(out, src) {
				t.Fatalf("std decodes our stream order %d lw %d: len=%d err=%v", c.order, lw, len(out), err)
			}
		}
	}
}

func TestErrors(t *testing.T) {
	var d Decoder
	dst := make([]byte, 16)
	// Clear, then literal 0, then code 7 where next is 6: refers to nothing.
	cfg := Config{LitWidth: 2}
	bits := []int{4, 0, 7}
	var w bitWriter
	for _, b := range bits {
		w.put(b, 3)
	}
	if _, err := d.Decode(dst, w.finish(), cfg); err != ErrCode {
		t.Fatalf("missing entry: %v", err)
	}
	// End code before the output is full.
	enc, _ := Append(nil, []byte{1, 2, 3}, cfg)
	if n, err := d.Decode(dst, enc, cfg); err != ErrShort || n != 3 {
		t.Fatalf("short: n=%d err=%v", n, err)
	}
	if _, err := d.Decode(dst, enc, Config{LitWidth: 9}); err != ErrConfig {
		t.Fatalf("config: %v", err)
	}
	// Output never exceeds dst even when the stream holds more.
	long, _ := Append(nil, bytes.Repeat([]byte{1}, 1000), cfg)
	small := make([]byte, 10)
	if n, err := d.Decode(small, long, cfg); err != nil || n != 10 {
		t.Fatalf("bounded: n=%d err=%v", n, err)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte{0x84, 0x1d, 0x81, 0x7a, 0x50}, 2, false)
	enc, _ := Append(nil, []byte("hello hello hello"), Config{LitWidth: 8})
	f.Add(enc, 8, false)
	f.Fuzz(func(t *testing.T, data []byte, lw int, msb bool) {
		cfg := Config{LitWidth: 2 + (lw&0xff)%7}
		if msb {
			cfg.Order = MSB
			cfg.EarlyChange = true
		}
		var d Decoder
		dst := make([]byte, 1<<16)
		n, _ := d.Decode(dst, data, cfg)
		if n < 0 || n > len(dst) {
			t.Fatalf("n=%d", n)
		}
		// Decoding is deterministic.
		dst2 := make([]byte, len(dst))
		n2, _ := d.Decode(dst2, data, cfg)
		if n2 != n || !bytes.Equal(dst[:n], dst2[:n2]) {
			t.Fatal("not deterministic")
		}
	})
}

func BenchmarkDecode(b *testing.B) {
	rng := rand.New(rand.NewSource(3))
	src := sample(rng, 1<<20, 64)
	enc, _ := Append(nil, src, Config{LitWidth: 8})
	dst := make([]byte, len(src))
	var d Decoder
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		if n, err := d.Decode(dst, enc, Config{LitWidth: 8}); err != nil || n != len(src) {
			b.Fatal(n, err)
		}
	}
}

func BenchmarkEncode(b *testing.B) {
	rng := rand.New(rand.NewSource(3))
	src := sample(rng, 1<<20, 64)
	var out []byte
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		out, _ = Append(out[:0], src, Config{LitWidth: 8})
	}
}
