package oneimage

import (
	"image"
)

// jpegStreamWindow is how many MCU rows the streaming decoder keeps: the rows
// being decoded, those still waiting for the next chroma row that fancy
// upsampling needs, and one of margin.
const jpegStreamWindow = 6

// DecodeRows implements [RowDecoder] for baseline and extended-sequential
// Huffman JPEG with one interleaved scan (what cameras and encoders write by
// default), 8-bit samples, at full size. Decoded samples are kept in a window
// of a few MCU rows and converted to output pixels as soon as the chroma rows
// that upsampling needs have been decoded, so memory does not depend on the
// image's height. The pixels equal those of a whole decode.
//
// Progressive, arithmetic-coded, multi-scan, 12-bit and scaled decodes report
// handled == false: their samples are not final until the whole file is read.
func (jpegDecoder) DecodeRows(data []byte, req *DecodeRequest, frame, rows int, yield func(*Pixmap) error) (bool, error) {
	if frame != 0 || rows < 1 || req.ScaleDenominator > 1 {
		return false, nil
	}
	d := newJPEGDec(data, req.Limits.Resolved(), req.Parallelism, nil)
	if d.parseHeader() != nil || !d.haveFrame || d.prog || d.arith || d.prec != 8 {
		return false, nil
	}
	body := d.jpegStreamScanHeader()
	if body == nil {
		return false, nil
	}
	n := len(d.comps)
	if (n != 1 && n != 3 && n != 4) || int(body[0]) != n {
		return false, nil
	}
	if n == 1 && (d.comps[0].h != 1 || d.comps[0].v != 1) {
		return false, nil
	}
	realH := d.height
	full := image.Rect(0, 0, d.width, realH)
	region := full
	if r := req.Region.Canon(); !r.Empty() {
		if !r.In(full) {
			return true, errRegionOutside(r, full)
		}
		region = r
	}

	// Geometry through the ordinary setup, but for a window of rows only; the
	// fields that depend on the real height are put right afterwards.
	mcuH := 8 * d.vmax
	winH := min(realH, jpegStreamWindow*mcuH)
	d.height = winH
	if err := d.setup(); err != nil {
		return true, err
	}
	d.height = realH
	d.mcusY = (realH + mcuH - 1) / mcuH
	d.outH = realH
	rowsPerMCU := make([]int, n)
	for i := range d.comps {
		c := &d.comps[i]
		rowsPerMCU[i] = c.v * 8
		c.bh = ((realH*c.v+d.vmax-1)/d.vmax + 7) / 8
		c.ch = (realH*c.v*8 + d.vmax*8 - 1) / (d.vmax * 8)
	}
	winMCU := (winH + mcuH - 1) / mcuH
	nby1 := make([]int, n)
	for i := range d.comps {
		nby1[i] = d.comps[i].nby1
	}

	sc, err := d.jpegStreamScan(body)
	if err != nil {
		return true, err
	}

	cs := d.colorSpace()
	var pf PixelFormat
	switch cs {
	case jcGray:
		pf = Gray8
	case jcRGB, jcYCbCr:
		pf = RGB8
	default:
		pf = CMYK8
	}
	rw := region.Dx()
	rows = min(rows, region.Dy())
	if err := d.lim.CheckFrameBytes(jpegName, rw, rows, pf.BytesPerPixel()); err != nil {
		return true, err
	}
	band := NewPixmap(image.Rect(0, 0, rw, rows), pf)

	wm, nm := 0, 0 // first MCU row in the window, and how many it holds
	yNext := region.Min.Y
	ri := d.restart
	rst := 0
	for m := 0; m < d.mcusY && yNext < region.Max.Y; m++ {
		if err := d.cancelled(); err != nil {
			return true, err
		}
		if nm == winMCU {
			// Drop the MCU rows nothing needs any more.
			keep := winMCU
			for i := range d.comps {
				c := &d.comps[i]
				lo := max(0, yNext/c.vf-1) / rowsPerMCU[i]
				keep = min(keep, lo-wm)
			}
			if keep <= 0 {
				return true, jpegFormatErr("streaming window too small")
			}
			for i := range d.comps {
				c := &d.comps[i]
				cut := keep * rowsPerMCU[i] * c.pstride
				if c.p8 != nil {
					copy(c.p8, c.p8[cut:])
				}
			}
			wm += keep
			nm -= keep
		}
		// MCU rows wholly above the region are entropy-decoded but not
		// transformed, as in a region decode.
		for i := range d.comps {
			c := &d.comps[i]
			c.nby1 = nby1[i]
			if (m+1)*rowsPerMCU[i] <= max(0, region.Min.Y/c.vf-1) {
				c.nby1 = 0
			}
		}
		for mx := 0; mx < d.mcusX; mx++ {
			mcu := m*d.mcusX + mx
			if ri > 0 && mcu > 0 && mcu%ri == 0 {
				if err := d.restartScan(sc, rst&7); err != nil {
					return true, err
				}
				rst++
			}
			for si, c := range sc.comps {
				for v := 0; v < c.v; v++ {
					for h := 0; h < c.h; h++ {
						if err := sc.block(d, sc, si, c, mx*c.h+h, nm*c.v+v); err != nil {
							return true, err
						}
					}
				}
			}
			if sc.bits.overrun() {
				return true, jpegFormatErr("scan data ends early")
			}
		}
		nm++

		// Luma rows whose chroma neighbours are all decoded.
		yLim := d.height
		if m+1 < d.mcusY {
			for i := range d.comps {
				c := &d.comps[i]
				done := (m + 1) * rowsPerMCU[i]
				lim := done
				if c.vf > 1 {
					lim = (done - 1) * c.vf
				}
				yLim = min(yLim, lim)
			}
		}
		yLim = min(yLim, region.Max.Y)
		for yNext < yLim {
			y1 := min(yNext+rows, yLim)
			// The window's first row is luma row off.
			off := wm * mcuH
			d2 := *d
			d2.comps = make([]jpegComp, n)
			var planes [4][]uint8
			for i := range d.comps {
				d2.comps[i] = d.comps[i]
				d2.comps[i].ch = d.comps[i].ch - wm*rowsPerMCU[i]
				planes[i] = d.comps[i].p8
			}
			d2.region = image.Rect(region.Min.X, yNext-off, region.Max.X, y1-off)
			jpegOutput(&d2, cs, planes, band.Pix8, band.Stride, 8)
			v := &Pixmap{Rect: image.Rect(0, yNext-region.Min.Y, rw, y1-region.Min.Y), Format: pf, Stride: band.Stride, Pix8: band.Pix8[:(y1-yNext)*band.Stride]}
			if err := yield(v); err != nil {
				return true, err
			}
			yNext = y1
		}
	}
	return true, nil
}

// jpegStreamScanHeader returns the body of the scan header that parseHeader
// just consumed (it stops after the header of the first scan), or nil when the
// header cannot be found.
func (d *jpegDec) jpegStreamScanHeader() []byte {
	for ns := 1; ns <= 4; ns++ {
		b0 := d.pos - (4 + 2*ns)
		if b0 < 4 || d.data[b0-4] != 0xFF || d.data[b0-3] != 0xDA {
			continue
		}
		if int(d.data[b0-2])<<8|int(d.data[b0-1]) == 6+2*ns && int(d.data[b0]) == ns {
			return d.data[b0:d.pos]
		}
	}
	return nil
}

// jpegStreamScan reads the scan header body the way scan does, for the one
// interleaved sequential Huffman scan the streaming decoder supports.
func (d *jpegDec) jpegStreamScan(b []byte) (*jpegScan, error) {
	ns := int(b[0])
	sc := &jpegScan{}
	for i := 0; i < ns; i++ {
		var c *jpegComp
		for j := range d.comps {
			if d.comps[j].id == b[1+2*i] {
				c = &d.comps[j]
			}
		}
		if c == nil {
			return nil, jpegFormatErr("scan names unknown component %d", b[1+2*i])
		}
		for _, o := range sc.comps {
			if o == c {
				return nil, jpegFormatErr("component %d twice in one scan", c.id)
			}
		}
		td, ta := int(b[2+2*i]>>4), int(b[2+2*i]&15)
		if td > 3 || ta > 3 {
			return nil, jpegFormatErr("table selector out of range")
		}
		if !d.dcHuff[td].ok || !d.acHuff[ta].ok {
			return nil, jpegFormatErr("Huffman table %d/%d is not defined", td, ta)
		}
		if !d.hasQ[c.tq] {
			return nil, jpegFormatErr("quantisation table %d is not defined", c.tq)
		}
		c.quant, c.haveQuant, c.pred = d.quant[c.tq], true, 0
		sc.comps = append(sc.comps, c)
		sc.dcT = append(sc.dcT, td)
		sc.acT = append(sc.acT, ta)
	}
	sc.ss, sc.se = 0, 63
	sc.block = (*jpegDec).blkSeqHuff
	sc.bits = jpegBits{data: d.data, pos: d.pos}
	blocks := 0
	for _, c := range sc.comps {
		blocks += c.h * c.v
	}
	if ns > 1 && blocks > 10 {
		return nil, jpegFormatErr("scan MCU holds %d blocks", blocks)
	}
	return sc, nil
}
