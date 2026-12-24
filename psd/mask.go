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
		if subs, filled, boxes, area, _, ok := planMask(rec, f.doc.Width(), f.doc.Height()); ok {
			docW, docH := f.doc.Width(), f.doc.Height()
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

// vectorBlock is the layer's vector mask block, nil when it has none.
func vectorBlock(rec *rawLayer) *Block {
	if b := rec.block("vmsk"); b != nil {
		return b
	}
	return rec.block("vsms")
}

// planMask works out what rasterising the layer's vector mask on a docW by
// docH document takes: its paths, the area of the mask and the number of
// pixels to be gone over. ok is false when there is nothing to rasterise.
func planMask(rec *rawLayer, docW, docH int) (subs []vsubpath, filled bool, boxes []image.Rectangle, area image.Rectangle, cost int64, ok bool) {
	vm := vectorBlock(rec)
	if vm == nil {
		return
	}
	// A raster mask beside the vector one may already be the rendered path,
	// and a feathered one blurs from its own edges.
	mh, headed := parseMaskHeader(rec.maskData)
	var user, real bool
	for _, ch := range rec.chans {
		user = user || ch.id == -2
		real = real || ch.id == -3
	}
	raster := headed && (user || real && mh.hasReal)
	flags := mh.flags
	if mh.hasReal && real {
		flags = mh.realFlags
	}
	if raster && flags&8 != 0 {
		return
	}
	subs, filled, ok = parseVectorMask(vm.Data)
	if !ok || len(subs) == 0 {
		ok = false
		return
	}
	area = image.Rect(rec.left, rec.top, max(rec.right, rec.left), max(rec.bottom, rec.top))
	if area.Empty() {
		area = image.Rect(0, 0, docW, docH)
	}
	boxes, used, cost := vectorPlan(subs, filled, area, docW, docH)
	// Outside its paths a mask that does not start filled is empty, so it need
	// be no larger than they are.
	if !filled && !(raster && mh.feather > 0) {
		area = used
	}
	return subs, filled, boxes, area, max(int64(area.Dx())*int64(area.Dy()), cost), true
}
