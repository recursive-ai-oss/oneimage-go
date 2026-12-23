package flate_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/oneimage/internal/flate"
)

// referenceSizes are the sizes that compress/flate of Go 1.26 gives for the
// corpus at levels 1, 6 and 9. They are written down rather than computed,
// because the output of compress/flate changes between Go releases.
var referenceSizes = map[string][3]int{
	"mixed":  {66250, 50613, 50613},
	"random": {200025, 200070, 200070},
	"text":   {1769, 717, 717},
	"image":  {243342, 229366, 229366},
	"zeros":  {1296, 1037, 1037},
}

// Compression should stay in the neighbourhood of the reference compressor.
func TestSizeVersusReference(t *testing.T) {
	for name, data := range corpus() {
		if len(data) < 1000 {
			continue
		}
		ref, ok := referenceSizes[name]
		if !ok {
			t.Errorf("no reference sizes for %s", name)
			continue
		}
		for i, level := range []int{1, 6, 9} {
			var a bytes.Buffer
			w := flate.NewWriter(&a, level)
			w.Write(data)
			w.Close()
			t.Logf("%-7s level %d: ours %7d reference %7d (%.1f%%)", name, level, a.Len(), ref[i], 100*float64(a.Len())/float64(ref[i]))
			if float64(a.Len()) > 1.15*float64(ref[i])+128 {
				t.Errorf("%s level %d: %d vs %d", name, level, a.Len(), ref[i])
			}
		}
	}
}
