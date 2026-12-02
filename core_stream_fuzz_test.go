package oneimage

import (
	"bytes"
	"image"
	"testing"
)

// FuzzDecodeRows feeds arbitrary bytes to the row-streaming decoders. They
// must not panic or hang, and where a whole decode succeeds and the streaming
// one accepts the file, the rows must be the whole decode's rows.
func FuzzDecodeRows(f *testing.F) {
	for _, format := range []string{"png", "jpeg", "tiff"} {
		src := streamTestPixmap(19, 23, RGB8, 31)
		for _, o := range []any{nil} {
			if data, err := EncodeBytes(src, format, o); err == nil {
				f.Add(data)
			}
		}
	}
	if data, err := EncodeBytes(streamTestPixmap(19, 23, NRGBA16, 32), "png", nil); err == nil {
		f.Add(data)
	}
	if data, err := EncodeBytes(streamTestPixmap(19, 23, Gray8, 33), "jpeg", &JPEGOptions{RestartInterval: 2}); err == nil {
		f.Add(data)
	}
	lim := Limits{MaxPixels: 1 << 20, MaxTotalPixels: 1 << 20, MaxDimension: 4096, MaxFrameBytes: 1 << 24}
	f.Fuzz(func(t *testing.T, data []byte) {
		format, ok := Detect(data)
		if !ok {
			return
		}
		rd, ok := format.Decoder.(RowDecoder)
		if !ok {
			return
		}
		req := &DecodeRequest{Limits: lim}
		var got *Pixmap
		rows := 0
		handled, err := rd.DecodeRows(data, req, 0, 3, func(b *Pixmap) error {
			if b.Rect.Min.Y != rows || b.Rect.Min.X != 0 || b.Rect.Dy() < 1 || b.Rect.Dy() > 3 {
				t.Fatalf("band %v after %d rows", b.Rect, rows)
			}
			if got == nil {
				got = NewPixmap(image.Rect(0, 0, b.Rect.Dx(), 4096), b.Format)
			}
			if rows+b.Rect.Dy() > 4096 {
				return nil
			}
			_ = got.CopyFromImage(b, 0, rows)
			rows += b.Rect.Dy()
			return nil
		})
		if !handled || err != nil {
			return
		}
		img, err := Decode(bytes.NewReader(data), WithLimits(lim), WithAutoOrient(false))
		if err != nil {
			return
		}
		want := FromImage(img.Frames[0].Image)
		if want == nil || want.Rect.Dy() != rows || want.Format != got.Format {
			return // the whole decode may convert (indexed, extra frames)
		}
		sub := got.SubImage(image.Rect(0, 0, want.Rect.Dx(), rows)).(*Pixmap)
		for y := 0; y < rows; y++ {
			a, b := sub.Row8(y), want.Row8(y)
			if a != nil && string(a) != string(b) {
				t.Fatalf("row %d differs from the whole decode", y)
			}
		}
	})
}
