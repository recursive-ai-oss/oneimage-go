package oneimage

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func drawBenchPolygon(n int) Path {
	pts := make([]Vec2, n)
	for i := range pts {
		a := 2 * math.Pi * float64(i) / float64(n)
		r := 700 + 250*math.Sin(7*a)
		pts[i] = Vec2{1000 + r*math.Cos(a), 1000 + r*math.Sin(a)}
	}
	p, err := PolygonPath(pts)
	if err != nil {
		panic(err)
	}
	return p
}

func drawBenchCircles(n int) []Path {
	out := make([]Path, n)
	for i := range out {
		x := 100 + float64(i*37%1800)
		y := 100 + float64(i*91%1800)
		out[i], _ = CirclePath(x, y, 40+float64(i%5)*10)
	}
	return out
}

func drawBenchCanvas() *Pixmap { return NewPixmap(image.Rect(0, 0, 2000, 2000), NRGBA8) }

// Each benchmark fills or strokes first once and checks the result has
// pixels before timing.
func drawBenchCheck(b *testing.B, pm *Pixmap) {
	b.Helper()
	for _, v := range pm.Pix8 {
		if v != 0 {
			return
		}
	}
	b.Fatal("nothing was drawn")
}

func BenchmarkFillPolygon1000(b *testing.B) {
	pm, p, brush := drawBenchCanvas(), drawBenchPolygon(1000), SolidBrush(color.NRGBA{20, 20, 120, 255})
	if err := pm.FillPath(brush, p); err != nil {
		b.Fatal(err)
	}
	drawBenchCheck(b, pm)
	b.ReportAllocs()
	for b.Loop() {
		pm.FillPath(brush, p)
	}
}

func BenchmarkFill300Circles(b *testing.B) {
	pm, brush := drawBenchCanvas(), SolidBrush(color.NRGBA{200, 30, 30, 200})
	cs := drawBenchCircles(300)
	for _, c := range cs {
		if err := pm.FillPath(brush, c); err != nil {
			b.Fatal(err)
		}
	}
	drawBenchCheck(b, pm)
	b.ReportAllocs()
	for b.Loop() {
		for _, c := range cs {
			pm.FillPath(brush, c)
		}
	}
}

func BenchmarkFillGradientPolygon(b *testing.B) {
	pm, p := drawBenchCanvas(), drawBenchPolygon(1000)
	brush, _ := LinearGradientBrush(Vec2{300, 300}, Vec2{1700, 1700}, []Stop{{0, color.NRGBA{255, 0, 0, 255}}, {1, color.NRGBA{0, 0, 255, 255}}})
	if err := pm.FillPath(brush, p); err != nil {
		b.Fatal(err)
	}
	drawBenchCheck(b, pm)
	b.ReportAllocs()
	for b.Loop() {
		pm.FillPath(brush, p)
	}
}

func BenchmarkStrokeDashed(b *testing.B) {
	pm := drawBenchCanvas()
	var pb PathBuilder
	pb.MoveTo(0, 1000)
	for i := 1; i <= 400; i++ {
		pb.LineTo(float64(i)*5, 1000+300*math.Sin(float64(i)/12))
	}
	p, _ := pb.Path()
	pen := DashPen(color.NRGBA{20, 20, 120, 255}, 3)
	if err := pm.StrokePath(pen, p); err != nil {
		b.Fatal(err)
	}
	drawBenchCheck(b, pm)
	b.ReportAllocs()
	for b.Loop() {
		pm.StrokePath(pen, p)
	}
}

func BenchmarkUnion200Circles(b *testing.B) {
	cs := drawBenchCircles(200)
	r, err := UnionAll(cs)
	if err != nil || r.IsEmpty() {
		b.Fatal("union failed", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		UnionAll(cs)
	}
}

// A small shape filled again and again, as a renderer filling glyph or icon
// outlines does; the allocations per fill are what this row watches.
func BenchmarkFillSmallRepeated(b *testing.B) {
	pm := NewPixmap(image.Rect(0, 0, 256, 256), NRGBA8)
	brush := SolidBrush(color.NRGBA{200, 30, 30, 255})
	cs := make([]Path, 64)
	for i := range cs {
		cs[i], _ = CirclePath(20+float64(i%8)*26, 20+float64(i/8)*26, 10)
	}
	for _, c := range cs {
		if err := pm.FillPath(brush, c); err != nil {
			b.Fatal(err)
		}
	}
	drawBenchCheck(b, pm)
	b.ReportAllocs()
	for b.Loop() {
		for _, c := range cs {
			pm.FillPath(brush, c)
		}
	}
}
