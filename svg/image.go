package svg

import (
	"bytes"
	"encoding/base64"
	"image"
	"math"
	"net/url"
	"strings"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/raster"
)

// dataURI decodes a data: URI (RFC 2397); ok is false for any other
// reference, which is dangling because nothing is fetched.
func dataURI(s string) (mime string, payload []byte, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) < 5 || asciiLower(s[:5]) != "data:" {
		return "", nil, false
	}
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return "", nil, false
	}
	meta := s[5:comma]
	body := s[comma+1:]
	isB64 := false
	parts := strings.Split(meta, ";")
	mime = asciiLower(strings.TrimSpace(parts[0]))
	for _, p := range parts[1:] {
		if asciiLower(strings.TrimSpace(p)) == "base64" {
			isB64 = true
		}
	}
	if isB64 {
		clean := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
				return -1
			}
			return r
		}, body)
		if u, err := url.PathUnescape(clean); err == nil {
			clean = u
		}
		clean = strings.TrimRight(clean, "=")
		b, err := base64.RawStdEncoding.DecodeString(clean)
		if err != nil {
			b, err = base64.RawURLEncoding.DecodeString(clean)
			if err != nil {
				return "", nil, false
			}
		}
		return mime, b, true
	}
	u, err := url.PathUnescape(body)
	if err != nil {
		return "", nil, false
	}
	return mime, []byte(u), true
}

// imgBuf is a premultiplied float32 picture to sample from.
type imgBuf struct {
	w, h int
	pix  []float32
}

type imagePainter struct {
	src     *imgBuf
	inv     mat // device -> source pixels
	nearest bool
	opacity float32
}

func (p *imagePainter) fetch(x, y int) []float32 {
	return p.src.pix[4*(y*p.src.w+x):]
}

func (p *imagePainter) paintRow(x, y, n int, out []float32) {
	w, h := p.src.w, p.src.h
	for i := 0; i < n; i++ {
		u, v := p.inv.apply(float64(x+i)+0.5, float64(y)+0.5)
		o := out[4*i : 4*i+4]
		if p.nearest {
			ix, iy := int(math.Floor(u)), int(math.Floor(v))
			if ix < 0 || iy < 0 || ix >= w || iy >= h {
				o[0], o[1], o[2], o[3] = 0, 0, 0, 0
				continue
			}
			s := p.fetch(ix, iy)
			o[0], o[1], o[2], o[3] = s[0]*p.opacity, s[1]*p.opacity, s[2]*p.opacity, s[3]*p.opacity
			continue
		}
		fu, fv := u-0.5, v-0.5
		x0, y0 := math.Floor(fu), math.Floor(fv)
		ax, ay := float32(fu-x0), float32(fv-y0)
		var acc [4]float32
		for k := 0; k < 4; k++ {
			dx, dy := k&1, k>>1
			wx, wy := 1-ax, 1-ay
			if dx == 1 {
				wx = ax
			}
			if dy == 1 {
				wy = ay
			}
			sx, sy := int(x0)+dx, int(y0)+dy
			// Edge pixels replicate so a scaled picture keeps its border.
			sx = max(0, min(w-1, sx))
			sy = max(0, min(h-1, sy))
			s := p.fetch(sx, sy)
			wg := wx * wy
			acc[0] += s[0] * wg
			acc[1] += s[1] * wg
			acc[2] += s[2] * wg
			acc[3] += s[3] * wg
		}
		o[0], o[1], o[2], o[3] = acc[0]*p.opacity, acc[1]*p.opacity, acc[2]*p.opacity, acc[3]*p.opacity
	}
}

func toImgBuf(img image.Image) *imgBuf {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := &imgBuf{w: w, h: h, pix: make([]float32, 4*w*h)}
	if pm, ok := img.(*oneimage.Pixmap); ok && pm.Format == oneimage.NRGBA8 {
		for y := 0; y < h; y++ {
			row := pm.Row8(b.Min.Y + y)
			for x := 0; x < w; x++ {
				a := float32(row[4*x+3]) / 255
				o := out.pix[4*(y*w+x):]
				o[0], o[1], o[2], o[3] = float32(row[4*x])/255*a, float32(row[4*x+1])/255*a, float32(row[4*x+2])/255*a, a
			}
		}
		return out
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			cr, cg, cb, ca := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			o := out.pix[4*(y*w+x):]
			o[0], o[1], o[2], o[3] = float32(cr)/65535, float32(cg)/65535, float32(cb)/65535, float32(ca)/65535
		}
	}
	return out
}

// reduce box-filters the picture by an integer factor so a large reduction
// does not alias under bilinear sampling.
func (b *imgBuf) reduce(k int) *imgBuf {
	if k <= 1 {
		return b
	}
	nw, nh := (b.w+k-1)/k, (b.h+k-1)/k
	out := &imgBuf{w: nw, h: nh, pix: make([]float32, 4*nw*nh)}
	for y := 0; y < nh; y++ {
		for x := 0; x < nw; x++ {
			var acc [4]float32
			cnt := float32(0)
			for yy := y * k; yy < min(b.h, y*k+k); yy++ {
				for xx := x * k; xx < min(b.w, x*k+k); xx++ {
					s := b.pix[4*(yy*b.w+xx):]
					acc[0] += s[0]
					acc[1] += s[1]
					acc[2] += s[2]
					acc[3] += s[3]
					cnt++
				}
			}
			o := out.pix[4*(y*nw+x):]
			o[0], o[1], o[2], o[3] = acc[0]/cnt, acc[1]/cnt, acc[2]/cnt, acc[3]/cnt
		}
	}
	return out
}

func (r *renderer) drawImage(n *node, c *rctx) error {
	if c.st.hidden {
		return nil
	}
	href := strings.TrimSpace(hrefOf(n))
	mime, payload, ok := dataURI(href)
	if !ok {
		return nil
	}
	if len(href) > r.lim.MaxImageBytes+64 && len(payload) > r.lim.MaxImageBytes {
		return errLimit("image bytes", int64(len(payload)), int64(r.lim.MaxImageBytes))
	}
	if len(payload) > r.lim.MaxImageBytes {
		return errLimit("image bytes", int64(len(payload)), int64(r.lim.MaxImageBytes))
	}
	r.budget.imageBytes += int64(len(payload))
	if r.budget.imageBytes > int64(r.lim.MaxTotalImageBytes) {
		return errLimit("total image bytes", r.budget.imageBytes, int64(r.lim.MaxTotalImageBytes))
	}
	x := r.attrLen(n, "x", 'x', c.st, c.vp, 0)
	y := r.attrLen(n, "y", 'y', c.st, c.vp, 0)
	w := r.attrLen(n, "width", 'x', c.st, c.vp, math.NaN())
	h := r.attrLen(n, "height", 'y', c.st, c.vp, math.NaN())
	asp := defaultAspect
	if v, ok := n.get("preserveAspectRatio"); ok {
		asp = parseAspect(v)
	}
	var buf *imgBuf
	var nested *Document
	isSVG := mime == "image/svg+xml" || (mime != "" && strings.Contains(mime, "svg"))
	if !isSVG && mime == "" || mime == "application/octet-stream" || mime == "text/plain" {
		head := payload
		if len(head) > 512 {
			head = head[:512]
		}
		isSVG = bytes.Contains(head, []byte("<svg")) || isGzip(payload)
	}
	if isSVG {
		if r.cfg.imageDepth+1 > r.lim.MaxImageDepth {
			return errLimit("image depth", int64(r.cfg.imageDepth+1), int64(r.lim.MaxImageDepth))
		}
		sub := *r.cfg
		sub.budget = r.budget
		sub.imageDepth++
		var err error
		nested, err = parseWith(payload, &sub)
		if err != nil {
			if errorsIsLimit(err) {
				return err
			}
			return nil
		}
		if math.IsNaN(w) {
			w = nested.w
		}
		if math.IsNaN(h) {
			h = nested.h
		}
	} else {
		img, err := oneimage.DecodeBytes(payload, oneimage.WithLimits(r.cfg.imgLimits))
		if err != nil {
			if errorsIsLimit(err) {
				return err
			}
			return nil
		}
		if len(img.Frames) == 0 || img.Frames[0].Image == nil {
			return nil
		}
		buf = toImgBuf(img.Frames[0].Image)
		if buf.w == 0 || buf.h == 0 {
			return nil
		}
		if math.IsNaN(w) && math.IsNaN(h) {
			w, h = float64(buf.w), float64(buf.h)
		} else if math.IsNaN(w) {
			w = h * float64(buf.w) / float64(buf.h)
		} else if math.IsNaN(h) {
			h = w * float64(buf.h) / float64(buf.w)
		}
	}
	if !(w > 0) || !(h > 0) {
		return nil
	}
	// Place the picture: viewBox of the picture's own size into x,y,w,h.
	iw, ih := float64(0), float64(0)
	if nested != nil {
		iw, ih = nested.w, nested.h
	} else {
		iw, ih = float64(buf.w), float64(buf.h)
	}
	place := translate(x, y).mul(viewBoxTransform(viewBox{0, 0, iw, ih}, asp, w, h))
	m := c.ctm.mul(place)
	if nested != nil {
		// A nested document is drawn as vectors in the same device space, clipped to
		// its own size, so it is not resampled.
		draw := func(lc *rctx) error {
			sub := newRenderer(nested, nil)
			sub.budget = r.budget
			sub.canvas = r.canvas
			sub.ctx = r.ctx
			return nested.drawOnto(sub, lc.dst, lc.ctm.mul(place))
		}
		if asp.slice {
			return r.withClipPath(c, rectPath(x, y, w, h, 0, 0), c.ctm, func(lc *rctx) error {
				return r.withClipPath(lc, rectPath(0, 0, iw, ih, 0, 0).Transform(geom.Matrix(place)), c.ctm, draw)
			})
		}
		return r.withClipPath(c, rectPath(0, 0, iw, ih, 0, 0).Transform(geom.Matrix(place)), c.ctm, draw)
	}
	// Reduce large downscales.
	mScaleX, mScaleY := math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3])
	pxPerSrcX, pxPerSrcY := mScaleX*iw/float64(buf.w), mScaleY*ih/float64(buf.h)
	if nested != nil {
		pxPerSrcX, pxPerSrcY = mScaleX*iw/float64(buf.w), mScaleY*ih/float64(buf.h)
	}
	k := 1
	if s := math.Min(pxPerSrcX, pxPerSrcY); s > 0 && s < 0.5 && !c.st.nearest {
		k = int(math.Floor(1 / s))
	}
	if k > 1 {
		buf = buf.reduce(k)
	}
	// device -> source pixels
	srcToUser := scaleM(iw/float64(buf.w), ih/float64(buf.h))
	full := m.mul(srcToUser)
	inv, ok := full.invert()
	if !ok {
		return nil
	}
	p := &imagePainter{src: buf, inv: inv, nearest: c.st.nearest, opacity: 1}
	// The picture is clipped to the image viewport (always for slice).
	area := rectPath(x, y, w, h, 0, 0)
	drawRect := rectPath(0, 0, iw, ih, 0, 0).Transform(geom.Matrix(place))
	_ = drawRect
	var fillShape geom.Path
	if asp.slice || !asp.none {
		// meet shapes stay inside the viewport anyway; slice is clipped to it.
		fillShape = rectPath(0, 0, iw, ih, 0, 0).Transform(geom.Matrix(place))
	} else {
		fillShape = area
	}
	if asp.slice {
		return r.withClipPath(c, area, c.ctm, func(lc *rctx) error {
			return r.fillImageShape(lc, fillShape, p)
		})
	}
	return r.fillImageShape(c, fillShape, p)
}

func (r *renderer) fillImageShape(c *rctx, shape geom.Path, p painter) error {
	fl, err := shape.Transform(geom.Matrix(c.ctm)).Flatten(flatTol, nil)
	if err != nil {
		return nil
	}
	return r.fillFlat(c.dst, &fl, raster.NonZero, true, p)
}
