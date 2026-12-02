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

// NewPixmapFromBytes builds a pixmap of the given size and format from packed
// samples, the inverse of [Pixmap.CopyRegion]: rows start stride bytes apart
// (stride 0 means tightly packed), samples are interleaved, 16-bit and float
// samples are big-endian. The data is copied. A zero or oversized size, an
// invalid format, a stride shorter than a row or data shorter than the last
// row is an [ErrOperation]. Width and height are checked against
// [DefaultLimits] before anything is allocated.
func NewPixmapFromBytes(width, height int, f PixelFormat, data []byte, stride int) (*Pixmap, error) {
	if !f.Valid() || width < 1 || height < 1 {
		return nil, fmt.Errorf("%w: pixmap of %dx%d %v", ErrOperation, width, height, f)
	}
	if err := DefaultLimits().Resolved().CheckFrameBytes("pixmap", width, height, f.BytesPerPixel()); err != nil {
		return nil, err
	}
	p := NewPixmap(image.Rect(0, 0, width, height), f)
	return p, p.SetRegion(data, stride, p.Rect)
}

// SetRegion overwrites the rectangle r (in the coordinates of p.Rect) with
// packed samples, the inverse of [Pixmap.CopyRegion]: rows start stride bytes
// apart in src (stride 0 means tightly packed). A rectangle that is empty or
// not inside the pixmap, a stride shorter than a row or a src too short for
// the last row is an [ErrOperation]; nothing changes then.
func (p *Pixmap) SetRegion(src []byte, stride int, r image.Rectangle) error {
	if r.Empty() || !r.In(p.Rect) {
		return fmt.Errorf("%w: region %v lies outside the %v pixmap", ErrOperation, r, p.Rect)
	}
	row := p.PackedRowBytes(r.Dx())
	if stride == 0 {
		stride = row
	}
	if stride < row {
		return fmt.Errorf("%w: stride %d is shorter than a row of %d bytes", ErrOperation, stride, row)
	}
	if need := int64(r.Dy()-1)*int64(stride) + int64(row); need > int64(len(src)) {
		return fmt.Errorf("%w: %d bytes of data are fewer than the %d the region needs", ErrOperation, len(src), need)
	}
	n := r.Dx() * p.Format.Channels()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		o := (y-p.Rect.Min.Y)*p.Stride + (r.Min.X-p.Rect.Min.X)*p.Format.Channels()
		in := src[(y-r.Min.Y)*stride:]
		switch {
		case p.Pix8 != nil:
			copy(p.Pix8[o:o+n], in[:n])
		case p.Pix16 != nil:
			for i := range p.Pix16[o : o+n] {
				p.Pix16[o+i] = binary.BigEndian.Uint16(in[2*i:])
			}
		default:
			for i := range p.PixF[o : o+n] {
				p.PixF[o+i] = math.Float32frombits(binary.BigEndian.Uint32(in[4*i:]))
			}
		}
	}
	return nil
}
