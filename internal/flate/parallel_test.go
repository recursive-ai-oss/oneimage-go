package flate_test

import (
	"bytes"
	stdflate "compress/flate"
	"compress/zlib"
	"hash/adler32"
	"io"
	"math/rand/v2"
	"runtime"
	"testing"

	"recursiveai.org/go/oneimage/internal/flate"
)

func parallelInput(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 7))
	b := make([]byte, 0, n)
	for len(b) < n {
		switch r.IntN(3) {
		case 0:
			if len(b) > 100000 {
				off := r.IntN(len(b) - 50000)
				b = append(b, b[off:off+1+r.IntN(40000)]...) // matches reaching back across chunk starts
			}
		case 1:
			v := byte(r.IntN(256))
			for i := r.IntN(300); i >= 0; i-- {
				b = append(b, v)
			}
		default:
			for i := r.IntN(300); i >= 0; i-- {
				b = append(b, byte(r.IntN(8)*3))
			}
		}
	}
	return b[:n]
}

func compressParallel(t *testing.T, data []byte, level int, zl bool, writeSize int) []byte {
	t.Helper()
	var out bytes.Buffer
	p := flate.NewParallel(&out, level, zl, 0)
	for d := data; len(d) > 0; {
		n := min(len(d), writeSize)
		if _, err := p.Write(d[:n]); err != nil {
			t.Fatal(err)
		}
		d = d[n:]
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestParallelRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, 100, flate.ChunkSize - 1, flate.ChunkSize, flate.ChunkSize + 1, 3*flate.ChunkSize + 12345} {
		data := parallelInput(n, uint64(n))
		for _, level := range []int{1, 6, 9} {
			for _, zl := range []bool{false, true} {
				out := compressParallel(t, data, level, zl, 70001)
				var r io.Reader
				if zl {
					zr, err := zlib.NewReader(bytes.NewReader(out)) // also verifies the Adler-32 trailer
					if err != nil {
						t.Fatalf("n=%d level=%d: %v", n, level, err)
					}
					r = zr
				} else {
					r = stdflate.NewReader(bytes.NewReader(out))
				}
				got, err := io.ReadAll(r)
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("n=%d level=%d zlib=%v: round trip failed: %v", n, level, zl, err)
				}
				if zl {
					fr := flate.NewZlibReader(bytes.NewReader(out))
					got, err := io.ReadAll(fr)
					if err != nil || !bytes.Equal(got, data) {
						t.Fatalf("n=%d level=%d: our reader: %v", n, level, err)
					}
				}
			}
		}
	}
}

// The output may not depend on the number of cores or on how the input is
// split into writes, and must stay close to the single-threaded size.
func TestParallelDeterministicAndSize(t *testing.T) {
	data := parallelInput(4*flate.ChunkSize+999, 42)
	old := runtime.GOMAXPROCS(1)
	a := compressParallel(t, data, 6, true, 1<<20)
	runtime.GOMAXPROCS(8)
	b := compressParallel(t, data, 6, true, 4099)
	runtime.GOMAXPROCS(old)
	if !bytes.Equal(a, b) {
		t.Fatal("output depends on GOMAXPROCS or write sizes")
	}
	var seq bytes.Buffer
	w := flate.NewZlibWriter(&seq, 6)
	w.Write(data)
	w.Close()
	if float64(len(a)) > 1.005*float64(seq.Len()) {
		t.Fatalf("parallel %d bytes vs sequential %d (more than 0.5%% larger)", len(a), seq.Len())
	}
	t.Logf("parallel %d, sequential %d", len(a), seq.Len())
}

func TestAdlerCombine(t *testing.T) {
	data := parallelInput(300000, 5)
	for _, cut := range []int{0, 1, 5551, 5552, 70000, 299999, 300000} {
		got := flate.AdlerCombineForTest(adler32.Checksum(data[:cut]), adler32.Checksum(data[cut:]), len(data)-cut)
		if got != adler32.Checksum(data) {
			t.Fatalf("cut %d: %08x vs %08x", cut, got, adler32.Checksum(data))
		}
	}
}
