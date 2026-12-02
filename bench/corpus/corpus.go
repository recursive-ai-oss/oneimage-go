// Package corpus generates the deterministic synthetic images the benchmarks
// run on. Nothing is read from disk: the same seed gives the same pixels on
// every machine.
package corpus

import (
	"image"
	"image/color"
	"math/rand/v2"
)

func rng(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)) }

// field is smooth value noise: a sum of bilinear lattices at several scales,
// which gives photograph-like gradients and edges.
type field struct {
	cells [4][]float32
	dim   [4]int
	scale [4]float64
}

func newField(r *rand.Rand, w, h int) *field {
	f := &field{}
	for i := range f.cells {
		s := float64(int(8) << (2 * i)) // cell size 8, 32, 128, 512 px
		if i == 3 {
			s = float64(max(w, h)) / 3
		}
		n := int(float64(max(w, h))/s) + 3
		f.dim[i] = n
		f.scale[i] = s
		f.cells[i] = make([]float32, n*n)
		for j := range f.cells[i] {
			f.cells[i][j] = r.Float32()
		}
	}
	return f
}

func (f *field) at(x, y int) float32 {
	var sum, wsum float32
	wt := [4]float32{0.10, 0.2, 0.35, 0.35}
	for i := range f.cells {
		fx, fy := float64(x)/f.scale[i], float64(y)/f.scale[i]
		ix, iy := int(fx), int(fy)
		tx, ty := float32(fx-float64(ix)), float32(fy-float64(iy))
		n := f.dim[i]
		c := f.cells[i]
		a := c[iy*n+ix]*(1-tx) + c[iy*n+ix+1]*tx
		b := c[(iy+1)*n+ix]*(1-tx) + c[(iy+1)*n+ix+1]*tx
		sum += wt[i] * (a*(1-ty) + b*ty)
		wsum += wt[i]
	}
	return sum / wsum
}

// Photo returns a w x h opaque RGBA image with smooth regions, soft edges and
// low-amplitude sensor-like noise.
func Photo(w, h int, seed uint64) *image.RGBA {
	r := rng(seed)
	fr, fg, fb := newField(r, w, h), newField(r, w, h), newField(r, w, h)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+4*w]
		for x := 0; x < w; x++ {
			n := float32(r.IntN(7)) - 3
			row[4*x] = clamp8(fr.at(x, y)*255 + n)
			row[4*x+1] = clamp8(fg.at(x, y)*255 + n)
			row[4*x+2] = clamp8(fb.at(x, y)*255 + n)
			row[4*x+3] = 255
		}
	}
	return img
}

func clamp8(v float32) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v + 0.5)
}

// UI returns a flat user-interface-like NRGBA image: solid panels, thin rules,
// rounded buttons and bar charts, with a few anti-aliased edges.
func UI(w, h int, seed uint64) *image.NRGBA {
	r := rng(seed)
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	fill := func(rc image.Rectangle, c color.NRGBA) {
		rc = rc.Intersect(img.Rect)
		for y := rc.Min.Y; y < rc.Max.Y; y++ {
			for x := rc.Min.X; x < rc.Max.X; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	fill(img.Rect, color.NRGBA{245, 246, 248, 255})
	fill(image.Rect(0, 0, w, 48), color.NRGBA{32, 36, 48, 255})
	fill(image.Rect(0, 48, 200, h), color.NRGBA{232, 234, 238, 255})
	for i := 0; i < 400; i++ {
		x, y := 220+r.IntN(max(w-260, 1)), 70+r.IntN(max(h-100, 1))
		c := color.NRGBA{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), 255}
		fill(image.Rect(x, y, x+20+r.IntN(120), y+8+r.IntN(40)), c)
	}
	for y := 60; y < h; y += 24 {
		fill(image.Rect(210, y, w-20, y+1), color.NRGBA{200, 204, 212, 255})
	}
	// Anti-aliased discs.
	for i := 0; i < 40; i++ {
		cx, cy, rad := 220+r.IntN(max(w-260, 1)), 70+r.IntN(max(h-100, 1)), 6+r.IntN(30)
		c := color.NRGBA{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), 255}
		for y := cy - rad - 1; y <= cy+rad+1; y++ {
			for x := cx - rad - 1; x <= cx+rad+1; x++ {
				if !(image.Point{x, y}.In(img.Rect)) {
					continue
				}
				dx, dy := float64(x-cx), float64(y-cy)
				d := float64(rad) + 0.5 - sqrt(dx*dx+dy*dy)
				if d <= 0 {
					continue
				}
				a := uint8(255)
				if d < 1 {
					a = uint8(255 * d)
				}
				bg := img.NRGBAAt(x, y)
				img.SetNRGBA(x, y, color.NRGBA{mix(bg.R, c.R, a), mix(bg.G, c.G, a), mix(bg.B, c.B, a), 255})
			}
		}
	}
	return img
}

func sqrt(v float64) float64 {
	if v <= 0 {
		return 0
	}
	z := v
	for i := 0; i < 30; i++ {
		z = (z + v/z) / 2
	}
	return z
}

func mix(a, b, t uint8) uint8 { return uint8((int(a)*(255-int(t)) + int(b)*int(t) + 127) / 255) }

// Alpha returns a photographic NRGBA image whose alpha varies smoothly from
// transparent to opaque, with a hard-edged transparent hole.
func Alpha(w, h int, seed uint64) *image.NRGBA {
	p := Photo(w, h, seed)
	r := rng(seed + 1)
	fa := newField(r, w, h)
	img := image.NewNRGBA(p.Rect)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := y*img.Stride + 4*x
			a := fa.at(x, y)
			a = a*a*1.6 + 0.1
			if x > w/3 && x < w/2 && y > h/3 && y < h/2 {
				a = 0
			}
			img.Pix[o], img.Pix[o+1], img.Pix[o+2] = p.Pix[y*p.Stride+4*x], p.Pix[y*p.Stride+4*x+1], p.Pix[y*p.Stride+4*x+2]
			img.Pix[o+3] = clamp8(a * 255)
		}
	}
	return img
}

// Deep returns a 16-bit RGBA64 image: a photograph whose low byte carries
// real signal rather than a copy of the high byte.
func Deep(w, h int, seed uint64) *image.NRGBA64 {
	r := rng(seed)
	fr, fg, fb := newField(r, w, h), newField(r, w, h), newField(r, w, h)
	img := image.NewNRGBA64(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := y*img.Stride + 8*x
			n := float32(r.IntN(33)) - 16
			for i, f := range [3]*field{fr, fg, fb} {
				v := f.at(x, y)*65535 + n
				if v < 0 {
					v = 0
				}
				if v > 65535 {
					v = 65535
				}
				u := uint16(v)
				img.Pix[o+2*i], img.Pix[o+2*i+1] = uint8(u>>8), uint8(u)
			}
			img.Pix[o+6], img.Pix[o+7] = 0xff, 0xff
		}
	}
	return img
}

// Paletted returns a 256-colour image of the photograph, quantised to a fixed
// 6x7x6 colour cube plus grays, with ordered dithering.
func Paletted(w, h int, seed uint64) *image.Paletted {
	p := Photo(w, h, seed)
	pal := make(color.Palette, 0, 256)
	for r := 0; r < 6; r++ {
		for g := 0; g < 7; g++ {
			for b := 0; b < 6; b++ {
				pal = append(pal, color.RGBA{uint8(r * 51), uint8(g * 255 / 6), uint8(b * 51), 255})
			}
		}
	}
	for i := len(pal); i < 256; i++ {
		v := uint8((i - len(pal)) * 255 / (256 - len(pal)))
		pal = append(pal, color.RGBA{v, v, v, 255})
	}
	img := image.NewPaletted(p.Rect, pal)
	bayer := [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			t := (bayer[y&3][x&3] - 8) * 3
			c := p.Pix[y*p.Stride+4*x:]
			ir := clampInt((int(c[0])+t+25)/51, 0, 5)
			ig := clampInt((int(c[1])+t)*6/255+0, 0, 6)
			ib := clampInt((int(c[2])+t+25)/51, 0, 5)
			img.Pix[y*img.Stride+x] = uint8((ir*7+ig)*6 + ib)
		}
	}
	return img
}

func clampInt(v, lo, hi int) int { return min(max(v, lo), hi) }

// Gray returns an 8-bit gray photograph.
func Gray(w, h int, seed uint64) *image.Gray {
	p := Photo(w, h, seed)
	g := image.NewGray(p.Rect)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := p.Pix[y*p.Stride+4*x:]
			g.Pix[y*g.Stride+x] = uint8((299*int(c[0]) + 587*int(c[1]) + 114*int(c[2]) + 500) / 1000)
		}
	}
	return g
}

// Animation returns n paletted frames of a moving shape over a fixed
// background, for GIF.
func Animation(w, h, n int, seed uint64) []*image.Paletted {
	base := Paletted(w, h, seed)
	frames := make([]*image.Paletted, n)
	for i := range frames {
		f := image.NewPaletted(base.Rect, base.Palette)
		copy(f.Pix, base.Pix)
		cx, cy := w/4+i*(w/2)/max(n, 1), h/2
		for y := cy - h/6; y < cy+h/6; y++ {
			for x := cx - h/6; x < cx+h/6; x++ {
				if (x-cx)*(x-cx)+(y-cy)*(y-cy) < (h/6)*(h/6) && image.Pt(x, y).In(f.Rect) {
					f.Pix[y*f.Stride+x] = uint8(215 + i%40)
				}
			}
		}
		frames[i] = f
	}
	return frames
}

// Mixed returns n bytes that deflate like image data: runs, repeats and
// noise. Used for the raw compression rows.
func Mixed(n int, seed uint64) []byte {
	r := rng(seed)
	p := Photo(512, 512, seed)
	out := make([]byte, 0, n)
	for len(out) < n {
		switch r.IntN(3) {
		case 0:
			off := r.IntN(len(p.Pix) - 4096)
			out = append(out, p.Pix[off:off+1+r.IntN(4000)]...)
		case 1:
			v := byte(r.IntN(256))
			for i, k := 0, 1+r.IntN(300); i < k; i++ {
				out = append(out, v)
			}
		default:
			for i, k := 0, 1+r.IntN(200); i < k; i++ {
				out = append(out, byte(r.IntN(256)))
			}
		}
	}
	return out[:n]
}

// Filtered returns n bytes of Sub-filtered photograph scanlines, which is
// what a PNG encoder hands to deflate.
func Filtered(n int, seed uint64) []byte {
	p := Photo(1024, 1024, seed)
	out := make([]byte, 0, n)
	for len(out) < n {
		for y := 0; y < 1024 && len(out) < n; y++ {
			row := p.Pix[y*p.Stride : y*p.Stride+4096]
			out = append(out, 1)
			for i := range row {
				var l byte
				if i >= 4 {
					l = row[i-4]
				}
				out = append(out, row[i]-l)
			}
		}
	}
	return out[:n]
}
