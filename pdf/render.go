package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"iter"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/geom"
)

// ErrPassword marks a document that needs a password, or whose password is
// wrong. An error from [Open] and the render calls that matches it also
// matches [oneimage.ErrFormat]; see [WithPassword].
var ErrPassword = errors.New("pdf: the document needs a password, or the one given is wrong")

// Document is an opened PDF file whose pages can be drawn. A page is drawn
// with the options the document was opened with.
//
// The methods that draw may be called from several goroutines at once. Close
// must not run while a call is in flight; after it every method returns an
// error matching [oneimage.ErrOperation].
type Document struct {
	doc     *onepdf.Document
	cfg     config
	colours *colourCache
	pics    *pictureCache
	closed  atomic.Bool
}

// Open reads the structure of a PDF file held in data. The options fix how
// every page of the document is drawn; see [Option]. An encrypted file needs
// its [WithPassword]. Open refuses data larger than the file limit before
// reading it, and a file that cannot be opened even by repair is an error
// matching [oneimage.ErrFormat].
//
// The document keeps data and reads from it for as long as it is open: the
// caller must not modify the slice until after [Document.Close]. (Unlike
// [oneimage.Decode], which is finished with its input when it returns.)
func Open(data []byte, opts ...Option) (*Document, error) {
	return OpenContext(context.Background(), data, opts...)
}

// OpenContext is [Open] that returns ctx's error when ctx is already done. The
// reader's own scan of a damaged file cannot be interrupted, so the context is
// checked before it starts and once more when it has finished.
func OpenContext(ctx context.Context, data []byte, opts ...Option) (*Document, error) {
	cfg := newConfig(opts)
	if lim := cfg.limits.MaxFileBytes; lim > 0 && int64(len(data)) > lim {
		return nil, limitErr("file size in bytes", int64(len(data)), lim)
	}
	return openWith(ctx, cfg, func(o []onepdf.Option) (*onepdf.Document, error) { return onepdf.OpenBytes(data, o...) })
}

// OpenReader is [Open] for a file read from r, which is read in full but never
// past the file limit. The document owns the bytes it read.
func OpenReader(r io.Reader, opts ...Option) (*Document, error) {
	return OpenReaderContext(context.Background(), r, opts...)
}

// OpenReaderContext is [OpenReader] that stops reading when ctx is done and
// returns its error.
func OpenReaderContext(ctx context.Context, r io.Reader, opts ...Option) (*Document, error) {
	cfg := newConfig(opts)
	data, err := readAllLimited(ctx, r, cfg.limits.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	return OpenContext(ctx, data, opts...)
}

// OpenReaderAt is [Open] for a file of size bytes that r can read at any
// offset, such as an *os.File. A PDF is read from its end and by offsets, so
// the file is not copied into memory: the reader pulls what it needs through
// r, which must stay valid, and unchanged, until [Document.Close]. size over
// the file limit is refused before anything is read.
func OpenReaderAt(r io.ReaderAt, size int64, opts ...Option) (*Document, error) {
	return OpenReaderAtContext(context.Background(), r, size, opts...)
}

// OpenReaderAtContext is [OpenReaderAt] that returns ctx's error when ctx is
// already done; see [OpenContext].
func OpenReaderAtContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*Document, error) {
	if r == nil || size < 0 {
		return nil, fmt.Errorf("%w: OpenReaderAt needs a reader and a size of at least 0", oneimage.ErrOperation)
	}
	cfg := newConfig(opts)
	if lim := cfg.limits.MaxFileBytes; lim > 0 && size > lim {
		return nil, limitErr("file size in bytes", size, lim)
	}
	sr := io.NewSectionReader(r, 0, size)
	return openWith(ctx, cfg, func(o []onepdf.Option) (*onepdf.Document, error) { return onepdf.Open(sr, size, o...) })
}

// readAllLimited reads r in full, checking ctx between reads, and fails with a
// limit error once more than max bytes (when positive) have come.
func readAllLimited(ctx context.Context, r io.Reader, max int64) ([]byte, error) {
	var buf bytes.Buffer
	chunk := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := r.Read(chunk)
		buf.Write(chunk[:n])
		if max > 0 && int64(buf.Len()) > max {
			return nil, limitErr("file size in bytes", int64(buf.Len()), max)
		}
		if err == io.EOF {
			return buf.Bytes(), nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func openWith(ctx context.Context, cfg config, open func([]onepdf.Option) (*onepdf.Document, error)) (*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, err := open(cfg.openOptions())
	if err != nil {
		return nil, mapErr(err)
	}
	if err := ctx.Err(); err != nil {
		doc.Close()
		return nil, err
	}
	doc.SetFontProvider(cfg.fonts)
	return &Document{doc: doc, cfg: cfg, colours: newColourCache(), pics: newPictureCache(cfg.limits.MaxCachedPixels)}, nil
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

// errClosed is what every method of a closed document returns.
func errClosed() error {
	return fmt.Errorf("%w: the document is closed", oneimage.ErrOperation)
}

// Close releases the document, and the input it was opened from where that is
// held by the reader. It is safe to call more than once. See [Document] for
// when it may be called.
func (d *Document) Close() error {
	if d.closed.Swap(true) {
		return nil
	}
	return d.doc.Close()
}

// NumPages is the number of pages in the file, whatever [WithPages] selects. It
// is 0 after Close.
func (d *Document) NumPages() int {
	if d.closed.Load() {
		return 0
	}
	return d.doc.PageCount()
}

// selected returns the file indices of the pages the options select, as the
// range [first, end).
func (d *Document) selected() (first, end int) {
	n := d.doc.PageCount()
	first = min(d.cfg.first, n)
	end = n
	if d.cfg.count > 0 {
		end = min(n, first+d.cfg.count)
	}
	return first, end
}

// NumFrames is the number of pages [WithPages] selects: the frames of
// [Document.Render] and [Document.Frames]. It is 0 after Close.
func (d *Document) NumFrames() int {
	if d.closed.Load() {
		return 0
	}
	f, e := d.selected()
	return e - f
}

// pageSize returns the natural size of page i in output units (pixels at the
// configured resolution, not rounded) and the frame size in pixels.
func (d *Document) pageSize(i int) (page *onepdf.Page, natW, natH float64, w, h int, err error) {
	if d.closed.Load() {
		return nil, 0, 0, 0, 0, errClosed()
	}
	if n := d.doc.PageCount(); i < 0 || i >= n {
		return nil, 0, 0, 0, 0, fmt.Errorf("%w: page index %d of a document with %d pages", oneimage.ErrOperation, i, n)
	}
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

// PageSize is the size in pixels of the page with file index i (zero-based,
// counted over the whole file whatever [WithPages] selects) as it is drawn,
// without drawing it. An index outside the file is an error matching
// [oneimage.ErrOperation].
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

// RenderPage draws the page with file index i (zero-based, counted over the
// whole file; [WithPages] does not shift it) at the configured resolution. The
// pixmap is [oneimage.NRGBA8]. An index outside the file is an error matching
// [oneimage.ErrOperation]. This is the page of an open document; the function
// [RenderPage] reads a file and draws one page.
func (d *Document) RenderPage(i int) (*oneimage.Pixmap, error) {
	return d.RenderPageContext(context.Background(), i)
}

// RenderPageContext is [Document.RenderPage] that stops when ctx is done and
// returns its error.
func (d *Document) RenderPageContext(ctx context.Context, i int) (*oneimage.Pixmap, error) {
	return d.renderPage(ctx, &d.cfg, i, image.Rectangle{})
}

// RenderRegion draws only region of the page with file index i, in pixels of
// the page as [Document.RenderPage] draws it (so at the configured resolution
// or render size), origin at its top left. The pixmap is region's size, with
// bounds starting at (0, 0), and its pixels equal that part of the whole
// render; only the region is held, so a small tile of a very large page costs
// the tile. A region that is empty or not inside the page is an error matching
// [oneimage.ErrOperation]. The frame limits apply to the region, not the page.
func (d *Document) RenderRegion(i int, region image.Rectangle) (*oneimage.Pixmap, error) {
	return d.RenderRegionContext(context.Background(), i, region)
}

// RenderRegionContext is [Document.RenderRegion] that stops when ctx is done
// and returns its error.
func (d *Document) RenderRegionContext(ctx context.Context, i int, region image.Rectangle) (*oneimage.Pixmap, error) {
	region = region.Canon()
	if region.Empty() {
		return nil, fmt.Errorf("%w: the region is empty", oneimage.ErrOperation)
	}
	return d.renderPage(ctx, &d.cfg, i, region)
}

// renderPage draws page i with cfg (the document's, except that Render may
// lower the painting parallelism). A non-empty region draws only that part of
// the frame, translated to the origin.
func (d *Document) renderPage(ctx context.Context, cfg *config, i int, region image.Rectangle) (*oneimage.Pixmap, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	page, natW, natH, w, h, err := d.pageSize(i)
	if err != nil {
		return nil, err
	}
	fw, fh := w, h
	post := geom.Identity
	if d.cfg.renderW != 0 || d.cfg.renderH != 0 {
		post = geom.Matrix{float64(w) / natW, 0, 0, float64(h) / natH, 0, 0}
	}
	if !region.Empty() {
		if !region.In(image.Rect(0, 0, w, h)) {
			return nil, fmt.Errorf("%w: region %v lies outside the %dx%d page", oneimage.ErrOperation, region, w, h)
		}
		fw, fh = region.Dx(), region.Dy()
		post = post.Mul(geom.Matrix{1, 0, 0, 1, -float64(region.Min.X), -float64(region.Min.Y)})
	}
	lim := d.cfg.frameLim
	if err := lim.CheckFrame("pdf", fw, fh); err != nil {
		return nil, err
	}
	if err := lim.CheckFrameBytes("pdf", fw, fh, 4); err != nil {
		return nil, err
	}
	dev := newPageDevice(cfg, d.colours, d.pics)
	dev.fw, dev.fh = fw, fh
	dev.post = post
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
	d.flushShapes()
	s := d.base
	return &oneimage.Pixmap{Rect: image.Rect(0, 0, s.w, s.h), Format: oneimage.NRGBA8, Stride: 4 * s.w, Pix8: s.pix}
}

// checkSelection checks the frame limits over the selected pages, in order and
// before any is drawn, and returns their file indices. The limit errors are
// the ones a page-by-page render reaches first.
func (d *Document) checkSelection() ([]int, error) {
	if d.closed.Load() {
		return nil, errClosed()
	}
	first, end := d.selected()
	var total int64
	idx := make([]int, 0, end-first)
	for i := first; i < end; i++ {
		if err := d.cfg.frameLim.CheckTotal("pdf", i-first+1, 1, 1); err != nil {
			return idx, err
		}
		_, _, _, w, h, err := d.pageSize(i)
		if err == nil {
			total += int64(w) * int64(h)
			if lim := d.cfg.frameLim.MaxTotalPixels; lim > 0 && total > lim {
				err = &oneimage.LimitError{Format: "pdf", Limit: "total pixels of all frames", Value: total, Max: lim}
			}
		}
		if err != nil {
			return idx, err
		}
		idx = append(idx, i)
	}
	return idx, nil
}

// Frames draws the selected pages one after another, in page order, stopping
// at the first error (which is yielded last). The pages are frames of
// different sizes when the pages are. Each page is drawn when it is asked
// for, so a loop that stops early draws no more.
func (d *Document) Frames() iter.Seq2[*oneimage.Pixmap, error] {
	return d.FramesContext(context.Background())
}

// FramesContext is [Document.Frames] that stops when ctx is done, yielding its
// error.
func (d *Document) FramesContext(ctx context.Context) iter.Seq2[*oneimage.Pixmap, error] {
	return func(yield func(*oneimage.Pixmap, error) bool) {
		if d.closed.Load() {
			yield(nil, errClosed())
			return
		}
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
				pm, err = d.RenderPageContext(ctx, i)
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
//
// With a call parallelism above 1 ([oneimage.WithParallelism], by default the
// process-wide setting) several pages are drawn at once and the goroutines of
// the call are shared among them; the frames are in page order and the pixels
// are the same for every setting. The frame limits are checked over all the
// selected pages before the first is drawn.
func (d *Document) Render() (*oneimage.Image, error) {
	return d.RenderContext(context.Background())
}

// RenderContext is [Document.Render] that stops when ctx is done and returns
// its error.
func (d *Document) RenderContext(ctx context.Context) (*oneimage.Image, error) {
	idx, err := d.checkSelection()
	if err != nil {
		return nil, err
	}
	if len(idx) == 0 {
		return nil, &oneimage.FormatError{Format: formatName, Msg: "the document has no page in the selection"}
	}
	at := min(d.cfg.parallel, len(idx))
	cfg := d.cfg
	cfg.parallel = max(1, d.cfg.parallel/at)
	pms := make([]*oneimage.Pixmap, len(idx))
	errs := make([]error, len(idx))
	var next atomic.Int64
	var stop atomic.Bool
	var wg sync.WaitGroup
	for w := 0; w < at; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				k := int(next.Add(1)) - 1
				if k >= len(idx) {
					return
				}
				pms[k], errs[k] = d.renderPage(ctx, &cfg, idx[k], image.Rectangle{})
				if errs[k] != nil {
					stop.Store(true)
				}
			}
		}()
	}
	wg.Wait()
	out := &oneimage.Image{Format: formatName}
	for k := range idx {
		// The first failure in page order is the one reported, whatever the
		// scheduling was.
		if errs[k] != nil {
			return nil, errs[k]
		}
		if pms[k] == nil {
			return nil, ctxOr(ctx)
		}
		out.Frames = append(out.Frames, oneimage.Frame{Image: pms[k]})
	}
	return out, nil
}

// ctxOr is the context's error, or a generic one when it has none.
func ctxOr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return context.Canceled
}

// Render opens the PDF file in r and draws the selected pages (all of them by
// default) as the frames of one image; see [Document.Render]. The options are
// those of [Open].
func Render(r io.Reader, opts ...Option) (*oneimage.Image, error) {
	return RenderContext(context.Background(), r, opts...)
}

// RenderContext is [Render] that stops when ctx is done and returns its error.
func RenderContext(ctx context.Context, r io.Reader, opts ...Option) (*oneimage.Image, error) {
	d, err := OpenReaderContext(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.RenderContext(ctx)
}

// RenderPage reads a PDF file from r and draws the page with file index page
// (zero-based) at the resolution of [WithDPI] (default [DefaultDPI]), the
// one-line way from a file to a raster. [WithPages] has no effect here: the
// page argument decides. A page outside the file is an error matching
// [oneimage.ErrOperation]. (The method [Document.RenderPage] draws a page of an
// open document.)
func RenderPage(r io.Reader, page int, opts ...Option) (*oneimage.Pixmap, error) {
	return RenderPageContext(context.Background(), r, page, opts...)
}

// RenderPageContext is [RenderPage] that stops when ctx is done and returns its
// error.
func RenderPageContext(ctx context.Context, r io.Reader, page int, opts ...Option) (*oneimage.Pixmap, error) {
	d, err := OpenReaderContext(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.RenderPageContext(ctx, page)
}

// mapErr gives the reader's errors the categories of this library: a file
// that cannot be read (damaged beyond repair, or encrypted with a missing or
// wrong password) is an [oneimage.ErrFormat], a limit an [oneimage.ErrLimit]
// and a feature the reader does not do an [oneimage.ErrUnsupported]. A missing
// or wrong password also matches [ErrPassword]. The reader's own error stays in
// the chain (the returned error unwraps to it), but its sentinels are not part
// of this package's contract.
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, oneimage.ErrFormat), errors.Is(err, oneimage.ErrLimit), errors.Is(err, oneimage.ErrUnsupported),
		errors.Is(err, oneimage.ErrOperation), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, onepdf.ErrLimit):
		return &oneimage.LimitError{Format: formatName, Limit: "document limit", Err: err}
	case errors.Is(err, onepdf.ErrUnsupported):
		return &oneimage.UnsupportedError{Format: formatName, Feature: "a feature of the document", Err: err}
	case errors.Is(err, onepdf.ErrPassword):
		return &oneimage.FormatError{Format: formatName, Msg: "the document needs a password, or the one given is wrong", Err: errors.Join(ErrPassword, err)}
	}
	return &oneimage.FormatError{Format: formatName, Msg: "cannot read the document", Err: err}
}
