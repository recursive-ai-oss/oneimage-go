package pdf

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"iter"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/geom"
)

// Document is an opened PDF file whose pages can be drawn. It is safe for
// concurrent use: pages may be drawn from several goroutines.
type Document struct {
	doc     *onepdf.Document
	cfg     config
	colours *colourCache
	pics    *pictureCache
}

// Open reads the structure of a PDF file held in data. The options fix how
// every page of the document is drawn; see [Option]. An encrypted file needs
// its [WithPassword]. Open refuses data larger than the file limit before
// reading it, and a file that cannot be opened even by repair is an error
// matching [oneimage.ErrFormat].
func Open(data []byte, opts ...Option) (*Document, error) {
	cfg := newConfig(opts)
	if lim := cfg.limits.MaxFileBytes; lim > 0 && int64(len(data)) > lim {
		return nil, limitErr("file size in bytes", int64(len(data)), lim)
	}
	doc, err := onepdf.OpenBytes(data, cfg.openOptions()...)
	if errors.Is(err, onepdf.ErrPassword) && cfg.password != "" {
		// A password the file does not need is no reason to refuse it: a
		// document with an empty user password opens without one.
		cfg2 := cfg
		cfg2.password = ""
		if d2, err2 := onepdf.OpenBytes(data, cfg2.openOptions()...); err2 == nil {
			doc, err = d2, nil
		}
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &Document{doc: doc, cfg: cfg, colours: newColourCache(), pics: newPictureCache(cfg.limits.MaxCachedPixels)}, nil
}

// OpenReader is Open for a file read from r, which is read in full but never
// past the file limit.
func OpenReader(r io.Reader, opts ...Option) (*Document, error) {
	cfg := newConfig(opts)
	var src io.Reader = r
	if lim := cfg.limits.MaxFileBytes; lim > 0 {
		src = io.LimitReader(r, lim+1)
	}
	data, err := io.ReadAll(src)
	if err != nil {
		return nil, err
	}
	return Open(data, opts...)
}

// openOptions builds the reader's options: its limits are the document limits
// with the image bound of the render limits (the lower of the two) and the
// codec set of this configuration.
func (c *config) openOptions() []onepdf.Option {
	l := c.docLimits
	if lim := c.limits.MaxImagePixels; lim > 0 && l.MaxImagePixels >= 0 {
		if l.MaxImagePixels == 0 {
			l.MaxImagePixels = min(lim, onepdf.DefaultLimits().MaxImagePixels)
		} else {
			l.MaxImagePixels = min(l.MaxImagePixels, lim)
		}
	}
	opts := []onepdf.Option{onepdf.WithLimits(l), onepdf.WithImageDecoders(imageDecoders(c))}
	if c.password != "" {
		opts = append(opts, onepdf.WithPassword(c.password))
	}
	return opts
}

// Close releases the document.
func (d *Document) Close() error { return d.doc.Close() }

// NumPages is the number of pages in the file, whatever [WithPages] selects.
func (d *Document) NumPages() int { return d.doc.NumPages() }

// selected returns the indices of the pages the options select.
func (d *Document) selected() (first, end int) {
	n := d.doc.NumPages()
	first = min(d.cfg.first, n)
	end = n
	if d.cfg.count > 0 {
		end = min(n, first+d.cfg.count)
	}
	return first, end
}

// Pages is the number of pages [WithPages] selects: the frames of [Document.Render].
func (d *Document) Pages() int {
	f, e := d.selected()
	return e - f
}

// pageSize returns the natural size of page i in output units (pixels at the
// configured resolution, not rounded) and the frame size in pixels.
func (d *Document) pageSize(i int) (page *onepdf.Page, natW, natH float64, w, h int, err error) {
	page, err = d.doc.Page(i)
	if err != nil {
		return nil, 0, 0, 0, 0, mapErr(err)
	}
	ds := page.DisplaySize(d.cfg.box.pdf(), true, true)
	k := d.cfg.dpi / 72
	natW, natH = float64(ds.Width*k), float64(ds.Height*k)
	w, h = roundSide(natW), roundSide(natH)
	if d.cfg.renderW != 0 || d.cfg.renderH != 0 {
		w, h, err = oneimage.FitRenderSize(natW, natH, d.cfg.renderW, d.cfg.renderH)
		if err != nil {
			return nil, 0, 0, 0, 0, err
		}
	}
	return page, natW, natH, w, h, nil
}

// PageSize is the size in pixels of page i (zero-based, of the whole file) as
// it is drawn, without drawing it.
func (d *Document) PageSize(i int) (width, height int, err error) {
	_, _, _, w, h, err := d.pageSize(i)
	if err != nil {
		return 0, 0, err
	}
	return w, h, nil
}

func (b Box) pdf() onepdf.PageBox {
	switch b {
	case MediaBox:
		return onepdf.MediaBox
	case BleedBox:
		return onepdf.BleedBox
	case TrimBox:
		return onepdf.TrimBox
	case ArtBox:
		return onepdf.ArtBox
	}
	return onepdf.CropBox
}

func (b Box) device() device.PageBox {
	switch b {
	case MediaBox:
		return device.MediaBox
	case BleedBox:
		return device.BleedBox
	case TrimBox:
		return device.TrimBox
	case ArtBox:
		return device.ArtBox
	}
	return device.CropBox
}

// RenderPage draws page i (zero-based, of the whole file; [WithPages] does not
// shift it) at the configured resolution. The pixmap is 8-bit RGBA with
// straight alpha.
func (d *Document) RenderPage(ctx context.Context, i int) (*oneimage.Pixmap, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	page, natW, natH, w, h, err := d.pageSize(i)
	if err != nil {
		return nil, err
	}
	lim := d.cfg.frameLim
	if err := lim.CheckFrame("pdf", w, h); err != nil {
		return nil, err
	}
	if err := lim.CheckFrameBytes("pdf", w, h, 4); err != nil {
		return nil, err
	}
	dev := newPageDevice(&d.cfg, d.colours, d.pics)
	dev.fw, dev.fh = w, h
	if d.cfg.renderW != 0 || d.cfg.renderH != 0 {
		dev.post = geom.Matrix{float64(w) / natW, 0, 0, float64(h) / natH, 0, 0}
	}
	ierr := page.InterpretContext(ctx, dev,
		onepdf.WithBox(d.cfg.box.device()), onepdf.WithDPI(d.cfg.dpi),
		onepdf.WithAnnotations(d.cfg.annots.pdf()), onepdf.WithGeneratedAppearances(d.cfg.generate))
	if dev.err != nil {
		return nil, dev.err
	}
	if ierr != nil {
		return nil, mapErr(ierr)
	}
	if dev.base == nil {
		return nil, &oneimage.FormatError{Format: "pdf", Msg: "the page could not be drawn"}
	}
	return dev.pixmap(), nil
}

func (a Annotations) pdf() onepdf.AnnotationMode {
	switch a {
	case AnnotationsPrint:
		return onepdf.AnnotationsPrint
	case AnnotationsNone:
		return onepdf.AnnotationsNone
	}
	return onepdf.AnnotationsView
}

// pixmap wraps the page's surface; the surface is not used again.
func (d *pageDevice) pixmap() *oneimage.Pixmap {
	s := d.base
	return &oneimage.Pixmap{Rect: image.Rect(0, 0, s.w, s.h), Format: oneimage.NRGBA8, Stride: 4 * s.w, Pix8: s.pix}
}

// Frames draws the selected pages one after another, in page order, stopping
// at the first error (which is yielded last). The pages are frames of
// different sizes when the pages are.
func (d *Document) Frames(ctx context.Context) iter.Seq2[*oneimage.Pixmap, error] {
	return func(yield func(*oneimage.Pixmap, error) bool) {
		first, end := d.selected()
		var total int64
		for i := first; i < end; i++ {
			if err := d.cfg.frameLim.CheckTotal("pdf", i-first+1, 1, 1); err != nil {
				yield(nil, err)
				return
			}
			_, _, _, w, h, err := d.pageSize(i)
			if err == nil {
				total += int64(w) * int64(h)
				if lim := d.cfg.frameLim.MaxTotalPixels; lim > 0 && total > lim {
					err = &oneimage.LimitError{Format: "pdf", Limit: "total pixels of all frames", Value: total, Max: lim}
				}
			}
			var pm *oneimage.Pixmap
			if err == nil {
				pm, err = d.RenderPage(ctx, i)
			}
			if err != nil {
				yield(nil, err)
				return
			}
			if !yield(pm, nil) {
				return
			}
		}
	}
}

// Render draws the selected pages as the frames of one image. A document
// with no page in the selection gives an error matching [oneimage.ErrFormat].
func (d *Document) Render(ctx context.Context) (*oneimage.Image, error) {
	out := &oneimage.Image{Format: formatName}
	for pm, err := range d.Frames(ctx) {
		if err != nil {
			return nil, err
		}
		out.Frames = append(out.Frames, oneimage.Frame{Image: pm})
	}
	if len(out.Frames) == 0 {
		return nil, &oneimage.FormatError{Format: formatName, Msg: "the document has no page in the selection"}
	}
	return out, nil
}

// Render opens data and draws the selected pages (all of them by default) as
// the frames of one image.
func Render(data []byte, opts ...Option) (*oneimage.Image, error) {
	return RenderContext(context.Background(), data, opts...)
}

// RenderContext is Render that stops when ctx is done and returns its error.
func RenderContext(ctx context.Context, data []byte, opts ...Option) (*oneimage.Image, error) {
	d, err := Open(data, opts...)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.Render(ctx)
}

// RenderPage reads a PDF file from r and draws page number page (zero-based)
// at dpi, the one-line way from a file to a raster. A dpi that is not positive
// takes [DefaultDPI]. Further options may set the box, background and
// the rest; [WithPages] and [WithDPI] among them are overridden by the
// arguments.
func RenderPage(r io.Reader, page int, dpi float64, opts ...Option) (*oneimage.Pixmap, error) {
	opts = append(append([]Option(nil), opts...), WithPages(page, 1))
	if dpi > 0 {
		opts = append(opts, WithDPI(dpi))
	}
	d, err := OpenReader(r, opts...)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if page < 0 || page >= d.NumPages() {
		return nil, fmt.Errorf("%w: page %d of a document with %d pages", oneimage.ErrOperation, page, d.NumPages())
	}
	return d.RenderPage(context.Background(), page)
}

// mapErr gives the reader's errors the categories of this library: a file
// that cannot be read (damaged beyond repair, or encrypted with a missing or
// wrong password) is an [oneimage.ErrFormat], a limit an [oneimage.ErrLimit]
// and a feature the reader does not do an [oneimage.ErrUnsupported]. The
// reader's own error stays in the chain.
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, oneimage.ErrFormat), errors.Is(err, oneimage.ErrLimit), errors.Is(err, oneimage.ErrUnsupported),
		errors.Is(err, oneimage.ErrOperation), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, onepdf.ErrLimit):
		return &oneimage.LimitError{Format: formatName, Limit: err.Error()}
	case errors.Is(err, onepdf.ErrUnsupported):
		return &oneimage.UnsupportedError{Format: formatName, Feature: err.Error()}
	}
	return &oneimage.FormatError{Format: formatName, Msg: "cannot read the document", Err: err}
}
