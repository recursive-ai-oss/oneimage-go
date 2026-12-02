package oneimage

import (
	"encoding"
	"errors"
	"testing"
)

type textEnum interface {
	encoding.TextMarshaler
	String() string
}

func TestEnumTextRoundTrip(t *testing.T) {
	enums := []struct {
		name string
		vals []textEnum
		zero func() encoding.TextUnmarshaler
		next textEnum
	}{
		{"BlendMode", []textEnum{BlendNormal, BlendMultiply, BlendLuminosity}, func() encoding.TextUnmarshaler { return new(BlendMode) }, BlendMode(200)},
		{"AlphaComposition", []textEnum{CompSrcOver, CompXor, CompPlus}, func() encoding.TextUnmarshaler { return new(AlphaComposition) }, AlphaComposition(200)},
		{"RenderingIntent", []textEnum{Perceptual, RelativeColorimetric, Saturation, AbsoluteColorimetric}, func() encoding.TextUnmarshaler { return new(RenderingIntent) }, RenderingIntent(99)},
		{"Filter", []textEnum{FilterAuto, FilterLanczos3, FilterWelch}, func() encoding.TextUnmarshaler { return new(Filter) }, Filter(99)},
		{"Fit", []textEnum{FitContain, FitCover}, func() encoding.TextUnmarshaler { return new(Fit) }, Fit(99)},
		{"SampleType", []textEnum{Uint8, Uint16, Float32}, func() encoding.TextUnmarshaler { return new(SampleType) }, SampleType(99)},
		{"ColorModel", []textEnum{Gray, RGB, CMYK, Lab}, func() encoding.TextUnmarshaler { return new(ColorModel) }, ColorModel(99)},
		{"AlphaMode", []textEnum{AlphaNone, AlphaStraight, AlphaPremultiplied}, func() encoding.TextUnmarshaler { return new(AlphaMode) }, AlphaMode(99)},
		{"JPEGSubsampling", []textEnum{JPEGSubsample420, JPEGSubsample444}, func() encoding.TextUnmarshaler { return new(JPEGSubsampling) }, JPEGSubsampling(99)},
		{"TIFFCompression", []textEnum{TIFFCompressionNone, TIFFCompressionLZW, TIFFCompressionJPEG}, func() encoding.TextUnmarshaler { return new(TIFFCompression) }, TIFFCompression(12345)},
		{"Repetition", []textEnum{GradientClamp, GradientDontFill}, func() encoding.TextUnmarshaler { return new(Repetition) }, Repetition(99)},
		{"HatchStyle", []textEnum{HatchHorizontal, HatchMin}, func() encoding.TextUnmarshaler { return new(HatchStyle) }, HatchStyle(99)},
		{"PNGFilter", []textEnum{PNGFilterAdaptive, PNGFilterPaeth}, func() encoding.TextUnmarshaler { return new(PNGFilter) }, PNGFilter(99)},
		{"GIFDisposal", []textEnum{GIFDisposalNone, GIFDisposalPrevious}, func() encoding.TextUnmarshaler { return new(GIFDisposal) }, GIFDisposal(99)},
		{"FillRule", []textEnum{FillNonZero, FillEvenOdd}, func() encoding.TextUnmarshaler { return new(FillRule) }, FillRule(99)},
	}
	for _, e := range enums {
		for _, v := range e.vals {
			b, err := v.MarshalText()
			if err != nil || string(b) != v.String() {
				t.Errorf("%s %v: %q %v", e.name, v, b, err)
				continue
			}
			u := e.zero()
			if err := u.UnmarshalText([]byte(asciiUpperForTest(string(b)))); err != nil {
				t.Errorf("%s %q: %v", e.name, b, err)
				continue
			}
			if got := u.(textEnum).String(); got != v.String() {
				t.Errorf("%s round trip %q -> %q", e.name, v.String(), got)
			}
		}
		if _, err := e.next.MarshalText(); !errors.Is(err, ErrOperation) {
			t.Errorf("%s unknown value marshalled: %v", e.name, err)
		}
		if err := e.zero().UnmarshalText([]byte("no such name")); !errors.Is(err, ErrOperation) {
			t.Errorf("%s unknown name: %v", e.name, err)
		}
	}
}

func asciiUpperForTest(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}
