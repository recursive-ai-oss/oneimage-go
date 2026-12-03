package layers_test

import (
	"fmt"
	"image/color"

	"recursiveai.org/go/oneimage/layers"
)

// All walks the layers bottom first, parents before their children, with the
// nesting depth.
func ExampleDocument_All() {
	doc, _ := layers.NewDocument(4, 4, layers.DocumentOptions{})
	a, _ := doc.NewSolidFillLayer("a", color.NRGBA{A: 255})
	g := doc.NewGroup("g", true)
	b, _ := doc.NewSolidFillLayer("b", color.NRGBA{A: 255})
	doc.Root().Add(a)
	doc.Root().Add(g)
	g.Add(b)
	for l, depth := range doc.All() {
		fmt.Println(depth, l.Name())
	}
	// Output:
	// 1 a
	// 1 g
	// 2 b
}
