package quant

import "math"

// Mapper finds the palette entry nearest to a colour (squared distance in
// RGB, the lowest index on ties). Lookups are memoised, so a Mapper is not safe
// for concurrent use.
type Mapper struct {
	pal   []RGB
	exact [1 << 14]struct {
		key uint32
		idx uint16
	}
	cell [1 << 15]int16 // 5-bit-per-channel cells, nearest to the cell centre; -1 empty
}

// NewMapper returns a Mapper for a palette of 1 to 256 colours.
func NewMapper(pal []RGB) *Mapper {
	m := &Mapper{pal: pal}
	for i := range m.cell {
		m.cell[i] = -1
	}
	return m
}

func (m *Mapper) search(r, g, b int) int {
	best, bd := 0, math.MaxInt
	for i, c := range m.pal {
		dr, dg, db := r-int(c[0]), g-int(c[1]), b-int(c[2])
		if d := dr*dr + dg*dg + db*db; d < bd {
			best, bd = i, d
			if d == 0 {
				break
			}
		}
	}
	return best
}

// Nearest returns the index of the palette colour closest to (r, g, b), each in
// 0..255.
func (m *Mapper) Nearest(r, g, b int) int {
	k := uint32(r)<<16 | uint32(g)<<8 | uint32(b)
	h := (k * 0x9E3779B1) >> 18
	e := &m.exact[h]
	if e.key == k+1 {
		return int(e.idx)
	}
	i := m.search(r, g, b)
	e.key, e.idx = k+1, uint16(i)
	return i
}

// NearestCoarse is Nearest at 5 bits per channel: the answer for the centre of
// the colour's cell. Error diffusion uses it on values that are already
// perturbed, where the last 3 bits carry no information.
func (m *Mapper) NearestCoarse(r, g, b int) int {
	k := r>>3<<10 | g>>3<<5 | b>>3
	if v := m.cell[k]; v >= 0 {
		return int(v)
	}
	i := m.search(r&^7|4, g&^7|4, b&^7|4)
	m.cell[k] = int16(i)
	return i
}

// Tap is one share of a pixel's error: the pixel at (+DX, +DY) receives
// W/Kernel.Den of it.
type Tap struct{ DX, DY, W int }

// Kernel is an error-diffusion filter.
type Kernel struct {
	Den  int
	Taps []Tap
}

// The classic error-diffusion kernels. Each is applied left to right, top to
// bottom.
var (
	FloydSteinberg    = Kernel{16, []Tap{{1, 0, 7}, {-1, 1, 3}, {0, 1, 5}, {1, 1, 1}}}
	Atkinson          = Kernel{8, []Tap{{1, 0, 1}, {2, 0, 1}, {-1, 1, 1}, {0, 1, 1}, {1, 1, 1}, {0, 2, 1}}}
	Burkes            = Kernel{32, []Tap{{1, 0, 8}, {2, 0, 4}, {-2, 1, 2}, {-1, 1, 4}, {0, 1, 8}, {1, 1, 4}, {2, 1, 2}}}
	JarvisJudiceNinke = Kernel{48, []Tap{{1, 0, 7}, {2, 0, 5},
		{-2, 1, 3}, {-1, 1, 5}, {0, 1, 7}, {1, 1, 5}, {2, 1, 3},
		{-2, 2, 1}, {-1, 2, 3}, {0, 2, 5}, {1, 2, 3}, {2, 2, 1}}}
	Stucki = Kernel{42, []Tap{{1, 0, 8}, {2, 0, 4},
		{-2, 1, 2}, {-1, 1, 4}, {0, 1, 8}, {1, 1, 4}, {2, 1, 2},
		{-2, 2, 1}, {-1, 2, 2}, {0, 2, 4}, {1, 2, 2}, {2, 2, 1}}}
	Sierra3 = Kernel{32, []Tap{{1, 0, 5}, {2, 0, 3},
		{-2, 1, 2}, {-1, 1, 4}, {0, 1, 5}, {1, 1, 4}, {2, 1, 2},
		{-1, 2, 2}, {0, 2, 3}, {1, 2, 2}}}
	Sierra2    = Kernel{16, []Tap{{1, 0, 4}, {2, 0, 3}, {-2, 1, 1}, {-1, 1, 2}, {0, 1, 3}, {1, 1, 2}, {2, 1, 1}}}
	SierraLite = Kernel{4, []Tap{{1, 0, 2}, {-1, 1, 1}, {0, 1, 1}}}
	// StevensonArce is laid out for the hexagonal grid it was designed for, so
	// its taps skip alternate columns.
	StevensonArce = Kernel{200, []Tap{{2, 0, 32},
		{-3, 1, 12}, {-1, 1, 26}, {1, 1, 30}, {3, 1, 16},
		{-2, 2, 12}, {0, 2, 26}, {2, 2, 12},
		{-3, 3, 5}, {-1, 3, 12}, {1, 3, 12}, {3, 3, 5}}}
)

func divRound(a, d int32) int32 {
	if a >= 0 {
		return (a + d/2) / d
	}
	return -((-a + d/2) / d)
}

// Diffuse maps the opaque pixels of an RGBA image (straight alpha, rows stride
// bytes apart) to palette indices, passing each pixel's error on to its
// neighbours with k. Pixels with alpha below OpaqueAlpha get index trans and
// neither take nor give error. out holds w*h indices.
func Diffuse(out, pix []uint8, stride, w, h int, m *Mapper, k *Kernel, trans uint8) {
	pad, rows := 0, 1
	for _, t := range k.Taps {
		if t.DX > pad {
			pad = t.DX
		}
		if -t.DX > pad {
			pad = -t.DX
		}
		if t.DY+1 > rows {
			rows = t.DY + 1
		}
	}
	rw := 3 * (w + 2*pad)
	errs := make([]int32, rows*rw)
	den := int32(k.Den)
	for y := 0; y < h; y++ {
		cur := errs[(y%rows)*rw : (y%rows+1)*rw]
		src := pix[y*stride : y*stride+4*w]
		dst := out[y*w : y*w+w]
		for x := 0; x < w; x++ {
			if src[4*x+3] < OpaqueAlpha {
				dst[x] = trans
				continue
			}
			e := cur[3*(x+pad):]
			r := clamp8(int(src[4*x]) + int(divRound(e[0], den)))
			g := clamp8(int(src[4*x+1]) + int(divRound(e[1], den)))
			b := clamp8(int(src[4*x+2]) + int(divRound(e[2], den)))
			i := m.NearestCoarse(r, g, b)
			dst[x] = uint8(i)
			c := m.pal[i]
			er, eg, eb := int32(r)-int32(c[0]), int32(g)-int32(c[1]), int32(b)-int32(c[2])
			if er == 0 && eg == 0 && eb == 0 {
				continue
			}
			for _, t := range k.Taps {
				if x+t.DX < 0 || x+t.DX >= w || y+t.DY >= h {
					continue
				}
				row := errs[((y+t.DY)%rows)*rw:]
				o := 3 * (x + t.DX + pad)
				w32 := int32(t.W)
				row[o] += er * w32
				row[o+1] += eg * w32
				row[o+2] += eb * w32
			}
		}
		// Row y is finished: recycle its buffer for row y+rows.
		clear(cur)
	}
}

func clamp8(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

// Bayer returns the n by n ordered-dither threshold matrix (n a power of two
// from 2 to 16) with entries 0..n*n-1.
func Bayer(n int) []uint8 {
	b := []uint8{0, 2, 3, 1}
	for s := 2; s < n; s *= 2 {
		nb := make([]uint8, 4*s*s)
		for y := 0; y < s; y++ {
			for x := 0; x < s; x++ {
				v := b[y*s+x] * 4
				nb[y*2*s+x] = v
				nb[y*2*s+x+s] = v + 2
				nb[(y+s)*2*s+x] = v + 3
				nb[(y+s)*2*s+x+s] = v + 1
			}
		}
		b = nb
	}
	return b
}

// Ordered3x3 is the 3 by 3 threshold matrix.
var Ordered3x3 = []uint8{0, 7, 3, 6, 5, 2, 4, 1, 8}

// Spread estimates the per-channel distance between neighbouring palette
// colours: the mean distance from each colour to its nearest other colour,
// divided by the square root of 3. Ordered dithering perturbs by about this
// much, so the pattern hops between neighbours without reaching past them.
func Spread(pal []RGB) int {
	if len(pal) < 2 {
		return 0
	}
	var sum float64
	for i, a := range pal {
		best := math.MaxInt
		for j, b := range pal {
			if i == j {
				continue
			}
			dr, dg, db := int(a[0])-int(b[0]), int(a[1])-int(b[1]), int(a[2])-int(b[2])
			if d := dr*dr + dg*dg + db*db; d < best {
				best = d
			}
		}
		sum += math.Sqrt(float64(best))
	}
	s := int(math.Round(sum / float64(len(pal)) / math.Sqrt(3)))
	if s < 1 {
		s = 1
	}
	if s > 128 {
		s = 128
	}
	return s
}

// Ordered maps the opaque pixels of an RGBA image to palette indices by
// adding the threshold matrix (n by n, entries 0..n*n-1, tiled from the image's
// top left corner) scaled to +-spread/2 to each channel before the nearest-
// colour search. Transparent pixels get index trans.
func Ordered(out, pix []uint8, stride, w, h int, m *Mapper, matrix []uint8, n, spread int, trans uint8) {
	nn := n * n
	for y := 0; y < h; y++ {
		src := pix[y*stride : y*stride+4*w]
		dst := out[y*w : y*w+w]
		for x := 0; x < w; x++ {
			if src[4*x+3] < OpaqueAlpha {
				dst[x] = trans
				continue
			}
			t := int(matrix[(y%n)*n+x%n])
			off := (2*t + 1 - nn) * spread / (2 * nn)
			dst[x] = uint8(m.Nearest(clamp8(int(src[4*x])+off), clamp8(int(src[4*x+1])+off), clamp8(int(src[4*x+2])+off)))
		}
	}
}

// Nearest maps the opaque pixels of an RGBA image to their nearest palette
// colours without dithering. Transparent pixels get index trans.
func Nearest(out, pix []uint8, stride, w, h int, m *Mapper, trans uint8) {
	for y := 0; y < h; y++ {
		src := pix[y*stride : y*stride+4*w]
		dst := out[y*w : y*w+w]
		for x := 0; x < w; x++ {
			if src[4*x+3] < OpaqueAlpha {
				dst[x] = trans
				continue
			}
			dst[x] = uint8(m.Nearest(int(src[4*x]), int(src[4*x+1]), int(src[4*x+2])))
		}
	}
}
