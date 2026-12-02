package jpx

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The benchmarks need the 4-megapixel streams tools/jpxgen/bench.py writes:
//
//	ONEIMAGE_JPX_BENCH=DIR go test -bench . -benchmem ./internal/jpx
func benchDir(b *testing.B) string {
	d := os.Getenv("ONEIMAGE_JPX_BENCH")
	if d == "" {
		b.Skip("set ONEIMAGE_JPX_BENCH")
	}
	return d
}

func BenchmarkDecodeLossless4MP(b *testing.B) {
	d := benchDir(b)
	data, err := os.ReadFile(filepath.Join(d, "lossless.j2k"))
	if err != nil {
		b.Fatal(err)
	}
	// Correctness first: every sample equals the source picture.
	ppm, err := os.ReadFile(filepath.Join(d, "bench.ppm"))
	if err != nil {
		b.Fatal(err)
	}
	ppm = ppm[bytes.Index(ppm, []byte("255\n"))+4:]
	img, err := Decode(data, nil)
	if err != nil || img.Damaged {
		b.Fatal(err, img.Damaged)
	}
	for c := 0; c < 3; c++ {
		for i, v := range img.Channels[c].Pix {
			if byte(v) != ppm[3*i+c] {
				b.Fatalf("channel %d sample %d differs", c, i)
			}
		}
	}
	b.SetBytes(int64(img.Width * img.Height * 3))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode(data, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeLossy4MP(b *testing.B) {
	d := benchDir(b)
	data, err := os.ReadFile(filepath.Join(d, "lossy.j2k"))
	if err != nil {
		b.Fatal(err)
	}
	ppm, err := os.ReadFile(filepath.Join(d, "bench.ppm"))
	if err != nil {
		b.Fatal(err)
	}
	ppm = ppm[bytes.Index(ppm, []byte("255\n"))+4:]
	img, err := Decode(data, nil)
	if err != nil || img.Damaged {
		b.Fatal(err, img.Damaged)
	}
	// A 12:1 lossy stream: the picture must be close to the source.
	var sum float64
	for c := 0; c < 3; c++ {
		for i, v := range img.Channels[c].Pix {
			d := float64(int(v) - int(ppm[3*i+c]))
			sum += d * d
		}
	}
	if mse := sum / float64(3*img.Width*img.Height); mse > 200 {
		b.Fatalf("mean squared error %.1f", mse)
	}
	b.SetBytes(int64(img.Width * img.Height * 3))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode(data, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeLossyReduce2(b *testing.B) {
	d := benchDir(b)
	data, err := os.ReadFile(filepath.Join(d, "lossy.j2k"))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode(data, &Options{Reduce: 2}); err != nil {
			b.Fatal(err)
		}
	}
}
