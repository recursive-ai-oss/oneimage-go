package svg

import (
	"image"
	"testing"

	"recursiveai.org/go/oneimage"
)

func solidPixmap(w, h int, c [4]uint8) *oneimage.Pixmap {
	pm := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.NRGBA8)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			copy(pm.Pix8[y*pm.Stride+4*x:], c[:])
		}
	}
	return pm
}

func filterDoc(t *testing.T, filters string) *Document {
	t.Helper()
	d, err := Parse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1">` + filters + `</svg>`))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestApplyFilterRunsTheChainOverAPicture(t *testing.T) {
	d := filterDoc(t, `<filter id="shift" filterUnits="userSpaceOnUse" x="0" y="0" width="40" height="40"><feOffset dx="10" dy="0"/></filter>`)
	src := solidPixmap(40, 40, [4]uint8{})
	for y := 5; y < 15; y++ {
		for x := 5; x < 15; x++ {
			copy(src.Pix8[y*src.Stride+4*x:], []byte{200, 10, 30, 255})
		}
	}
	out, err := d.ApplyFilter("shift", src)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rect != src.Rect {
		t.Fatalf("result rect %v, want %v", out.Rect, src.Rect)
	}
	wantPixel(t, out, 17, 10, [4]uint8{200, 10, 30, 255}, "moved 10 px right")
	wantPixel(t, out, 7, 10, geoNone, "old place is empty")
	// The input stays as it was.
	wantPixel(t, src, 7, 10, [4]uint8{200, 10, 30, 255}, "input unchanged")
}

func TestApplyFilterRegionClipsInputAndOutput(t *testing.T) {
	d := filterDoc(t, `<filter id="same" filterUnits="userSpaceOnUse" x="0" y="0" width="100" height="100"><feOffset dx="0" dy="0"/></filter>`)
	src := solidPixmap(40, 40, [4]uint8{0, 0, 255, 255})
	out, err := d.ApplyFilter("same", src, WithFilterRegion(image.Rect(10, 10, 20, 30)))
	if err != nil {
		t.Fatal(err)
	}
	wantPixel(t, out, 15, 20, geoBlue, "inside the region")
	wantPixel(t, out, 9, 20, geoNone, "left of the region")
	wantPixel(t, out, 15, 30, geoNone, "below the region")
}

func TestApplyFilterObjectBoundingBoxAndScale(t *testing.T) {
	// The default filter region is the box grown by 10% on each side; at two
	// pixels per unit a 10 x 10 box at (10, 10) fills pixels 20..40 and the
	// region reaches pixels 18..42.
	d := filterDoc(t, `<filter id="f"><feFlood flood-color="#00f"/></filter>`)
	src := solidPixmap(60, 60, [4]uint8{255, 0, 0, 255})
	out, err := d.ApplyFilter("f", src, WithFilterScale(2), WithFilterBox(10, 10, 10, 10))
	if err != nil {
		t.Fatal(err)
	}
	wantPixel(t, out, 19, 30, geoBlue, "inside the grown region")
	wantPixel(t, out, 41, 30, geoBlue, "inside the grown region on the far side")
	wantPixel(t, out, 17, 30, geoNone, "outside the region")
	wantPixel(t, out, 43, 30, geoNone, "outside the region")
	// Without a usable box a bounding-box region cannot be resolved.
	out, err = d.ApplyFilter("f", src, WithFilterBox(10, 10, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	wantPixel(t, out, 30, 30, geoNone, "empty box")
}

func TestApplyFilterErrorsAndLimits(t *testing.T) {
	d := filterDoc(t, `<rect id="r" width="1" height="1"/><filter id="f"><feFlood/></filter>`)
	src := solidPixmap(4, 4, [4]uint8{1, 2, 3, 255})
	for _, id := range []string{"", "missing", "r"} {
		if _, err := d.ApplyFilter(id, src); err == nil {
			t.Errorf("id %q: no error", id)
		}
	}
	if _, err := d.ApplyFilter("f", nil); err == nil {
		t.Errorf("nil picture: no error")
	}
	lim := DefaultLimits()
	lim.MaxFilterPixels = 10
	d2, err := Parse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"><filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="100" height="100"><feFlood/></filter></svg>`), WithLimits(lim))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d2.ApplyFilter("f", solidPixmap(20, 20, [4]uint8{})); err == nil {
		t.Errorf("filter pixel limit not applied")
	}
}
