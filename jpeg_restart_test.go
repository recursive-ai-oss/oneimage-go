package oneimage_test

import (
	"bytes"
	"runtime"
	"testing"

	"recursiveai.org/go/oneimage"
)

// decodeJPEGWith decodes data with the given GOMAXPROCS, so one run takes the
// sequential path and another the parallel restart-interval path.
func decodeJPEGWith(t *testing.T, procs int, data []byte) (*oneimage.Image, error) {
	t.Helper()
	old := runtime.GOMAXPROCS(procs)
	defer runtime.GOMAXPROCS(old)
	return oneimage.DecodeBytes(data)
}

func jpegRestartSame(t *testing.T, a, b *oneimage.Image) {
	t.Helper()
	pa, pb := oneimage.FromImage(a.Frames[0].Image), oneimage.FromImage(b.Frames[0].Image)
	if pa.Rect != pb.Rect || pa.Format != pb.Format || !bytes.Equal(pa.Pix8, pb.Pix8) {
		t.Fatalf("pixels differ between the sequential and parallel decodes")
	}
}

func TestJPEGRestartParallelMatchesSequential(t *testing.T) {
	if testing.Short() {
		t.Skip("large decode")
	}
	src := jpegTestImage(1024, 768)
	for _, c := range []struct {
		name string
		o    oneimage.JPEGOptions
	}{
		{"420-ri7", oneimage.JPEGOptions{Quality: 85, RestartInterval: 7}},
		{"420-ri64", oneimage.JPEGOptions{Quality: 85, RestartInterval: 64}},
		{"444-ri1", oneimage.JPEGOptions{Quality: 85, Subsampling: oneimage.JPEGSubsample444, RestartInterval: 1}},
		{"422-ri100", oneimage.JPEGOptions{Quality: 70, Subsampling: oneimage.JPEGSubsample422, RestartInterval: 100}},
		{"std-tables", oneimage.JPEGOptions{StandardTables: true, RestartInterval: 33}},
	} {
		data, err := oneimage.EncodeBytes(src, "jpeg", &c.o)
		if err != nil {
			t.Fatal(err)
		}
		seq, err := decodeJPEGWith(t, 1, data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		par, err := decodeJPEGWith(t, 8, data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		jpegRestartSame(t, seq, par)
	}
}

// Damaged restart data must give the same outcome on both paths: the parallel
// decoder hands every irregularity to the sequential one.
func TestJPEGRestartDamagedMatchesSequential(t *testing.T) {
	src := jpegTestImage(1024, 768)
	data, err := oneimage.EncodeBytes(src, "jpeg", &oneimage.JPEGOptions{Quality: 85, RestartInterval: 16})
	if err != nil {
		t.Fatal(err)
	}
	var rst []int
	for i := 0; i+1 < len(data); i++ {
		if data[i] == 0xFF && data[i+1] >= 0xD0 && data[i+1] <= 0xD7 {
			rst = append(rst, i)
		}
	}
	if len(rst) < 100 {
		t.Fatalf("only %d restart markers", len(rst))
	}
	mut := map[string]func([]byte) []byte{
		"truncated": func(b []byte) []byte { return b[:len(b)/2] },
		"marker-out-of-sequence": func(b []byte) []byte {
			b[rst[20]+1] = 0xD0 + (b[rst[20]+1]-0xD0+3)&7
			return b
		},
		"marker-removed": func(b []byte) []byte {
			b[rst[30]], b[rst[30]+1] = 0, 0
			return b
		},
		"data-flipped": func(b []byte) []byte {
			for i := rst[40] + 2; i < rst[40]+40; i++ {
				b[i] ^= 0x5A
			}
			return b
		},
		"interval-shortened": func(b []byte) []byte {
			return append(append([]byte(nil), b[:rst[50]-6]...), b[rst[50]:]...)
		},
	}
	for name, f := range mut {
		bad := f(append([]byte(nil), data...))
		seq, e1 := decodeJPEGWith(t, 1, bad)
		par, e2 := decodeJPEGWith(t, 8, bad)
		if (e1 == nil) != (e2 == nil) || (e1 != nil && e1.Error() != e2.Error()) {
			t.Fatalf("%s: sequential error %v, parallel error %v", name, e1, e2)
		}
		if e1 == nil {
			jpegRestartSame(t, seq, par)
		}
	}
}
