package bench

import (
	"bytes"
	"image"
	"image/color/palette"
	"image/gif"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/bench/corpus"
)

func gifFrames() []*image.Paletted {
	return memo("gifframes", func() []*image.Paletted { return corpus.Animation(512, 384, 12, 7) })
}

func stdGIF(frames []*image.Paletted) []byte {
	g := &gif.GIF{}
	for _, f := range frames {
		g.Image = append(g.Image, f)
		g.Delay = append(g.Delay, 5)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func BenchmarkGIFDecode(b *testing.B) {
	data := memo("gifdata", func() []byte { return stdGIF(gifFrames()) })
	ref, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(data)
	if err != nil {
		b.Fatal(err)
	}
	if len(got.Frames) != len(ref.Image) {
		b.Fatalf("frames %d vs %d", len(got.Frames), len(ref.Image))
	}
	// The standard library returns each frame's own rectangle; ours returns
	// composited canvases. The frames here are full canvas, so compare as is.
	for i := range ref.Image {
		mustSame(b, "gif frame", got.Frames[i].Image, ref.Image[i], 0, 0)
	}
	b.Run("impl=stdlib", func(b *testing.B) {
		b.SetBytes(512 * 384 * 12)
		b.ReportAllocs()
		for b.Loop() {
			if _, err := gif.DecodeAll(bytes.NewReader(data)); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.SetBytes(512 * 384 * 12)
		b.ReportAllocs()
		for b.Loop() {
			if _, err := oneimage.DecodeBytes(data); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGIFEncode(b *testing.B) {
	frames := gifFrames()
	g := &gif.GIF{}
	im := &oneimage.Image{}
	for _, f := range frames {
		g.Image = append(g.Image, f)
		g.Delay = append(g.Delay, 5)
		im.Frames = append(im.Frames, oneimage.Frame{Image: f})
	}
	out, err := oneimage.EncodeBytes(im, "gif", nil)
	if err != nil {
		b.Fatal(err)
	}
	back, err := gif.DecodeAll(bytes.NewReader(out))
	if err != nil {
		b.Fatal(err)
	}
	if len(back.Image) != len(frames) {
		b.Fatalf("frames %d vs %d", len(back.Image), len(frames))
	}
	for i := range frames {
		mustSame(b, "gif encode", frames[i], back.Image[i], 0, 0)
	}
	_ = palette.Plan9
	b.Run("impl=stdlib", func(b *testing.B) {
		b.SetBytes(512 * 384 * 12)
		b.ReportAllocs()
		var buf bytes.Buffer
		for b.Loop() {
			buf.Reset()
			if err := gif.EncodeAll(&buf, g); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(buf.Len()), "bytes")
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.SetBytes(512 * 384 * 12)
		b.ReportAllocs()
		var buf bytes.Buffer
		for b.Loop() {
			buf.Reset()
			if err := oneimage.Encode(&buf, im, "gif", nil); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(buf.Len()), "bytes")
	})
}
