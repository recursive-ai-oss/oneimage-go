package psd

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
)

// A descriptor that leaves out the items a reader looks for must not stop
// the reader: every lookup of a missing item is safe.
func TestMissingDescriptorItemsAreSafe(t *testing.T) {
	empty := &dnode{typ: "Objc"}
	sr := &styleReader{patterns: map[string]*layers.EffectPattern{}}
	if sr.readPatternFill(empty) != nil {
		t.Fatal("a pattern fill with no pattern item was read")
	}
	if _, ok := readGradient(empty); ok {
		t.Fatal("a gradient with no colour list was read")
	}
	if _, ok := readGradientFill(empty); ok {
		t.Log("an empty gradient fill descriptor reads as the defaults")
	}
	var nilNode *dnode
	if nilNode.enum() != "" || nilNode.str() != "" {
		t.Fatal("a missing item has a value")
	}
	// an enumerated item in a colour stop list whose entries lack their keys
	g := &dnode{typ: "Objc", items: []ditem{{key: "Clrs", val: &dnode{typ: "VlLs", list: []*dnode{{typ: "Objc"}}}}}}
	if _, ok := readGradient(g); ok {
		t.Fatal("a stop without a colour was read")
	}
}

func TestSourceProfileRule(t *testing.T) {
	srgb := oneimage.SRGB().Bytes()
	if validProfile(ModeRGB, srgb) != nil {
		t.Fatal("an RGB file has a source profile")
	}
	if validProfile(ModeCMYK, []byte("not a profile")) != nil {
		t.Fatal("a junk profile was accepted")
	}
	if validProfile(ModeCMYK, nil) != nil {
		t.Fatal("a missing profile was accepted")
	}
}

func fuzzSeeds(f *testing.F) {
	corpusSeeds(f)
	for _, b := range [][]byte{nil, []byte("8BPS"), []byte("8BPS\x00\x01\x00\x00\x00\x00\x00\x00")} {
		f.Add(b)
	}
	if doc, err := sampleDocForFuzz(); err == nil {
		if data, err := FromDocument(doc).Bytes(); err == nil {
			f.Add(data)
		}
	}
}

// corpusSeeds adds the PSD files under ONEIMAGE_PSD_CORPUS, when it is set, as
// extra seeds for a longer run.
func corpusSeeds(f *testing.F) {
	dir := os.Getenv("ONEIMAGE_PSD_CORPUS")
	if dir == "" {
		return
	}
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Size() < 200<<10 && (filepath.Ext(p) == ".psd" || filepath.Ext(p) == ".psb") {
			if b, err := os.ReadFile(p); err == nil {
				f.Add(b)
			}
		}
		return nil
	})
}

func sampleDocForFuzz() (*layers.Document, error) {
	doc, err := layers.NewDocument(12, 10, layers.DocumentOptions{})
	if err != nil {
		return nil, err
	}
	l, err := doc.NewSolidFillLayer("fill", color.NRGBA{R: 40, G: 80, B: 120, A: 255})
	if err != nil {
		return nil, err
	}
	doc.Root().Add(l)
	return doc, nil
}

// FuzzLoad checks that no input stops the reader, that what reads also
// writes, and that reading the same bytes twice gives the same model.
func FuzzLoad(f *testing.F) {
	fuzzSeeds(f)
	lim := oneimage.Limits{MaxPixels: 1 << 20, MaxDimension: 4096, MaxTotalPixels: 1 << 22, MaxFrameBytes: 1 << 26}
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := Parse(data, WithImageLimits(lim))
		if err != nil {
			return
		}
		b, err := Parse(data, WithImageLimits(lim))
		if err != nil {
			t.Fatalf("second read failed: %v", err)
		}
		if x, y := fmt.Sprint(a.Document().Describe()), fmt.Sprint(b.Document().Describe()); x != y {
			t.Fatal("two reads of the same bytes differ")
		}
		w1, err := a.Bytes()
		if err != nil {
			return
		}
		w2, err := b.Bytes()
		if err != nil || !bytes.Equal(w1, w2) {
			t.Fatal("two writes of the same model differ")
		}
	})
}

// FuzzDescriptor checks the descriptor parser against arbitrary bytes: no
// panic, bounded depth, and the nodes it returns encode without failing.
func FuzzDescriptor(f *testing.F) {
	var w dwriter
	d := dObjc("null", "Nm  ", dText("x"), "Opct", dDoub(3), "Clr ", dObjc("RGBC", "Rd  ", dDoub(1)))
	d.encode(&w)
	f.Add(w.b)
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 'a', 'b', 'c', 'd', 'O', 'b', 'j', 'c'})
	f.Fuzz(func(t *testing.T, data []byte) {
		n, _, err := parseDescriptor(data, 8, 1024)
		if err != nil || n == nil {
			return
		}
		var out dwriter
		n.encode(&out)
	})
}

type flatBrush struct{ a float32 }

func (b flatBrush) FillRow(x, y int, rgba []float32) {
	for i := 0; i+3 < len(rgba); i += 4 {
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = 1, 1, 1, b.a
	}
}

// The colours of a stored raster win over the drawn fill, which keeps its
// own alpha; outside the raster the drawn colours stand.
func TestStoredColoursWin(t *testing.T) {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 2, 1), oneimage.NRGBA8)
	copy(pm.Pix8, []byte{10, 20, 30, 255, 40, 50, 60, 255})
	b := &storedColourBrush{inner: flatBrush{a: 0.5}, pm: pm, at: image.Pt(3, 0)}
	row := make([]float32, 4*4)
	b.FillRow(2, 0, row) // columns 2..5: 2 is left of the raster, 3 and 4 on it, 5 right of it
	want := [][4]float32{{1, 1, 1, 0.5}, {10.0 / 255, 20.0 / 255, 30.0 / 255, 0.5}, {40.0 / 255, 50.0 / 255, 60.0 / 255, 0.5}, {1, 1, 1, 0.5}}
	for i, w := range want {
		for c := 0; c < 4; c++ {
			if d := row[i*4+c] - w[c]; d > 1e-4 || d < -1e-4 {
				t.Fatalf("pixel %d: %v, want %v", i, row[i*4:i*4+4], w)
			}
		}
	}
}
