package layers

import (
	"bytes"
	"math/rand"
	"testing"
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
