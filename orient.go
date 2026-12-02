package oneimage

import (
	"fmt"
	"image"
)

// ExifOrientation returns the orientation (1 to 8) stored in an Exif block (a
// TIFF stream as found in [Metadata.Exif]), or 1 when it holds none or is
// malformed. Only the SHORT form the Exif standard defines is read.
func ExifOrientation(exif []byte) int { return exifOrientation(exif) }

// Orient returns p permuted so that it is upright, given the Exif orientation
// o of the stored pixels (Exif 2.32 table 6): 2 mirrors left to right, 3
// rotates by 180 degrees, 4 mirrors top to bottom, 5 transposes, 6 rotates 90
// degrees clockwise, 7 transverses and 8 rotates 90 degrees counter-clockwise.
// Orientation 1 returns p itself; the others return a new Pixmap with bounds
// starting at the origin (swapped width and height for 5 to 8). Any other
// value is an [ErrOperation].
func Orient(p *Pixmap, o int) (*Pixmap, error) {
	if o < 1 || o > 8 {
		return nil, fmt.Errorf("%w: orientation %d is not 1 to 8", ErrOperation, o)
	}
	if o == 1 {
		return p, nil
	}
	w, h := p.Rect.Dx(), p.Rect.Dy()
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	q := NewPixmap(image.Rect(0, 0, ow, oh), p.Format)
	ch := p.Format.Channels()
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			si := p.offset(p.Rect.Min.X+sx, p.Rect.Min.Y+sy)
			di := y*q.Stride + x*ch
			switch {
			case p.Pix8 != nil:
				copy(q.Pix8[di:di+ch], p.Pix8[si:si+ch])
			case p.Pix16 != nil:
				copy(q.Pix16[di:di+ch], p.Pix16[si:si+ch])
			default:
				copy(q.PixF[di:di+ch], p.PixF[si:si+ch])
			}
		}
	}
	return q, nil
}
