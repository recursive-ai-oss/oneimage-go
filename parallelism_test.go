package oneimage

import (
	"bytes"
	"image"
	"testing"
)

// parTestImage is big enough (about 1.4 million pixels) for every parallel
// path to engage, with enough texture that the codecs have work to do.
func parTestImage() *image.NRGBA {
	const w, h = 1400, 1000
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	seed := uint32(7)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			n := uint8(seed >> 28)
			o := y*m.Stride + 4*x
			m.Pix[o] = uint8(x/6) + n
			m.Pix[o+1] = uint8(y/4) + n
			m.Pix[o+2] = uint8((x+y)/9) ^ n
			m.Pix[o+3] = 255 - uint8(x/20)
		}
	}
	return m
}

func parPixelsEqual(t *testing.T, name string, a, b *Image) {
	t.Helper()
	if len(a.Frames) != len(b.Frames) {
		t.Fatalf("%s: %d and %d frames", name, len(a.Frames), len(b.Frames))
	}
	for i := range a.Frames {
		pa, pb := FromImage(a.Frames[i].Image), FromImage(b.Frames[i].Image)
		if pa.Rect != pb.Rect || pa.Format != pb.Format || !bytes.Equal(pa.Pix8, pb.Pix8) || len(pa.Pix16) != len(pb.Pix16) {
			t.Fatalf("%s: frame %d differs between worker counts", name, i)
		}
		for j := range pa.Pix16 {
			if pa.Pix16[j] != pb.Pix16[j] {
				t.Fatalf("%s: frame %d differs between worker counts", name, i)
			}
		}
	}
}

// The worker cap changes speed only: a call gives the same bytes and pixels
// with one worker as with several.
func TestParallelismDoesNotChangeEncodedBytes(t *testing.T) {
	if testing.Short() {
		t.Skip("large images")
	}
	img := parTestImage()
	cases := []struct {
		format string
		opts   any
	}{
		{"png", nil},
		{"png", &PNGOptions{Compression: PNGBestCompression}},
		{"jpeg", nil},
		{"jpeg", &JPEGOptions{Progressive: true}},
		{"jpeg", &JPEGOptions{Quality: 92}},
		{"gif", nil},
		{"bmp", nil},
		{"tiff", &TIFFOptions{Compression: TIFFCompressionDeflate}},
		{"tiff", &TIFFOptions{Compression: TIFFCompressionLZW}},
		{"webp", nil},
		{"webp", &WebPOptions{Lossless: true}},
	}
	for _, c := range cases {
		one, err := EncodeBytes(img, c.format, c.opts, WithParallelism(1))
		if err != nil {
			t.Fatalf("%s: %v", c.format, err)
		}
		many, err := EncodeBytes(img, c.format, c.opts, WithParallelism(8))
		if err != nil {
			t.Fatalf("%s: %v", c.format, err)
		}
		if !bytes.Equal(one, many) {
			t.Errorf("%s %+v: %d bytes with 1 worker, %d with 8, and they differ", c.format, c.opts, len(one), len(many))
		}
	}
}

func TestParallelismDoesNotChangeDecodedPixels(t *testing.T) {
	if testing.Short() {
		t.Skip("large images")
	}
	img := parTestImage()
	cases := []struct {
		name, format string
		opts         any
	}{
		{"png", "png", nil},
		{"jpeg", "jpeg", nil},
		{"jpeg-restart", "jpeg", &JPEGOptions{RestartInterval: 88}},
		{"jpeg-progressive", "jpeg", &JPEGOptions{Progressive: true}},
		{"gif", "gif", nil},
		{"bmp", "bmp", nil},
		{"tiff", "tiff", &TIFFOptions{Compression: TIFFCompressionLZW, RowsPerStrip: 16}},
		{"webp-lossy", "webp", nil},
		{"webp-lossless", "webp", &WebPOptions{Lossless: true}},
	}
	for _, c := range cases {
		data, err := EncodeBytes(img, c.format, c.opts)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		one, err := DecodeBytes(data, WithParallelism(1))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		many, err := DecodeBytes(data, WithParallelism(8))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		parPixelsEqual(t, c.name, one, many)
	}
}

func TestParallelismDoesNotChangeOps(t *testing.T) {
	if testing.Short() {
		t.Skip("large images")
	}
	img := NewImage(parTestImage())
	make := map[string]func(n int) Op{
		"resize":  func(n int) Op { return Resize(700, 500, WithParallelism(n)) },
		"blur":    func(n int) Op { return GaussianBlur(2.5, WithParallelism(n)) },
		"sharpen": func(n int) Op { return Sharpen(1.5, 1.2, 0, WithParallelism(n)) },
		"median":  func(n int) Op { return Median(2, WithParallelism(n)) },
		"convolve": func(n int) Op {
			return Convolve([][]float64{{0, -1, 0}, {-1, 5, -1}, {0, -1, 0}}, 1, 0, WithParallelism(n))
		},
		"rotate": func(n int) Op { return Rotate(17, WithParallelism(n)) },
		"sobel":  func(n int) Op { return Sobel(1, WithParallelism(n)) },
		"composite": func(n int) Op {
			return Composite(NewImage(parTestImage().SubImage(image.Rect(100, 100, 900, 700))), 50, 60, WithOpacity(0.5), WithParallelism(n))
		},
	}
	for name, mk := range make {
		one, err := img.Apply(mk(1))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		many, err := img.Apply(mk(8))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		parPixelsEqual(t, name, one, many)
	}
}

func TestColorConversionParallelism(t *testing.T) {
	p := FromImage(parTestImage())
	srgb := DefaultProfile(RGB)
	gray := DefaultProfile(Gray)
	var outs []*Pixmap
	for _, n := range []int{1, 8} {
		tr, err := NewColorTransform(srgb, gray, WithParallelism(n))
		if err != nil {
			t.Fatal(err)
		}
		q, err := tr.Convert(p)
		if err != nil {
			t.Fatal(err)
		}
		outs = append(outs, q)
	}
	if !bytes.Equal(outs[0].Pix8, outs[1].Pix8) {
		t.Fatal("colour conversion depends on the worker count")
	}
}

func TestWorkersFor(t *testing.T) {
	defer SetParallelism(0)
	SetParallelism(3)
	if got := workersFor(0); got != 3 {
		t.Errorf("workersFor(0) = %d with SetParallelism(3)", got)
	}
	if got := workersFor(5); got != 5 {
		t.Errorf("workersFor(5) = %d", got)
	}
	if got := resizeWorkers(1, 100, 1<<30); got != 1 {
		t.Errorf("resizeWorkers(1, ...) = %d, want 1", got)
	}
	if got := resizeWorkers(2, 100, 1<<30); got != 2 {
		t.Errorf("resizeWorkers(2, ...) = %d, want 2", got)
	}
	if c := newDecodeConfig([]DecodeOption{WithParallelism(4)}); c.req.Parallelism != 4 {
		t.Errorf("decode request parallelism = %d, want 4", c.req.Parallelism)
	}
	if c := newDecodeConfig(nil); c.req.Parallelism != 3 {
		t.Errorf("default decode parallelism = %d, want the process-wide 3", c.req.Parallelism)
	}
	// A call's limits are not touched by its parallelism: the same limits
	// resolved under different parallelism compare equal.
	a := newDecodeConfig([]DecodeOption{WithParallelism(2)}).req.Limits
	b := newDecodeConfig([]DecodeOption{WithParallelism(7)}).req.Limits
	if a != b {
		t.Errorf("limits differ with parallelism: %+v vs %+v", a, b)
	}
	lim := Limits{MaxDimension: 77}
	if got := newDecodeConfig([]DecodeOption{WithLimits(lim), WithParallelism(2)}); got.req.Limits.MaxDimension != 77 {
		t.Errorf("limits lost: %+v", got.req.Limits)
	}
}

// A call's cap really limits the goroutines it starts: the row helper runs
// one range on the caller's goroutine when capped at 1, and at most n ranges
// when capped at n.
func TestParallelismCapsRanges(t *testing.T) {
	for _, n := range []int{1, 2, 3} {
		calls := 0
		var lockedCalls = make(chan struct{}, 64)
		resizeParallel(100, resizeWorkers(n, 100, 1<<30), func(lo, hi int) {
			lockedCalls <- struct{}{}
		})
		calls = len(lockedCalls)
		if calls != n {
			t.Errorf("cap %d ran %d ranges", n, calls)
		}
	}
}
