package oneimage

import "recursiveai.org/go/oneimage/internal/quant"

// Dither selects how an encoder that reduces colours spreads the difference
// between an image and its palette. The error-diffusion kernels push each
// pixel's error onto the pixels after it, left to right and top to bottom;
// the ordered dithers add a fixed threshold pattern before choosing the nearest
// palette colour. All are deterministic.
type Dither uint8

// Dithers.
const (
	// DitherDefault is the zero value and means "the call's own default",
	// which differs by use: [DitherNone] for [Quantize] and Floyd–Steinberg
	// for [GIFOptions], [DitherToPalette] and [BinaryDither].
	DitherDefault Dither = iota
	// DitherNone maps every pixel to its nearest palette colour.
	DitherNone
	DitherFloydSteinberg
	DitherAtkinson
	DitherBurkes
	DitherJarvisJudiceNinke
	DitherSierra2
	DitherSierra3
	DitherSierraLite
	DitherStevensonArce
	DitherStucki
	// DitherBayer2x2 to DitherBayer16x16 are ordered dithers with Bayer's
	// recursive threshold matrices.
	DitherBayer2x2
	DitherBayer4x4
	DitherBayer8x8
	DitherBayer16x16
	// DitherOrdered3x3 is an ordered dither with a 3 by 3 matrix.
	DitherOrdered3x3
)

var ditherNames = [...]string{
	"default", "none", "floyd-steinberg", "atkinson", "burkes", "jarvis-judice-ninke",
	"sierra2", "sierra3", "sierra-lite", "stevenson-arce", "stucki",
	"bayer2x2", "bayer4x4", "bayer8x8", "bayer16x16", "ordered3x3",
}

// String returns the dither's name as the options of other tools spell it
// ("floyd-steinberg", "bayer8x8", ...).
func (d Dither) String() string {
	if int(d) < len(ditherNames) {
		return ditherNames[d]
	}
	return "Dither(" + itoa(int(d)) + ")"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Valid reports whether d is one of the defined dithers.
func (d Dither) Valid() bool { return int(d) < len(ditherNames) }

// Quantizer selects how an encoder chooses a palette for an image that has more
// colours than fit.
type Quantizer uint8

// Quantizers.
const (
	// QuantizerWu minimises variance over a colour histogram (Xiaolin Wu's
	// method). It is the default.
	QuantizerWu Quantizer = iota
	// QuantizerOctree merges the least-used leaves of a colour tree.
	QuantizerOctree
	// QuantizerWebSafe uses the 139 distinct CSS Color 4 named colours,
	// whatever the image holds.
	QuantizerWebSafe
	// QuantizerWerner uses a fixed palette of 110 colours in the manner of
	// Werner's Nomenclature of Colours.
	QuantizerWerner
)

// String returns the quantizer's name.
func (q Quantizer) String() string {
	switch q {
	case QuantizerWu:
		return "wu"
	case QuantizerOctree:
		return "octree"
	case QuantizerWebSafe:
		return "web-safe"
	case QuantizerWerner:
		return "werner"
	}
	return "Quantizer(" + itoa(int(q)) + ")"
}

// fixedPalette returns the palette of a fixed-palette quantizer, or nil.
func (q Quantizer) fixedPalette() []quant.RGB {
	switch q {
	case QuantizerWebSafe:
		return quant.CSS()
	case QuantizerWerner:
		return quant.Werner()
	}
	return nil
}

// ditherIndices maps the pixels of an RGBA buffer to palette indices with
// dither d. Pixels that are not opaque get trans.
func ditherIndices(out, pix []uint8, stride, w, h int, pal []quant.RGB, d Dither, trans uint8) {
	m := quant.NewMapper(pal)
	if d == DitherDefault {
		d = DitherFloydSteinberg
	}
	var k *quant.Kernel
	switch d {
	case DitherNone:
		quant.Nearest(out, pix, stride, w, h, m, trans)
		return
	case DitherFloydSteinberg:
		k = &quant.FloydSteinberg
	case DitherAtkinson:
		k = &quant.Atkinson
	case DitherBurkes:
		k = &quant.Burkes
	case DitherJarvisJudiceNinke:
		k = &quant.JarvisJudiceNinke
	case DitherSierra2:
		k = &quant.Sierra2
	case DitherSierra3:
		k = &quant.Sierra3
	case DitherSierraLite:
		k = &quant.SierraLite
	case DitherStevensonArce:
		k = &quant.StevensonArce
	case DitherStucki:
		k = &quant.Stucki
	}
	if k != nil {
		quant.Diffuse(out, pix, stride, w, h, m, k, trans)
		return
	}
	n := 3
	matrix := quant.Ordered3x3
	switch d {
	case DitherBayer2x2:
		n, matrix = 2, quant.Bayer(2)
	case DitherBayer4x4:
		n, matrix = 4, quant.Bayer(4)
	case DitherBayer8x8:
		n, matrix = 8, quant.Bayer(8)
	case DitherBayer16x16:
		n, matrix = 16, quant.Bayer(16)
	}
	quant.Ordered(out, pix, stride, w, h, m, matrix, n, quant.Spread(pal), trans)
}
