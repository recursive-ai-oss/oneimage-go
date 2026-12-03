package bench

import (
	"bytes"
	"testing"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/math/fixed"

	"recursiveai.org/go/oneimage/text"
)

// BenchmarkTextWrapShaped lays out 24,000 characters in 600 pixel lines with
// OpenType shaping on both sides: go-text/typesetting shapes the paragraph
// with its HarfBuzz port and wraps it with its line wrapper.
func BenchmarkTextWrapShaped(b *testing.B) {
	s := textSample(24000)
	face, err := font.ParseTTF(bytes.NewReader(goregular.TTF))
	if err != nil {
		b.Fatal(err)
	}
	runes := []rune(s)
	var shaper shaping.HarfbuzzShaper
	var wrapper shaping.LineWrapper
	theirs := func() int {
		out := shaper.Shape(shaping.Input{
			Text: runes, RunStart: 0, RunEnd: len(runes), Direction: di.DirectionLTR,
			Face: face, Size: fixed.I(16), Script: language.Latin, Language: language.NewLanguage("en"),
		})
		lines, _ := wrapper.WrapParagraph(shaping.WrapConfig{}, 600, runes, shaping.NewSliceIterator([]shaping.Output{out}))
		return len(lines)
	}
	n := theirs()
	o := &text.Options{Font: textFont(b, 16), WrappingLength: 600}
	m, err := text.Measure(s, o)
	if err != nil {
		b.Fatal(err)
	}
	if d := m.LineCount - n; d < -n/20 || d > n/20 {
		b.Fatalf("line counts differ: ours %d, go-text %d", m.LineCount, n)
	}
	b.Run("impl=gotext", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			theirs()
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
