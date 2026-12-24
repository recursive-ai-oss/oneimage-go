package psd

import (
	"image"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
)

// maskPlane converts a decoded mask plane (document depth) to 8-bit values.
func maskPlane(plane []byte, n, depth int) []byte {
	out := make([]byte, n)
	switch sampleDepth(depth) {
	case 8:
		copy(out, plane)
	case 16:
		for i := range out {
			v := uint32(plane[i*2])<<8 | uint32(plane[i*2+1])
			out[i] = uint8((v*255 + 32767) / 65535)
		}
	default:
		for i := range out {
			out[i] = uint8(clamp01(f32at(plane, i))*255 + 0.5)
		}
	}
	return out
}

// readMask attaches the layer's raster mask, with a vector mask folded in
// (the path rasterised with the non-zero rule and multiplied).
func (f *File) readMask(l layers.Layer, rec *rawLayer, p *parsed, c *readConfig, st *layerState) error {
	mh, ok := parseMaskHeader(rec.maskData)
	var user, real *rawChan
	for i := range rec.chans {
		switch rec.chans[i].id {
		case -2:
			if user == nil {
				user = &rec.chans[i]
			}
		case -3:
			if real == nil {
				real = &rec.chans[i]
			}
		}
	}
	vm := rec.block("vmsk")
	if vm == nil {
		vm = rec.block("vsms")
	}
	if !ok || (user == nil && real == nil) {
		if vm == nil {
			return nil
		}
		ok = false
	}
	var raster *layers.LayerMask
	rect, def, flags := mh.rect, mh.def, mh.flags
	src := user
	if mh.hasReal && real != nil {
		rect, def, flags, src = mh.realRect, mh.realDef, mh.realFlags, real
	}
	st.maskFlags = flags
	if ok && src != nil {
		var plane []byte
		var err error
		w, h := rect.Dx(), rect.Dy()
		if w > 0 && h > 0 {
			if err = c.ilim.CheckFrame(Name, w, h); err != nil {
				return err
			}
			plane, err = channelPlane(*src, w, h, p.hdr.depth, p.hdr.large, c.lim, c.ilim)
			if err != nil {
				return err
			}
		}
		m, err := layers.NewLayerMask(rect, def == 255)
		if err != nil {
			return err
		}
		if plane != nil {
			vals := maskPlane(plane, w*h, p.hdr.depth)
			_ = m.Edit(func(pm *oneimage.Pixmap) error {
				for y := 0; y < h; y++ {
					copy(pm.Pix8[y*pm.Stride:y*pm.Stride+w], vals[y*w:(y+1)*w])
				}
				return nil
			})
		}
		m.SetOutsideValue(def)
		m.SetEnabled(flags&2 == 0)
		m.SetDensity(float64(mh.density) / 255)
		m.SetFeather(min(max(mh.feather, 0), 1000))
		raster = m
	}
	if vm != nil && flags&8 == 0 || vm != nil && raster == nil {
		area := image.Rect(rec.left, rec.top, max(rec.right, rec.left), max(rec.bottom, rec.top))
		if area.Empty() {
			area = f.doc.Bounds()
		}
		if subs, filled, ok := parseVectorMask(vm.Data); ok && len(subs) > 0 {
			docW, docH := f.doc.Width(), f.doc.Height()
			boxes, used, cost := vectorPlan(subs, filled, area, docW, docH)
			// Outside its paths a mask that does not start filled is empty,
			// so it need be no larger than they are. A feathered raster mask
			// blurs from its own edges, so that one keeps its size.
			if !filled && (raster == nil || raster.Feather() == 0) {
				area = used
			}
			// The pixels the mask takes count with the layers' own.
			p.pixels += max(int64(area.Dx())*int64(area.Dy()), cost)
			if p.pixels > c.ilim.MaxTotalPixels {
				return limitErr("total layer pixels", p.pixels, c.ilim.MaxTotalPixels)
			}
			vec := vectorRaster(subs, filled, boxes, area, docW, docH)
			st.vectorMask = true
			if raster == nil {
				m, err := layers.NewLayerMaskFromImage(vec, area.Min.X, area.Min.Y)
				if err != nil {
					return err
				}
				raster = m
			} else {
				raster = multiplyMasks(raster, vec, area)
			}
		}
	}
	if vm != nil && flags&8 != 0 && raster != nil {
		// the raster is already the rendered path; remember it for writing
		st.vectorMask = true
	}
	if raster == nil {
		return nil
	}
	return l.SetMask(raster)
}

// multiplyMasks returns a mask over area: the raster mask's value (inside or
// outside its pixels) times the vector coverage.
func multiplyMasks(m *layers.LayerMask, vec *image.Gray, area image.Rectangle) *layers.LayerMask {
	out, _ := layers.NewLayerMask(area, false)
	mp, off := m.Pixels(), m.Offset()
	_ = out.Edit(func(pm *oneimage.Pixmap) error {
		for y := 0; y < area.Dy(); y++ {
			for x := 0; x < area.Dx(); x++ {
				ux, uy := area.Min.X+x-off.X, area.Min.Y+y-off.Y
				uv := m.OutsideValue()
				if ux >= 0 && uy >= 0 && ux < mp.Rect.Dx() && uy < mp.Rect.Dy() {
					uv = mp.Pix8[uy*mp.Stride+ux]
				}
				vv := vec.Pix[y*vec.Stride+x]
				pm.Pix8[y*pm.Stride+x] = uint8((int(uv)*int(vv) + 127) / 255)
			}
		}
		return nil
	})
	out.SetEnabled(m.Enabled())
	out.SetDensity(m.Density())
	out.SetFeather(m.Feather())
	return out
}
