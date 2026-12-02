package oneimage

import (
	"encoding/binary"
	"fmt"
	"image"
	"math"
)

// PackedRowBytes returns the bytes one row of width pixels takes in the packed
// form [Pixmap.CopyRegion] writes: interleaved samples, one byte each for
// 8-bit formats, two for 16-bit and half floats, four for float32.
func (p *Pixmap) PackedRowBytes(width int) int {
	return width * p.Format.Channels() * (p.Format.Sample.Bits() / 8)
}

// CopyRegion writes the pixels of the rectangle r (in the coordinates of
// p.Rect) into dst, row after row, each row starting stride bytes after the
// previous one. Samples are packed as PackedRowBytes says, with 16-bit and
// float samples big-endian (the order PNG stores them in). Bytes of dst
// between the end of a row and the start of the next are not touched.
//
// A rectangle that is empty or not inside the pixmap, a stride shorter than a
// row, or a dst too small for the last row is an [ErrOperation]; nothing is
// written then.
func (p *Pixmap) CopyRegion(dst []byte, stride int, r image.Rectangle) error {
	if r.Empty() || !r.In(p.Rect) {
		return fmt.Errorf("%w: region %v lies outside the %v pixmap", ErrOperation, r, p.Rect)
	}
	row := p.PackedRowBytes(r.Dx())
	if stride < row {
		return fmt.Errorf("%w: stride %d is shorter than a row of %d bytes", ErrOperation, stride, row)
	}
	need := int64(r.Dy()-1)*int64(stride) + int64(row)
	if need > int64(len(dst)) {
		return fmt.Errorf("%w: destination of %d bytes is smaller than the %d the region needs", ErrOperation, len(dst), need)
	}
	n := r.Dx() * p.Format.Channels()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		o := (y-p.Rect.Min.Y)*p.Stride + (r.Min.X-p.Rect.Min.X)*p.Format.Channels()
		out := dst[(y-r.Min.Y)*stride:]
		switch {
		case p.Pix8 != nil:
			copy(out[:n], p.Pix8[o:o+n])
		case p.Pix16 != nil:
			for i, v := range p.Pix16[o : o+n] {
				binary.BigEndian.PutUint16(out[2*i:], v)
			}
		default:
			for i, v := range p.PixF[o : o+n] {
				binary.BigEndian.PutUint32(out[4*i:], math.Float32bits(v))
			}
		}
	}
	return nil
}

// SingleFrameEncoder is implemented by encoders that write one picture. For
// them [Encode] passes only the first frame, with a loop count of zero.
type SingleFrameEncoder interface {
	Encoder
	// SingleFrame reports whether the encoder takes only one frame.
	SingleFrame() bool
}
