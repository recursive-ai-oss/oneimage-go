package psd

import (
	"encoding/binary"
	"fmt"
	"image/color"
	"math"
	"reflect"

	"recursiveai.org/go/oneimage"
)

// Blend mode enumerations of descriptors (type BlnM).
var blnM = map[string]oneimage.BlendMode{
	"Nrml": oneimage.BlendNormal, "Drkn": oneimage.BlendDarken, "Mltp": oneimage.BlendMultiply, "CBrn": oneimage.BlendColorBurn,
	"linearBurn": oneimage.BlendLinearBurn, "Lghn": oneimage.BlendLighten, "Scrn": oneimage.BlendScreen, "CDdg": oneimage.BlendColorDodge,
	"linearDodge": oneimage.BlendLinearDodge, "Ovrl": oneimage.BlendOverlay, "SftL": oneimage.BlendSoftLight, "HrdL": oneimage.BlendHardLight,
	"vividLight": oneimage.BlendVividLight, "linearLight": oneimage.BlendLinearLight, "pinLight": oneimage.BlendPinLight,
	"hardMix": oneimage.BlendHardMix, "Dfrn": oneimage.BlendDifference, "Xclu": oneimage.BlendExclusion,
	"blendSubtraction": oneimage.BlendSubtract, "blendDivide": oneimage.BlendDivide, "H   ": oneimage.BlendHue,
	"Strt": oneimage.BlendSaturation, "Clr ": oneimage.BlendColor, "Lmns": oneimage.BlendLuminosity,
}

var blnMName = func() map[oneimage.BlendMode]string {
	m := map[oneimage.BlendMode]string{oneimage.BlendAdd: "linearDodge"}
	for k, v := range blnM {
		m[v] = k
	}
	return m
}()

func readBlend(n *dnode, def oneimage.BlendMode) (oneimage.BlendMode, bool) {
	if n == nil || n.typ != "enum" {
		return def, true
	}
	m, ok := blnM[n.enum()]
	return m, ok
}

func readColor(n *dnode, def color.NRGBA) (color.NRGBA, bool) {
	if n == nil {
		return def, true
	}
	return descColor(n)
}

func readContour(n *dnode) oneimage.EffectContour {
	crv := n.get("TrnS").get("Crv ")
	if crv == nil || len(crv.list) < 2 {
		return nil
	}
	var out oneimage.EffectContour
	prev := math.Inf(-1)
	for _, p := range crv.list {
		x, y := p.get("Hrzn").numOr(0)/255, p.get("Vrtc").numOr(0)/255
		if !(x >= 0 && x <= 1 && y >= 0 && y <= 1) || x < prev {
			return nil
		}
		prev = x
		out = append(out, [2]float64{x, y})
	}
	if len(out) == 2 && out[0] == [2]float64{0, 0} && out[1] == [2]float64{1, 1} {
		return nil
	}
	return out
}

// styleReader reads the effects descriptor of one layer.
type styleReader struct {
	globalAngle *float64
	patterns    map[string]*oneimage.EffectPattern
	approx, bad int
	effects     []oneimage.LayerEffect
	maxEffects  int
}

func (s *styleReader) angle(n *dnode) float64 {
	if n.get("uglg").boolOr(false) && s.globalAngle != nil {
		return *s.globalAngle
	}
	return n.get("lagl").numOr(120)
}

func (s *styleReader) add(e oneimage.LayerEffect) {
	if len(s.effects) >= s.maxEffects {
		s.bad++
		return
	}
	s.effects = append(s.effects, e)
}

// common reads the shared items; ok is false when the effect cannot be drawn.
func (s *styleReader) common(n *dnode, ec *oneimage.EffectCommon) bool {
	ok := true
	var b bool
	ec.Blend, b = readBlend(n.get("Md  "), ec.Blend)
	ok = ok && b
	ec.Color, b = readColor(n.get("Clr "), ec.Color)
	ok = ok && b
	ec.Opacity = min(max(n.get("Opct").numOr(ec.Opacity*100)/100, 0), 1)
	ec.Disabled = !n.get("enab").boolOr(true)
	if n.get("Nose").numOr(0) > 0 {
		s.approx++
	}
	return ok
}

func (s *styleReader) readEffects(key string, n *dnode) {
	if n.typ == "VlLs" {
		for _, it := range n.list {
			if it.typ == "Objc" {
				s.readEffects(key, it)
			}
		}
		return
	}
	if n.typ != "Objc" {
		return
	}
	pct := func(v *dnode, def float64) float64 { return min(max(v.numOr(def*100)/100, 0), 1) }
	switch key {
	case "DrSh", "dropShadowMulti":
		e := oneimage.NewDropShadow()
		e.Contour = readContour(n)
		if !s.common(n, &e.EffectCommon) {
			s.bad++
			return
		}
		e.Angle, e.Distance = s.angle(n), min(max(n.get("Dstn").numOr(5), 0), 30000)
		e.Size, e.Spread = min(max(n.get("blur").numOr(5), 0), 250), pct(n.get("Ckmt"), 0)
		e.KnockedOut = n.get("layerConceals").boolOr(true)
		s.add(e)
	case "IrSh", "innerShadowMulti":
		e := oneimage.NewInnerShadow()
		e.Contour = readContour(n)
		if !s.common(n, &e.EffectCommon) {
			s.bad++
			return
		}
		e.Angle, e.Distance = s.angle(n), min(max(n.get("Dstn").numOr(5), 0), 30000)
		e.Size, e.Choke = min(max(n.get("blur").numOr(5), 0), 250), pct(n.get("Ckmt"), 0)
		s.add(e)
	case "OrGl", "IrGl":
		var ec oneimage.EffectCommon
		if key == "OrGl" {
			ec = oneimage.NewOuterGlow().EffectCommon
		} else {
			ec = oneimage.NewInnerGlow().EffectCommon
		}
		ok := s.common(n, &ec)
		var grad *oneimage.EffectGradient
		if g := n.get("Grad"); g != nil {
			var gok bool
			grad, gok = readGradient(g)
			ok = ok && gok
		}
		if !ok {
			s.bad++
			return
		}
		size := min(max(n.get("blur").numOr(5), 0), 250)
		rng := pct(n.get("Inpr"), 1)
		if key == "OrGl" {
			e := oneimage.NewOuterGlow()
			e.EffectCommon, e.Size, e.Spread, e.Range, e.Gradient = ec, size, pct(n.get("Ckmt"), 0), rng, grad
			e.Contour = readContour(n)
			s.add(e)
			return
		}
		e := oneimage.NewInnerGlow()
		e.EffectCommon, e.Size, e.Choke, e.Range, e.Gradient = ec, size, pct(n.get("Ckmt"), 0), rng, grad
		if n.get("glwS").enum() == "SrcC" {
			e.Source = "center"
		}
		e.Contour = readContour(n)
		s.add(e)
	case "SoFi", "solidFillMulti":
		e := &oneimage.ColorOverlay{EffectCommon: oneimage.EffectCommon{Opacity: 1, Color: color.NRGBA{A: 255}}}
		if !s.common(n, &e.EffectCommon) {
			s.bad++
			return
		}
		s.add(e)
	case "FrFX", "frameFXMulti":
		e := oneimage.NewStroke()
		ok := s.common(n, &e.EffectCommon)
		e.Size = min(max(n.get("Sz  ").numOr(3), 0), 250)
		switch n.get("Styl").enum() {
		case "InsF":
			e.Position = "inside"
		case "CtrF":
			e.Position = "center"
		}
		switch n.get("PntT").enum() {
		case "GrFl":
			gf, gok := readGradientFill(n)
			ok = ok && gok
			e.Gradient = gf
		case "Ptrn":
			pf := s.readPatternFill(n)
			ok = ok && pf != nil
			e.PatternFill = pf
		}
		if !ok {
			s.bad++
			return
		}
		s.add(e)
	case "GrFl":
		gf, ok := readGradientFill(n)
		e := &oneimage.GradientOverlay{EffectCommon: oneimage.EffectCommon{Opacity: 1, Color: color.NRGBA{A: 255}}}
		ok = s.common(n, &e.EffectCommon) && ok
		if !ok || gf == nil {
			s.bad++
			return
		}
		e.Fill = *gf
		s.add(e)
	case "patternFill":
		e := &oneimage.PatternOverlay{EffectCommon: oneimage.EffectCommon{Opacity: 1, Color: color.NRGBA{A: 255}}}
		ok := s.common(n, &e.EffectCommon)
		pf := s.readPatternFill(n)
		if !ok || pf == nil {
			s.bad++
			return
		}
		e.Fill = *pf
		s.add(e)
	case "ChFX":
		e := oneimage.NewSatin()
		e.Contour = readContour(n)
		if !s.common(n, &e.EffectCommon) {
			s.bad++
			return
		}
		e.Angle, e.Distance = s.angle(n), min(max(n.get("Dstn").numOr(11), 0), 30000)
		e.Size, e.Inverted = min(max(n.get("blur").numOr(14), 0), 250), n.get("Invr").boolOr(true)
		s.add(e)
	case "ebbl":
		s.readBevel(n)
	}
}

func (s *styleReader) readBevel(n *dnode) {
	e := oneimage.NewBevelEmboss()
	var ok, b bool
	ok = true
	e.HighlightBlend, b = readBlend(n.get("hglM"), e.HighlightBlend)
	ok = ok && b
	e.ShadowBlend, b = readBlend(n.get("sdwM"), e.ShadowBlend)
	ok = ok && b
	e.HighlightColor, b = readColor(n.get("hglC"), e.HighlightColor)
	ok = ok && b
	e.ShadowColor, b = readColor(n.get("sdwC"), e.ShadowColor)
	ok = ok && b
	e.HighlightOpacity = min(max(n.get("hglO").numOr(75)/100, 0), 1)
	e.ShadowOpacity = min(max(n.get("sdwO").numOr(75)/100, 0), 1)
	e.Disabled = !n.get("enab").boolOr(true)
	switch n.get("bvlS").enum() {
	case "OtrB":
		e.Style = "outer-bevel"
	case "Embs":
		e.Style = "emboss"
	case "PlEb":
		e.Style = "pillow-emboss"
	case "strokeEmboss":
		e.Style = "stroke-emboss"
	}
	switch n.get("bvlT").enum() {
	case "PrBL":
		e.Technique = "chisel-hard"
	case "SfBL":
		e.Technique = "smooth"
	case "Slmt":
		e.Technique = "chisel-soft"
	}
	e.Depth = min(max(n.get("srgR").numOr(100)/100, 0), 10)
	e.Size = min(max(n.get("blur").numOr(5), 0), 250)
	e.Soften = min(max(n.get("Sftn").numOr(0), 0), 16)
	e.Angle, e.Altitude = s.angle(n), n.get("Lald").numOr(30)
	e.Up = n.get("bvlD").enum() != "Out "
	e.Contour = readContour(n)
	if !ok {
		s.bad++
		return
	}
	s.add(e)
}

func (s *styleReader) readPatternFill(n *dnode) *oneimage.PatternFill {
	p := n.get("Ptrn")
	id := p.get("Idnt").str()
	pat := s.patterns[id]
	if pat == nil {
		return nil
	}
	pf := &oneimage.PatternFill{Pattern: *pat, Scale: min(max(n.get("Scl ").numOr(100)/100, 0.01), 10), LinkWithLayer: n.get("Algn").boolOr(true)}
	if ph := n.get("phase"); ph != nil {
		pf.PhaseX, pf.PhaseY = ph.get("Hrzn").numOr(0), ph.get("Vrtc").numOr(0)
	}
	return pf
}

func readGradient(g *dnode) (*oneimage.EffectGradient, bool) {
	if g.get("GrdF").enum() == "ClNs" || g.get("Clrs") == nil {
		return nil, false
	}
	eg := &oneimage.EffectGradient{Smoothness: min(max(g.get("Intr").numOr(4096)/4096, 0), 1)}
	for _, st := range g.get("Clrs").list {
		if st.get("Type").enum() != "UsrS" && st.get("Type") != nil {
			return nil, false
		}
		c, ok := descColor(st.get("Clr "))
		if !ok {
			return nil, false
		}
		eg.Colors = append(eg.Colors, oneimage.GradientColorStop{Location: min(max(st.get("Lctn").numOr(0)/4096, 0), 1),
			Midpoint: min(max(st.get("Mdpn").numOr(50)/100, 0), 1), Color: c})
	}
	if t := g.get("Trns"); t != nil {
		for _, st := range t.list {
			eg.Opacities = append(eg.Opacities, oneimage.GradientOpacityStop{Location: min(max(st.get("Lctn").numOr(0)/4096, 0), 1),
				Midpoint: min(max(st.get("Mdpn").numOr(50)/100, 0), 1), Opacity: min(max(st.get("Opct").numOr(100)/100, 0), 1)})
		}
	}
	if len(eg.Colors) == 0 || len(eg.Colors) > 256 || len(eg.Opacities) > 256 {
		return nil, false
	}
	return eg, true
}

var gradTypes = map[string]oneimage.GradientFillStyle{"Lnr ": oneimage.GradientLinear, "Rdl ": oneimage.GradientRadial,
	"Angl": oneimage.GradientAngle, "Rflc": oneimage.GradientReflected, "Dmnd": oneimage.GradientDiamond, "ShpB": oneimage.GradientBurst}

func readGradientFill(n *dnode) (*oneimage.GradientFill, bool) {
	g := n.get("Grad")
	if g == nil {
		return nil, false
	}
	eg, ok := readGradient(g)
	if !ok {
		return nil, false
	}
	gf := oneimage.NewGradientFill(*eg)
	if st, ok := gradTypes[n.get("Type").enum()]; ok {
		gf.Style = st
	}
	gf.Angle = n.get("Angl").numOr(90)
	gf.Scale = min(max(n.get("Scl ").numOr(100)/100, 0.1), 10)
	gf.Reverse = n.get("Rvrs").boolOr(false)
	gf.AlignWithLayer = n.get("Algn").boolOr(true)
	if o := n.get("Ofst"); o != nil {
		gf.OffsetX, gf.OffsetY = o.get("Hrzn").numOr(0)/100, o.get("Vrtc").numOr(0)/100
	}
	return &gf, true
}

// effectsBlock returns the effects block a layer carries (lmfx before lfx2).
func effectsBlock(blocks []Block) *Block {
	var lfx *Block
	for i := range blocks {
		switch blocks[i].Key {
		case "lmfx":
			return &blocks[i]
		case "lfx2":
			lfx = &blocks[i]
		}
	}
	return lfx
}

func (f *File) globalAngle() *float64 {
	for _, r := range f.resources {
		if r.ID == 1037 && len(r.Data) >= 4 {
			v := float64(int32(binary.BigEndian.Uint32(r.Data)))
			return &v
		}
	}
	return nil
}

// readStyle reads the layer effects into the layer's style.
func (f *File) readStyle(l oneimage.Layer, rec *rawLayer, p *parsed, c *readConfig, st *layerState) {
	b := effectsBlock(rec.blocks)
	if b == nil || len(b.Data) < 8 {
		return
	}
	root, _, err := parseDescriptor(b.Data[8:], c.lim.MaxDescriptorDepth, c.lim.MaxDescriptorItems)
	if err != nil {
		st.EffectsNotDrawn++ // a descriptor beyond the limits or damaged: kept, not drawn
		return
	}
	st.styleDesc = root
	if !root.get("masterFXSwitch").boolOr(true) {
		return
	}
	sr := &styleReader{globalAngle: f.globalAngle(), patterns: f.patternMap(), maxEffects: c.lim.MaxEffectsPerLayer}
	for _, it := range root.items {
		sr.readEffects(it.key, it.val)
	}
	st.EffectsApproximated += sr.approx
	st.EffectsNotDrawn += sr.bad
	if len(sr.effects) == 0 {
		return
	}
	style := &oneimage.LayerStyle{Effects: sr.effects}
	if err := l.SetStyle(style); err != nil {
		st.EffectsNotDrawn += len(sr.effects)
		return
	}
	// A second, independent read is the reference an edit is compared with.
	sr2 := &styleReader{globalAngle: f.globalAngle(), patterns: f.patternMap(), maxEffects: c.lim.MaxEffectsPerLayer}
	for _, it := range root.items {
		sr2.readEffects(it.key, it.val)
	}
	st.styleRead = &oneimage.LayerStyle{Effects: sr2.effects}
}

func (f *File) finishStyles(c *readConfig) error { return nil }

// ---- writing

func dColor(c color.NRGBA) *dnode {
	return dObjc("RGBC", "Rd  ", dDoub(float64(c.R)), "Grn ", dDoub(float64(c.G)), "Bl  ", dDoub(float64(c.B)))
}

func dContour(c oneimage.EffectContour) *dnode {
	pts := []*dnode{}
	if len(c) == 0 {
		pts = append(pts, dObjc("CrPt", "Hrzn", dDoub(0), "Vrtc", dDoub(0)), dObjc("CrPt", "Hrzn", dDoub(255), "Vrtc", dDoub(255)))
	}
	for _, p := range c {
		pts = append(pts, dObjc("CrPt", "Hrzn", dDoub(math.Round(p[0]*255)), "Vrtc", dDoub(math.Round(p[1]*255))))
	}
	return dObjc("ShpC", "Nm  ", dText("Linear"), "Crv ", dList(pts...))
}

func dBlend(m oneimage.BlendMode) *dnode {
	n, ok := blnMName[m]
	if !ok {
		n = "Nrml"
	}
	return dEnum("BlnM", n)
}

func pct(v float64) *dnode { return dUnit("#Prc", math.Round(v*100*1e6)/1e6) }
func pxl(v float64) *dnode { return dUnit("#Pxl", v) }

type itemList struct{ kv []any }

func (l *itemList) add(k string, v *dnode) { l.kv = append(l.kv, k, v) }

func effHead(e *oneimage.EffectCommon, l *itemList) {
	l.add("enab", dBool(!e.Disabled))
	l.add("present", dBool(true))
	l.add("showInDialog", dBool(true))
}

func dGradient(g oneimage.EffectGradient) *dnode {
	var cs, ts []*dnode
	for _, s := range g.Colors {
		cs = append(cs, dObjc("Clrt", "Clr ", dColor(s.Color), "Type", dEnum("Clry", "UsrS"), "Lctn", dLong(int64(math.Round(s.Location*4096))), "Mdpn", dLong(int64(math.Round(s.Midpoint*100)))))
	}
	ops := g.Opacities
	for _, s := range ops {
		ts = append(ts, dObjc("TrnS", "Opct", pct(s.Opacity), "Lctn", dLong(int64(math.Round(s.Location*4096))), "Mdpn", dLong(int64(math.Round(s.Midpoint*100)))))
	}
	return dObjc("Grdn", "Nm  ", dText("Custom"), "GrdF", dEnum("GrdF", "CstS"), "Intr", dDoub(math.Round(g.Smoothness*4096)),
		"Clrs", dList(cs...), "Trns", dList(ts...))
}

func gradTypeKey(s oneimage.GradientFillStyle) string {
	for k, v := range gradTypes {
		if v == s {
			return k
		}
	}
	return "Lnr "
}

func dGradientFill(gf oneimage.GradientFill, l *itemList) {
	l.add("Grad", dGradient(gf.Gradient))
	l.add("Angl", dUnit("#Ang", gf.Angle))
	l.add("Type", dEnum("GrdT", gradTypeKey(gf.Style)))
	l.add("Rvrs", dBool(gf.Reverse))
	l.add("Algn", dBool(gf.AlignWithLayer))
	l.add("Scl ", pct(gf.Scale))
	if gf.OffsetX != 0 || gf.OffsetY != 0 {
		l.add("Ofst", dObjc("Pnt ", "Hrzn", dUnit("#Prc", gf.OffsetX*100), "Vrtc", dUnit("#Prc", gf.OffsetY*100)))
	}
}

// effectItem returns the root key and descriptor of one model effect.
func (f *File) effectItem(e oneimage.LayerEffect, many bool) (key string, n *dnode, err error) {
	var l itemList
	ec := e.(interface{ EffectKind() string })
	_ = ec
	switch v := e.(type) {
	case *oneimage.DropShadow:
		effHead(&v.EffectCommon, &l)
		l.add("Md  ", dBlend(v.Blend))
		l.add("Clr ", dColor(v.Color))
		l.add("Opct", pct(v.Opacity))
		l.add("uglg", dBool(false))
		l.add("lagl", dUnit("#Ang", angle360(v.Angle)))
		l.add("Dstn", pxl(v.Distance))
		l.add("Ckmt", pct(v.Spread))
		l.add("blur", pxl(v.Size))
		l.add("Nose", pct(0))
		l.add("AntA", dBool(false))
		l.add("TrnS", dContour(v.Contour))
		l.add("layerConceals", dBool(v.KnockedOut))
		return "DrSh", dObjc("DrSh", l.kv...), nil
	case *oneimage.InnerShadow:
		effHead(&v.EffectCommon, &l)
		l.add("Md  ", dBlend(v.Blend))
		l.add("Clr ", dColor(v.Color))
		l.add("Opct", pct(v.Opacity))
		l.add("uglg", dBool(false))
		l.add("lagl", dUnit("#Ang", angle360(v.Angle)))
		l.add("Dstn", pxl(v.Distance))
		l.add("Ckmt", pct(v.Choke))
		l.add("blur", pxl(v.Size))
		l.add("Nose", pct(0))
		l.add("AntA", dBool(false))
		l.add("TrnS", dContour(v.Contour))
		return "IrSh", dObjc("IrSh", l.kv...), nil
	case *oneimage.OuterGlow:
		effHead(&v.EffectCommon, &l)
		l.add("Md  ", dBlend(v.Blend))
		if v.Gradient != nil {
			l.add("Grad", dGradient(*v.Gradient))
		} else {
			l.add("Clr ", dColor(v.Color))
		}
		l.add("Opct", pct(v.Opacity))
		l.add("GlwT", dEnum("BETE", "SfBL"))
		l.add("Ckmt", pct(v.Spread))
		l.add("blur", pxl(v.Size))
		l.add("Nose", pct(0))
		l.add("AntA", dBool(false))
		l.add("Inpr", pct(v.Range))
		l.add("TrnS", dContour(v.Contour))
		return "OrGl", dObjc("OrGl", l.kv...), nil
	case *oneimage.InnerGlow:
		effHead(&v.EffectCommon, &l)
		l.add("Md  ", dBlend(v.Blend))
		if v.Gradient != nil {
			l.add("Grad", dGradient(*v.Gradient))
		} else {
			l.add("Clr ", dColor(v.Color))
		}
		l.add("Opct", pct(v.Opacity))
		l.add("GlwT", dEnum("BETE", "SfBL"))
		l.add("Ckmt", pct(v.Choke))
		l.add("blur", pxl(v.Size))
		l.add("Nose", pct(0))
		l.add("AntA", dBool(false))
		l.add("Inpr", pct(v.Range))
		src := "SrcE"
		if v.Source == "center" {
			src = "SrcC"
		}
		l.add("glwS", dEnum("IGSr", src))
		l.add("TrnS", dContour(v.Contour))
		return "IrGl", dObjc("IrGl", l.kv...), nil
	case *oneimage.ColorOverlay:
		effHead(&v.EffectCommon, &l)
		l.add("Md  ", dBlend(v.Blend))
		l.add("Clr ", dColor(v.Color))
		l.add("Opct", pct(v.Opacity))
		return "SoFi", dObjc("SoFi", l.kv...), nil
	case *oneimage.Stroke:
		effHead(&v.EffectCommon, &l)
		pos := map[string]string{"outside": "OutF", "inside": "InsF", "center": "CtrF"}[v.Position]
		paint := "SClr"
		if v.Gradient != nil {
			paint = "GrFl"
		} else if v.PatternFill != nil {
			paint = "Ptrn"
		}
		l.add("Styl", dEnum("FStl", pos))
		l.add("PntT", dEnum("FrFl", paint))
		l.add("Md  ", dBlend(v.Blend))
		l.add("Opct", pct(v.Opacity))
		l.add("Sz  ", pxl(v.Size))
		switch {
		case v.Gradient != nil:
			dGradientFill(*v.Gradient, &l)
		case v.PatternFill != nil:
			pn, err := f.patternItem(v.PatternFill, &l)
			if err != nil {
				return "", nil, err
			}
			_ = pn
		default:
			l.add("Clr ", dColor(v.Color))
		}
		return "FrFX", dObjc("FrFX", l.kv...), nil
	case *oneimage.GradientOverlay:
		effHead(&v.EffectCommon, &l)
		l.add("Md  ", dBlend(v.Blend))
		l.add("Opct", pct(v.Opacity))
		dGradientFill(v.Fill, &l)
		return "GrFl", dObjc("GrFl", l.kv...), nil
	case *oneimage.PatternOverlay:
		effHead(&v.EffectCommon, &l)
		l.add("Md  ", dBlend(v.Blend))
		l.add("Opct", pct(v.Opacity))
		if _, err := f.patternItem(&v.Fill, &l); err != nil {
			return "", nil, err
		}
		return "patternFill", dObjc("patternFill", l.kv...), nil
	case *oneimage.Satin:
		effHead(&v.EffectCommon, &l)
		l.add("Md  ", dBlend(v.Blend))
		l.add("Clr ", dColor(v.Color))
		l.add("Opct", pct(v.Opacity))
		l.add("AntA", dBool(false))
		l.add("Invr", dBool(v.Inverted))
		l.add("lagl", dUnit("#Ang", angle360(v.Angle)))
		l.add("Dstn", pxl(v.Distance))
		l.add("blur", pxl(v.Size))
		l.add("MpgS", dContour(v.Contour))
		return "ChFX", dObjc("ChFX", l.kv...), nil
	case *oneimage.BevelEmboss:
		effHead(&v.EffectCommon, &l)
		l.add("hglM", dBlend(v.HighlightBlend))
		l.add("hglC", dColor(v.HighlightColor))
		l.add("hglO", pct(v.HighlightOpacity))
		l.add("sdwM", dBlend(v.ShadowBlend))
		l.add("sdwC", dColor(v.ShadowColor))
		l.add("sdwO", pct(v.ShadowOpacity))
		tech := map[string]string{"smooth": "SfBL", "chisel-hard": "PrBL", "chisel-soft": "Slmt"}[v.Technique]
		sty := map[string]string{"outer-bevel": "OtrB", "inner-bevel": "InrB", "emboss": "Embs", "pillow-emboss": "PlEb", "stroke-emboss": "strokeEmboss"}[v.Style]
		l.add("bvlT", dEnum("bvlT", tech))
		l.add("bvlS", dEnum("BESl", sty))
		l.add("uglg", dBool(false))
		l.add("lagl", dUnit("#Ang", angle360(v.Angle)))
		l.add("Lald", dUnit("#Ang", v.Altitude))
		l.add("srgR", pct(v.Depth))
		l.add("blur", pxl(v.Size))
		dir := "In  "
		if !v.Up {
			dir = "Out "
		}
		l.add("bvlD", dEnum("BESs", dir))
		l.add("TrnS", dContour(v.Contour))
		l.add("antialiasGloss", dBool(false))
		l.add("Sftn", pxl(v.Soften))
		l.add("useShape", dBool(false))
		l.add("useTexture", dBool(false))
		return "ebbl", dObjc("ebbl", l.kv...), nil
	}
	return "", nil, fmt.Errorf("%w: effect %s has no Photoshop equivalent", oneimage.ErrOperation, e.EffectKind())
}

// angle360 writes an angle as the same direction within +-360.
func angle360(a float64) float64 {
	if a > 360 || a < -360 {
		a = math.Mod(a, 360)
	}
	return a
}

var multiKey = map[string]string{"DrSh": "dropShadowMulti", "IrSh": "innerShadowMulti", "SoFi": "solidFillMulti", "FrFX": "frameFXMulti"}
var modelKeys = map[string]bool{"DrSh": true, "dropShadowMulti": true, "IrSh": true, "innerShadowMulti": true, "OrGl": true, "IrGl": true,
	"SoFi": true, "solidFillMulti": true, "FrFX": true, "frameFXMulti": true, "ChFX": true, "ebbl": true, "GrFl": true, "patternFill": true}

// styleOverrides turns the layer's style into effects blocks when it is not
// the style read from the file.
func (f *File) styleOverrides(l oneimage.Layer, st *layerState) []override {
	cur := l.Style()
	if st != nil && reflect.DeepEqual(cur, st.styleRead) {
		return nil
	}
	if st == nil && cur == nil {
		return nil
	}
	drop := []override{{key: "lfx2", drop: true}, {key: "lmfx", drop: true}, {key: "lrFX", drop: true}}
	if cur == nil || len(cur.Effects) == 0 {
		if st != nil && st.styleDesc != nil {
			// Items the model does not carry stay, as the block was read.
			return f.rewriteEffects(st, nil, nil)
		}
		return drop
	}
	items := map[string][]*dnode{}
	var order []string
	counts := map[string]int{}
	for _, e := range cur.Effects {
		k, _, _ := f.effectItem(e, false)
		counts[k]++
	}
	for _, e := range cur.Effects {
		k, n, err := f.effectItem(e, false)
		if err != nil {
			f.pending = err
			return nil
		}
		if (k == "OrGl" || k == "IrGl" || k == "ChFX" || k == "ebbl" || k == "GrFl" || k == "patternFill") && counts[k] > 1 {
			f.pending = fmt.Errorf("%w: %w: Photoshop stores one %s per layer", oneimage.ErrUnsupported, oneimage.ErrOperation, e.EffectKind())
			return nil
		}
		if counts[k] > 1 {
			k = multiKey[k]
		}
		if _, ok := items[k]; !ok {
			order = append(order, k)
		}
		items[k] = append(items[k], n)
	}
	var out []ditem
	for _, k := range order {
		if len(items[k]) == 1 {
			out = append(out, ditem{k, items[k][0]})
		} else {
			out = append(out, ditem{k, dList(items[k]...)})
		}
	}
	var orig *dnode
	if st != nil {
		orig = st.styleDesc
	}
	return f.rewriteEffects(st, out, orig)
}

// rewriteEffects builds the effects block: the original root's items keep
// their place and bytes, except the ones the model owns, which are replaced by
// the model's items.
func (f *File) rewriteEffects(st *layerState, model []ditem, orig *dnode) []override {
	root := dObjc("null")
	root.items = append(root.items, ditem{"Scl ", pct(1)}, ditem{"masterFXSwitch", dBool(true)})
	used := map[string]bool{}
	if orig != nil {
		root.items = root.items[:0]
		for _, it := range orig.items {
			if it.key == "numModifyingFX" {
				continue
			}
			if modelKeys[it.key] {
				for _, m := range model {
					if m.key == it.key && !used[m.key] {
						used[m.key] = true
						root.items = append(root.items, m)
					}
				}
				continue
			}
			if it.key == "masterFXSwitch" {
				root.items = append(root.items, ditem{"masterFXSwitch", dBool(true)})
				continue
			}
			root.items = append(root.items, it)
		}
	}
	for _, m := range model {
		if !used[m.key] {
			root.items = append(root.items, m)
		}
	}
	if len(model) == 0 && len(root.items) <= 2 {
		return []override{{key: "lfx2", drop: true}, {key: "lmfx", drop: true}, {key: "lrFX", drop: true}}
	}
	var w dwriter
	w.u32(0)
	w.u32(16)
	root.encode(&w)
	ovs := []override{{key: "lrFX", drop: true}}
	have := map[string]bool{}
	if st != nil {
		for _, b := range st.blocks {
			have[b.Key] = true
		}
	}
	if have["lmfx"] {
		ovs = append(ovs, override{key: "lmfx", data: w.b})
	}
	if have["lfx2"] || !have["lmfx"] {
		ovs = append(ovs, override{key: "lfx2", data: w.b})
	}
	return ovs
}
