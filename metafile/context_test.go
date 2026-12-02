package metafile

import (
	"context"
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"

	"recursiveai.org/go/oneimage"
)

// stopAfter is a context that reports cancellation after n checks; the count
// of checks is the work bound.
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

func manyRectangles(n int) [][]byte {
	rec := make([]byte, 24)
	binary.LittleEndian.PutUint32(rec, 43) // RECTANGLE
	binary.LittleEndian.PutUint32(rec[4:], 24)
	binary.LittleEndian.PutUint32(rec[16:], 5)
	binary.LittleEndian.PutUint32(rec[20:], 5)
	out := make([][]byte, n)
	for i := range out {
		out[i] = rec
	}
	return out
}

func TestParseStopsWhenCancelled(t *testing.T) {
	emf := testEMF(40, 30, manyRectangles(5000)...)
	ctx := &stopAfter{Context: context.Background(), n: 20}
	_, err := ParseContext(ctx, emf)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if got := ctx.calls.Load(); got > 25 {
		t.Errorf("%d checks: parsing ran on after cancellation", got)
	}
	if _, err := ParseContext(context.Background(), emf); err != nil {
		t.Errorf("a live context must not change the result: %v", err)
	}
}

// A cancelled read of a WMF whose embedded EMF is being played is an error,
// not a fall-back to the WMF records.
func TestParseEmbeddedStopsWhenCancelled(t *testing.T) {
	wmf := testWMFEmbedding(testEMF(40, 30, manyRectangles(2000)...), 4096)
	ctx := &stopAfter{Context: context.Background(), n: 30}
	_, err := ParseContext(ctx, wmf)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if got := ctx.calls.Load(); got > 40 {
		t.Errorf("%d checks after cancellation at 30", got)
	}
}

func TestRenderStopsWhenCancelled(t *testing.T) {
	doc, err := Parse(testEMF(40, 30, manyRectangles(3000)...))
	if err != nil {
		t.Fatal(err)
	}
	ctx := &stopAfter{Context: context.Background(), n: 10}
	_, err = doc.RenderContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if got := ctx.calls.Load(); got > 12 {
		t.Errorf("%d checks: rendering ran on after cancellation", got)
	}
}

func TestPlayStopsWhenCancelled(t *testing.T) {
	doc, err := Parse(testEMF(40, 30, manyRectangles(500)...))
	if err != nil {
		t.Fatal(err)
	}
	ctx := &stopAfter{Context: context.Background(), n: 5}
	seen := 0
	err = doc.PlayContext(ctx, Visitor{FillPath: func(FillPath) { seen++ }, StrokePath: func(StrokePath) { seen++ }})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if seen > 5 {
		t.Errorf("%d commands played after cancellation at 5", seen)
	}
	if err := doc.PlayContext(context.Background(), Visitor{}); err != nil {
		t.Errorf("a live context failed: %v", err)
	}
}

// The registered decoders get the caller's context, so a large metafile is
// stopped through oneimage.DecodeContext.
func TestDecodeContextStopsRegisteredDecoder(t *testing.T) {
	emf := testEMF(40, 30, manyRectangles(5000)...)
	ctx := &stopAfter{Context: context.Background(), n: 20}
	_, err := oneimage.DecodeBytesContext(ctx, emf)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if got := ctx.calls.Load(); got > 40 {
		t.Errorf("%d checks: the decode ran on after cancellation", got)
	}
	if _, err := oneimage.DecodeBytesContext(context.Background(), emf); err != nil {
		t.Errorf("a live context must not change the result: %v", err)
	}
}
