package pdf

import (
	"container/list"
	"math"
	"sync"

	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage/internal/geom"
	"recursiveai.org/go/oneimage/internal/par"
	"recursiveai.org/go/oneimage/internal/raster"
	"recursiveai.org/go/oneimage/internal/shape"
)

// picture is an image as drawn: 8-bit RGBA with straight alpha, finished
// samples in sRGB with every mask applied.
type picture struct {
	w, h int
	pix  []uint8
	// opaque is set when every sample is known to have alpha 255.
	opaque bool
}

// pictureCache keeps finished pictures of one document while its pages are
// drawn, within a pixel budget (Limits.MaxCachedPixels). Past the budget the
// picture used least recently is dropped; it is built again when needed.
type pictureCache struct {
	mu     sync.Mutex
	m      map[*device.Image]*list.Element // elements hold *cacheItem, newest first
	lru    list.List
	pixels int64
	budget int64 // 0: no bound
}

type cacheItem struct {
	img *device.Image
	pic *picture
}

func newPictureCache(budget int64) *pictureCache {
	return &pictureCache{m: map[*device.Image]*list.Element{}, budget: budget}
}

// maxPicturePixels is the most pixels one picture is built with: half the
// cache budget, at least a megapixel. A larger image is averaged down to it
// while it is converted, whatever the cache holds at the time, so a picture
// never depends on the cache state. Zero means no bound.
func (c *pictureCache) maxPicturePixels() int64 {
	if c.budget <= 0 {
		return 0
	}
	return max(c.budget/2, 1<<20)
}

func (c *pictureCache) get(img *device.Image) *picture {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[img]; ok {
		c.lru.MoveToFront(e)
		return e.Value.(*cacheItem).pic
	}
	return nil
}

func (c *pictureCache) put(img *device.Image, p *picture) {
	n := int64(p.w) * int64(p.h)
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[img]; ok {
		c.pixels -= int64(e.Value.(*cacheItem).pic.w) * int64(e.Value.(*cacheItem).pic.h)
		c.lru.Remove(e)
		delete(c.m, img)
	}
	if c.budget > 0 {
		if n > c.budget {
			return // too big to keep: built again when needed
		}
		for c.pixels+n > c.budget {
			old := c.lru.Back()
			it := old.Value.(*cacheItem)
			c.pixels -= int64(it.pic.w) * int64(it.pic.h)
			delete(c.m, it.img)
			c.lru.Remove(old)
		}
	}
	c.m[img] = c.lru.PushFront(&cacheItem{img: img, pic: p})
	c.pixels += n
}

// DrawImage paints an image into the unit square of the current matrix.
func (d *pageDevice) DrawImage(img *device.Image, st *device.State) {
	if d.err != nil || img.Width <= 0 || img.Height <= 0 {
		return
	}
	pixels := int64(img.Width) * int64(img.Height)
	if lim := d.cfg.limits.MaxImagePixels; lim > 0 && pixels > lim {
		return // skipped without being read
	}
	switch img.Kind {
	case device.ImageDecoded, device.ImageStencil:
	default:
		return // no decoder, an unusable dictionary or a limit: nothing is painted
	}
	if lim := d.cfg.limits.MaxDecodedImagePixels; lim > 0 {
		// An image is decoded once however often the page draws it.
		if _, seen := d.decoded[img]; !seen {
			if d.decoded == nil {
				d.decoded = map[*device.Image]struct{}{}
			}
			d.decoded[img] = struct{}{}
			d.decodedPixels += pixels
		}
		if d.decodedPixels > lim {
			d.fail(limitErr("image pixels decoded for one page", d.decodedPixels, lim))
			return
		}
	}
	m := d.matrix(st.CTM)
	if !(math.Abs(m.Det()) > 0) {
		return
	}

	var src rowSource
	alpha := float32(clamp01(st.FillAlpha))
	var w, h int
	var pic *picture
	var cov *coveragePlane
	var inner *paint
	if img.Kind == device.ImageStencil {
		inner = d.paintFor(st.Fill, 1, st)
		if inner == nil || len(img.Coverage) < img.Width*img.Height {
			return
		}
		cov = &coveragePlane{w: img.Width, h: img.Height, pix: img.Coverage}
		w, h = cov.w, cov.h
	} else {
		if pic = d.pics.get(img); pic == nil {
			pic = d.buildPicture(img)
			if pic == nil {
				return
			}
			d.pics.put(img, pic)
		}
		w, h = pic.w, pic.h
	}

	// From pixels of the frame to samples of the image: the sample (i, j)
	// is the unit square's x = i/w, y = 1 - j/h (row 0 is at the top).
	p2d := geom.Matrix{1 / float64(w), 0, 0, -1 / float64(h), 0, 1}.Mul(m)
	inv, ok := p2d.Invert()
	if !ok {
		return
	}
	// An image drawn much smaller than it is takes the average of the
	// samples under a pixel: whole blocks are averaged first, then the
	// remaining reduction is left to the bilinear sampling.
	kx := int(math.Floor(math.Hypot(inv[0], inv[2]) + 1e-6))
	ky := int(math.Floor(math.Hypot(inv[1], inv[3]) + 1e-6))
	kx, ky = max(kx, 1), max(ky, 1)
	shrinking := math.Hypot(inv[0], inv[2]) > 1.0001 || math.Hypot(inv[1], inv[3]) > 1.0001
	if kx > 1 || ky > 1 {
		if pic != nil {
			pic = reducePicture(pic, kx, ky)
		} else {
			cov = reduceCoverage(cov, kx, ky)
		}
		inv = inv.Mul(geom.Matrix{1 / float64(kx), 0, 0, 1 / float64(ky), 0, 0})
	}
	smooth := img.Interpolate || shrinking

	if pic != nil {
		src = &pictureSource{pic: pic, inv: inv, smooth: smooth}
	} else {
		src = &stencilSource{cov: cov, inv: inv, smooth: smooth, paint: inner}
	}

	// The area is the image's unit square as the matrix places it.
	var quad geom.Path
	quad.Verbs = []geom.Verb{geom.MoveTo, geom.LineTo, geom.LineTo, geom.LineTo, geom.Close}
	for _, c := range [4][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}} {
		x, y := m.Apply(c[0], c[1])
		quad.Pts = append(quad.Pts, x, y)
	}
	p := &paint{alpha: alpha, src: src, blend: st.Blend, mask: st.SoftMask}
	if d.batchable(p) {
		d.queueShape(shapeJob{g: quad, m: geom.Identity, rule: raster.NonZero}, p)
		return
	}
	fl, err := shape.FillFlat(quad, geom.Identity, flatTolerance, d.w, d.h, &d.sc)
	if err != nil {
		return
	}
	d.fillFlat(&fl, raster.NonZero, p)
}

// buildPicture converts the samples of a decoded image to sRGB and applies its
// alpha plane. It is nil when the samples do not match the size. An image of
// more pixels than the cache allows one picture ([pictureCache.maxPicturePixels])
// is averaged down in bands of rows, so the full-size picture never exists.
func (d *pageDevice) buildPicture(img *device.Image) *picture {
	n := img.Width * img.Height
	nc := img.Space.NumComps()
	if nc < 1 || len(img.Samples) < n*nc {
		return nil
	}
	w, h := img.Width, img.Height
	al := img.Alpha
	if al != nil && (al.Width < 1 || al.Height < 1 || len(al.Pix) < al.Width*al.Height) {
		al = nil
	}
	// The alpha plane may have its own size: the picture takes the larger
	// of the two on each side and both are read by nearest sample.
	pw, ph := w, h
	if al != nil {
		pw, ph = max(w, al.Width), max(h, al.Height)
	}
	k := 1
	if lim := d.pics.maxPicturePixels(); lim > 0 {
		for int64((pw+k-1)/k)*int64((ph+k-1)/k) > lim {
			k++
		}
	}
	if k == 1 {
		return d.pictureRows(img, al, pw, ph, 0, ph)
	}
	ow, oh := (pw+k-1)/k, (ph+k-1)/k
	out := &picture{w: ow, h: oh, pix: make([]uint8, 4*ow*oh)}
	for oy := 0; oy < oh; oy++ {
		band := d.pictureRows(img, al, pw, ph, oy*k, min((oy+1)*k, ph))
		copy(out.pix[4*oy*ow:], reducePicture(band, k, k).pix)
	}
	return out
}

// pictureRows builds rows y0 to y1 of the full-size picture of img, which is
// pw by ph: colours in sRGB and the alpha plane, nearest sample each.
func (d *pageDevice) pictureRows(img *device.Image, al *device.Plane, pw, ph, y0, y1 int) *picture {
	w, h := img.Width, img.Height
	nc := img.Space.NumComps()
	if img.Space.Kind == device.RGB && pw == w && ph == h && (al == nil || (al.Width == w && al.Height == h)) {
		return pictureFromRGB(img.Samples, al, w, y0, y1)
	}
	// The rows of the image these rows read.
	sy0, sy1 := y0*h/ph, (y1-1)*h/ph
	rgb := d.colours.samplesToRGB(img.Space, img.Samples[sy0*w*nc:(sy1+1)*w*nc], w, sy1-sy0+1)
	pic := &picture{w: pw, h: y1 - y0, pix: make([]uint8, 4*pw*(y1-y0)), opaque: al == nil}
	for y := y0; y < y1; y++ {
		sy := y*h/ph - sy0
		ay := 0
		if al != nil {
			ay = y * al.Height / ph
		}
		for x := 0; x < pw; x++ {
			sx := x * w / pw
			o := 4 * ((y-y0)*pw + x)
			s := 3 * (sy*w + sx)
			pic.pix[o], pic.pix[o+1], pic.pix[o+2] = rgb[s], rgb[s+1], rgb[s+2]
			pic.pix[o+3] = 255
			if al != nil {
				pic.pix[o+3] = al.Pix[ay*al.Width+x*al.Width/pw]
			}
		}
	}
	return pic
}

// pictureFromRGB makes rows y0 to y1 of the picture of RGB samples (and an
// alpha plane of the same size, or none) of width w. The rows are independent,
// so they are spread over goroutines.
func pictureFromRGB(samples []byte, al *device.Plane, w, y0, y1 int) *picture {
	rows := y1 - y0
	pic := &picture{w: w, h: rows, pix: make([]uint8, 4*w*rows), opaque: al == nil}
	par.Rows(0, rows, int64(rows)*int64(w)*4, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			src := samples[3*w*(y0+y):][:3*w]
			dst := pic.pix[4*w*y:][:4*w]
			if al == nil {
				for x := 0; x < w; x++ {
					s, o := src[3*x:3*x+3:3*x+3], dst[4*x:4*x+4:4*x+4]
					o[0], o[1], o[2], o[3] = s[0], s[1], s[2], 255
				}
				continue
			}
			a := al.Pix[(y0+y)*al.Width:][:w]
			for x := 0; x < w; x++ {
				s, o := src[3*x:3*x+3:3*x+3], dst[4*x:4*x+4:4*x+4]
				o[0], o[1], o[2], o[3] = s[0], s[1], s[2], a[x]
			}
		}
	})
	return pic
}

// reducePicture averages blocks of kx by ky samples, weighting colours by
// alpha so a transparent sample adds no colour. Output rows are independent
// and are spread over goroutines.
func reducePicture(p *picture, kx, ky int) *picture {
	ow, oh := (p.w+kx-1)/kx, (p.h+ky-1)/ky
	out := &picture{w: ow, h: oh, pix: make([]uint8, 4*ow*oh), opaque: p.opaque}
	par.Rows(0, oh, int64(p.w)*int64(p.h), func(lo, hi int) {
		for oy := lo; oy < hi; oy++ {
			y0, y1 := oy*ky, min((oy+1)*ky, p.h)
			for ox := 0; ox < ow; ox++ {
				x0, x1 := ox*kx, min((ox+1)*kx, p.w)
				var sr, sg, sb, sa uint64
				count := uint64((y1 - y0) * (x1 - x0))
				o := 4 * (oy*ow + ox)
				if p.opaque {
					// Alpha is 255 everywhere: the same sums without the
					// multiplications by it.
					for y := y0; y < y1; y++ {
						row := p.pix[4*(y*p.w+x0) : 4*(y*p.w+x1)]
						for i := 0; i < len(row); i += 4 {
							sr += uint64(row[i])
							sg += uint64(row[i+1])
							sb += uint64(row[i+2])
						}
					}
					sa = 255 * count
					sr, sg, sb = sr*255, sg*255, sb*255
				} else {
					for y := y0; y < y1; y++ {
						row := p.pix[4*(y*p.w+x0) : 4*(y*p.w+x1)]
						for i := 0; i < len(row); i += 4 {
							a := uint64(row[i+3])
							sr += uint64(row[i]) * a
							sg += uint64(row[i+1]) * a
							sb += uint64(row[i+2]) * a
							sa += a
						}
					}
				}
				if sa > 0 {
					out.pix[o] = uint8((sr + sa/2) / sa)
					out.pix[o+1] = uint8((sg + sa/2) / sa)
					out.pix[o+2] = uint8((sb + sa/2) / sa)
				}
				out.pix[o+3] = uint8((sa + count/2) / count)
			}
		}
	})
	return out
}

// coveragePlane is the stencil of an image mask: one byte of coverage a pixel.
type coveragePlane struct {
	w, h int
	pix  []uint8
}

func reduceCoverage(c *coveragePlane, kx, ky int) *coveragePlane {
	ow, oh := (c.w+kx-1)/kx, (c.h+ky-1)/ky
	out := &coveragePlane{w: ow, h: oh, pix: make([]uint8, ow*oh)}
	for oy := 0; oy < oh; oy++ {
		y0, y1 := oy*ky, min((oy+1)*ky, c.h)
		for ox := 0; ox < ow; ox++ {
			x0, x1 := ox*kx, min((ox+1)*kx, c.w)
			var s uint64
			for y := y0; y < y1; y++ {
				for _, v := range c.pix[y*c.w+x0 : y*c.w+x1] {
					s += uint64(v)
				}
			}
			count := uint64((y1 - y0) * (x1 - x0))
			out.pix[oy*ow+ox] = uint8((s + count/2) / count)
		}
	}
	return out
}

// pictureSource gives the colour of picture samples at the pixels of the frame.
type pictureSource struct {
	pic    *picture
	inv    geom.Matrix // frame pixels to sample coordinates
	smooth bool        // bilinear rather than nearest
}

func (s *pictureSource) fillRow(y, x0 int, dst []float32) {
	p := s.pic
	fy := float64(y) + 0.5
	for i := 0; i < len(dst)/4; i++ {
		sx, sy := s.inv.Apply(float64(x0+i)+0.5, fy)
		var c [4]float32
		if s.smooth {
			c = bilinear(p.pix, p.w, p.h, sx, sy)
		} else {
			ix, iy := clampIndex(sx, p.w), clampIndex(sy, p.h)
			q := p.pix[4*(iy*p.w+ix) : 4*(iy*p.w+ix)+4 : 4*(iy*p.w+ix)+4]
			c = [4]float32{float32(q[0]) / 255, float32(q[1]) / 255, float32(q[2]) / 255, float32(q[3]) / 255}
		}
		copy(dst[4*i:4*i+4], c[:])
	}
}

func clampIndex(v float64, n int) int {
	if !(v > 0) {
		return 0
	}
	if v >= float64(n) {
		return n - 1
	}
	return int(v)
}

// bilinear reads straight-alpha RGBA samples at (sx, sy), where sample (i, j)
// has its centre at (i+0.5, j+0.5), weighting colours by alpha; positions
// outside the picture take the nearest edge sample.
func bilinear(pix []uint8, w, h int, sx, sy float64) [4]float32 {
	fx, fy := sx-0.5, sy-0.5
	x0f, y0f := math.Floor(fx), math.Floor(fy)
	tx, ty := float32(fx-x0f), float32(fy-y0f)
	x0, y0 := clampInt(x0f, w), clampInt(y0f, h)
	x1, y1 := clampInt(x0f+1, w), clampInt(y0f+1, h)
	var acc [4]float32 // premultiplied colour, alpha
	add := func(x, y int, wt float32) {
		q := pix[4*(y*w+x) : 4*(y*w+x)+4 : 4*(y*w+x)+4]
		a := float32(q[3]) * (1.0 / 255)
		acc[0] += wt * a * float32(q[0])
		acc[1] += wt * a * float32(q[1])
		acc[2] += wt * a * float32(q[2])
		acc[3] += wt * a
	}
	add(x0, y0, (1-tx)*(1-ty))
	add(x1, y0, tx*(1-ty))
	add(x0, y1, (1-tx)*ty)
	add(x1, y1, tx*ty)
	if !(acc[3] > 0) {
		return [4]float32{}
	}
	k := 1 / (acc[3] * 255)
	return [4]float32{acc[0] * k, acc[1] * k, acc[2] * k, min(acc[3], 1)}
}

func clampInt(v float64, n int) int {
	if !(v > 0) {
		return 0
	}
	if v >= float64(n) {
		return n - 1
	}
	return int(v)
}

// stencilSource paints the paint of the graphics state through the stencil:
// its colour where the coverage is, nothing elsewhere.
type stencilSource struct {
	cov    *coveragePlane
	inv    geom.Matrix
	smooth bool
	paint  *paint
}

func (s *stencilSource) fillRow(y, x0 int, dst []float32) {
	n := len(dst) / 4
	if s.paint.src != nil {
		s.paint.src.fillRow(y, x0, dst)
	} else {
		for i := 0; i < n; i++ {
			dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = s.paint.cs[0], s.paint.cs[1], s.paint.cs[2], 1
		}
	}
	c := s.cov
	fy := float64(y) + 0.5
	for i := 0; i < n; i++ {
		sx, sy := s.inv.Apply(float64(x0+i)+0.5, fy)
		var a float32
		if s.smooth {
			a = bilinearGray(c.pix, c.w, c.h, sx, sy)
		} else {
			a = float32(c.pix[clampIndex(sy, c.h)*c.w+clampIndex(sx, c.w)]) / 255
		}
		dst[4*i+3] *= a
	}
}

func bilinearGray(pix []uint8, w, h int, sx, sy float64) float32 {
	fx, fy := sx-0.5, sy-0.5
	x0f, y0f := math.Floor(fx), math.Floor(fy)
	tx, ty := float32(fx-x0f), float32(fy-y0f)
	x0, y0 := clampInt(x0f, w), clampInt(y0f, h)
	x1, y1 := clampInt(x0f+1, w), clampInt(y0f+1, h)
	v := (1-tx)*(1-ty)*float32(pix[y0*w+x0]) + tx*(1-ty)*float32(pix[y0*w+x1]) +
		(1-tx)*ty*float32(pix[y1*w+x0]) + tx*ty*float32(pix[y1*w+x1])
	return v / 255
}
