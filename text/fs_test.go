package text

import (
	"errors"
	"os"
	"testing"
	"testing/fstest"
)

func TestAddFS(t *testing.T) {
	good, err := os.ReadFile("testdata/fonts/noto/NotoSans-Hinted-Subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	bold, err := os.ReadFile("testdata/fonts/noto/NotoSans-Subset-Bold-kern.ttf")
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"fonts/a/Regular.TTF":  {Data: good},
		"fonts/b/Bold.otf":     {Data: bold},
		"fonts/b/notes.txt":    {Data: []byte("not a font")},
		"fonts/c/broken.woff2": {Data: []byte("wOF2 broken")},
		"other/Skip.ttf":       {Data: good},
	}
	c := NewFontCollection()
	fams, err := c.AddFS(fsys, "fonts")
	if len(fams) == 0 || c.Len() == 0 {
		t.Fatalf("no families added (err %v)", err)
	}
	if err == nil {
		t.Fatal("broken font file did not report an error")
	}
	if !errors.Is(err, ErrFormat) {
		t.Fatalf("error %v does not wrap ErrFormat", err)
	}
	// Same tree, same result.
	c2 := NewFontCollection()
	fams2, _ := c2.AddFS(fsys, "fonts")
	if len(fams) != len(fams2) || fams[0].Name() != fams2[0].Name() {
		t.Fatal("AddFS is not deterministic")
	}
	if _, err := NewFontCollection().AddFS(fsys, "missing"); err == nil {
		t.Fatal("missing root accepted")
	}
	if len(StandardFontDirs()) == 0 {
		t.Fatal("no standard directories")
	}
}
