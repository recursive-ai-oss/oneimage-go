package oneimage

// More common pixel formats, beside those in pixel.go.
var (
	// CMYK16 is 16-bit CMYK without alpha.
	CMYK16 = PixelFormat{CMYK, Uint16, AlphaNone}
	// LabF32 is CIE Lab (D50) in natural units (L 0 to 100) as float32.
	LabF32 = PixelFormat{Lab, Float32, AlphaNone}
	// RGBF32 is RGB as float32 without alpha.
	RGBF32 = PixelFormat{RGB, Float32, AlphaNone}
	// RGBAF16 is RGB with straight alpha as half floats.
	RGBAF16 = PixelFormat{RGB, Float16, AlphaStraight}
	// RGBAF32Premul is RGB with premultiplied alpha as float32.
	RGBAF32Premul = PixelFormat{RGB, Float32, AlphaPremultiplied}
)

// ColorChannels returns the number of colour channels, alpha excluded.
func (f PixelFormat) ColorChannels() int { return f.Model.colorChannels() }

// BytesPerSample returns the storage size of one sample: 1, 2 or 4.
func (f PixelFormat) BytesPerSample() int { return f.Sample.Bits() / 8 }

// BytesPerPixel returns the storage size of one pixel, alpha included.
func (f PixelFormat) BytesPerPixel() int { return f.Channels() * f.BytesPerSample() }
