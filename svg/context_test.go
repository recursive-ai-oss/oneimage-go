package svg

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/text"
)

// stopAfter is a context that reports cancellation after n checks: the number
// of checks a render made is the work bound, independent of timing.
type stopAfter struct {
	context.Context
	n     int64
	calls atomic.Int64
}

func (s *stopAfter) Err() error {
	if s.calls.Add(1) > s.n {
		return context.Canceled
	}
	return nil
}

func TestRenderStopsWhenCancelled(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64">`)
	for range 5000 {
		b.WriteString(`<rect width="8" height="8" fill="red"/>`)
	}
	b.WriteString(`</svg>`)
	ctx := &stopAfter{Context: context.Background(), n: 10}
	_, err := RenderContext(ctx, []byte(b.String()), 64, 64)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	// Parse, the band check and a handful of elements; not the 5000 drawn.
	if got := ctx.calls.Load(); got > 20 {
		t.Errorf("%d context checks after cancellation at 10: the render ran on", got)
	}
}

func TestFilterPrimitivesCheckContext(t *testing.T) {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><filter id="f">` +
		strings.Repeat(`<feOffset dx="1"/>`, 40) + `</filter><rect width="16" height="16" filter="url(#f)"/></svg>`
	ctx := &stopAfter{Context: context.Background(), n: 6}
	_, err := RenderContext(ctx, []byte(doc), 32, 32)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if got := ctx.calls.Load(); got > 12 {
		t.Errorf("%d checks: the filter ran its remaining primitives", got)
	}
	if _, err := RenderContext(context.Background(), []byte(doc), 32, 32); err != nil {
		t.Errorf("a live context must not change the render: %v", err)
	}
}

// A collection filled from a file system serves the document's text, with the
// same pixels as the same font given as bytes.
func TestWithFontsCollection(t *testing.T) {
	data, err := os.ReadFile(textFonts + "own/KitBox-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	coll := text.NewFontCollection()
	if _, err := coll.AddFS(fstest.MapFS{"fonts/KitBox-Regular.ttf": {Data: data}}, "fonts"); err != nil {
		t.Fatal(err)
	}
	doc := textDoc(`<text x="5" y="30">Boxes</text>`)
	got, err := Render([]byte(doc), 100, 60, WithFonts(coll), WithSystemFonts(false))
	if err != nil {
		t.Fatal(err)
	}
	want := textRender(t, doc)
	if !samePixels(got, want) {
		t.Error("a font collection renders differently from the same font given as bytes")
	}
	if _, _, _, _, n := inkBox(got, anyInk); n == 0 {
		t.Error("the collection's font drew nothing")
	}
}

// The registered decoder gets the caller's context, so a heavy document is
// stopped through the happy path too.
func TestDecodeContextStopsRegisteredDecoder(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64">`)
	for range 5000 {
		b.WriteString(`<rect width="8" height="8" fill="red"/>`)
	}
	b.WriteString(`</svg>`)
	ctx := &stopAfter{Context: context.Background(), n: 10}
	_, err := oneimage.DecodeBytesContext(ctx, []byte(b.String()))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if got := ctx.calls.Load(); got > 25 {
		t.Errorf("%d context checks after cancellation at 10: the render ran on", got)
	}
	if _, err := oneimage.DecodeBytesContext(context.Background(), []byte(b.String())); err != nil {
		t.Errorf("a live context must not change the result: %v", err)
	}
}
