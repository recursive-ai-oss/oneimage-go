package oneimage

import (
	"fmt"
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
	return geomPermute(p, o), nil
}
