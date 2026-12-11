package svg

import "testing"

// A displacement map computed from currentcolor is tainted, and the primitive
// then passes its input through, so the green square is drawn undisplaced
// (Filter Effects 1 sections 15.1 and 15.2).
func TestTaintedDisplacementMapPassesInputThrough(t *testing.T) {
	flood := `<feFlood flood-color="currentcolor" style="color: rgb(0%, 100%, 50%)"/>`
	disp := `<feDisplacementMap in="SourceGraphic" xChannelSelector="G" yChannelSelector="B" scale="100"/>`
	cases := map[string]string{
		"flood":   flood + disp,
		"blend":   flood + `<feBlend/>` + disp,
		"convol":  flood + `<feConvolveMatrix order="1" kernelMatrix="1"/>` + disp,
		"dispmap": flood + `<feDisplacementMap xChannelSelector="G" yChannelSelector="B" scale="0"/>` + disp,
		"merge":   flood + `<feMerge><feMergeNode in="SourceGraphic"/><feMergeNode/></feMerge>` + disp,
	}
	for name, prims := range cases {
		doc := geoDoc(100, 100, `<filter id="f" color-interpolation-filters="sRGB" filterUnits="userSpaceOnUse">`+prims+`</filter>
<rect width="100" height="100" fill="red"/><rect width="100" height="100" fill="green" filter="url(#f)"/>`)
		pm := renderOK(t, doc, 100, 100)
		for _, p := range [][2]int{{5, 5}, {50, 50}, {95, 95}, {95, 5}} {
			wantPixel(t, pm, p[0], p[1], geoGreen, name+": the input passes through")
		}
	}
}

func TestUntaintedDisplacementMapStillDisplaces(t *testing.T) {
	// The same map from a literal colour is not tainted: the source moves 50 px.
	doc := geoDoc(100, 100, `<filter id="f" color-interpolation-filters="sRGB" filterUnits="userSpaceOnUse">
<feFlood flood-color="rgb(0,255,128)"/><feDisplacementMap in="SourceGraphic" xChannelSelector="G" yChannelSelector="B" scale="100"/></filter>
<rect width="100" height="100" fill="red"/><rect width="100" height="100" fill="green" filter="url(#f)"/>`)
	pm := renderOK(t, doc, 100, 100)
	wantPixel(t, pm, 20, 50, geoGreen, "left half takes the shifted source")
	wantPixel(t, pm, 80, 50, [4]uint8{255, 0, 0, 255}, "right half shows through to the red rect")
}

func TestConvolveMatrixZeroDivisorUsesDefault(t *testing.T) {
	mk := func(div string) string {
		return `<filter id="f" filterUnits="userSpaceOnUse" x="10" y="10" width="40" height="40"><feConvolveMatrix kernelMatrix="1 1 1 1 1 1 1 1 1" ` + div + ` preserveAlpha="false" bias=".5"/></filter>
<rect x="10" y="10" width="40" height="40" fill="lime" filter="url(#f)"/>`
	}
	a := renderOK(t, geoDoc(60, 60, mk(`divisor="0"`)), 60, 60)
	b := renderOK(t, geoDoc(60, 60, mk(``)), 60, 60)
	for y := 0; y < 60; y++ {
		for x := 0; x < 60; x++ {
			if px(t, a, x, y) != px(t, b, x, y) {
				t.Fatalf("pixel (%d,%d) differs: divisor 0 gives %v, the default gives %v", x, y, px(t, a, x, y), px(t, b, x, y))
			}
		}
	}
	if got := px(t, a, 30, 30); got == ([4]uint8{}) {
		t.Errorf("divisor 0 produced nothing at the centre")
	}
}
