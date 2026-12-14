package svg

import (
	"fmt"
	"testing"
)

// inkRows returns the top and bottom ink rows of a tspan drawn alone in a
// text whose baseline is at y 40, with the given attribute.
func inkRows(t *testing.T, attr string, size int) (top, bottom int) {
	t.Helper()
	doc := textDoc(fmt.Sprintf(`<text y="40"><tspan %s font-size="%d">B</tspan></text>`, attr, size))
	_, y0, _, y1, n := inkBox(textRender(t, doc), anyInk)
	if n == 0 {
		t.Fatal("no ink")
	}
	return y0, y1
}

// A tspan with baseline-shift top, center or bottom aligns its box with the
// line box (CSS Inline 3), which here is the union of the unshifted boxes of
// the three tspans: the largest one sets it.
func TestBaselineShiftLineKeywords(t *testing.T) {
	// Box ascent and descent per pixel of font size, read from where
	// alignment-baseline moves the ink.
	plainTop, plainBot := inkRows(t, "", 40)
	beforeTop, _ := inkRows(t, `alignment-baseline="text-before-edge"`, 40)
	_, afterBot := inkRows(t, `alignment-baseline="text-after-edge"`, 40)
	asc := float64(beforeTop-plainTop) / 40
	desc := float64(plainBot-afterBot) / 40
	if asc <= 0 || desc <= 0 {
		t.Fatalf("box metrics %v %v", asc, desc)
	}
	for _, kw := range []string{"top", "center", "bottom"} {
		for _, size := range []int{12, 20, 30} {
			doc := textDoc(fmt.Sprintf(`<text y="40"><tspan baseline-shift="%s" font-size="30" fill="none">B</tspan><tspan baseline-shift="%s" font-size="%d">B</tspan></text>`, kw, kw, size))
			pm := textRender(t, doc)
			_, y0, _, y1, n := inkBox(pm, anyInk)
			if n == 0 {
				t.Fatalf("%s %d: no ink", kw, size)
			}
			sz := float64(size)
			// The 30 px box spans [40-asc*30, 40+desc*30]; where is the
			// box of the other tspan, and where is its ink inside it?
			top, bot := 40-asc*30, 40+desc*30
			var boxTop float64
			switch kw {
			case "top":
				boxTop = top
			case "bottom":
				boxTop = bot - (asc+desc)*sz
			default:
				boxTop = (top+bot)/2 - (asc+desc)*sz/2
			}
			plainT, plainB := inkRows(t, "", size)
			wantY0 := boxTop + float64(plainT-(40-int(asc*sz+0.5))) // ink offset inside the box
			wantY1 := boxTop + float64(plainB-(40-int(asc*sz+0.5)))
			if d := float64(y0) - wantY0; d < -1.5 || d > 1.5 {
				t.Errorf("%s %d: ink top %d, want about %.1f", kw, size, y0, wantY0)
			}
			if d := float64(y1) - wantY1; d < -1.5 || d > 1.5 {
				t.Errorf("%s %d: ink bottom %d, want about %.1f", kw, size, y1, wantY1)
			}
		}
	}
}
