package svg

import (
	"math"
	"testing"
)

func wantAlpha(t *testing.T, doc string, w, h, x, y int, want float64, what string) {
	t.Helper()
	pm := renderOK(t, doc, w, h)
	if got := float64(px(t, pm, x, y)[3]); math.Abs(got-want) > 1.5 {
		t.Errorf("%s: alpha at (%d,%d) = %v, want %v", what, x, y, got, want)
	}
}

func TestMaskModesOnGradients(t *testing.T) {
	// Luminance masks are weighted by the colour's luminance (Masking 1
	// section 7.2): blue 0.0721, red 0.2125, lime 0.7154.
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="600" height="120"><style>
rect { fill: blue; width: 100px; height: 100px; y: 10px }
.auto { x: 10px; mask-mode: match-source; mask-image: linear-gradient(blue 0%, blue 100%) }
.alpha { x: 120px; mask-mode: alpha; mask-image: linear-gradient(blue 0%, blue 100%) }
.l1 { x: 230px; mask-mode: luminance; mask-image: linear-gradient(blue 0%, blue 100%) }
.l2 { x: 340px; mask-mode: luminance; mask-image: linear-gradient(red 0%, red 100%) }
.l3 { x: 450px; mask-mode: luminance; mask-image: linear-gradient(lime 0%, lime 100%) }
</style><rect class="auto"/><rect class="alpha"/><rect class="l1"/><rect class="l2"/><rect class="l3"/></svg>`
	for i, want := range []float64{255, 255, 255 * 0.0721, 255 * 0.2125, 255 * 0.7154} {
		wantAlpha(t, doc, 600, 120, 60+110*i, 60, want, "mask mode")
	}
	wantAlpha(t, doc, 600, 120, 5, 60, 0, "outside every rect")
}

func TestMaskCompositeOperators(t *testing.T) {
	// The upper layer covers the left half, the lower one the middle: the
	// operator of the upper layer combines it with what lies below.
	mk := func(op string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="40"><rect width="100" height="40" fill="blue" style="mask-image: linear-gradient(to right, black 50%, transparent 50%), linear-gradient(to right, transparent 25%, black 25%, black 75%, transparent 75%); mask-composite: ` + op + `"/></svg>`
	}
	type probe struct{ x int }
	// x = 12 (upper only), 37 (both), 62 (lower only), 87 (neither)
	cases := map[string][4]float64{
		"add":       {255, 255, 255, 0},
		"subtract":  {255, 0, 0, 0},
		"intersect": {0, 255, 0, 0},
		"exclude":   {255, 0, 255, 0},
	}
	for op, want := range cases {
		for i, x := range []int{12, 37, 62, 87} {
			wantAlpha(t, mk(op), 100, 40, x, 20, want[i], "mask-composite: "+op)
		}
	}
}

func TestMaskImageGradientGeometry(t *testing.T) {
	// A horizontal gradient from transparent to opaque: alpha follows x.
	doc := geoDoc(100, 20, `<rect width="100" height="20" fill="blue" style="mask-image: linear-gradient(to right, transparent, black)"/>`)
	wantAlpha(t, doc, 100, 20, 25, 10, 255*25.5/100, "a quarter of the way")
	wantAlpha(t, doc, 100, 20, 75, 10, 255*75.5/100, "three quarters of the way")
	// An angle of 90deg is the same direction.
	doc = geoDoc(100, 20, `<rect width="100" height="20" fill="blue" style="mask-image: linear-gradient(90deg, transparent, black)"/>`)
	wantAlpha(t, doc, 100, 20, 25, 10, 255*25.5/100, "90deg")
	// A radial gradient is opaque at the centre and clear at the edge of the box.
	doc = geoDoc(100, 100, `<rect width="100" height="100" fill="blue" style="mask-image: radial-gradient(circle closest-side, black, transparent)"/>`)
	wantAlpha(t, doc, 100, 100, 50, 50, 255*(1-math.Hypot(0.5, 0.5)/50), "centre")
	wantAlpha(t, doc, 100, 100, 75, 50, 255*(1-25.5/50), "halfway to the edge")
	wantAlpha(t, doc, 100, 100, 2, 2, 0, "corner")
}

func TestMaskSizePositionRepeat(t *testing.T) {
	// A 20 px opaque tile repeated in the 60 px wide box, offset by 10px,
	// leaves transparent strips where the tiles' edges are cut.
	g := `linear-gradient(black, black)`
	doc := func(extra string) string {
		return geoDoc(60, 20, `<rect width="60" height="20" fill="blue" style="mask-image:`+g+`;mask-size:20px 20px;`+extra+`"/>`)
	}
	wantAlpha(t, doc("mask-repeat:no-repeat"), 60, 20, 10, 10, 255, "single tile")
	wantAlpha(t, doc("mask-repeat:no-repeat"), 60, 20, 30, 10, 0, "no second tile")
	wantAlpha(t, doc("mask-repeat:repeat-x"), 60, 20, 50, 10, 255, "repeat-x")
	wantAlpha(t, doc("mask-repeat:no-repeat;mask-position:20px 0"), 60, 20, 30, 10, 255, "positioned tile")
	wantAlpha(t, doc("mask-repeat:no-repeat;mask-position:20px 0"), 60, 20, 10, 10, 0, "nothing before the tile")
	// space spreads two 25 px tiles over 60 px: they sit at 0-25 and 35-60.
	sp := "mask-size:25px 20px;mask-repeat:space no-repeat"
	wantAlpha(t, doc(sp), 60, 20, 30, 10, 0, "gap between two spaced tiles")
	wantAlpha(t, doc(sp), 60, 20, 50, 10, 255, "second spaced tile")
	wantAlpha(t, doc(sp), 60, 20, 10, 10, 255, "first spaced tile")
}

func TestMaskImageFromDataPicture(t *testing.T) {
	pic := `url(&quot;data:image/svg+xml;utf8,&lt;svg xmlns='http://www.w3.org/2000/svg' width='20' height='20'&gt;&lt;rect width='10' height='20'/&gt;&lt;/svg&gt;&quot;)`
	doc := geoDoc(20, 20, `<rect width="20" height="20" fill="blue" style="mask-image:`+pic+`"/>`)
	wantAlpha(t, doc, 20, 20, 5, 10, 255, "covered half of the picture")
	wantAlpha(t, doc, 20, 20, 15, 10, 0, "uncovered half")
	// An unresolvable url() layer masks everything: it is an empty image.
	doc = geoDoc(20, 20, `<rect width="20" height="20" fill="blue" style="mask-image:url(missing.png)"/>`)
	wantAlpha(t, doc, 20, 20, 5, 10, 0, "missing picture")
}

func TestMaskImageNoneAndInvalid(t *testing.T) {
	wantAlpha(t, geoDoc(20, 20, `<rect width="20" height="20" fill="blue" style="mask-image:none"/>`), 20, 20, 5, 5, 255, "none")
	// Attributes of these names are not presentation attributes.
	wantAlpha(t, geoDoc(20, 20, `<rect width="20" height="20" fill="blue" mask-image="linear-gradient(transparent,transparent)"/>`), 20, 20, 5, 5, 255, "attribute")
}
