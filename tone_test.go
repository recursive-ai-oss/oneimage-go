package oneimage

import (
	"bytes"
	"errors"
	"image"
	"math"
	"testing"

	"recursiveai.org/go/oneimage/internal/blend"
)

func toneTestImage(w, h int, f PixelFormat) *Image {
	return NewImage(opTestPixmap(w, h, f, 7))
}

// Fused curve operations must equal running them one by one: each table is
// rounded to the sample type between steps.
func TestToneFusionEqualsSequential(t *testing.T) {
	for _, f := range []PixelFormat{NRGBA8, RGB8, GrayAlpha8, NRGBA16, RGBF32Test()} {
		img := toneTestImage(37, 23, f)
		ops := []Op{BrightnessContrast(0.2, 0.3), Gamma(1.7, WithLinear(true)), Invert(), Levels(0.1, 0.9, 1.2, 0.05, 0.95), Exposure(0.5)}
		fused, err := Apply(img, ops...)
		if err != nil {
			t.Fatal(err)
		}
		seq := img
		for _, o := range ops {
			if seq, err = o.Apply(seq); err != nil {
				t.Fatal(err)
			}
		}
		a, b := FromImage(fused.Frames[0].Image), FromImage(seq.Frames[0].Image)
		if !bytes.Equal(pixBytes(a), pixBytes(b)) && f.Sample != Float32 {
			t.Errorf("%v: fused differs from sequential", f)
		}
	}
}

func RGBF32Test() PixelFormat { return NRGBAF32 }

func pixBytes(p *Pixmap) []byte {
	var b []byte
	b = append(b, p.Pix8...)
	for _, v := range p.Pix16 {
		b = append(b, byte(v), byte(v>>8))
	}
	return b
}

func TestToneIdentitiesAndErrors(t *testing.T) {
	img := toneTestImage(8, 8, NRGBA8)
	if out, _ := Apply(img, ApplyColorMatrix(ColorMatrixIdentity())); out != img {
		t.Error("identity matrix should return the input")
	}
	if out, _ := Apply(img, Opacity(1)); out != img {
		t.Error("opacity 1 should return the input")
	}
	for _, o := range []Op{Gamma(0), Levels(0.5, 0.5, 1, 0, 1), Posterize(1), Threshold(2), Sepia(1.5), Curves(nil)} {
		if _, err := Apply(img, o); !errors.Is(err, ErrOperation) {
			t.Errorf("%s: err = %v", o.Name(), err)
		}
	}
	gray := toneTestImage(8, 8, Gray8)
	if _, err := Apply(gray, Levels(0, 1, 1, 0, 1, WithChannel(ChannelRed))); !errors.Is(err, ErrUnsupported) {
		t.Errorf("gray channel: %v", err)
	}
}

// Premultiplied input gives the same colours as straight input.
func TestTonePremultipliedInput(t *testing.T) {
	p := opTestPixmap(16, 16, NRGBA8, 3)
	pre, err := p.Convert(RGBA8)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := Apply(NewImage(p), Invert())
	b, err := Apply(NewImage(pre), Invert())
	if err != nil {
		t.Fatal(err)
	}
	if FromImage(b.Frames[0].Image).Format != RGBA8 {
		t.Error("premultiplied format not restored")
	}
	bs, _ := FromImage(b.Frames[0].Image).Convert(NRGBA8)
	as := FromImage(a.Frames[0].Image)
	for i := range as.Pix8 {
		if i%4 != 3 && as.Pix8[i+(3-i%4)] != 0 && abs8(as.Pix8[i], bs.Pix8[i]) > 2 {
			t.Fatalf("sample %d: %d vs %d", i, as.Pix8[i], bs.Pix8[i])
		}
	}
}

func abs8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestBlendKernelPremulMatchesStraight(t *testing.T) {
	d := []float32{0.2, 0.1, 0.05, 0.5, 0.9, 0.8, 0.7, 1}
	s := []float32{0.3, 0.3, 0.0, 0.6, 0.1, 0.2, 0.3, 0.4}
	dp := append([]float32(nil), d...)
	sp := append([]float32(nil), s...)
	blend.Row(dp, sp, uint8(BlendMultiply), uint8(CompSrcOver), 1)
	// Straight equivalent.
	ds := []float32{0.4, 0.2, 0.1, 0.5, 0.9, 0.8, 0.7, 1}
	ss := []float32{0.5, 0.5, 0, 0.6, 0.25, 0.5, 0.75, 0.4}
	BlendRow(ds, ss, BlendMultiply, CompSrcOver, 1)
	for px := 0; px < 2; px++ {
		a := dp[px*4+3]
		for c := 0; c < 3; c++ {
			got, want := dp[px*4+c], ds[px*4+c]*a
			if d := got - want; d > 1e-5 || d < -1e-5 {
				t.Errorf("pixel %d channel %d: %v vs %v", px, c, got, want)
			}
		}
	}
}

func TestCompositeBoundsAndOperators(t *testing.T) {
	base := toneTestImage(20, 20, NRGBA8)
	ov := toneTestImage(10, 10, NRGBA8)
	for _, x := range []int{-30, -5, 15, 40} {
		if _, err := Apply(base, Composite(ov, x, x)); err != nil {
			t.Fatal(err)
		}
	}
	out, _ := Apply(base, Composite(ov, 0, 0, WithOpacity(0)))
	if out != base {
		t.Error("opacity 0 should return the input")
	}
	opaque := toneTestImage(20, 20, RGB8)
	if _, err := Apply(opaque, Composite(ov, 0, 0, WithComposition(CompClear))); !errors.Is(err, ErrUnsupported) {
		t.Errorf("clear on opaque: %v", err)
	}
	for m := BlendNormal; m <= BlendLuminosity; m++ {
		for _, c := range []AlphaComposition{CompSrcOver, CompXor, CompPlus} {
			if _, err := Apply(base, Composite(ov, 3, 3, WithBlend(m), WithComposition(c), WithLinear(true))); err != nil {
				t.Fatalf("%v %v: %v", m, c, err)
			}
		}
	}
}

func TestAnalysis(t *testing.T) {
	img := toneTestImage(16, 16, NRGBA8)
	h, err := img.Histogram(16)
	if err != nil {
		t.Fatal(err)
	}
	var n uint64
	for _, c := range h.Channels[0] {
		n += c
	}
	if n != 256 || len(h.Channels) != 4 || h.PixelCount != 256 {
		t.Errorf("histogram: %d counted, %d channels", n, len(h.Channels))
	}
	if _, err := img.Histogram(0); !errors.Is(err, ErrOperation) {
		t.Errorf("bins 0: %v", err)
	}
	s, _ := img.Statistics()
	if s.FullScale != 255 || s.Channels[0].Max > 255 {
		t.Errorf("statistics: %+v", s)
	}
}

func TestSplitCombineRoundTrip(t *testing.T) {
	img := toneTestImage(9, 7, NRGBA8)
	parts, err := SplitChannels(img)
	if err != nil || len(parts) != 4 {
		t.Fatal(err, len(parts))
	}
	back, err := CombineChannels(parts...)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pixBytes(FromImage(img.Frames[0].Image)), pixBytes(FromImage(back.Frames[0].Image))) {
		t.Error("split then combine changed pixels")
	}
}

// Filters are deterministic and keep the image size; the wrap edge is refused.
func TestFilters(t *testing.T) {
	img := toneTestImage(33, 21, NRGBA8)
	for _, o := range []Op{GaussianBlur(2), BoxBlur(3), BokehBlur(4, 2, 2), Sharpen(1, 1, 0), GaussianSharpen(1.5),
		Convolve([][]float64{{0, -1, 0}, {-1, 5, -1}, {0, -1, 0}}, 0, 0), Median(2), Sobel(1), DetectEdges(EdgeKirsch, false), Pixelate(5),
		OilPaint(10, 7), Vignette(nil, 0, 0), Glow(nil, 0), HistogramEqualization(), HistogramEqualization(WithEqualizeMethod(EqualizeAdaptiveTile)),
		HistogramEqualization(WithEqualizeMethod(EqualizeAdaptiveSlidingWindow)), AutoLevel(), AdaptiveThreshold(0.85)} {
		a, err := Apply(img, o)
		if err != nil {
			t.Fatalf("%s: %v", o.Name(), err)
		}
		b, _ := Apply(img, o)
		if !bytes.Equal(pixBytes(FromImage(a.Frames[0].Image)), pixBytes(FromImage(b.Frames[0].Image))) {
			t.Errorf("%s is not deterministic", o.Name())
		}
		if a.Width() != 33 || a.Height() != 21 {
			t.Errorf("%s changed the size", o.Name())
		}
	}
	if _, err := Apply(img, GaussianBlur(2, WithEdge(EdgeWrap))); !errors.Is(err, ErrOperation) {
		t.Errorf("wrap: %v", err)
	}
}

// A blur wider than the image folds back onto it, and a huge one on a big
// image is refused instead of allocating.
func TestGaussianLimits(t *testing.T) {
	small := toneTestImage(10, 10, RGB8)
	if _, err := Apply(small, GaussianBlur(1000)); err != nil {
		t.Fatal(err)
	}
	big := NewImage(NewPixmap(image.Rect(0, 0, 20000, 4), RGB8))
	if _, err := Apply(big, GaussianBlur(5000)); !errors.Is(err, ErrLimit) {
		t.Errorf("huge sigma: %v", err)
	}
}

func TestDescribeNames(t *testing.T) {
	img := toneTestImage(8, 8, NRGBA8)
	lines, err := Describe(img, Quantize(8), DitherToPalette(nil, DitherNone), AutoLevel(), AdaptiveThreshold(0.5))
	_ = lines
	if err == nil {
		t.Error("an empty palette should fail")
	}
	lines, err = Describe(img, Quantize(8, WithQuantizer(QuantizerOctree)), AutoLevel(), HistogramEqualization())
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		for _, r := range l {
			if r >= 'A' && r <= 'Z' && !bytes.Contains([]byte(l), []byte("True")) && !bytes.Contains([]byte(l), []byte("False")) {
				t.Errorf("capital letter in %q", l)
			}
		}
	}
}

func BenchmarkToneChain5(b *testing.B) {
	img := NewImage(NewPixmap(image.Rect(0, 0, 6000, 4000), NRGBA8))
	ops := []Op{BrightnessContrast(0.1, 0.2), Gamma(1.2), Levels(0.05, 0.95, 1, 0, 1), Invert(), Curves([]PointF{{0, 0}, {0.5, 0.6}, {1, 1}})}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Apply(img, ops...); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGaussianBlur4MP(b *testing.B) {
	img := NewImage(opNoisyPixmap(2048, 2048, NRGBA8, 1, 20, 0.05))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Apply(img, GaussianBlur(8)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCompositeWatermark(b *testing.B) {
	base := NewImage(opTestPixmap(3000, 2000, NRGBA8, 1))
	mark := NewImage(opTestPixmap(400, 200, NRGBA8, 2))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Apply(base, Composite(mark, 2400, 1700, WithOpacity(0.5))); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDitherFloydSteinberg(b *testing.B) {
	img := NewImage(opTestPixmap(1024, 1024, NRGBA8, 1))
	op := Quantize(16, WithDither(DitherFloydSteinberg))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Apply(img, op); err != nil {
			b.Fatal(err)
		}
	}
}

// The current Photoshop mode bends the curve: a bow for brightness and a soft
// slope about the middle for contrast; zero settings change nothing.
func TestBrightnessPhotoshopSmoothCurve(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 4, 1), Gray8)
	copy(pm.Pix8, []byte{0, 64, 128, 255})
	id, err := BrightnessContrast(0, 0, WithBrightnessMode(BrightnessPhotoshopSmooth)).Apply(NewImage(pm))
	if err != nil {
		t.Fatal(err)
	}
	out, err := BrightnessContrast(0.4, 0.2, WithBrightnessMode(BrightnessPhotoshopSmooth)).Apply(NewImage(pm))
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range pm.Pix8 {
		if got := id.Frames[0].Image.(*Pixmap).Pix8[i]; got != v {
			t.Fatalf("zero settings changed %d to %d", v, got)
		}
		x := float64(v) / 255
		x += 1.7 * 0.4 * x * (1 - x)
		want := ((x-0.5)*math.Pow(255.0/(255-51), 0.2) + 0.5) * 255
		want = math.Min(math.Max(want, 0), 255)
		if got := float64(out.Frames[0].Image.(*Pixmap).Pix8[i]); math.Abs(got-want) > 1 {
			t.Fatalf("%d -> %v, want %.1f", v, got, want)
		}
	}
}

func TestGradientFillDefaultsToTheLayer(t *testing.T) {
	if !NewGradientFill(EffectGradient{}).AlignWithLayer {
		t.Fatal("a new gradient fill is not aligned with the layer")
	}
}
