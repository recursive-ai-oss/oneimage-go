package metafile

import (
	"bytes"
	"encoding/binary"
	"image"
	"testing"

	"recursiveai.org/go/oneimage"
)

// bandEMF builds an EMF of n rectangles, ellipses and polylines with pens.
func bandEMF(n int) []byte {
	le := binary.LittleEndian
	rec := func(typ uint32, body ...uint32) []byte {
		b := make([]byte, 8+4*len(body))
		le.PutUint32(b, typ)
		le.PutUint32(b[4:], uint32(len(b)))
		for i, v := range body {
			le.PutUint32(b[8+4*i:], v)
		}
		return b
	}
	var recs [][]byte
	for i := 0; i < 8; i++ {
		recs = append(recs,
			rec(39, uint32(1+i), 0, uint32(i*30)|uint32(255-i*20)<<8|uint32(90+i*10)<<16, 0),
			rec(38, uint32(9+i), 0, uint32(1+i%3), 0, uint32(i*20)<<8|0xff),
		)
	}
	for i := 0; i < n; i++ {
		x, y := uint32(i*53%900), uint32(i*97%650)
		recs = append(recs, rec(37, uint32(1+i%8)), rec(37, uint32(9+i%8)))
		switch i % 3 {
		case 0:
			recs = append(recs, rec(43, x, y, x+40+uint32(i%50), y+30))
		case 1:
			recs = append(recs, rec(42, x, y, x+60, y+40+uint32(i%30)))
		default:
			recs = append(recs, rec(27, x, y), rec(54, x+80, y+50), rec(54, x+10, y+90))
		}
	}
	recs = append(recs, rec(14, 0, 16, 20))
	hdr := make([]byte, 88)
	le.PutUint32(hdr, 1)
	le.PutUint32(hdr[4:], 88)
	le.PutUint32(hdr[16:], 999)
	le.PutUint32(hdr[20:], 749)
	le.PutUint32(hdr[32:], 9990)
	le.PutUint32(hdr[36:], 7490)
	le.PutUint32(hdr[40:], 0x464D4520)
	le.PutUint32(hdr[44:], 0x10000)
	total := 88
	for _, r := range recs {
		total += len(r)
	}
	le.PutUint32(hdr[48:], uint32(total))
	le.PutUint32(hdr[52:], uint32(len(recs)+1))
	le.PutUint16(hdr[56:], 20)
	le.PutUint32(hdr[72:], 1024)
	le.PutUint32(hdr[76:], 768)
	le.PutUint32(hdr[80:], 320)
	le.PutUint32(hdr[84:], 240)
	out := hdr
	for _, r := range recs {
		out = append(out, r...)
	}
	return out
}

// A picture drawn in bands is the same for every number of goroutines.
func TestBandedRenderIsIndependentOfParallelism(t *testing.T) {
	doc, err := Parse(bandEMF(400))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := bandPlan(doc.cmds, Matrix{1, 0, 0, 1, 0, 0}); !ok {
		t.Fatal("the test picture should be drawn in bands")
	}
	oldPar := oneimage.Parallelism()
	defer oneimage.SetParallelism(oldPar)
	var got [2]*oneimage.Pixmap
	for i, par := range []int{1, 4} {
		oneimage.SetParallelism(par)
		pm, err := doc.Render(WithRenderSize(500, 380))
		if err != nil {
			t.Fatal(err)
		}
		got[i] = pm
	}
	if !bytes.Equal(got[0].Pix8, got[1].Pix8) {
		diff, maxd := 0, 0
		for i := range got[0].Pix8 {
			d := int(got[0].Pix8[i]) - int(got[1].Pix8[i])
			if d != 0 {
				diff++
				maxd = max(maxd, max(d, -d))
			}
		}
		t.Fatalf("%d samples differ, by up to %d", diff, maxd)
	}
}

// The prepared path takes the same picture and gives the pixels of the banded
// replay to within one level (the banded replay shifts coordinates by its
// first row, the prepared path does not), whatever the number of goroutines.
func TestPreparedRenderMatchesBandedReplay(t *testing.T) {
	doc, err := Parse(bandEMF(400))
	if err != nil {
		t.Fatal(err)
	}
	r := &renderer{pm: oneimage.NewPixmap(image.Rect(0, 0, 500, 380), oneimage.NRGBA8), base: Matrix{1, 0, 0, 1, 0, 0}, cfg: &renderConfig{}}
	if _, ok := r.planPrepared(doc.cmds); !ok {
		t.Fatal("the test picture should be drawn by the prepared path")
	}
	oldPar := oneimage.Parallelism()
	defer oneimage.SetParallelism(oldPar)
	var got [3]*oneimage.Pixmap
	for i, mode := range []struct {
		par      int
		prepared bool
	}{{1, true}, {8, true}, {4, false}} {
		oneimage.SetParallelism(mode.par)
		renderNoPrepared = !mode.prepared
		pm, err := doc.Render(WithRenderSize(500, 380))
		renderNoPrepared = false
		if err != nil {
			t.Fatal(err)
		}
		got[i] = pm
	}
	if !bytes.Equal(got[0].Pix8, got[1].Pix8) {
		t.Fatal("the prepared render depends on the number of goroutines")
	}
	diff := 0
	for i := range got[0].Pix8 {
		d := int(got[0].Pix8[i]) - int(got[2].Pix8[i])
		if d < -1 || d > 1 {
			t.Fatalf("sample %d differs from the banded replay by %d", i, d)
		}
		if d != 0 {
			diff++
		}
	}
	if diff*200 > len(got[0].Pix8) {
		t.Fatalf("%d of %d samples differ from the banded replay", diff, len(got[0].Pix8))
	}
}

// Scratch buffers are kept between renders (of other sizes too): a render
// repeated after others gives the same pixels as the first one.
func TestPreparedRenderAfterOtherRenders(t *testing.T) {
	doc, err := Parse(bandEMF(300))
	if err != nil {
		t.Fatal(err)
	}
	oldPar := oneimage.Parallelism()
	defer oneimage.SetParallelism(oldPar)
	for _, par := range []int{1, 4} {
		oneimage.SetParallelism(par)
		first, err := doc.Render(WithRenderSize(500, 380))
		if err != nil {
			t.Fatal(err)
		}
		for _, sz := range [][2]int{{2000, 100}, {90, 70}, {700, 500}} {
			if _, err := doc.Render(WithRenderSize(sz[0], sz[1])); err != nil {
				t.Fatal(err)
			}
		}
		again, err := doc.Render(WithRenderSize(500, 380))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first.Pix8, again.Pix8) {
			t.Fatalf("parallelism %d: a render after other renders differs from the first", par)
		}
	}
}

// boundsUnder is the bounds of the mapped path without building it.
func TestBoundsUnderMatchesTransform(t *testing.T) {
	p := ellipseFigure(Rect{Left: -5, Top: 3, Right: 40, Bottom: 90})
	for _, m := range []Matrix{{1, 0, 0, 1, 0, 0}, {2, 0.5, -1, 3, 7, -9}, {-1, 0, 0, -1, 4, 4}} {
		if got, want := p.boundsUnder(m), p.Transform(m).Bounds(); got != want {
			t.Fatalf("matrix %v: bounds %v, want %v", m, got, want)
		}
	}
	if (Outline{}).boundsUnder(Matrix{1, 0, 0, 1, 0, 0}) != (Rect{}) {
		t.Fatal("an empty path has empty bounds")
	}
}
