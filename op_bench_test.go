package oneimage

import (
	"image"
	"math"
	"testing"
)

// opBenchImage is a smooth synthetic picture: no I/O or decode in the timing.
func opBenchImage(w, h int, f PixelFormat) *Image {
	p := NewPixmap(image.Rect(0, 0, w, h), f)
	ch := f.Channels()
	for y := 0; y < h; y++ {
		row := p.Row8(y)
		for x := 0; x < w; x++ {
			for c := 0; c < ch; c++ {
				v := 0.5 + 0.45*math.Sin(float64(x)*0.01*float64(c+1)+float64(y)*0.007)
				row[x*ch+c] = uint8(v * 255)
			}
		}
	}
	return NewImage(p)
}

func opBenchMean(img *Image) float64 {
	p := img.Frames[0].Image.(*Pixmap)
	var s float64
	for y := 0; y < p.Rect.Dy(); y++ {
		for _, v := range p.Row8(y) {
			s += float64(v)
		}
	}
	return s / float64(p.Rect.Dx()*p.Rect.Dy()*p.Format.Channels())
}

// BenchmarkResize24MP scales a 24 MP picture to 400 px wide with Lanczos3 in
// linear light, the thumbnail case.
func BenchmarkResize24MP(b *testing.B) {
	for _, f := range []PixelFormat{RGB8, NRGBA8} {
		b.Run(f.String(), func(b *testing.B) {
			src := opBenchImage(6000, 4000, f)
			op := Resize(400, 0, WithFilter(FilterLanczos3))
			out, err := op.Apply(src)
			if err != nil || out.Width() != 400 || out.Height() != 267 {
				b.Fatalf("unexpected result %v %v", out, err)
			}
			if d := math.Abs(opBenchMean(out) - opBenchMean(src)); d > 3 {
				b.Fatalf("mean moved by %g", d)
			}
			b.ReportAllocs()
			b.SetBytes(6000 * 4000 * int64(f.Channels()))
			for b.Loop() {
				if _, err := op.Apply(src); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkResizeHalf is a moderate reduction without the block pre-reduce.
func BenchmarkResizeHalf(b *testing.B) {
	src := opBenchImage(3000, 2000, NRGBA8)
	op := Resize(2000, 0, WithFilter(FilterLanczos3))
	b.ReportAllocs()
	b.SetBytes(3000 * 2000 * 4)
	for b.Loop() {
		if _, err := op.Apply(src); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRotate turns a 6 MP picture: an exact quarter turn and a free
// angle with the default Catmull-Rom filter.
func BenchmarkRotate(b *testing.B) {
	src := opBenchImage(3000, 2000, NRGBA8)
	for _, c := range []struct {
		name string
		deg  float64
	}{{"90", 90}, {"15", 15}} {
		b.Run(c.name, func(b *testing.B) {
			op := Rotate(c.deg)
			out, err := op.Apply(src)
			if err != nil {
				b.Fatal(err)
			}
			if c.deg == 90 && (out.Width() != 2000 || out.Height() != 3000) {
				b.Fatalf("quarter turn is %dx%d", out.Width(), out.Height())
			}
			b.ReportAllocs()
			b.SetBytes(3000 * 2000 * 4)
			for b.Loop() {
				if _, err := op.Apply(src); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
