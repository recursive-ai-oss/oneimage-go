package web_test

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"recursiveai.org/go/oneimage/web"
)

func TestNotFoundMatchesFSErrNotExist(t *testing.T) {
	if !errors.Is(web.ErrNotFound, fs.ErrNotExist) {
		t.Fatal("ErrNotFound does not match fs.ErrNotExist")
	}
	p := web.FSProvider(fstest.MapFS{}, "/img")
	_, err := p.Find(context.Background(), "/img/none.png")
	if !errors.Is(err, web.ErrNotFound) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%v", err)
	}
	// A provider that returns the file system's own miss is a 404, not a 502.
	miss := web.ProviderFunc(func(context.Context, string) (web.Source, error) { return web.Source{}, fs.ErrNotExist })
	pr, err := web.New(web.WithProvider(miss))
	if err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	rec := httptest.NewRecorder()
	pr.Handler(next).ServeHTTP(rec, httptest.NewRequest("GET", "/a.png?width=10", nil))
	if rec.Code == http.StatusBadGateway {
		t.Fatalf("an fs miss answered %d", rec.Code)
	}
}

// On/off options take a value, so a later one can undo an earlier one.
func TestOnOffOptionsTakeABool(t *testing.T) {
	p, err := web.New(web.WithPresetsOnly(true), web.WithPresetsOnly(false), web.WithPresets(map[string]string{"s": "width=10"}))
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.ParseQuery("width=20")
	if err != nil || c.Width != 20 {
		t.Fatalf("presets-only was not switched off: %v %+v", err, c)
	}
	p, err = web.New(web.WithCompatibleCommands(true))
	if err != nil {
		t.Fatal(err)
	}
	c, _ = p.ParseQuery("width=20&height=20")
	if !c.Upscale || c.Fit.String() != "cover" {
		t.Fatalf("compatible defaults: %+v", c)
	}
	p, _ = web.New(web.WithCompatibleCommands(true), web.WithCompatibleCommands(false))
	c, _ = p.ParseQuery("width=20&height=20")
	if c.Upscale || c.Fit.String() != "contain" {
		t.Fatalf("defaults back: %+v", c)
	}
	p, _ = web.New(web.WithRejectUnknown(true), web.WithRejectUnknown(false))
	if _, err := p.ParseQuery("width=20&nope=1"); err != nil {
		t.Fatalf("reject was not switched off: %v", err)
	}
}

func TestDiskCacheOptionsAreNamedWith(t *testing.T) {
	if _, err := web.NewDiskCache(t.TempDir(), web.WithFolderDepth(2), web.WithFolderNameLength(3), web.WithHashLength(40)); err != nil {
		t.Fatal(err)
	}
	if web.HMACSHA256.String() == "" || web.HMACSHA384 == web.HMACSHA512 {
		t.Fatal("algorithms")
	}
}
