package pdf

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage"
)

// textDevice is a 40 by 20 page with a white background and a text state that
// fills red and strokes blue.
func textDevice(t *testing.T) (*pageDevice, *device.State) {
	t.Helper()
	cfg := newConfig(nil)
	d := newPageDevice(&cfg, newColourCache(), newPictureCache(1<<20))
	d.fw, d.fh = 40, 20
	d.BeginPage(&device.Page{Width: 40, Height: 20})
	for i := range d.base.pix {
		d.base.pix[i] = 255
	}
	st := device.NewState()
	st.CTM = device.Matrix{A: 1, D: -1, F: 20} // y up, as a page
	st.Fill = device.Color{Space: device.ColorSpace{Kind: device.RGB}, Comps: [4]float64{1, 0, 0}}
	st.Stroke = device.Color{Space: device.ColorSpace{Kind: device.RGB}, Comps: [4]float64{0, 0, 1}}
	st.LineWidth = 2
	return d, &st
}

// squareRun is a run of two glyphs, each a unit em square (a space has no
// outline), at size 8: the first from x=4 to 12, the second from x=20 to 28.
func squareRun(mode device.RenderMode) *device.GlyphRun {
	sq := &device.Path{}
	sq.Rect(0, 0, 1, 1)
	return &device.GlyphRun{
		Size: 8, HScale: 1, Mode: mode,
		Matrix: device.Matrix{A: 1, D: 1, E: 4, F: 4},
		Glyphs: []device.Glyph{
			{Outline: sq},
			{X: 8}, // no outline: draws nothing
			{X: 16, Outline: sq},
		},
	}
}

func textPx(d *pageDevice, x, y int) [4]uint8 {
	d.flushShapes()
	o := (y*d.base.w + x) * 4
	return [4]uint8{d.base.pix[o], d.base.pix[o+1], d.base.pix[o+2], d.base.pix[o+3]}
}

// ISO 32000-2 9.3.6: the render mode picks fill, stroke, both or neither.
func TestTextRenderModes(t *testing.T) {
	// Glyph one covers x 4..12, y (from the top) 8..16; the stroke is 2 wide
	// and centred on the outline, so it reaches 1 unit in and out.
	cases := []struct {
		mode             device.RenderMode
		inside, onStroke [4]uint8
	}{
		{device.TextFill, red, white},
		{device.TextStroke, white, blue},
		{device.TextFillStroke, red, blue},
		{device.TextInvisible, white, white},
		{device.TextClip, white, white},
		{device.TextFillClip, red, white},
		{device.TextStrokeClip, white, blue},
		{device.TextFillStrokeClip, red, blue},
	}
	for _, c := range cases {
		d, st := textDevice(t)
		d.ShowText(squareRun(c.mode), st)
		if got := textPx(d, 8, 12); got != c.inside {
			t.Errorf("mode %d: inside = %v, want %v", c.mode, got, c.inside)
		}
		if got := textPx(d, 3, 12); got != c.onStroke { // just outside the left edge of the outline
			t.Errorf("mode %d: edge = %v, want %v", c.mode, got, c.onStroke)
		}
		// The glyph without an outline and the gap draw nothing.
		if got := textPx(d, 16, 12); got != white {
			t.Errorf("mode %d: blank glyph = %v", c.mode, got)
		}
		// The second glyph is placed 16 units on.
		if got := textPx(d, 24, 12); got != c.inside {
			t.Errorf("mode %d: second glyph = %v, want %v", c.mode, got, c.inside)
		}
	}
}

// A text clip leaves painting open only inside the glyphs, and PopClip
// restores the clip it replaced.
func TestTextClip(t *testing.T) {
	d, st := textDevice(t)
	d.ClipText([]*device.GlyphRun{squareRun(device.TextClip)}, st)
	box := &device.Path{}
	box.Rect(0, 0, 40, 20)
	d.FillPath(box, device.NonZero, st)
	if got := textPx(d, 8, 12); got != red {
		t.Errorf("inside the glyph = %v, want red", got)
	}
	if got := textPx(d, 16, 12); got != white {
		t.Errorf("between the glyphs = %v, want white", got)
	}
	if got := textPx(d, 24, 12); got != red {
		t.Errorf("second glyph = %v, want red", got)
	}
	d.PopClip()
	d.FillPath(box, device.NonZero, st)
	if got := textPx(d, 16, 12); got != red {
		t.Errorf("after PopClip = %v, want red", got)
	}
}

// A clip made of no glyph at all still pushes one clip, so PopClip stays
// balanced.
func TestTextClipEmptyRuns(t *testing.T) {
	d, st := textDevice(t)
	n := len(d.clips)
	d.ClipText(nil, st)
	if len(d.clips) != n+1 {
		t.Fatalf("clips = %d, want %d", len(d.clips), n+1)
	}
	d.PopClip()
	if len(d.clips) != n {
		t.Fatalf("clips after PopClip = %d, want %d", len(d.clips), n)
	}
}

// The stroke width is in user space: scaling the page scales it too.
func TestTextStrokeWidthFollowsCTM(t *testing.T) {
	d, st := textDevice(t)
	st.CTM = device.Matrix{A: 2, D: -2, F: 20}
	run := squareRun(device.TextStroke)
	run.Size = 4
	run.Matrix = device.Matrix{A: 1, D: 1, E: 2, F: 2} // the same square, in user units half the size
	run.Glyphs = run.Glyphs[:1]
	d.ShowText(run, st)
	// The outline's left edge is at pixel x=4; a 2-unit line is 4 pixels wide.
	for _, x := range []int{2, 5} {
		if got := textPx(d, x, 12); got != blue {
			t.Errorf("x=%d: %v, want blue", x, got)
		}
	}
	if got := textPx(d, 1, 12); got != white {
		t.Errorf("x=1: %v, want white", got)
	}
}

// type3Doc is a page that shows text in a Type 3 font whose glyph "a" is a
// filled square, in the given render mode.
func type3Doc(content string) []byte {
	var b docBuilder
	proc := b.stream("", []byte("1000 0 0 0 750 750 d1 0 0 750 750 re f"))
	font := b.add(fmt.Sprintf("<< /Type /Font /Subtype /Type3 /FontBBox [0 0 750 750] /FontMatrix [0.001 0 0 0.001 0 0] "+
		"/CharProcs << /sq %d 0 R >> /Encoding << /Type /Encoding /Differences [97 /sq] >> /FirstChar 97 /LastChar 97 /Widths [1000] >>", proc))
	b.page("[0 0 40 20]", content, fmt.Sprintf("/Font << /F1 %d 0 R >>", font), "")
	return b.bytes()
}

// Type 3 glyphs are drawn as content in the fill colour, and a text clip made
// of them leaves painting open as the modes say (9.6.4: they have no outline).
func TestType3Text(t *testing.T) {
	pm := render1(t, type3Doc("1 0 0 rg BT /F1 10 Tf 4 4 Td (aa) Tj ET"))
	if got := px(pm, 8, 12); got != red {
		t.Errorf("first glyph = %v, want red", got)
	}
	if got := px(pm, 18, 12); got != red {
		t.Errorf("second glyph = %v, want red", got)
	}
	if got := px(pm, 12, 12); got != white {
		t.Errorf("between the glyphs = %v, want white", got)
	}
}

func FuzzRenderText(f *testing.F) {
	f.Add(type3Doc("1 0 0 rg BT /F1 10 Tf 4 4 Td (aa) Tj ET"))
	f.Add(type3Doc("BT /F1 10 Tf 7 Tr 4 4 Td (aa) Tj ET 0 0 1 rg 0 0 40 20 re f"))
	f.Add(type3Doc("BT /F1 1e9 Tf 2 Tr 1e30 0 Td [(a) -1e9 (a)] TJ ET"))
	f.Add(onePage("[0 0 40 20]", "BT /F1 12 Tf 6 Tr 4 4 Td (Hi) Tj ET 0 0 1 rg 0 0 40 20 re f", "/Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >>"))
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := renderBytes(data, fuzzOptions()...)
		if err != nil {
			var le *oneimage.LimitError
			var fe *oneimage.FormatError
			var ue *oneimage.UnsupportedError
			if errors.As(err, &le) || errors.As(err, &fe) || errors.As(err, &ue) {
				return
			}
			t.Fatalf("unexpected error type %T: %v", err, err)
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

// BenchmarkShowText fills and strokes a page of 4000 curved glyphs (indicative:
// the outline is a circle of four cubics, the size of a body-text letter).
func BenchmarkShowText(b *testing.B) {
	circ := &device.Path{}
	const k = 0.5523
	circ.Move(1, 0.5)
	circ.Cubic(1, 0.5+0.5*k, 0.5+0.5*k, 1, 0.5, 1)
	circ.Cubic(0.5-0.5*k, 1, 0, 0.5+0.5*k, 0, 0.5)
	circ.Cubic(0, 0.5-0.5*k, 0.5-0.5*k, 0, 0.5, 0)
	circ.Cubic(0.5+0.5*k, 0, 1, 0.5-0.5*k, 1, 0.5)
	circ.Close()
	cfg := newConfig(nil)
	d := newPageDevice(&cfg, newColourCache(), newPictureCache(1<<20))
	d.fw, d.fh = 1275, 1650
	d.BeginPage(&device.Page{Width: 1275, Height: 1650})
	st := device.NewState()
	st.CTM = device.Matrix{A: 1, D: -1, F: 1650}
	st.LineWidth = 0.4
	var runs []*device.GlyphRun
	for line := 0; line < 80; line++ {
		run := &device.GlyphRun{Size: 20, HScale: 1, Mode: device.TextFillStroke,
			Matrix: device.Matrix{A: 1, D: 1, E: 60, F: float64(60 + 19*line)}}
		for i := 0; i < 50; i++ {
			run.Glyphs = append(run.Glyphs, device.Glyph{X: float64(i) * 24, Outline: circ})
		}
		runs = append(runs, run)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, r := range runs {
			d.ShowText(r, &st)
		}
	}
}
