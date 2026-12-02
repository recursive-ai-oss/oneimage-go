package jpx

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// FuzzDecode feeds arbitrary bytes to every entry point: no panic, no hang,
// limits hold, and the same input always gives the same answer.
func FuzzDecode(f *testing.F) {
	seeds := []string{"gray8", "rgb8", "tiles-32", "style-63", "irr-rgb8", "roi", "poc", "sop-eph-layers",
		"jp2-palette4", "jp2-rgba-cdef", "sub-420", "tileparts-r", "prog-rpcl", "gray12s"}
	for _, s := range seeds {
		for _, ext := range []string{".j2k", ".jp2"} {
			if b, err := os.ReadFile(filepath.Join("testdata", "gen", s+ext)); err == nil {
				f.Add(b)
			}
		}
	}
	f.Add([]byte{0xFF, 0x4F, 0xFF, 0x51})
	lim := &Limits{MaxPixels: 1 << 22, MaxWorkingBytes: 64 << 20, MaxPackets: 1 << 20, MaxTiles: 4096}
	f.Fuzz(func(t *testing.T, data []byte) {
		// A decoder that does not return is a failure the fuzzer cannot report
		// by itself.
		done := make(chan struct{})
		go func() {
			defer close(done)
			fuzzOnce(t, data, lim)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("decoding did not finish in 10 s")
		}
	})
}

func fuzzOnce(t *testing.T, data []byte, lim *Limits) {
	{
		info, ierr := Identify(data, lim)
		img, err := Decode(data, &Options{Limits: lim})
		if err == nil && ierr == nil {
			if info.Components > 0 && len(img.Channels) == 0 {
				t.Error("decoded image has no channels")
				return
			}
			for _, c := range img.Channels {
				if len(c.Pix) != img.Width*img.Height {
					t.Errorf("channel has %d samples for %dx%d", len(c.Pix), img.Width, img.Height)
					return
				}
			}
			img2, err2 := Decode(data, &Options{Limits: lim})
			if err2 != nil || img2.Damaged != img.Damaged || len(img2.Channels) != len(img.Channels) {
				t.Error("decoding twice gives different results")
				return
			}
			for i := range img.Channels {
				if !equalU16(img.Channels[i].Pix, img2.Channels[i].Pix) {
					t.Error("decoding twice gives different pixels")
					return
				}
			}
		}
		_, _ = Decode(data, &Options{Limits: lim, Reduce: 1, Region: Rect{1, 1, 9, 9}})
		_, _, _ = DecodeComponents(data, &Options{Limits: lim, Strict: true})
	}
}

func equalU16(a, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
