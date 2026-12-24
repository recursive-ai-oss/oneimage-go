package psd

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"unicode/utf16"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
)

// ReadOption configures [Parse] and [Read].
type ReadOption func(*readConfig)

type readConfig struct {
	once      bool // the document is rendered once, so no tiles are kept
	lim       Limits
	ilim      oneimage.Limits
	drawFills bool
	spill     *layers.SpillOptions
	ctx       context.Context
	par       int
	keepMatte bool
}

// WithParallelism caps the goroutines the plane decoding of one [Parse] uses
// at n (0, the default, is the process-wide setting, see
// [oneimage.SetParallelism]). It changes speed only. For the registered
// decoder the cap comes from [oneimage.WithParallelism] instead.
func WithParallelism(n int) ReadOption { return func(c *readConfig) { c.par = n } }

// WithKeepMatte keeps the white matte Photoshop blends a merged image's
// transparency with: the registered decoder then returns the stored samples
// instead of straight colours. The default is false (the matte is removed).
// Only [NewFormat] reads it; [Parse] always works on the layers.
func WithKeepMatte(on bool) ReadOption { return func(c *readConfig) { c.keepMatte = on } }

// onceOnly marks a document read only to be flattened.
func onceOnly(c *readConfig) { c.once = true }

// WithLimits sets the PSD structure limits (default [DefaultLimits]).
func WithLimits(l Limits) ReadOption { return func(c *readConfig) { c.lim = l } }

// WithImageLimits sets the pixel, dimension and expansion limits (default
// [oneimage.DefaultLimits]).
func WithImageLimits(l oneimage.Limits) ReadOption { return func(c *readConfig) { c.ilim = l } }

// WithDrawFills chooses whether gradient and pattern fill layers are drawn
// from their settings (the default) or load as pixel layers of the raster
// Photoshop stored.
func WithDrawFills(on bool) ReadOption { return func(c *readConfig) { c.drawFills = on } }

// WithSpill lets the document's sealed layer pixels move out of memory (see
// [layers.SpillOptions]).
func WithSpill(s *layers.SpillOptions) ReadOption { return func(c *readConfig) { c.spill = s } }

// File is a loaded or new Photoshop document: the layered
// [layers.Document] and everything else the file carries. A File is for one
// goroutine.
type File struct {
	doc         *layers.Document
	mode        ColorMode
	depth       int
	large       bool
	profile     []byte
	resources   []Resource
	resTail     []byte
	docBlocks   []Block
	docTail     []byte
	globalMask  []byte
	colorData   []byte
	patterns    map[string]*layers.EffectPattern
	newPatterns map[string]*layers.EffectPattern
	newOrder    []string
	pending     error
	lim         Limits
}

// Document returns the layered document. Edit it through the layer model;
// [File.Save] writes the current state.
func (f *File) Document() *layers.Document { return f.doc }

// ColorMode returns the source colour mode. A saved document is always RGB.
func (f *File) ColorMode() ColorMode { return f.mode }

// SourceBitDepth returns the stored bit depth: 1, 8, 16 or 32.
func (f *File) SourceBitDepth() int { return f.depth }

// WasLarge reports that the file was a PSB.
func (f *File) WasLarge() bool { return f.large }

// Profile returns the embedded ICC profile bytes, or nil.
func (f *File) Profile() []byte { return f.profile }

// Resources returns the image resources in file order.
func (f *File) Resources() []Resource { return append([]Resource(nil), f.resources...) }

// DocumentBlocks returns the document-level tagged blocks in file order.
func (f *File) DocumentBlocks() []Block { return append([]Block(nil), f.docBlocks...) }

// Info returns the file facts about a layer of the document (the zero value
// for a layer the file does not know, with Kind taken from the model).
func (f *File) Info(l layers.Layer) LayerInfo {
	st := layerStateOf(l)
	if st == nil {
		k := KindPixel
		switch l.Kind() {
		case layers.KindGroup:
			k = KindGroup
		case layers.KindFill:
			k = KindSolidColorFill
		case layers.KindAdjustment:
			k = KindAdjustment
		}
		return LayerInfo{Kind: k, GroupOpen: true}
	}
	li := st.LayerInfo
	li.Blocks = append([]Block(nil), st.blocks...)
	return li
}

// Read loads a document from r, reading it whole first.
func Read(r io.Reader, opts ...ReadOption) (*File, error) {
	return ReadContext(context.Background(), r, opts...)
}

// ReadContext is [Read] that stops with ctx.Err() once ctx is cancelled: it is
// checked while r is drained, before parsing and before each layer is built.
func ReadContext(ctx context.Context, r io.Reader, opts ...ReadOption) (*File, error) {
	c := readConfig{}
	for _, o := range opts {
		o(&c)
	}
	max := c.ilim.Resolved().MaxInputBytes
	if ctx.Done() != nil {
		r = &ctxReader{ctx: ctx, r: r}
	}
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, limitErr("input bytes", int64(len(b)), max)
	}
	return ParseContext(ctx, b, opts...)
}

// Parse reads a document's layers. The data is kept: the returned File refers
// to it for blocks and resources, so it must not be changed afterwards.
func Parse(data []byte, opts ...ReadOption) (*File, error) {
	return ParseContext(context.Background(), data, opts...)
}

// ParseContext is [Parse] that stops with ctx.Err() once ctx is cancelled: it
// is checked before parsing and before each layer is built.
func ParseContext(ctx context.Context, data []byte, opts ...ReadOption) (*File, error) {
	c := readConfig{drawFills: true}
	for _, o := range opts {
		o(&c)
	}
	if ctx.Done() != nil {
		c.ctx = ctx
	}
	c.lim = c.lim.Resolved()
	c.ilim = c.ilim.Resolved()
	if c.ctx != nil {
		if err := c.ctx.Err(); err != nil {
			return nil, err
		}
	}
	p, err := parseContainer(data, c.lim, c.ilim, true)
	if err != nil {
		return nil, err
	}
	p.par = c.par
	return buildFile(p, &c)
}

// layerState is what the file said about a layer, kept so an unchanged layer
// writes back as it was.
type layerState struct {
	LayerInfo
	blocks     []Block
	pascal     []byte
	ranges     []byte
	name       string
	id         int
	fill       float64
	locks      layers.LayerLocks
	sect       int // the lsct type read (0 none)
	adjOp      oneimage.Op
	styleRead  *layers.LayerStyle // an independent copy of the style as read
	styleDesc  *dnode
	fillBrush  oneimage.Brush
	maskFlags  uint8
	vectorMask bool
}

func docFormat(depth int) oneimage.PixelFormat {
	switch depth {
	case 16:
		return oneimage.NRGBA16
	case 32:
		return oneimage.NRGBAF32
	}
	return oneimage.NRGBA8
}

var blendKeys = map[string]oneimage.BlendMode{
	"norm": oneimage.BlendNormal, "mul ": oneimage.BlendMultiply, "scrn": oneimage.BlendScreen, "over": oneimage.BlendOverlay,
	"dark": oneimage.BlendDarken, "lite": oneimage.BlendLighten, "div ": oneimage.BlendColorDodge, "idiv": oneimage.BlendColorBurn,
	"hLit": oneimage.BlendHardLight, "sLit": oneimage.BlendSoftLight, "diff": oneimage.BlendDifference, "smud": oneimage.BlendExclusion,
	"lbrn": oneimage.BlendLinearBurn, "lddg": oneimage.BlendLinearDodge, "vLit": oneimage.BlendVividLight, "lLit": oneimage.BlendLinearLight,
	"pLit": oneimage.BlendPinLight, "hMix": oneimage.BlendHardMix, "fsub": oneimage.BlendSubtract, "fdiv": oneimage.BlendDivide,
	"hue ": oneimage.BlendHue, "sat ": oneimage.BlendSaturation, "colr": oneimage.BlendColor, "lum ": oneimage.BlendLuminosity,
	// No equivalents: they render as Normal, Darken and Lighten and keep their key.
	"diss": oneimage.BlendNormal, "dkCl": oneimage.BlendDarken, "lgCl": oneimage.BlendLighten,
}

var blendKeyOf = func() map[oneimage.BlendMode]string {
	m := map[oneimage.BlendMode]string{}
	for k, v := range blendKeys {
		if k == "diss" || k == "dkCl" || k == "lgCl" {
			continue
		}
		m[v] = k
	}
	m[oneimage.BlendAdd] = "lddg"
	return m
}()

func isSourceOnlyKey(k string) bool { return k == "diss" || k == "dkCl" || k == "lgCl" }

func (r *rawLayer) unicodeName() (string, bool) {
	b := r.block("luni")
	if b == nil || len(b.Data) < 4 {
		return "", false
	}
	n := int(binary.BigEndian.Uint32(b.Data))
	if n < 0 || n > (len(b.Data)-4)/2 {
		return "", false
	}
	u := make([]uint16, n)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b.Data[4+2*i:])
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u)), true
}

func blockU32(b *Block) (uint32, bool) {
	if b == nil || len(b.Data) < 4 {
		return 0, false
	}
	return binary.BigEndian.Uint32(b.Data), true
}

// classify says what kind of layer a record is, by its blocks.
func classify(r *rawLayer, sect int) Kind {
	switch {
	case sect == 1 || sect == 2:
		return KindGroup
	case r.block("TySh") != nil || r.block("tySh") != nil:
		return KindText
	case r.block("SoLd") != nil || r.block("SoLE") != nil || r.block("PlLd") != nil || r.block("plLd") != nil:
		return KindSmartObject
	case r.block("GdFl") != nil || r.block("PtFl") != nil:
		return KindGradientOrPatternFill
	case r.block("SoCo") != nil:
		return KindSolidColorFill
	case r.block("vmsk") != nil || r.block("vsms") != nil || r.block("vstk") != nil:
		return KindShape
	}
	for _, b := range r.blocks {
		if isAdjustKey(b.Key) {
			return KindAdjustment
		}
	}
	for _, b := range r.blocks {
		if isOtherAdjustKey(b.Key) {
			return KindUnsupportedAdjustment
		}
	}
	return KindPixel
}

type groupFrame struct {
	children []layers.Layer
	states   []*layerState
}

func buildFile(p *parsed, c *readConfig) (*File, error) {
	h := p.hdr
	dd := sampleDepth(h.depth)
	if h.mode == ModeCMYK {
		dd = 8 // CMYK converts to 8-bit RGB
	}
	dopts := layers.DocumentOptions{Format: docFormat(dd), Spill: c.spill}
	if c.once {
		dopts.RenderCacheBytes = -1
	}
	doc, err := layers.NewDocument(h.w, h.h, dopts)
	if err != nil {
		return nil, err
	}
	f := &File{doc: doc, mode: h.mode, depth: h.depth, large: h.large, resources: p.resources, resTail: p.resTail,
		docBlocks: p.docBlocks, docTail: p.docTail, globalMask: p.globalMask, colorData: p.colorData,
		lim: c.lim}
	f.profile = validProfile(h.mode, iccOf(p.resources))
	var cmykProf *oneimage.Profile
	if h.mode == ModeCMYK {
		cmykProf = cmykProfile(p.resources)
	}
	// The pixels of every vector mask count with the layers' own, and all of
	// them before the first is rasterised.
	pixels := p.pixels
	for i := range p.layers {
		_, _, _, _, cost, _ := planMask(&p.layers[i], h.w, h.h)
		if pixels += cost; pixels > c.ilim.MaxTotalPixels {
			return nil, limitErr("total layer pixels", pixels, c.ilim.MaxTotalPixels)
		}
	}
	f.loadPatterns(p, c)
	stack := []*groupFrame{{}}
	var budgetPix int64
	_ = budgetPix
	for i := range p.layers {
		if c.ctx != nil {
			if err := c.ctx.Err(); err != nil {
				return nil, err
			}
		}
		rec := &p.layers[i]
		sect := 0
		if v, ok := blockU32(rec.block("lsct")); ok {
			sect = int(v)
		} else if v, ok := blockU32(rec.block("lsdk")); ok {
			sect = int(v)
		}
		if sect == 3 {
			if len(stack) > c.lim.MaxNesting {
				return nil, limitErr("group nesting", int64(len(stack)), int64(c.lim.MaxNesting))
			}
			stack = append(stack, &groupFrame{})
			continue
		}
		var l layers.Layer
		var st *layerState
		if sect == 1 || sect == 2 {
			l, st, err = f.buildGroup(rec, sect, stack[len(stack)-1], len(stack) > 1)
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		} else {
			l, st, err = f.buildLayer(rec, p, c, cmykProf)
		}
		if err != nil {
			return nil, err
		}
		top := stack[len(stack)-1]
		top.children = append(top.children, l)
		top.states = append(top.states, st)
	}
	// A divider that was never closed: its members belong to the parent.
	for len(stack) > 1 {
		orphan := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		stack[len(stack)-1].children = append(stack[len(stack)-1].children, orphan.children...)
		stack[len(stack)-1].states = append(stack[len(stack)-1].states, orphan.states...)
	}
	root := doc.Root()
	for _, l := range stack[0].children {
		if err := root.Add(l); err != nil {
			return nil, err
		}
	}
	if err := f.finishStyles(c); err != nil {
		return nil, err
	}
	for _, l := range stack[0].children {
		if pl, ok := l.(*layers.PixelLayer); ok {
			pl.Flush()
		}
	}
	return f, nil
}

// buildGroup makes a group from its closing record; the children collected
// since the matching divider belong to it.
func (f *File) buildGroup(rec *rawLayer, sect int, fr *groupFrame, nested bool) (layers.Layer, *layerState, error) {
	passThrough := rec.blendKey == "pass"
	g := f.doc.NewGroup(f.layerName(rec), passThrough)
	st := &layerState{LayerInfo: LayerInfo{Kind: KindGroup, GroupOpen: sect == 1}, sect: sect}
	g.SetExtra(st)
	if !nested {
		// A group record with no divider before it has no members.
		fr = &groupFrame{}
	}
	if err := f.commonProps(g, rec, st); err != nil {
		return nil, nil, err
	}
	for _, ch := range fr.children {
		if err := g.Add(ch); err != nil {
			return nil, nil, err
		}
	}
	return g, st, nil
}

func (f *File) layerName(rec *rawLayer) string {
	if n, ok := rec.unicodeName(); ok {
		return n
	}
	return latin1(rec.name)
}

// commonProps applies the record's opacity, blend mode, flags, blocks, mask
// and effects to a layer and fills its state.
func (f *File) commonProps(l layers.Layer, rec *rawLayer, st *layerState) error {
	st.blocks = rec.blocks
	st.pascal = rec.name
	st.ranges = rec.ranges
	st.name = f.layerName(rec)
	l.SetName(st.name)
	l.SetOpacity(float64(rec.opacity) / 255)
	st.fill = 1
	if b := rec.block("iOpa"); b != nil && len(b.Data) >= 1 {
		st.fill = float64(b.Data[0]) / 255
		l.SetFillOpacity(st.fill)
	}
	l.SetVisible(rec.flags&2 == 0)
	l.SetClipToBelow(rec.clip == 1)
	if v, ok := blockU32(rec.block("lspf")); ok {
		st.locks = layers.LayerLocks{TransparentPixels: v&1 != 0, Pixels: v&2 != 0, Position: v&4 != 0, All: v&0x80000000 != 0}
		l.SetLocks(st.locks)
	}
	if v, ok := blockU32(rec.block("lyid")); ok {
		st.LayerID, st.HasLayerID, st.id = int(v), true, int(v)
	} else {
		st.id = l.ID()
	}
	key := rec.blendKey
	if m, ok := blendKeys[key]; ok {
		_ = l.SetBlendMode(m)
		if isSourceOnlyKey(key) {
			st.SourceBlendKey = key
		}
	} else if key != "pass" {
		st.SourceBlendKey = key
	}
	return nil
}

// planes decodes the colour and transparency planes of a layer.
func (f *File) layerSamples(rec *rawLayer, p *parsed, c *readConfig, prof *oneimage.Profile) (*samples, error) {
	w, h := rec.w(), rec.h()
	base := baseChannels(p.hdr.mode)
	s := &samples{mode: p.hdr.mode, depth: p.hdr.depth, w: w, h: h, palette: p.colorData, profile: prof}
	byID := map[int]rawChan{}
	for _, ch := range rec.chans {
		if _, dup := byID[ch.id]; !dup {
			byID[ch.id] = ch
		}
	}
	dec := func(id int) ([]byte, error) {
		ch, ok := byID[id]
		if !ok {
			return nil, nil
		}
		return channelPlane(ch, w, h, p.hdr.depth, p.hdr.large, c.lim, c.ilim)
	}
	var err error
	big := int64(w)*int64(h) >= 1<<18
	ids := make([]int, 0, base+1)
	for i := 0; i < base; i++ {
		ids = append(ids, i)
	}
	ids = append(ids, -1)
	planes, err := decodePlanes(p.par, len(ids), big, func(i int) ([]byte, error) { return dec(ids[i]) })
	if err != nil {
		return nil, err
	}
	s.ch = planes[:base]
	// Missing colour planes read as zero.
	n := w * h
	bps := max(sampleDepth(p.hdr.depth)/8, 1)
	for i := range s.ch {
		if s.ch[i] == nil {
			s.ch[i] = make([]byte, n*bps)
		}
	}
	s.alpha = planes[base]
	return s, nil
}

func (f *File) buildLayer(rec *rawLayer, p *parsed, c *readConfig, prof *oneimage.Profile) (layers.Layer, *layerState, error) {
	kind := classify(rec, 0)
	st := &layerState{LayerInfo: LayerInfo{Kind: kind}}
	var l layers.Layer
	switch kind {
	case KindAdjustment:
		var op oneimage.Op
		for i := range rec.blocks {
			if isAdjustKey(rec.blocks[i].Key) {
				op = adjustOp(&rec.blocks[i], rec.blocks, c.lim, p.hdr.mode)
				break
			}
		}
		if p.hdr.mode == ModeCMYK || p.hdr.mode == ModeLab {
			// These act on ink or Lab channels, and the pixels were converted to RGB.
			if k := rec.firstAdjustKey(); k != "nvrt" && k != "thrs" && k != "post" {
				op = nil
			}
		}
		if op == nil {
			op = oneimage.Levels(0, 1, 1, 0, 1)
		}
		al, err := f.doc.NewAdjustmentLayer(f.layerName(rec), op)
		if err != nil {
			return nil, nil, err
		}
		st.adjOp = op
		l = al
	case KindSolidColorFill:
		if fl := f.solidFill(rec, c); fl != nil {
			st.fillBrush = fl.Brush()
			l = fl
		}
	case KindGradientOrPatternFill:
		if c.drawFills {
			if fl := f.gradientFill(rec, p, c, prof); fl != nil {
				st.fillBrush = fl.Brush()
				l = fl
			}
		}
	}
	if l == nil {
		pl, err := f.pixelLayer(rec, p, c, prof)
		if err != nil {
			return nil, nil, err
		}
		l = pl
	}
	if err := f.commonProps(l, rec, st); err != nil {
		return nil, nil, err
	}
	if err := f.readMask(l, rec, p, c, st); err != nil {
		return nil, nil, err
	}
	f.readStyle(l, rec, p, c, st)
	l.SetExtra(st)
	return l, st, nil
}

func (r *rawLayer) firstAdjustKey() string {
	for _, b := range r.blocks {
		if isAdjustKey(b.Key) {
			return b.Key
		}
	}
	return ""
}

func (f *File) pixelLayer(rec *rawLayer, p *parsed, c *readConfig, prof *oneimage.Profile) (*layers.PixelLayer, error) {
	w, h := rec.w(), rec.h()
	name := f.layerName(rec)
	if w == 0 || h == 0 || p.hdr.mode == ModeBitmap {
		return f.doc.NewPixelLayer(name, 0, 0, rec.left, rec.top)
	}
	s, err := f.layerSamples(rec, p, c, prof)
	if err != nil {
		return nil, err
	}
	pm, err := s.pixmap(true, false)
	if err != nil {
		return nil, err
	}
	return f.doc.NewPixelLayerFromImage(name, pm, rec.left, rec.top)
}

func (f *File) solidFill(rec *rawLayer, c *readConfig) *layers.FillLayer {
	b := rec.block("SoCo")
	if b == nil || len(b.Data) < 4 {
		return nil
	}
	n, _, err := parseDescriptor(b.Data[4:], c.lim.MaxDescriptorDepth, c.lim.MaxDescriptorItems)
	if err != nil {
		return nil
	}
	col, ok := descColor(n.get("Clr "))
	if !ok {
		return nil
	}
	fl, err := f.doc.NewSolidFillLayer(f.layerName(rec), col)
	if err != nil {
		return nil
	}
	return fl
}

// descColor reads an RGBC or Grsc colour object.
func descColor(n *dnode) (color.NRGBA, bool) {
	if n == nil || n.typ != "Objc" {
		return color.NRGBA{}, false
	}
	to8 := func(v float64) uint8 { return uint8(max(0, min(255, int(v+0.5)))) }
	switch n.class {
	case "RGBC":
		r, ok1 := n.get("Rd  ").num()
		g, ok2 := n.get("Grn ").num()
		b, ok3 := n.get("Bl  ").num()
		if !(ok1 && ok2 && ok3) {
			return color.NRGBA{}, false
		}
		return color.NRGBA{to8(r), to8(g), to8(b), 255}, true
	case "Grsc":
		g, ok := n.get("Gry ").num()
		if !ok {
			return color.NRGBA{}, false
		}
		v := to8(g * 255 / 100)
		return color.NRGBA{v, v, v, 255}, true
	}
	return color.NRGBA{}, false
}

// ---- masks

type maskHeader struct {
	rect               image.Rectangle
	def, flags         uint8
	density            uint8
	feather            float64
	hasReal            bool
	realFlags, realDef uint8
	realRect           image.Rectangle
}

func parseMaskHeader(d []byte) (m maskHeader, ok bool) {
	if len(d) < 18 {
		return m, false
	}
	r := &reader{d: d}
	top, left, bottom, right := int(r.i32()), int(r.i32()), int(r.i32()), int(r.i32())
	m.rect = image.Rect(left, top, max(right, left), max(bottom, top))
	m.def, m.flags = d[16], d[17]
	m.density = 255
	r.p = 18
	params := func() {
		pf := r.u8()
		if pf&1 != 0 {
			m.density = r.u8()
		}
		if pf&2 != 0 {
			m.feather = r.f64()
		}
		if pf&4 != 0 {
			r.u8()
		}
		if pf&8 != 0 {
			r.f64()
		}
	}
	real := func() bool {
		if r.left() < 18 {
			return false
		}
		m.realFlags, m.realDef = r.u8(), r.u8()
		t, l, b, rt := int(r.i32()), int(r.i32()), int(r.i32()), int(r.i32())
		m.realRect = image.Rect(l, t, max(rt, l), max(b, t))
		m.hasReal = true
		return true
	}
	if m.flags&16 != 0 && r.left() >= 1 {
		// The parameters follow the flags. Some writers put them after the
		// real-mask fields instead: take that position when the first does not
		// leave room for the fields.
		save := r.p
		params()
		rest := r.left()
		if (rest > 3 && rest < 18) || r.err != nil {
			r.p, r.err = save, nil
			m.density, m.feather = 255, 0
			if real() {
				params()
			}
		} else if rest >= 18 {
			real()
		}
	} else if r.left() >= 18 {
		real()
	}
	r.err = nil
	return m, true
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// layerStateOf returns the file facts a reader attached to l, or nil for a
// layer it did not read.
func layerStateOf(l layers.Layer) *layerState {
	st, _ := l.Extra().(*layerState)
	return st
}
