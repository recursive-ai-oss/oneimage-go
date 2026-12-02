package oneimage_test

import (
	"context"
	"fmt"
	"image"

	"recursiveai.org/go/oneimage"
)

// Steps chain in reading order; Around moves the fixed point.
func ExampleMatrix3x2_Around() {
	turn := oneimage.RotationMatrix(90).Around(10, 10)
	fmt.Printf("%.0f\n", turn.Apply(oneimage.Vec2{X: 20, Y: 10}))
	m := oneimage.IdentityMatrix.Scale(2, 2).Translate(1, 0)
	fmt.Println(m.Apply(oneimage.Vec2{X: 3, Y: 4}))
	// Output:
	// {10 20}
	// {7 8}
}

// A Matrix3x2 converts to the 3x3 form perspective uses and back.
func ExampleMatrix3x2_Matrix() {
	m := oneimage.TranslationMatrix(5, 6)
	back, ok := m.Matrix().Affine()
	fmt.Println(back == m, ok)
	// Output: true true
}

// A context stops a decode; the same options work with every call.
func ExampleDecodeContext() {
	var buf []byte
	{
		src := oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8)
		b, err := oneimage.EncodeBytes(src, "png", nil)
		if err != nil {
			fmt.Println(err)
			return
		}
		buf = b
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := oneimage.DecodeBytesContext(ctx, buf, oneimage.WithLimits(oneimage.DefaultLimits()), oneimage.WithParallelism(1))
	fmt.Println(err)
	// Output: context canceled
}
