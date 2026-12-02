package text

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
)

const benchFont = "testdata/fonts/noto/NotoSans-Subset-Regular.ttf"

var benchWords = strings.Fields("the quick brown fox jumps over a lazy dog and then rests while waiting for another day to begin")

func benchText(chars int) string {
	var sb strings.Builder
	for i := 0; sb.Len() < chars; i++ {
		sb.WriteString(benchWords[i%len(benchWords)])
		sb.WriteByte(' ')
	}
	return sb.String()
}

func BenchmarkMeasure(b *testing.B) {
	f := loadTestFont(b, benchFont, 16)
	o := &Options{Font: f}
	s := benchText(200)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Measure(s, o); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkWrap24k wraps 24,000 characters into lines of 600 px.
func BenchmarkWrap24k(b *testing.B) {
	f := loadTestFont(b, benchFont, 16)
	o := &Options{Font: f, WrappingLength: 600}
	s := benchText(24000)
	m, err := Measure(s, o)
	if err != nil || m.LineCount < 100 {
		b.Fatalf("lines %d err %v", m.LineCount, err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Measure(s, o); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDrawParagraph draws about 600 characters on a 640x400 image.
func BenchmarkDrawParagraph(b *testing.B) {
	f := loadTestFont(b, benchFont, 16)
	o := &Options{Font: f, WrappingLength: 600, Origin: oneimage.Vec2{X: 20, Y: 20}}
	s := benchText(600)
	img := oneimage.NewPixmap(image.Rect(0, 0, 640, 400), oneimage.NRGBA8)
	br := oneimage.SolidBrush(color.NRGBA{0, 0, 0, 255})
	b.ReportAllocs()
	for b.Loop() {
		if err := Draw(img, s, o, br, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDrawParagraphHinted(b *testing.B) {
	f := loadTestFont(b, "testdata/fonts/noto/NotoSans-Hinted-Subset.ttf", 13)
	o := &Options{Font: f, WrappingLength: 600, Origin: oneimage.Vec2{X: 20, Y: 20}, Hinting: HintingStandard}
	s := benchText(600)
	img := oneimage.NewPixmap(image.Rect(0, 0, 640, 400), oneimage.NRGBA8)
	br := oneimage.SolidBrush(color.NRGBA{0, 0, 0, 255})
	b.ReportAllocs()
	for b.Loop() {
		if err := Draw(img, s, o, br, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkColourGlyph(b *testing.B) {
	f := loadTestFont(b, fontColrV1, 64)
	o := &Options{Font: f, Origin: oneimage.Vec2{X: 10, Y: 10}}
	img := oneimage.NewPixmap(image.Rect(0, 0, 200, 150), oneimage.NRGBA8)
	br := oneimage.SolidBrush(color.NRGBA{0, 0, 0, 255})
	b.ReportAllocs()
	for b.Loop() {
		if err := Draw(img, "\U000F0100", o, br, nil); err != nil {
			b.Fatal(err)
		}
	}
}
