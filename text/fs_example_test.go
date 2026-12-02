package text_test

import (
	"fmt"
	"os"

	"recursiveai.org/go/oneimage/text"
)

// AddFS loads every font under a directory. A program passes os.DirFS of a
// font directory, such as one of StandardFontDirs; this one uses the package's
// test fonts.
func ExampleFontCollection_AddFS() {
	c := text.NewFontCollection()
	fams, err := c.AddFS(os.DirFS("testdata/fonts/own"), ".")
	fmt.Println(len(fams) > 0, err, c.Len() > 0)
	// Output: true <nil> true
}
