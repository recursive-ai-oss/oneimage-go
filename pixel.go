package oneimage

import "fmt"

// SampleType is how one channel value is stored.
type SampleType uint8

// Sample types. Uint8 and Uint16 span 0..max of their size; Float16 holds
// IEEE 754 half-precision bits in a uint16; Float32 is nominally 0..1 but may
// leave that range for wide-gamut or HDR data.
const (
	Uint8 SampleType = iota + 1
	Uint16
	Float16
	Float32
)

// Bits returns the size of one sample in bits.
func (s SampleType) Bits() int {
	switch s {
	case Uint8:
		return 8
	case Uint16, Float16:
		return 16
	case Float32:
		return 32
	}
	return 0
}

// String returns the name of the SampleType, spelled as its text form and Parse function read it.
func (s SampleType) String() string {
	switch s {
	case Uint8:
		return "uint8"
	case Uint16:
		return "uint16"
	case Float16:
		return "float16"
	case Float32:
		return "float32"
	}
	return fmt.Sprintf("SampleType(%d)", uint8(s))
}

// ColorModel is what the channels of a pixel mean.
type ColorModel uint8

// Color models. Indexed (palette) images are not a Pixmap model: they are
// carried as [image.Paletted] (see [DecodeOptions.KeepIndexed]).
const (
	// Gray has one channel.
	Gray ColorModel = iota + 1
	// RGB has three channels: red, green, blue.
	RGB
	// CMYK has four channels. Ink amounts: 0 is no ink, the maximum is full ink.
	CMYK
	// Lab has three channels: L, a, b. Only Float32 holds it faithfully.
	Lab
)

// String returns the name of the ColorModel, spelled as its text form and Parse function read it.
func (m ColorModel) String() string {
	switch m {
	case Gray:
		return "gray"
	case RGB:
		return "rgb"
	case CMYK:
		return "cmyk"
	case Lab:
		return "lab"
	}
	return fmt.Sprintf("ColorModel(%d)", uint8(m))
}

// colorChannels returns the number of colour channels of the model.
func (m ColorModel) colorChannels() int {
	switch m {
	case Gray:
		return 1
	case RGB, Lab:
		return 3
	case CMYK:
		return 4
	}
	return 0
}

// AlphaMode says whether a pixel has an alpha channel and how colour relates
// to it.
type AlphaMode uint8

// Alpha modes. The alpha channel, when present, is the last channel.
const (
	// AlphaNone: no alpha channel; every pixel is opaque.
	AlphaNone AlphaMode = iota
	// AlphaStraight: colour channels are independent of alpha (what PNG,
	// WebP and TIFF unassociated alpha store).
	AlphaStraight
	// AlphaPremultiplied: colour channels are already multiplied by alpha
	// (what the standard library's image.RGBA holds). Ops compute in this form.
	AlphaPremultiplied
)

// String returns the name of the AlphaMode, spelled as its text form and Parse function read it.
func (a AlphaMode) String() string {
	switch a {
	case AlphaNone:
		return "none"
	case AlphaStraight:
		return "straight"
	case AlphaPremultiplied:
		return "premultiplied"
	}
	return fmt.Sprintf("AlphaMode(%d)", uint8(a))
}

// PixelFormat describes how a [Pixmap] stores a pixel: colour model, sample
// type and alpha mode. Channels are interleaved: colour channels first, then
// alpha.
type PixelFormat struct {
	// Model is the colour model: gray, RGB, CMYK or Lab.
	Model ColorModel
	// Sample is the type of one sample: 8 or 16-bit integer, half or single
	// float.
	Sample SampleType
	// Alpha says whether there is an alpha channel and whether the colour
	// channels are premultiplied by it.
	Alpha AlphaMode
}

// Common pixel formats. Alpha follows the standard library's naming: NRGBA
// formats hold straight (non-premultiplied) alpha, as PNG does, and RGBA
// formats hold premultiplied colour, as image.RGBA does. Gray has no such
// ambiguity in package image, so GrayAlpha formats keep one name and are
// straight.
var (
	// Gray8 is 8-bit gray without alpha.
	Gray8 = PixelFormat{Gray, Uint8, AlphaNone}
	// GrayAlpha8 is 8-bit gray with straight alpha.
	GrayAlpha8 = PixelFormat{Gray, Uint8, AlphaStraight}
	// RGB8 is 8-bit RGB without alpha.
	RGB8 = PixelFormat{RGB, Uint8, AlphaNone}
	// NRGBA8 is 8-bit RGB with straight alpha (image.NRGBA).
	NRGBA8 = PixelFormat{RGB, Uint8, AlphaStraight}
	// RGBA8 is 8-bit RGB with premultiplied alpha (image.RGBA).
	RGBA8 = PixelFormat{RGB, Uint8, AlphaPremultiplied}
	// Gray16 is 16-bit gray without alpha.
	Gray16 = PixelFormat{Gray, Uint16, AlphaNone}
	// GrayAlpha16 is 16-bit gray with straight alpha.
	GrayAlpha16 = PixelFormat{Gray, Uint16, AlphaStraight}
	// RGB16 is 16-bit RGB without alpha.
	RGB16 = PixelFormat{RGB, Uint16, AlphaNone}
	// NRGBA16 is 16-bit RGB with straight alpha (image.NRGBA64).
	NRGBA16 = PixelFormat{RGB, Uint16, AlphaStraight}
	// RGBA16 is 16-bit RGB with premultiplied alpha (image.RGBA64).
	RGBA16 = PixelFormat{RGB, Uint16, AlphaPremultiplied}
	// CMYK8 is 8-bit CMYK without alpha.
	CMYK8 = PixelFormat{CMYK, Uint8, AlphaNone}
	// NRGBAF32 is float32 RGB with straight alpha.
	NRGBAF32 = PixelFormat{RGB, Float32, AlphaStraight}
	// GrayF32 is float32 gray without alpha.
	GrayF32 = PixelFormat{Gray, Float32, AlphaNone}
)

// Channels returns the number of interleaved channels, alpha included.
func (f PixelFormat) Channels() int {
	n := f.Model.colorChannels()
	if f.Alpha != AlphaNone {
		n++
	}
	return n
}

// HasAlpha reports whether the format has an alpha channel.
func (f PixelFormat) HasAlpha() bool { return f.Alpha != AlphaNone }

// BitDepth returns the bits of one sample.
func (f PixelFormat) BitDepth() int { return f.Sample.Bits() }

// Valid reports whether the format is one a Pixmap can hold.
func (f PixelFormat) Valid() bool {
	if f.Model.colorChannels() == 0 || f.Sample.Bits() == 0 || f.Alpha > AlphaPremultiplied {
		return false
	}
	return true
}

// String returns the format as "model/sample" with the alpha mode, such as
// "rgb/uint8".
func (f PixelFormat) String() string {
	s := f.Model.String() + "/" + f.Sample.String()
	if f.Alpha != AlphaNone {
		s += "+alpha(" + f.Alpha.String() + ")"
	}
	return s
}
