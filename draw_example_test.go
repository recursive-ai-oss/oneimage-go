package oneimage_test

import (
	"fmt"
	"image"
	"image/color"

	"recursiveai.org/go/oneimage"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func ExampleParsePath() {
	p := must(oneimage.ParsePath("M10 10 H30 V20 Z"))
	b, _ := p.Bounds()
	fmt.Println(p.SVG())
	fmt.Println(b.Width(), b.Height(), p.FigureCount())
	_, err := oneimage.ParsePath("L1 1") // data must start with a move
	fmt.Println(err != nil)
	// Output:
	// M 10 10 L 30 10 L 30 20 Z
	// 20 10 1
	// true
}

func ExamplePathBuilder() {
	var b oneimage.PathBuilder
	b.MoveTo(0, 0).LineTo(10, 0).QuadTo(15, 5, 10, 10).Close()
	p := must(b.Path())
	fmt.Println(p.SVG())
	// Output:
	// M 0 0 L 10 0 Q 15 5 10 10 Z
}

func ExampleRectPath() {
	r := must(oneimage.RectPath(2, 3, 10, 4))
	c := must(oneimage.CirclePath(0, 0, 5))
	rb, _ := r.Bounds()
	cb, _ := c.Bounds()
	fmt.Println(rb.Min, rb.Max)
	fmt.Printf("%.2f %.2f\n", cb.Min.X, cb.Max.Y)
	// Output:
	// {2 3} {12 7}
	// -5.00 5.00
}

func ExamplePath_Union() {
	a := must(oneimage.RectPath(0, 0, 20, 20))
	b := must(oneimage.RectPath(10, 10, 20, 20))
	u := must(a.Union(b))
	x := must(a.Xor(b))
	ub, _ := u.Bounds()
	fmt.Println(ub.Min, ub.Max, u.FigureCount(), x.FigureCount())
	// Output:
	// {0 0} {30 30} 1 2
}

func ExamplePath_Offset() {
	sq := must(oneimage.RectPath(0, 0, 20, 20))
	in := must(sq.Offset(-2, oneimage.JoinMiter))
	b, _ := in.Bounds()
	fmt.Println(b.Min, b.Max)
	// Output:
	// {2 2} {18 18}
}

func ExamplePath_Resolve() {
	var b oneimage.PathBuilder
	b.MoveTo(0, 0).LineTo(40, 0).LineTo(40, 40).LineTo(0, 40).Close()
	b.MoveTo(10, 10).LineTo(30, 10).LineTo(30, 30).LineTo(10, 30).Close()
	both := must(b.Path())
	ring := must(both.Resolve(oneimage.FillEvenOdd))
	fmt.Println(ring.FigureCount()) // outer boundary and the hole
	// Output:
	// 2
}

func ExamplePixmap_FillPath() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 4, 4), oneimage.NRGBA8)
	// pixel (0,0) is a quarter covered, the interior is fully covered
	p := must(oneimage.PolygonPath([]oneimage.Vec2{{0.5, 0.5}, {3.5, 0.5}, {3.5, 3.5}, {0.5, 3.5}}))
	if err := pm.FillPath(oneimage.SolidBrush(color.NRGBA{255, 0, 0, 255}), p); err != nil {
		panic(err)
	}
	fmt.Println(pm.Pix8[0:4], pm.Pix8[20:24])
	// Output:
	// [255 0 0 64] [255 0 0 255]
}

func ExamplePixmap_StrokePath() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.Gray8)
	line := must(oneimage.ParsePath("M0 4 L8 4"))
	pen := oneimage.SolidPen(color.NRGBA{255, 255, 255, 255}, 2)
	if err := pm.StrokePath(pen, line); err != nil {
		panic(err)
	}
	fmt.Println(pm.Pix8[2*8], pm.Pix8[3*8], pm.Pix8[4*8], pm.Pix8[5*8])
	// Output:
	// 0 255 255 0
}

func ExamplePixmap_DrawPolyline() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 12, 12), oneimage.Gray8)
	pen := oneimage.DashPen(color.NRGBA{255, 255, 255, 255}, 2) // dashes 6 long, gaps 2
	if err := pm.DrawPolyline(pen, []oneimage.Vec2{{0, 6}, {12, 6}}); err != nil {
		panic(err)
	}
	fmt.Println(pm.Pix8[5*12 : 6*12])
	// Output:
	// [255 255 255 255 255 255 0 0 255 255 255 255]
}

func ExampleLinearGradientBrush() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 4, 1), oneimage.NRGBA8)
	b := must(oneimage.LinearGradientBrush(oneimage.Vec2{0, 0}, oneimage.Vec2{4, 0}, []oneimage.Stop{
		{Position: 0, Color: color.NRGBA{0, 0, 0, 255}},
		{Position: 1, Color: color.NRGBA{255, 255, 255, 255}},
	}))
	if err := pm.FillPath(b, must(oneimage.RectPath(0, 0, 4, 1))); err != nil {
		panic(err)
	}
	for x := 0; x < 4; x++ {
		fmt.Print(pm.Pix8[4*x], " ")
	}
	fmt.Println()
	// Output:
	// 32 96 159 223
}

func ExampleHatchBrush() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 4, 4), oneimage.Gray8)
	b := must(oneimage.HatchBrush(oneimage.HatchHorizontal, color.NRGBA{255, 255, 255, 255}, color.NRGBA{0, 0, 0, 255}))
	if err := pm.FillPath(b, must(oneimage.RectPath(0, 0, 4, 4))); err != nil {
		panic(err)
	}
	fmt.Println(pm.Pix8[0], pm.Pix8[4], pm.Pix8[8], pm.Pix8[12])
	// Output:
	// 0 255 0 0
}

func ExampleRecolorBrush() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 2, 1), oneimage.NRGBA8)
	pm.Set(0, 0, color.NRGBA{200, 40, 40, 255})
	pm.Set(1, 0, color.NRGBA{40, 40, 200, 255})
	b := must(oneimage.RecolorBrush(color.NRGBA{200, 40, 40, 255}, color.NRGBA{0, 255, 0, 255}, 0))
	if err := pm.FillPath(b, must(oneimage.RectPath(0, 0, 2, 1))); err != nil {
		panic(err)
	}
	fmt.Println(pm.Pix8[0:4], pm.Pix8[4:8])
	// Output:
	// [0 255 0 255] [40 40 200 255]
}

func ExampleWithDrawBlend() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 1, 1), oneimage.NRGBA8)
	pm.Set(0, 0, color.NRGBA{128, 128, 128, 255})
	if err := pm.FillColor(color.NRGBA{255, 0, 0, 255}, oneimage.WithDrawBlend(oneimage.BlendMultiply)); err != nil {
		panic(err)
	}
	fmt.Println(pm.Pix8[0:4])
	// Output:
	// [128 0 0 255]
}

func ExampleWithLinearLight() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 1, 1), oneimage.NRGBA8)
	pm.Set(0, 0, color.NRGBA{0, 0, 0, 255})
	white := color.NRGBA{255, 255, 255, 255}
	if err := pm.FillColor(white, oneimage.WithDrawOpacity(0.5), oneimage.WithLinearLight()); err != nil {
		panic(err)
	}
	fmt.Println(pm.Pix8[0] > 180) // half of linear light is sRGB 188, not 128
	// Output:
	// true
}

func ExampleWithClipPath() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 4, 1), oneimage.Gray8)
	clip := must(oneimage.RectPath(1, 0, 2, 1))
	err := pm.FillPath(oneimage.SolidBrush(color.NRGBA{255, 255, 255, 255}), must(oneimage.RectPath(0, 0, 4, 1)),
		oneimage.WithClipPath(clip, oneimage.FillNonZero))
	if err != nil {
		panic(err)
	}
	fmt.Println(pm.Pix8)
	// Output:
	// [0 255 255 0]
}

func ExamplePixmap_ClipPath() {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 4, 1), oneimage.Gray8)
	region := must(oneimage.RectPath(0.5, 0, 2, 1))
	// Whatever the function does to its copy shows only inside the region.
	err := pm.ClipPath(region, func(c *oneimage.Pixmap) (*oneimage.Pixmap, error) {
		for i := range c.Pix8 {
			c.Pix8[i] = 200
		}
		return c, nil
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(pm.Pix8)
	// Output:
	// [100 200 100 0]
}

func ExampleImage_Edit() {
	img := oneimage.NewImage(oneimage.NewPixmap(image.Rect(0, 0, 2, 2), oneimage.NRGBA8))
	out, err := img.Edit(func(p *oneimage.Pixmap) error {
		return p.FillPath(oneimage.SolidBrush(color.NRGBA{0, 0, 255, 255}), must(oneimage.RectPath(0, 0, 1, 2)))
	})
	if err != nil {
		panic(err)
	}
	_, _, _, a0 := img.At(0, 0).RGBA() // the original is untouched
	r, g, b, _ := out.At(0, 0).RGBA()
	fmt.Println(a0, r>>8, g>>8, b>>8)
	// Output:
	// 0 0 0 255
}
