package web_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/web"
)

var (
	modOld = time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	modNew = time.Date(2024, 6, 7, 8, 9, 10, 0, time.UTC)
)

// testPicture is a w by h gradient with a bright block, so scaled results
// differ from each other.
func testPicture(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x + y) % 256), 255}
			if x < w/4 && y < h/4 {
				c = color.NRGBA{255, 255, 0, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func encoded(t testing.TB, img image.Image, format string) []byte {
	t.Helper()
	b, err := oneimage.EncodeBytes(img, format, nil)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newFS(files map[string][]byte, mod time.Time) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, data := range files {
		fsys[name] = &fstest.MapFile{Data: data, ModTime: mod}
	}
	return fsys
}

type rig struct {
	t      *testing.T
	p      *web.Processor
	h      http.Handler
	made   atomic.Int32
	cache  *web.DiskCache
	dir    string
	canons []string
	mu     sync.Mutex
}

func newRig(t *testing.T, fsys fstest.MapFS, opts ...web.Option) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir()}
	cache, err := web.NewDiskCache(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	r.cache = cache
	opts = append([]web.Option{
		web.WithProvider(web.FSProvider(fsys, "")),
		web.WithCache(cache),
		web.WithProcessedHook(func(p web.Processed) {
			r.made.Add(1)
			r.mu.Lock()
			r.canons = append(r.canons, p.Canonical)
			r.mu.Unlock()
		}),
		web.WithLogger(slog.New(slog.NewTextHandler(testWriter{t}, nil))),
	}, opts...)
	r.p, err = web.New(opts...)
	if err != nil {
		t.Fatal(err)
	}
	r.h = r.p.Handler(http.NotFoundHandler())
	return r
}

func (r *rig) get(target string, hdr ...string) *httptest.ResponseRecorder {
	return r.do("GET", target, hdr...)
}

func (r *rig) do(method, target string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) *oneimage.Image {
	t.Helper()
	img, err := oneimage.DecodeBytes(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("body is not an image: %v", err)
	}
	return img
}

func TestServeCacheAndValidators(t *testing.T) {
	src := encoded(t, testPicture(64, 48), "png")
	fsys := newFS(map[string][]byte{"photos/cat.png": src}, modOld)
	r := newRig(t, fsys)

	rec := r.get("/photos/cat.png?width=32&format=png")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if img := decodeBody(t, rec); img.Width() != 32 || img.Height() != 24 {
		t.Fatalf("got %dx%d, want 32x24", img.Width(), img.Height())
	}
	for k, want := range map[string]string{
		"Content-Type": "image/png", "Cache-Control": "public, max-age=604800",
		"X-Content-Type-Options": "nosniff", "Last-Modified": "Tue, 02 Jan 2024 03:04:05 GMT",
	} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || rec.Header().Get("Content-Length") != fmt.Sprint(rec.Body.Len()) {
		t.Fatalf("ETag %q, Content-Length %q for %d bytes", etag, rec.Header().Get("Content-Length"), rec.Body.Len())
	}
	if r.made.Load() != 1 {
		t.Fatalf("made %d images", r.made.Load())
	}

	// Same commands in another spelling: the cache answers, with the same ETag and bytes.
	rec2 := r.get("/photos/cat.png?format=png&utm=1&w=32")
	if r.made.Load() != 1 || rec2.Header().Get("ETag") != etag || !bytes.Equal(rec2.Body.Bytes(), rec.Body.Bytes()) {
		t.Fatalf("second request was not served from the cache (made %d)", r.made.Load())
	}

	// Validators answer 304 without a body, before any cache read.
	for _, hdr := range [][]string{
		{"If-None-Match", etag}, {"If-None-Match", "W/" + etag}, {"If-None-Match", "*"},
		{"If-None-Match", `"x", ` + etag}, {"If-Modified-Since", "Tue, 02 Jan 2024 03:04:05 GMT"},
	} {
		rr := r.get("/photos/cat.png?width=32&format=png", hdr...)
		if rr.Code != 304 || rr.Body.Len() != 0 || rr.Header().Get("ETag") != etag {
			t.Errorf("%v: status %d, %d body bytes", hdr, rr.Code, rr.Body.Len())
		}
	}
	// If-None-Match decides alone: a mismatch is a 200 even with a matching date.
	if rr := r.get("/photos/cat.png?width=32&format=png", "If-None-Match", `"x"`, "If-Modified-Since", "Tue, 02 Jan 2024 03:04:05 GMT"); rr.Code != 200 {
		t.Errorf("mismatched If-None-Match: status %d", rr.Code)
	}
	if rr := r.get("/photos/cat.png?width=32&format=png", "If-Modified-Since", "Mon, 01 Jan 2001 00:00:00 GMT"); rr.Code != 200 {
		t.Errorf("old If-Modified-Since: status %d", rr.Code)
	}

	// HEAD: headers only.
	if rr := r.do("HEAD", "/photos/cat.png?width=32&format=png"); rr.Code != 200 || rr.Body.Len() != 0 || rr.Header().Get("Content-Length") == "" {
		t.Errorf("HEAD: status %d, %d body bytes, Content-Length %q", rr.Code, rr.Body.Len(), rr.Header().Get("Content-Length"))
	}

	// A changed source reprocesses and changes the ETag.
	fsys["photos/cat.png"].ModTime = modNew
	rec3 := r.get("/photos/cat.png?width=32&format=png")
	if r.made.Load() != 2 || rec3.Header().Get("ETag") == etag {
		t.Fatalf("source change: made %d, ETag %q", r.made.Load(), rec3.Header().Get("ETag"))
	}
}

func TestLeftAlone(t *testing.T) {
	fsys := newFS(map[string][]byte{"cat.png": encoded(t, testPicture(8, 8), "png"), "notes.txt": []byte("x")}, modOld)
	r := newRig(t, fsys)
	for _, tc := range []struct{ method, target string }{
		{"GET", "/cat.png"}, {"GET", "/cat.png?foo=bar"}, {"POST", "/cat.png?width=4"},
		{"GET", "/notes.txt?width=4"}, {"GET", "/missing.png?width=4"}, {"GET", "/.hidden.png?width=4"},
		{"GET", "/../cat.png?width=4"},
	} {
		if rec := r.do(tc.method, tc.target); rec.Code != 404 {
			t.Errorf("%s %s: status %d, want the next handler's 404", tc.method, tc.target, rec.Code)
		}
	}
	if r.made.Load() != 0 {
		t.Errorf("made %d images", r.made.Load())
	}
}

func TestStatusCodes(t *testing.T) {
	good := encoded(t, testPicture(64, 48), "png")
	fsys := newFS(map[string][]byte{"a.png": good, "junk.png": []byte("not an image at all"), "big.png": good}, modOld)
	r := newRig(t, fsys, web.WithMaxSize(100, 80, 4000), web.WithMaxQueryLength(60),
		web.WithRejectUnknown(true, "utm_source"), web.WithPresets(map[string]string{"t": "width=8&format=png"}))
	for _, tc := range []struct {
		target string
		want   int
	}{
		{"/a.png?width=10", 200},
		{"/a.png?width=101", 400},
		{"/a.png?width=abc", 400},
		{"/a.png?w=20&width=30", 400},
		{"/a.png?w=20&width=20", 200},
		{"/a.png?width=10&bogus=1", 400},
		{"/a.png?width=10&utm_source=x", 200},
		{"/a.png?width=10&filter=welch", 400},
		{"/a.png?w=70&h=70&fit=stretch&upscale=1", 400},
		{"/a.png?width=10&x=" + strings.Repeat("a", 80), 400},
		{"/a.png?preset=nosuch", 400},
		{"/a.png?preset=t", 200},
		{"/junk.png?width=10", 415},
	} {
		if rec := r.get(tc.target); rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.target, rec.Code, tc.want)
		}
	}
}

func TestSourceLimits(t *testing.T) {
	good := encoded(t, testPicture(64, 48), "png")
	fsys := newFS(map[string][]byte{"a.png": good}, modOld)
	small := newRig(t, fsys, web.WithMaxSourceBytes(int64(len(good))-1))
	if rec := small.get("/a.png?width=10"); rec.Code != 413 {
		t.Errorf("source over the byte limit: status %d", rec.Code)
	}
	px := newRig(t, fsys, web.WithSourceLimits(oneimage.Limits{MaxPixels: 100}))
	if rec := px.get("/a.png?width=10"); rec.Code != 413 {
		t.Errorf("source over the pixel limit: status %d", rec.Code)
	}
	// A declared size far beyond the limits is refused from the header, so
	// nothing close to its pixels is allocated.
	huge := encoded(t, image.NewGray(image.Rect(0, 0, 1, 1)), "png")
	bomb := append([]byte(nil), huge...)
	copy(bomb[16:], []byte{0, 0xff, 0xff, 0xff, 0, 0xff, 0xff, 0xff}) // IHDR width, height (CRC now wrong)
	r := newRig(t, newFS(map[string][]byte{"bomb.png": bomb}, modOld))
	if rec := r.get("/bomb.png?width=10"); rec.Code != 413 && rec.Code != 415 {
		t.Errorf("declared-huge source: status %d", rec.Code)
	}
}

func TestSignedURLs(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	signer := web.NewSigner(key, web.HMACSHA256)
	fsys := newFS(map[string][]byte{"p/cat.png": encoded(t, testPicture(64, 48), "png"), "p/café.png": encoded(t, testPicture(8, 8), "png")}, modOld)
	r := newRig(t, fsys, web.WithSigner(signer), web.WithPresets(map[string]string{"t": "width=8&format=png"}))

	signed := signer.Sign("/p/cat.png?width=8&format=png")
	for _, tc := range []struct {
		target string
		want   int
	}{
		{signed, 200},
		{strings.Replace(signed, "?", "?x=1&", 1), 403}, // any change to the query invalidates
		{"/p/cat.png?width=8&format=png", 403},          // no token
		{"/p/cat.png?width=9&format=png&hmac=" + signed[strings.Index(signed, "hmac=")+5:], 403},
		{"/p/cat.png?width=8&format=png&hmac=00", 403},
		{"/p/cat.png", 404}, // no commands: not processed, no token needed
		{signer.Sign("/p/cat.png?preset=t"), 200},
		{"/p/cat.png?preset=t", 403},
		{signer.Sign("/p/caf%C3%A9.png?width=4&format=png"), 200}, // the path is signed decoded
	} {
		if rec := r.get(tc.target); rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.target, rec.Code, tc.want)
		}
	}
	// The hmac parameter may sit anywhere in the query.
	tok := signed[strings.Index(signed, "hmac=")+5:]
	if rec := r.get("/p/cat.png?hmac=" + tok + "&width=8&format=png"); rec.Code != 200 {
		t.Errorf("hmac first: status %d", rec.Code)
	}
	if !signer.Verify("/p/cat.png", "width=8&format=png&hmac="+tok) || signer.Verify("/p/dog.png", "width=8&format=png&hmac="+tok) {
		t.Error("Verify")
	}
	if got := web.NewSigner(nil, web.HMACSHA256).Sign("/a.png?w=1"); got != "/a.png?w=1" {
		t.Errorf("a disabled signer changed the URL: %s", got)
	}
}

func TestHMACKnownAnswers(t *testing.T) {
	// RFC 4231 test case 2.
	got := web.NewSigner([]byte("Jefe"), web.HMACSHA256).Token("what do ya want for nothing?")
	if want := "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843"; got != want {
		t.Errorf("sha256 %s", got)
	}
	got = web.NewSigner([]byte("Jefe"), web.HMACSHA384).Token("what do ya want for nothing?")
	if want := "af45d2e376484031617f78d2b58a6b1b9c7ef464f5a01b47e42ec3736322445e8e2240ca5e69e2c78b3239ecfab21649"; got != want {
		t.Errorf("sha384 %s", got)
	}
	if web.SignedText("/a.png", "w=1") != "/a.png?w=1" {
		t.Error("SignedText")
	}
}

// TestSingleFlight sends many identical requests at once: the image is made
// once and every client gets it.
func TestSingleFlight(t *testing.T) {
	src := encoded(t, testPicture(64, 48), "png")
	fsys := newFS(map[string][]byte{"a.png": src}, modOld)
	r := newRig(t, fsys, web.WithEncodeHook(func(ctx context.Context, img *oneimage.Image) (*oneimage.Image, error) {
		time.Sleep(100 * time.Millisecond) // long enough for every request to join
		return img, nil
	}))
	const n = 24
	var wg sync.WaitGroup
	bodies := make([][]byte, n)
	codes := make([]int, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := r.get("/a.png?width=16&format=png")
			codes[i], bodies[i] = rec.Code, rec.Body.Bytes()
		}()
	}
	wg.Wait()
	for i := range n {
		if codes[i] != 200 || !bytes.Equal(bodies[i], bodies[0]) {
			t.Fatalf("request %d: status %d", i, codes[i])
		}
	}
	if got := r.made.Load(); got != 1 {
		t.Errorf("made %d images for %d identical requests", got, n)
	}
}

func TestClientLeavesWithoutCancellingTheWork(t *testing.T) {
	fsys := newFS(map[string][]byte{"a.png": encoded(t, testPicture(64, 48), "png")}, modOld)
	release := make(chan struct{})
	r := newRig(t, fsys, web.WithEncodeHook(func(ctx context.Context, img *oneimage.Image) (*oneimage.Image, error) {
		<-release
		return img, ctx.Err()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/a.png?width=16&format=png", nil).WithContext(ctx)
	done := make(chan struct{})
	go func() { r.h.ServeHTTP(httptest.NewRecorder(), req); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for r.made.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r.made.Load() != 1 {
		t.Fatal("the work was cancelled with the client")
	}
	if rec := r.get("/a.png?width=16&format=png"); rec.Code != 200 || r.made.Load() != 1 {
		t.Errorf("the finished work was not cached: status %d, made %d", rec.Code, r.made.Load())
	}
}

func TestPipeline(t *testing.T) {
	pic := testPicture(64, 48)
	src := encoded(t, pic, "png")
	fsys := newFS(map[string][]byte{"a.png": src}, modOld)
	r := newRig(t, fsys)
	size := func(target string) (int, int, string) {
		t.Helper()
		rec := r.get(target)
		if rec.Code != 200 {
			t.Fatalf("%s: status %d", target, rec.Code)
		}
		img := decodeBody(t, rec)
		return img.Width(), img.Height(), img.Format
	}
	for _, tc := range []struct {
		target string
		w, h   int
		format string
	}{
		{"/a.png?width=32", 32, 24, "png"},
		{"/a.png?height=12", 16, 12, "png"},
		{"/a.png?w=40&h=40", 40, 30, "png"},
		{"/a.png?w=40&h=40&fit=cover", 40, 40, "png"},
		{"/a.png?w=40&h=40&fit=pad&bg=red", 40, 40, "png"},
		{"/a.png?w=40&h=20&fit=stretch", 40, 20, "png"},
		{"/a.png?w=128", 64, 48, "png"},
		{"/a.png?w=128&upscale=1", 128, 96, "png"},
		{"/a.png?w=20&h=20&fit=cover&focus=0.1,0.9", 20, 20, "png"},
		{"/a.png?w=20&format=jpeg", 20, 15, "jpeg"},
		{"/a.png?w=20&format=webp&q=60", 20, 15, "webp"},
		{"/a.png?w=20&format=gif", 20, 15, "gif"},
		{"/a.png?w=20&format=bmp", 20, 15, "bmp"},
	} {
		if w, h, f := size(tc.target); w != tc.w || h != tc.h || f != tc.format {
			t.Errorf("%s: got %dx%d %s, want %dx%d %s", tc.target, w, h, f, tc.w, tc.h, tc.format)
		}
	}
	// A format the source has but the processor does not allow falls back to PNG.
	r2 := newRig(t, newFS(map[string][]byte{"a.jpg": encoded(t, pic, "jpeg")}, modOld), web.WithAllowedFormats("png"))
	if rec := r2.get("/a.jpg?w=20"); rec.Code != 200 || decodeBody(t, rec).Format != "png" {
		t.Errorf("source format not allowed: status %d", rec.Code)
	}
}

// TestFocusKeepsTheFocalPoint checks that the crop window follows the focus:
// a bright block in the top-left corner shows with focus at 0,0 and not at 1,1.
func TestFocusKeepsTheFocalPoint(t *testing.T) {
	fsys := newFS(map[string][]byte{"a.png": encoded(t, testPicture(120, 40), "png")}, modOld)
	r := newRig(t, fsys)
	corner := func(q string) color.NRGBA {
		rec := r.get("/a.png?w=40&h=40&fit=cover&format=png&" + q)
		img := decodeBody(t, rec)
		return color.NRGBAModel.Convert(img.At(1, 1)).(color.NRGBA)
	}
	if c := corner("focus=0,0"); c.R != 255 || c.G != 255 || c.B != 0 {
		t.Errorf("focus 0,0 lost the corner block: %v", c)
	}
	if c := corner("focus=1,1"); c.B == 0 && c.R == 255 && c.G == 255 {
		t.Errorf("focus 1,1 kept the corner block: %v", c)
	}
}

// TestReducedDecodeMatchesFullDecode checks the shrink-on-load path: the size
// is the one a full decode would give, and the pixels stay close.
func TestReducedDecodeMatchesFullDecode(t *testing.T) {
	pic := testPicture(480, 320)
	jpg := encoded(t, pic, "jpeg")
	fsys := newFS(map[string][]byte{"a.jpg": jpg}, modOld)
	r := newRig(t, fsys)
	for _, q := range []string{"w=60", "w=60&h=60&fit=cover", "w=60&h=60&fit=pad&bg=00ff00", "w=61&h=33&fit=stretch", "w=90&h=30&fit=cover&anchor=top"} {
		q += "&format=png"
		rec := r.get("/a.jpg?" + q)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", q, rec.Code)
		}
		got := decodeBody(t, rec)
		// The reference: full decode, then the same resize.
		full, err := oneimage.DecodeBytes(jpg)
		if err != nil {
			t.Fatal(err)
		}
		c, err := r.p.ParseQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		want, err := oneimage.Resize(c.Width, c.Height, oneimage.WithFit(c.Fit), oneimage.WithAnchor(c.Anchor),
			oneimage.WithBackground(c.Background)).Apply(full)
		if err != nil {
			t.Fatal(err)
		}
		if got.Width() != want.Width() || got.Height() != want.Height() {
			t.Fatalf("%s: got %dx%d, want %dx%d", q, got.Width(), got.Height(), want.Width(), want.Height())
		}
		var sum, n int
		for y := 0; y < got.Height(); y++ {
			for x := 0; x < got.Width(); x++ {
				a := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
				b := color.NRGBAModel.Convert(want.At(x, y)).(color.NRGBA)
				sum += abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
				n += 3
			}
		}
		if mean := float64(sum) / float64(n); mean > 2 {
			t.Errorf("%s: mean difference %.2f per channel against the full decode", q, mean)
		}
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func TestMetadataAndOrientation(t *testing.T) {
	src, err := oneimage.EncodeBytes(testPicture(24, 18), "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	img, _ := oneimage.DecodeBytes(src)
	img.Metadata.Orientation = 6
	img.Metadata.Exif = []byte("MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	img.Metadata.XMP = []byte("<x:xmpmeta/>")
	src, err = oneimage.EncodeBytes(img, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	fsys := newFS(map[string][]byte{"a.png": src}, modOld)
	r := newRig(t, fsys)
	rec := r.get("/a.png?format=png&w=12")
	if got := decodeBody(t, rec); got.Width() != 12 || got.Height() != 16 || len(got.Metadata.XMP) != 0 {
		t.Errorf("default: %dx%d, xmp %d bytes", got.Width(), got.Height(), len(got.Metadata.XMP))
	}
	rec = r.get("/a.png?format=png&orient=0&w=12")
	if got := decodeBody(t, rec); got.Width() != 12 || got.Height() != 9 {
		t.Errorf("orient=0: %dx%d", got.Width(), got.Height())
	}
	keep := newRig(t, fsys, web.WithKeepMetadata(true))
	rec = keep.get("/a.png?format=png&w=12")
	if got := decodeBody(t, rec); len(got.Metadata.XMP) == 0 {
		t.Error("WithKeepMetadata dropped the XMP block")
	}
}

func TestPresetsOnly(t *testing.T) {
	fsys := newFS(map[string][]byte{"a.png": encoded(t, testPicture(64, 48), "png")}, modOld)
	r := newRig(t, fsys, web.WithPresetsOnly(true), web.WithPresets(map[string]string{"thumb": "width=12&height=12&fit=cover&format=png"}))
	rec := r.get("/a.png?preset=thumb&width=100&format=jpeg&q=1")
	if got := decodeBody(t, rec); rec.Code != 200 || got.Width() != 12 || got.Format != "png" {
		t.Errorf("preset with extras: status %d", rec.Code)
	}
	if rec := r.get("/a.png?width=10"); rec.Code != 404 {
		t.Errorf("command without a preset: status %d, want 404", rec.Code)
	}
}

func TestParseHookAndPresetOverride(t *testing.T) {
	fsys := newFS(map[string][]byte{"a.png": encoded(t, testPicture(64, 48), "png")}, modOld)
	r := newRig(t, fsys,
		web.WithPresets(map[string]string{"thumb": "width=12&height=12&fit=cover&format=png"}),
		web.WithParseHook(func(req *http.Request, c *web.Commands) error {
			if c.Width > 40 {
				c.Width = 40
			}
			return nil
		}))
	rec := r.get("/a.png?preset=thumb&width=16")
	if got := decodeBody(t, rec); got.Width() != 16 || got.Height() != 12 {
		t.Errorf("explicit width over the preset: %dx%d", got.Width(), got.Height())
	}
	if rec := r.get("/a.png?width=4000&format=png"); rec.Code != 200 {
		t.Errorf("hook did not run: %d", rec.Code)
	} else if got := decodeBody(t, rec); got.Width() != 40 && got.Width() != 64 {
		t.Errorf("hook result %d wide", got.Width())
	}
}

func TestCanonicalCommands(t *testing.T) {
	p, err := web.New()
	if err != nil {
		t.Fatal(err)
	}
	canon := func(q string) string {
		c, err := p.ParseQuery(q)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		return c.String()
	}
	if got, want := canon("width=400&format=webp&q=80"), "v1;w=400;fit=Contain;anchor=Center;filter=Auto;up=0;fmt=webp;q=80;orient=1;meta=0"; got != want {
		t.Errorf("documented example: %s", got)
	}
	same := [][]string{
		{"w=20&h=16", "HEIGHT=16&Width=20", "height=16&width=20&utm=1"},
		{"w=20&h=20&fit=pad&bg=ff0000", "w=20&h=20&fit=pad&bg=%23f00", "w=20&h=20&fit=pad&bg=255,0,0,255", "w=20&h=20&fit=pad&bg=RED", "w=20&h=20&fit=pad&color=red&bgcolor=red"},
		{"rmode=crop&w=20&h=16", "fit=cover&upscale=1&w=20&h=16", "fit=crop&upscale=true&w=20&h=16"},
		{"rmode=stretch&w=20&h=16", "fit=stretch&w=20&h=16"},
		{"rmode=boxpad&w=20&h=16", "fit=pad&upscale=0&w=20&h=16"},
		{"rsampler=bicubic&w=20", "filter=catmullrom&w=20"},
		{"w=20&anchor=top-left&h=2&fit=cover", "w=20&ranchor=TopLeft&h=2&fit=cover"},
		{"w=20&compand=true", "w=20"},
	}
	for _, group := range same {
		for _, q := range group[1:] {
			if a, b := canon(group[0]), canon(q); a != b {
				t.Errorf("%q and %q differ:\n  %s\n  %s", group[0], q, a, b)
			}
		}
	}
	if canon("w=20") == canon("w=20&format=png") || canon("w=20&q=50&format=jpeg") == canon("w=20&format=jpeg") {
		t.Error("different commands share a canonical string")
	}
	for _, bad := range []string{"width=0", "width=-1", "width=99999", "w=1&width=2", "quality=0", "quality=101", "format=tiff",
		"fit=bogus", "anchor=up", "focus=2,0", "focus=1", "bg=zzz", "upscale=maybe", "orient=2", "rmode=manual", "rsampler=welch",
		"rmode=pad&fit=cover", "w=%zz"} {
		if _, err := p.ParseQuery("w=10&" + bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := p.ParseQuery("utm=1&foo=bar"); err != web.ErrNoCommands {
		t.Errorf("no commands: %v", err)
	}
	if _, err := p.ParseQuery("w=0"); err == nil || !strings.Contains(err.Error(), "invalid image command") {
		t.Errorf("error text: %v", err)
	}
}

func TestDiskCacheLayout(t *testing.T) {
	dir := t.TempDir()
	c, err := web.NewDiskCache(dir, web.WithHashLength(40), web.WithFolderDepth(1), web.WithFolderNameLength(3))
	if err != nil {
		t.Fatal(err)
	}
	hash := web.CacheHash("/a.png\nv1")
	e := web.CacheEntry{ContentType: "image/png", Data: []byte("data"), SourceModTime: modOld, SourceSize: 9}
	if err := c.Set(context.Background(), hash, e); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{hash[:3] + "/" + hash[:40] + ".img", hash[:3] + "/" + hash[:40] + ".meta"} {
		if _, err := io.ReadAll(mustOpen(t, dir+"/"+f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	got, ok, err := c.Get(context.Background(), hash)
	if err != nil || !ok || string(got.Data) != "data" || got.ContentType != "image/png" || !got.SourceModTime.Equal(modOld) || got.SourceSize != 9 {
		t.Errorf("Get: %+v %v %v", got, ok, err)
	}
	// A different hash with the same shortened name is a miss, not a wrong image.
	other := hash[:40] + strings.Repeat("0", 24)
	if other == hash {
		other = hash[:40] + strings.Repeat("1", 24)
	}
	if _, ok, _ := c.Get(context.Background(), other); ok {
		t.Error("a name collision returned the other entry")
	}
	if _, ok, _ := c.Get(context.Background(), "../../etc/passwd"); ok {
		t.Error("a non-hash name was looked up")
	}
	if err := c.Set(context.Background(), "../x", e); err == nil {
		t.Error("Set accepted a non-hash name")
	}
	if _, err := web.NewDiskCache(dir, web.WithHashLength(5)); err == nil {
		t.Error("hash length 5 accepted")
	}
	if _, err := web.NewDiskCache(dir, web.WithHashLength(12), web.WithFolderDepth(8)); err == nil {
		t.Error("folders longer than the name accepted")
	}
}

func mustOpen(t *testing.T, name string) io.Reader {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b)
}

func TestFSProviderRefusesEscapes(t *testing.T) {
	fsys := newFS(map[string][]byte{"a.png": {1}, ".secret.png": {1}, ".d/b.png": {1}, "out.png": {1}}, modOld)
	p := web.FSProvider(fsys, "/in")
	ctx := context.Background()
	for path, want := range map[string]bool{"/in/a.png": true, "/in/.secret.png": false, "/in/.d/b.png": false,
		"/out.png": false, "/in/../out.png": false, "/in/": false, "/in/a.png/": false, "/in//a.png": false, "/in/a\x00.png": false} {
		_, err := p.Find(ctx, path)
		if (err == nil) != want {
			t.Errorf("%q: found %v, want %v", path, err == nil, want)
		}
	}
}

func TestProcessAll(t *testing.T) {
	fsys := newFS(map[string][]byte{"a.png": encoded(t, testPicture(64, 48), "png")}, modOld)
	r := newRig(t, fsys, web.WithProcessAll(true), web.WithMaxSize(4096, 4096, 100))
	if rec := r.get("/a.png"); rec.Code != 400 {
		t.Errorf("a plain request over the pixel limit: %d", rec.Code)
	}
	r = newRig(t, fsys, web.WithProcessAll(true))
	if rec := r.get("/a.png"); rec.Code != 200 || r.made.Load() != 1 {
		t.Errorf("a plain request: %d, made %d", rec.Code, r.made.Load())
	}
}

// TestReducedDecodeOfOrientedJPEG checks that the plan knows the orientation
// swaps the sides before choosing how far to shrink on load.
func TestReducedDecodeOfOrientedJPEG(t *testing.T) {
	img, err := oneimage.DecodeBytes(encoded(t, testPicture(480, 320), "png"))
	if err != nil {
		t.Fatal(err)
	}
	img.Metadata.Orientation = 6
	img.Metadata.Exif = []byte("MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	jpg, err := oneimage.EncodeBytes(img, "jpeg", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, newFS(map[string][]byte{"a.jpg": jpg}, modOld))
	for _, tc := range []struct {
		q    string
		w, h int
	}{{"w=40", 40, 60}, {"h=40", 27, 40}, {"w=40&h=40&fit=cover", 40, 40}, {"w=70&h=70&fit=pad", 70, 70}} {
		rec := r.get("/a.jpg?" + tc.q)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", tc.q, rec.Code)
		}
		if got := decodeBody(t, rec); got.Width() != tc.w || got.Height() != tc.h {
			t.Errorf("%s: got %dx%d, want %dx%d", tc.q, got.Width(), got.Height(), tc.w, tc.h)
		}
	}
}

// testWriter fails the test on any logged error.
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Errorf("error log: %s", p)
	return len(p), nil
}
