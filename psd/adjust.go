package psd

import (
	"encoding/binary"
	"math"
	"slices"

	"recursiveai.org/go/oneimage"
)

// chainOp applies several operations in order. Adjustment layers hold one
// operation, and a levels or curves layer with per-channel settings is a
// short chain: the per-channel steps first, then the master.
type chainOp struct{ ops []oneimage.Op }

func (c chainOp) Name() string { return "psd_chain" }
func (c chainOp) Params() []oneimage.Param {
	return []oneimage.Param{{Name: "steps", Value: len(c.ops)}}
}
func (c chainOp) Apply(img *oneimage.Image) (*oneimage.Image, error) {
	return oneimage.Apply(img, c.ops...)
}

func chain(ops []oneimage.Op) oneimage.Op {
	switch len(ops) {
	case 0:
		return nil
	case 1:
		return ops[0]
	}
	return chainOp{ops}
}

var adjustKeys = []string{"levl", "curv", "hue2", "hue ", "brit", "expA", "nvrt", "thrs", "post"}
var otherAdjustKeys = []string{"blnc", "blwh", "mixr", "grdm", "selc", "phfl", "clrL"}

func isAdjustKey(k string) bool      { return slices.Contains(adjustKeys, k) }
func isOtherAdjustKey(k string) bool { return slices.Contains(otherAdjustKeys, k) }

// adjustOp reads the operation of an adjustment block. The formulas are
// Photoshop's (posterize buckets, a natural cubic spline for curves, legacy or
// smooth brightness/contrast) as the tone operations offer them as options.
// A nil result means the block holds nothing that changes pixels (or cannot
// be read); the layer is kept with its blocks.
func adjustOp(b *Block, all []Block, lim Limits, colorMode ColorMode) oneimage.Op {
	d := b.Data
	r := &reader{d: d}
	switch b.Key {
	case "nvrt":
		return oneimage.Invert()
	case "post":
		n := int(r.u16())
		if r.err != nil || n < 2 || n > 255 {
			return nil
		}
		return oneimage.Posterize(n, oneimage.WithPosterizeMode(oneimage.PosterizeBuckets))
	case "thrs":
		n := int(r.u16())
		if r.err != nil || n > 255 {
			return nil
		}
		return oneimage.Threshold(float64(n) / 255)
	case "expA":
		r.u16()
		stops := float64(math.Float32frombits(r.u32()))
		if r.err != nil || !(stops >= -16 && stops <= 16) {
			return nil
		}
		return oneimage.Exposure(stops)
	case "hue2", "hue ":
		return hueOp(r)
	case "brit":
		return britOp(r, all, lim)
	case "levl":
		return levelsOp(r)
	case "curv":
		return curvesOp(r)
	}
	return nil
}

func britOp(r *reader, all []Block, lim Limits) oneimage.Op {
	br, ct := float64(int16(r.u16())), float64(int16(r.u16()))
	legacy := true
	// Photoshop CS3 and later keep the real settings in a CgEd descriptor next
	// to a zeroed brit block.
	for _, b := range all {
		if b.Key != "CgEd" || len(b.Data) < 4 {
			continue
		}
		n, _, err := parseDescriptor(b.Data[4:], lim.MaxDescriptorDepth, lim.MaxDescriptorItems)
		if err != nil {
			continue
		}
		if !n.get("useLegacy").boolOr(false) {
			legacy = false
			br, ct = n.get("Brgh").numOr(0), n.get("Cntr").numOr(0)
		}
	}
	if r.err != nil || br < -150 || br > 150 || ct < -100 || ct > 100 {
		return nil
	}
	mode := oneimage.BrightnessPhotoshopLegacy
	if !legacy {
		mode = oneimage.BrightnessPhotoshopSmooth
	}
	return oneimage.BrightnessContrast(br/150, ct/100, oneimage.WithBrightnessMode(mode))
}

func hueOp(r *reader) oneimage.Op {
	if r.u16() != 2 {
		return nil
	}
	colorize := r.u8() != 0
	r.u8()
	r.take(6) // the colorize settings
	h, s, l := float64(int16(r.u16())), float64(int16(r.u16())), float64(int16(r.u16()))
	if r.err != nil || colorize || h < -180 || h > 180 || s < -100 || s > 100 || l < -100 || l > 100 {
		return nil
	}
	return oneimage.HueSaturationLightness(h, s/100, l/100)
}

var levelChannels = [...]oneimage.Channel{oneimage.ChannelAll, oneimage.ChannelRed, oneimage.ChannelGreen, oneimage.ChannelBlue}

func levelsOp(r *reader) oneimage.Op {
	if r.u16() != 2 {
		return nil
	}
	var rec [4][5]float64
	for c := range rec {
		for i := range rec[c] {
			rec[c][i] = float64(r.u16())
		}
	}
	if r.err != nil {
		return nil
	}
	var ops []oneimage.Op
	// Records 1 to 3 are the red, green and blue levels, applied before the master record 0.
	for _, c := range [...]int{1, 2, 3, 0} {
		v := rec[c]
		if v == [5]float64{0, 255, 0, 255, 100} || v[1] <= v[0] || v[4] < 10 || v[4] > 999 || v[2] > 255 || v[3] > 255 {
			continue
		}
		ops = append(ops, oneimage.Levels(v[0]/255, v[1]/255, v[4]/100, v[2]/255, v[3]/255, oneimage.WithChannel(levelChannels[c])))
	}
	if len(ops) == 0 {
		return oneimage.Levels(0, 1, 1, 0, 1)
	}
	return chain(ops)
}

func curvesOp(r *reader) oneimage.Op {
	r.u8()
	if r.u16() != 1 && r.err == nil {
		return nil
	}
	mask := r.u32()
	var curves [4][]oneimage.PointF
	for c := 0; c < 32 && r.err == nil; c++ {
		if mask&(1<<uint(c)) == 0 {
			continue
		}
		n := int(r.u16())
		if n > r.left()/4 {
			return nil
		}
		pts := make([]oneimage.PointF, 0, n)
		for i := 0; i < n; i++ {
			out, in := float64(r.u16()), float64(r.u16())
			pts = append(pts, oneimage.PointF{X: in / 255, Y: out / 255})
		}
		if c < 4 {
			curves[c] = pts
		}
	}
	if r.err != nil {
		return nil
	}
	var ops []oneimage.Op
	for _, c := range [...]int{1, 2, 3, 0} {
		pts := curves[c]
		if len(pts) < 2 || (len(pts) == 2 && pts[0] == (oneimage.PointF{}) && pts[1] == (oneimage.PointF{X: 1, Y: 1})) {
			continue
		}
		if !strictlyIncreasingX(pts) {
			return nil
		}
		ops = append(ops, oneimage.Curves(pts, oneimage.WithCurveInterpolation(oneimage.CurveNatural), oneimage.WithChannel(levelChannels[c])))
	}
	if len(ops) == 0 {
		return oneimage.Levels(0, 1, 1, 0, 1)
	}
	return chain(ops)
}

func strictlyIncreasingX(p []oneimage.PointF) bool {
	for i := 1; i < len(p); i++ {
		if !(p[i].X > p[i-1].X) {
			return false
		}
	}
	return true
}

// ---- writing

// adjustBlocks writes the blocks of a model-built adjustment, or an error
// for an operation the file cannot express.
func adjustBlocks(op oneimage.Op) ([]Block, bool) {
	p := map[string]any{}
	for _, q := range op.Params() {
		p[q.Name] = q.Value
	}
	be := binary.BigEndian
	switch op.Name() {
	case "levels", "curves", "psd_chain":
		return levelsOrCurvesBlock(op)
	case "invert":
		return []Block{{Key: "nvrt"}}, true
	case "posterize":
		n, _ := p["levels"].(int)
		return []Block{{Key: "post", Data: be.AppendUint16(be.AppendUint16(nil, uint16(n)), 0)}}, true
	case "threshold":
		l, _ := p["level"].(float64)
		return []Block{{Key: "thrs", Data: be.AppendUint16(be.AppendUint16(nil, uint16(math.Round(l*255))), 0)}}, true
	case "exposure":
		s, _ := p["stops"].(float64)
		d := be.AppendUint16(nil, 1)
		d = be.AppendUint32(d, math.Float32bits(float32(s)))
		d = be.AppendUint32(d, 0)
		d = be.AppendUint32(d, math.Float32bits(1))
		return []Block{{Key: "expA", Data: d}}, true
	case "brightness_contrast":
		b, _ := p["brightness"].(float64)
		c, _ := p["contrast"].(float64)
		d := be.AppendUint16(nil, uint16(int16(math.Round(b*150))))
		d = be.AppendUint16(d, uint16(int16(math.Round(c*100))))
		d = be.AppendUint16(d, 127)
		d = be.AppendUint16(d, 0)
		return []Block{{Key: "brit", Data: d}}, true
	case "hue_saturation_lightness":
		h, _ := p["hue"].(float64)
		s, _ := p["saturation"].(float64)
		l, _ := p["lightness"].(float64)
		return []Block{{Key: "hue2", Data: hueBlock(h, s*100, l*100)}}, true
	}
	return nil, false
}

func hueBlock(h, s, l float64) []byte {
	be := binary.BigEndian
	d := be.AppendUint16(nil, 2)
	d = append(d, 0, 0)
	for i := 0; i < 3; i++ {
		d = be.AppendUint16(d, 0)
	}
	for _, v := range [...]float64{h, s, l} {
		d = be.AppendUint16(d, uint16(int16(math.Round(v))))
	}
	// Six colour ranges with no change, as Photoshop writes them.
	ranges := [6][4]uint16{{315, 330, 345, 360}, {15, 30, 45, 75}, {75, 90, 135, 150}, {135, 150, 195, 210}, {195, 210, 255, 270}, {255, 270, 315, 330}}
	for _, rg := range ranges {
		for _, v := range rg {
			d = be.AppendUint16(d, v)
		}
		d = append(d, 0, 0, 0, 0, 0, 0)
	}
	return d
}

// adjustChannelIndex maps a channel parameter to the record of a levels or
// curves block: 0 is the master, 1 to 3 red, green and blue.
func adjustChannelIndex(v any) (int, bool) {
	name, _ := v.(string)
	ch, err := oneimage.ParseChannel(name)
	if err != nil {
		return 0, false
	}
	for i, c := range levelChannels {
		if c == ch {
			return i, true
		}
	}
	return 0, false
}

// levelsOrCurvesBlock writes a levels or curves layer, or a chain of
// per-channel steps of one of them, as the block Photoshop reads back.
func levelsOrCurvesBlock(op oneimage.Op) ([]Block, bool) {
	var ops []oneimage.Op
	if c, ok := op.(chainOp); ok {
		ops = c.ops
	} else {
		ops = []oneimage.Op{op}
	}
	if len(ops) == 0 {
		return nil, false
	}
	be := binary.BigEndian
	round := func(v float64) uint16 { return uint16(math.Min(math.Max(math.Round(v*255), 0), 255)) }
	switch ops[0].Name() {
	case "levels":
		recs := [4][5]uint16{{0, 255, 0, 255, 100}, {0, 255, 0, 255, 100}, {0, 255, 0, 255, 100}, {0, 255, 0, 255, 100}}
		for _, o := range ops {
			if o.Name() != "levels" {
				return nil, false
			}
			p := map[string]any{}
			for _, q := range o.Params() {
				p[q.Name] = q.Value
			}
			idx, ok := adjustChannelIndex(p["channel"])
			if !ok {
				return nil, false
			}
			if lin, _ := p["linear"].(bool); lin {
				return nil, false
			}
			ib, _ := p["in_black"].(float64)
			iw, _ := p["in_white"].(float64)
			g, _ := p["gamma"].(float64)
			ob, _ := p["out_black"].(float64)
			ow, _ := p["out_white"].(float64)
			recs[idx] = [5]uint16{round(ib), round(iw), round(ob), round(ow), uint16(math.Min(math.Max(math.Round(g*100), 10), 999))}
		}
		d := be.AppendUint16(nil, 2)
		for i := 0; i < 29; i++ {
			r := [5]uint16{0, 255, 0, 255, 100}
			if i < 4 {
				r = recs[i]
			}
			for _, v := range r {
				d = be.AppendUint16(d, v)
			}
		}
		return []Block{{Key: "levl", Data: d}}, true
	case "curves":
		var pts [4][]float64
		for _, o := range ops {
			if o.Name() != "curves" {
				return nil, false
			}
			p := map[string]any{}
			for _, q := range o.Params() {
				p[q.Name] = q.Value
			}
			idx, ok := adjustChannelIndex(p["channel"])
			if !ok {
				return nil, false
			}
			if lin, _ := p["linear"].(bool); lin {
				return nil, false
			}
			if in, _ := p["interpolation"].(string); in != oneimage.CurveNatural.String() {
				return nil, false
			}
			flat, _ := p["points"].([]float64)
			if len(flat) < 4 || len(flat)%2 != 0 {
				return nil, false
			}
			pts[idx] = flat
		}
		var mask uint32
		var body []byte
		for c := range pts {
			if pts[c] == nil {
				continue
			}
			mask |= 1 << uint(c)
			body = be.AppendUint16(body, uint16(len(pts[c])/2))
			for i := 0; i < len(pts[c]); i += 2 {
				body = be.AppendUint16(body, round(pts[c][i+1]))
				body = be.AppendUint16(body, round(pts[c][i]))
			}
		}
		d := []byte{0}
		d = be.AppendUint16(d, 1)
		d = be.AppendUint32(d, mask)
		return []Block{{Key: "curv", Data: append(d, body...)}}, true
	}
	return nil, false
}
