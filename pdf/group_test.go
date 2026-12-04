package pdf

import (
	"fmt"
	"testing"
	"time"
)

// near reports whether two pixels differ by at most tol in every channel.
func near(a, b [4]uint8, tol int) bool {
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < -tol || d > tol {
			return false
		}
	}
	return true
}

// A filled and stroked path with translucent paint is one knockout group
// (11.7.4.4): where the stroke overlaps the fill it replaces it.
func TestFillStrokeKnockout(t *testing.T) {
	var b docBuilder
	gs := b.add("<< /ca 0.5 /CA 0.5 >>")
	b.page("[0 0 16 16]", "/G gs 1 0 0 rg 0 0 1 RG 4 w 4 4 8 8 re B", fmt.Sprintf("/ExtGState << /G %d 0 R >>", gs), "")
	pm := render1(t, b.bytes())
	// x 5 lies in the fill and in the stroke (which covers 2 to 6): blue at
	// half opacity over white, with no red under it.
	if got := px(pm, 5, 8); !near(got, [4]uint8{128, 128, 255, 255}, 1) {
		t.Errorf("overlap of stroke and fill = %v, want blue at half opacity", got)
	}
	// Inside the fill only.
	if got := px(pm, 8, 8); !near(got, [4]uint8{255, 128, 128, 255}, 1) {
		t.Errorf("fill only = %v", got)
	}
}

// Objects of a knockout group replace one another instead of accumulating.
func TestKnockoutGroup(t *testing.T) {
	var b docBuilder
	gs := b.add("<< /ca 0.5 >>")
	form := b.stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 16 16] /Group << /S /Transparency /K true >> /Resources << /ExtGState << /G %d 0 R >> >>", gs),
		[]byte("/G gs 1 0 0 rg 2 2 8 8 re f 0 0 1 rg 6 6 8 8 re f"))
	b.page("[0 0 16 16]", "/F Do", fmt.Sprintf("/XObject << /F %d 0 R >>", form), "")
	pm := render1(t, b.bytes())
	if got := px(pm, 8, 8); !near(got, [4]uint8{128, 128, 255, 255}, 1) {
		t.Errorf("overlap = %v, want the second square alone at half opacity", got)
	}
	if got := px(pm, 3, 12); !near(got, [4]uint8{255, 128, 128, 255}, 1) {
		t.Errorf("first square only = %v", got)
	}
}

// A soft mask scales the opacity of everything painted while it is set, and
// painting with a blend mode inside an isolated group does not see the page.
func TestSoftMaskAndIsolatedBlend(t *testing.T) {
	var b docBuilder
	gray := b.stream("/Type /XObject /Subtype /Form /BBox [0 0 16 16] /Group << /S /Transparency /CS /DeviceGray >>",
		[]byte("0.5 g 0 0 8 16 re f"))
	gs := b.add(fmt.Sprintf("<< /SMask << /Type /Mask /S /Luminosity /G %d 0 R >> >>", gray))
	bm := b.add("<< /BM /Multiply >>")
	iso := b.stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 16 16] /Group << /S /Transparency /I true >> /Resources << /ExtGState << /M %d 0 R >> >>", bm),
		[]byte("/M gs 1 0 0 rg 0 0 16 16 re f"))
	b.page("[0 0 16 16]", "/S gs 0 0 1 rg 0 0 16 16 re f /I Do",
		fmt.Sprintf("/ExtGState << /S %d 0 R >> /XObject << /I %d 0 R >>", gs, iso), "")
	pm := render1(t, b.bytes())
	// Left half: the mask is 0.5. Blue at half over white, then the isolated
	// red group (Multiply against nothing is plain red) at half under the mask.
	left := px(pm, 2, 8)
	right := px(pm, 12, 8)
	if !near(right, white, 0) {
		t.Errorf("outside the mask's ink = %v, want white", right)
	}
	if !near(left, [4]uint8{191, 64, 128, 255}, 2) {
		t.Errorf("left = %v, want red at half opacity over blue at half opacity", left)
	}
}

// A shading with Extend continues past its ends; a radial one fills outside
// its circles only when extended.
func TestRadialShadingExtend(t *testing.T) {
	sh := "<< /ShadingType 3 /ColorSpace /DeviceRGB /Coords [8 8 0 8 8 4] /Function << /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [0 0 1] /N 1 >> /Extend [false %s] >>"
	for _, c := range []struct {
		ext         string
		corner, mid [4]uint8
	}{
		{"true", blue, [4]uint8{128, 0, 128, 255}},
		{"false", white, [4]uint8{128, 0, 128, 255}},
	} {
		var b docBuilder
		s := b.add(fmt.Sprintf(sh, c.ext))
		b.page("[0 0 16 16]", "/S sh", fmt.Sprintf("/Shading << /S %d 0 R >>", s), "")
		pm := render1(t, b.bytes())
		if got := px(pm, 0, 0); !near(got, c.corner, 1) {
			t.Errorf("extend %s: corner = %v, want %v", c.ext, got, c.corner)
		}
		if got := px(pm, 10, 8); !near(got, c.mid, 40) {
			t.Errorf("extend %s: middle = %v", c.ext, got)
		}
	}
}

// A pattern whose cell is vast against its step has a hostile number of
// overlapping copies: the tile takes at most MaxPatternCopies of them and the
// page still draws promptly.
func TestPatternWithHugeBoxIsBounded(t *testing.T) {
	var b docBuilder
	pat := b.stream("/PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 1e7 1e7] /XStep 1 /YStep 1 /Resources << >>",
		[]byte("1 0 0 rg 0 0 1 1 re f"))
	b.page("[0 0 16 16]", "/Pattern cs /P scn 0 0 16 16 re f", fmt.Sprintf("/Pattern << /P %d 0 R >>", pat), "")
	start := time.Now()
	pm := render1(t, b.bytes(), WithRenderLimits(UnrestrictedLimits()))
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	}
	if got := px(pm, 8, 8); got != red {
		t.Errorf("pixel = %v, want red", got)
	}
}

// Groups nested past the limit fail with a limit error instead of allocating
// a surface for each.
func TestGroupNestingLimit(t *testing.T) {
	var b docBuilder
	prev := b.stream("/Type /XObject /Subtype /Form /BBox [0 0 16 16] /Group << /S /Transparency /I true >>", []byte("1 0 0 rg 0 0 8 8 re f"))
	for i := 0; i < 40; i++ {
		prev = b.stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 16 16] /Group << /S /Transparency /I true >> /Resources << /XObject << /N %d 0 R >> >>", prev), []byte("/N Do"))
	}
	b.page("[0 0 16 16]", "/N Do", fmt.Sprintf("/XObject << /N %d 0 R >>", prev), "")
	if _, err := renderBytes(b.bytes(), WithDPI(72), WithRenderLimits(Limits{MaxNesting: 8})); err == nil {
		t.Error("40 nested groups drew under a nesting limit of 8")
	}
}

// FuzzRenderTransparency draws mutated documents that use groups, soft
// masks, blend modes, shadings and tiling patterns.
func FuzzRenderTransparency(f *testing.F) {
	for _, doc := range transparencySeeds() {
		f.Add(doc)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := renderBytes(data, fuzzOptions()...)
		if err != nil {
			return
		}
		img2, err := renderBytes(data, fuzzOptions()...)
		if err != nil || len(img.Frames) != len(img2.Frames) {
			t.Fatalf("second render: %v", err)
		}
		for i := range img.Frames {
			a, _ := img.Frames[i].Pixmap()
			b, _ := img2.Frames[i].Pixmap()
			if string(a.Pix8) != string(b.Pix8) {
				t.Fatalf("frame %d differs between two renders", i)
			}
		}
	})
}

func transparencySeeds() [][]byte {
	var out [][]byte
	{
		var b docBuilder
		gray := b.stream("/Type /XObject /Subtype /Form /BBox [0 0 16 16] /Group << /S /Transparency /CS /DeviceGray >>", []byte("0.5 g 2 2 10 10 re f"))
		gs := b.add(fmt.Sprintf("<< /ca 0.5 /BM /Hue /SMask << /Type /Mask /S /Luminosity /BC [1] /G %d 0 R >> >>", gray))
		form := b.stream("/Type /XObject /Subtype /Form /BBox [0 0 16 16] /Group << /S /Transparency /K true >>", []byte("1 0 0 rg 2 2 8 8 re f 0 0 1 rg 6 6 8 8 re f"))
		b.page("[0 0 16 16]", "/G gs /F Do 0 1 0 RG 3 w 3 3 9 9 re B", fmt.Sprintf("/ExtGState << /G %d 0 R >> /XObject << /F %d 0 R >>", gs, form), "")
		out = append(out, b.bytes())
	}
	{
		var b docBuilder
		fn := "<< /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [0 0 1] /N 1 >>"
		ax := b.add("<< /PatternType 2 /Shading << /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 16 0] /Function " + fn + " /Extend [true true] /Background [0 1 0] >> >>")
		rad := b.add("<< /ShadingType 3 /ColorSpace /DeviceRGB /Coords [8 8 1 8 8 7] /Function " + fn + " /Extend [true false] >>")
		til := b.stream("/PatternType 1 /PaintType 2 /TilingType 1 /BBox [0 0 6 6] /XStep 4 /YStep 5 /Resources << >>", []byte("0 0 3 3 re f"))
		b.page("[0 0 16 16]", "/Pattern cs /A scn 0 0 8 16 re f /CS cs 1 0 0 /T scn 8 0 8 16 re f /R sh",
			fmt.Sprintf("/Pattern << /A %d 0 R /T %d 0 R >> /Shading << /R %d 0 R >> /ColorSpace << /CS [/Pattern /DeviceRGB] >>", ax, til, rad), "")
		out = append(out, b.bytes())
	}
	return out
}

func benchDoc(b *testing.B, doc []byte) {
	if _, err := renderBytes(doc); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := renderBytes(doc); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRenderSoftMask draws a letter page under a luminosity mask with
// translucent isolated groups.
func BenchmarkRenderSoftMask(b *testing.B) {
	var db docBuilder
	gray := db.stream("/Type /XObject /Subtype /Form /BBox [0 0 612 792] /Group << /S /Transparency /CS /DeviceGray >>",
		[]byte("0.3 g 0 0 612 792 re f 0.9 g 100 100 400 500 re f"))
	gs := db.add(fmt.Sprintf("<< /SMask << /Type /Mask /S /Luminosity /G %d 0 R >> >>", gray))
	gs2 := db.add("<< /ca 0.6 >>")
	grp := db.stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 612 792] /Group << /S /Transparency /I true >> /Resources << /ExtGState << /H %d 0 R >> >>", gs2),
		[]byte("/H gs 1 0 0 rg 50 50 300 300 re f 0 0 1 rg 200 200 300 300 re f"))
	db.page("[0 0 612 792]", "/S gs 0.5 0.5 0 rg 0 0 612 792 re f /G Do",
		fmt.Sprintf("/ExtGState << /S %d 0 R >> /XObject << /G %d 0 R >>", gs, grp), "")
	benchDoc(b, db.bytes())
}

// BenchmarkRenderShading draws a letter page with an axial and a radial
// shading and a shading pattern.
func BenchmarkRenderShading(b *testing.B) {
	var db docBuilder
	fn := "<< /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [0 0 1] /N 1 >>"
	ax := db.add("<< /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 612 792] /Function " + fn + " /Extend [true true] >>")
	rad := db.add("<< /ShadingType 3 /ColorSpace /DeviceRGB /Coords [300 400 0 300 400 250] /Function " + fn + " /Extend [false false] >>")
	pat := db.add("<< /PatternType 2 /Shading << /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 0 300] /Function " + fn + " /Extend [true true] >> >>")
	db.page("[0 0 612 792]", "/A sh q 50 50 500 600 re W n /R sh Q /Pattern cs /P scn 20 20 300 100 re f",
		fmt.Sprintf("/Shading << /A %d 0 R /R %d 0 R >> /Pattern << /P %d 0 R >>", ax, rad, pat), "")
	benchDoc(b, db.bytes())
}
