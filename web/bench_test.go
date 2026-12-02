package web_test

import (
	"image"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/fstest"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/web"
)

var (
	bigOnce sync.Once
	bigJPEG []byte
)

// bigPhoto is a 6000 by 4000 (24 MP) photograph-like JPEG, made once.
func bigPhoto(b *testing.B) []byte {
	bigOnce.Do(func() {
		img := image.NewNRGBA(image.Rect(0, 0, 6000, 4000))
		seed := uint32(1)
		for y := 0; y < 4000; y++ {
			row := img.Pix[y*img.Stride : y*img.Stride+6000*4]
			for x := 0; x < 6000; x++ {
				seed = seed*1664525 + 1013904223
				n := uint8(seed >> 29) // a little noise, as a sensor leaves
				row[4*x] = uint8(x*255/6000) + n
				row[4*x+1] = uint8(y*255/4000) + n
				row[4*x+2] = uint8((x/50+y/50)%2*120) + n
				row[4*x+3] = 255
			}
		}
		var err error
		bigJPEG, err = oneimage.EncodeBytes(img, "jpeg", &oneimage.JPEGOptions{Quality: 90})
		if err != nil {
			b.Fatal(err)
		}
	})
	return bigJPEG
}

func benchHandler(b *testing.B, withCache bool) http.Handler {
	fsys := fstest.MapFS{"photos/big.jpg": {Data: bigPhoto(b), ModTime: modOld}}
	opts := []web.Option{web.WithProvider(web.FSProvider(fsys, "")), web.WithMaxSize(4096, 4096, 1<<25)}
	if withCache {
		c, err := web.NewDiskCache(b.TempDir())
		if err != nil {
			b.Fatal(err)
		}
		opts = append(opts, web.WithCache(c))
	}
	p, err := web.New(opts...)
	if err != nil {
		b.Fatal(err)
	}
	return p.Handler(http.NotFoundHandler())
}

func benchRequest(b *testing.B, h http.Handler, target string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func checkThumb(b *testing.B, rec *httptest.ResponseRecorder, format string) {
	b.Helper()
	img, err := oneimage.DecodeBytes(rec.Body.Bytes())
	if rec.Code != 200 || err != nil || img.Format != format || img.Width() != 400 || img.Height() != 267 {
		b.Fatalf("status %d, %v", rec.Code, err)
	}
}

// BenchmarkColdRequest is a 24 MP JPEG to a 400 px wide JPEG with nothing
// cached: shrink-on-load decode, resize and encode.
func BenchmarkColdRequest(b *testing.B) {
	h := benchHandler(b, false)
	checkThumb(b, benchRequest(b, h, "/photos/big.jpg?width=400"), "jpeg")
	b.ReportAllocs()
	for b.Loop() {
		benchRequest(b, h, "/photos/big.jpg?width=400")
	}
}

// BenchmarkColdRequestWebP is the same request answered as WebP.
func BenchmarkColdRequestWebP(b *testing.B) {
	h := benchHandler(b, false)
	checkThumb(b, benchRequest(b, h, "/photos/big.jpg?width=400&format=webp"), "webp")
	b.ReportAllocs()
	for b.Loop() {
		benchRequest(b, h, "/photos/big.jpg?width=400&format=webp")
	}
}

// BenchmarkCachedRequest is the same request served from the disk cache.
func BenchmarkCachedRequest(b *testing.B) {
	h := benchHandler(b, true)
	checkThumb(b, benchRequest(b, h, "/photos/big.jpg?width=400"), "jpeg")
	b.ReportAllocs()
	for b.Loop() {
		benchRequest(b, h, "/photos/big.jpg?width=400")
	}
}

// BenchmarkNotModified is a revalidation: the answer is a 304 without a cache read.
func BenchmarkNotModified(b *testing.B) {
	h := benchHandler(b, true)
	etag := benchRequest(b, h, "/photos/big.jpg?width=400").Header().Get("ETag")
	if rec := benchRequest(b, h, "/photos/big.jpg?width=400", "If-None-Match", etag); rec.Code != 304 {
		b.Fatalf("status %d", rec.Code)
	}
	b.ReportAllocs()
	for b.Loop() {
		benchRequest(b, h, "/photos/big.jpg?width=400", "If-None-Match", etag)
	}
}
