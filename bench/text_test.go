package bench

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/text"
)

var textWords = strings.Fields("the quick brown fox jumps over a lazy dog and then rests while waiting for another day to begin")

func textSample(chars int) string {
	var sb strings.Builder
	for i := 0; sb.Len() < chars; i++ {
		sb.WriteString(textWords[i%len(textWords)])
		sb.WriteByte(' ')
	}
	return sb.String()
}

func textFace(tb testing.TB, size float64) font.Face {
	f, err := opentype.Parse(goregular.TTF)
	if err != nil {
		tb.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		tb.Fatal(err)
	}
	return face
}

// xwrap breaks s greedily into lines no wider than width, the layout step
// x/image leaves to the caller: it measures each word with the face.
func xwrap(d *font.Drawer, s string, width int) []string {
	limit := fixed.I(width)
	space := d.MeasureString(" ")
	var lines []string
	var cur strings.Builder
	var curW fixed.Int26_6
	for _, w := range strings.Fields(s) {
		ww := d.MeasureString(w)
		if cur.Len() > 0 && curW+space+ww > limit {
			lines = append(lines, cur.String())
			cur.Reset()
			curW = 0
		}
		if cur.Len() > 0 {
			cur.WriteByte(' ')
			curW += space
		}
		cur.WriteString(w)
		curW += ww
	}
	if cur.Len() > 0 {
		lines = append(lines, cur.String())
	}
	return lines
}

func textFont(tb testing.TB, size float64) *text.Font {
	f, err := text.ParseFont(goregular.TTF, size)
	if err != nil {
		tb.Fatal(err)
	}
	return f
}

// BenchmarkTextWrap times laying out 24,000 characters in 600 pixel lines
// (line breaking and measurement, no drawing).
func BenchmarkTextWrap(b *testing.B) {
	s := textSample(24000)
	face := textFace(b, 16)
	d := &font.Drawer{Face: face}
	lines := xwrap(d, s, 600)
	o := &text.Options{Font: textFont(b, 16), WrappingLength: 600}
	m, err := text.Measure(s, o)
	if err != nil {
		b.Fatal(err)
	}
	if dl := m.LineCount - len(lines); dl < -len(lines)/20 || dl > len(lines)/20 {
		b.Fatalf("line counts differ: ours %d, x/image %d", m.LineCount, len(lines))
	}
	b.Run("impl=xfont", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			xwrap(d, s, 600)
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := text.Measure(s, o); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func inkSum(img image.Image) float64 {
	b := img.Bounds()
	var s float64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			s += 1 - float64(r+g+bl)/(3*65535)
		}
	}
	return s
}

// BenchmarkTextDraw times wrapping and drawing a 600 character paragraph in
// black on white at 16 px.
func BenchmarkTextDraw(b *testing.B) {
	s := textSample(600)
	face := textFace(b, 16)
	draw := func() *image.RGBA {
		dst := image.NewRGBA(image.Rect(0, 0, 640, 400))
		for i := range dst.Pix {
			dst.Pix[i] = 255
		}
		d := &font.Drawer{Dst: dst, Src: image.NewUniform(color.Black), Face: face}
		m := face.Metrics()
		for i, line := range xwrap(d, s, 600) {
			d.Dot = fixed.Point26_6{X: fixed.I(20), Y: fixed.I(20) + m.Ascent + fixed.Int26_6(i)*m.Height}
			d.DrawString(line)
		}
		return dst
	}
	o := &text.Options{Font: textFont(b, 16), WrappingLength: 600, Origin: oneimage.Vec2{X: 20, Y: 20}}
	br := oneimage.SolidBrush(color.NRGBA{0, 0, 0, 255})
	paint := func() *oneimage.Pixmap {
		pm := oneimage.NewPixmap(image.Rect(0, 0, 640, 400), oneimage.NRGBA8)
		if err := pm.ClearColor(color.NRGBA{255, 255, 255, 255}); err != nil {
			b.Fatal(err)
		}
		if err := text.Draw(pm, s, o, br, nil); err != nil {
			b.Fatal(err)
		}
		return pm
	}
	theirs, ours := draw(), paint()
	it, io := inkSum(theirs), inkSum(ours)
	if io < it*0.85 || io > it*1.15 {
		b.Fatalf("ink differs: ours %.0f, x/image %.0f", io, it)
	}
	b.Run("impl=xfont", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			draw()
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			paint()
		}
	})
}
