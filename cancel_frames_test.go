package oneimage_test

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"recursiveai.org/go/oneimage"
)

// askedContext is done once it has been asked a number of times.
type askedContext struct {
	context.Context
	left int
}

func (c *askedContext) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// A decode of many frames stops between frames when its context is done.
func TestCancelStopsBetweenFrames(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"gif", manySameGIF(1000, 200)},
		{"apng", manySamePNG(1000, 200, true)},
		{"webp", manySameWebP(1000, 200)},
		{"tiff", manySameTIFF(1000, 200)},
		{"ico", manySameICO(manySamePNG(1000, 1, true), 200)},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := oneimage.DecodeBytesContext(&askedContext{context.Background(), 8}, c.data)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: got %v", c.name, err)
		}
		// All 200 frames would take 400 MB or more.
		if n := after.TotalAlloc - before.TotalAlloc; n > 200<<20 {
			t.Errorf("%s: %d bytes allocated after the context was done", c.name, n)
		}
	}
}
