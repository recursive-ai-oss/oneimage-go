package woff

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"testing"

	"recursiveai.org/go/onefont"
)

const fonts = "../../text/testdata/fonts/"

func read(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(fonts + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sameFont compares two faces glyph by glyph: advances and outlines.
func sameFont(t *testing.T, a, b *onefont.Face) {
	t.Helper()
	if a.NumGlyphs() != b.NumGlyphs() || a.UnitsPerEm() != b.UnitsPerEm() {
		t.Fatalf("glyphs %d/%d upem %d/%d", a.NumGlyphs(), b.NumGlyphs(), a.UnitsPerEm(), b.UnitsPerEm())
	}
	for g := 0; g < a.NumGlyphs(); g++ {
		id := onefont.GlyphID(g)
		ha, la := a.HMetrics(id)
		hb, lb := b.HMetrics(id)
		if ha != hb || la != lb {
			t.Fatalf("glyph %d metrics %d,%d vs %d,%d", g, ha, la, hb, lb)
		}
		pa, ea := a.GlyphPath(id)
		pb, eb := b.GlyphPath(id)
		if (ea == nil) != (eb == nil) || !reflect.DeepEqual(pa.Segments, pb.Segments) {
			t.Fatalf("glyph %d outline differs", g)
		}
	}
}

func TestWOFF1TablesEqualSource(t *testing.T) {
	src := read(t, "noto/NotoSans-Subset-Regular.ttf")
	out, err := Unpack(read(t, "noto/NotoSans-Subset-Regular.woff"), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	a, err := onefont.Parse(src)
	b, err2 := onefont.Parse(out)
	if err != nil || err2 != nil {
		t.Fatal(err, err2)
	}
	for _, tag := range a.Tags() {
		ta, tb := a.Table(tag), b.Table(tag)
		if tag == onefont.TagHead && len(ta) == len(tb) && len(ta) > 36 {
			// The checksum adjustment and the modified time belong to the file.
			ta, tb = ta[36:], tb[36:]
		}
		if !bytes.Equal(ta, tb) {
			t.Errorf("table %v differs", tag)
		}
	}
	if len(a.Tags()) != len(b.Tags()) {
		t.Errorf("tables %d vs %d", len(a.Tags()), len(b.Tags()))
	}
}

func TestWOFF2OutlinesEqualSource(t *testing.T) {
	src := read(t, "noto/NotoSans-Subset-Regular.ttf")
	out, err := Unpack(read(t, "noto/NotoSans-Subset-Regular.woff2"), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := onefont.Parse(src)
	b, err := onefont.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	sameFont(t, a, b)
	for _, tag := range []onefont.Tag{onefont.TagCmap, onefont.TagHmtx, onefont.TagGSUB, onefont.TagGPOS} {
		if !bytes.Equal(a.Table(tag), b.Table(tag)) {
			t.Errorf("table %v differs", tag)
		}
	}
}

func TestDamaged(t *testing.T) {
	for _, n := range []string{"own/damaged/woff-truncated.bin", "own/damaged/woff2-truncated.bin"} {
		if _, err := Unpack(read(t, n), Limits{}); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", n, err)
		}
	}
	w2 := read(t, "noto/NotoSans-Subset-Regular.woff2")
	for n := 0; n < len(w2); n += 97 {
		if _, err := Unpack(w2[:n], Limits{}); err == nil {
			t.Fatalf("truncated at %d unpacked", n)
		}
	}
}

func TestLimit(t *testing.T) {
	w2 := read(t, "noto/NotoSans-Subset-Regular.woff2")
	if _, err := Unpack(w2, Limits{MaxTable: 1000, MaxTotal: 1 << 20}); !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v", err)
	}
}

func FuzzUnpack(f *testing.F) {
	f.Add(read(f, "noto/NotoSans-Subset-Regular.woff"))
	f.Add(read(f, "noto/NotoSans-Subset-Regular.woff2"))
	f.Add(read(f, "own/KitBox-Regular.woff"))
	lim := Limits{MaxTable: 1 << 22, MaxTotal: 1 << 23}
	f.Fuzz(func(t *testing.T, b []byte) {
		out, err := Unpack(b, lim)
		out2, err2 := Unpack(b, lim)
		if (err == nil) != (err2 == nil) || !bytes.Equal(out, out2) {
			t.Fatal("not deterministic")
		}
		if err == nil {
			if f, err := onefont.Parse(out); err == nil {
				for g := 0; g < f.NumGlyphs() && g < 64; g++ {
					f.GlyphPath(onefont.GlyphID(g))
				}
			}
		}
	})
}
