package text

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
		{[]enum{StyleRegular, StyleBoldItalic}, func() encoding.TextUnmarshaler { return new(FontStyle) }, FontStyle(99)},
		{[]enum{DirectionAuto, DirectionRTL}, func() encoding.TextUnmarshaler { return new(Direction) }, Direction(99)},
		{[]enum{HorizontalTopBottom, VerticalMixedRightLeft}, func() encoding.TextUnmarshaler { return new(LayoutMode) }, LayoutMode(99)},
		{[]enum{HintingNone, HintingStandard}, func() encoding.TextUnmarshaler { return new(Hinting) }, Hinting(99)},
		{[]enum{BreakStandard, BreakWord}, func() encoding.TextUnmarshaler { return new(WordBreaking) }, WordBreaking(99)},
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
