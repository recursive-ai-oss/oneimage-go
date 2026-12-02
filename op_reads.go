package oneimage

// opReads lists, for each operation option, the operations (by [Op.Name])
// that read it. The doc comment of the option names the same operations; a test
// keeps the two in step. An option passed to any other operation is ignored.
var opReads = map[string][]string{
	"WithFilter":             {"resize", "thumbnail", "resize_into", "rotate", "affine", "perspective"},
	"WithFit":                {"resize", "thumbnail"},
	"WithAnchor":             {"resize", "thumbnail"},
	"WithUpscale":            {"resize", "thumbnail"},
	"WithKeepMetadata":       {"thumbnail"},
	"WithLinear":             {"resize", "thumbnail", "resize_into", "rotate", "affine", "perspective", "box_blur", "convolve", "gaussian_blur", "gaussian_sharpen", "sharpen", "composite", "fill", "channel_mixer", "flatten", "grayscale", "hue_saturation_lightness", "threshold", "brightness_contrast", "curves", "exposure", "gamma", "invert", "levels", "posterize"},
	"WithBackground":         {"resize", "thumbnail", "resize_into", "rotate", "affine", "perspective", "pad", "trim", "flatten"},
	"WithEdge":               {"rotate", "affine", "perspective", "pad", "box_blur", "convolve", "gaussian_blur", "gaussian_sharpen", "sharpen", "bokeh_blur", "detect_edges", "sobel"},
	"WithExpand":             {"rotate", "affine", "perspective"},
	"WithChannel":            {"levels", "curves"},
	"WithCurveInterpolation": {"curves"},
	"WithBrightnessMode":     {"brightness_contrast"},
	"WithPosterizeMode":      {"posterize"},
	"WithPerChannel":         {"threshold"},
	"WithSigmaY":             {"gaussian_blur"},
	"WithColors":             {"adaptive_threshold", "binary_dither"},
	"WithSyncChannels":       {"auto_level"},
	"WithGrayFormat":         {"grayscale"},
	"WithQuantizer":          {"quantize"},
	"WithQuantizeAlpha":      {"quantize"},
	"WithDither":             {"quantize"},
	"WithDitherScale":        {"quantize", "dither", "binary_dither"},
	"WithArea":               {"vignette", "glow"},
	"WithOpacity":            {"composite", "fill"},
	"WithBlend":              {"composite", "fill"},
	"WithComposition":        {"composite", "fill"},
	"WithMaskLuminance":      {"apply_mask"},
	"WithEqualization":       {"histogram_equalization"},
	"WithClipLimit":          {"histogram_equalization"},
	"WithEqualizeMethod":     {"histogram_equalization"},
}

// opConfigOf returns the option configuration an operation was built with,
// or nil for an operation that keeps none.
func opConfigOf(op Op) *opConfig {
	if h, ok := op.(interface{ options() *opConfig }); ok {
		return h.options()
	}
	return nil
}

// ignoredOptions names the options passed to op that its kind does not read,
// each once, in the order they were passed.
func ignoredOptions(op Op) []string {
	c := opConfigOf(op)
	if c == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, name := range c.setOpts {
		if seen[name] {
			continue
		}
		seen[name] = true
		reads, known := opReads[name]
		if !known {
			continue
		}
		ok := false
		for _, r := range reads {
			if r == op.Name() {
				ok = true
				break
			}
		}
		if !ok {
			out = append(out, name)
		}
	}
	return out
}
