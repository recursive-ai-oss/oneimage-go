package metafile

import (
	"encoding"
	"testing"
)

func TestEnumText(t *testing.T) {
	type enum interface {
		encoding.TextMarshaler
		String() string
	}
	cases := []struct {
		vals []enum
		zero func() encoding.TextUnmarshaler
		bad  enum
	}{
		{[]enum{KindEMF, KindWMF}, func() encoding.TextUnmarshaler { return new(Kind) }, Kind(9)},
		{[]enum{MoveTo, Close}, func() encoding.TextUnmarshaler { return new(Verb) }, Verb(9)},
		{[]enum{MixBlack, MixWhite}, func() encoding.TextUnmarshaler { return new(MixMode) }, MixMode(99)},
		{[]enum{WrapTile, WrapClamp}, func() encoding.TextUnmarshaler { return new(EdgeWrap) }, EdgeWrap(99)},
		{[]enum{SeverityInfo, SeverityError}, func() encoding.TextUnmarshaler { return new(Severity) }, Severity(9)},
		{[]enum{NonZero, EvenOdd}, func() encoding.TextUnmarshaler { return new(FillRule) }, FillRule(9)},
	}
	for _, c := range cases {
		for _, v := range c.vals {
			b, err := v.MarshalText()
			if err != nil || string(b) != v.String() {
				t.Errorf("%T %v: %q %v", v, v, b, err)
				continue
			}
			u := c.zero()
			if err := u.UnmarshalText([]byte(upperASCII(string(b)))); err != nil {
				t.Errorf("%T %q: %v", v, b, err)
				continue
			}
			if got := u.(enum).String(); got != v.String() {
				t.Errorf("%T round trip %q -> %q", v, v.String(), got)
			}
		}
		if _, err := c.bad.MarshalText(); err == nil {
			t.Errorf("%T: unknown value marshalled", c.bad)
		}
		if err := c.zero().UnmarshalText([]byte("no such name")); err == nil {
			t.Errorf("%T: unknown name accepted", c.bad)
		}
	}
}

func upperASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}
