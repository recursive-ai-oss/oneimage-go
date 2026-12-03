package web_test

import (
	"fmt"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"testing/fstest"
	"time"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/web"
)

// exampleServer serves one 64 by 48 PNG, "/photos/cat.png", through the middleware.
func exampleServer(opts ...web.Option) (*web.Processor, http.Handler) {
	png, _ := oneimage.EncodeBytes(image.NewNRGBA(image.Rect(0, 0, 64, 48)), "png", nil)
	fsys := fstest.MapFS{"photos/cat.png": {Data: png, ModTime: time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)}}
	p, err := web.New(append([]web.Option{web.WithProvider(web.FSProvider(fsys, ""))}, opts...)...)
	if err != nil {
		panic(err)
	}
	return p, p.Handler(http.NotFoundHandler())
}

// The middleware answers requests for images that carry commands and passes
// everything else on.
func ExampleProcessor_Handler() {
	_, h := exampleServer()
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", target, nil))
		return rec
	}
	rec := get("/photos/cat.png?width=32&format=webp")
	img, _ := oneimage.DecodeBytes(rec.Body.Bytes())
	fmt.Println(rec.Code, rec.Header().Get("Content-Type"), img.Width(), img.Height())

	// A request without commands goes to the next handler.
	fmt.Println(get("/photos/cat.png").Code)

	// A client that kept the ETag gets a 304 without a body.
	req := httptest.NewRequest("GET", "/photos/cat.png?width=32&format=webp", nil)
	req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	cond := httptest.NewRecorder()
	h.ServeHTTP(cond, req)
	fmt.Println(cond.Code, cond.Body.Len())
	// Output:
	// 200 image/webp 32 24
	// 404
	// 304 0
}

// Aliases, case, order and unknown parameters give one canonical string, which
// is the cache key's command part.
func ExampleProcessor_ParseQuery() {
	p, _ := web.New()
	a, _ := p.ParseQuery("width=400&format=webp&q=80")
	b, _ := p.ParseQuery("utm_source=x&Q=80&FM=webp&w=400")
	fmt.Println(a)
	fmt.Println(a == b)
	_, err := p.ParseQuery("width=0")
	fmt.Println(err)
	// Output:
	// v1;w=400;fit=Contain;anchor=Center;filter=Auto;up=0;fmt=webp;q=80;orient=1;meta=0
	// true
	// web: invalid image command "width": must be a whole number from 1 to 4096
}

// With a signing key, only URLs made by the signer are served.
func ExampleSigner() {
	signer := web.NewSigner([]byte("0123456789abcdef0123456789abcdef"), web.HMACSHA256)
	_, h := exampleServer(web.WithSigner(signer))
	code := func(target string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", target, nil))
		return rec.Code
	}
	url := signer.Sign("/photos/cat.png?width=16")
	fmt.Println(code(url), code("/photos/cat.png?width=16"), code("/photos/cat.png?width=17&"+url[len("/photos/cat.png?width=16&"):]))
	// Output: 200 403 403
}

// Presets turn a short name into a stored command string; with presets only,
// nothing else in the query is honoured, so the set of results is bounded.
func ExampleWithPresetsOnly() {
	_, h := exampleServer(
		web.WithPresets(map[string]string{"thumb": "width=16&height=16&fit=cover&format=png"}),
		web.WithPresetsOnly(true))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/photos/cat.png?preset=thumb&width=999&format=jpeg", nil))
	img, _ := oneimage.DecodeBytes(rec.Body.Bytes())
	fmt.Println(rec.Code, img.Format, img.Width(), img.Height())
	// Output: 200 png 16 16
}

// A disk cache keeps results across requests and restarts. A changed source
// (modification time or size) makes the next request process again.
func ExampleDiskCache() {
	dir, _ := os.MkdirTemp("", "web-example-")
	defer os.RemoveAll(dir)
	cache, _ := web.NewDiskCache(dir)
	made := 0
	_, h := exampleServer(web.WithCache(cache), web.WithProcessedHook(func(web.Processed) { made++ }))
	for range 3 {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/photos/cat.png?width=20", nil))
	}
	fmt.Println("images made:", made)
	// Output: images made: 1
}

// A transparent picture served as JPEG is flattened onto white unless the
// processor, or the request, names another colour.
func ExampleWithFlattenColor() {
	_, h := exampleServer(web.WithFlattenColor(color.NRGBA{R: 255, A: 255}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/photos/cat.png?width=16&format=jpeg", nil))
	img, _ := oneimage.DecodeBytes(rec.Body.Bytes())
	r, g, b, _ := img.At(8, 6).RGBA()
	fmt.Println(r>>8 > 200, g>>8 < 50, b>>8 < 50)
	// Output: true true true
}

// A registry limits the codecs a processor uses; here only PNG is known, so a
// WebP result cannot be written.
func ExampleWithRegistry() {
	png, _ := oneimage.LookupFormat("png")
	reg, _ := oneimage.NewRegistry(png)
	_, h := exampleServer(web.WithRegistry(reg))
	get := func(target string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", target, nil))
		return rec.Code
	}
	fmt.Println(get("/photos/cat.png?width=16&format=png"), get("/photos/cat.png?width=16&format=webp"))
	// Output: 200 422
}
