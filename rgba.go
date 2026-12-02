package oneimage

import (
	"fmt"
	"image"
)

func errNoPixels() error { return fmt.Errorf("%w: frame without pixels", ErrOperation) }

// straightRGBA returns the pixels of img as tight straight-alpha RGBA bytes
// (4 per pixel, no row padding), sharing the pixels' memory when they already
// have that layout. Any gray, RGB or palette image is accepted; CMYK and Lab
// are not (colour conversion needs a profile).
func straightRGBA(img image.Image) (pix []uint8, w, h int, err error) {
	p := FromImage(img)
	if p == nil {
		return nil, 0, 0, errNoPixels()
	}
	q := p
	if f := p.Format; f.Sample == Uint8 && f.Model == RGB && f.Alpha == AlphaPremultiplied && opaque8(p) {
		// Equal bytes under both alpha labels when nothing is transparent.
		v := *p
		v.Format = RGBA8
		q = &v
	} else {
		var err error
		if q, err = p.Convert(RGBA8); err != nil {
			return nil, 0, 0, err
		}
	}
	w, h = q.Rect.Dx(), q.Rect.Dy()
	if q.Stride == 4*w {
		return q.Pix8[:4*w*h], w, h, nil
	}
	pix = make([]uint8, 4*w*h)
	for y := 0; y < h; y++ {
		copy(pix[4*w*y:4*w*(y+1)], q.Pix8[y*q.Stride:y*q.Stride+4*w])
	}
	return pix, w, h, nil
}
