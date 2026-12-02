package flate_test

import (
	"bytes"
	stdflate "compress/flate"
	"testing"

	"recursiveai.org/go/oneimage/internal/flate"
)

// Compression should stay in the neighbourhood of the reference compressor.
func TestSizeVersusReference(t *testing.T) {
	for name, data := range corpus() {
		if len(data) < 1000 {
			continue
		}
		for _, level := range []int{1, 6, 9} {
			var a, b bytes.Buffer
			w := flate.NewWriter(&a, level)
			w.Write(data)
			w.Close()
			sw, _ := stdflate.NewWriter(&b, level)
			sw.Write(data)
			sw.Close()
			t.Logf("%-7s level %d: ours %7d reference %7d (%.1f%%)", name, level, a.Len(), b.Len(), 100*float64(a.Len())/float64(b.Len()))
			if float64(a.Len()) > 1.15*float64(b.Len())+128 {
				t.Errorf("%s level %d: %d vs %d", name, level, a.Len(), b.Len())
			}
		}
	}
}
