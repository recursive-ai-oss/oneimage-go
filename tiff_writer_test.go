package oneimage

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

// memSeeker is an in-memory io.WriteSeeker.
type memSeeker struct {
	b   []byte
	pos int
}

func (m *memSeeker) Write(p []byte) (int, error) {
	if end := m.pos + len(p); end > len(m.b) {
		m.b = append(m.b, make([]byte, end-len(m.b))...)
	}
	copy(m.b[m.pos:], p)
	m.pos += len(p)
	return len(p), nil
}

func (m *memSeeker) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		m.pos = int(off)
	case io.SeekCurrent:
		m.pos += int(off)
	case io.SeekEnd:
		m.pos = len(m.b) + int(off)
	}
	return int64(m.pos), nil
}

func writerTestPixmap(w, h int, f PixelFormat, seed int64) *Pixmap {
	pm := streamTestPixmap(w, h, f, seed)
	for i := range pm.PixF {
		pm.PixF[i] = float32((i*7919+int(seed))%1000) / 999
	}
	return pm
}

// writeTIFFInBands feeds pages to a TIFFWriter in bands of band rows.
func writeTIFFInBands(t *testing.T, ws io.WriteSeeker, pages []*Pixmap, opts *TIFFOptions, meta Metadata, band int) {
	t.Helper()
	tw, err := NewTIFFWriter(ws, pages[0].Rect.Dx(), pages[0].Rect.Dy(), pages[0].Format, opts, meta)
	if err != nil {
		t.Fatal(err)
	}
	for i, pg := range pages {
		if i > 0 {
			if err := tw.NextPage(pg.Rect.Dx(), pg.Rect.Dy(), pg.Format); err != nil {
				t.Fatal(err)
			}
		}
		for y := 0; y < pg.Rect.Dy(); y += band {
			r := image.Rect(0, y, pg.Rect.Dx(), min(y+band, pg.Rect.Dy()))
			sub := pg.SubImage(r)
			if err := tw.WriteRows(sub); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
}

// The writer's bytes are the whole-image encoder's, for every sample layout,
// compression, container and strip size, in one page or several.
func TestTIFFWriterEqualsEncoder(t *testing.T) {
	formats := []PixelFormat{Gray8, RGB8, NRGBA8, RGBA8, Gray16, RGB16, NRGBA16, GrayF32, RGBF32, CMYK8}
	opts := []*TIFFOptions{
		nil,
		{RowsPerStrip: 5},
		{Compression: TIFFCompressionLZW, RowsPerStrip: 7},
		{Compression: TIFFCompressionLZW, Predictor: true, RowsPerStrip: 3, BigEndian: true},
		{Compression: TIFFCompressionDeflate, Predictor: true, DeflateLevel: 3},
		{Compression: TIFFCompressionPackBits, RowsPerStrip: 4, BigTIFF: true},
		{Compression: TIFFCompressionDeflate, BigTIFF: true, BigEndian: true, RowsPerStrip: 6},
	}
	meta := Metadata{ICC: bytes.Repeat([]byte{7}, 301), XMP: []byte("<x:xmpmeta/>")}
	for _, f := range formats {
		for oi, o := range opts {
			pages := []*Pixmap{writerTestPixmap(31, 29, f, 1), writerTestPixmap(17, 40, f, 2)}
			for _, band := range []int{1, 4, 100} {
				name := fmt.Sprintf("%v/opts%d/band%d", f, oi, band)
				ms := &memSeeker{}
				writeTIFFInBands(t, ms, pages, o, meta, band)
				img := &Image{Frames: []Frame{{Image: pages[0]}, {Image: pages[1]}}, Metadata: meta}
				var want bytes.Buffer
				if err := (tiffEncoder{}).Encode(&want, img, o, nil); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if !bytes.Equal(ms.b, want.Bytes()) {
					t.Fatalf("%s: writer wrote %d bytes, EncodeTIFF %d, and they differ", name, len(ms.b), want.Len())
				}
				if band == 4 {
					dec, err := DecodeBytes(ms.b)
					if err != nil || len(dec.Frames) != 2 {
						t.Fatalf("%s: decode: %v", name, err)
					}
				}
			}
		}
	}
}

func TestTIFFWriterErrors(t *testing.T) {
	ms := &memSeeker{}
	tw, err := NewTIFFWriter(ms, 4, 4, Gray8, nil, Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteRows(NewPixmap(image.Rect(0, 0, 5, 1), Gray8)); !errors.Is(err, ErrOperation) {
		t.Errorf("wrong width: %v", err)
	}
	if err := tw.WriteRows(NewPixmap(image.Rect(0, 0, 4, 5), Gray8)); !errors.Is(err, ErrOperation) {
		t.Errorf("too many rows: %v", err)
	}
	if err := tw.WriteRows(NewPixmap(image.Rect(0, 0, 4, 2), Gray8)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); !errors.Is(err, ErrOperation) {
		t.Errorf("short page: %v", err)
	}
	if _, err := NewTIFFWriter(&memSeeker{}, 4, 4, LabF32, nil, Metadata{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Lab: %v", err)
	}
	if _, err := NewTIFFWriter(&memSeeker{}, 0, 4, Gray8, nil, Metadata{}); !errors.Is(err, ErrOperation) {
		t.Errorf("empty: %v", err)
	}
}

// heapPeak runs fn and returns the highest live heap sampled while it ran.
func heapPeak(fn func()) uint64 {
	// A low GC target keeps uncollected garbage from hiding the live size.
	defer debug.SetGCPercent(debug.SetGCPercent(10))
	runtime.GC()
	done := make(chan struct{})
	peak := make(chan uint64)
	go func() {
		var m runtime.MemStats
		var hi uint64
		for {
			select {
			case <-done:
				peak <- hi
				return
			default:
			}
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > hi {
				hi = m.HeapAlloc
			}
			time.Sleep(time.Millisecond)
		}
	}()
	fn()
	close(done)
	return <-peak
}

// Writing a tall image band by band keeps the heap near the band size.
func TestTIFFWriterBoundedMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("hundreds of MB of pixels")
	}
	const w, h, band = 2000, 10000, 50 // 80 MB of RGBA
	for _, o := range []*TIFFOptions{nil, {Compression: TIFFCompressionLZW}, {Compression: TIFFCompressionDeflate, Predictor: true}} {
		src := streamTestPixmap(w, band, NRGBA8, 3)
		sink := &countSeeker{}
		peak := heapPeak(func() {
			tw, err := NewTIFFWriter(sink, w, h, NRGBA8, o, Metadata{})
			if err != nil {
				t.Error(err)
				return
			}
			for y := 0; y < h; y += band {
				if err := tw.WriteRows(src); err != nil {
					t.Error(err)
					return
				}
			}
			if err := tw.Close(); err != nil {
				t.Error(err)
			}
		})
		if peak > 24<<20 {
			t.Errorf("%+v: heap peaked at %d MiB writing %d MB of pixels", o, peak>>20, w*h*4>>20)
		}
	}
}

// countSeeker discards what is written but keeps the size and position.
type countSeeker struct{ pos, size int }

func (c *countSeeker) Write(p []byte) (int, error) {
	c.pos += len(p)
	c.size = max(c.size, c.pos)
	return len(p), nil
}

func (c *countSeeker) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		c.pos = int(off)
	case io.SeekCurrent:
		c.pos += int(off)
	case io.SeekEnd:
		c.pos = c.size + int(off)
	}
	return int64(c.pos), nil
}

func BenchmarkTIFFWriter(b *testing.B) {
	src := streamTestPixmap(2000, 64, RGB8, 3)
	for _, c := range []struct {
		name string
		o    *TIFFOptions
	}{{"none", nil}, {"lzw", &TIFFOptions{Compression: TIFFCompressionLZW}}, {"deflate", &TIFFOptions{Compression: TIFFCompressionDeflate}}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(2000 * 1024 * 3)
			for b.Loop() {
				tw, err := NewTIFFWriter(&countSeeker{}, 2000, 1024, RGB8, c.o, Metadata{})
				if err != nil {
					b.Fatal(err)
				}
				for y := 0; y < 1024; y += 64 {
					if err := tw.WriteRows(src); err != nil {
						b.Fatal(err)
					}
				}
				if err := tw.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
