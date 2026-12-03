package layers

import (
	"bytes"
	"image"
	"image/color"
	"math/rand"
	"testing"

	"recursiveai.org/go/oneimage"
)

// The byte tile path must give the bytes of the float path for every mix of
// alpha, opacity and background.
func TestFast8EqualsFloatPath(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 6; round++ {
		w, h := 300, 140
		d, layers := layerBenchDoc(t, w, h, 5)
		for i, l := range layers {
			px := l.Pixels().Pix8
			switch i % 3 {
			case 0: // noise with random alpha
				rng.Read(px)
			case 1: // noise, constant alpha
				rng.Read(px)
				for j := 3; j < len(px); j += 4 {
					px[j] = uint8(100 + round*20)
				}
			}
			l.SetOpacity(0.2 + 0.15*float64(i) + 0.01*float64(round))
		}
		var got [2][]byte
		for k := range got {
			layersNoFast8 = k == 1
			d.cache.budget = -1
			pm, err := d.Snapshot().Render()
			layersNoFast8 = false
			if err != nil {
				t.Fatal(err)
			}
			got[k] = pm.Pix8
		}
		if !bytes.Equal(got[0], got[1]) {
			t.Fatalf("round %d: byte path differs from float path", round)
		}
	}
}

// BenchmarkFast8Row times the byte blend on cache-resident rows.
func BenchmarkFast8Row(b *testing.B) {
	rng := rand.New(rand.NewSource(3))
	src := make([]uint8, 128*4)
	dst := make([]uint8, 128*4)
	rng.Read(src)
	rng.Read(dst)
	for i := 3; i < len(src); i += 4 {
		src[i], dst[i] = 255, 255
	}
	var st l8state
	b.SetBytes(128)
	for b.Loop() {
		st.row(dst, src, 0.5)
	}
}

// A layer with no fill opacity still draws its style, so such a document
// must not take the byte path.
func TestFast8RejectsStyledLayerWithoutFill(t *testing.T) {
	d, ls := layerBenchDoc(t, 64, 64, 2)
	ls[1].SetFillOpacity(0)
	if err := ls[1].SetStyle(&LayerStyle{Effects: []LayerEffect{NewColorOverlay()}}); err != nil {
		t.Fatal(err)
	}
	c := &lctx{sn: d.Snapshot()}
	if c.fast8Eligible() {
		t.Fatal("a styled layer with zero fill opacity was taken for the byte path")
	}
}

// A stack of opaque layers takes the fused pass. Its weights have 20 fractional
// bits where the float path has float32 noise, so a result may land on the
// other side of a rounding boundary: one level at most, and rarely. A row
// holding a translucent pixel is drawn by the general path and is exact.
func TestFusedPassWithinOneLevel(t *testing.T) {
	for _, opaqueBG := range []bool{false, true} {
		w, h := 301, 131
		d, layers := layerBenchDoc(t, w, h, 9)
		for i, l := range layers {
			l.SetOpacity([]float64{1, 0.5, 0.9, 0.3, 0.75, 0.5, 0.2, 0.62, 0.99}[i])
		}
		// one row with a translucent pixel in the last layer
		layers[8].Pixels().Pix8[(40*w+100)*4+3] = 90
		if opaqueBG {
			d.SetBackground(color.NRGBA{20, 120, 220, 255})
		}
		sn := d.Snapshot()
		tr := image.Rect(0, 0, 128, 128)
		c := &lctx{sn: sn, rect: tr, w: 128, h: 128}
		if _, ok := c.fusedPlan(tr, [4]uint8{}); !ok {
			t.Fatal("the fused pass does not apply to a stack of opaque layers")
		}
		var got [2]*oneimage.Pixmap
		for k := range got {
			layersNoFast8 = k == 1
			d.cache.budget = -1
			pm, err := d.Snapshot().Render()
			layersNoFast8 = false
			if err != nil {
				t.Fatal(err)
			}
			got[k] = pm
		}
		diff := 0
		for i := range got[0].Pix8 {
			dv := int(got[0].Pix8[i]) - int(got[1].Pix8[i])
			if dv < -1 || dv > 1 {
				t.Fatalf("bg opaque %v: byte %d differs by %d", opaqueBG, i, dv)
			}
			if dv != 0 {
				diff++
			}
			if i%4 == 3 && dv != 0 {
				t.Fatalf("alpha differs at %d", i)
			}
		}
		if diff*100 > len(got[0].Pix8) {
			t.Fatalf("bg opaque %v: %d of %d bytes differ", opaqueBG, diff, len(got[0].Pix8))
		}
		// the translucent pixel's row (row 40 of the first tile) is exact
		row := 40 * got[0].Stride
		if !bytes.Equal(got[0].Pix8[row:row+128*4], got[1].Pix8[row:row+128*4]) {
			t.Fatalf("bg opaque %v: a row with a translucent pixel differs", opaqueBG)
		}
	}
}

// A layer with a weight under 1/16 is left to the general path.
func TestFusedPlanRefusesFaintLayers(t *testing.T) {
	d, layers := layerBenchDoc(t, 64, 64, 3)
	layers[1].SetOpacity(0.02)
	c := &lctx{sn: d.Snapshot(), rect: image.Rect(0, 0, 64, 64), w: 64, h: 64}
	if _, ok := c.fusedPlan(image.Rect(0, 0, 64, 64), [4]uint8{}); ok {
		t.Fatal("a layer at 2% opacity took the fused pass")
	}
}

// A stack whose later layers weigh enough is drawn as one weighted sum, in
// full-width bands. The sum stays within one level of the layer-by-layer
// float path, and a band gives the bytes of the tiles it cuts across (a
// region narrower than two tiles is drawn tile by tile).
func TestFusedSumAndBands(t *testing.T) {
	for seed, ops := range [][]float64{
		{1, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5},
		{1, 0.7, 0.9, 0.55, 0.65, 0.8, 0.5, 0.6, 0.95, 0.5, 0.5},
		{0.6, 0.5, 0.75},
	} {
		w, h := 301, 70
		d, layers := layerBenchDoc(t, w, h, len(ops))
		for i, l := range layers {
			l.SetOpacity(ops[i])
			px := l.Pixels().Pix8
			for j := 3; j < len(px); j += 4 {
				px[j] = 255
			}
		}
		if seed == 1 {
			d.SetBackground(color.NRGBA{20, 120, 220, 255})
		}
		sn := d.Snapshot()
		tr := image.Rect(0, 0, w, 4)
		c := &lctx{sn: sn, rect: tr, w: w, h: 4}
		plan, ok := c.fusedPlan(tr, sn.background8())
		if !ok || !plan.sum {
			t.Fatalf("stack %d: the weighted sum does not apply", seed)
		}
		var got [2]*oneimage.Pixmap
		for k := range got {
			layersNoFast8 = k == 1
			d.cache.budget = -1
			pm, err := d.Snapshot().Render()
			layersNoFast8 = false
			if err != nil {
				t.Fatal(err)
			}
			got[k] = pm
		}
		for i := range got[0].Pix8 {
			if dv := int(got[0].Pix8[i]) - int(got[1].Pix8[i]); dv < -1 || dv > 1 {
				t.Fatalf("stack %d: byte %d differs by %d", seed, i, dv)
			}
		}
		// the same pixels drawn tile by tile
		d.cache.budget = -1
		for x := 0; x < w; x += layerTile {
			r := image.Rect(x, 0, min(x+layerTile, w), h)
			pm, err := d.Snapshot().RenderRegion(r)
			if err != nil {
				t.Fatal(err)
			}
			for y := 0; y < h; y++ {
				a := pm.Pix8[y*pm.Stride : y*pm.Stride+r.Dx()*4]
				b := got[0].Pix8[y*got[0].Stride+x*4 : y*got[0].Stride+x*4+r.Dx()*4]
				if !bytes.Equal(a, b) {
					t.Fatalf("stack %d: tile column %d differs from the band at row %d", seed, x, y)
				}
			}
		}
	}
}

// Faint layers keep a stack off the weighted sum: the roundings between
// layers then matter more than the sum can promise.
func TestFusedSumRefusesLongFaintStacks(t *testing.T) {
	d, layers := layerBenchDoc(t, 64, 64, 12)
	for _, l := range layers {
		l.SetOpacity(0.1)
	}
	sn := d.Snapshot()
	c := &lctx{sn: sn, rect: image.Rect(0, 0, 64, 64), w: 64, h: 64}
	if plan, ok := c.fusedPlan(image.Rect(0, 0, 64, 64), sn.background8()); ok && plan.sum {
		t.Fatal("twelve faint layers were drawn as one weighted sum")
	}
}
