package layers

import (
	"errors"
	"image"
	"image/color"
	"math"
	"math/rand"
	"recursiveai.org/go/oneimage"
	"testing"
)

// layerTestPixels returns a w by h NRGBA8 pixmap of reproducible noise with
// varied alpha (opaque when opaque is set).
func layerTestPixels(seed int64, w, h int, opaque bool) *oneimage.Pixmap {
	rng := rand.New(rand.NewSource(seed))
	pm := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.NRGBA8)
	for i := 0; i < len(pm.Pix8); i += 4 {
		pm.Pix8[i], pm.Pix8[i+1], pm.Pix8[i+2] = uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256))
		pm.Pix8[i+3] = 255
		if !opaque {
			pm.Pix8[i+3] = uint8(rng.Intn(256))
		}
	}
	return pm
}

func layerTestDoc(t testing.TB, w, h int, opts DocumentOptions) *Document {
	t.Helper()
	d, err := NewDocument(w, h, opts)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func layerTestAdd(t testing.TB, d *Document, g *GroupLayer, name string, pm *oneimage.Pixmap, x, y int) *PixelLayer {
	t.Helper()
	l, err := d.NewPixelLayerFromImage(name, pm, x, y)
	if err != nil {
		t.Fatal(err)
	}
	if g == nil {
		g = d.Root()
	}
	if err := g.Add(l); err != nil {
		t.Fatal(err)
	}
	return l
}

func layerTestRender(t testing.TB, d *Document) *oneimage.Pixmap {
	t.Helper()
	pm, err := d.Snapshot().Render()
	if err != nil {
		t.Fatal(err)
	}
	return pm
}

func layerTestSame(t *testing.T, what string, got, want *oneimage.Pixmap, tol int) {
	t.Helper()
	if got.Rect.Dx() != want.Rect.Dx() || got.Rect.Dy() != want.Rect.Dy() {
		t.Fatalf("%s: size %v, want %v", what, got.Rect, want.Rect)
	}
	worst, bad := 0, 0
	for y := 0; y < got.Rect.Dy(); y++ {
		for x := 0; x < got.Rect.Dx()*4; x++ {
			d := int(got.Pix8[y*got.Stride+x]) - int(want.Pix8[y*want.Stride+x])
			if d < 0 {
				d = -d
			}
			if d > tol {
				bad++
			}
			worst = max(worst, d)
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d samples differ by more than %d (worst %d)", what, bad, tol, worst)
	}
}

// A stack of pixel layers renders to the pixels of the same chain of
// Composite calls (within one level, where float rounding order differs),
// for every blend mode.
func TestLayerStackEqualsCompositeChain(t *testing.T) {
	for m := oneimage.BlendMode(0); m <= lastBlendMode; m++ {
		for _, opaque := range []bool{true, false} {
			d := layerTestDoc(t, 40, 30, DocumentOptions{Background: color.NRGBA{200, 120, 40, 255}})
			base := layerTestPixels(1, 40, 30, opaque)
			over := layerTestPixels(2, 30, 20, false)
			layerTestAdd(t, d, nil, "a", base, 0, 0)
			top := layerTestAdd(t, d, nil, "b", over, 5, 4)
			top.SetBlendMode(m)
			top.SetOpacity(0.7)
			bg := oneimage.NewPixmap(image.Rect(0, 0, 40, 30), oneimage.NRGBA8)
			for i := 0; i < len(bg.Pix8); i += 4 {
				bg.Pix8[i], bg.Pix8[i+1], bg.Pix8[i+2], bg.Pix8[i+3] = 200, 120, 40, 255
			}
			chain, err := oneimage.Apply(oneimage.NewImage(bg), oneimage.Composite(oneimage.NewImage(base), 0, 0), oneimage.Composite(oneimage.NewImage(over), 5, 4, oneimage.WithBlend(m), oneimage.WithOpacity(0.7)))
			if err != nil {
				t.Fatal(err)
			}
			layerTestSame(t, m.String(), layerTestRender(t, d), oneimage.FromImage(chain.Frames[0].Image), 1)
		}
	}
}

func TestLayerPassThroughAndIsolatedGroups(t *testing.T) {
	build := func(pass bool, grouped bool) *oneimage.Pixmap {
		d := layerTestDoc(t, 24, 16, DocumentOptions{})
		layerTestAdd(t, d, nil, "base", layerTestPixels(3, 24, 16, true), 0, 0)
		parent := d.Root()
		if grouped {
			g := d.NewGroup("g", pass)
			d.Root().Add(g)
			parent = g
		}
		c := layerTestAdd(t, d, parent, "child", layerTestPixels(4, 24, 16, false), 0, 0)
		c.SetBlendMode(oneimage.BlendMultiply)
		return layerTestRender(t, d)
	}
	layerTestSame(t, "pass-through at full strength equals ungrouped", build(true, true), build(true, false), 0)
	iso, plain := build(false, true), build(true, false)
	differs := false
	for i := range iso.Pix8 {
		differs = differs || iso.Pix8[i] != plain.Pix8[i]
	}
	if !differs {
		t.Error("an isolated multiply child should not see the backdrop")
	}
}

func TestLayerPassThroughOpacityMixesBackdrop(t *testing.T) {
	d := layerTestDoc(t, 4, 4, DocumentOptions{})
	d.Root().Add(mustLayer(d.NewSolidFillLayer("base", color.NRGBA{100, 100, 100, 255})))
	g := d.NewGroup("g", true)
	g.SetOpacity(0.5)
	d.Root().Add(g)
	g.Add(mustLayer(d.NewSolidFillLayer("f", color.NRGBA{200, 0, 0, 255})))
	px := layerTestRender(t, d).Pix8
	if px[0] != 150 || px[1] != 50 {
		t.Errorf("half of a red group over gray = %v, want 150 50 ..", px[:4])
	}
}

func mustLayer[T Layer](l T, err error) T {
	if err != nil {
		panic(err)
	}
	return l
}

func TestLayerMaskDensityAndOutsideValue(t *testing.T) {
	d := layerTestDoc(t, 8, 1, DocumentOptions{})
	d.Root().Add(mustLayer(d.NewSolidFillLayer("base", color.NRGBA{0, 0, 0, 255})))
	l := layerTestAdd(t, d, nil, "w", solidPixmap(8, 1, color.NRGBA{255, 255, 255, 255}), 0, 0)
	m, _ := NewLayerMask(image.Rect(0, 0, 4, 1), false)
	m.Pixels().Pix8[0], m.Pixels().Pix8[1] = 255, 128
	l.SetMask(m)
	px := layerTestRender(t, d).Pix8
	if px[0] != 255 || px[4] != 128 || px[8] != 0 || px[28] != 0 {
		t.Errorf("mask pixels %d %d %d %d, want 255 128 0 0", px[0], px[4], px[8], px[28])
	}
	m.SetDensity(0.5)
	m.SetOutsideValue(255)
	px = layerTestRender(t, d).Pix8
	if px[8] != 128 || px[28] != 255 { // 255(1-d)+d*0 and the outside value
		t.Errorf("density 0.5: %d %d, want 128 255", px[8], px[28])
	}
	m.SetEnabled(false)
	if px = layerTestRender(t, d).Pix8; px[8] != 255 {
		t.Errorf("a disabled mask changed pixels: %d", px[8])
	}
}

func solidPixmap(w, h int, c color.NRGBA) *oneimage.Pixmap {
	pm := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.NRGBA8)
	for i := 0; i < len(pm.Pix8); i += 4 {
		pm.Pix8[i], pm.Pix8[i+1], pm.Pix8[i+2], pm.Pix8[i+3] = c.R, c.G, c.B, c.A
	}
	return pm
}

func TestLayerClipToBelow(t *testing.T) {
	d := layerTestDoc(t, 8, 1, DocumentOptions{})
	d.Root().Add(mustLayer(d.NewSolidFillLayer("bg", color.NRGBA{0, 0, 0, 255})))
	base := layerTestAdd(t, d, nil, "base", solidPixmap(4, 1, color.NRGBA{100, 100, 100, 255}), 0, 0)
	clipped := layerTestAdd(t, d, nil, "clipped", solidPixmap(8, 1, color.NRGBA{255, 0, 0, 255}), 0, 0)
	clipped.SetClipToBelow(true)
	px := layerTestRender(t, d).Pix8
	if px[0] != 255 || px[16] != 0 {
		t.Errorf("clipped layer: inside %v outside %v", px[:4], px[16:20])
	}
	base.SetVisible(false)
	if px = layerTestRender(t, d).Pix8; px[0] != 0 || px[4] != 0 {
		t.Errorf("a hidden base must hide what is clipped to it: %v", px[:4])
	}
	// no base: after an adjustment layer the flag is ignored
	d2 := layerTestDoc(t, 4, 1, DocumentOptions{})
	d2.Root().Add(mustLayer(d2.NewAdjustmentLayer("adj", oneimage.Invert())))
	c2 := layerTestAdd(t, d2, nil, "c", solidPixmap(4, 1, color.NRGBA{9, 9, 9, 255}), 0, 0)
	c2.SetClipToBelow(true)
	if px = layerTestRender(t, d2).Pix8; px[0] != 9 {
		t.Errorf("a clipped layer without a base is ordinary: %v", px[:4])
	}
}

// An adjustment that changes alpha (a colour matrix with an alpha column)
// keeps the alpha it computes; it used to be overwritten with the backdrop's.
func TestLayerAdjustmentMayChangeAlpha(t *testing.T) {
	d := layerTestDoc(t, 2, 1, DocumentOptions{})
	d.Root().Add(mustLayer(d.NewSolidFillLayer("bg", color.NRGBA{100, 100, 100, 255})))
	var m oneimage.ColorMatrix
	m[0], m[5], m[10], m[15] = 1, 1, 1, 0.5 // row 1..4 diagonal; alpha scaled in the 4th row below
	m = oneimage.ColorMatrixOpacity(0.5)
	d.Root().Add(mustLayer(d.NewAdjustmentLayer("a", oneimage.ApplyColorMatrix(m))))
	if px := layerTestRender(t, d).Pix8; px[3] != 128 {
		t.Errorf("alpha after an opacity matrix = %d, want 128", px[3])
	}
}

func TestLayerSnapshotKeepsEarlierState(t *testing.T) {
	d := layerTestDoc(t, 8, 8, DocumentOptions{})
	l := layerTestAdd(t, d, nil, "a", solidPixmap(8, 8, color.NRGBA{10, 20, 30, 255}), 0, 0)
	sn := d.Snapshot()
	l.Edit(image.Rectangle{}, func(p *oneimage.Pixmap) error { return p.FillColor(color.NRGBA{200, 0, 0, 255}) })
	l.SetOpacity(0.5)
	before, _ := sn.Render()
	after := layerTestRender(t, d)
	if before.Pix8[0] != 10 || after.Pix8[0] == 10 {
		t.Errorf("snapshot sees %d (want 10), document sees %d", before.Pix8[0], after.Pix8[0])
	}
}

// Editing one layer recomputes only the tiles it touched; a region render
// equals the same pixels of a whole render.
func TestLayerDirtyTilesAndRegions(t *testing.T) {
	d := layerTestDoc(t, 512, 384, DocumentOptions{})
	var top *PixelLayer
	for i := 0; i < 4; i++ {
		top = layerTestAdd(t, d, nil, "l", layerTestPixels(int64(i), 512, 384, false), 0, 0)
	}
	whole := layerTestRender(t, d)
	s0 := d.Stats()
	if s0.TilesComputed != 12 {
		t.Fatalf("first render computed %d tiles, want 12", s0.TilesComputed)
	}
	layerTestRender(t, d)
	if s := d.Stats(); s.TilesComputed != 12 || s.TilesReused != 12 {
		t.Errorf("second render: %+v, want everything reused", s)
	}
	line, _ := oneimage.ParsePath("M10 10 L100 20")
	if err := top.StrokePath(oneimage.SolidPen(color.NRGBA{255, 0, 0, 255}, 3), line); err != nil {
		t.Fatal(err)
	}
	after := layerTestRender(t, d)
	if got := d.Stats().TilesComputed - 12; got != 1 {
		t.Errorf("a stroke inside one tile recomputed %d tiles", got)
	}
	fresh := layerTestDoc(t, 512, 384, DocumentOptions{RenderCacheBytes: -1})
	for i := 0; i < 3; i++ {
		layerTestAdd(t, fresh, nil, "l", layerTestPixels(int64(i), 512, 384, false), 0, 0)
	}
	layerTestAdd(t, fresh, nil, "top", top.Pixels(), 0, 0)
	layerTestSame(t, "cached after edit equals a fresh render", after, layerTestRender(t, fresh), 0)
	region, err := d.RenderRegion(image.Rect(100, 50, 400, 300))
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 250; y++ {
		for x := 0; x < 1200; x++ {
			if region.Pix8[y*region.Stride+x] != after.Pix8[(y+50)*after.Stride+100*4+x] {
				t.Fatalf("region differs from the whole render at row %d", y)
			}
		}
	}
	_ = whole
}

func TestLayerSpillSamePixels(t *testing.T) {
	build := func(o *SpillOptions) *oneimage.Pixmap {
		d := layerTestDoc(t, 300, 200, DocumentOptions{Spill: o, RenderCacheBytes: 4096})
		for i := 0; i < 5; i++ {
			l := layerTestAdd(t, d, nil, "l", layerTestPixels(int64(i), 300, 200, i == 0), 0, 0)
			l.SetBlendMode(oneimage.BlendMode(i))
			l.Flush()
		}
		return layerTestRender(t, d)
	}
	plain := build(nil)
	layerTestSame(t, "spill to memory", build(&SpillOptions{BudgetBytes: 100000}), plain, 0)
	f := &spillTestFile{}
	layerTestSame(t, "spill to a file", build(&SpillOptions{BudgetBytes: 100000, File: f}), plain, 0)
	if len(f.data) == 0 {
		t.Error("nothing was written to the spill file")
	}
}

type spillTestFile struct{ data []byte }

func (f *spillTestFile) WriteAt(p []byte, off int64) (int, error) {
	if need := int(off) + len(p); need > len(f.data) {
		f.data = append(f.data, make([]byte, need-len(f.data))...)
	}
	copy(f.data[off:], p)
	return len(p), nil
}

func (f *spillTestFile) ReadAt(p []byte, off int64) (int, error) {
	return copy(p, f.data[off:]), nil
}

func TestLayerModelLimitsAndErrors(t *testing.T) {
	d := layerTestDoc(t, 4, 4, DocumentOptions{})
	other := layerTestDoc(t, 4, 4, DocumentOptions{})
	g := d.NewGroup("g", true)
	if err := d.Root().Add(g); err != nil {
		t.Fatal(err)
	}
	if err := g.Add(g); !errors.Is(err, ErrLayer) {
		t.Errorf("a group in itself: %v", err)
	}
	if err := g.Add(other.NewGroup("x", true)); !errors.Is(err, ErrLayer) {
		t.Errorf("a foreign layer: %v", err)
	}
	if err := g.Insert(5, d.NewGroup("y", true)); !errors.Is(err, ErrLayer) {
		t.Errorf("index out of range: %v", err)
	}
	cur := g
	var err error
	for i := 0; i < MaxGroupDepth+2 && err == nil; i++ {
		n := d.NewGroup("n", true)
		if err = cur.Add(n); err == nil {
			cur = n
		}
	}
	var le *oneimage.LimitError
	if !errors.As(err, &le) || !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("nesting past the cap gave %v", err)
	}
	g.SetOpacity(1.5)
	if g.Opacity() != 1 {
		t.Errorf("opacity 1.5 is clamped to 1, got %v", g.Opacity())
	}
	g.SetOpacity(-3)
	g.SetOpacity(math.NaN())
	if g.Opacity() != 0 {
		t.Errorf("opacity -3 is clamped to 0 and NaN ignored, got %v", g.Opacity())
	}
	g.SetOpacity(1)
	if _, err := NewDocument(0, 5, DocumentOptions{}); !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("empty document: %v", err)
	}
	if err := d.Root().Remove(g); err != nil {
		t.Fatal(err)
	}
	if g.Parent() != nil {
		t.Error("removed layer still has a parent")
	}
}

func TestLayerFormats(t *testing.T) {
	for _, f := range []oneimage.PixelFormat{oneimage.NRGBA16, oneimage.NRGBAF32} {
		d := layerTestDoc(t, 6, 2, DocumentOptions{Format: f, Background: color.NRGBA{10, 20, 30, 255}})
		d.Root().Add(mustLayer(d.NewSolidFillLayer("f", color.NRGBA{255, 255, 255, 255})))
		l, _ := d.Root().Layers()[0], 0
		l.SetOpacity(0.5)
		pm, err := d.Snapshot().Render()
		if err != nil || pm.Format != f {
			t.Fatalf("%v: %v %v", f, pm, err)
		}
		c := color.NRGBAModel.Convert(pm.At(0, 0)).(color.NRGBA)
		if c.R < 131 || c.R > 134 {
			t.Errorf("%v: half white over 10 = %d, want about 132", f, c.R)
		}
	}
}

func TestLayerDescribeOrderIsFixed(t *testing.T) {
	d := layerTestDoc(t, 4, 4, DocumentOptions{})
	g := d.NewGroup("g", false)
	d.Root().Add(g)
	l := layerTestAdd(t, d, g, "p", solidPixmap(2, 2, color.NRGBA{1, 2, 3, 255}), 1, 1)
	l.SetBlendMode(oneimage.BlendScreen)
	desc := d.Describe()
	if desc.Kind != "document" || len(desc.Children) != 1 || len(desc.Children[0].Children) != 1 {
		t.Fatalf("description %+v", desc)
	}
	if v, _ := desc.Children[0].Children[0].Param("blend"); v != "screen" {
		t.Errorf("blend = %v", v)
	}
	if v, _ := desc.Children[0].Param("blend"); v != "normal" {
		t.Errorf("isolated group blend = %v", v)
	}
	again := d.Describe()
	for i, p := range desc.Params {
		if again.Params[i] != p {
			t.Error("parameters are not in a fixed order")
		}
	}
}

func TestLayerStyleEffectsStayInsideTheirReach(t *testing.T) {
	d := layerTestDoc(t, 64, 64, DocumentOptions{})
	d.Root().Add(mustLayer(d.NewSolidFillLayer("g", color.NRGBA{210, 210, 210, 255})))
	l := layerTestAdd(t, d, nil, "s", solidPixmap(16, 16, color.NRGBA{60, 80, 100, 255}), 24, 24)
	plain := layerTestRender(t, d)
	for _, e := range []LayerEffect{NewDropShadow(), NewOuterGlow(), NewInnerShadow(), NewInnerGlow(), NewStroke(), NewSatin(), NewBevelEmboss(), NewColorOverlay()} {
		if err := l.SetStyle(&LayerStyle{Effects: []LayerEffect{e}}); err != nil {
			t.Fatal(err)
		}
		styled := layerTestRender(t, d)
		reach := e.reach()
		changed := 0
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				o := y*styled.Stride + x*4
				if styled.Pix8[o] != plain.Pix8[o] {
					changed++
					if x < 24-reach || x >= 40+reach || y < 24-reach || y >= 40+reach {
						t.Fatalf("%s changed (%d,%d) beyond its reach %d", e.EffectKind(), x, y, reach)
					}
				}
			}
		}
		if changed == 0 {
			t.Errorf("%s changed nothing", e.EffectKind())
		}
	}
}

func TestLayerStyleValidation(t *testing.T) {
	bad := NewDropShadow()
	bad.Size = 251
	for _, s := range []*LayerStyle{{Effects: []LayerEffect{bad}}, {Effects: []LayerEffect{nil}}, {Effects: make([]LayerEffect, MaxLayerStyleEffects+1)}} {
		if err := s.Validate(); err == nil {
			t.Errorf("style %v was accepted", s)
		}
	}
}
