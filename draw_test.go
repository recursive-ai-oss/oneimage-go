package oneimage

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
)

var (
	drawTestWhite = color.NRGBA{255, 255, 255, 255}
	drawTestBlue  = color.NRGBA{20, 20, 120, 255}
)

func drawTestRect(t *testing.T, x, y, w, h float64) Path {
	t.Helper()
	p, err := RectPath(x, y, w, h)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// drawTestArea is the area of a path under a rule, measured through the
// rasteriser: white on black, summed.
func drawTestArea(t *testing.T, p Path, rule FillRule) float64 {
	t.Helper()
	pm := NewPixmap(image.Rect(0, 0, 64, 64), Gray8)
	if err := pm.FillPath(SolidBrush(drawTestWhite), p, WithFillRule(rule)); err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, v := range pm.Pix8 {
		sum += float64(v)
	}
	return sum / 255
}

func drawTestClose(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.05 {
		t.Errorf("%s: area %.3f, want %.3f", what, got, want)
	}
}

func TestFillGradientPaints(t *testing.T) {
	// A gradient fill used to leave the pixmap untouched: a closed figure was
	// dropped when flattening ended.
	pm := NewPixmap(image.Rect(0, 0, 8, 2), NRGBA8)
	b, err := LinearGradientBrush(Vec2{0, 0}, Vec2{8, 0}, []Stop{{0, color.NRGBA{255, 0, 0, 255}}, {1, color.NRGBA{0, 0, 255, 255}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.FillPath(b, drawTestRect(t, 0, 0, 8, 2)); err != nil {
		t.Fatal(err)
	}
	want := []uint8{239, 0, 16, 255, 207, 0, 48, 255}
	for i, w := range want {
		if pm.Pix8[i] != w {
			t.Fatalf("pixels %v, want %v", pm.Pix8[:8], want)
		}
	}
}

func TestFlattenKeepsClosedFigure(t *testing.T) {
	lines, err := drawTestRect(t, 1, 1, 4, 4).Flatten(0.1)
	if err != nil || len(lines) != 1 || len(lines[0].Points) < 4 {
		t.Fatalf("flatten = %v, %v", lines, err)
	}
}

func TestBooleanAreas(t *testing.T) {
	a, b := drawTestRect(t, 10, 10, 20, 20), drawTestRect(t, 20, 20, 20, 20)
	for _, c := range []struct {
		name string
		op   BooleanOp
		area float64
	}{{"union", BoolUnion, 700}, {"intersect", BoolIntersection, 100}, {"subtract", BoolDifference, 300}, {"xor", BoolXor, 600}} {
		r, err := a.Boolean(c.op, b)
		if err != nil {
			t.Fatal(err)
		}
		drawTestClose(t, c.name, drawTestArea(t, r, FillNonZero), c.area)
	}
}

func TestResolveEvenOddMakesAHole(t *testing.T) {
	var pb PathBuilder
	pb.AddPath(drawTestRect(t, 4, 4, 40, 40)).AddPath(drawTestRect(t, 14, 14, 20, 20))
	both, err := pb.Path()
	if err != nil {
		t.Fatal(err)
	}
	r, err := both.Resolve(FillEvenOdd)
	if err != nil {
		t.Fatal(err)
	}
	drawTestClose(t, "even-odd ring", drawTestArea(t, r, FillNonZero), 1600-400)
	r, err = both.Resolve(FillNonZero)
	if err != nil {
		t.Fatal(err)
	}
	drawTestClose(t, "non-zero nest", drawTestArea(t, r, FillNonZero), 1600)
}

func TestOffsetGrowsAndShrinks(t *testing.T) {
	sq := drawTestRect(t, 20, 20, 20, 20)
	in, err := sq.Offset(-2, JoinMiter)
	if err != nil {
		t.Fatal(err)
	}
	drawTestClose(t, "shrunk", drawTestArea(t, in, FillNonZero), 16*16)
	out, err := sq.Offset(2, JoinMiter)
	if err != nil {
		t.Fatal(err)
	}
	drawTestClose(t, "grown", drawTestArea(t, out, FillNonZero), 24*24)
	gone, err := sq.Offset(-11, JoinMiter)
	if err != nil {
		t.Fatal(err)
	}
	if !gone.IsEmpty() {
		t.Errorf("shrinking past the middle left %q", gone.SVG())
	}
}

// A stroke has overlapping contours at joins; its coverage must stay the
// coverage of their union. Compare with an 8x supersampled render.
func TestStrokeOverlapsCountOnce(t *testing.T) {
	pts := []Vec2{{6, 6}, {36, 12}, {8, 14}, {30, 34}}
	pen := SolidPen(color.NRGBA{0, 0, 0, 255}, 5).WithJoin(JoinRound)
	render := func(scale float64) *Pixmap {
		pm := NewPixmap(image.Rect(0, 0, int(40*scale), int(40*scale)), Gray8)
		pm.FillColor(drawTestWhite)
		pen := pen.WithWidth(5 * scale)
		var sp []Vec2
		for _, p := range pts {
			sp = append(sp, Vec2{p.X * scale, p.Y * scale})
		}
		if err := pm.DrawPolyline(pen, sp); err != nil {
			t.Fatal(err)
		}
		return pm
	}
	one, big := render(1), render(8)
	worst := 0
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			sum := 0
			for j := 0; j < 8; j++ {
				for i := 0; i < 8; i++ {
					sum += int(big.Pix8[(y*8+j)*big.Stride+x*8+i])
				}
			}
			d := int(one.Pix8[y*one.Stride+x]) - sum/64
			worst = max(worst, max(d, -d))
		}
	}
	if worst > 20 {
		t.Errorf("stroke differs from the supersampled one by %d levels", worst)
	}
}

func TestDashDoesNotStartAtTheEnd(t *testing.T) {
	// 44 long, dots 2 on and 2 off: the next dash would start exactly at the
	// end and must not leave a mark there.
	pm := NewPixmap(image.Rect(0, 0, 48, 12), NRGBA8)
	pm.FillColor(drawTestWhite)
	if err := pm.DrawLine(DotPen(drawTestBlue, 2), Vec2{2, 6}, Vec2{46, 6}); err != nil {
		t.Fatal(err)
	}
	if pm.Pix8[5*pm.Stride+45*4] != 255 {
		t.Errorf("pixel at the end is %v, want white", pm.Pix8[5*pm.Stride+45*4:][:4])
	}
	if pm.Pix8[5*pm.Stride+3*4] == 255 {
		t.Error("the first dash is missing")
	}
}

func TestRecolorThresholdZeroMatchesExactly(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 4, 1), NRGBA8)
	pm.FillColor(color.NRGBA{200, 40, 40, 255})
	pm.FillPath(SolidBrush(color.NRGBA{40, 40, 200, 255}), drawTestRect(t, 2, 0, 2, 1))
	rb, err := RecolorBrush(color.NRGBA{200, 40, 40, 255}, color.NRGBA{40, 200, 40, 255}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.FillPath(rb, drawTestRect(t, 0, 0, 4, 1)); err != nil {
		t.Fatal(err)
	}
	if pm.Pix8[0] != 40 || pm.Pix8[1] != 200 || pm.Pix8[8] != 40 || pm.Pix8[9] != 40 || pm.Pix8[10] != 200 {
		t.Errorf("pixels %v", pm.Pix8[:16])
	}
}

func TestFillRulesAndAntialiasing(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 4, 4), Gray8)
	p, _ := PolygonPath([]Vec2{{0.5, 0.5}, {3.5, 0.5}, {3.5, 3.5}, {0.5, 3.5}})
	if err := pm.FillPath(SolidBrush(drawTestWhite), p); err != nil {
		t.Fatal(err)
	}
	if pm.Pix8[0] != 64 || pm.Pix8[5] != 255 { // quarter covered corner, full interior
		t.Errorf("aa pixels %v", pm.Pix8)
	}
	pm = NewPixmap(image.Rect(0, 0, 4, 4), Gray8)
	p, _ = PolygonPath([]Vec2{{0.6, 0.6}, {3.4, 0.6}, {3.4, 3.4}, {0.6, 3.4}})
	if err := pm.FillPath(SolidBrush(drawTestWhite), p, WithoutAntialiasing()); err != nil {
		t.Fatal(err)
	}
	if pm.Pix8[0] != 0 || pm.Pix8[5] != 255 {
		t.Errorf("non-aa pixels %v", pm.Pix8)
	}
}

func TestBlendAndCompositionNames(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 1, 1), NRGBA8)
	pm.FillColor(color.NRGBA{128, 128, 128, 255})
	if err := pm.FillColor(color.NRGBA{255, 0, 0, 255}, WithDrawBlend(BlendMultiply)); err != nil {
		t.Fatal(err)
	}
	if pm.Pix8[0] != 128 || pm.Pix8[1] != 0 {
		t.Errorf("multiply gave %v", pm.Pix8)
	}
	if err := pm.FillColor(drawTestBlue, WithDrawBlend(BlendMode(200))); !errors.Is(err, ErrOperation) {
		t.Errorf("unknown mode error = %v", err)
	}
	gray := NewPixmap(image.Rect(0, 0, 1, 1), Gray8)
	if err := gray.FillColor(drawTestBlue, WithDrawComposition(CompClear)); !errors.Is(err, ErrOperation) {
		t.Errorf("clear on an opaque pixmap error = %v", err)
	}
}

func TestLinearLightMidpoint(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 1, 1), NRGBA8)
	pm.FillColor(color.NRGBA{0, 0, 0, 255})
	if err := pm.FillColor(drawTestWhite, WithDrawOpacity(0.5), WithLinearLight()); err != nil {
		t.Fatal(err)
	}
	if v := pm.Pix8[0]; v < 186 || v > 190 {
		t.Errorf("linear half white over black is %d, want about 188", v)
	}
}

func TestClipPathMixesByCoverage(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 4, 1), Gray8)
	err := pm.ClipPath(drawTestRect(t, 0.5, 0, 2, 1), func(c *Pixmap) (*Pixmap, error) {
		for i := range c.Pix8 {
			c.Pix8[i] = 200
		}
		return c, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint8{100, 200, 100, 0}; string(pm.Pix8[:4]) != string(want) {
		t.Errorf("pixels %v, want %v", pm.Pix8[:4], want)
	}
}

func TestWithClipPathLimitsFill(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 4, 1), Gray8)
	err := pm.FillPath(SolidBrush(drawTestWhite), drawTestRect(t, 0, 0, 4, 1), WithClipPath(drawTestRect(t, 1, 0, 2, 1), FillNonZero))
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint8{0, 255, 255, 0}; string(pm.Pix8[:4]) != string(want) {
		t.Errorf("pixels %v, want %v", pm.Pix8[:4], want)
	}
}

func TestImageEditCopiesAndKeepsFrames(t *testing.T) {
	base := NewImage(NewPixmap(image.Rect(0, 0, 4, 4), NRGBA8))
	out, err := base.Edit(func(p *Pixmap) error { return p.FillColor(drawTestBlue) })
	if err != nil {
		t.Fatal(err)
	}
	if base.At(0, 0) == out.At(0, 0) {
		t.Error("the original image changed")
	}
	if r, g, b, a := out.At(1, 1).RGBA(); r>>8 != 20 || g>>8 != 20 || b>>8 != 120 || a>>8 != 255 {
		t.Errorf("edited pixel %v %v %v %v", r>>8, g>>8, b>>8, a>>8)
	}
	if _, err := (*Image)(nil).Edit(func(*Pixmap) error { return nil }); !errors.Is(err, ErrOperation) {
		t.Errorf("nil image error = %v", err)
	}
}

func TestPenRefusals(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 8, 8), NRGBA8)
	line, _ := ParsePath("M1 1 L7 7")
	for name, pen := range map[string]Pen{
		"negative width": SolidPen(drawTestBlue, -1),
		"miter limit":    SolidPen(drawTestBlue, 2).WithMiterLimit(0.5),
		"huge width":     SolidPen(drawTestBlue, MaxStrokeWidth+1),
	} {
		if err := pm.StrokePath(pen, line); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := pm.StrokePath(SolidPen(drawTestBlue, 0), line); err != nil {
		t.Errorf("width 0: %v", err)
	}
}

func TestBrushesPaint(t *testing.T) {
	src := NewPixmap(image.Rect(0, 0, 2, 2), NRGBA8)
	src.FillColor(color.NRGBA{0, 255, 0, 255})
	pat, _ := PatternBrush([][]bool{{true, false}, {false, true}}, color.NRGBA{255, 0, 0, 255}, drawTestWhite)
	hatch, _ := HatchBrush(HatchHorizontal, color.NRGBA{255, 0, 0, 255}, drawTestWhite)
	img, _ := ImageBrush(src)
	rad, _ := RadialGradientBrush(Vec2{4, 4}, 4, []Stop{{0, drawTestWhite}, {1, color.NRGBA{0, 0, 0, 255}}})
	for name, b := range map[string]Brush{"pattern": pat, "hatch": hatch, "image": img, "radial": rad} {
		pm := NewPixmap(image.Rect(0, 0, 8, 8), NRGBA8)
		if err := pm.FillPath(b, drawTestRect(t, 0, 0, 8, 8)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var sum int
		for _, v := range pm.Pix8 {
			sum += int(v)
		}
		if sum == 0 {
			t.Errorf("%s brush painted nothing", name)
		}
	}
}
