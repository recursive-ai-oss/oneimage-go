package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"recursiveai.org/go/onepdf"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/jpx"
)

func readJPX(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "internal", "jpx", "testdata", "gen", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// imageDoc is a page of w by h points (one pixel a point at 72 dpi) showing
// one image of the dictionary entries dict over the whole page.
func imageDoc(w, h int, dict string, data []byte) []byte {
	var b docBuilder
	im := b.stream("/Type /XObject /Subtype /Image "+dict, data)
	b.page(fmt.Sprintf("[0 0 %d %d]", w, h), fmt.Sprintf("%d 0 0 %d 0 0 cm /Im Do", w, h),
		fmt.Sprintf("/XObject << /Im %d 0 R >>", im), "")
	return b.bytes()
}

// jp2WithProfile returns the JP2 file with its colour specification box
// replaced by one holding the ICC profile (JPEG 2000 part 1, I.5.3.3, method 2).
func jp2WithProfile(t *testing.T, jp2, profile []byte) []byte {
	t.Helper()
	be := func(b []byte) int { return int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3]) }
	put := func(n int) []byte { return []byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)} }
	var out []byte
	for pos := 0; pos+8 <= len(jp2); {
		n := be(jp2[pos:])
		typ := string(jp2[pos+4 : pos+8])
		if n < 8 || pos+n > len(jp2) {
			t.Fatal("bad JP2 box")
		}
		body := jp2[pos+8 : pos+n]
		if typ == "jp2h" {
			var hdr []byte
			for p := 0; p+8 <= len(body); {
				m := be(body[p:])
				if string(body[p+4:p+8]) == "colr" {
					c := append([]byte{2, 0, 0}, profile...)
					hdr = append(hdr, put(8+len(c))...)
					hdr = append(hdr, "colr"...)
					hdr = append(hdr, c...)
				} else {
					hdr = append(hdr, body[p:p+m]...)
				}
				p += m
			}
			out = append(out, put(8+len(hdr))...)
			out = append(out, "jp2h"...)
			out = append(out, hdr...)
		} else {
			out = append(out, jp2[pos:pos+n]...)
		}
		pos += n
	}
	return out
}

func renderedPixel(t *testing.T, pm *oneimage.Pixmap, x, y int) [3]int {
	t.Helper()
	p := px(pm, x, y)
	return [3]int{int(p[0]), int(p[1]), int(p[2])}
}

// A JPEG 2000 image whose colour is described by an embedded profile is handed
// to the reader as an ICCBased space (ISO 32000-2 8.9.5.3) and converted there.
func TestJPXEmbeddedProfileConverted(t *testing.T) {
	src := readJPX(t, "jp2-srgb.jp2")
	ref, err := jpx.Decode(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	w, h := ref.Width, ref.Height
	if len(ref.Channels) != 3 || ref.Channels[0].Depth != 8 {
		t.Fatalf("sample is not 8-bit RGB: %d channels", len(ref.Channels))
	}
	p3 := oneimage.DisplayP3()
	file := jp2WithProfile(t, src, p3.Bytes())
	dict := "/Width %d /Height %d /BitsPerComponent 8 /Filter /JPXDecode"
	plain := render1(t, imageDoc(w, h, fmt.Sprintf(dict, w, h), src))
	tagged := render1(t, imageDoc(w, h, fmt.Sprintf(dict, w, h), file))

	// What the profile makes of the stored samples, by the library's own colour engine.
	in := oneimage.NewPixmap(image.Rect(0, 0, w, h), oneimage.RGB8)
	for i := 0; i < w*h; i++ {
		for k := 0; k < 3; k++ {
			in.Pix8[3*i+k] = uint8(ref.Channels[k].Pix[i])
		}
	}
	want, err := in.ConvertColor(p3, oneimage.SRGB())
	if err != nil {
		t.Fatal(err)
	}
	differs := 0
	for y := 1; y < h-1; y += 3 {
		for x := 1; x < w-1; x += 3 {
			if got, raw := renderedPixel(t, plain, x, y), [3]int{int(in.Pix8[3*(y*w+x)]), int(in.Pix8[3*(y*w+x)+1]), int(in.Pix8[3*(y*w+x)+2])}; got != raw {
				t.Fatalf("untagged (%d,%d) = %v, want the stored %v", x, y, got, raw)
			}
			got := renderedPixel(t, tagged, x, y)
			o := 3 * (y*w + x)
			exp := [3]int{int(want.Pix8[o]), int(want.Pix8[o+1]), int(want.Pix8[o+2])}
			for k := range got {
				if d := got[k] - exp[k]; d < -2 || d > 2 {
					t.Fatalf("tagged (%d,%d) = %v, want %v within 2", x, y, got, exp)
				}
			}
			if got != renderedPixel(t, plain, x, y) {
				differs++
			}
		}
	}
	if differs == 0 {
		t.Error("the profile changed no pixel")
	}
}

// A profile the colour engine cannot read leaves the channels as stored.
func TestJPXUnreadableProfileIgnored(t *testing.T) {
	src := readJPX(t, "jp2-icc.jp2")
	ref, err := jpx.Decode(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	pm := render1(t, imageDoc(ref.Width, ref.Height,
		fmt.Sprintf("/Width %d /Height %d /BitsPerComponent 8 /Filter /JPXDecode", ref.Width, ref.Height), src))
	x, y := ref.Width/2, ref.Height/2
	o := y*ref.Width + x
	want := [3]int{int(ref.Channels[0].Pix[o]), int(ref.Channels[1].Pix[o]), int(ref.Channels[2].Pix[o])}
	if got := renderedPixel(t, pm, x, y); got != want {
		t.Errorf("pixel = %v, want the stored %v", got, want)
	}
}

// An image of more pixels than the picture bound is decoded at a reduced
// resolution: each dropped wavelet level halves both sides.
func TestJPXLargeImageDecodedReduced(t *testing.T) {
	data := readJPX(t, "rgb8.j2k")
	info, err := jpx.Identify(data, nil)
	if err != nil || info.MaxReduce < 2 {
		t.Fatalf("sample: %+v, %v", info, err)
	}
	full, err := decodeJPX(&onepdf.ImageRequest{Data: data})
	if err != nil || full.Width != info.Width {
		t.Fatalf("full decode: %v", err)
	}
	old := jpxMaxPixels
	defer func() { jpxMaxPixels = old }()
	jpxMaxPixels = int64(info.Width) * int64(info.Height) / 2
	red, err := decodeJPX(&onepdf.ImageRequest{Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if want := (info.Width + 1) / 2; red.Width != want || red.Height != (info.Height+1)/2 {
		t.Errorf("reduced size %dx%d, want %dx%d", red.Width, red.Height, want, (info.Height+1)/2)
	}
	if int64(red.Width)*int64(red.Height) > jpxMaxPixels {
		t.Errorf("%d pixels exceed the bound %d", red.Width*red.Height, jpxMaxPixels)
	}
}

// jpegOfFlat encodes a flat colour as a baseline JPEG with a JFIF segment.
func jpegOfFlat(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
	}
	var buf bytes.Buffer
	if err := oneimage.EncodeJPEG(&buf, img, &oneimage.JPEGOptions{Quality: 100, Subsampling: oneimage.JPEGSubsample444}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// jpegMarkers calls f with the position of the payload of every segment up to
// the first scan's header and the marker, in file order.
func jpegSegments(data []byte, f func(marker byte, payload []byte)) {
	for pos := 2; pos+4 <= len(data); {
		m := data[pos+1]
		n := int(data[pos+2])<<8 | int(data[pos+3])
		f(m, data[pos+4:pos+2+n])
		if m == 0xDA {
			return
		}
		pos += 2 + n
	}
}

func dctDoc(jpeg []byte, parms string) []byte {
	return imageDoc(16, 16, "/Width 16 /Height 16 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode"+parms, jpeg)
}

// ISO 32000-2 7.4.8: without an Adobe marker, /ColorTransform says whether the
// three components are YCbCr (1, the default) or already RGB (0).
func TestDCTColorTransform(t *testing.T) {
	data := jpegOfFlat(t, color.NRGBA{R: 255, A: 255}) // YCbCr of red: 76, 85, 255
	near := func(got [3]int, want [3]int, what string) {
		t.Helper()
		for k := range got {
			if d := got[k] - want[k]; d < -3 || d > 3 {
				t.Errorf("%s: pixel %v, want %v", what, got, want)
				return
			}
		}
	}
	near(renderedPixel(t, render1(t, dctDoc(data, "")), 8, 8), [3]int{255, 0, 0}, "default")
	near(renderedPixel(t, render1(t, dctDoc(data, " /DecodeParms << /ColorTransform 1 >>")), 8, 8), [3]int{255, 0, 0}, "ColorTransform 1")
	// 0: the components are the colour, so the YCbCr values show as they are.
	near(renderedPixel(t, render1(t, dctDoc(data, " /DecodeParms << /ColorTransform 0 >>")), 8, 8), [3]int{76, 85, 255}, "ColorTransform 0")

	// A file whose components are named R, G and B and has no JFIF or Adobe
	// segment is read as RGB by the decoder; the filter parameters decide
	// all the same (default and 1: YCbCr).
	rgbNamed := append([]byte(nil), data...)
	jpegSegments(rgbNamed, func(m byte, p []byte) {
		switch m {
		case 0xC0: // frame header: precision, height, width, count, then id, sampling, table per component
			for i, id := range []byte{'R', 'G', 'B'} {
				p[6+3*i] = id
			}
		case 0xDA: // scan header: count, then id and table selectors per component
			for i, id := range []byte{'R', 'G', 'B'} {
				p[1+2*i] = id
			}
		}
	})
	rgbNamed[3] = 0xE5 // JFIF's APP0 becomes an application segment nobody reads
	near(renderedPixel(t, render1(t, dctDoc(rgbNamed, "")), 8, 8), [3]int{255, 0, 0}, "named RGB, default")
	near(renderedPixel(t, render1(t, dctDoc(rgbNamed, " /DecodeParms << /ColorTransform 1 >>")), 8, 8), [3]int{255, 0, 0}, "named RGB, ColorTransform 1")
	near(renderedPixel(t, render1(t, dctDoc(rgbNamed, " /DecodeParms << /ColorTransform 0 >>")), 8, 8), [3]int{76, 85, 255}, "named RGB, ColorTransform 0")
}

// countCtx is a context that reports cancellation once Err has been asked
// more than limit times (never when limit is 0), and counts the questions.
type countCtx struct {
	context.Context
	n     atomic.Int64
	limit int64
}

func (c *countCtx) Err() error {
	if n := c.n.Add(1); c.limit > 0 && n > c.limit {
		return context.Canceled
	}
	return nil
}

// A cancelled context stops a decode part-way: the decoder asks the context
// as it works, and once it says no, returns its error after a fraction of the
// questions a complete decode asks.
func TestDecodersStopWhenContextCancelled(t *testing.T) {
	big := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	for i := range big.Pix {
		big.Pix[i] = byte(i*7 + i/1024)
	}
	var jbuf bytes.Buffer
	if err := oneimage.EncodeJPEG(&jbuf, big, &oneimage.JPEGOptions{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	jpg := jbuf.Bytes()
	cases := []struct {
		name string
		dec  ctxDecoder
		req  *onepdf.ImageRequest
	}{
		{"jpeg", decodeDCTContext, &onepdf.ImageRequest{Data: jpg, ColorTransform: -1}},
		{"jpx", decodeJPXContext, &onepdf.ImageRequest{Data: readJPX(t, "tiles-32.j2k")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			full := &countCtx{Context: context.Background()}
			if _, err := c.dec(full, c.req); err != nil {
				t.Fatal(err)
			}
			total := full.n.Load()
			if total < 8 {
				t.Fatalf("a full decode asked the context %d times; too few to show an early stop", total)
			}
			cut := &countCtx{Context: context.Background(), limit: total / 4}
			if _, err := c.dec(cut, c.req); !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			if got := cut.n.Load(); got > total/4+8 {
				t.Errorf("decode asked the context %d times after it was cancelled at %d (full decode: %d)", got, total/4, total)
			}
		})
	}
}

// The reader calls the decoders through their context form.
func TestDecodersTakeContext(t *testing.T) {
	set := imageDecoders(&config{jpx: true, jbig2: true})
	for _, f := range []string{"DCTDecode", "JPXDecode", "JBIG2Decode"} {
		d, ok := set.Lookup(f)
		if !ok {
			t.Fatalf("%s not registered", f)
		}
		if _, ok := d.(onepdf.ContextImageDecoder); !ok {
			t.Errorf("%s decoder does not implement ContextImageDecoder", f)
		}
	}
}

// The codestream's colour specification travels with the samples: an enumerated
// space as a device space, an embedded profile as ICCBased, nothing for a file
// that states none the reader can take.
func TestJPXReportsItsColourSpace(t *testing.T) {
	src := readJPX(t, "jp2-srgb.jp2")
	got, err := decodeJPX(&onepdf.ImageRequest{Data: src})
	if err != nil {
		t.Fatal(err)
	}
	if got.Space == nil || got.Space.Family != "DeviceRGB" || got.Space.Components != 3 {
		t.Errorf("enumerated sRGB: Space = %+v", got.Space)
	}
	tagged := jp2WithProfile(t, src, oneimage.DisplayP3().Bytes())
	got, err = decodeJPX(&onepdf.ImageRequest{Data: tagged})
	if err != nil {
		t.Fatal(err)
	}
	if got.Space == nil || got.Space.Family != "ICCBased" || got.Space.Components != 3 {
		t.Errorf("profile: Space = %+v", got.Space)
	}
	// The samples are the stored ones, not converted.
	ref, _ := jpx.Decode(src, nil)
	if int(got.Samples[0]) != int(ref.Channels[0].Pix[0]) {
		t.Errorf("first sample %d, stored %d", got.Samples[0], ref.Channels[0].Pix[0])
	}
}

// A target size lets the decoder drop wavelet levels, never below the target.
func TestJPXTargetSizeReducesDecode(t *testing.T) {
	data := readJPX(t, "rgb8.j2k")
	info, err := jpx.Identify(data, nil)
	if err != nil || info.MaxReduce < 2 {
		t.Fatalf("sample: %+v, %v", info, err)
	}
	for _, tw := range []int{info.Width, info.Width/2 + 1, info.Width / 4, 1} {
		th := tw * info.Height / info.Width
		got, err := decodeJPX(&onepdf.ImageRequest{Data: data, TargetWidth: tw, TargetHeight: th})
		if err != nil {
			t.Fatal(err)
		}
		if got.Width < tw || got.Height < th {
			t.Errorf("target %dx%d: got %dx%d, smaller than the target", tw, th, got.Width, got.Height)
		}
		if tw <= info.Width/4 && got.Width >= info.Width {
			t.Errorf("target %dx%d: decoded at full size %dx%d", tw, th, got.Width, got.Height)
		}
	}
}
