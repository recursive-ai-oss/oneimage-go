package text

import (
	"image/color"
	"math"

	"recursiveai.org/go/oneimage"
)

// Outline lays out text and returns the glyph outlines (and the decorations
// that are filled rectangles) as one path in pixels, y down, ready to fill,
// stroke, transform or clip with. Colour glyphs come out as their plain
// outlines. Hinting applies when asked for.
func Outline(text string, o *Options) (oneimage.Path, error) {
	l, err := newLayout(text, o)
	if err != nil {
		return oneimage.Path{}, err
	}
	parts, err := l.buildParts(true, false)
	if err != nil {
		return oneimage.Path{}, err
	}
	var all gpath
	for i := range parts {
		all.append(&parts[i].plain)
	}
	return all.toPath()
}

// Draw draws text onto dst. Glyph outlines are filled with brush (nil fills
// nothing) and then outlined with pen (nil outlines nothing), so the outline
// lies over the fill. A run's own Brush and Pen replace them for its glyphs.
// The draw options (opacity, blend, composition, anti-aliasing, linear light)
// apply to every fill and stroke. COLR colour glyphs are painted with their
// own colours unless Options.ColorFonts says otherwise; their foreground
// layers take the brush. o is read during the call and not kept; a nil o or
// one without a Font is an error wrapping [oneimage.ErrOperation].
func Draw(dst *oneimage.Pixmap, text string, o *Options, brush oneimage.Brush, pen *oneimage.Pen, opts ...oneimage.DrawOption) error {
	l, err := newLayout(text, o)
	if err != nil {
		return err
	}
	parts, err := l.buildParts(true, o.ColorFonts == ColorFontsCOLR)
	if err != nil {
		return err
	}
	return l.paint(dst, parts, brush, pen, opts)
}

// DrawImage is Draw on a copy of img: images are immutable, so it returns the
// edited image.
func DrawImage(img *oneimage.Image, text string, o *Options, brush oneimage.Brush, pen *oneimage.Pen, opts ...oneimage.DrawOption) (*oneimage.Image, error) {
	return img.Edit(func(p *oneimage.Pixmap) error { return Draw(p, text, o, brush, pen, opts...) })
}

// ParseFont reads one font file (TrueType, OpenType with CFF outlines, WOFF or
// WOFF2; face 0 of a collection) and returns it at sizePt points, without a
// [FontCollection]. It is for programs that use one font; errors are those of
// [FontCollection.Add] and [FontFamily.Font]. The data is used in place and
// must not change afterwards.
func ParseFont(data []byte, sizePt float64) (*Font, error) {
	fam, err := NewFontCollection().Add(data)
	if err != nil {
		return nil, err
	}
	return fam.Font(sizePt, StyleRegular)
}

// DrawString draws s onto dst in f with its colour c, the top-left corner of
// the text block at (x, y) in pixels, on one line unless s holds newlines. It
// is [Draw] with default [Options] (72 dpi, left-aligned, left to right,
// no wrapping) and a solid brush; use Draw for anything more. c is converted
// to straight 8-bit RGBA.
func DrawString(dst *oneimage.Pixmap, s string, f *Font, x, y float64, c color.Color) error {
	return Draw(dst, s, &Options{Font: f, Origin: oneimage.Vec2{X: x, Y: y}}, oneimage.SolidBrush(color.NRGBAModel.Convert(c).(color.NRGBA)), nil)
}

// DrawStringImage is [DrawString] on a copy of img, returning the edited
// image; see [DrawImage].
func DrawStringImage(img *oneimage.Image, s string, f *Font, x, y float64, c color.Color) (*oneimage.Image, error) {
	return img.Edit(func(p *oneimage.Pixmap) error { return DrawString(p, s, f, x, y, c) })
}

func (l *layout) paint(dst *oneimage.Pixmap, parts []part, brush oneimage.Brush, pen *oneimage.Pen, opts []oneimage.DrawOption) error {
	type layerKey struct {
		index int
		rgba  [4]float32
		fg    bool
	}
	fill := func(b oneimage.Brush, g *gpath) error {
		if b == nil || g.empty() {
			return nil
		}
		p, err := g.toPath()
		if err != nil {
			return err
		}
		return dst.FillPath(b, p, opts...)
	}
	for i := range parts {
		p := &parts[i]
		b, pn := brush, pen
		if p.run >= 0 {
			// A run's brush and pen each replace the call's own only when set.
			r := &l.o.Runs[p.run]
			if r.Brush != nil {
				b = r.Brush
			}
			if r.Pen != nil {
				pn = r.Pen
			}
		}
		if err := fill(b, &p.plain); err != nil {
			return err
		}
		// Colour layers by index; layers of one index and colour are one fill.
		maxIdx := -1
		for _, ly := range p.layers {
			maxIdx = max(maxIdx, ly.index)
		}
		var fgPaths gpath
		for idx := 0; idx <= maxIdx; idx++ {
			merged := map[layerKey]*gpath{}
			var order []layerKey
			for li := range p.layers {
				ly := &p.layers[li]
				if ly.index != idx || ly.group != nil {
					continue
				}
				k := layerKey{idx, ly.rgba, ly.foreground}
				if merged[k] == nil {
					merged[k] = &gpath{}
					order = append(order, k)
				}
				merged[k].append(&ly.path)
			}
			for _, k := range order {
				if k.fg {
					fgPaths.append(merged[k])
					if err := fill(b, merged[k]); err != nil {
						return err
					}
					continue
				}
				if err := fill(oneimage.SolidBrush(nrgba(k.rgba)), merged[k]); err != nil {
					return err
				}
			}
		}
		for li := range p.layers {
			if g := p.layers[li].group; g != nil {
				if err := l.paintGroup(dst, g, b, opts); err != nil {
					return err
				}
			}
		}
		if pn != nil {
			for _, g := range []*gpath{&p.plain, &fgPaths} {
				if g.empty() {
					continue
				}
				pa, err := g.toPath()
				if err != nil {
					return err
				}
				if err := dst.StrokePath(*pn, pa, opts...); err != nil {
					return err
				}
			}
		}
		for _, s := range p.strokes {
			pa, err := s.path.toPath()
			if err != nil {
				return err
			}
			if err := dst.StrokePath(*s.pen, pa, opts...); err != nil {
				return err
			}
		}
	}
	return nil
}

func nrgba(c [4]float32) color.NRGBA {
	q := func(v float32) uint8 { return uint8(math.Round(float64(min(max(v, 0), 1)) * 255)) }
	return color.NRGBA{q(c[0]), q(c[1]), q(c[2]), q(c[3])}
}
