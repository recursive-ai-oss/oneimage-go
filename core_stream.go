package oneimage

import (
	"fmt"
	"image"
	"iter"
)

// RowDecoder is implemented by decoders that can deliver a frame's rows in
// order while holding only a few of them, so a very large image can be
// processed in bands with memory that does not depend on its height. PNG
// (non-interlaced) and TIFF implement it; other decoders are reached through
// [Source.Bands] by decoding the frame and cutting it into bands.
type RowDecoder interface {
	// DecodeRows decodes frame number frame (0-based), or the rectangle
	// req.Region of it when that is not empty, and calls yield with
	// consecutive bands of at most rows rows, top to bottom. A band's bounds
	// start at x = 0 and at y = the band's first row counted from the top of
	// the region. The band is only valid until yield returns: the decoder may
	// reuse its memory for the next one. An error from yield stops the decode
	// and is returned unchanged.
	//
	// handled == false, with a nil error and before any yield, means this
	// file cannot be streamed (interlaced PNG, animation frames that depend
	// on earlier ones) and the caller should decode it another way.
	DecodeRows(data []byte, req *DecodeRequest, frame, rows int, yield func(band *Pixmap) error) (handled bool, err error)
}

func errRegionOutside(r, frame image.Rectangle) error {
	return fmt.Errorf("%w: region %v lies outside the %dx%d frame", ErrOperation, r, frame.Dx(), frame.Dy())
}

// pixmapBand returns rows [y0, y1) of p as a Pixmap sharing p's memory, with
// bounds starting at (0, y0 - p.Rect.Min.Y).
func pixmapBand(p *Pixmap, y0, y1 int) *Pixmap {
	b := &Pixmap{Rect: image.Rect(0, y0-p.Rect.Min.Y, p.Rect.Dx(), y1-p.Rect.Min.Y), Format: p.Format, Stride: p.Stride}
	a, e := (y0-p.Rect.Min.Y)*p.Stride, (y1-p.Rect.Min.Y)*p.Stride
	switch {
	case p.Pix8 != nil:
		b.Pix8 = p.Pix8[a:e]
	case p.Pix16 != nil:
		b.Pix16 = p.Pix16[a:e]
	default:
		b.PixF = p.PixF[a:e]
	}
	return b
}

// decodeRegionRows decodes a region through a RowDecoder into one pixmap that
// holds only the region. ok is false when the decoder declined to stream.
func decodeRegionRows(f Format, rd RowDecoder, data []byte, req *DecodeRequest) (img *Image, ok bool, err error) {
	info, err := f.Decoder.Identify(data, req.Limits)
	if err != nil {
		return nil, true, err
	}
	r := req.Region
	if !r.In(image.Rect(0, 0, info.Width, info.Height)) {
		return nil, true, errRegionOutside(r, image.Rect(0, 0, info.Width, info.Height))
	}
	var out *Pixmap
	handled, err := rd.DecodeRows(data, req, 0, 256, func(b *Pixmap) error {
		if out == nil {
			if err := req.Limits.CheckFrameBytes(f.Name, r.Dx(), r.Dy(), b.Format.BytesPerPixel()); err != nil {
				return err
			}
			out = NewPixmap(image.Rect(0, 0, r.Dx(), r.Dy()), b.Format)
		}
		return out.CopyFromImage(b, 0, b.Rect.Min.Y)
	})
	if !handled || err != nil {
		return nil, handled, err
	}
	if out == nil {
		return nil, true, &FormatError{Format: f.Name, Msg: "no rows decoded"}
	}
	return &Image{Format: f.Name, Frames: []Frame{{Image: out}}, Metadata: info.Metadata, Details: info.Details}, true, nil
}

// Bands calls for frame i of the file, or for the rectangle r of it (an empty
// r means the whole frame), the bands of at most rows rows, top to bottom, as
// Pixmaps whose bounds start at x = 0 and at y = the band's first row counted
// from the top of r. rows <= 0 picks about one mebibyte per band.
//
// Memory depends on the format. For PNG (not interlaced, not animated) and
// TIFF only the band is held, whatever the image's height; this is how an
// image taller than [Limits.MaxFrameBytes] allows can be read, filtered and
// written out (see [PNGWriter]). For every other format, and when the file's
// orientation has to be applied, the frame is decoded whole (subject to the
// limits) and cut into bands, which saves nothing but gives one interface.
//
// A band is valid only until the next iteration: copy it to keep it. The
// compressed file stays in memory, as everywhere in Source. The iterator
// yields the first error, if any, and then stops; breaking out of the loop
// stops the decode.
func (s *Source) Bands(i int, r image.Rectangle, rows int) iter.Seq2[*Pixmap, error] {
	return func(yield func(*Pixmap, error) bool) {
		if i < 0 || i >= s.info.Frames {
			yield(nil, fmt.Errorf("%w: frame %d of %d", ErrOperation, i, s.info.Frames))
			return
		}
		fb := image.Rect(0, 0, s.info.FrameInfo[i].Width, s.info.FrameInfo[i].Height)
		if r.Empty() {
			r = fb
		}
		if !r.In(fb) {
			yield(nil, errRegionOutside(r, fb))
			return
		}
		if rows <= 0 {
			rows = max(1, (1<<20)/(r.Dx()*4))
		}
		handled, err := s.rowsDirect(i, r, rows, func(b *Pixmap) error {
			if err := s.cfg.cancelled(); err != nil {
				return err
			}
			if !yield(b, nil) {
				return errStopBands
			}
			return nil
		})
		if handled {
			if err != nil && err != errStopBands {
				yield(nil, err)
			}
			return
		}
		// Whole-frame fallback.
		fr, err := s.Frame(i)
		if err != nil {
			yield(nil, err)
			return
		}
		pm := FromImage(fr.Image)
		if pm == nil {
			yield(nil, errNoPixels())
			return
		}
		for y := r.Min.Y; y < r.Max.Y; y += rows {
			if err := s.cfg.cancelled(); err != nil {
				yield(nil, err)
				return
			}
			y1 := min(y+rows, r.Max.Y)
			b := pixmapBand(pm, y+pm.Rect.Min.Y, y1+pm.Rect.Min.Y)
			if r.Min.X != 0 || r.Max.X != fb.Dx() {
				var cerr error
				b, cerr = b.CloneRegion(image.Rect(r.Min.X, 0, r.Max.X, b.Rect.Dy()))
				if cerr != nil {
					yield(nil, cerr)
					return
				}
			}
			b.Rect = image.Rect(0, y-r.Min.Y, r.Dx(), y1-r.Min.Y)
			if !yield(b, nil) {
				return
			}
		}
	}
}

// rowsDirect streams frame i, rectangle r, straight from a RowDecoder when the
// format has one, the file needs no orientation change and the frame is not
// already decoded. handled is false when the caller must decode it otherwise.
func (s *Source) rowsDirect(i int, r image.Rectangle, rows int, yield func(*Pixmap) error) (handled bool, err error) {
	rd, ok := s.format.Decoder.(RowDecoder)
	if !ok || !s.noRotation() {
		return false, nil
	}
	s.mu.Lock()
	have := s.full || len(s.frames) > i
	s.mu.Unlock()
	if have {
		return false, nil
	}
	if err := s.checkSource(); err != nil {
		return true, err
	}
	req := s.cfg.req
	req.Limits = req.Limits.Resolved()
	req.ScaleDenominator = 0
	req.Region = r
	if r == image.Rect(0, 0, s.info.FrameInfo[i].Width, s.info.FrameInfo[i].Height) {
		req.Region = image.Rectangle{}
	}
	s.mu.Lock()
	data, err := s.bytes()
	s.mu.Unlock()
	if err != nil {
		return true, err
	}
	return rd.DecodeRows(data, &req, i, rows, yield)
}

var errStopBands = fmt.Errorf("oneimage: bands stopped")
