package pdf

import (
	"errors"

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
	_ = set.Register("DCTDecode", onepdf.ImageDecoderFunc(decodeDCT))
	if cfg.jpx {
		_ = set.Register("JPXDecode", onepdf.ImageDecoderFunc(decodeJPX))
	}
	if cfg.jbig2 {
		_ = set.Register("JBIG2Decode", onepdf.ImageDecoderFunc(decodeJBIG2))
	}
	return set
}

// decodeDCT decodes a JPEG stream to the components as stored in the file, after
// the YCbCr or YCCK transform the file asks for (T.81, Adobe APP14). The PDF
// side applies /Decode, so Adobe's inverted CMYK is handed back inverted.
func decodeDCT(req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
	lim := oneimage.DefaultLimits()
	if req.MaxPixels > 0 {
		lim.MaxPixels = req.MaxPixels
	}
	img, err := oneimage.DecodeBytes(req.Data, oneimage.WithLimits(lim))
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
	return out, nil
}

// decodeJPX decodes a JPEG 2000 stream to its channels: the colour channels
// in the colour space the file states, then the opacity channel if there is
// one. Every channel is scaled to the full range of 8 or 16 bits.
func decodeJPX(req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
	lim := jpx.DefaultLimits()
	if req.MaxPixels > 0 {
		lim.MaxPixels = req.MaxPixels
	}
	img, err := jpx.Decode(req.Data, &jpx.Options{Limits: &lim})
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
	chans := append([]jpx.Channel(nil), colour...)
	if alpha != nil {
		chans = append(chans, *alpha)
	}
	for _, c := range chans {
		if c.Depth > 8 {
			deep = true
		}
	}
	n := img.Width * img.Height
	nc := len(chans)
	out := &onepdf.DecodedImage{Width: img.Width, Height: img.Height, Components: len(colour), HasAlpha: alpha != nil}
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

// decodeJBIG2 decodes an embedded JBIG2 stream (with the /JBIG2Globals stream
// if any) to one bit a pixel with 1 for black, as JBIG2 itself has it; the PDF
// side inverts it and applies /Decode and /ImageMask.
func decodeJBIG2(req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
	var lim *jbig2.Limits
	if req.MaxPixels > 0 {
		lim = &jbig2.Limits{MaxPagePixels: req.MaxPixels}
	}
	pg, err := jbig2.Decode(req.Data, req.Globals, lim)
	if err != nil {
		return nil, err
	}
	return &onepdf.DecodedImage{Width: pg.Width, Height: pg.Height, Components: 1, BitsPerComponent: 1, Samples: pg.Data}, nil
}
