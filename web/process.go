package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"io/fs"
	"strings"
	"time"

	"recursiveai.org/go/oneimage"
)

// processed is one encoded result.
type processed struct {
	data        []byte
	contentType string
}

var webContentTypes = map[string]string{
	"jpeg": "image/jpeg", "png": "image/png", "webp": "image/webp", "gif": "image/gif", "bmp": "image/bmp",
}

// produce makes the result for a request: it waits for a processing slot,
// reads the source, runs the pipeline and stores the result in the cache.
func (p *Processor) produce(ctx context.Context, path string, src Source, hash string, c Commands, canonical string) (*processed, error) {
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	start := time.Now()
	data, err := p.readSource(ctx, src)
	if err != nil {
		return nil, err
	}
	out, format, err := p.render(ctx, data, c)
	if err != nil {
		return nil, err
	}
	res := &processed{data: out, contentType: webContentTypes[format]}
	if p.cache != nil {
		e := CacheEntry{ContentType: res.contentType, Data: out, SourceModTime: src.ModTime, SourceSize: src.Size, Created: p.now()}
		if err := p.cache.Set(ctx, hash, e); err != nil {
			p.logErr(err) // the response is still served
		}
	}
	if p.doneHook != nil {
		p.doneHook(Processed{Path: path, Commands: c, Canonical: canonical, Format: format, Bytes: len(out), Duration: time.Since(start)})
	}
	return res, nil
}

// readSource reads at most MaxSourceBytes of the source.
func (p *Processor) readSource(ctx context.Context, src Source) ([]byte, error) {
	if src.Open == nil {
		return nil, &statusError{502, errors.New("web: provider returned a source without Open")}
	}
	rc, err := src.Open(ctx)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &statusError{404, err}
		}
		return nil, &statusError{502, err}
	}
	defer rc.Close()
	var buf bytes.Buffer
	if src.Size > 0 && src.Size <= p.maxSource {
		buf.Grow(int(src.Size) + 1)
	}
	n, err := io.Copy(&buf, io.LimitReader(rc, p.maxSource+1))
	if err != nil {
		return nil, &statusError{502, err}
	}
	if n > p.maxSource {
		return nil, &statusError{413, fmt.Errorf("web: source over %d bytes", p.maxSource)}
	}
	return buf.Bytes(), nil
}

// plan is where the commands send a source of a given size.
type webPlan struct {
	scaledW, scaledH int // size after scaling, before any crop or padding
	outW, outH       int // size of the result frame
	crop, pad        bool
}

func (p *Processor) plan(sw, sh int, c Commands) (webPlan, error) {
	pl := webPlan{scaledW: sw, scaledH: sh, outW: sw, outH: sh}
	if c.Width == 0 && c.Height == 0 {
		return pl, nil
	}
	w, h, err := oneimage.ResizeSize(sw, sh, c.Width, c.Height, c.Fit, c.Upscale)
	if err != nil {
		return pl, &statusError{422, err}
	}
	pl.scaledW, pl.scaledH, pl.outW, pl.outH = w, h, w, h
	if c.Width > 0 && c.Height > 0 {
		switch c.Fit {
		case oneimage.FitCover:
			pl.crop = true
			pl.outW, pl.outH = min(c.Width, w), min(c.Height, h)
		case oneimage.FitPad:
			pl.pad = true
			pl.outW, pl.outH = c.Width, c.Height
		}
	}
	return pl, nil
}

// render runs the pipeline on the source bytes and returns the encoded image
// and its format name.
func (p *Processor) render(ctx context.Context, data []byte, c Commands) ([]byte, string, error) {
	lim := p.srcLimits
	ropts := []oneimage.DecodeOption{oneimage.WithLimits(lim)}
	detect := oneimage.Detect
	if p.registry != nil {
		ropts = append(ropts, oneimage.WithRegistry(p.registry))
		detect = p.registry.Detect
	}
	info, err := oneimage.IdentifyBytes(data, ropts...)
	if err != nil {
		return nil, "", decodeFailure(err)
	}
	ow, oh := info.Width, info.Height
	if c.AutoOrient && info.Metadata.EffectiveOrientation() >= 5 {
		ow, oh = oh, ow
	}
	pl, err := p.plan(ow, oh, c)
	if err != nil {
		return nil, "", err
	}
	// The limits bound the result, not just what was asked for.
	frames := max(info.NumFrames, 1)
	if pl.outW > p.maxWidth || pl.outH > p.maxHeight || int64(pl.outW)*int64(pl.outH) > p.maxPixels ||
		int64(pl.outW)*int64(pl.outH)*int64(frames) > lim.MaxTotalPixels {
		return nil, "", &statusError{400, errors.New("web: result over the size limits")}
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}

	target := c.Format
	if target == "" {
		target = "png"
		if p.allowed[info.Format] {
			target = info.Format
		}
	}

	// Decode at 1/2, 1/4 or 1/8 size where the format can and the result
	// stays covered, so a large photograph is never decoded in full.
	scale := 1
	if (c.Width > 0 || c.Height > 0) && !(c.Fit == oneimage.FitCover && c.Anchor == oneimage.AnchorSmart && !c.HasFocus) {
		if f, ok := detect(data); ok && f.Decoder != nil && f.Decoder.Capabilities()&oneimage.CapScale != 0 {
			for _, n := range [...]int{8, 4, 2} {
				if ow/n >= pl.scaledW && oh/n >= pl.scaledH {
					scale = n
					break
				}
			}
		}
	}
	dopts := append(ropts, oneimage.WithAutoOrient(c.AutoOrient))
	if scale > 1 {
		dopts = append(dopts, oneimage.WithScale(scale))
	}
	img, err := oneimage.DecodeBytes(data, dopts...)
	if err != nil {
		return nil, "", decodeFailure(err)
	}

	bg := color.NRGBA{}
	if c.HasBackground {
		bg = c.Background
	}
	common := []oneimage.OpOption{oneimage.WithFilter(c.Filter), oneimage.WithLinear(true)}
	var ops []oneimage.Op
	switch {
	case c.Width == 0 && c.Height == 0:
	case scale == 1 && !c.HasFocus:
		ropts := append(common, oneimage.WithFit(c.Fit), oneimage.WithAnchor(c.Anchor), oneimage.WithUpscale(c.Upscale),
			oneimage.WithBackground(bg))
		ops = append(ops, oneimage.Resize(c.Width, c.Height, ropts...))
	default:
		// Scale to the size the full image would have had, then place it.
		sopts := append(common, oneimage.WithFit(oneimage.FitStretch), oneimage.WithUpscale(true))
		ops = append(ops, oneimage.Resize(pl.scaledW, pl.scaledH, sopts...))
		switch {
		case pl.crop:
			bw, bh := pl.outW, pl.outH
			var ox, oy int
			if c.HasFocus {
				ox = webFocusOffset(c.FocusX, pl.scaledW, bw)
				oy = webFocusOffset(c.FocusY, pl.scaledH, bh)
			} else {
				ox, oy = webAnchorOffset(c.Anchor, pl.scaledW-bw, pl.scaledH-bh)
			}
			ops = append(ops, oneimage.Crop(image.Rect(ox, oy, ox+bw, oy+bh)))
		case pl.pad:
			ox, oy := webAnchorOffset(c.Anchor, pl.outW-pl.scaledW, pl.outH-pl.scaledH)
			ops = append(ops, oneimage.Pad(ox, oy, pl.outW-pl.scaledW-ox, pl.outH-pl.scaledH-oy, oneimage.WithBackground(bg)))
		}
	}
	if len(ops) > 0 {
		if img, err = oneimage.Apply(img, ops...); err != nil {
			return nil, "", &statusError{422, err}
		}
	}

	if img, err = webToSRGB(img); err != nil {
		return nil, "", &statusError{422, err}
	}
	if !c.KeepMetadata {
		cp := *img
		cp.Metadata.Exif, cp.Metadata.XMP, cp.Metadata.IPTC, cp.Metadata.Text = nil, nil, nil, nil
		img = &cp
	}
	if p.encodeHook != nil {
		if img, err = p.encodeHook(ctx, img); err != nil {
			return nil, "", &statusError{422, err}
		}
	}
	if target == "jpeg" || target == "bmp" {
		// These formats carry no transparency: flatten onto the background,
		// white unless the request named one.
		flat := p.flatten
		if c.HasBackground {
			flat = c.Background
		}
		if img, err = oneimage.Flatten(oneimage.WithBackground(flat)).Apply(img); err != nil {
			return nil, "", &statusError{422, err}
		}
	}
	var eopts any
	switch target {
	case "jpeg":
		eopts = &oneimage.JPEGOptions{Quality: c.Quality}
	case "webp":
		eopts = &oneimage.WebPOptions{Quality: c.Quality}
	}
	encOpts := []oneimage.EncodeOption{oneimage.WithLimits(lim)}
	if p.registry != nil {
		encOpts = append(encOpts, oneimage.WithEncodeRegistry(p.registry))
	}
	out, err := oneimage.EncodeBytes(img, target, eopts, encOpts...)
	if err != nil {
		return nil, "", &statusError{422, err}
	}
	return out, target, nil
}

// decodeFailure maps a decoding error to a status: a resource limit is 413,
// anything else means the source is not an image this library reads (415).
func decodeFailure(err error) error {
	if errors.Is(err, oneimage.ErrLimit) {
		return &statusError{413, err}
	}
	return &statusError{415, err}
}

// webToSRGB converts colour spaces a browser cannot be trusted to read
// (CMYK, Lab, an RGB profile other than sRGB) to sRGB. Untagged RGB and gray
// are left as they are.
func webToSRGB(img *oneimage.Image) (*oneimage.Image, error) {
	px := oneimage.FromImage(img.Frames[0].Image)
	if px == nil {
		return img, nil
	}
	switch px.Format.Model {
	case oneimage.CMYK, oneimage.Lab:
		return oneimage.ToSRGB(img)
	case oneimage.RGB:
		icc := img.Metadata.ICC
		if len(icc) == 0 || bytes.Equal(icc, oneimage.SRGB().Bytes()) || bytes.Equal(icc, oneimage.SRGBCompact().Bytes()) {
			return img, nil
		}
		if p, err := oneimage.ParseProfile(icc); err == nil && strings.Contains(p.Description(), "sRGB") {
			return img, nil
		}
		return oneimage.ToSRGB(img)
	}
	return img, nil
}

// webAnchorOffset is the offset of a box inside one larger by (dx, dy); an
// uneven centring difference rounds down.
func webAnchorOffset(a oneimage.Anchor, dx, dy int) (int, int) {
	var ax, ay int // 0 start, 1 centre, 2 end
	switch a {
	case oneimage.AnchorTopLeft:
	case oneimage.AnchorTop:
		ax = 1
	case oneimage.AnchorTopRight:
		ax = 2
	case oneimage.AnchorLeft:
		ay = 1
	case oneimage.AnchorRight:
		ax, ay = 2, 1
	case oneimage.AnchorBottomLeft:
		ay = 2
	case oneimage.AnchorBottom:
		ax, ay = 1, 2
	case oneimage.AnchorBottomRight:
		ax, ay = 2, 2
	default:
		ax, ay = 1, 1
	}
	pick := func(a, d int) int {
		switch a {
		case 1:
			return d / 2
		case 2:
			return d
		}
		return 0
	}
	return pick(ax, dx), pick(ay, dy)
}

// webFocusOffset centres a window of size win on the fraction f of an extent,
// as far as the edges allow.
func webFocusOffset(f float64, extent, win int) int {
	off := int(f*float64(extent) - float64(win)/2 + 0.5)
	return min(max(off, 0), extent-win)
}
