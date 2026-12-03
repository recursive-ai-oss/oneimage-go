package bench

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	"github.com/fogleman/gg"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"

	"recursiveai.org/go/oneimage"
)

const drawSize = 2000

func drawPolygonPoints(n int) [][2]float64 {
	pts := make([][2]float64, n)
	for i := range pts {
		a := 2 * math.Pi * float64(i) / float64(n)
		r := 700 + 250*math.Sin(7*a)
		pts[i] = [2]float64{1000 + r*math.Cos(a), 1000 + r*math.Sin(a)}
	}
	return pts
}

func drawCirclesAt(n int) [][3]float64 {
	out := make([][3]float64, n)
	for i := range out {
		out[i] = [3]float64{100 + float64(i*37%1800), 100 + float64(i*91%1800), 40 + float64(i%5)*10}
	}
	return out
}

func drawWave() [][2]float64 {
	pts := make([][2]float64, 401)
	for i := range pts {
		pts[i] = [2]float64{float64(i) * 5, 1000 + 300*math.Sin(float64(i)/12)}
	}
	return pts
}

func vecs(p [][2]float64) []oneimage.Vec2 {
	out := make([]oneimage.Vec2, len(p))
	for i, v := range p {
		out[i] = oneimage.Vec2{X: v[0], Y: v[1]}
	}
	return out
}

func newGG() (*gg.Context, *image.RGBA) {
	rgba := image.NewRGBA(image.Rect(0, 0, drawSize, drawSize))
	return gg.NewContextForRGBA(rgba), rgba
}

// BenchmarkDrawFillPolygon fills a 1000-point star-like polygon on a 2000 x
// 2000 transparent canvas with a solid colour. Competitors: gg (freetype
// rasteriser) and x/image/vector, which is the fastest pure-Go scanline fill.
func BenchmarkDrawFillPolygon(b *testing.B) {
	pts := drawPolygonPoints(1000)
	col := color.NRGBA{20, 20, 120, 255}
	poly, err := oneimage.PolygonPath(vecs(pts))
	if err != nil {
		b.Fatal(err)
	}
	brush := oneimage.SolidBrush(col)
	pm := oneimage.NewPixmap(image.Rect(0, 0, drawSize, drawSize), oneimage.NRGBA8)
	fillGG := func(dc *gg.Context) {
		dc.SetColor(col)
		dc.MoveTo(pts[0][0], pts[0][1])
		for _, p := range pts[1:] {
			dc.LineTo(p[0], p[1])
		}
		dc.ClosePath()
		dc.Fill()
	}
	vecDst := image.NewRGBA(image.Rect(0, 0, drawSize, drawSize))
	src := image.NewUniform(col)
	fillVec := func() {
		var z vector.Rasterizer
		z.Reset(drawSize, drawSize)
		z.MoveTo(float32(pts[0][0]), float32(pts[0][1]))
		for _, p := range pts[1:] {
			z.LineTo(float32(p[0]), float32(p[1]))
		}
		z.ClosePath()
		z.Draw(vecDst, vecDst.Bounds(), src, image.Point{})
	}
	dc, ggDst := newGG()
	fillGG(dc)
	fillVec()
	if err := pm.FillPath(brush, poly); err != nil {
		b.Fatal(err)
	}
	mustSame(b, "fill vs gg", pm, ggDst, 255, 0.5)
	mustSame(b, "fill vs vector", pm, vecDst, 255, 0.5)
	b.Run("impl=gg", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			fillGG(dc)
		}
	})
	b.Run("impl=xvector", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			fillVec()
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := pm.FillPath(brush, poly); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkDrawFillCircles fills 300 translucent circles.
func BenchmarkDrawFillCircles(b *testing.B) {
	cs := drawCirclesAt(300)
	col := color.NRGBA{200, 30, 30, 200}
	brush := oneimage.SolidBrush(col)
	paths := make([]oneimage.Path, len(cs))
	for i, c := range cs {
		p, err := oneimage.CirclePath(c[0], c[1], c[2])
		if err != nil {
			b.Fatal(err)
		}
		paths[i] = p
	}
	pm := oneimage.NewPixmap(image.Rect(0, 0, drawSize, drawSize), oneimage.NRGBA8)
	dc, ggDst := newGG()
	fillGG := func() {
		dc.SetColor(col)
		for _, c := range cs {
			dc.DrawCircle(c[0], c[1], c[2])
			dc.Fill()
		}
	}
	fillOne := func() {
		for _, p := range paths {
			if err := pm.FillPath(brush, p); err != nil {
				b.Fatal(err)
			}
		}
	}
	fillGG()
	fillOne()
	mustSame(b, "circles vs gg", pm, ggDst, 255, 1.0)
	b.Run("impl=gg", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			fillGG()
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			fillOne()
		}
	})
}

// BenchmarkDrawStrokeDashed strokes a 400-segment wave with a dash pattern.
func BenchmarkDrawStrokeDashed(b *testing.B) {
	wave := drawWave()
	col := color.NRGBA{20, 20, 120, 255}
	pen := oneimage.SolidPen(col, 3).WithDash([]float64{9, 6}, 0)
	path, err := oneimage.PolylinePath(vecs(wave))
	if err != nil {
		b.Fatal(err)
	}
	pm := oneimage.NewPixmap(image.Rect(0, 0, drawSize, drawSize), oneimage.NRGBA8)
	dc, ggDst := newGG()
	strokeGG := func() {
		dc.SetColor(col)
		dc.SetLineWidth(3)
		dc.SetDash(9, 6)
		dc.MoveTo(wave[0][0], wave[0][1])
		for _, p := range wave[1:] {
			dc.LineTo(p[0], p[1])
		}
		dc.Stroke()
	}
	strokeGG()
	if err := pm.StrokePath(pen, path); err != nil {
		b.Fatal(err)
	}
	mustSame(b, "dashed stroke vs gg", pm, ggDst, 255, 0.3)
	b.Run("impl=gg", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			strokeGG()
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := pm.StrokePath(pen, path); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkComposite lays a half-transparent 1200 x 900 overlay on a 24 MP
// opaque image with source-over. The competitors are the standard library's
// image/draw and x/image/draw.
func BenchmarkComposite(b *testing.B) {
	base := photoJPEGSource(6000, 4000)
	ov := image.NewNRGBA(image.Rect(0, 0, 1200, 900))
	for i := 0; i < len(ov.Pix); i += 4 {
		ov.Pix[i], ov.Pix[i+1], ov.Pix[i+2], ov.Pix[i+3] = uint8(i), uint8(i>>3), uint8(i>>6), 128
	}
	pos := image.Pt(1500, 1200)
	std := func() *image.RGBA {
		dst := image.NewRGBA(base.Bounds())
		copy(dst.Pix, base.Pix)
		draw.Draw(dst, ov.Bounds().Add(pos), ov, image.Point{}, draw.Over)
		return dst
	}
	baseImg, overImg := oneimage.NewImage(base), oneimage.NewImage(ov)
	op := oneimage.Composite(overImg, pos.X, pos.Y)
	one := func() *oneimage.Image {
		out, err := op.Apply(baseImg)
		if err != nil {
			b.Fatal(err)
		}
		return out
	}
	mustSame(b, "composite", one().Frames[0].Image, std(), 2, 0.01)
	b.Run("impl=stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			std()
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			one()
		}
	})
}

var _ = xdraw.Src
