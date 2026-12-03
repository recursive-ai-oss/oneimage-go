package oneimage

import (
	"fmt"
	"image"
)

// DecodeRows implements [RowDecoder]: the page is decoded a block of strips
// or tiles at a time, aligned to the file's own strip or tile rows so that no
// block is decoded twice, and handed on in bands of at most rows rows. Only
// one such block row is in memory at once.
func (tiffDecoder) DecodeRows(data []byte, req *DecodeRequest, frame, rows int, yield func(*Pixmap) error) (bool, error) {
	if rows < 1 {
		return false, nil
	}
	lim := req.Limits.Resolved()
	_, pages, err := tiffOpen(data, lim, workersFor(req.Parallelism), false)
	if err != nil {
		return true, err
	}
	if frame < 0 || frame >= len(pages) {
		return true, fmt.Errorf("%w: frame %d of %d", ErrOperation, frame, len(pages))
	}
	p := pages[frame]
	region := p.bounds()
	if r := req.Region.Canon(); !r.Empty() {
		if !r.In(region) {
			return true, errRegionOutside(r, region)
		}
		region = r
	}
	ch := max(p.chunkH, 1)
	step := (rows + ch - 1) / ch * ch
	for y := region.Min.Y; y < region.Max.Y; {
		y1 := min(region.Max.Y, (y/ch)*ch+step)
		sub := image.Rect(region.Min.X, y, region.Max.X, y1)
		fr, err := p.decode(sub)
		if err != nil {
			return true, err
		}
		pm, ok := fr.(*Pixmap)
		if !ok {
			return true, errNoPixels()
		}
		for by := 0; by < sub.Dy(); by += rows {
			b := pixmapBand(pm, pm.Rect.Min.Y+by, pm.Rect.Min.Y+min(by+rows, sub.Dy()))
			b.Rect = b.Rect.Add(image.Pt(0, y-region.Min.Y))
			if err := yield(b); err != nil {
				return true, err
			}
		}
		y = y1
	}
	return true, nil
}
