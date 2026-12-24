package web

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/oneimage"
)

// Defaults of a [Processor]; each can be changed with an [Option].
const (
	// DefaultMaxWidth and DefaultMaxHeight bound requested and resulting sizes.
	DefaultMaxWidth  = 4096
	DefaultMaxHeight = 4096
	// DefaultMaxOutputPixels bounds the pixels of one result frame.
	DefaultMaxOutputPixels = 1 << 24
	// DefaultMaxSourceBytes bounds a source file.
	DefaultMaxSourceBytes = 64 << 20
	// DefaultMaxQueryLength bounds the raw query string of a processed request.
	DefaultMaxQueryLength = 1024
	// DefaultBrowserMaxAge is the max-age sent to browsers.
	DefaultBrowserMaxAge = 7 * 24 * time.Hour
	// DefaultCacheMaxAge is how long a cache entry is trusted.
	DefaultCacheMaxAge = 365 * 24 * time.Hour
)

// Processed describes one image the processor actually made, as the
// [WithProcessedHook] callback receives it. Cache hits are not reported.
type Processed struct {
	// Path is the request's URL path; Commands the commands, Canonical their
	// canonical string.
	Path string
	// Commands are the parsed commands, with presets expanded.
	Commands Commands
	// Canonical is the canonical command string, the cache key's second part.
	Canonical string
	// Format is the output format, Bytes the encoded size.
	Format string
	// Bytes is the encoded size in bytes.
	Bytes int
	// Duration is the time from the start of processing to the encoded image.
	Duration time.Duration
}

// Processor is an image-serving middleware: it finds a source image for a
// request path, applies the commands in the query string with the oneimage
// pipeline, encodes the result, caches it and answers with validators so that
// repeat requests cost a 304. A Processor is safe for concurrent use; build
// one with [New].
type Processor struct {
	providers []Provider
	cache     Cache
	signer    *Signer

	maxWidth, maxHeight int
	maxPixels           int64
	maxSource           int64
	maxQuery            int
	srcLimits           oneimage.Limits

	presets      map[string]string
	presetsOnly  bool
	keepMetadata bool
	flatten      color.NRGBA
	registry     *oneimage.Registry
	autoOrient   bool
	defaultFit   oneimage.Fit
	upscale      bool
	reject       bool
	ignored      map[string]bool
	allowed      map[string]bool
	processAll   bool

	salt        string
	cacheKey    func(r *http.Request, canonical string) string
	browserAge  time.Duration
	cacheAge    time.Duration
	sem         chan struct{}
	flight      flightGroup
	parseHook   func(*http.Request, *Commands) error
	encodeHook  func(context.Context, *oneimage.Image) (*oneimage.Image, error)
	doneHook    func(Processed)
	prepareHook func(http.ResponseWriter, *http.Request)
	errorHook   func(error)
	now         func() time.Time
}

var _ http.Handler = (*Processor)(nil)

// Option configures [New].
type Option func(*Processor) error

// New builds a Processor. Without a provider it serves nothing; without a
// cache it processes every request that is not a 304.
func New(opts ...Option) (*Processor, error) {
	p := &Processor{
		signer:   &Signer{},
		maxWidth: DefaultMaxWidth, maxHeight: DefaultMaxHeight, maxPixels: DefaultMaxOutputPixels,
		maxSource: DefaultMaxSourceBytes, maxQuery: DefaultMaxQueryLength,
		autoOrient: true, defaultFit: oneimage.FitContain, flatten: color.NRGBA{255, 255, 255, 255},
		browserAge: DefaultBrowserMaxAge, cacheAge: DefaultCacheMaxAge,
		ignored: map[string]bool{},
		allowed: map[string]bool{"jpeg": true, "png": true, "webp": true, "gif": true, "bmp": true},
		now:     time.Now,
		presets: map[string]string{},
	}
	p.srcLimits = oneimage.DefaultLimits()
	p.srcLimits.MaxPixels = 1 << 27
	p.srcLimits.MaxTotalPixels = 1 << 28
	p.srcLimits.MaxFrames = 500
	conc := max(2, runtime.GOMAXPROCS(0))
	for _, o := range opts {
		if err := o(p); err != nil {
			return nil, err
		}
	}
	if p.sem == nil {
		p.sem = make(chan struct{}, conc)
	}
	p.srcLimits.MaxInputBytes = p.maxSource
	p.srcLimits = p.srcLimits.Resolved()
	// A preset that does not parse would fail every request that names it.
	for name, text := range p.presets {
		pairs, err := scanQuery(text, 64)
		if err == nil {
			_, _, _, err = p.parseSet(pairs, true)
		}
		if err != nil {
			return nil, fmt.Errorf("web: preset %q: %w", name, err)
		}
	}
	return p, nil
}

// WithProvider adds a source provider; providers are asked in the order
// added.
func WithProvider(pr Provider) Option {
	return func(p *Processor) error {
		if pr == nil {
			return errors.New("web: nil provider")
		}
		p.providers = append(p.providers, pr)
		return nil
	}
}

// WithCache sets the result cache; see [DiskCache].
func WithCache(c Cache) Option { return func(p *Processor) error { p.cache = c; return nil } }

// WithSigner requires a valid hmac parameter on every request that carries
// commands; a request without one, or with a wrong one, is answered 403. A
// disabled signer turns the check off (the default).
func WithSigner(s *Signer) Option {
	return func(p *Processor) error {
		if s == nil {
			s = &Signer{}
		}
		p.signer = s
		return nil
	}
}

// WithMaxSize bounds requested widths and heights and the size of results
// (default 4096 by 4096) and the pixels of one result frame (default
// 16,777,216). The bounds apply to the result even when no size was
// requested, so re-encoding a large photograph needs a higher pixel limit.
func WithMaxSize(width, height int, pixels int64) Option {
	return func(p *Processor) error {
		if width < 1 || height < 1 || pixels < 1 {
			return errors.New("web: size limits must be positive")
		}
		p.maxWidth, p.maxHeight, p.maxPixels = width, height, pixels
		return nil
	}
}

// WithMaxSourceBytes bounds a source file; a larger one is answered 413
// (default 64 MiB).
func WithMaxSourceBytes(n int64) Option {
	return func(p *Processor) error {
		if n < 1 {
			return errors.New("web: source limit must be positive")
		}
		p.maxSource = n
		return nil
	}
}

// WithMaxQueryLength bounds the raw query of a request with commands; a longer
// one is answered 400 (default 1024).
func WithMaxQueryLength(n int) Option {
	return func(p *Processor) error {
		if n < 1 {
			return errors.New("web: query limit must be positive")
		}
		p.maxQuery = n
		return nil
	}
}

// WithSourceLimits sets the decoding limits for sources. A field left zero
// keeps the web default (2^27 pixels per frame, 2^28 in total, 500 frames, the
// library's defaults for the rest); a negative field turns that limit off. A
// source over a limit is answered 413.
func WithSourceLimits(l oneimage.Limits) Option {
	return func(p *Processor) error {
		if l.MaxDimension != 0 {
			p.srcLimits.MaxDimension = l.MaxDimension
		}
		if l.MaxPixels != 0 {
			p.srcLimits.MaxPixels = l.MaxPixels
		}
		if l.MaxTotalPixels != 0 {
			p.srcLimits.MaxTotalPixels = l.MaxTotalPixels
		}
		if l.MaxFrames != 0 {
			p.srcLimits.MaxFrames = l.MaxFrames
		}
		if l.MaxMetadataBytes != 0 {
			p.srcLimits.MaxMetadataBytes = l.MaxMetadataBytes
		}
		if l.MaxExpansionRatio != 0 {
			p.srcLimits.MaxExpansionRatio = l.MaxExpansionRatio
		}
		if l.MaxFrameBytes != 0 {
			p.srcLimits.MaxFrameBytes = l.MaxFrameBytes
		}
		if l.MaxJPEGScanPasses != 0 {
			p.srcLimits.MaxJPEGScanPasses = l.MaxJPEGScanPasses
		}
		return nil
	}
}

// WithMaxConcurrent bounds how many images are processed at once; others
// wait. The default is the number of processors, at least 2.
func WithMaxConcurrent(n int) Option {
	return func(p *Processor) error {
		if n < 1 {
			return errors.New("web: concurrency must be positive")
		}
		p.sem = make(chan struct{}, n)
		return nil
	}
}

// WithPresets names stored command strings ("width=200&height=200&fit=cover"),
// used as "?preset=name". Explicit commands in the request override the
// preset's. A preset is parsed by New, so a bad one is an error there.
func WithPresets(presets map[string]string) Option {
	return func(p *Processor) error {
		for k, v := range presets {
			p.presets[k] = v
		}
		return nil
	}
}

// WithPresetsOnly makes the middleware honour the preset parameter and nothing
// else; every other command is ignored, so the set of possible results is the
// presets times the files. It is the right setting for a public site that does
// not sign its URLs.
func WithPresetsOnly(on bool) Option {
	return func(p *Processor) error { p.presetsOnly = on; return nil }
}

// WithRegistry makes the processor read and write through r instead of the
// default formats, so a deployment can add a codec (see [oneimage.Registry])
// or remove one. Which formats a request may ask for is still limited by
// [WithAllowedFormats].
func WithRegistry(r *oneimage.Registry) Option {
	return func(p *Processor) error { p.registry = r; return nil }
}

// WithFlattenColor sets the colour transparency is flattened onto when the
// result is a format without alpha (JPEG, BMP), unless the request names a
// background itself. The default is opaque white. Cached results keep the
// colour they were made with, so change [WithCacheSalt] with it.
func WithFlattenColor(c color.NRGBA) Option {
	return func(p *Processor) error { p.flatten = c; return nil }
}

// WithKeepMetadata keeps Exif, XMP and IPTC in results (default: removed,
// because they can hold GPS positions). The ICC profile always stays.
func WithKeepMetadata(on bool) Option {
	return func(p *Processor) error { p.keepMetadata = on; return nil }
}

// WithAutoOrient sets whether the stored Exif orientation is applied when the
// request does not say (default true).
func WithAutoOrient(on bool) Option {
	return func(p *Processor) error { p.autoOrient = on; return nil }
}

// WithDefaultFit sets the fit used when a request names none (default
// [oneimage.FitContain]). Only FitContain, FitCover, FitStretch and FitPad are
// meaningful.
func WithDefaultFit(f oneimage.Fit) Option {
	return func(p *Processor) error {
		switch f {
		case oneimage.FitContain, oneimage.FitCover, oneimage.FitStretch, oneimage.FitPad:
			p.defaultFit = f
			return nil
		}
		return errors.New("web: default fit must be contain, cover, stretch or pad")
	}
}

// WithDefaultUpscale sets whether enlarging is allowed when a request does not
// say (default false).
func WithDefaultUpscale(on bool) Option {
	return func(p *Processor) error { p.upscale = on; return nil }
}

// WithCompatibleCommands sets the defaults other image middleware uses (their
// command spellings are always understood): with it a width and a height
// without a fit crop to fill the box, and images are enlarged; without it
// (the default) such a request fits inside the box and is not enlarged.
func WithCompatibleCommands(on bool) Option {
	return func(p *Processor) error {
		if on {
			p.defaultFit, p.upscale = oneimage.FitCover, true
		} else {
			p.defaultFit, p.upscale = oneimage.FitContain, false
		}
		return nil
	}
}

// WithRejectUnknown, when on is true, answers 400 to a request with commands
// that also carries a parameter this package does not know; by default
// unknown parameters are ignored and take no part in the cache key. Names in
// ignore (compared ignoring ASCII case) belong to other middleware and are
// never rejected. With on false the option turns rejection off again.
func WithRejectUnknown(on bool, ignore ...string) Option {
	return func(p *Processor) error {
		p.reject = on
		for _, n := range ignore {
			p.ignored[webFold(n)] = true
		}
		return nil
	}
}

// WithAllowedFormats restricts the output formats ("jpeg", "png", "webp",
// "gif", "bmp"; "jpg" is accepted for "jpeg"). A request for another format is
// answered 400. Without a format command the source's format is used when
// allowed, else PNG, so png should stay in the list.
func WithAllowedFormats(formats ...string) Option {
	return func(p *Processor) error {
		allowed := map[string]bool{}
		for _, f := range formats {
			n, err := webParseFormat(f)
			if err != nil {
				return fmt.Errorf("web: unknown output format %q", f)
			}
			allowed[n] = true
		}
		if len(allowed) == 0 {
			return errors.New("web: no output formats allowed")
		}
		p.allowed = allowed
		return nil
	}
}

// WithProcessAll also re-encodes requests without commands (default: only
// requests with commands are processed, the rest go to the next handler).
// Size limits then apply to every image.
func WithProcessAll(on bool) Option {
	return func(p *Processor) error { p.processAll = on; return nil }
}

// WithCacheSalt changes every cache key at once: use it to invalidate the
// cache after changing a hook.
func WithCacheSalt(salt string) Option { return func(p *Processor) error { p.salt = salt; return nil } }

// WithCacheKey replaces the key function (default [PathCacheKey]); [HostPathCacheKey]
// suits one cache shared by several hosts. The canonical string passed in is
// the request's [Commands.String].
func WithCacheKey(f func(r *http.Request, canonical string) string) Option {
	return func(p *Processor) error { p.cacheKey = f; return nil }
}

// WithBrowserMaxAge sets the max-age sent to browsers (default seven days); 0
// sends "no-cache", which still lets browsers revalidate with a 304.
func WithBrowserMaxAge(d time.Duration) Option {
	return func(p *Processor) error {
		if d < 0 {
			return errors.New("web: negative max-age")
		}
		p.browserAge = d
		return nil
	}
}

// WithCacheMaxAge sets how long a cache entry is trusted before it is made
// again (default 365 days).
func WithCacheMaxAge(d time.Duration) Option {
	return func(p *Processor) error {
		if d <= 0 {
			return errors.New("web: cache max-age must be positive")
		}
		p.cacheAge = d
		return nil
	}
}

// WithParseHook runs after a request's commands were read and its signature
// checked, and may change the commands (add a format the browser accepts, snap
// sizes to a list). Changed commands are validated again against the limits;
// an error from the hook is answered 400.
func WithParseHook(f func(r *http.Request, c *Commands) error) Option {
	return func(p *Processor) error { p.parseHook = f; return nil }
}

// WithEncodeHook runs on the result image before encoding (a watermark, extra
// filters). Change the cache salt when the hook changes.
func WithEncodeHook(f func(ctx context.Context, img *oneimage.Image) (*oneimage.Image, error)) Option {
	return func(p *Processor) error { p.encodeHook = f; return nil }
}

// WithProcessedHook calls f after an image was made, not on cache hits.
func WithProcessedHook(f func(Processed)) Option {
	return func(p *Processor) error { p.doneHook = f; return nil }
}

// WithResponseHook runs before any response of the middleware is written, 304
// and error answers included, to add headers such as Vary.
func WithResponseHook(f func(w http.ResponseWriter, r *http.Request)) Option {
	return func(p *Processor) error { p.prepareHook = f; return nil }
}

// WithLogger receives failures that do not change the response (a cache that
// could not be read or written, a processing panic) at the error level. The
// default is to drop them.
func WithLogger(l *slog.Logger) Option {
	return func(p *Processor) error {
		if l == nil {
			p.errorHook = nil
			return nil
		}
		p.errorHook = func(err error) { l.Error("oneimage web", "error", err) }
		return nil
	}
}

// ParseQuery reads the commands of a raw query string with this processor's
// defaults and limits, expanding a preset. The hmac parameter is not a command
// and is not checked here. It returns [ErrNoCommands] when the query has no
// recognized command and an error matching [ErrInvalidCommand] for a bad one.
func (p *Processor) ParseQuery(rawQuery string) (Commands, error) {
	c, recognized, err := p.parse(rawQuery)
	if err != nil {
		return Commands{}, err
	}
	if !recognized {
		return c, ErrNoCommands
	}
	return c, nil
}

// recognized reports whether the pairs hold a command.
func (p *Processor) recognized(pairs []queryPair) bool {
	for _, kv := range pairs {
		name, ok := webNames[kv.name]
		if !ok || name == "compand" {
			continue
		}
		if p.presetsOnly && name != cmdPreset {
			continue
		}
		return true
	}
	return false
}

func (p *Processor) parse(rawQuery string) (Commands, bool, error) {
	pairs, err := scanQuery(rawQuery, 256)
	if err != nil {
		return Commands{}, false, err
	}
	return p.parsePairs(pairs)
}

func (p *Processor) parsePairs(pairs []queryPair) (Commands, bool, error) {
	rec := p.recognized(pairs)
	if p.presetsOnly {
		only := pairs[:0:0]
		for _, kv := range pairs {
			if webNames[kv.name] == cmdPreset {
				only = append(only, kv)
			}
		}
		pairs = only
	}
	set, preset, unknown, err := p.parseSet(pairs, false)
	if err != nil {
		return Commands{}, rec, err
	}
	if rec && p.reject && !p.presetsOnly {
		for _, n := range unknown {
			if !p.ignored[n] {
				return Commands{}, rec, badCommand(n, "unknown parameter")
			}
		}
	}
	if preset != "" {
		text, ok := p.presets[preset]
		if !ok {
			return Commands{}, rec, badCommand(cmdPreset, "unknown preset")
		}
		ppairs, err := scanQuery(text, 64)
		if err != nil {
			return Commands{}, rec, err
		}
		base, _, _, err := p.parseSet(ppairs, true)
		if err != nil {
			return Commands{}, rec, err
		}
		for k, v := range set {
			base[k] = v
		}
		set = base
	}
	c, err := p.build(set)
	return c, rec, err
}

// statusError carries the HTTP status a failure is answered with.
type statusError struct {
	code int
	err  error
}

func (e *statusError) Error() string { return e.err.Error() }
func (e *statusError) Unwrap() error { return e.err }

func statusOf(err error, def int) int {
	var se *statusError
	if errors.As(err, &se) {
		return se.code
	}
	return def
}

// ServeHTTP serves requests like [Processor.Handler] with a handler that
// answers 404 to everything the processor leaves alone.
func (p *Processor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.serve(w, r, http.NotFoundHandler())
}

// Handler returns the middleware: requests for an image path with commands are
// answered here, everything else (other methods, other paths, no commands,
// no such source) goes to next. Place it before the static file handler.
func (p *Processor) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.serve(w, r, next) })
}

var webStatusText = map[int]string{
	http.StatusBadRequest:            "bad request",
	http.StatusForbidden:             "forbidden",
	http.StatusNotFound:              "not found",
	http.StatusRequestEntityTooLarge: "source too large",
	http.StatusUnsupportedMediaType:  "source is not a readable image",
	http.StatusUnprocessableEntity:   "the image could not be processed",
	http.StatusBadGateway:            "source unavailable",
	http.StatusInternalServerError:   "internal error",
}

func (p *Processor) fail(w http.ResponseWriter, r *http.Request, code int) {
	if p.prepareHook != nil {
		p.prepareHook(w, r)
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(webStatusText[code] + "\n"))
	}
}

func (p *Processor) logErr(err error) {
	if p.errorHook != nil && err != nil {
		p.errorHook(err)
	}
}

func (p *Processor) serve(w http.ResponseWriter, r *http.Request, next http.Handler) {
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || !webHasImageExtension(r.URL.Path) {
		next.ServeHTTP(w, r)
		return
	}
	pairs, perr := scanQuery(r.URL.RawQuery, 256)
	rec := perr == nil && p.recognized(pairs)
	if perr != nil {
		rec = true // a malformed query with a command-looking name still fails below
	}
	if !rec && !p.processAll {
		next.ServeHTTP(w, r)
		return
	}
	if rec {
		if len(r.URL.RawQuery) > p.maxQuery {
			p.fail(w, r, http.StatusBadRequest)
			return
		}
		if p.signer.Enabled() {
			rest, tok, n := splitHMAC(r.URL.RawQuery)
			if !p.signer.verify(r.URL.Path, rest, tok, n) {
				p.fail(w, r, http.StatusForbidden)
				return
			}
		}
	}
	if perr != nil {
		p.fail(w, r, http.StatusBadRequest)
		return
	}
	cmds, _, err := p.parsePairs(pairs)
	if err != nil {
		p.fail(w, r, http.StatusBadRequest)
		return
	}
	if p.parseHook != nil {
		if err := p.parseHook(r, &cmds); err != nil {
			p.fail(w, r, http.StatusBadRequest)
			return
		}
		if err := p.validate(&cmds); err != nil {
			p.fail(w, r, http.StatusBadRequest)
			return
		}
	}
	src, ok, err := p.find(r)
	if err != nil {
		p.logErr(err)
		p.fail(w, r, http.StatusBadGateway)
		return
	}
	if !ok {
		next.ServeHTTP(w, r)
		return
	}
	if src.Size > p.maxSource {
		p.fail(w, r, http.StatusRequestEntityTooLarge)
		return
	}

	canonical := cmds.String()
	key := PathCacheKey(r.URL.Path, canonical)
	if p.cacheKey != nil {
		key = p.cacheKey(r, canonical)
	}
	if p.salt != "" {
		key += "\n" + p.salt
	}
	hash := CacheHash(key)
	etag := `"` + hash[:32] + "-" + strconv.FormatInt(src.ModTime.UnixNano(), 36) + "-" + strconv.FormatInt(src.Size, 36) + `"`

	if webNotModified(r, etag, src.ModTime) {
		p.writeHeaders(w, r, etag, src.ModTime, "")
		w.WriteHeader(http.StatusNotModified)
		return
	}

	res := p.cached(r.Context(), hash, src)
	if res == nil {
		fk := hash + "|" + strconv.FormatInt(src.ModTime.UnixNano(), 36) + "|" + strconv.FormatInt(src.Size, 36)
		var err error
		res, _, err = p.flight.do(r.Context(), fk, func(ctx context.Context) (*processed, error) {
			return p.produce(ctx, r.URL.Path, src, hash, cmds, canonical)
		})
		if err != nil {
			if r.Context().Err() != nil {
				return // the client left
			}
			code := statusOf(err, http.StatusUnprocessableEntity)
			if code >= 500 {
				p.logErr(err)
			}
			p.fail(w, r, code)
			return
		}
	}
	p.writeHeaders(w, r, etag, src.ModTime, res.contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(res.data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(res.data)
	}
}

// find asks the providers in order.
func (p *Processor) find(r *http.Request) (Source, bool, error) {
	for _, pr := range p.providers {
		s, err := pr.Find(r.Context(), r.URL.Path)
		if err == nil {
			return s, true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return Source{}, false, err
		}
	}
	return Source{}, false, nil
}

// validate checks commands a hook produced against the limits.
func (p *Processor) validate(c *Commands) error {
	if c.Width < 0 || c.Height < 0 || c.Width > p.maxWidth || c.Height > p.maxHeight {
		return badCommand("", "size over the limit")
	}
	if c.Quality < 0 || c.Quality > 100 {
		return badCommand("", "quality out of range")
	}
	if c.Format != "" && !p.allowed[c.Format] {
		return badCommand("", "format not allowed")
	}
	if int(c.Fit) >= len(webFitNames) || int(c.Anchor) >= len(webAnchorNames) {
		return badCommand("", "unknown fit or anchor")
	}
	if _, ok := webFilterNames[c.Filter]; !ok {
		return badCommand("", "unknown filter")
	}
	return nil
}

// cached returns a fresh cache entry for the source, or nil.
func (p *Processor) cached(ctx context.Context, hash string, src Source) *processed {
	if p.cache == nil {
		return nil
	}
	e, ok, err := p.cache.Get(ctx, hash)
	if err != nil {
		p.logErr(err)
		return nil
	}
	if !ok || !e.SourceModTime.Equal(src.ModTime) || e.SourceSize != src.Size ||
		(!e.Created.IsZero() && p.now().Sub(e.Created) > p.cacheAge) {
		return nil
	}
	return &processed{data: e.Data, contentType: e.ContentType}
}

// writeHeaders writes the validators and caching headers shared by 200 and
// 304 answers.
func (p *Processor) writeHeaders(w http.ResponseWriter, r *http.Request, etag string, mod time.Time, ctype string) {
	if p.prepareHook != nil {
		p.prepareHook(w, r)
	}
	h := w.Header()
	h.Set("ETag", etag)
	if !mod.IsZero() {
		h.Set("Last-Modified", mod.UTC().Format(http.TimeFormat))
	}
	if p.browserAge > 0 {
		h.Set("Cache-Control", "public, max-age="+strconv.FormatInt(int64(p.browserAge/time.Second), 10))
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	if ctype != "" {
		h.Set("Content-Type", ctype)
	}
}

// webNotModified applies RFC 9110 section 13.1: If-None-Match with weak
// comparison and "*", which, when present, decides alone; else
// If-Modified-Since.
func webNotModified(r *http.Request, etag string, mod time.Time) bool {
	if inm := r.Header.Values("If-None-Match"); len(inm) > 0 {
		for _, line := range inm {
			for _, tag := range strings.Split(line, ",") {
				tag = strings.TrimSpace(tag)
				if tag == "*" || strings.TrimPrefix(tag, "W/") == etag {
					return true
				}
			}
		}
		return false
	}
	if ims := r.Header.Get("If-Modified-Since"); ims != "" && !mod.IsZero() {
		if t, err := http.ParseTime(ims); err == nil {
			return !mod.Truncate(time.Second).After(t)
		}
	}
	return false
}
