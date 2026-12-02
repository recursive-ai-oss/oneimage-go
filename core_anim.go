package oneimage

import (
	"fmt"
	"image"
	"time"
)

// NewAnimation builds an image from frames. loopCount is the number of times
// it plays, 0 for forever. Every frame must have pixels and the same bounds
// size as the first; the frames are used as given (not copied). A single frame
// makes a still image. The result has no format, metadata or details; set
// Metadata on it to carry a profile or Exif.
//
// Encoders that store animations (GIF, APNG, WebP, TIFF pages) write the
// frames with their delays and the loop count; a frame's Delay is shown for
// that long, and encoders round it to what the format can store.
func NewAnimation(loopCount int, frames ...Frame) (*Image, error) {
	if len(frames) == 0 {
		return nil, fmt.Errorf("%w: an animation needs at least one frame", ErrOperation)
	}
	if loopCount < 0 {
		return nil, fmt.Errorf("%w: loop count %d", ErrOperation, loopCount)
	}
	img := &Image{Frames: append([]Frame(nil), frames...), LoopCount: loopCount}
	return img, img.checkFrames()
}

// checkFrames verifies that every frame has pixels of the first frame's size
// and that no delay is negative.
func (m *Image) checkFrames() error {
	var size image.Point
	for i, f := range m.Frames {
		if f.Image == nil {
			return fmt.Errorf("%w: frame %d has no image", ErrOperation, i)
		}
		if f.Delay < 0 {
			return fmt.Errorf("%w: frame %d has a negative delay", ErrOperation, i)
		}
		b := f.Image.Bounds()
		if i == 0 {
			size = b.Size()
			if size.X == 0 || size.Y == 0 {
				return fmt.Errorf("%w: frame 0 is empty", ErrOperation)
			}
		} else if b.Size() != size {
			return fmt.Errorf("%w: frame %d is %dx%d, frame 0 is %dx%d", ErrOperation, i, b.Dx(), b.Dy(), size.X, size.Y)
		}
	}
	return nil
}

// Frame returns frame i as an image of its own: one frame, the same metadata
// and format details. Operations on it leave m alone, so one frame of an
// animation can be processed and put back with [Image.WithFrames]. An index
// outside the image is an [ErrOperation].
func (m *Image) Frame(i int) (*Image, error) {
	if i < 0 || i >= len(m.Frames) {
		return nil, fmt.Errorf("%w: frame %d of %d", ErrOperation, i, len(m.Frames))
	}
	out := *m
	out.Frames = []Frame{m.Frames[i]}
	out.LoopCount = 0
	return &out, nil
}

// WithFrames returns a copy of m with its frames replaced (loop count,
// metadata and details are kept), after the same checks as [NewAnimation].
func (m *Image) WithFrames(frames ...Frame) (*Image, error) {
	if len(frames) == 0 {
		return nil, fmt.Errorf("%w: an image needs at least one frame", ErrOperation)
	}
	out := *m
	out.Frames = append([]Frame(nil), frames...)
	return &out, out.checkFrames()
}

// WithLoopCount returns a copy of m that plays n times (0 for forever).
func (m *Image) WithLoopCount(n int) (*Image, error) {
	if n < 0 {
		return nil, fmt.Errorf("%w: loop count %d", ErrOperation, n)
	}
	out := *m
	out.LoopCount = n
	return &out, nil
}

// WithDelays returns a copy of m with frame i shown for delays[i]. The number
// of delays must equal the number of frames.
func (m *Image) WithDelays(delays ...time.Duration) (*Image, error) {
	if len(delays) != len(m.Frames) {
		return nil, fmt.Errorf("%w: %d delays for %d frames", ErrOperation, len(delays), len(m.Frames))
	}
	out := *m
	out.Frames = append([]Frame(nil), m.Frames...)
	for i, d := range delays {
		out.Frames[i].Delay = d
	}
	return &out, out.checkFrames()
}

// Duration returns the time one play of the animation takes: the sum of the
// frame delays.
func (m *Image) Duration() time.Duration {
	var d time.Duration
	for _, f := range m.Frames {
		d += f.Delay
	}
	return d
}
