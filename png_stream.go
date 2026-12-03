package oneimage

import (
	"errors"
	"image"
	"io"

	"recursiveai.org/go/oneimage/internal/flate"
)

// DecodeRows implements [RowDecoder] for non-interlaced, non-animated PNG:
// scanlines are inflated, unfiltered and converted one at a time, so only the
// requested band is ever held in memory. Interlaced files and APNG report
// handled == false, since their rows are not available in order.
func (pngDecoder) DecodeRows(data []byte, req *DecodeRequest, frame, rows int, yield func(*Pixmap) error) (bool, error) {
	if frame != 0 || rows < 1 {
		return false, nil
	}
	lim := req.Limits.Resolved()
	f, err := parsePNG(data, lim, pngParseOpts{})
	if err != nil {
		return true, err
	}
	h := f.hdr
	if f.hasACTL || h.interlaced || (req.KeepIndexed && h.ct == 3) {
		return false, nil
	}
	region := image.Rect(0, 0, h.w, h.h)
	if r := req.Region.Canon(); !r.Empty() {
		if !r.In(region) {
			return true, errRegionOutside(r, region)
		}
		region = r
	}
	w := &pngWork{f: f, lim: lim, par: workersFor(req.Parallelism)}
	return true, w.pngStreamRows(h, region, rows, yield)
}

// pngStreamRows is the row-at-a-time form of decodeImage for the
// non-interlaced case. The band handed to yield is reused for the next one.
func (w *pngWork) pngStreamRows(h pngHeader, region image.Rectangle, rows int, yield func(*Pixmap) error) error {
	f, lim := w.f, w.lim
	if err := lim.CheckFrame(pngName, h.w, h.h); err != nil {
		return err
	}
	raw := pngRawSize(h.w, h.h, h.ct, h.depth, false)
	if float64(raw) > lim.MaxExpansionRatio*float64(f.idatSize)+1<<16 {
		return &LimitError{Format: pngName, Limit: "expansion ratio", Value: raw, Max: int64(lim.MaxExpansionRatio)}
	}
	out := pngOutFormat(h, f.hasTRNS, false)
	outCh := out.Channels()
	rw := region.Dx()
	rows = min(rows, region.Dy())
	if err := lim.CheckFrameBytes(pngName, rw, rows, out.BytesPerPixel()); err != nil {
		return err
	}
	band := NewPixmap(image.Rect(0, 0, rw, rows), out)
	u := newPNGUnpacker(f, h, outCh, false)
	full := rw == h.w
	var tmp8 []byte
	var tmp16 []uint16
	if !full {
		if out.Sample == Uint8 {
			tmp8 = make([]byte, h.w*outCh)
		} else {
			tmp16 = make([]uint16, h.w*outCh)
		}
	}

	zr := flate.NewZlibReader(nil)
	zr.Reset(&segReader{segs: append([][]byte(nil), f.idat...)}, true)
	zr.SetLimits(raw+1<<20, lim.MaxExpansionRatio)

	bitsPP := pngChannels(h.ct) * int(h.depth)
	bpp := max(1, bitsPP/8)
	rowBytes := (h.w*bitsPP + 7) / 8
	cur, prev := make([]byte, rowBytes+1), make([]byte, rowBytes+1)

	filled := 0 // rows in band
	flush := func(y0 int) error {
		if filled == 0 {
			return nil
		}
		v := &Pixmap{Rect: image.Rect(0, y0-region.Min.Y, rw, y0-region.Min.Y+filled), Format: out, Stride: band.Stride}
		if band.Pix8 != nil {
			v.Pix8 = band.Pix8[:filled*band.Stride]
		} else {
			v.Pix16 = band.Pix16[:filled*band.Stride]
		}
		filled = 0
		return yield(v)
	}
	for y := 0; y < region.Max.Y; y++ {
		if _, err := io.ReadFull(zr, cur); err != nil {
			return w.mapReadErr(err)
		}
		if err := pngUnfilter(cur[0], cur[1:], prev[1:], bpp); err != nil {
			return err
		}
		if y >= region.Min.Y {
			line := cur[1:]
			if out.Sample == Uint8 {
				dst := tmp8
				if full {
					dst = band.Pix8[filled*band.Stride : (filled+1)*band.Stride]
				}
				if err := u.unpack8(dst, line, h.w); err != nil {
					return pngFormatErr("%v", err)
				}
				if !full {
					copy(band.Pix8[filled*band.Stride:], dst[region.Min.X*outCh:region.Max.X*outCh])
				}
			} else {
				dst := tmp16
				if full {
					dst = band.Pix16[filled*band.Stride : (filled+1)*band.Stride]
				}
				u.unpack16(dst, line, h.w)
				if !full {
					copy(band.Pix16[filled*band.Stride:], dst[region.Min.X*outCh:region.Max.X*outCh])
				}
			}
			filled++
			if filled == rows {
				if err := flush(y + 1 - filled); err != nil {
					return err
				}
			}
		}
		cur, prev = prev, cur
	}
	if err := flush(region.Max.Y - filled); err != nil {
		return err
	}
	if region.Max.Y == h.h {
		// Image data complete: check the zlib trailer like a whole decode.
		if _, err := io.Copy(io.Discard, io.LimitReader(zr, 1<<22)); errors.Is(err, flate.ErrChecksum) {
			return pngFormatErr("zlib checksum mismatch")
		}
	}
	return nil
}
