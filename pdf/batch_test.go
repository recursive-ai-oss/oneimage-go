package pdf

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
)

// batchPage draws more shapes than one queue holds, overlapping, clipped,
// dashed and translucent, so the order they are painted in shows in the pixels.
func batchPage() []byte {
	content, res := batchContent()
	return onePage("[0 0 200 200]", content, res)
}

// batchContent is the content stream of batchPage and its resources.
func batchContent() (content, res string) {
	var s strings.Builder
	for i := 0; i < 300; i++ {
		x, y := float64(i*7%180), float64(i*13%180)
		fmt.Fprintf(&s, "%.2f %.2f %.2f rg %.2f %.2f %.2f RG %d w ", float64(i%5)/4, float64(i%3)/2, float64(i%7)/6, float64(i%4)/3, 0.2, float64(i%6)/5, 1+i%4)
		if i%3 == 0 {
			s.WriteString("[3 2] 0 d ")
		} else {
			s.WriteString("[] 0 d ")
		}
		if i%50 == 49 {
			s.WriteString("q 20 20 150 150 re W n ")
		}
		fmt.Fprintf(&s, "%.1f %.1f m %.1f %.1f %.1f %.1f %.1f %.1f c h ", x, y, x+40, y+5, x+35, y+45, x+3, y+30)
		if i%4 == 0 {
			s.WriteString("B\n")
		} else if i%4 == 1 {
			s.WriteString("f\n")
		} else {
			s.WriteString("S\n")
		}
	}
	// Half-transparent shapes go the slow way and must land between the others.
	s.WriteString("/G gs 0 0 1 rg 10 10 150 150 re f 1 0 0 rg 0 0 1 RG 60 60 m 120 120 l 5 w S\n")
	return s.String(), "/ExtGState << /G << /ca 0.5 >> >>"
}

// The pixels of a page do not depend on how many goroutines paint it.
func TestBatchedShapesDeterministic(t *testing.T) {
	data := batchPage()
	var first []byte
	for _, procs := range []int{1, 2, 8} {
		old := runtime.GOMAXPROCS(procs)
		pm := render1(t, data, oneimage.WithParallelism(procs))
		runtime.GOMAXPROCS(old)
		if first == nil {
			first = pm.Pix8
			continue
		}
		if !bytes.Equal(first, pm.Pix8) {
			t.Fatalf("GOMAXPROCS=%d draws a different page", procs)
		}
	}
}

// Shapes painted later cover earlier ones, also across queue flushes.
func TestBatchedShapesKeepOrder(t *testing.T) {
	var s strings.Builder
	for i := 0; i < 400; i++ {
		c := "1 0 0 rg"
		if i%2 == 1 {
			c = "0 0 1 rg"
		}
		fmt.Fprintf(&s, "%s 0 0 16 16 re f\n", c)
	}
	s.WriteString("0 1 0 rg 4 4 8 8 re f\n")
	pm := render1(t, onePage("[0 0 16 16]", s.String(), ""))
	if got := px(pm, 8, 8); got != [4]uint8{0, 255, 0, 255} {
		t.Errorf("centre = %v, want green", got)
	}
	if got := px(pm, 1, 1); got != [4]uint8{0, 0, 255, 255} {
		t.Errorf("corner = %v, want blue, the last of 400 alternating fills", got)
	}
}
