package pdf

import (
	"context"
	"errors"
	"image"

	"recursiveai.org/go/onepdf"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/jbig2"
	"recursiveai.org/go/oneimage/internal/jpx"
)

// imageDecoders returns the codec set a document is opened with: JPEG always,
// JPEG 2000 and JBIG2 unless switched off. The set belongs to the document, so
// documents opened with different switches never affect each other (nor the
// process-wide default set of onepdf).
func imageDecoders(cfg *config) *onepdf.ImageDecoders {
	set := onepdf.NewImageDecoders()
	_ = set.Register("DCTDecode", ctxDecoder(decodeDCTContext))
	if cfg.jpx {
		_ = set.Register("JPXDecode", ctxDecoder(decodeJPXContext))
	}
	if cfg.jbig2 {
		_ = set.Register("JBIG2Decode", ctxDecoder(decodeJBIG2Context))
	}
	return set
}

// ctxDecoder adapts a decode function that takes a context to the reader's
// decoder interfaces. The reader calls DecodeImageContext with the render's
// context, so cancelling it stops a long decode; DecodeImage is the same
// decode without cancellation.
type ctxDecoder func(ctx context.Context, req *onepdf.ImageRequest) (*onepdf.DecodedImage, error)

func (f ctxDecoder) DecodeImage(req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
	return f(context.Background(), req)
}

func (f ctxDecoder) DecodeImageContext(ctx context.Context, req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
	return f(ctx, req)
}

// decodeJPX is decodeJPXContext without cancellation.
func decodeJPX(req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
	return decodeJPXContext(context.Background(), req)
}

// decodeDCTContext decodes a JPEG stream to the components as stored in the file, after
// the YCbCr or YCCK transform the file asks for (T.81, Adobe APP14). The PDF
// side applies /Decode, so Adobe's inverted CMYK is handed back inverted.
func decodeDCTContext(ctx context.Context, req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
	lim := oneimage.DefaultLimits()
	if req.MaxPixels > 0 {
		lim.MaxPixels = req.MaxPixels
	}
	img, err := oneimage.DecodeBytesContext(ctx, req.Data, oneimage.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	pm, err := img.Frames[0].Pixmap()
	if err != nil {
		return nil, err
	}
	var adobe *uint8
	if info, ok := img.Details.(*oneimage.JPEGInfo); ok {
		adobe = info.AdobeTransform
	}
	out := &onepdf.DecodedImage{Width: pm.Rect.Dx(), Height: pm.Rect.Dy()}
	if adobe != nil {
		out.HasAdobe, out.AdobeTransform = true, int(*adobe)
	}
	ch := pm.Format.Channels()
	out.Components = ch
	var jinfo *oneimage.JPEGInfo
	if info, ok := img.Details.(*oneimage.JPEGInfo); ok {
		jinfo = info
	}
	w := out.Width * ch
	switch {
	case pm.Pix8 != nil:
		out.BitsPerComponent = 8
		out.Samples = make([]byte, 0, w*out.Height)
		for y := pm.Rect.Min.Y; y < pm.Rect.Max.Y; y++ {
			out.Samples = append(out.Samples, pm.Row8(y)[:w]...)
		}
		if ch == 4 && adobe != nil {
			for i := range out.Samples {
				out.Samples[i] = 255 - out.Samples[i]
			}
		}
	case pm.Pix16 != nil:
		out.BitsPerComponent = 16
		out.Samples = make([]byte, 0, 2*w*out.Height)
		for y := pm.Rect.Min.Y; y < pm.Rect.Max.Y; y++ {
			for _, v := range pm.Row16(y)[:w] {
				if ch == 4 && adobe != nil {
					v = 0xffff - v
				}
				out.Samples = append(out.Samples, byte(v>>8), byte(v))
			}
		}
	default:
		return nil, errors.New("pdf: unexpected JPEG sample type")
	}
	dctApplyColorTransform(jinfo, req.ColorTransform, out)
	return out, nil
}

// dctApplyColorTransform makes the components follow the /ColorTransform of
// the filter's parameters (ISO 32000-2 7.4.8). The JPEG decoder has already
// converted by the file's own markers; an Adobe marker decides alone (the
// parameter is then ignored), so only a file without one can disagree. Such a
// file is YCbCr when /ColorTransform says 1 (default for three components)
// and YCCK for four components when it says 1 (default 0), whatever JFIF or
// component names suggested to the decoder. The conversion is undone or done
// here with the JFIF (T.871) equations, so a component set is off by at most
// one level from what a decoder told the same thing would give.
func dctApplyColorTransform(info *oneimage.JPEGInfo, ct int, out *onepdf.DecodedImage) {
	if info == nil || info.AdobeTransform != nil || out.BitsPerComponent == 1 {
		return
	}
	n := len(info.Components)
	if n != out.Components {
		return
	}
	switch n {
	case 3:
		// What the decoder did: YCbCr unless the component names spell RGB
		// and no JFIF segment says otherwise.
		did := info.JFIF != nil || !(info.Components[0].ID == 'R' && info.Components[1].ID == 'G' && info.Components[2].ID == 'B')
		want := ct != 0
		switch {
		case did && !want:
			dctConvert(out, 3, dctRGBToYCC)
		case !did && want:
			dctConvert(out, 3, dctYCCToRGB)
		}
	case 4:
		// Without an Adobe marker the decoder leaves four components alone.
		if ct == 1 {
			dctConvert(out, 4, dctYCCKToCMYK)
		}
	}
}

// dctConvert applies f to every pixel of out, whose samples are 8 bits or
// 16 bits big-endian. f works on values scaled to 0..255.
func dctConvert(out *onepdf.DecodedImage, ch int, f func(px []int32)) {
	px := make([]int32, ch)
	if out.BitsPerComponent == 16 {
		for i := 0; i+2*ch <= len(out.Samples); i += 2 * ch {
			for k := 0; k < ch; k++ {
				px[k] = int32(out.Samples[i+2*k])<<8 | int32(out.Samples[i+2*k+1])
			}
			dctWide(px, f)
			for k := 0; k < ch; k++ {
				out.Samples[i+2*k], out.Samples[i+2*k+1] = byte(px[k]>>8), byte(px[k])
			}
		}
		return
	}
	for i := 0; i+ch <= len(out.Samples); i += ch {
		for k := 0; k < ch; k++ {
			px[k] = int32(out.Samples[i+k])
		}
		f(px)
		for k := 0; k < ch; k++ {
			out.Samples[i+k] = byte(px[k])
		}
	}
}

// dctWide runs an 8-bit conversion on 16-bit samples by scaling around it.
func dctWide(px []int32, f func(px []int32)) {
	var hi [4]int32
	for k, v := range px {
		hi[k] = v & 0xff
		px[k] = v >> 8
	}
	f(px)
	for k := range px {
		px[k] = px[k]<<8 | hi[k]
	}
}

func dctClamp(v int32) int32 { return min(max(v, 0), 255) }

// dctYCCToRGB is the JFIF YCbCr to RGB transform (T.871 7), in 16.16 fixed point.
func dctYCCToRGB(p []int32) {
	y, cb, cr := p[0], p[1]-128, p[2]-128
	p[0] = dctClamp(y + (91881*cr+32768)>>16)
	p[1] = dctClamp(y - (22554*cb+46802*cr+32768)>>16)
	p[2] = dctClamp(y + (116130*cb+32768)>>16)
}

// dctRGBToYCC is the inverse, RGB to YCbCr (T.871 7).
func dctRGBToYCC(p []int32) {
	r, g, b := p[0], p[1], p[2]
	p[0] = dctClamp((19595*r + 38470*g + 7471*b + 32768) >> 16)
	p[1] = dctClamp((-11059*r - 21709*g + 32768*b + 128<<16 + 32768) >> 16)
	p[2] = dctClamp((32768*r - 27439*g - 5329*b + 128<<16 + 32768) >> 16)
}

// dctYCCKToCMYK turns YCCK into the CMYK a decoder hands back for an Adobe
// file: the colour part is YCbCr turned into RGB and then complemented, K is
// kept.
func dctYCCKToCMYK(p []int32) {
	dctYCCToRGB(p[:3])
	p[0], p[1], p[2] = 255-p[0], 255-p[1], 255-p[2]
}

// jpxMaxPixels is the most pixels a JPEG 2000 image is decoded to; a larger
// one is decoded at a reduced resolution (each dropped wavelet level halves
// both sides), so a page image never costs more than this.
var jpxMaxPixels int64 = 1 << 26

// decodeJPXContext decodes a JPEG 2000 stream to its channels: the colour channels
// in the colour space the file states, then the opacity channel if there is
// one. A profile the file embeds cannot be handed to the reader, so colour
// described by one is converted to sRGB (RGB and CMYK) or gray here. An image
// of more than 2^26 pixels is decoded at a reduced resolution. Every channel
// is scaled to the full range of 8 or 16 bits.
func decodeJPXContext(ctx context.Context, req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
	lim := jpx.DefaultLimits()
	if req.MaxPixels > 0 {
		lim.MaxPixels = req.MaxPixels
	}
	opts := &jpx.Options{Limits: &lim, Context: ctx}
	if info, err := jpx.Identify(req.Data, &lim); err == nil {
		// A target size lets the wavelet levels beyond it go undecoded; the
		// image stays at least as large as the target on every side given.
		if req.TargetWidth > 0 || req.TargetHeight > 0 {
			for opts.Reduce < info.MaxReduce &&
				jpxCeilShift(info.Width, opts.Reduce+1) >= req.TargetWidth &&
				jpxCeilShift(info.Height, opts.Reduce+1) >= req.TargetHeight {
				opts.Reduce++
			}
		}
		for int64(jpxCeilShift(info.Width, opts.Reduce))*int64(jpxCeilShift(info.Height, opts.Reduce)) > jpxMaxPixels && opts.Reduce < info.MaxReduce {
			opts.Reduce++
		}
	}
	img, err := jpx.Decode(req.Data, opts)
	if err != nil {
		return nil, err
	}
	var colour []jpx.Channel
	var alpha *jpx.Channel
	for i := range img.Channels {
		c := &img.Channels[i]
		switch c.Kind {
		case jpx.ChannelColor:
			colour = append(colour, *c)
		case jpx.ChannelAlpha, jpx.ChannelPremultipliedAlpha:
			if alpha == nil {
				alpha = c
			}
		}
	}
	if len(colour) == 0 || img.Width <= 0 || img.Height <= 0 {
		return nil, errors.New("pdf: JPEG 2000 image without colour channels")
	}
	deep := false
	for _, c := range colour {
		deep = deep || c.Depth > 8
	}
	if alpha != nil && alpha.Depth > 8 {
		deep = true
	}
	space := jpxSpace(img, len(colour))
	if space == nil && img.ColorSpace == jpx.ColorICC {
		// The reader cannot use the profile (unreadable, or not matching the
		// channels), so the colour is converted here as far as it can be.
		if conv := jpxConvertICC(img, colour); conv != nil {
			colour = conv
		}
	}
	chans := append([]jpx.Channel(nil), colour...)
	if alpha != nil {
		chans = append(chans, *alpha)
	}
	n := img.Width * img.Height
	nc := len(chans)
	out := &onepdf.DecodedImage{Width: img.Width, Height: img.Height, Components: len(colour), HasAlpha: alpha != nil, Space: space}
	if deep {
		out.BitsPerComponent = 16
		out.Samples = make([]byte, 2*n*nc)
	} else {
		out.BitsPerComponent = 8
		out.Samples = make([]byte, n*nc)
	}
	for k, c := range chans {
		maxv := uint32(1)<<uint(min(c.Depth, 16)) - 1
		for i := 0; i < n && i < len(c.Pix); i++ {
			v := uint32(c.Pix[i])
			if deep {
				v = (v*65535 + maxv/2) / maxv
				o := 2 * (i*nc + k)
				out.Samples[o], out.Samples[o+1] = byte(v>>8), byte(v)
			} else {
				out.Samples[i*nc+k] = byte((v*255 + maxv/2) / maxv)
			}
		}
	}
	return out, nil
}

// jpxSpace is the colour space the codestream's colour specification box
// states (T.800 I.5.3.3), for the reader to use when the image dictionary has
// no /ColorSpace (ISO 32000-2 8.9.5.3): an enumerated sRGB, greyscale or CMYK
// space, or the embedded ICC profile as an ICCBased space. sYCC arrives here
// already converted to RGB by the decoder and counts as sRGB. Nil when the file
// states none, or one the reader cannot take for these channels.
func jpxSpace(img *jpx.Image, colour int) *onepdf.ImageSpace {
	var sp onepdf.ImageSpace
	var ok bool
	switch img.ColorSpace {
	case jpx.ColorSRGB:
		sp, ok = onepdf.JPXImageSpace(1, 16, nil, colour)
	case jpx.ColorGray:
		sp, ok = onepdf.JPXImageSpace(1, 17, nil, colour)
	case jpx.ColorCMYK:
		sp, ok = onepdf.JPXImageSpace(1, 12, nil, colour)
	case jpx.ColorICC:
		sp, ok = onepdf.JPXImageSpace(2, 0, img.ICC, colour)
	}
	if !ok {
		return nil
	}
	return &sp
}

// jpxConvertICC converts the colour channels from the colour space of the
// embedded profile to sRGB (RGB and CMYK profiles) or gray, as 16-bit
// channels. It returns nil when the profile cannot be used (unreadable, a
// colour model the channels do not match, or an input of unequal planes), so
// the channels are then passed on as they are.
func jpxConvertICC(img *jpx.Image, colour []jpx.Channel) []jpx.Channel {
	prof, err := oneimage.ParseProfile(img.ICC)
	if err != nil {
		return nil
	}
	var f oneimage.PixelFormat
	var dst *oneimage.Profile
	switch prof.Model() {
	case oneimage.Gray:
		f, dst = oneimage.Gray16, oneimage.DefaultProfile(oneimage.Gray)
	case oneimage.RGB:
		f, dst = oneimage.RGB16, oneimage.SRGB()
	case oneimage.CMYK:
		f, dst = oneimage.CMYK16, oneimage.SRGB()
	default:
		return nil
	}
	n := img.Width * img.Height
	if len(colour) != f.Channels() {
		return nil
	}
	for _, c := range colour {
		if len(c.Pix) < n || c.Depth < 1 || c.Depth > 16 {
			return nil
		}
	}
	pm := oneimage.NewPixmap(image.Rect(0, 0, img.Width, img.Height), f)
	nc := len(colour)
	for k, c := range colour {
		maxv := uint32(1)<<uint(c.Depth) - 1
		for i := 0; i < n; i++ {
			pm.Pix16[i*nc+k] = uint16((uint32(c.Pix[i])*65535 + maxv/2) / maxv)
		}
	}
	res, err := pm.ConvertColor(prof, dst)
	if err != nil || res.Pix16 == nil {
		return nil
	}
	oc := res.Format.Channels()
	out := make([]jpx.Channel, oc)
	for k := range out {
		pix := make([]uint16, n)
		for i := range pix {
			pix[i] = res.Pix16[i*oc+k]
		}
		out[k] = jpx.Channel{Depth: 16, Kind: jpx.ChannelColor, Pix: pix}
	}
	return out
}

// jpxCeilShift is v halved r times, rounding up as the wavelet grid does.
func jpxCeilShift(v, r int) int { return (v + 1<<uint(r) - 1) >> uint(r) }

// decodeJBIG2Context decodes an embedded JBIG2 stream (with the /JBIG2Globals stream
// if any) to one bit a pixel with 1 for black, as JBIG2 itself has it; the PDF
// side inverts it and applies /Decode and /ImageMask.
func decodeJBIG2Context(ctx context.Context, req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
	lim := &jbig2.Limits{Context: ctx}
	if req.MaxPixels > 0 {
		lim.MaxPagePixels = req.MaxPixels
	}
	pg, err := jbig2.Decode(req.Data, req.Globals, lim)
	if err != nil {
		return nil, err
	}
	return &onepdf.DecodedImage{Width: pg.Width, Height: pg.Height, Components: 1, BitsPerComponent: 1, Samples: pg.Data}, nil
}
