package oneimage

import (
	"container/list"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneimage/internal/icc"
)

func iccIsUnsupportedLUT(err error) bool { return errors.Is(err, icc.ErrUnsupportedLUT) }

// ColorOption adjusts a colour conversion. The defaults are relative
// colorimetric intent with black point compensation, as an editing
// application's "convert to profile" does.
type ColorOption interface{ applyColor(*colorConfig) }

type colorConfig struct {
	intent RenderingIntent
	bpc    bool
	par    int
}

// WithIntent selects the rendering intent (default [RelativeColorimetric]).
func WithIntent(i RenderingIntent) ColorOption {
	return colorOptFunc(func(c *colorConfig) { c.intent = i })
}

// WithBlackPointCompensation turns black point compensation on or off
// (default on). It has no effect for [AbsoluteColorimetric].
func WithBlackPointCompensation(on bool) ColorOption {
	return colorOptFunc(func(c *colorConfig) { c.bpc = on })
}

func newColorConfig(opts []ColorOption) colorConfig {
	c := colorConfig{intent: RelativeColorimetric, bpc: true}
	for _, o := range opts {
		o.applyColor(&c)
	}
	return c
}

// ColorTransform converts pixels from one profile's colour space to
// another's. Build it once with [NewColorTransform] and reuse it; it is safe
// for concurrent use. It is the low-level entry point of colour management:
// codecs that hold CMYK data (JPEG, TIFF, PSD) use it directly.
type ColorTransform struct {
	t        *icc.Transform
	src, dst *Profile
	par      int
}

// NewColorTransform returns the conversion from src to dst for the given
// options. Transforms are cached by profile contents, intent and black point
// setting in a byte-bounded cache (see [SetColorCacheBudget]), so building the
// same transform again is cheap. A destination profile with no table for the
// requested direction (a CMYK profile with only A2B tags, say) fails with an
// error matching [ErrUnsupported].
func NewColorTransform(src, dst *Profile, opts ...ColorOption) (*ColorTransform, error) {
	if src == nil || dst == nil {
		return nil, fmt.Errorf("%w: nil profile", ErrOperation)
	}
	c := newColorConfig(opts)
	t, err := cachedTransform(src, dst, c)
	if err != nil {
		return nil, err
	}
	return &ColorTransform{t: t, src: src, dst: dst, par: c.par}, nil
}

// Source returns the profile the transform converts from.
func (t *ColorTransform) Source() *Profile { return t.src }

// Destination returns the profile the transform converts to.
func (t *ColorTransform) Destination() *Profile { return t.dst }

// ---- transform cache -----------------------------------------------------

type cacheKey struct {
	src, dst [32]byte
	intent   RenderingIntent
	bpc      bool
}

type cacheEntry struct {
	key  cacheKey
	t    *icc.Transform
	cost int64
}

type colorCache struct {
	sync.Mutex
	budget int64
	used   int64
	lru    *list.List // front = most recent
	m      map[cacheKey]*list.Element
}

var transformCache = colorCache{budget: 32 << 20, lru: list.New(), m: map[cacheKey]*list.Element{}}

// SetColorCacheBudget sets the byte budget of the transform cache (default
// 32 MiB). Each entry is charged the size of both profiles plus 64 KiB for
// its curves; a transform larger than the budget is used but not kept. A
// budget of zero or less disables caching.
func SetColorCacheBudget(bytes int64) {
	c := &transformCache
	c.Lock()
	defer c.Unlock()
	c.budget = bytes
	c.evict()
}

func (c *colorCache) evict() {
	for c.used > c.budget && c.lru.Len() > 0 {
		e := c.lru.Back()
		ce := e.Value.(*cacheEntry)
		c.lru.Remove(e)
		delete(c.m, ce.key)
		c.used -= ce.cost
	}
}

func (p *Profile) hash() [32]byte {
	p.hashOnce.Do(func() { p.sum = sha256.Sum256(p.bytes) })
	return p.sum
}

func cachedTransform(src, dst *Profile, c colorConfig) (*icc.Transform, error) {
	key := cacheKey{src: src.hash(), dst: dst.hash(), intent: c.intent, bpc: c.bpc}
	tc := &transformCache
	tc.Lock()
	if e, ok := tc.m[key]; ok {
		tc.lru.MoveToFront(e)
		t := e.Value.(*cacheEntry).t
		tc.Unlock()
		// The cached transform was built from byte-identical profiles; rebuild
		// bindings are unnecessary because profiles are immutable.
		return t, nil
	}
	tc.Unlock()
	t, err := icc.NewTransform(src.p, dst.p, c.intent.icc(), c.bpc)
	if err != nil {
		if errors.Is(err, icc.ErrNoTable) {
			return nil, &UnsupportedError{Format: "icc", Feature: "conversion: a profile has no table for this direction"}
		}
		return nil, err
	}
	cost := int64(len(src.bytes)) + int64(len(dst.bytes)) + 64<<10
	tc.Lock()
	defer tc.Unlock()
	if tc.budget <= 0 || cost > tc.budget {
		return t, nil
	}
	if _, ok := tc.m[key]; !ok {
		tc.m[key] = tc.lru.PushFront(&cacheEntry{key: key, t: t, cost: cost})
		tc.used += cost
		tc.evict()
	}
	return t, nil
}

// ---- pixel conversion ------------------------------------------------------

// ConvertColor converts p from the colour space of src to that of dst. A nil
// src means the default profile of p's colour model ([DefaultProfile]). The
// result has dst's colour model (gray, RGB, CMYK or Lab), p's sample type
// (Lab always Float32) and p's alpha mode; the alpha channel is carried
// through untouched and premultiplied colour is unpremultiplied around the
// conversion. p's colour model must match src's. [Image.ConvertColor] takes
// the same arguments for every frame of an image, and [NewColorTransform]
// resolves the profiles once for many pixmaps.
func (p *Pixmap) ConvertColor(src, dst *Profile, opts ...ColorOption) (*Pixmap, error) {
	if src == nil {
		src = DefaultProfile(p.Format.Model)
	}
	t, err := NewColorTransform(src, dst, opts...)
	if err != nil {
		return nil, err
	}
	return t.Convert(p)
}

// Convert converts p, whose colour model must be that of the transform's
// source profile.
func (t *ColorTransform) Convert(p *Pixmap) (*Pixmap, error) {
	return t.convertCtx(context.Background(), p)
}

// convertCtx is Convert that stops between blocks of rows once ctx (nil for
// none) is cancelled and then returns ctx.Err().
func (t *ColorTransform) convertCtx(ctx context.Context, p *Pixmap) (*Pixmap, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil pixmap", ErrOperation)
	}
	if p.Format.Model != t.src.Model() {
		return nil, fmt.Errorf("%w: %s pixels do not match a %s profile", ErrOperation, p.Format.Model, t.src.Model())
	}
	of := p.Format
	of.Model = t.dst.Model()
	if of.Model == Lab {
		of.Sample = Float32
	}
	if !of.Valid() {
		return nil, &UnsupportedError{Feature: "pixel format " + of.String()}
	}
	q := NewPixmap(p.Rect, of)
	t.convertInto(ctx, p, q)
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return q, nil
}

func (t *ColorTransform) convertInto(ctx context.Context, p, q *Pixmap) {
	sf, df := p.Format, q.Format
	sc, dc := sf.Channels(), df.Channels()
	nin, nout := sf.Model.colorChannels(), df.Model.colorChannels()
	w, h := p.Rect.Dx(), p.Rect.Dy()
	hasA := sf.HasAlpha()
	direct := sf.Alpha != AlphaPremultiplied && sf.Sample == df.Sample && sf.Sample != Float16 && df.Model != Lab && sf.Model != Lab
	if direct || (sf.Sample == Float32 && sf.Alpha != AlphaPremultiplied) {
		grid := t.t.UseGrid(w * h)
		colorParallelRows(ctx, t.par, h, w*h, func(y0, y1 int) {
			for y := y0; y < y1; y++ {
				so, do := y*p.Stride, y*q.Stride
				switch sf.Sample {
				case Uint8:
					if grid {
						t.t.Row8Fast(q.Pix8[do:], dc, p.Pix8[so:], sc, w)
					} else {
						t.t.Row8(q.Pix8[do:], dc, p.Pix8[so:], sc, w)
					}
					if hasA {
						for x := 0; x < w; x++ {
							q.Pix8[do+x*dc+nout] = p.Pix8[so+x*sc+nin]
						}
					}
				case Uint16:
					if grid {
						t.t.Row16Fast(q.Pix16[do:], dc, p.Pix16[so:], sc, w)
					} else {
						t.t.Row16(q.Pix16[do:], dc, p.Pix16[so:], sc, w)
					}
					if hasA {
						for x := 0; x < w; x++ {
							q.Pix16[do+x*dc+nout] = p.Pix16[so+x*sc+nin]
						}
					}
				default:
					t.t.RowF32(q.PixF[do:], dc, p.PixF[so:], sc, w)
					if hasA {
						for x := 0; x < w; x++ {
							q.PixF[do+x*dc+nout] = p.PixF[so+x*sc+nin]
						}
					}
				}
			}
		})
		return
	}
	// General path: through float32 rows of straight colour.
	src := make([]float32, w*nin)
	dst := make([]float32, w*nout)
	alpha := make([]float32, w)
	for y := 0; y < h; y++ {
		so, do := y*p.Stride, y*q.Stride
		for x := 0; x < w; x++ {
			base := so + x*sc
			for c := 0; c < nin; c++ {
				src[x*nin+c] = p.colorReadSample(base+c, c)
			}
			if hasA {
				a := p.readF(base + nin)
				alpha[x] = a
				if sf.Alpha == AlphaPremultiplied {
					for c := 0; c < nin; c++ {
						if a > 0 {
							src[x*nin+c] /= a
						} else {
							src[x*nin+c] = 0
						}
					}
				}
			}
		}
		t.t.RowF32(dst, nout, src, nin, w)
		for x := 0; x < w; x++ {
			base := do + x*dc
			for c := 0; c < nout; c++ {
				v := dst[x*nout+c]
				if hasA && df.Alpha == AlphaPremultiplied {
					v *= alpha[x]
				}
				q.colorWriteSample(base+c, c, v)
			}
			if hasA {
				q.writeF(base+nout, alpha[x])
			}
		}
	}
}

// colorReadSample reads colour sample c of the pixmap at offset o as a float: 0..1
// for gray, RGB and CMYK, natural units (L 0..100, a and b) for Lab. Integer
// Lab samples use the ICC v4 encoding: L = v/max*100, a and b = v/max*255-128.
func (p *Pixmap) colorReadSample(o, c int) float32 {
	v := p.readF(o)
	if p.Format.Model == Lab && p.Format.Sample != Float32 {
		if c == 0 {
			return v * 100
		}
		return v*255 - 128
	}
	return v
}

func (p *Pixmap) colorWriteSample(o, c int, v float32) {
	if p.Format.Model == Lab && p.Format.Sample != Float32 {
		if c == 0 {
			v /= 100
		} else {
			v = (v + 128) / 255
		}
	}
	p.writeF(o, v)
}

// ---- images ----------------------------------------------------------------

// Profile returns the profile embedded in the image (Metadata.ICC). When there
// is none, or its bytes are not a usable profile, it returns the default
// profile of the first frame's colour model and false.
func (m *Image) Profile() (*Profile, bool) {
	if len(m.Metadata.ICC) > 0 {
		if p, err := ParseProfile(m.Metadata.ICC); err == nil {
			return p, true
		}
	}
	model := RGB
	if len(m.Frames) > 0 {
		if pm := FromImage(m.Frames[0].Image); pm != nil {
			model = pm.Format.Model
		}
	}
	return DefaultProfile(model), false
}

// AssignProfile returns a copy of the image whose embedded profile is p,
// without changing any pixel value. Pass nil to remove the profile.
func (m *Image) AssignProfile(p *Profile) *Image {
	c := *m
	c.Frames = append([]Frame(nil), m.Frames...)
	if p == nil {
		c.Metadata.ICC = nil
	} else {
		c.Metadata.ICC = p.Bytes()
	}
	return &c
}

// ConvertColor converts every frame from the colour space of src to that of
// dst and embeds dst in the result: the same arguments as [Pixmap.ConvertColor].
// A nil src means the image's own profile (its embedded one, else the default
// of the colour model); a src of another colour model than a frame's is
// replaced by that model's default. See [Pixmap.ConvertColor] for what
// changes. [NewColorTransform] and [ColorTransform.Convert] are the same
// conversion with the profiles resolved once, for many images.
func (m *Image) ConvertColor(src, dst *Profile, opts ...ColorOption) (*Image, error) {
	if src == nil {
		src, _ = m.Profile()
	}
	c := *m
	c.ctx = nil // the result does not carry the call's context
	c.Frames = make([]Frame, len(m.Frames))
	var t *ColorTransform
	for i, f := range m.Frames {
		pm := FromImage(f.Image)
		if pm == nil {
			return nil, fmt.Errorf("%w: frame %d has no pixels", ErrOperation, i)
		}
		if t == nil || t.src.Model() != pm.Format.Model {
			s := src
			if s.Model() != pm.Format.Model {
				s = DefaultProfile(pm.Format.Model)
			}
			var err error
			if t, err = NewColorTransform(s, dst, opts...); err != nil {
				return nil, err
			}
		}
		q, err := t.convertCtx(m.ctx, pm)
		if err != nil {
			return nil, err
		}
		c.Frames[i] = Frame{Image: image.Image(q), Delay: f.Delay}
	}
	c.Metadata.ICC = dst.Bytes()
	return &c, nil
}

// ConvertColorContext is [Image.ConvertColor] that stops when ctx is
// cancelled, between blocks of rows and between frames, returning ctx.Err().
func (m *Image) ConvertColorContext(ctx context.Context, src, dst *Profile, opts ...ColorOption) (*Image, error) {
	cp := *m
	cp.ctx = ctxOrNil(ctx)
	return cp.ConvertColor(src, dst, opts...)
}

// ToSRGB converts the image to sRGB (relative colorimetric, black point
// compensation on) and embeds the compact sRGB profile. It is the happy path
// for getting predictable colours out of any input.
func ToSRGB(m *Image) (*Image, error) {
	r, err := m.ConvertColor(nil, SRGB())
	if err != nil {
		return nil, err
	}
	r.Metadata.ICC = SRGBCompact().Bytes()
	return r, nil
}

// ConvertPixels converts every frame to pixel format f (see [Pixmap.Convert]
// for the rules). The embedded profile is kept when the colour model stays the
// same and dropped when it changes, since it would describe other data.
func (m *Image) ConvertPixels(f PixelFormat) (*Image, error) {
	c := *m
	c.Frames = make([]Frame, len(m.Frames))
	for i, fr := range m.Frames {
		pm := FromImage(fr.Image)
		if pm == nil {
			return nil, fmt.Errorf("%w: frame %d has no pixels", ErrOperation, i)
		}
		q, err := pm.Convert(f)
		if err != nil {
			return nil, err
		}
		c.Frames[i] = Frame{Image: image.Image(q), Delay: fr.Delay}
		if i == 0 && len(m.Metadata.ICC) > 0 && pm.Format.Model != f.Model {
			c.Metadata.ICC = nil
		}
	}
	return &c, nil
}

// colorParallelRows runs fn over the row range [0, h) split into bands on several
// goroutines when the image has at least 65,536 pixels. Rows are independent,
// so the result never depends on how the work was split.
func colorParallelRows(ctx context.Context, par, h, pixels int, fn func(y0, y1 int)) {
	if ctx != nil && ctx.Done() != nil {
		// Cut each range into blocks and look at the context between them.
		whole := fn
		fn = func(y0, y1 int) {
			for y := y0; y < y1; y += 32 {
				if ctx.Err() != nil {
					return
				}
				whole(y, min(y+32, y1))
			}
		}
	}
	workers := workersFor(par)
	if pixels < 1<<16 || workers < 2 || h < 2 {
		fn(0, h)
		return
	}
	// Workers take small bands of rows from a shared counter, so a slow core
	// or a busy machine delays one band, not a whole share of the image.
	band := max(1, (1<<15)/max(1, pixels/h))
	if bands := (h + band - 1) / band; workers > bands {
		workers = bands
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				y0 := int(next.Add(int64(band))) - band
				if y0 >= h {
					return
				}
				fn(y0, min(y0+band, h))
			}
		}()
	}
	wg.Wait()
}
