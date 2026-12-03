package oneimage_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math/rand"
	"runtime"
	"testing"

	"recursiveai.org/go/oneimage"
)

func tiffNoisy(w, h int, f oneimage.PixelFormat, seed int64) *oneimage.Pixmap {
	rng := rand.New(rand.NewSource(seed))
	pm := oneimage.NewPixmap(image.Rect(0, 0, w, h), f)
	for i := range pm.Pix8 {
		if i%7 < 4 {
			pm.Pix8[i] = uint8(i / 5)
		} else {
			pm.Pix8[i] = uint8(rng.Intn(256))
		}
	}
	for i := range pm.Pix16 {
		pm.Pix16[i] = uint16(i/3) ^ uint16(rng.Intn(1<<uint(i%9)))
	}
	for i := range pm.PixF {
		pm.PixF[i] = float32(i%97)/13 - 2 + rng.Float32()*0.01
	}
	return pm
}

func tiffSamePixmap(t *testing.T, got, want *oneimage.Pixmap) {
	t.Helper()
	if got.Format != want.Format || got.Rect.Size() != want.Rect.Size() {
		t.Fatalf("got %v %v, want %v %v", got.Format, got.Rect, want.Format, want.Rect)
	}
	ch := want.Format.Channels()
	n := want.Rect.Dx() * ch
	for y := 0; y < want.Rect.Dy(); y++ {
		g, w := y*got.Stride, y*want.Stride
		var same bool
		switch {
		case want.Pix8 != nil:
			same = bytes.Equal(got.Pix8[g:g+n], want.Pix8[w:w+n])
		case want.Pix16 != nil:
			same = fmt.Sprint(got.Pix16[g:g+n]) == fmt.Sprint(want.Pix16[w:w+n])
		default:
			same = fmt.Sprint(got.PixF[g:g+n]) == fmt.Sprint(want.PixF[w:w+n])
		}
		if !same {
			t.Fatalf("row %d differs", y)
		}
	}
}

func tiffEncode(t testing.TB, img image.Image, o *oneimage.TIFFOptions) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := oneimage.EncodeTIFF(&buf, img, o); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTIFFRoundTrip(t *testing.T) {
	formats := []oneimage.PixelFormat{
		oneimage.Gray8, oneimage.GrayAlpha8, oneimage.RGB8, oneimage.NRGBA8, oneimage.CMYK8,
		oneimage.Gray16, oneimage.GrayAlpha16, oneimage.RGB16, oneimage.NRGBA16,
		oneimage.GrayF32, oneimage.NRGBAF32, {Model: oneimage.RGB, Sample: oneimage.Float32},
	}
	comps := []oneimage.TIFFCompression{oneimage.TIFFCompressionNone, oneimage.TIFFCompressionLZW,
		oneimage.TIFFCompressionDeflate, oneimage.TIFFCompressionPackBits}
	for _, f := range formats {
		for _, c := range comps {
			for _, pred := range []bool{false, true} {
				for _, variant := range []struct{ big, be bool }{{false, false}, {true, false}, {false, true}} {
					o := &oneimage.TIFFOptions{Compression: c, Predictor: pred, BigTIFF: variant.big, BigEndian: variant.be, RowsPerStrip: 4}
					name := fmt.Sprintf("%v/%v/pred=%v/big=%v/be=%v", f, c, pred, variant.big, variant.be)
					t.Run(name, func(t *testing.T) {
						src := tiffNoisy(53, 19, f, 1)
						data := tiffEncode(t, src, o)
						if again := tiffEncode(t, src, o); !bytes.Equal(data, again) {
							t.Fatal("two encodes of the same image differ")
						}
						img, err := oneimage.DecodeBytes(data)
						if err != nil {
							t.Fatal(err)
						}
						tiffSamePixmap(t, oneimage.FromImage(img.Frames[0].Image), src)
						ti := img.Details.(*oneimage.TIFFInfo)
						if ti.BigTIFF != variant.big || ti.BigEndian != variant.be {
							t.Fatalf("container facts %+v", ti)
						}
					})
				}
			}
		}
	}
}

func TestTIFFPagesOfDifferentSizes(t *testing.T) {
	img := &oneimage.Image{Frames: []oneimage.Frame{
		{Image: tiffNoisy(30, 20, oneimage.RGB8, 1)},
		{Image: tiffNoisy(7, 41, oneimage.Gray16, 2)},
		{Image: tiffNoisy(1, 1, oneimage.NRGBA8, 3)},
	}}
	data := tiffEncode(t, img, &oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionLZW})
	got, err := oneimage.DecodeBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Frames) != 3 {
		t.Fatalf("%d frames", len(got.Frames))
	}
	for i := range img.Frames {
		tiffSamePixmap(t, oneimage.FromImage(got.Frames[i].Image), img.Frames[i].Image.(*oneimage.Pixmap))
	}
	info, err := oneimage.IdentifyBytes(data)
	if err != nil || info.NumFrames != 3 || info.Width != 30 || info.Height != 20 {
		t.Fatalf("identify: %+v %v", info, err)
	}
	if n := len(info.Details.(*oneimage.TIFFInfo).Pages); n != 3 {
		t.Fatalf("%d pages", n)
	}
}

func TestTIFFPremultipliedAndPalette(t *testing.T) {
	// Associated alpha is written as such and divided out on reading.
	src := oneimage.NewPixmap(image.Rect(0, 0, 4, 1), oneimage.RGBA8)
	copy(src.Pix8, []uint8{10, 20, 30, 255, 50, 100, 150, 200, 0, 0, 0, 0, 1, 2, 3, 4})
	img, err := oneimage.DecodeBytes(tiffEncode(t, src, nil))
	if err != nil {
		t.Fatal(err)
	}
	got := oneimage.FromImage(img.Frames[0].Image)
	want := []uint8{10, 20, 30, 255, 64, 128, 191, 200, 0, 0, 0, 0, 64, 128, 191, 4} // round(c*255/a)
	if got.Format != oneimage.NRGBA8 || !bytes.Equal(got.Pix8, want) {
		t.Fatalf("%v %v, want %v", got.Format, got.Pix8, want)
	}

	pal := image.NewPaletted(image.Rect(0, 0, 3, 2), color.Palette{color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}, color.NRGBA{0, 0, 255, 255}})
	copy(pal.Pix, []uint8{0, 1, 2, 2, 1, 0})
	data := tiffEncode(t, pal, nil)
	kept, err := oneimage.DecodeBytes(data, oneimage.WithKeepIndexed())
	if err != nil {
		t.Fatal(err)
	}
	kp, ok := kept.Frames[0].Image.(*image.Paletted)
	if !ok || !bytes.Equal(kp.Pix[:3], []uint8{0, 1, 2}) || kp.Palette[1] != (color.NRGBA{0, 255, 0, 255}) {
		t.Fatalf("kept indexed: %T %+v", kept.Frames[0].Image, kp)
	}
	exp, err := oneimage.DecodeBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if c := exp.At(2, 0); c != (color.NRGBA{0, 0, 255, 255}) {
		t.Fatalf("expanded palette pixel %v", c)
	}
}

func TestTIFFRegion(t *testing.T) {
	for _, c := range []oneimage.TIFFCompression{oneimage.TIFFCompressionNone, oneimage.TIFFCompressionDeflate} {
		src := tiffNoisy(70, 45, oneimage.RGB16, 5)
		data := tiffEncode(t, src, &oneimage.TIFFOptions{Compression: c, RowsPerStrip: 7})
		full, err := oneimage.DecodeBytes(data)
		if err != nil {
			t.Fatal(err)
		}
		r := image.Rect(13, 9, 51, 33)
		part, err := oneimage.DecodeBytes(data, oneimage.WithRegion(r))
		if err != nil {
			t.Fatal(err)
		}
		want := oneimage.FromImage(full.Frames[0].Image).SubImage(r).(*oneimage.Pixmap).Clone()
		want.Rect = want.Rect.Sub(r.Min)
		tiffSamePixmap(t, oneimage.FromImage(part.Frames[0].Image), want)
	}
	data := tiffEncode(t, tiffNoisy(8, 8, oneimage.Gray8, 1), nil)
	if _, err := oneimage.DecodeBytes(data, oneimage.WithRegion(image.Rect(4, 4, 20, 20))); !errors.Is(err, oneimage.ErrOperation) {
		t.Fatalf("region outside the image: %v", err)
	}
}

func TestTIFFMetadataAndOrientation(t *testing.T) {
	src := tiffNoisy(5, 4, oneimage.Gray8, 1)
	icc := bytes.Repeat([]byte{7}, 200)
	xmp := []byte("<x:xmpmeta/>")
	// A little-endian Exif block holding orientation 6, a make and an Exif directory.
	exif := []byte{'I', 'I', 42, 0, 8, 0, 0, 0,
		3, 0,
		0x0f, 0x01, 2, 0, 4, 0, 0, 0, 'A', 'B', 'C', 0, // Make "ABC"
		0x12, 0x01, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, // Orientation 6
		0x69, 0x87, 4, 0, 1, 0, 0, 0, 50, 0, 0, 0, // Exif IFD at 50
		0, 0, 0, 0,
		1, 0, 0x27, 0x88, 3, 0, 1, 0, 0, 0, 100, 0, 0, 0, // ISO speed 100
		0, 0, 0, 0}
	img := &oneimage.Image{Frames: []oneimage.Frame{{Image: src}}, Metadata: oneimage.Metadata{ICC: icc, XMP: xmp, Exif: exif}}
	var buf bytes.Buffer
	if err := oneimage.Encode(&buf, img, "tiff", nil); err != nil {
		t.Fatal(err)
	}
	got, err := oneimage.DecodeBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Metadata.ICC, icc) || !bytes.Equal(got.Metadata.XMP, xmp) {
		t.Fatal("ICC or XMP lost")
	}
	if o := got.Details.(*oneimage.TIFFInfo).Orientation; o != 6 {
		t.Fatalf("orientation %d", o)
	}
	if o := oneimage.ExifOrientation(got.Metadata.Exif); o != 6 {
		t.Fatalf("orientation in the Exif block: %d", o)
	}
	if !bytes.Contains(got.Metadata.Exif, []byte("ABC")) {
		t.Fatal("make lost from the Exif block")
	}
	var strip bytes.Buffer
	if err := oneimage.Encode(&strip, img, "tiff", &oneimage.TIFFOptions{StripMetadata: true}); err != nil {
		t.Fatal(err)
	}
	if info, _ := oneimage.IdentifyBytes(strip.Bytes()); info.HasICC || info.HasXMP {
		t.Fatalf("StripMetadata kept %+v", info)
	}
	if info, _ := oneimage.IdentifyBytes(buf.Bytes()); !info.HasICC || !info.HasXMP || !info.HasExif {
		t.Fatalf("identify missed metadata: %+v", info)
	}
}

// tiffBuild assembles a classic little-endian TIFF around payload, which sits
// at offset 8, with one directory made of the given SHORT/LONG entries.
type tiffTagSpec struct {
	tag, typ uint16
	vals     []uint32
}

func tiffBuild(payload []byte, tags ...tiffTagSpec) []byte {
	le := binary.LittleEndian
	b := []byte{'I', 'I', 42, 0, 0, 0, 0, 0}
	b = append(b, payload...)
	if len(b)&1 != 0 {
		b = append(b, 0)
	}
	ifd := len(b)
	le.PutUint32(b[4:], uint32(ifd))
	b = append(b, make([]byte, 2+12*len(tags)+4)...)
	le.PutUint16(b[ifd:], uint16(len(tags)))
	for i, tg := range tags {
		e := ifd + 2 + 12*i
		le.PutUint16(b[e:], tg.tag)
		le.PutUint16(b[e+2:], tg.typ)
		le.PutUint32(b[e+4:], uint32(len(tg.vals)))
		var v []byte
		for _, x := range tg.vals {
			if tg.typ == 3 {
				v = le.AppendUint16(v, uint16(x))
			} else {
				v = le.AppendUint32(v, x)
			}
		}
		if len(v) <= 4 {
			copy(b[e+8:], v)
		} else {
			le.PutUint32(b[e+8:], uint32(len(b)))
			b = append(b, v...)
		}
	}
	return b
}

func tiffBaseTags(w, h, comp uint32, extra ...tiffTagSpec) []tiffTagSpec {
	return append([]tiffTagSpec{
		{256, 4, []uint32{w}}, {257, 4, []uint32{h}}, {258, 3, []uint32{8}}, {259, 3, []uint32{comp}},
		{262, 3, []uint32{1}}, {273, 4, []uint32{8}}, {277, 3, []uint32{1}}, {278, 4, []uint32{h}},
		{279, 4, []uint32{w * h}},
	}, extra...)
}

func TestTIFFHostile(t *testing.T) {
	pixels := make([]byte, 64)
	t.Run("loop", func(t *testing.T) {
		b := tiffBuild(pixels, tiffBaseTags(8, 8, 1)...)
		ifd := binary.LittleEndian.Uint32(b[4:])
		binary.LittleEndian.PutUint32(b[int(ifd)+2+12*9:], ifd) // next directory is itself
		if _, err := oneimage.DecodeBytes(b); !errors.Is(err, oneimage.ErrFormat) {
			t.Fatalf("looping chain: %v", err)
		}
	})
	t.Run("frame limit", func(t *testing.T) {
		one := tiffEncode(t, tiffNoisy(4, 4, oneimage.Gray8, 1), nil)
		pages := &oneimage.Image{}
		for i := 0; i < 6; i++ {
			pages.Frames = append(pages.Frames, oneimage.Frame{Image: tiffNoisy(4, 4, oneimage.Gray8, int64(i))})
		}
		_ = one
		many := tiffEncode(t, pages, nil)
		_, err := oneimage.DecodeBytes(many, oneimage.WithLimits(oneimage.Limits{MaxFrames: 3}))
		if !errors.Is(err, oneimage.ErrLimit) {
			t.Fatalf("six pages under a limit of three: %v", err)
		}
	})
	t.Run("huge declared size", func(t *testing.T) {
		b := tiffBuild(pixels, tiffBaseTags(60000, 60000, 1)...)
		if _, err := oneimage.DecodeBytes(b); !errors.Is(err, oneimage.ErrLimit) {
			t.Fatalf("60000x60000: %v", err)
		}
	})
	t.Run("claimed size without data", func(t *testing.T) {
		// 16000x16000 pixels declared, a few bytes of data: must fail before
		// reserving the 256 MB the pixels would need.
		for _, comp := range []uint32{1, 5, 8, 32773} {
			tags := tiffBaseTags(16000, 16000, comp)
			tags[8] = tiffTagSpec{279, 4, []uint32{40}}
			data := tiffBuild(pixels, tags...)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := oneimage.DecodeBytes(data)
			runtime.ReadMemStats(&after)
			if err == nil || !(errors.Is(err, oneimage.ErrFormat) || errors.Is(err, oneimage.ErrLimit)) {
				t.Fatalf("compression %d: %v", comp, err)
			}
			if d := after.TotalAlloc - before.TotalAlloc; d > 8<<20 {
				t.Fatalf("compression %d: allocated %d bytes before failing", comp, d)
			}
		}
	})
	t.Run("strip outside the file", func(t *testing.T) {
		tags := tiffBaseTags(8, 8, 1)
		tags[8] = tiffTagSpec{279, 4, []uint32{1 << 30}}
		if _, err := oneimage.DecodeBytes(tiffBuild(pixels, tags...)); !errors.Is(err, oneimage.ErrFormat) {
			t.Fatalf("%v", err)
		}
	})
	t.Run("too few tile offsets", func(t *testing.T) {
		tags := []tiffTagSpec{
			{256, 4, []uint32{64}}, {257, 4, []uint32{64}}, {258, 3, []uint32{8}}, {259, 3, []uint32{1}},
			{262, 3, []uint32{1}}, {277, 3, []uint32{1}}, {322, 4, []uint32{16}}, {323, 4, []uint32{16}},
			{324, 4, []uint32{8}}, {325, 4, []uint32{256}},
		}
		if _, err := oneimage.DecodeBytes(tiffBuild(pixels, tags...)); !errors.Is(err, oneimage.ErrFormat) {
			t.Fatalf("%v", err)
		}
	})
	t.Run("deflate expansion", func(t *testing.T) {
		// 1 MiB of zeros from a few hundred bytes of Deflate.
		var z bytes.Buffer
		if err := oneimage.EncodeTIFF(&z, tiffNoisy(1, 1, oneimage.Gray8, 1), nil); err != nil {
			t.Fatal(err)
		}
		zeros := image.NewGray(image.Rect(0, 0, 1024, 1024))
		data := tiffEncode(t, zeros, &oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionDeflate, RowsPerStrip: 1024})
		if _, err := oneimage.DecodeBytes(data); err != nil {
			t.Fatalf("default limits: %v", err)
		}
		_, err := oneimage.DecodeBytes(data, oneimage.WithLimits(oneimage.Limits{MaxExpansionRatio: 20}))
		if !errors.Is(err, oneimage.ErrLimit) {
			t.Fatalf("ratio 20: %v", err)
		}
	})
	t.Run("metadata limit", func(t *testing.T) {
		img := &oneimage.Image{Frames: []oneimage.Frame{{Image: tiffNoisy(2, 2, oneimage.Gray8, 1)}}, Metadata: oneimage.Metadata{ICC: make([]byte, 4096)}}
		var buf bytes.Buffer
		if err := oneimage.Encode(&buf, img, "tiff", nil); err != nil {
			t.Fatal(err)
		}
		_, err := oneimage.DecodeBytes(buf.Bytes(), oneimage.WithLimits(oneimage.Limits{MaxMetadataBytes: 100}))
		if !errors.Is(err, oneimage.ErrLimit) {
			t.Fatalf("%v", err)
		}
	})
	t.Run("rejected samples", func(t *testing.T) {
		tags := tiffBaseTags(8, 8, 1, tiffTagSpec{339, 3, []uint32{2}})
		if _, err := oneimage.DecodeBytes(tiffBuild(pixels, tags...)); !errors.Is(err, oneimage.ErrUnsupported) {
			t.Fatalf("signed samples: %v", err)
		}
	})
	t.Run("truncated everywhere", func(t *testing.T) {
		data := tiffEncode(t, tiffNoisy(20, 20, oneimage.RGB8, 9), &oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionLZW, RowsPerStrip: 5})
		// Only the pointer to a next directory may be missing.
		for n := 0; n < len(data)-4; n += 7 {
			if _, err := oneimage.DecodeBytes(data[:n]); err == nil {
				t.Fatalf("a file cut to %d of %d bytes decoded", n, len(data))
			}
		}
	})
}

func TestTIFFRegionAndBitDepths(t *testing.T) {
	// 4-bit gray, hand-built: two pixels per byte, scaled by 17.
	b := tiffBuild([]byte{0x01, 0x23, 0xf0, 0x88}, []tiffTagSpec{
		{256, 4, []uint32{4}}, {257, 4, []uint32{2}}, {258, 3, []uint32{4}}, {259, 3, []uint32{1}},
		{262, 3, []uint32{1}}, {273, 4, []uint32{8}}, {277, 3, []uint32{1}}, {278, 4, []uint32{2}}, {279, 4, []uint32{4}},
	}...)
	img, err := oneimage.DecodeBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	pm := oneimage.FromImage(img.Frames[0].Image)
	if pm.Format != oneimage.Gray8 || !bytes.Equal(pm.Pix8, []uint8{0, 17, 34, 51, 255, 0, 136, 136}) {
		t.Fatalf("%v %v", pm.Format, pm.Pix8)
	}
	// WhiteIsZero inverts.
	tags := tiffBaseTags(2, 1, 1)
	tags[4] = tiffTagSpec{262, 3, []uint32{0}}
	img, err = oneimage.DecodeBytes(tiffBuild([]byte{0, 255}, tags...))
	if err != nil {
		t.Fatal(err)
	}
	if pm := oneimage.FromImage(img.Frames[0].Image); !bytes.Equal(pm.Pix8, []uint8{255, 0}) {
		t.Fatalf("white is zero: %v", pm.Pix8)
	}
}

func TestTIFFOldStyleJPEGInterchange(t *testing.T) {
	// A whole JPEG stream named by JPEGInterchangeFormat is the page.
	var jb bytes.Buffer
	if err := oneimage.EncodeJPEG(&jb, tiffNoisy(16, 16, oneimage.RGB8, 1), &oneimage.JPEGOptions{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	tags := []tiffTagSpec{
		{256, 4, []uint32{16}}, {257, 4, []uint32{16}}, {258, 3, []uint32{8, 8, 8}}, {259, 3, []uint32{6}},
		{262, 3, []uint32{6}}, {277, 3, []uint32{3}}, {513, 4, []uint32{8}}, {514, 4, []uint32{uint32(jb.Len())}},
	}
	img, err := oneimage.DecodeBytes(tiffBuild(jb.Bytes(), tags...))
	if err != nil {
		t.Fatal(err)
	}
	pm := oneimage.FromImage(img.Frames[0].Image)
	if pm.Format != oneimage.RGB8 || pm.Rect.Dx() != 16 {
		t.Fatalf("%v %v", pm.Format, pm.Rect)
	}
}

func FuzzDecodeTIFF(f *testing.F) {
	for _, c := range []oneimage.TIFFCompression{oneimage.TIFFCompressionNone, oneimage.TIFFCompressionLZW,
		oneimage.TIFFCompressionDeflate, oneimage.TIFFCompressionPackBits} {
		for _, fm := range []oneimage.PixelFormat{oneimage.Gray8, oneimage.NRGBA8, oneimage.RGB16, oneimage.GrayF32, oneimage.CMYK8} {
			f.Add(tiffEncode(f, tiffNoisy(9, 6, fm, 1), &oneimage.TIFFOptions{Compression: c, RowsPerStrip: 2, Predictor: true}))
		}
	}
	f.Add(tiffEncode(f, tiffNoisy(9, 6, oneimage.Gray16, 1), &oneimage.TIFFOptions{BigTIFF: true, BigEndian: true}))
	two := &oneimage.Image{Frames: []oneimage.Frame{{Image: tiffNoisy(5, 5, oneimage.RGB8, 1)}, {Image: tiffNoisy(3, 7, oneimage.Gray8, 2)}}}
	f.Add(tiffEncode(f, two, nil))
	f.Add(tiffBuild([]byte{0x00, 0x13, 0x54}, []tiffTagSpec{
		{256, 4, []uint32{1}}, {257, 4, []uint32{1}}, {258, 3, []uint32{1}}, {259, 3, []uint32{3}},
		{262, 3, []uint32{1}}, {273, 4, []uint32{8}}, {277, 3, []uint32{1}}, {279, 4, []uint32{3}},
	}...))
	lim := oneimage.Limits{MaxPixels: 1 << 20, MaxTotalPixels: 1 << 21, MaxFrames: 50, MaxInputBytes: 1 << 22}
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := oneimage.DecodeBytes(data, oneimage.WithLimits(lim), oneimage.WithFormat("tiff"))
		info, ierr := oneimage.IdentifyBytes(data, oneimage.WithLimits(lim), oneimage.WithFormat("tiff"))
		if err != nil {
			return
		}
		if ierr != nil {
			t.Fatalf("identify failed where decode worked: %v", ierr)
		}
		if info.NumFrames != len(img.Frames) || info.Width != img.Width() || info.Height != img.Height() {
			t.Fatalf("identify %+v disagrees with decode", info)
		}
		// What decodes must encode and decode again to the same pixels.
		var buf bytes.Buffer
		if err := oneimage.Encode(&buf, img, "tiff", nil); err != nil {
			if errors.Is(err, oneimage.ErrLimit) || errors.Is(err, oneimage.ErrUnsupported) {
				return
			}
			t.Fatal(err)
		}
		back, err := oneimage.DecodeBytes(buf.Bytes(), oneimage.WithLimits(lim))
		if err != nil {
			t.Fatalf("re-decode: %v", err)
		}
		for i := range img.Frames {
			a, b := oneimage.FromImage(img.Frames[i].Image), oneimage.FromImage(back.Frames[i].Image)
			if a == nil || b == nil || a.Rect.Size() != b.Rect.Size() {
				continue
			}
			if a.Format.Sample == oneimage.Float32 {
				continue // NaN payloads compare unequal
			}
			if a.Format == b.Format {
				tiffSamePixmap(t, b, a)
			}
		}
	})
}

func ExampleEncodeTIFF() {
	pages := &oneimage.Image{Frames: []oneimage.Frame{
		{Image: image.NewGray(image.Rect(0, 0, 8, 4))},
		{Image: image.NewNRGBA(image.Rect(0, 0, 2, 2))},
	}}
	var buf bytes.Buffer
	opts := &oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionLZW, Predictor: true}
	if err := oneimage.EncodeTIFF(&buf, pages, opts); err != nil {
		panic(err)
	}
	img, err := oneimage.Decode(&buf)
	if err != nil {
		panic(err)
	}
	for i, f := range img.All() {
		fmt.Println(i, f.Image.Bounds().Size())
	}
	ti := img.Details.(*oneimage.TIFFInfo)
	fmt.Println(ti.Pages[0].Compression, ti.Pages[0].Predictor)
	// Output:
	// 0 (8,4)
	// 1 (2,2)
	// lzw 2
}

func ExampleWithRegion_tiff() {
	src := image.NewGray(image.Rect(0, 0, 100, 100))
	src.SetGray(40, 30, color.Gray{Y: 200})
	var buf bytes.Buffer
	if err := oneimage.EncodeTIFF(&buf, src, &oneimage.TIFFOptions{RowsPerStrip: 10}); err != nil {
		panic(err)
	}
	img, err := oneimage.DecodeBytes(buf.Bytes(), oneimage.WithRegion(image.Rect(38, 28, 44, 34)))
	if err != nil {
		panic(err)
	}
	fmt.Println(img.Bounds().Size(), img.At(2, 2))
	// Output: (6,6) {200}
}

func benchTIFF(b *testing.B, c oneimage.TIFFCompression, o *oneimage.TIFFOptions, f oneimage.PixelFormat, w, h int) []byte {
	src := tiffNoisy(w, h, f, 1)
	for i := range src.Pix8 {
		src.Pix8[i] = uint8(i/3*7) ^ uint8(i>>9)
	}
	if o == nil {
		o = &oneimage.TIFFOptions{}
	}
	o.Compression = c
	return tiffEncode(b, src, o)
}

func BenchmarkTIFFDecodeStrips(b *testing.B) {
	for _, c := range []oneimage.TIFFCompression{oneimage.TIFFCompressionNone, oneimage.TIFFCompressionLZW, oneimage.TIFFCompressionDeflate, oneimage.TIFFCompressionPackBits} {
		data := benchTIFF(b, c, &oneimage.TIFFOptions{Predictor: true, RowsPerStrip: 64}, oneimage.RGB8, 2000, 1500)
		b.Run(c.String(), func(b *testing.B) {
			b.SetBytes(2000 * 1500 * 3)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := oneimage.DecodeBytes(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTIFFDecodeTiles(b *testing.B) {
	// Tiles are written by hand: the encoder writes strips.
	src := tiffNoisy(1024, 1024, oneimage.RGB8, 1)
	data := tiffTiled(b, src, 128)
	b.SetBytes(1024 * 1024 * 3)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := oneimage.DecodeBytes(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTIFFDecodeMultiPage(b *testing.B) {
	pages := &oneimage.Image{}
	for i := 0; i < 10; i++ {
		pages.Frames = append(pages.Frames, oneimage.Frame{Image: tiffNoisy(800, 600, oneimage.RGB8, int64(i))})
	}
	data := tiffEncode(b, pages, &oneimage.TIFFOptions{Compression: oneimage.TIFFCompressionLZW, RowsPerStrip: 60})
	b.SetBytes(10 * 800 * 600 * 3)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := oneimage.DecodeBytes(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTIFFEncode(b *testing.B) {
	src := tiffNoisy(2000, 1500, oneimage.RGB8, 1)
	for _, c := range []oneimage.TIFFCompression{oneimage.TIFFCompressionNone, oneimage.TIFFCompressionLZW, oneimage.TIFFCompressionDeflate, oneimage.TIFFCompressionPackBits} {
		b.Run(c.String(), func(b *testing.B) {
			o := &oneimage.TIFFOptions{Compression: c, Predictor: true}
			b.SetBytes(2000 * 1500 * 3)
			b.ReportAllocs()
			for b.Loop() {
				if err := oneimage.EncodeTIFF(discard{}, src, o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// tiffTiled writes an uncompressed RGB8 file of square tiles by hand.
func tiffTiled(t testing.TB, src *oneimage.Pixmap, ts int) []byte {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	across, down := (w+ts-1)/ts, (h+ts-1)/ts
	var payload []byte
	var offs, cnts []uint32
	for ty := 0; ty < down; ty++ {
		for tx := 0; tx < across; tx++ {
			offs = append(offs, uint32(8+len(payload)))
			for y := 0; y < ts; y++ {
				for x := 0; x < ts; x++ {
					px, py := tx*ts+x, ty*ts+y
					if px < w && py < h {
						payload = append(payload, src.Pix8[py*src.Stride+px*3:py*src.Stride+px*3+3]...)
					} else {
						payload = append(payload, 0, 0, 0)
					}
				}
			}
			cnts = append(cnts, uint32(ts*ts*3))
		}
	}
	return tiffBuild(payload, []tiffTagSpec{
		{256, 4, []uint32{uint32(w)}}, {257, 4, []uint32{uint32(h)}}, {258, 3, []uint32{8, 8, 8}}, {259, 3, []uint32{1}},
		{262, 3, []uint32{2}}, {277, 3, []uint32{3}}, {322, 4, []uint32{uint32(ts)}}, {323, 4, []uint32{uint32(ts)}},
		{324, 4, offs}, {325, 4, cnts},
	}...)
}

func TestTIFFTiledMatchesRegion(t *testing.T) {
	src := tiffNoisy(150, 90, oneimage.RGB8, 4)
	data := tiffTiled(t, src, 32)
	img, err := oneimage.DecodeBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	tiffSamePixmap(t, oneimage.FromImage(img.Frames[0].Image), src)
	r := image.Rect(31, 31, 97, 65)
	part, err := oneimage.DecodeBytes(data, oneimage.WithRegion(r))
	if err != nil {
		t.Fatal(err)
	}
	want := src.SubImage(r).(*oneimage.Pixmap).Clone()
	want.Rect = want.Rect.Sub(r.Min)
	tiffSamePixmap(t, oneimage.FromImage(part.Frames[0].Image), want)
}

func TestTIFFIdentifyFrameInfoAndOrientation(t *testing.T) {
	pages := &oneimage.Image{Frames: []oneimage.Frame{
		{Image: tiffNoisy(30, 20, oneimage.RGB8, 1)},
		{Image: tiffNoisy(7, 41, oneimage.Gray8, 2)},
	}, Metadata: oneimage.Metadata{Orientation: 6}}
	data := tiffEncode(t, pages, nil)
	info, err := oneimage.IdentifyBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.FrameInfo) != 2 || info.FrameInfo[1].Width != 7 || info.FrameInfo[1].Height != 41 {
		t.Fatalf("frame info %+v", info.FrameInfo)
	}
	if info.Metadata.Orientation != 6 {
		t.Fatalf("identify orientation %d", info.Metadata.Orientation)
	}
	img, err := oneimage.DecodeBytes(data, oneimage.WithAutoOrient(false))
	if err != nil {
		t.Fatal(err)
	}
	if img.Metadata.Orientation != 6 || img.Metadata.EffectiveOrientation() != 6 {
		t.Fatalf("decode orientation %d", img.Metadata.Orientation)
	}
}
