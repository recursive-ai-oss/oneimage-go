package psd

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"reflect"
	"unicode/utf16"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/flate"
	"recursiveai.org/go/oneimage/layers"
)

// WriteOption configures [File.Save].
type WriteOption func(*writeConfig)

type writeConfig struct {
	comp  Compression
	large *bool
	ctx   context.Context
}

// WithCompression sets how channels are stored. The default, and
// [CompressionDefault], is [RLE].
func WithCompression(c Compression) WriteOption { return func(w *writeConfig) { w.comp = c } }

// WithLarge forces a PSB (true) or a PSD (false). By default a document wider
// or taller than 30,000 pixels is a PSB and others are PSDs. Forcing a PSD
// for a document that does not fit one fails with [oneimage.ErrUnsupported].
func WithLarge(on bool) WriteOption { return func(w *writeConfig) { w.large = &on } }

// EncodeOptions are the options of the registered encoder (pass a pointer to
// [oneimage.Encode]): a flat document of the image's pixels.
type EncodeOptions struct {
	// Compression is how channels are stored. The zero value is
	// [CompressionDefault], which is [RLE]; set [Raw] to store samples as they
	// are.
	Compression Compression
	// Large forces a PSB (true) or PSD (false); nil chooses by size.
	Large *bool
}

type encoder struct{}

func (encoder) Encode(w io.Writer, img *oneimage.Image, opts any, _ *oneimage.EncodeRequest) error {
	var o EncodeOptions
	switch v := opts.(type) {
	case nil:
	case *EncodeOptions:
		o = *v
	case EncodeOptions:
		o = v
	default:
		return fmt.Errorf("%w: psd options are *psd.EncodeOptions", oneimage.ErrOperation)
	}
	if img == nil || len(img.Frames) == 0 {
		return fmt.Errorf("%w: no image to encode", oneimage.ErrOperation)
	}
	pm := oneimage.FromImage(img.Frames[0].Image)
	if pm == nil {
		return fmt.Errorf("%w: frame without pixels", oneimage.ErrOperation)
	}
	f, err := fromPixmap(pm)
	if err != nil {
		return err
	}
	wo := []WriteOption{WithCompression(o.Compression)}
	if o.Large != nil {
		wo = append(wo, WithLarge(*o.Large))
	}
	cfg := newWriteConfig(wo)
	cfg.flat = true
	b, err := f.build(cfg)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

type flatConfig struct {
	writeConfig
	flat bool
}

func newWriteConfig(opts []WriteOption) *flatConfig {
	c := &flatConfig{}
	c.comp = CompressionDefault
	for _, o := range opts {
		o(&c.writeConfig)
	}
	return c
}

// fromPixmap makes a one-layer document of pm: opaque images are saved flat,
// others keep their transparency in the layer.
func fromPixmap(pm *oneimage.Pixmap) (*File, error) {
	var of oneimage.PixelFormat
	switch pm.Format.Sample {
	case oneimage.Uint8:
		of = oneimage.NRGBA8
	case oneimage.Float32:
		of = oneimage.NRGBAF32
	default:
		of = oneimage.NRGBA16
	}
	doc, err := layers.NewDocument(pm.Rect.Dx(), pm.Rect.Dy(), layers.DocumentOptions{Format: of})
	if err != nil {
		return nil, err
	}
	l, err := doc.NewPixelLayerFromImage("Background", pm, 0, 0)
	if err != nil {
		return nil, err
	}
	if err := doc.Root().Add(l); err != nil {
		return nil, err
	}
	return FromDocument(doc), nil
}

// FromDocument returns a File for a document built in memory, ready to
// [File.Save]. The document is not copied.
func FromDocument(doc *layers.Document) *File {
	d := 8
	switch doc.PixelFormat() {
	case oneimage.NRGBA16:
		d = 16
	case oneimage.NRGBAF32:
		d = 32
	}
	return &File{doc: doc, mode: ModeRGB, depth: d, lim: DefaultLimits()}
}

// SetProfile sets the ICC profile saved with the document (nil keeps the
// built-in sRGB profile for new documents).
func (f *File) SetProfile(icc []byte) {
	f.profile = icc
	for i := range f.resources {
		if f.resources[i].ID == 1039 {
			f.resources[i].Data = icc
			return
		}
	}
}

// Save writes the document to w. The same File saved twice gives the same
// bytes. Documents are saved as RGB at the document's depth; a document wider
// or taller than 30,000 pixels (or saved with [WithLarge]) becomes a PSB.
func (f *File) Save(w io.Writer, opts ...WriteOption) error {
	return f.SaveContext(context.Background(), w, opts...)
}

// SaveContext is [File.Save] that stops with ctx.Err() once ctx is cancelled:
// it is checked before each layer is written out and before the output is
// written.
func (f *File) SaveContext(ctx context.Context, w io.Writer, opts ...WriteOption) error {
	b, err := f.BytesContext(ctx, opts...)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// Bytes is [File.Save] into memory.
func (f *File) Bytes(opts ...WriteOption) ([]byte, error) {
	return f.BytesContext(context.Background(), opts...)
}

// BytesContext is [File.Bytes] with the cancellation of [File.SaveContext].
func (f *File) BytesContext(ctx context.Context, opts ...WriteOption) ([]byte, error) {
	cfg := newWriteConfig(opts)
	if ctx.Done() != nil {
		cfg.ctx = ctx
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return f.build(cfg)
}

// ---- encoding of channels

// packBitsRow encodes one row.
func packBitsRow(dst, row []byte) []byte {
	for i := 0; i < len(row); {
		j := i + 1
		for j < len(row) && row[j] == row[i] && j-i < 128 {
			j++
		}
		if j-i >= 3 {
			dst = append(dst, byte(257-(j-i)), row[i])
			i = j
			continue
		}
		// A literal run stops where a run of three or more begins.
		k := i
		for k < len(row) && k-i < 128 {
			if k+2 < len(row) && row[k] == row[k+1] && row[k] == row[k+2] {
				break
			}
			k++
		}
		if k == i {
			k = i + 1
		}
		dst = append(dst, byte(k-i-1))
		dst = append(dst, row[i:k]...)
		i = k
	}
	return dst
}

// predict applies the forward prediction in place on a copy.
func predict(plane []byte, w, h, depth int) []byte {
	rb := rowBytes(w, depth)
	out := make([]byte, len(plane))
	copy(out, plane)
	for y := 0; y < h; y++ {
		row := out[y*rb : (y+1)*rb]
		if depth == 32 {
			tmp := make([]byte, rb)
			for x := 0; x < w; x++ {
				for b := 0; b < 4; b++ {
					tmp[b*w+x] = row[x*4+b]
				}
			}
			copy(row, tmp)
		}
		if depth == 16 {
			for i := rb - 2; i >= 2; i -= 2 {
				v := binary.BigEndian.Uint16(row[i:]) - binary.BigEndian.Uint16(row[i-2:])
				binary.BigEndian.PutUint16(row[i:], v)
			}
		} else {
			for i := rb - 1; i >= 1; i-- {
				row[i] -= row[i-1]
			}
		}
	}
	return out
}

func zlibBytes(b []byte) []byte {
	var buf bytes.Buffer
	z := flate.NewZlibWriter(&buf, 6)
	_, _ = z.Write(b)
	_ = z.Close()
	return buf.Bytes()
}

// encodeChannel returns a layer channel: the compression code and data.
func encodeChannel(comp Compression, plane []byte, w, h, depth int, large bool) []byte {
	out := binary.BigEndian.AppendUint16(nil, comp.code())
	if len(plane) == 0 {
		return binary.BigEndian.AppendUint16(nil, 0)
	}
	rb := rowBytes(w, depth)
	comp = comp.resolved()
	switch comp {
	case RLE:
		var rows []byte
		counts := make([]int, h)
		for y := 0; y < h; y++ {
			before := len(rows)
			rows = packBitsRow(rows, plane[y*rb:(y+1)*rb])
			counts[y] = len(rows) - before
		}
		for _, n := range counts {
			if large {
				out = binary.BigEndian.AppendUint32(out, uint32(n))
			} else {
				out = binary.BigEndian.AppendUint16(out, uint16(n))
			}
		}
		return append(out, rows...)
	case ZIP:
		return append(out, zlibBytes(plane)...)
	case ZIPPrediction:
		return append(out, zlibBytes(predict(plane, w, h, depth))...)
	}
	return append(out, plane...)
}

// ---- planes from pixmaps

// rgbaPlanes splits a NRGBA pixmap of the document's format into
// big-endian planes: red, green, blue, alpha.
func rgbaPlanes(pm *oneimage.Pixmap, depth int) [4][]byte {
	w, h := pm.Rect.Dx(), pm.Rect.Dy()
	n := w * h
	var out [4][]byte
	bps := depth / 8
	for c := range out {
		out[c] = make([]byte, n*bps)
	}
	for y := 0; y < h; y++ {
		switch depth {
		case 8:
			row := pm.Row8(pm.Rect.Min.Y + y)
			for x := 0; x < w; x++ {
				for c := 0; c < 4; c++ {
					out[c][y*w+x] = row[x*4+c]
				}
			}
		case 16:
			row := pm.Row16(pm.Rect.Min.Y + y)
			for x := 0; x < w; x++ {
				for c := 0; c < 4; c++ {
					binary.BigEndian.PutUint16(out[c][(y*w+x)*2:], row[x*4+c])
				}
			}
		default:
			row := pm.RowF(pm.Rect.Min.Y + y)
			for x := 0; x < w; x++ {
				for c := 0; c < 4; c++ {
					binary.BigEndian.PutUint32(out[c][(y*w+x)*4:], math.Float32bits(row[x*4+c]))
				}
			}
		}
	}
	return out
}

func (f *File) docDepth() int {
	switch f.doc.PixelFormat() {
	case oneimage.NRGBA16:
		return 16
	case oneimage.NRGBAF32:
		return 32
	}
	return 8
}

// ---- layer records

type outChan struct {
	id   int
	data []byte
}

type outLayer struct {
	rect                 [4]int32 // top, left, bottom, right
	chans                []outChan
	blendKey             string
	opacity, clip, flags uint8
	mask                 []byte
	ranges               []byte
	pascal               []byte
	blocks               []Block
}

// pascalName is the name as a padded Pascal string in Latin-1, with '?' for
// other characters.
func pascalName(name string) []byte {
	var b []byte
	for _, r := range name {
		if r > 255 {
			b = append(b, '?')
		} else {
			b = append(b, byte(r))
		}
		if len(b) == 255 {
			break
		}
	}
	return b
}

func unicodeBlock(name string) []byte {
	var w dwriter
	u := utf16.Encode([]rune(name))
	w.u32(uint32(len(u)))
	for _, c := range u {
		w.b = binary.BigEndian.AppendUint16(w.b, c)
	}
	return w.b
}

func u32b(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

type override struct {
	key  string
	data []byte
	drop bool
}

// mergeBlocks returns the original blocks with the overrides applied: an
// overridden block is replaced in place (or dropped); overrides without an
// original are appended in order.
func mergeBlocks(orig []Block, ovs []override) []Block {
	out := make([]Block, 0, len(orig)+len(ovs))
	used := make([]bool, len(ovs))
	for _, b := range orig {
		hit := -1
		for i, o := range ovs {
			if o.key == b.Key && !used[i] {
				hit = i
				break
			}
		}
		if hit < 0 {
			out = append(out, b)
			continue
		}
		used[hit] = true
		if !ovs[hit].drop {
			nb := b
			nb.Data = ovs[hit].data
			out = append(out, nb)
		}
	}
	for i, o := range ovs {
		if !used[i] && !o.drop {
			out = append(out, Block{Key: o.key, Data: o.data})
		}
	}
	return out
}

func round8(v float64) uint8 { return uint8(max(0, min(255, int(v*255+0.5)))) }

// layerOut turns a model layer into a layer record (without the group
// divider, which the caller adds). sect is the lsct type for groups.
func (f *File) layerOut(l layers.Layer, cfg *flatConfig, depth int, large bool, sect int) (*outLayer, error) {
	st := layerStateOf(l)
	o := &outLayer{}
	// Name, id, opacity, flags
	o.opacity = round8(l.Opacity())
	if l.ClipToBelow() {
		o.clip = 1
	}
	if !l.Visible() {
		o.flags |= 2
	}
	if st != nil {
		o.ranges = st.ranges
	}
	// Blend key
	switch g := l.(type) {
	case *layers.GroupLayer:
		if g.PassThrough() {
			o.blendKey = "pass"
		} else {
			o.blendKey = f.blendKeyFor(l, st)
		}
	default:
		o.blendKey = f.blendKeyFor(l, st)
	}
	var ovs []override
	name := l.Name()
	if st == nil || st.name != name {
		ovs = append(ovs, override{key: "luni", data: unicodeBlock(name)})
		o.pascal = pascalName(name)
	} else {
		o.pascal = st.pascal
	}
	if st == nil {
		ovs = append(ovs, override{key: "lyid", data: u32b(uint32(l.ID()))})
	}
	fill8 := round8(l.FillOpacity())
	if st == nil && fill8 != 255 || st != nil && round8(st.fill) != fill8 {
		ovs = append(ovs, override{key: "iOpa", data: []byte{fill8, 0, 0, 0}})
	}
	lk := l.Locks()
	if (st == nil && lk != layers.LayerLocks{}) || (st != nil && st.locks != lk) {
		v := uint32(0)
		if lk.TransparentPixels {
			v |= 1
		}
		if lk.Pixels {
			v |= 2
		}
		if lk.Position {
			v |= 4
		}
		if lk.All {
			v |= 0x80000000
		}
		ovs = append(ovs, override{key: "lspf", data: u32b(v)})
	}
	var rect image2
	var planes [4][]byte
	var cw, ch int
	switch v := l.(type) {
	case *layers.PixelLayer:
		off, sz := v.Offset(), v.Size()
		rect = image2{off.X, off.Y, off.X + sz.X, off.Y + sz.Y}
		cw, ch = sz.X, sz.Y
		if cw > 0 && ch > 0 {
			planes = rgbaPlanes(v.Pixels(), depth)
		}
	case *layers.FillLayer:
		rect = image2{0, 0, f.doc.Width(), f.doc.Height()}
		cw, ch = f.doc.Width(), f.doc.Height()
		planes = f.renderBrush(v.Brush(), depth)
		fb, err := f.fillBlocks(v, st)
		if err != nil {
			return nil, err
		}
		ovs = append(ovs, fb...)
	case *layers.AdjustmentLayer:
		ab, err := f.adjustOverrides(v, st)
		if err != nil {
			return nil, err
		}
		ovs = append(ovs, ab...)
	case *layers.GroupLayer:
		if sect != 0 {
			want := lsctData(sect, o.blendKey, false)
			keep := false
			if st != nil {
				for _, b := range st.blocks {
					if b.Key == "lsct" && len(b.Data) >= 12 && binary.BigEndian.Uint32(b.Data) == uint32(sect) && string(b.Data[8:12]) == o.blendKey {
						keep = true
					}
				}
			}
			if !keep {
				ovs = append(ovs, override{key: "lsct", data: want})
			}
		}
	}
	if sect == 3 {
		ovs = []override{{key: "luni", data: unicodeBlock("</Layer group>")}, {key: "lsct", data: u32b(3)}}
		o.pascal = []byte("</Layer group>")
		o.blendKey = "norm"
		o.opacity, o.clip, o.flags = 255, 0, 0
		o.ranges = nil
	} else {
		ovs = append(ovs, f.styleOverrides(l, st)...)
	}
	o.rect = [4]int32{int32(rect[1]), int32(rect[0]), int32(rect[3]), int32(rect[2])}
	var orig []Block
	if st != nil && sect != 3 {
		orig = st.blocks
	}
	o.blocks = mergeBlocks(orig, ovs)
	// Channels: transparency, colour, then the mask.
	ids := [4]int{-1, 0, 1, 2}
	src := [4]int{3, 0, 1, 2}
	for i, id := range ids {
		var data []byte
		if planes[src[i]] != nil {
			data = encodeChannel(cfg.comp, planes[src[i]], cw, ch, depth, large)
		} else {
			data = binary.BigEndian.AppendUint16(nil, 0)
		}
		o.chans = append(o.chans, outChan{id, data})
	}
	if m := l.Mask(); m != nil && sect != 3 {
		md, mch := f.maskOut(m, st, cfg, depth, large)
		o.mask = md
		o.chans = append(o.chans, outChan{-2, mch})
	}
	return o, nil
}

type image2 [4]int

func lsctData(sect int, blendKey string, divider bool) []byte {
	d := u32b(uint32(sect))
	if divider {
		return d
	}
	d = append(d, "8BIM"...)
	return append(d, blendKey...)
}

func (f *File) blendKeyFor(l layers.Layer, st *layerState) string {
	if st != nil && st.SourceBlendKey != "" && blendKeys[st.SourceBlendKey] == l.BlendMode() {
		return st.SourceBlendKey
	}
	if k, ok := blendKeyOf[l.BlendMode()]; ok {
		return k
	}
	return "norm"
}

// maskOut returns the mask record bytes and the mask channel.
func (f *File) maskOut(m *layers.LayerMask, st *layerState, cfg *flatConfig, depth int, large bool) ([]byte, []byte) {
	pm, off := m.Pixels(), m.Offset()
	w, h := pm.Rect.Dx(), pm.Rect.Dy()
	var d []byte
	be := binary.BigEndian
	d = be.AppendUint32(d, uint32(int32(off.Y)))
	d = be.AppendUint32(d, uint32(int32(off.X)))
	d = be.AppendUint32(d, uint32(int32(off.Y+h)))
	d = be.AppendUint32(d, uint32(int32(off.X+w)))
	d = append(d, m.OutsideValue())
	flags := uint8(0)
	if !m.Enabled() {
		flags |= 2
	}
	if st != nil && st.vectorMask {
		flags |= 8
	}
	den := round8(m.Density())
	var params []byte
	if den != 255 || m.Feather() != 0 {
		pf := uint8(0)
		if den != 255 {
			pf |= 1
		}
		if m.Feather() != 0 {
			pf |= 2
		}
		params = append(params, pf)
		if den != 255 {
			params = append(params, den)
		}
		if m.Feather() != 0 {
			params = be.AppendUint64(params, math.Float64bits(m.Feather()))
		}
		flags |= 16
	}
	d = append(d, flags)
	d = append(d, params...)
	for len(d) < 20 || len(d)%2 != 0 {
		d = append(d, 0)
	}
	var plane []byte
	if w > 0 && h > 0 {
		plane = make([]byte, w*h*depth/8)
		for y := 0; y < h; y++ {
			row := pm.Pix8[y*pm.Stride : y*pm.Stride+w]
			for x, v := range row {
				switch depth {
				case 8:
					plane[y*w+x] = v
				case 16:
					be.PutUint16(plane[(y*w+x)*2:], uint16(v)*257)
				default:
					be.PutUint32(plane[(y*w+x)*4:], math.Float32bits(float32(v)/255))
				}
			}
		}
	}
	return d, encodeChannel(cfg.comp, plane, w, h, depth, large)
}

// renderBrush draws a brush over the document into planes.
func (f *File) renderBrush(b oneimage.Brush, depth int) [4][]byte {
	w, h := f.doc.Width(), f.doc.Height()
	pm := oneimage.NewPixmap(image16rect(w, h), f.doc.PixelFormat())
	row := make([]float32, w*4)
	for y := 0; y < h; y++ {
		b.FillRow(0, y, row)
		switch depth {
		case 8:
			d := pm.Row8(y)
			for i, v := range row {
				d[i] = uint8(clamp01(v)*255 + 0.5)
			}
		case 16:
			d := pm.Row16(y)
			for i, v := range row {
				d[i] = uint16(clamp01(v)*65535 + 0.5)
			}
		default:
			copy(pm.RowF(y), row)
		}
	}
	return rgbaPlanes(pm, depth)
}

// ---- assembling the file

func (f *File) build(cfg *flatConfig) ([]byte, error) {
	w, h := f.doc.Width(), f.doc.Height()
	large := w > 30000 || h > 30000
	if cfg.large != nil {
		if !*cfg.large && large {
			return nil, unsupportedErr("a PSD wider or taller than 30,000 pixels (use a PSB)")
		}
		large = *cfg.large
	}
	if large && (w > 300000 || h > 300000) {
		return nil, unsupportedErr("a PSB wider or taller than 300,000 pixels")
	}
	depth := f.docDepth()
	snap := f.doc
	_ = snap
	// Layer records, bottom to top, groups as divider ... group record.
	var recs []*outLayer
	type frame struct {
		g *layers.GroupLayer
		i int
	}
	stack := []frame{{f.doc.Root(), 0}}
	for len(stack) > 0 {
		if cfg.ctx != nil {
			if err := cfg.ctx.Err(); err != nil {
				return nil, err
			}
		}
		top := &stack[len(stack)-1]
		kids := top.g.Layers()
		if top.i >= len(kids) {
			stack = stack[:len(stack)-1]
			if len(stack) > 0 { // close the group whose children just ended
				g := top.g
				sect := 1
				if st := layerStateOf(g); st != nil && !st.GroupOpen {
					sect = 2
				}
				o, err := f.layerOut(g, cfg, depth, large, sect)
				if err != nil {
					return nil, err
				}
				o.rect = [4]int32{}
				recs = append(recs, o)
			}
			continue
		}
		l := kids[top.i]
		top.i++
		if g, ok := l.(*layers.GroupLayer); ok {
			d, err := f.layerOut(g, cfg, depth, large, 3)
			if err != nil {
				return nil, err
			}
			d.rect = [4]int32{}
			recs = append(recs, d)
			stack = append(stack, frame{g, 0})
			continue
		}
		o, err := f.layerOut(l, cfg, depth, large, 0)
		if err != nil {
			return nil, err
		}
		recs = append(recs, o)
	}
	if f.pending != nil {
		err := f.pending
		f.pending = nil
		return nil, err
	}
	merged, hasAlpha, err := f.mergedPlanes(depth)
	if err != nil {
		return nil, err
	}
	flatOpaque := cfg.flat && !hasAlpha
	if cfg.flat && !flatOpaque {
		hasAlpha = true
	}
	if flatOpaque {
		recs = nil
	}
	be := binary.BigEndian
	length := func(b []byte, n int64) []byte {
		if large {
			return be.AppendUint64(b, uint64(n))
		}
		return be.AppendUint32(b, uint32(n))
	}
	// header
	var out []byte
	out = append(out, "8BPS"...)
	ver := uint16(1)
	if large {
		ver = 2
	}
	out = be.AppendUint16(out, ver)
	out = append(out, 0, 0, 0, 0, 0, 0)
	chs := 3
	if hasAlpha {
		chs = 4
	}
	out = be.AppendUint16(out, uint16(chs))
	out = be.AppendUint32(out, uint32(h))
	out = be.AppendUint32(out, uint32(w))
	out = be.AppendUint16(out, uint16(depth))
	out = be.AppendUint16(out, uint16(ModeRGB))
	out = be.AppendUint32(out, 0) // colour mode data
	// image resources
	res := f.resourceBytes()
	out = be.AppendUint32(out, uint32(len(res)))
	out = append(out, res...)
	// layer and mask info
	var info []byte
	if len(recs) > 0 {
		cnt := len(recs)
		if hasAlpha {
			cnt = -cnt
		}
		info = be.AppendUint16(info, uint16(int16(cnt)))
		var chdata []byte
		for _, r := range recs {
			for _, v := range r.rect {
				info = be.AppendUint32(info, uint32(v))
			}
			info = be.AppendUint16(info, uint16(len(r.chans)))
			for _, c := range r.chans {
				info = be.AppendUint16(info, uint16(int16(c.id)))
				if !large && int64(len(c.data)) > math.MaxUint32 {
					return nil, unsupportedErr("a channel over 4 GiB in a PSD (use a PSB)")
				}
				info = length(info, int64(len(c.data)))
				chdata = append(chdata, c.data...)
			}
			info = append(info, "8BIM"...)
			info = append(info, r.blendKey...)
			info = append(info, r.opacity, r.clip, r.flags, 0)
			var extra []byte
			extra = be.AppendUint32(extra, uint32(len(r.mask)))
			extra = append(extra, r.mask...)
			extra = be.AppendUint32(extra, uint32(len(r.ranges)))
			extra = append(extra, r.ranges...)
			nm := append([]byte{byte(len(r.pascal))}, r.pascal...)
			for len(nm)%4 != 0 {
				nm = append(nm, 0)
			}
			extra = append(extra, nm...)
			extra = append(extra, f.blocksBytes(r.blocks, large, 4)...)
			info = be.AppendUint32(info, uint32(len(extra)))
			info = append(info, extra...)
		}
		info = append(info, chdata...)
		if len(info)%2 != 0 {
			info = append(info, 0)
		}
	}
	var lm []byte
	inBlock := depth != 8
	docBlocks := make([]Block, 0, len(f.docBlocks)+1)
	if inBlock && len(info) > 0 {
		key := "Lr16"
		if depth == 32 {
			key = "Lr32"
		}
		docBlocks = append(docBlocks, Block{Key: key, Data: info, Large: large, pad: 4})
	}
	for _, b := range f.docBlocks {
		if b.Key == "Lr16" || b.Key == "Lr32" || b.Key == "Layr" {
			continue
		}
		docBlocks = append(docBlocks, b)
	}
	if len(f.newOrder) > 0 {
		docBlocks = append(docBlocks, Block{Key: "Patt", Data: patternBlock(f.newOrder, f.newPatterns), pad: 4})
		f.newPatterns, f.newOrder = nil, nil
	}
	if inBlock {
		lm = length(lm, 0)
	} else {
		lm = length(lm, int64(len(info)))
		lm = append(lm, info...)
	}
	lm = be.AppendUint32(lm, uint32(len(f.globalMask)))
	lm = append(lm, f.globalMask...)
	lm = append(lm, f.blocksBytes(docBlocks, large, 0)...)
	lm = append(lm, f.docTail...)
	out = length(out, int64(len(lm)))
	out = append(out, lm...)
	// image data
	out = append(out, mergedSection(merged, cfg.comp, w, h, depth, large)...)
	return out, nil
}

// blocksBytes writes tagged blocks; defPad is the padding for blocks that
// carry none of their own.
func (f *File) blocksBytes(bs []Block, large bool, defPad int) []byte {
	var out []byte
	for _, b := range bs {
		sig := b.sig
		if sig == "" {
			sig = "8BIM"
		}
		out = append(out, sig...)
		out = append(out, b.Key...)
		if sig == "8B64" || (large && largeKeys[b.Key]) {
			out = binary.BigEndian.AppendUint64(out, uint64(len(b.Data)))
		} else {
			out = binary.BigEndian.AppendUint32(out, uint32(len(b.Data)))
		}
		out = append(out, b.Data...)
		pad := b.pad
		if b.sig == "" {
			pad = defPad
		}
		if pad > 1 {
			out = append(out, make([]byte, padCount(len(b.Data), pad))...)
		}
	}
	return out
}

func padCount(n, pad int) int { return (pad - n%pad) % pad }

func (f *File) resourceBytes() []byte {
	var out []byte
	be := binary.BigEndian
	res := f.resources
	has := func(id int) bool {
		for _, r := range res {
			if r.ID == id {
				return true
			}
		}
		return false
	}
	if !has(1005) {
		// 72 dpi, in inches, both directions.
		d := be.AppendUint32(nil, 72<<16)
		d = be.AppendUint16(d, 1)
		d = be.AppendUint16(d, 1)
		d = be.AppendUint32(d, 72<<16)
		d = be.AppendUint16(d, 1)
		d = be.AppendUint16(d, 1)
		res = append([]Resource{{ID: 1005, Data: d}}, res...)
	}
	if !has(1039) {
		icc := f.profile
		if icc == nil {
			icc = oneimage.SRGBCompact().Bytes()
		}
		res = append(res, Resource{ID: 1039, Data: icc})
	}
	for _, r := range res {
		sig := r.sig
		if sig == "" {
			sig = "8BIM"
		}
		out = append(out, sig...)
		out = be.AppendUint16(out, uint16(r.ID))
		name := []byte{}
		for _, c := range r.Name {
			name = append(name, byte(c))
		}
		out = append(out, byte(len(name)))
		out = append(out, name...)
		if (len(name)+1)%2 != 0 {
			out = append(out, 0)
		}
		out = be.AppendUint32(out, uint32(len(r.Data)))
		out = append(out, r.Data...)
		if len(r.Data)%2 != 0 {
			out = append(out, 0)
		}
	}
	return append(out, f.resTail...)
}

// mergedPlanes renders the document and splits it into planes, with the
// transparency blended onto white as Photoshop stores it.
func (f *File) mergedPlanes(depth int) ([][]byte, bool, error) {
	img, err := f.doc.Render()
	if err != nil {
		return nil, false, err
	}
	pm := oneimage.FromImage(img.Frames[0].Image)
	hasAlpha := f.doc.Background().A != 255
	pl := rgbaPlanes(pm, depth)
	if !hasAlpha {
		hasAlpha = false
		for _, v := range alphaCheck(pl[3], depth) {
			if v {
				hasAlpha = true
			}
		}
	}
	if !hasAlpha {
		return pl[:3], false, nil
	}
	w, h := pm.Rect.Dx(), pm.Rect.Dy()
	blendWhite(pl, w*h, depth)
	return pl[:4], true, nil
}

// alphaCheck reports in one element whether any alpha is below full.
func alphaCheck(a []byte, depth int) []bool {
	switch depth {
	case 8:
		for _, v := range a {
			if v != 255 {
				return []bool{true}
			}
		}
	case 16:
		for i := 0; i+1 < len(a); i += 2 {
			if a[i] != 255 || a[i+1] != 255 {
				return []bool{true}
			}
		}
	default:
		for i := 0; i+3 < len(a); i += 4 {
			if f32at(a, i/4) < 1 {
				return []bool{true}
			}
		}
	}
	return []bool{false}
}

// blendWhite replaces colours by colour*a + white*(1-a).
func blendWhite(pl [4][]byte, n, depth int) {
	for i := 0; i < n; i++ {
		switch depth {
		case 8:
			a := int(pl[3][i])
			for c := 0; c < 3; c++ {
				pl[c][i] = uint8((int(pl[c][i])*a + 255*(255-a) + 127) / 255)
			}
		case 16:
			a := uint32(binary.BigEndian.Uint16(pl[3][i*2:]))
			for c := 0; c < 3; c++ {
				v := uint32(binary.BigEndian.Uint16(pl[c][i*2:]))
				binary.BigEndian.PutUint16(pl[c][i*2:], uint16((v*a+65535*(65535-a)+32767)/65535))
			}
		default:
			a := f32at(pl[3], i)
			for c := 0; c < 3; c++ {
				binary.BigEndian.PutUint32(pl[c][i*4:], math.Float32bits(f32at(pl[c], i)*a+(1-a)))
			}
		}
	}
}

// mergedSection encodes the image data section: one compression code, then
// every channel.
func mergedSection(planes [][]byte, comp Compression, w, h, depth int, large bool) []byte {
	be := binary.BigEndian
	out := be.AppendUint16(nil, comp.code())
	rb := rowBytes(w, depth)
	comp = comp.resolved()
	switch comp {
	case RLE:
		var rows []byte
		for _, p := range planes {
			for y := 0; y < h; y++ {
				before := len(rows)
				rows = packBitsRow(rows, p[y*rb:(y+1)*rb])
				if large {
					out = be.AppendUint32(out, uint32(len(rows)-before))
				} else {
					out = be.AppendUint16(out, uint16(len(rows)-before))
				}
			}
		}
		return append(out, rows...)
	case ZIP, ZIPPrediction:
		var all []byte
		for _, p := range planes {
			if comp == ZIPPrediction {
				p = predict(p, w, h, depth)
			}
			all = append(all, p...)
		}
		return append(out, zlibBytes(all)...)
	}
	for _, p := range planes {
		out = append(out, p...)
	}
	return out
}

// adjustOverrides replaces the adjustment blocks when the operation is not
// the one read from the file.
func (f *File) adjustOverrides(l *layers.AdjustmentLayer, st *layerState) ([]override, error) {
	op := l.Operation()
	if st != nil && st.adjOp != nil && sameOp(st.adjOp, op) {
		return nil, nil
	}
	var ovs []override
	for _, k := range append(append([]string{"CgEd"}, adjustKeys...), otherAdjustKeys...) {
		ovs = append(ovs, override{key: k, drop: true})
	}
	blocks, ok := adjustBlocks(op)
	if !ok {
		return nil, fmt.Errorf("%w: the %s adjustment has no Photoshop equivalent", oneimage.ErrOperation, op.Name())
	}
	for _, b := range blocks {
		for i := range ovs {
			if ovs[i].key == b.Key {
				ovs = append(ovs[:i], ovs[i+1:]...)
				break
			}
		}
		ovs = append(ovs, override{key: b.Key, data: b.Data})
	}
	return ovs, nil
}

func sameOp(a, b oneimage.Op) bool {
	return a.Name() == b.Name() && reflect.DeepEqual(a.Params(), b.Params())
}
