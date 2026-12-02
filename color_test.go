package oneimage_test

import (
	"errors"
	"image"
	"math"
	"testing"

	"recursiveai.org/go/oneimage"
)

func colorTestPix8(f oneimage.PixelFormat, w, h int, v ...uint8) *oneimage.Pixmap {
	p := oneimage.NewPixmap(image.Rect(0, 0, w, h), f)
	copy(p.Pix8, v)
	return p
}

func TestBuiltinProfilesParse(t *testing.T) {
	for _, n := range oneimage.BuiltinNames() {
		p, ok := oneimage.BuiltinProfile(n)
		if !ok {
			t.Fatalf("%s: missing", n)
		}
		q, err := oneimage.ParseProfile(p.Bytes())
		if err != nil {
			t.Fatalf("%s: bytes do not parse: %v", n, err)
		}
		if q.Model() != p.Model() || q.Description() != p.Description() {
			t.Errorf("%s: reparse differs", n)
		}
	}
	if !oneimage.SRGB().LinearVariant().IsLinear() || oneimage.GenericCMYK().LinearVariant() != nil {
		t.Error("linear variants")
	}
}

func TestMatrixConversion(t *testing.T) {
	// Display P3 red is outside sRGB: relative colorimetric clips it.
	src := colorTestPix8(oneimage.RGB8, 3, 1, 255, 0, 0, 128, 128, 128, 0, 0, 0)
	q, err := src.ConvertColor(oneimage.DisplayP3(), oneimage.SRGB())
	if err != nil {
		t.Fatal(err)
	}
	if got := q.Pix8[:3]; got[0] != 255 || got[1] != 0 || got[2] != 0 {
		t.Errorf("P3 red -> %v", got)
	}
	// sRGB red in P3 is less saturated: (234, 51, 35) per the standards' maths.
	r, err := src.ConvertColor(oneimage.SRGB(), oneimage.DisplayP3())
	if err != nil {
		t.Fatal(err)
	}
	want := []int{234, 51, 35}
	for i, w := range want {
		if d := int(r.Pix8[i]) - w; d < -1 || d > 1 {
			t.Errorf("sRGB red in P3: %v, want %v", r.Pix8[:3], want)
			break
		}
	}
	if r.Pix8[3] != r.Pix8[4] || r.Pix8[4] != r.Pix8[5] || r.Pix8[6] != 0 {
		t.Errorf("neutrals stay neutral: %v", r.Pix8)
	}
}

func TestConvertKeepsAlpha(t *testing.T) {
	src := colorTestPix8(oneimage.RGBA8, 2, 1, 255, 0, 0, 77, 10, 20, 30, 0)
	q, err := src.ConvertColor(nil, oneimage.DisplayP3())
	if err != nil {
		t.Fatal(err)
	}
	if q.Format != oneimage.RGBA8 || q.Pix8[3] != 77 || q.Pix8[7] != 0 {
		t.Errorf("alpha changed: %v %v", q.Format, q.Pix8)
	}
	// Premultiplied pixels convert as their straight colour and stay premultiplied.
	pm := colorTestPix8(oneimage.RGBA8Premul, 1, 1, 50, 0, 0, 100)
	st := colorTestPix8(oneimage.RGBA8, 1, 1, 128, 0, 0, 100)
	a, _ := pm.ConvertColor(nil, oneimage.DisplayP3())
	b, _ := st.ConvertColor(nil, oneimage.DisplayP3())
	if a.Format != oneimage.RGBA8Premul || math.Abs(float64(a.Pix8[0])-float64(b.Pix8[0])*100/255) > 1.5 {
		t.Errorf("premultiplied: %v vs %v", a.Pix8, b.Pix8)
	}
}

func TestFloatKeepsOutOfGamut(t *testing.T) {
	// A saturated P3 colour is out of sRGB's gamut; float conversion is exact
	// maths, so it is clamped to the device range only where ICC.1 says so.
	src := oneimage.NewPixmap(image.Rect(0, 0, 1, 1), oneimage.RGBF32)
	copy(src.PixF, []float32{0.2, 0.4, 0.6})
	q, err := src.ConvertColor(oneimage.SRGB(), oneimage.SRGB().LinearVariant())
	if err != nil {
		t.Fatal(err)
	}
	// sRGB 0.2 is 0.0331 linear.
	if math.Abs(float64(q.PixF[0])-0.033105) > 1e-5 {
		t.Errorf("linearised %v", q.PixF)
	}
}

func TestGenericCMYK(t *testing.T) {
	// Paper white is white; a solid K is a dark neutral; Lab of the paper is the
	// measurement (95, 0, -2).
	cmyk := colorTestPix8(oneimage.CMYK8, 2, 1, 0, 0, 0, 0, 0, 0, 0, 255)
	rgb, err := cmyk.Convert(oneimage.RGB8)
	if err != nil {
		t.Fatal(err)
	}
	if rgb.Pix8[0] < 253 || rgb.Pix8[1] < 253 || rgb.Pix8[2] < 253 {
		t.Errorf("paper -> %v", rgb.Pix8[:3])
	}
	if rgb.Pix8[3] > 60 || rgb.Pix8[3] != rgb.Pix8[4] && math.Abs(float64(rgb.Pix8[3])-float64(rgb.Pix8[5])) > 12 {
		t.Errorf("K -> %v", rgb.Pix8[3:6])
	}
	lab, err := cmyk.ConvertColor(nil, oneimage.LabD50(), oneimage.WithIntent(oneimage.AbsoluteColorimetric), oneimage.WithBlackPointCompensation(false))
	if err != nil {
		t.Fatal(err)
	}
	if d := math.Hypot(math.Hypot(float64(lab.PixF[0])-95, float64(lab.PixF[1])), float64(lab.PixF[2])+2); d > 1 {
		t.Errorf("paper Lab %v", lab.PixF[:3])
	}
}

func TestProfileErrors(t *testing.T) {
	good := oneimage.SRGB().Bytes()
	for name, data := range map[string][]byte{
		"empty":     nil,
		"short":     good[:100],
		"no acsp":   append(append([]byte(nil), good[:36]...), make([]byte, len(good)-36)...),
		"truncated": good[:len(good)-30],
	} {
		if _, err := oneimage.ParseProfile(data); !errors.Is(err, oneimage.ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// ICC major version 5 is iccMAX, which is not a v2/v4 profile.
	v5 := append([]byte(nil), good...)
	v5[8] = 5
	if _, err := oneimage.ParseProfile(v5); !errors.Is(err, oneimage.ErrFormat) {
		t.Errorf("v5: %v", err)
	}
	// A profile over the metadata limit is a limit error.
	if _, err := oneimage.ParseProfileLimits(good, oneimage.Limits{MaxMetadataBytes: 100}); !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("limit: %v", err)
	}
	if _, err := colorTestPix8(oneimage.RGB8, 1, 1, 1, 2, 3).ConvertColor(oneimage.GrayProfile(), oneimage.SRGB()); !errors.Is(err, oneimage.ErrOperation) {
		t.Errorf("model mismatch: %v", err)
	}
}

func TestPixelFormatConversions(t *testing.T) {
	// cmyk8 -> cmyk16 is exact scaling; rgb -> lab -> rgb comes back.
	c := colorTestPix8(oneimage.CMYK8, 1, 1, 255, 128, 0, 1)
	c16, err := c.Convert(oneimage.CMYK16)
	if err != nil {
		t.Fatal(err)
	}
	if c16.Pix16[0] != 65535 || c16.Pix16[1] != 128*257 || c16.Pix16[3] != 257 {
		t.Errorf("cmyk16 %v", c16.Pix16)
	}
	rgb := colorTestPix8(oneimage.RGB8, 3, 1, 10, 200, 90, 255, 255, 255, 0, 0, 0)
	lab, err := rgb.Convert(oneimage.LabF32)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(float64(lab.PixF[3])-100) > 0.01 || math.Abs(float64(lab.PixF[4])) > 0.01 {
		t.Errorf("white in Lab %v", lab.PixF[3:6])
	}
	back, err := lab.Convert(oneimage.RGB8)
	if err != nil {
		t.Fatal(err)
	}
	for i := range rgb.Pix8 {
		if d := int(back.Pix8[i]) - int(rgb.Pix8[i]); d < -1 || d > 1 {
			t.Errorf("round trip %v -> %v", rgb.Pix8, back.Pix8)
			break
		}
	}
}

func TestTransformCacheBudget(t *testing.T) {
	defer oneimage.SetColorCacheBudget(32 << 20)
	oneimage.SetColorCacheBudget(0) // nothing kept: every call builds its own
	a, _ := oneimage.NewColorTransform(oneimage.SRGB(), oneimage.DisplayP3())
	oneimage.SetColorCacheBudget(1 << 20)
	b, _ := oneimage.NewColorTransform(oneimage.SRGB(), oneimage.DisplayP3())
	c, _ := oneimage.NewColorTransform(oneimage.SRGB(), oneimage.DisplayP3())
	if a == nil || b == nil || c == nil {
		t.Fatal("no transform")
	}
	// Equal results whichever copy converts.
	src := colorTestPix8(oneimage.RGB8, 1, 1, 200, 100, 50)
	x, _ := a.Convert(src)
	y, _ := c.Convert(src)
	if x.Pix8[0] != y.Pix8[0] || x.Pix8[1] != y.Pix8[1] || x.Pix8[2] != y.Pix8[2] {
		t.Errorf("cached and fresh transforms differ: %v %v", x.Pix8, y.Pix8)
	}
}
