package psd_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/psd"
)

func solid(w, h int, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return m
}

// sampleDoc builds a document that touches most of what the format models.
func sampleDoc(t testing.TB) *oneimage.Document {
	t.Helper()
	doc, err := oneimage.NewDocument(48, 40, oneimage.DocumentOptions{})
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	bg, err := doc.NewPixelLayerFromImage("Background", solid(48, 40, color.NRGBA{R: 230, G: 230, B: 230, A: 255}), 0, 0)
	must(err)
	doc.Root().Add(bg)

	box, err := doc.NewPixelLayerFromImage("box", solid(20, 16, color.NRGBA{R: 200, G: 40, B: 30, A: 255}), 10, 8)
	must(err)
	must(box.SetOpacity(204.0 / 255))
	must(box.SetBlendMode(oneimage.BlendMultiply))
	mask, err := oneimage.NewLayerMask(image.Rect(10, 8, 30, 24), true)
	must(err)
	mask.SetFeather(2)
	mask.SetDensity(192.0 / 255)
	must(box.SetMask(mask))
	shadow := oneimage.NewDropShadow()
	shadow.Size, shadow.Spread, shadow.Distance = 5, 0.5, 4
	overlay := oneimage.NewColorOverlay()
	overlay.Color = color.NRGBA{B: 255, A: 255}
	overlay.Opacity = 0.5
	grad := oneimage.NewGradientOverlay(oneimage.NewGradientFill(oneimage.EffectGradient{
		Colors: []oneimage.GradientColorStop{{Location: 0, Midpoint: 0.5, Color: color.NRGBA{A: 255}}, {Location: 1, Midpoint: 0.5, Color: color.NRGBA{R: 255, G: 255, B: 255, A: 255}}},
	}))
	must(box.SetStyle(&oneimage.LayerStyle{Effects: []oneimage.LayerEffect{shadow, overlay, grad}}))
	doc.Root().Add(box)

	grp := doc.NewGroup("group", true)
	tint, err := doc.NewSolidFillLayer("tint", color.NRGBA{G: 120, B: 200, A: 255})
	must(err)
	must(tint.SetOpacity(64.0 / 255))
	grp.Add(tint)
	adj, err := doc.NewAdjustmentLayer("levels", oneimage.Levels(26.0/255, 230.0/255, 1.2, 0, 1))
	must(err)
	grp.Add(adj)
	doc.Root().Add(grp)
	return doc
}

func describe(t testing.TB, d *oneimage.Document) string {
	t.Helper()
	return fmt.Sprintf("%v", d.Describe())
}

func renderBytes(t testing.TB, d *oneimage.Document) []byte {
	t.Helper()
	pm, err := d.RenderRegion(d.Bounds())
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), pm.Pix8...)
}

func TestRoundTripSampleDocument(t *testing.T) {
	doc := sampleDoc(t)
	first, err := psd.FromDocument(doc).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	f, err := psd.Parse(first)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := describe(t, f.Document()), describe(t, doc); got != want {
		t.Fatalf("model changed on read-back:\n got %s\nwant %s", got, want)
	}
	second, err := f.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("second write differs: %d bytes against %d", len(second), len(first))
	}
	g, err := psd.Parse(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(renderBytes(t, g.Document()), renderBytes(t, f.Document())) {
		t.Fatal("render changed across a write and read")
	}
}

// TestRoundTripKitFiles reads, writes and reads every PSD under the directory
// named by ONEIMAGE_PSD_CORPUS; the second write must repeat the first.
func TestRoundTripKitFiles(t *testing.T) {
	dir := os.Getenv("ONEIMAGE_PSD_CORPUS")
	if dir == "" {
		t.Skip("ONEIMAGE_PSD_CORPUS is not set")
	}
	var files []string
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && (filepath.Ext(p) == ".psd" || filepath.Ext(p) == ".psb") {
			files = append(files, p)
		}
		return nil
	})
	n := 0
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := psd.Parse(data)
		if err != nil {
			t.Logf("%s: refused: %v", p, err)
			continue
		}
		w1, err := f.Bytes()
		if err != nil {
			t.Logf("%s: not written: %v", p, err)
			continue
		}
		g, err := psd.Parse(w1)
		if err != nil {
			t.Errorf("%s: written file does not read: %v", p, err)
			continue
		}
		if a, b := describe(t, g.Document()), describe(t, f.Document()); a != b {
			t.Errorf("%s: model differs after write and read", p)
		}
		w2, err := g.Bytes()
		if err != nil || !bytes.Equal(w1, w2) {
			t.Errorf("%s: second write differs (%v)", p, err)
		}
		n++
	}
	t.Logf("%d of %d files round-tripped", n, len(files))
}

// A file that holds an ICC profile in an RGB document keeps it as metadata;
// only a CMYK or Lab file has a source profile.
func TestSourceProfileOnlyForCMYKAndLab(t *testing.T) {
	doc := sampleDoc(t)
	f := psd.FromDocument(doc)
	f.SetProfile(oneimage.SRGB().Bytes())
	data, err := f.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	g, err := psd.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if g.Profile() != nil {
		t.Fatalf("RGB file reports a source profile of %d bytes", len(g.Profile()))
	}
}

func TestMaskFeatherIsGaussian(t *testing.T) {
	doc, _ := oneimage.NewDocument(64, 1, oneimage.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("l", solid(64, 1, color.NRGBA{A: 255}), 0, 0)
	m, _ := oneimage.NewLayerMask(image.Rect(0, 0, 64, 1), false)
	m.Edit(func(p *oneimage.Pixmap) error {
		for x := 32; x < 64; x++ {
			p.Pix8[x] = 255
		}
		return nil
	})
	const sigma = 6.0
	m.SetFeather(sigma)
	l.SetMask(m)
	doc.Root().Add(l)
	pm, err := doc.RenderRegion(doc.Bounds())
	if err != nil {
		t.Fatal(err)
	}
	// reference: a double-precision Gaussian of the step with clamped edges
	for x := 0; x < 64; x++ {
		var sum, wsum float64
		for k := -40; k <= 40; k++ {
			w := math.Exp(-float64(k*k) / (2 * sigma * sigma))
			xx := min(max(x+k, 0), 63)
			v := 0.0
			if xx >= 32 {
				v = 1
			}
			sum += w * v
			wsum += w
		}
		want := sum / wsum * 255
		got := float64(pm.Pix8[x*4+3])
		if d := got - want; d > 1.01 || d < -1.01 {
			t.Fatalf("x=%d: feathered mask %v, Gaussian %.2f", x, got, want)
		}
	}
}

func TestSpreadGrowsBeforeBlur(t *testing.T) {
	doc, _ := oneimage.NewDocument(64, 64, oneimage.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("l", solid(16, 16, color.NRGBA{A: 255}), 24, 24)
	s := oneimage.NewDropShadow()
	s.Distance, s.Size, s.Spread, s.Opacity = 0, 6, 1, 1
	s.Color = color.NRGBA{A: 255}
	l.SetStyle(&oneimage.LayerStyle{Effects: []oneimage.LayerEffect{s}})
	doc.Root().Add(l)
	pm, _ := doc.RenderRegion(doc.Bounds())
	// along the middle row, left of the shape: half strength lies size
	// pixels out from the edge (x = 24 - 6), measured between pixel centres
	row := 32
	at := func(x int) float64 { return float64(pm.Pix8[(row*64+x)*4+3]) }
	if !(at(19) > 127 && at(17) < 128) {
		t.Fatalf("half-strength crossing is not near 5.5 px from the edge: %v %v %v", at(19), at(18), at(17))
	}
}

func TestColourOverlayKeepsAlphaOnce(t *testing.T) {
	doc, _ := oneimage.NewDocument(4, 1, oneimage.DocumentOptions{})
	bg, _ := doc.NewPixelLayerFromImage("bg", solid(4, 1, color.NRGBA{R: 200, G: 200, B: 200, A: 255}), 0, 0)
	half := solid(4, 1, color.NRGBA{R: 255, A: 128})
	l, _ := doc.NewPixelLayerFromImage("l", half, 0, 0)
	o := oneimage.NewColorOverlay()
	o.Color = color.NRGBA{B: 255, A: 255}
	l.SetStyle(&oneimage.LayerStyle{Effects: []oneimage.LayerEffect{o}})
	doc.Root().Add(bg)
	doc.Root().Add(l)
	pm, _ := doc.RenderRegion(doc.Bounds())
	// blue over 200 grey at alpha 128/255, not at its square
	a := 128.0 / 255
	want := 200*(1-a) + 0*a
	if d := float64(pm.Pix8[0]) - want; d > 1.01 || d < -1.01 {
		t.Fatalf("red channel %d, want %.1f", pm.Pix8[0], want)
	}
}

func TestLevelsAndCurvesWriteAndReadBack(t *testing.T) {
	doc, _ := oneimage.NewDocument(8, 8, oneimage.DocumentOptions{})
	bg, _ := doc.NewPixelLayerFromImage("bg", solid(8, 8, color.NRGBA{R: 90, G: 120, B: 200, A: 255}), 0, 0)
	doc.Root().Add(bg)
	ops := []oneimage.Op{
		oneimage.Levels(10.0/255, 240.0/255, 1.5, 0, 1, oneimage.WithChannel(oneimage.ChannelRed)),
		oneimage.Levels(0, 1, 0.8, 5.0/255, 250.0/255),
		oneimage.Curves([]oneimage.Vec2{{X: 0, Y: 0}, {X: 64.0 / 255, Y: 40.0 / 255}, {X: 1, Y: 1}}, oneimage.WithCurveInterpolation(oneimage.CurveNatural)),
	}
	for i, op := range ops {
		l, err := doc.NewAdjustmentLayer(fmt.Sprint("adj", i), op)
		if err != nil {
			t.Fatal(err)
		}
		doc.Root().Add(l)
	}
	first, err := psd.FromDocument(doc).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	f, err := psd.Parse(first)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(renderBytes(t, f.Document()), renderBytes(t, doc)) {
		t.Fatal("render differs after a write and read")
	}
	second, _ := f.Bytes()
	if !bytes.Equal(first, second) {
		t.Fatal("second write differs")
	}
}

func TestPatternIDIsWritten(t *testing.T) {
	doc, _ := oneimage.NewDocument(8, 8, oneimage.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("l", solid(8, 8, color.NRGBA{A: 255}), 0, 0)
	pat := oneimage.EffectPattern{ID: "6b1c0f5e-0d45-4d0e-9b6a-0a0c0d0e0f10", Width: 2, Height: 2,
		RGBA: []uint8{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 9, 9, 9, 255}}
	o := oneimage.NewPatternOverlay(pat)
	l.SetStyle(&oneimage.LayerStyle{Effects: []oneimage.LayerEffect{o}})
	doc.Root().Add(l)
	data, err := psd.FromDocument(doc).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(pat.ID)) {
		t.Fatal("the pattern identifier is not in the file")
	}
	f, err := psd.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := f.Document().FindLayer("l")
	po, _ := got.Style().Effects[0].(*oneimage.PatternOverlay)
	if po == nil || po.Fill.Pattern.ID != pat.ID {
		t.Fatalf("pattern identifier lost: %+v", po)
	}
}

func TestContextCancelled(t *testing.T) {
	f := psd.FromDocument(sampleDoc(t))
	data, err := f.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := psd.ParseContext(ctx, data); !errors.Is(err, context.Canceled) {
		t.Fatalf("Load: %v", err)
	}
	if _, err := psd.ReadContext(ctx, bytes.NewReader(data)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Read: %v", err)
	}
	if _, err := f.BytesContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Bytes: %v", err)
	}
	if err := f.SaveContext(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("Save: %v", err)
	}
	// A live context changes nothing.
	live, err := f.BytesContext(context.Background())
	if err != nil || !bytes.Equal(live, data) {
		t.Fatalf("live context changed the output: %v", err)
	}
	if _, err := psd.ParseContext(context.Background(), data); err != nil {
		t.Fatal(err)
	}
}

// The registered decoder gets the caller's context (the work bound is the
// number of checks it made).
func TestDecodeContextStopsRegisteredDecoder(t *testing.T) {
	data, err := psd.FromDocument(sampleDoc(t)).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	ctx := &tripCtx{Context: context.Background()}
	ctx.n.Store(0)
	_, err = oneimage.DecodeBytesContext(ctx, data)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if got := ctx.calls.Load(); got > 6 {
		t.Errorf("%d checks after cancellation: the decode ran on", got)
	}
	if _, err := oneimage.DecodeBytesContext(context.Background(), data); err != nil {
		t.Errorf("a live context must not change the result: %v", err)
	}
}

type tripCtx struct {
	context.Context
	n     atomic.Int64
	calls atomic.Int64
}

func (c *tripCtx) Err() error {
	if c.calls.Add(1) > c.n.Load() {
		return context.Canceled
	}
	return nil
}
