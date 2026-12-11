package svg

import (
	"context"
	"image"
	"math"
	"strings"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
)

// mask-image on SVG elements (CSS Masking 1 section 7): a list of mask layers
// drawn from gradients, data: pictures or references to mask elements, each
// with its own mask-mode, mask-composite, mask-size, mask-position,
// mask-repeat, mask-origin and mask-clip. For an element without a CSS layout
// box the boxes are the SVG ones: border-box and margin-box mean the stroke
// bounding box, padding-box and content-box the fill bounding box, and
// view-box the nearest viewport (Masking 1 section 7.4 and 5.1).

// maskLayerSpec is the text of one layer's longhands.
type maskLayerSpec struct {
	image, mode, composite, size, position, repeat, origin, clip string
}

// maskLayerSpecs reads the mask longhands of n. It returns nil when there is
// no mask-image or it is none, and ok false for an invalid declaration, which
// masks nothing.
func maskLayerSpecs(n *node) []maskLayerSpec {
	v, ok := n.get("mask-image")
	if !ok {
		return nil
	}
	imgs, good := splitTopLevel(v, func(c byte) bool { return c == ',' })
	if !good || len(imgs) == 0 || len(imgs) > 32 {
		return nil
	}
	list := func(name string) []string {
		s, ok := n.get(name)
		if !ok {
			return nil
		}
		l, good := splitTopLevel(s, func(c byte) bool { return c == ',' })
		if !good {
			return nil
		}
		return l
	}
	modes, comps, sizes, poss, reps, origs, clips := list("mask-mode"), list("mask-composite"), list("mask-size"), list("mask-position"), list("mask-repeat"), list("mask-origin"), list("mask-clip")
	pick := func(l []string, i int, def string) string {
		if len(l) == 0 {
			return def
		}
		return strings.TrimSpace(l[i%len(l)])
	}
	out := make([]maskLayerSpec, len(imgs))
	any := false
	for i, im := range imgs {
		if keyword(im) != "none" {
			any = true
		}
		out[i] = maskLayerSpec{
			image: im, mode: keyword(pick(modes, i, "match-source")), composite: keyword(pick(comps, i, "add")),
			size: keyword(pick(sizes, i, "auto")), position: keyword(pick(poss, i, "0% 0%")), repeat: keyword(pick(reps, i, "repeat")),
			origin: keyword(pick(origs, i, "border-box")), clip: keyword(pick(clips, i, "border-box")),
		}
	}
	if !any {
		return nil
	}
	return out
}

// maskImageCoverage is the mask value of every pixel of lr: the layers are
// composited from the bottom one up, each by its own mask-composite over what
// lies below it.
func (r *renderer) maskImageCoverage(specs []maskLayerSpec, n *node, c *rctx, bbox func() (rect, bool), lr image.Rectangle) ([]float32, error) {
	var acc []float32
	for i := len(specs) - 1; i >= 0; i-- {
		if err := r.cancelled(); err != nil {
			return nil, err
		}
		lm, err := r.maskLayerValues(&specs[i], n, c, bbox, lr)
		if err != nil {
			return nil, err
		}
		if acc == nil {
			acc = lm
			continue
		}
		op := specs[i].composite
		for k := range acc {
			s, d := lm[k], acc[k]
			switch op {
			case "subtract":
				acc[k] = s * (1 - d)
			case "intersect":
				acc[k] = s * d
			case "exclude":
				acc[k] = s*(1-d) + d*(1-s)
			default:
				acc[k] = s + d*(1-s)
			}
		}
	}
	return acc, nil
}

// maskBox resolves a mask-origin or mask-clip keyword to a box in user space.
func (r *renderer) maskBox(kw string, n *node, c *rctx, bbox func() (rect, bool)) (rect, bool) {
	switch kw {
	case "view-box":
		return rect{0, 0, c.vp[0], c.vp[1]}, true
	case "fill-box", "padding-box", "content-box":
		b, ok := bbox()
		return b, ok
	}
	return r.strokeBBox(n, c)
}

type maskSampler interface {
	// setTile tells the sampler the size of the tile it fills, in user units.
	setTile(w, h float64)
	// at returns the premultiplied colour at (u, v) in user units from the
	// tile's corner.
	at(u, v float64) [4]float32
}

func (r *renderer) maskLayerValues(sp *maskLayerSpec, n *node, c *rctx, bbox func() (rect, bool), lr image.Rectangle) ([]float32, error) {
	out := make([]float32, lr.Dx()*lr.Dy())
	img := strings.TrimSpace(sp.image)
	if keyword(img) == "none" {
		return out, nil
	}
	if id, _, ok := parseURLRef(img); ok && strings.HasPrefix(img, "url(") && id != "" {
		if t := r.doc.ids[id]; t != nil && t.ns == nsSVG && t.name == "mask" {
			bb, bbOK := bbox()
			m, err := r.maskCoverage(t, c, bb, bbOK, lr)
			if err != nil {
				return nil, err
			}
			if m == nil {
				return out, nil
			}
			return m, nil
		}
	}
	origin, ok1 := r.maskBox(sp.origin, n, c, bbox)
	var clip rect
	noClip := sp.clip == "no-clip"
	ok2 := true
	if !noClip {
		clip, ok2 = r.maskBox(sp.clip, n, c, bbox)
	}
	if !ok1 || !ok2 || !(origin.w() > 0) || !(origin.h() > 0) {
		return out, nil
	}
	smp, iw, ih, hasSize, ok, err := r.maskSource(img, c, origin)
	if err != nil || !ok {
		return out, err
	}
	// Tile size (CSS Backgrounds 3 section 3.9, as masks use it).
	tw, th, ok := maskTileSize(sp.size, origin.w(), origin.h(), iw, ih, hasSize, c.st.fontSize)
	if !ok || !(tw > 0) || !(th > 0) || math.IsInf(tw, 0) || math.IsInf(th, 0) {
		return out, nil
	}
	rx, ry, ok := maskRepeat(sp.repeat)
	if !ok {
		return out, nil
	}
	if rx == repRound {
		tw = origin.w() / math.Max(1, math.Round(origin.w()/tw))
	}
	if ry == repRound {
		th = origin.h() / math.Max(1, math.Round(origin.h()/th))
	}
	smp.setTile(tw, th)
	px, py, ok := maskPosition(sp.position, origin.w(), origin.h(), tw, th, c.st.fontSize)
	if !ok {
		return out, nil
	}
	gapX, gapY := 0.0, 0.0
	if rx == repSpace {
		if k := math.Floor(origin.w() / tw); k >= 2 {
			gapX = (origin.w() - k*tw) / (k - 1)
			px = 0
		} else {
			rx = repNone
		}
	}
	if ry == repSpace {
		if k := math.Floor(origin.h() / th); k >= 2 {
			gapY = (origin.h() - k*th) / (k - 1)
			py = 0
		} else {
			ry = repNone
		}
	}
	inv, ok := c.ctm.invert()
	if !ok {
		return out, nil
	}
	tx, ty := origin.x0+px, origin.y0+py
	lum := sp.mode == "luminance"
	w := lr.Dx()
	for y := lr.Min.Y; y < lr.Max.Y; y++ {
		for x := lr.Min.X; x < lr.Max.X; x++ {
			ux, uy := inv.apply(float64(x)+0.5, float64(y)+0.5)
			u, v := ux-tx, uy-ty
			var okx, oky bool
			u, okx = tilePos(u, tw, gapX, rx)
			v, oky = tilePos(v, th, gapY, ry)
			if !okx || !oky {
				continue
			}
			s := smp.at(u, v)
			var val float32
			if lum {
				val = 0.2125*s[0] + 0.7154*s[1] + 0.0721*s[2]
			} else {
				val = s[3]
			}
			out[(y-lr.Min.Y)*w+x-lr.Min.X] = val
		}
	}
	if !noClip {
		fl, err := rectPath(clip.x0, clip.y0, clip.w(), clip.h(), 0, 0).Transform(geom.Matrix(c.ctm)).Flatten(flatTol, nil)
		if err != nil {
			return make([]float32, len(out)), nil
		}
		cov := coverage(lr, &fl, raster.NonZero, true)
		for i := range out {
			out[i] *= cov[i]
		}
	}
	return out, nil
}

const (
	repNone = iota
	repRepeat
	repSpace
	repRound
)

// tilePos folds a coordinate into its tile; ok is false in the gap between
// tiles and outside a non-repeating tile.
func tilePos(u, size, gap float64, rep int) (float64, bool) {
	if rep == repNone {
		return u, u >= 0 && u < size
	}
	period := size + gap
	u -= math.Floor(u/period) * period
	return u, u < size
}

func maskRepeat(s string) (x, y int, ok bool) {
	f := strings.Fields(s)
	conv := func(w string) (int, bool) {
		switch w {
		case "repeat":
			return repRepeat, true
		case "no-repeat":
			return repNone, true
		case "space":
			return repSpace, true
		case "round":
			return repRound, true
		}
		return 0, false
	}
	switch len(f) {
	case 1:
		switch f[0] {
		case "repeat-x":
			return repRepeat, repNone, true
		case "repeat-y":
			return repNone, repRepeat, true
		}
		v, ok := conv(f[0])
		return v, v, ok
	case 2:
		a, ok1 := conv(f[0])
		b, ok2 := conv(f[1])
		return a, b, ok1 && ok2
	}
	return 0, 0, false
}

// maskTileSize resolves mask-size. A layer without an intrinsic size (a
// gradient) takes the origin box where the size is auto.
func maskTileSize(s string, bw, bh, iw, ih float64, hasSize bool, fs float64) (w, h float64, ok bool) {
	f := strings.Fields(s)
	dimOf := func(t string, box float64) (float64, bool, bool) { // value, auto, ok
		if t == "auto" {
			return 0, true, true
		}
		l, ok := parseLength(t)
		if !ok || (l.unit == unitNone && l.v != 0 && !endsWithUnit(t)) || l.v < 0 {
			return 0, false, false
		}
		switch l.unit {
		case unitPct:
			return box * l.v / 100, false, true
		case unitEm:
			return l.v * fs, false, true
		case unitEx:
			return l.v * fs / 2, false, true
		}
		return l.v, false, true
	}
	ratio := 0.0
	if hasSize && ih > 0 {
		ratio = iw / ih
	}
	if len(f) == 1 && (f[0] == "cover" || f[0] == "contain") {
		if !hasSize || ratio <= 0 {
			return bw, bh, true
		}
		sx, sy := bw/iw, bh/ih
		k := math.Min(sx, sy)
		if f[0] == "cover" {
			k = math.Max(sx, sy)
		}
		return iw * k, ih * k, true
	}
	if len(f) == 0 || len(f) > 2 {
		return 0, 0, false
	}
	if len(f) == 1 {
		f = append(f, "auto")
	}
	a, aAuto, ok1 := dimOf(f[0], bw)
	b, bAuto, ok2 := dimOf(f[1], bh)
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	switch {
	case aAuto && bAuto:
		if !hasSize {
			return bw, bh, true
		}
		return iw, ih, true
	case aAuto:
		if hasSize && ratio > 0 {
			return b * ratio, b, true
		}
		return bw, b, true
	case bAuto:
		if hasSize && ratio > 0 {
			return a, a / ratio, true
		}
		return a, bh, true
	}
	return a, b, true
}

// maskPosition resolves mask-position to the offset of the tile from the
// origin box's corner (CSS Backgrounds 3 section 3.6).
func maskPosition(s string, bw, bh, tw, th, fs float64) (x, y float64, ok bool) {
	f := strings.Fields(s)
	isH := func(t string) bool { return t == "left" || t == "right" }
	isV := func(t string) bool { return t == "top" || t == "bottom" }
	val := func(t string, free float64) (float64, bool) {
		l, ok := parseLength(t)
		if !ok || (l.unit == unitNone && l.v != 0 && !endsWithUnit(t)) {
			return 0, false
		}
		switch l.unit {
		case unitPct:
			return free * l.v / 100, true
		case unitEm:
			return l.v * fs, true
		case unitEx:
			return l.v * fs / 2, true
		}
		return l.v, true
	}
	fx, fy := bw-tw, bh-th
	axis := func(t string, free float64, lo, hi string) (float64, bool) {
		switch t {
		case lo:
			return 0, true
		case hi:
			return free, true
		case "center":
			return free / 2, true
		}
		return val(t, free)
	}
	switch len(f) {
	case 1:
		switch {
		case isV(f[0]):
			x = fx / 2
			y, ok = axis(f[0], fy, "top", "bottom")
		case f[0] == "center":
			return fx / 2, fy / 2, true
		default:
			x, ok = axis(f[0], fx, "left", "right")
			y = fy / 2
		}
		return x, y, ok
	case 2:
		a, b := f[0], f[1]
		if isV(a) || isH(b) {
			a, b = b, a // keywords in either order: "top left"
		}
		if isV(a) || isH(b) {
			return 0, 0, false
		}
		x, ok1 := axis(a, fx, "left", "right")
		y, ok2 := axis(b, fy, "top", "bottom")
		return x, y, ok1 && ok2
	case 3, 4:
		// Edge keywords, each optionally followed by an offset from that edge.
		var gotX, gotY bool
		for i := 0; i < len(f); i++ {
			k := f[i]
			off := 0.0
			hasOff := false
			if i+1 < len(f) && !isH(f[i+1]) && !isV(f[i+1]) && f[i+1] != "center" {
				v, ok := val(f[i+1], map[bool]float64{true: fx, false: fy}[isH(k)])
				if !ok {
					return 0, 0, false
				}
				off, hasOff = v, true
				i++
			}
			switch {
			case isH(k) && !gotX:
				gotX = true
				if k == "left" {
					x = off
				} else {
					x = fx - off
				}
			case isV(k) && !gotY:
				gotY = true
				if k == "top" {
					y = off
				} else {
					y = fy - off
				}
			case k == "center" && !hasOff:
				if !gotX {
					gotX, x = true, fx/2
				} else if !gotY {
					gotY, y = true, fy/2
				} else {
					return 0, 0, false
				}
			default:
				return 0, 0, false
			}
		}
		if !gotX {
			x = fx / 2
		}
		if !gotY {
			y = fy / 2
		}
		return x, y, true
	}
	return 0, 0, false
}

// maskSource builds the picture of a layer. iw and ih are its intrinsic size
// when hasSize.
func (r *renderer) maskSource(img string, c *rctx, origin rect) (s maskSampler, iw, ih float64, hasSize, ok bool, err error) {
	low := asciiLower(img)
	if strings.HasPrefix(low, "url(") {
		return r.maskPicture(img, c)
	}
	g, ok := r.parseCSSGradient(img, c.st)
	if !ok {
		return nil, 0, 0, false, false, nil
	}
	return g, 0, 0, false, true, nil
}

// bufSampler samples a premultiplied picture stretched over a tile.
type bufSampler struct {
	buf    *imgBuf
	tw, th float64 // the tile size the picture is stretched to
}

func (b *bufSampler) setTile(w, h float64) { b.tw, b.th = w, h }

func (b *bufSampler) at(u, v float64) [4]float32 {
	// Pixel centres sit half a pixel in; clamp at the edge.
	fx := u/b.tw*float64(b.buf.w) - 0.5
	fy := v/b.th*float64(b.buf.h) - 0.5
	x0, y0 := math.Floor(fx), math.Floor(fy)
	tx, ty := float32(fx-x0), float32(fy-y0)
	get := func(x, y int) [4]float32 {
		x = min(max(x, 0), b.buf.w-1)
		y = min(max(y, 0), b.buf.h-1)
		p := b.buf.pix[4*(y*b.buf.w+x):]
		return [4]float32{p[0], p[1], p[2], p[3]}
	}
	a, bb, cc, dd := get(int(x0), int(y0)), get(int(x0)+1, int(y0)), get(int(x0), int(y0)+1), get(int(x0)+1, int(y0)+1)
	var o [4]float32
	for i := 0; i < 4; i++ {
		top := a[i] + (bb[i]-a[i])*tx
		bot := cc[i] + (dd[i]-cc[i])*tx
		o[i] = top + (bot-top)*ty
	}
	return o
}

// maskPicture loads a url() layer: a data: picture, raster or SVG. Anything
// else does not resolve and draws as an empty layer, as a failed image does.
func (r *renderer) maskPicture(img string, c *rctx) (s maskSampler, iw, ih float64, hasSize, ok bool, err error) {
	open := strings.IndexByte(img, '(')
	end := strings.LastIndexByte(img, ')')
	if open < 0 || end < open {
		return nil, 0, 0, false, false, nil
	}
	href := strings.Trim(strings.TrimSpace(img[open+1:end]), `"'`)
	mime, payload, isData := dataURI(href)
	if !isData {
		return nil, 0, 0, false, false, nil
	}
	if len(payload) > r.lim.MaxImageBytes {
		return nil, 0, 0, false, false, errLimit("image bytes", int64(len(payload)), int64(r.lim.MaxImageBytes))
	}
	if v := r.budget.imageBytes.Add(int64(len(payload))); v > int64(r.lim.MaxTotalImageBytes) {
		return nil, 0, 0, false, false, errLimit("total image bytes", v, int64(r.lim.MaxTotalImageBytes))
	}
	isSVG := strings.Contains(mime, "svg")
	if !isSVG && (mime == "" || mime == "application/octet-stream" || mime == "text/plain") {
		head := payload
		if len(head) > 512 {
			head = head[:512]
		}
		isSVG = strings.Contains(string(head), "<svg") || isGzip(payload)
	}
	if isSVG {
		if r.cfg.imageDepth+1 > r.lim.MaxImageDepth {
			return nil, 0, 0, false, false, errLimit("image depth", int64(r.cfg.imageDepth+1), int64(r.lim.MaxImageDepth))
		}
		sub := *r.cfg
		sub.budget = r.budget
		sub.imageDepth++
		nested, perr := parseWith(payload, &sub)
		if perr != nil {
			if errorsIsLimit(perr) {
				return nil, 0, 0, false, false, perr
			}
			return nil, 0, 0, false, false, nil
		}
		// The picture is drawn once, at the device size of its natural size;
		// stretching it to a tile samples that raster.
		sx, sy := math.Hypot(c.ctm[0], c.ctm[1]), math.Hypot(c.ctm[2], c.ctm[3])
		pw, ph := int(math.Ceil(nested.w*sx)), int(math.Ceil(nested.h*sy))
		pw, ph = max(pw, 1), max(ph, 1)
		if err := checkOutput(pw, ph, r.cfg.imgLimits); err != nil {
			return nil, 0, 0, false, false, err
		}
		pm, rerr := nested.RenderContext(renderCtx(r), pw, ph)
		if rerr != nil {
			if errorsIsLimit(rerr) {
				return nil, 0, 0, false, false, rerr
			}
			return nil, 0, 0, false, false, nil
		}
		return &bufSampler{buf: toImgBuf(pm)}, nested.w, nested.h, true, true, nil
	}
	dec, derr := oneimage.DecodeBytes(payload, oneimage.WithLimits(r.cfg.imgLimits))
	if derr != nil {
		if errorsIsLimit(derr) {
			return nil, 0, 0, false, false, derr
		}
		return nil, 0, 0, false, false, nil
	}
	if len(dec.Frames) == 0 || dec.Frames[0].Image == nil {
		return nil, 0, 0, false, false, nil
	}
	buf := toImgBuf(dec.Frames[0].Image)
	if buf.w == 0 || buf.h == 0 {
		return nil, 0, 0, false, false, nil
	}
	return &bufSampler{buf: buf}, float64(buf.w), float64(buf.h), true, true, nil
}

// renderCtx is the render's context, or a background one when nothing can
// cancel it.
func renderCtx(r *renderer) context.Context {
	if r.ctx != nil {
		return r.ctx
	}
	return context.Background()
}
