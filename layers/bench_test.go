package layers

import (
	"image"
	"image/color"
	"recursiveai.org/go/oneimage"
	"testing"
)

// layerBenchDoc builds a document of n full-size 50% layers over a w by h
// canvas, each filled with noise.
func layerBenchDoc(tb testing.TB, w, h, n int) (*Document, []*PixelLayer) {
	tb.Helper()
	d, err := NewDocument(w, h, DocumentOptions{})
	if err != nil {
		tb.Fatal(err)
	}
	var layers []*PixelLayer
	for i := 0; i < n; i++ {
		l, err := d.NewPixelLayer("l", w, h, 0, 0)
		if err != nil {
			tb.Fatal(err)
		}
		// Opaque noise: a different colour in every pixel, so no tile is uniform.
		px := l.Pixels().Pix8
		x := uint32(2463534242 + i*7919)
		for j := 0; j < len(px); j += 4 {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			px[j], px[j+1], px[j+2], px[j+3] = uint8(x), uint8(x>>8), uint8(x>>16), 255
		}
		l.SetOpacity(0.5)
		if err := d.Root().Add(l); err != nil {
			tb.Fatal(err)
		}
		layers = append(layers, l)
	}
	return d, layers
}

// BenchmarkLayerFlatten10 flattens ten 24 MP noise layers with every tile
// recomputed (the cache is off).
func BenchmarkLayerFlatten10(b *testing.B) {
	d, _ := layerBenchDoc(b, 6000, 4000, 10)
	d.cache.budget = -1
	sn := d.Snapshot()
	pm, err := sn.RenderRegion(image.Rect(0, 0, 600, 400))
	if err != nil || pm.Pix8[3] != 255 {
		b.Fatal("render check failed", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := sn.Render(); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkLayerStrokeRecompute strokes one layer of a 20-layer 24 MP
// document and renders a 512 by 512 viewport again; only the tiles the
// stroke touched are recomputed.
func BenchmarkLayerStrokeRecompute(b *testing.B) {
	d, layers := layerBenchDoc(b, 6000, 4000, 20)
	view := image.Rect(2000, 1500, 2512, 2012)
	if _, err := d.RenderRegion(view); err != nil {
		b.Fatal(err)
	}
	path, _ := oneimage.ParsePath("M2100 1600 L2400 1900")
	pen := oneimage.SolidPen(color.NRGBA{255, 0, 0, 255}, 6)
	before := d.Stats()
	if err := layers[7].StrokePath(pen, path); err != nil {
		b.Fatal(err)
	}
	if _, err := d.RenderRegion(view); err != nil {
		b.Fatal(err)
	}
	st := d.Stats()
	// a 300 px diagonal crosses at most 3 x 3 tiles of 128 px
	if st.TilesComputed-before.TilesComputed > 9 {
		b.Fatalf("a stroke recomputed %d tiles", st.TilesComputed-before.TilesComputed)
	}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		i++
		path, _ := oneimage.ParsePath("M2100 1600 L2400 1900")
		_ = i
		if err := layers[7].StrokePath(pen, path); err != nil {
			b.Fatal(err)
		}
		if _, err := d.RenderRegion(view); err != nil {
			b.Fatal(err)
		}
	}
}
