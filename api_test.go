package oneimage

import (
	"errors"
	"image"
	"testing"
)

// testRegistry builds a registry for a test and panics when a format is bad.
func testRegistry(formats ...Format) *Registry {
	r, err := NewRegistry(formats...)
	if err != nil {
		panic(err)
	}
	return r
}

func TestNewRegistryReportsBadFormats(t *testing.T) {
	png, _ := LookupFormat("png")
	sniff := func([]byte) bool { return false }
	r, err := NewRegistry(png, Format{Name: "", Sniff: sniff}, Format{Name: "png", Sniff: sniff}, Format{Name: "nosniff"})
	if r != nil || !errors.Is(err, ErrOperation) {
		t.Fatalf("got %v, %v", r, err)
	}
	if u, ok := err.(interface{ Unwrap() []error }); !ok || len(u.Unwrap()) != 3 {
		t.Errorf("want 3 joined failures, got %v", err)
	}
	if r, err := NewRegistry(png); err != nil || r == nil {
		t.Errorf("a good registry: %v %v", r, err)
	}
}

func TestCheckMethodsResolveTheReceiver(t *testing.T) {
	var zero Limits
	if err := zero.CheckFrame("x", 100, 100); err != nil {
		t.Errorf("zero limits mean the defaults: %v", err)
	}
	if err := zero.CheckFrame("x", 1<<30, 1); !errors.Is(err, ErrLimit) {
		t.Errorf("zero limits still bound the dimension: %v", err)
	}
	if err := zero.CheckFrames("x", []image.Point{{X: 10, Y: 10}}); err != nil {
		t.Errorf("CheckFrames: %v", err)
	}
	if err := zero.CheckTotal("x", 2, 10, 10); err != nil {
		t.Errorf("CheckTotal: %v", err)
	}
	if err := zero.CheckFrameBytes("x", 10, 10, 4); err != nil {
		t.Errorf("CheckFrameBytes: %v", err)
	}
	if err := zero.CheckMetadataBytes("x", 10); err != nil {
		t.Errorf("CheckMetadataBytes: %v", err)
	}
	if err := (Limits{MaxMetadataBytes: 5}).CheckMetadataBytes("x", 10); !errors.Is(err, ErrLimit) {
		t.Errorf("explicit limit: %v", err)
	}
}
