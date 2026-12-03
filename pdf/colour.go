package pdf

import (
	"image"
	"math"
	"sync"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage"
)

// colourCache turns the final colour spaces of the interpreter into sRGB.
// Gray and RGB are used as they are; CMYK goes through the library's generic
// CMYK profile, ICC-based spaces through their own profile, and the CIE-based
// spaces (CalGray, CalRGB, Lab) through the formulas of the standard and the
// D50 Lab space (colour_cie.go), all by the colour engine with relative
// colorimetric intent and no black point compensation. A cache is
// shared by the pages of one document and safe for concurrent use.
type colourCache struct {
	mu    sync.Mutex
	solid map[colourKey][3]float32
	icc   map[*device.ICCProfile]*iccEntry
	cmyk  *iccEntry
	lab   *iccEntry
}

type colourKey struct {
	kind  device.Space
	prof  *device.ICCProfile
	cie   device.CIE // the parameters of a CIE-based space, zero for the others
	comps [4]float64
}

// iccEntry is a parsed profile with its transform to sRGB; nil xf marks a
// profile that cannot serve (unparsable, or not the colour model its
// component count needs).
type iccEntry struct {
	xf    *oneimage.ColorTransform
	model oneimage.ColorModel
}

func newColourCache() *colourCache {
	return &colourCache{solid: map[colourKey][3]float32{}, icc: map[*device.ICCProfile]*iccEntry{}}
}

// maxSolidColours bounds the memory of the single-colour cache.
const maxSolidColours = 1 << 14

func newEntry(src *oneimage.Profile) *iccEntry {
	if src == nil {
		return &iccEntry{}
	}
	// Relative colorimetric without black point compensation: the colours of a
	// page are the colours of the profile, not stretched to the sRGB black.
	xf, err := oneimage.NewColorTransform(src, oneimage.SRGB(), oneimage.WithBlackPointCompensation(false))
	if err != nil {
		return &iccEntry{}
	}
	return &iccEntry{xf: xf, model: src.Model()}
}

func (cc *colourCache) cmykEntry() *iccEntry {
	if cc.cmyk == nil {
		cc.cmyk = newEntry(oneimage.GenericCMYK())
	}
	return cc.cmyk
}

func (cc *colourCache) labEntry() *iccEntry {
	if cc.lab == nil {
		cc.lab = newEntry(oneimage.LabD50())
	}
	return cc.lab
}

// profileEntry parses an ICC colour space's profile once. The result is nil
// when the space cannot be drawn through it and its device space (by the
// component count) stands in.
func (cc *colourCache) profileEntry(p *device.ICCProfile) *iccEntry {
	if p == nil || p.Data == nil {
		return nil
	}
	if e, ok := cc.icc[p]; ok {
		return e
	}
	var e *iccEntry
	if prof, err := oneimage.ParseProfile(p.Data); err == nil {
		if ee := newEntry(prof); ee.xf != nil && modelChannels(ee.model) == p.N {
			e = ee
		}
	}
	cc.icc[p] = e
	return e
}

func modelChannels(m oneimage.ColorModel) int {
	switch m {
	case oneimage.Gray:
		return 1
	case oneimage.CMYK:
		return 4
	}
	return 3
}

func clamp01(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// rgb converts a colour in a final space to sRGB, each channel 0..1. A
// pattern colour has no colour of its own and gives black.
func (cc *colourCache) rgb(c device.Color) [3]float32 {
	k := c.Space.Kind
	switch k {
	case device.Gray:
		g := float32(clamp01(c.Comps[0]))
		return [3]float32{g, g, g}
	case device.RGB:
		return [3]float32{float32(clamp01(c.Comps[0])), float32(clamp01(c.Comps[1])), float32(clamp01(c.Comps[2]))}
	case device.PatternSpace:
		return [3]float32{}
	}
	key := colourKey{kind: k, prof: c.Space.Profile, comps: c.Comps}
	if isCIE(k) {
		key.cie = cieParams(c.Space)
	}
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if v, ok := cc.solid[key]; ok {
		return v
	}
	v := cc.convertColour(c)
	if len(cc.solid) >= maxSolidColours {
		clear(cc.solid)
	}
	cc.solid[key] = v
	return v
}

// convertColour is rgb for the spaces that need the colour engine; the caller
// holds the lock.
func (cc *colourCache) convertColour(c device.Color) [3]float32 {
	switch c.Space.Kind {
	case device.CMYK:
		return convertOne(cc.cmykEntry(), c.Comps[:4], 4)
	case device.CalGray, device.CalRGB, device.Lab:
		lab := newCIESpace(c.Space).lab([3]float64{c.Comps[0], c.Comps[1], c.Comps[2]})
		return convertOne(cc.labEntry(), lab[:], 3)
	case device.ICC:
		n := c.Space.NumComps()
		if e := cc.profileEntry(c.Space.Profile); e != nil {
			return convertOne(e, c.Comps[:n], n)
		}
		// No usable profile: the device space of that many components.
		switch n {
		case 1:
			g := float32(clamp01(c.Comps[0]))
			return [3]float32{g, g, g}
		case 4:
			return convertOne(cc.cmykEntry(), c.Comps[:4], 4)
		}
		return [3]float32{float32(clamp01(c.Comps[0])), float32(clamp01(c.Comps[1])), float32(clamp01(c.Comps[2]))}
	}
	return [3]float32{}
}

// convertOne converts one colour of n components through e.
func convertOne(e *iccEntry, comps []float64, n int) [3]float32 {
	if e == nil || e.xf == nil || n < 1 {
		return [3]float32{}
	}
	var pf oneimage.PixelFormat
	switch e.model {
	case oneimage.Gray:
		pf = oneimage.Gray8
	case oneimage.CMYK:
		pf = oneimage.CMYK8
	case oneimage.Lab:
		pf = oneimage.LabF32
	default:
		pf = oneimage.RGB8
	}
	pm := oneimage.NewPixmap(image.Rect(0, 0, 1, 1), pf)
	if pf.Sample == oneimage.Float32 {
		for i := 0; i < 3 && i < n; i++ {
			pm.PixF[i] = float32(comps[i])
		}
	} else {
		for i := 0; i < n && i < len(pm.Pix8); i++ {
			pm.Pix8[i] = uint8(clamp01(comps[i])*255 + 0.5)
		}
	}
	out, err := e.xf.Convert(pm)
	if err != nil {
		return [3]float32{}
	}
	if out.PixF != nil {
		return [3]float32{float32(clamp01(float64(out.PixF[0]))), float32(clamp01(float64(out.PixF[1]))), float32(clamp01(float64(out.PixF[2])))}
	}
	if len(out.Pix8) < 3 {
		return [3]float32{}
	}
	return [3]float32{float32(out.Pix8[0]) / 255, float32(out.Pix8[1]) / 255, float32(out.Pix8[2]) / 255}
}

// samplesToRGB converts the 8-bit samples of an image in a final space to
// packed RGB, three bytes a pixel, for n pixels.
func (cc *colourCache) samplesToRGB(sp device.ColorSpace, samples []byte, w, h int) []uint8 {
	n := w * h
	out := make([]uint8, 3*n)
	switch sp.Kind {
	case device.Gray:
		for i := 0; i < n && i < len(samples); i++ {
			g := samples[i]
			out[3*i], out[3*i+1], out[3*i+2] = g, g, g
		}
		return out
	case device.RGB:
		copy(out, samples)
		return out
	case device.CalGray, device.CalRGB, device.Lab:
		return cc.cieSamples(sp, samples, w, h)
	}
	cc.mu.Lock()
	var e *iccEntry
	nc := sp.NumComps()
	switch sp.Kind {
	case device.CMYK:
		e, nc = cc.cmykEntry(), 4
	case device.ICC:
		e = cc.profileEntry(sp.Profile)
	}
	cc.mu.Unlock()
	if nc < 1 || len(samples) < n*nc {
		return out
	}
	if e == nil {
		// The profile cannot serve: the device space of that many components.
		switch nc {
		case 1:
			return cc.samplesToRGB(device.ColorSpace{Kind: device.Gray}, samples, w, h)
		case 4:
			return cc.samplesToRGB(device.ColorSpace{Kind: device.CMYK}, samples, w, h)
		}
		return cc.samplesToRGB(device.ColorSpace{Kind: device.RGB}, samples, w, h)
	}
	var pf oneimage.PixelFormat
	switch e.model {
	case oneimage.Gray:
		pf = oneimage.Gray8
	case oneimage.CMYK:
		pf = oneimage.CMYK8
	default:
		pf = oneimage.RGB8
	}
	pm := oneimage.NewPixmap(image.Rect(0, 0, w, h), pf)
	copy(pm.Pix8, samples[:n*nc])
	conv, err := e.xf.Convert(pm)
	if err != nil {
		return out
	}
	if conv.PixF != nil {
		for i := 0; i < 3*n; i++ {
			out[i] = uint8(clamp01(float64(conv.PixF[i]))*255 + 0.5)
		}
		return out
	}
	copy(out, conv.Pix8)
	return out
}

var _ = math.Abs

// paintFor builds the paint of a colour with a constant alpha. It is nil for
// a paint that draws nothing (a pattern the device cannot make).
func (d *pageDevice) paintFor(c device.Color, alpha float64, st *device.State) *paint {
	p := &paint{alpha: float32(clamp01(alpha)), blend: st.Blend, mask: st.SoftMask}
	if c.Space.Kind == device.PatternSpace {
		return d.patternPaint(c, p, st)
	}
	rgb := d.colours.rgb(c)
	p.cs = [4]float32{rgb[0], rgb[1], rgb[2], 0}
	return p
}

// cieParams is the parameters of a CIE-based space as a comparable value.
func cieParams(sp device.ColorSpace) device.CIE {
	if sp.CIE != nil {
		return *sp.CIE
	}
	return device.DefaultCIE()
}

// cieSamples converts the 8-bit samples of an image in a CIE-based space.
func (cc *colourCache) cieSamples(sp device.ColorSpace, samples []byte, w, h int) []uint8 {
	n := w * h
	out := make([]uint8, 3*n)
	nc := sp.NumComps()
	if len(samples) < n*nc {
		return out
	}
	cc.mu.Lock()
	e := cc.labEntry()
	cc.mu.Unlock()
	pm := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.LabF32)
	newCIESpace(sp).labSamples(pm.PixF, samples, n)
	conv, err := e.xf.Convert(pm)
	if err != nil {
		return out
	}
	if conv.PixF == nil {
		copy(out, conv.Pix8)
		return out
	}
	for i := 0; i < 3*n; i++ {
		out[i] = uint8(clamp01(float64(conv.PixF[i]))*255 + 0.5)
	}
	return out
}
