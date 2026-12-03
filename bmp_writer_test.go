package oneimage

import (
	"bytes"
	"errors"
	"image"
	"io"
	"slices"
	"testing"
)

type discardCount struct{ n int }

func (d *discardCount) Write(p []byte) (int, error) { d.n += len(p); return len(p), nil }

// The writer's bytes are the whole-image encoder's, in both forms: top-down
// bands from the top, bottom-up bands from the bottom.
func TestBMPWriterEqualsEncoder(t *testing.T) {
	icc := Metadata{ICC: bytes.Repeat([]byte{9}, 77)}
	for _, topDown := range []bool{true, false} {
		for _, bpp := range []int{0, 24, 32} {
			for _, meta := range []Metadata{{}, icc} {
				for _, w := range []int{1, 5, 31, 64} {
					src := writerTestPixmap(w, 23, NRGBA8, 4)
					o := &BMPOptions{BitsPerPixel: bpp, TopDown: topDown}
					// With bpp 0 the encoder picks 32 bits for pixels with alpha, and the
					// writer for a format with alpha: the same here.
					eo := *o
					var want bytes.Buffer
					if err := bmpTestEncodeMeta(&want, src, &eo, meta); err != nil {
						t.Fatal(err)
					}
					var got bytes.Buffer
					bw, err := NewBMPWriter(&got, w, 23, NRGBA8, o, meta)
					if err != nil {
						t.Fatal(err)
					}
					var bands []image.Rectangle
					for y := 0; y < 23; y += 4 {
						bands = append(bands, image.Rect(0, y, w, min(y+4, 23)))
					}
					if !topDown {
						slices.Reverse(bands)
					}
					for _, r := range bands {
						if err := bw.WriteRows(src.SubImage(r)); err != nil {
							t.Fatal(err)
						}
					}
					if err := bw.Close(); err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got.Bytes(), want.Bytes()) {
						t.Fatalf("topDown %v bpp %d width %d icc %d: %d bytes written, encoder %d, and they differ", topDown, bpp, w, len(meta.ICC), got.Len(), want.Len())
					}
					dec, err := DecodeBytes(got.Bytes())
					if err != nil {
						t.Fatal(err)
					}
					if dec.Bounds().Dx() != w || dec.Bounds().Dy() != 23 {
						t.Fatalf("decoded %v", dec.Bounds())
					}
				}
			}
		}
	}
}

// bmpTestEncodeMeta is a test helper: the encoder through the registry
// with the metadata set on the image.
func bmpTestEncodeMeta(w io.Writer, pm *Pixmap, o *BMPOptions, meta Metadata) error {
	return Encode(w, &Image{Frames: []Frame{{Image: pm}}, Metadata: meta}, bmpName, o)
}

// A top-down file decodes to the same pixels as the bottom-up one.
func TestBMPTopDownDecodesLikeBottomUp(t *testing.T) {
	src := writerTestPixmap(13, 9, RGB8, 5)
	var a, b bytes.Buffer
	if err := EncodeBMP(&a, src, &BMPOptions{BitsPerPixel: 24}); err != nil {
		t.Fatal(err)
	}
	if err := EncodeBMP(&b, src, &BMPOptions{BitsPerPixel: 24, TopDown: true}); err != nil {
		t.Fatal(err)
	}
	da, err := DecodeBytes(a.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	db, err := DecodeBytes(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	parPixelsEqual(t, "bmp", da, db)
	if bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("top-down and bottom-up files are the same bytes")
	}
}

func TestBMPWriterErrors(t *testing.T) {
	var buf bytes.Buffer
	bw, err := NewBMPWriter(&buf, 4, 4, RGB8, nil, Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	if err := bw.WriteRows(NewPixmap(image.Rect(0, 0, 5, 1), RGB8)); !errors.Is(err, ErrOperation) {
		t.Errorf("wrong width: %v", err)
	}
	if err := bw.WriteRows(NewPixmap(image.Rect(0, 0, 4, 5), RGB8)); !errors.Is(err, ErrOperation) {
		t.Errorf("too many rows: %v", err)
	}
	if err := bw.Close(); !errors.Is(err, ErrOperation) {
		t.Errorf("short image: %v", err)
	}
	if _, err := NewBMPWriter(&buf, 1<<20, 1<<20, RGB8, nil, Metadata{}); err == nil {
		t.Error("a 3 TB file was accepted")
	}
}

func TestBMPWriterBoundedMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("hundreds of MB of pixels")
	}
	const w, h, band = 2000, 10000, 50
	src := streamTestPixmap(w, band, RGB8, 3)
	sink := &discardCount{}
	peak := heapPeak(func() {
		bw, err := NewBMPWriter(sink, w, h, RGB8, &BMPOptions{BitsPerPixel: 24}, Metadata{})
		if err != nil {
			t.Error(err)
			return
		}
		for y := 0; y < h; y += band {
			if err := bw.WriteRows(src); err != nil {
				t.Error(err)
				return
			}
		}
		if err := bw.Close(); err != nil {
			t.Error(err)
		}
	})
	if peak > 24<<20 {
		t.Errorf("heap peaked at %d MiB writing %d MB of pixels", peak>>20, sink.n>>20)
	}
}

func BenchmarkBMPWriter(b *testing.B) {
	src := streamTestPixmap(2000, 64, RGB8, 3)
	b.ReportAllocs()
	b.SetBytes(2000 * 1024 * 3)
	for b.Loop() {
		bw, err := NewBMPWriter(&discardCount{}, 2000, 1024, RGB8, &BMPOptions{BitsPerPixel: 24}, Metadata{})
		if err != nil {
			b.Fatal(err)
		}
		for y := 0; y < 1024; y += 64 {
			if err := bw.WriteRows(src); err != nil {
				b.Fatal(err)
			}
		}
		if err := bw.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
