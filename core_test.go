package oneimage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"io"
	"reflect"
	"strings"
	"testing"
)

// exifBuilder writes small TIFF streams for the tests: a first IFD, an Exif
// sub-IFD and a GPS sub-IFD, in either byte order.
type exifBuilder struct {
	order  testOrder
	ifd0   []exifTestEntry
	exif   []exifTestEntry
	gps    []exifTestEntry
	prefix bool
}

type testOrder interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

type exifTestEntry struct {
	tag, typ int
	count    int
	val      []byte // the value as stored (inline when len <= 4)
}

func short(tag, v int) exifTestEntry {
	return exifTestEntry{tag: tag, typ: 3, count: 1, val: []byte{byte(v >> 8), byte(v)}}
}
func long(tag, v int) exifTestEntry {
	return exifTestEntry{tag: tag, typ: 4, count: 1, val: binary.BigEndian.AppendUint32(nil, uint32(v))}
}
func ascii(tag int, s string) exifTestEntry {
	return exifTestEntry{tag: tag, typ: 2, count: len(s) + 1, val: append([]byte(s), 0)}
}
func rationals(tag int, vals ...[2]uint32) exifTestEntry {
	var b []byte
	for _, v := range vals {
		b = binary.BigEndian.AppendUint32(b, v[0])
		b = binary.BigEndian.AppendUint32(b, v[1])
	}
	return exifTestEntry{tag: tag, typ: 5, count: len(vals), val: b}
}

// build lays out the stream. Values in entries are given big-endian for
// SHORT and LONG and converted to the builder's order here.
func (b *exifBuilder) build() []byte {
	order := b.order
	if order == nil {
		order = binary.LittleEndian
	}
	var out []byte
	out = append(out, 'I', 'I')
	if order == binary.BigEndian {
		out[0], out[1] = 'M', 'M'
	}
	out = order.AppendUint16(out, 42)
	out = order.AppendUint32(out, 8)
	// Each IFD is written after the previous one; sub-IFD pointers are
	// patched once their offsets are known.
	write := func(es []exifTestEntry, patch map[int]int) int {
		off := len(out)
		out = order.AppendUint16(out, uint16(len(es)))
		dataStart := off + 2 + len(es)*12 + 4
		var data []byte
		for _, e := range es {
			out = order.AppendUint16(out, uint16(e.tag))
			out = order.AppendUint16(out, uint16(e.typ))
			out = order.AppendUint32(out, uint32(e.count))
			val := e.val
			if p, ok := patch[e.tag]; ok {
				val = binary.BigEndian.AppendUint32(nil, uint32(p))
			}
			switch e.typ {
			case 3:
				val = order.AppendUint16(nil, binary.BigEndian.Uint16(val))
			case 4:
				val = order.AppendUint32(nil, binary.BigEndian.Uint32(val))
			case 5:
				v2 := make([]byte, 0, len(val))
				for i := 0; i+4 <= len(val); i += 4 {
					v2 = order.AppendUint32(v2, binary.BigEndian.Uint32(val[i:]))
				}
				val = v2
			}
			if len(val) <= 4 {
				out = append(out, val...)
				out = append(out, make([]byte, 4-len(val))...)
			} else {
				out = order.AppendUint32(out, uint32(dataStart+len(data)))
				data = append(data, val...)
			}
		}
		out = order.AppendUint32(out, 0)
		out = append(out, data...)
		return off
	}
	// The first IFD must start at 8: write it with placeholders, then the
	// sub-IFDs, and patch the pointers in place.
	first := write(b.ifd0, nil)
	_ = first
	patch := map[int]int{}
	if len(b.exif) > 0 {
		patch[0x8769] = write(b.exif, nil)
	}
	if len(b.gps) > 0 {
		patch[0x8825] = write(b.gps, nil)
	}
	for tag, off := range patch {
		for i := 8 + 2; i+12 <= len(out); i += 12 {
			if int(order.Uint16(out[i:])) == tag && order.Uint16(out[i+2:]) == 4 {
				order.PutUint32(out[i+8:], uint32(off))
				break
			}
		}
	}
	if b.prefix {
		out = append([]byte("Exif\x00\x00"), out...)
	}
	return out
}

func testExif(o testOrder) []byte {
	b := &exifBuilder{order: o,
		ifd0: []exifTestEntry{
			ascii(0x010F, "OneCam"), ascii(0x0110, "K-1"), short(0x0112, 6), ascii(0x0131, "kit-1.0"),
			long(0x8769, 0), long(0x8825, 0),
		},
		exif: []exifTestEntry{ascii(0x9003, "2021:03:04 05:06:07"), short(0xA002, 24), short(0xA003, 18)},
		gps: []exifTestEntry{
			ascii(1, "N"), rationals(2, [2]uint32{37, 1}, [2]uint32{30, 1}, [2]uint32{0, 1}),
			ascii(3, "W"), rationals(4, [2]uint32{122, 1}, [2]uint32{15, 1}, [2]uint32{0, 1}),
			{tag: 5, typ: 1, count: 1, val: []byte{1}}, rationals(6, [2]uint32{25, 2}),
		},
	}
	return b.build()
}

func TestParseExif(t *testing.T) {
	for _, o := range []testOrder{binary.LittleEndian, binary.BigEndian} {
		f, err := ParseExif(testExif(o))
		if err != nil {
			t.Fatalf("%v: %v", o, err)
		}
		if f.Orientation != 6 || f.PixelWidth != 24 || f.PixelHeight != 18 || f.Make != "OneCam" || f.Model != "K-1" || f.Software != "kit-1.0" {
			t.Errorf("%v: fields %+v", o, f)
		}
		if got := f.CaptureTime.Format("2006-01-02T15:04:05"); got != "2021-03-04T05:06:07" {
			t.Errorf("%v: capture time %q", o, got)
		}
		g := f.GPS
		if g == nil || g.Latitude != 37.5 || g.Longitude != -122.25 || !g.HasAltitude || g.Altitude != -12.5 {
			t.Errorf("%v: gps %+v", o, g)
		}
	}
}

func TestParseExifLeniency(t *testing.T) {
	// The "Exif\0\0" prefix is skipped.
	b := &exifBuilder{ifd0: []exifTestEntry{short(0x0112, 3)}, prefix: true}
	if f, err := ParseExif(b.build()); err != nil || f.Orientation != 3 {
		t.Errorf("prefixed: %+v, %v", f, err)
	}
	// An orientation outside 1 to 8 or stored as a LONG is absent, and the
	// other tags still read.
	for _, e := range []exifTestEntry{short(0x0112, 0), short(0x0112, 9), long(0x0112, 6)} {
		b := &exifBuilder{ifd0: []exifTestEntry{e, ascii(0x010F, "X")}}
		f, err := ParseExif(b.build())
		if err != nil || f.Orientation != 0 || f.Make != "X" {
			t.Errorf("%+v: %+v, %v", e, f, err)
		}
	}
	// Latitude without longitude is no position.
	b = &exifBuilder{ifd0: []exifTestEntry{long(0x8825, 0)}, gps: []exifTestEntry{ascii(1, "N"), rationals(2, [2]uint32{1, 1}, [2]uint32{0, 1}, [2]uint32{0, 1})}}
	if f, _ := ParseExif(b.build()); f.GPS != nil {
		t.Errorf("latitude only gave %+v", f.GPS)
	}
	// A zero denominator is no position, not a panic.
	b = &exifBuilder{ifd0: []exifTestEntry{long(0x8825, 0)}, gps: []exifTestEntry{
		ascii(1, "N"), rationals(2, [2]uint32{1, 0}, [2]uint32{0, 1}, [2]uint32{0, 1}),
		ascii(3, "E"), rationals(4, [2]uint32{1, 1}, [2]uint32{0, 1}, [2]uint32{0, 1})}}
	if f, _ := ParseExif(b.build()); f.GPS != nil {
		t.Errorf("zero denominator gave %+v", f.GPS)
	}
	for _, bad := range [][]byte{nil, []byte("II*"), []byte("XX\x2a\x00\x08\x00\x00\x00"), []byte("II\x2b\x00\x08\x00\x00\x00\x00\x00"), []byte("II\x2a\x00\xff\xff\xff\x7f")} {
		if _, err := ParseExif(bad); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestExifIFDLoopTerminates(t *testing.T) {
	b := testExif(binary.LittleEndian)
	// Point the first IFD's next-IFD offset back at itself.
	n := int(binary.LittleEndian.Uint16(b[8:]))
	binary.LittleEndian.PutUint32(b[8+2+n*12:], 8)
	if f, err := ParseExif(b); err != nil || f.Make != "OneCam" {
		t.Errorf("%+v, %v", f, err)
	}
}

func TestExifForOutput(t *testing.T) {
	in := testExif(binary.BigEndian)
	out, err := ExifForOutput(in, 12, 9, 1)
	if err != nil {
		t.Fatal(err)
	}
	f, err := ParseExif(out)
	if err != nil || f.Orientation != 1 || f.PixelWidth != 12 || f.PixelHeight != 9 || f.Make != "OneCam" || f.GPS == nil {
		t.Fatalf("%+v, %v", f, err)
	}
	if len(out) != len(in) {
		t.Errorf("length %d, was %d", len(out), len(in))
	}
	// A dimension too large for a SHORT turns the entry into a LONG.
	big, err := ExifForOutput(in, 70000, 9, 6)
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := ParseExif(big); f.PixelWidth != 70000 || f.PixelHeight != 9 || f.Orientation != 6 {
		t.Errorf("wide: %+v", f)
	}
	// The input is not modified; no block gives no block; the prefix is dropped.
	if f, _ := ParseExif(in); f.Orientation != 6 {
		t.Error("input changed")
	}
	if out, err := ExifForOutput(nil, 1, 1, 1); out != nil || err != nil {
		t.Errorf("empty: %v, %v", out, err)
	}
	pre := (&exifBuilder{ifd0: []exifTestEntry{short(0x0112, 8)}, prefix: true}).build()
	if o, _ := ExifForOutput(pre, 1, 1, 1); bytes.HasPrefix(o, []byte("Exif")) {
		t.Error("prefix kept")
	}
	for _, o := range []int{-1, 0, 9} {
		if _, err := ExifForOutput(in, 1, 1, o); !errors.Is(err, ErrOperation) {
			t.Errorf("orientation %d: %v", o, err)
		}
	}
	if _, err := ExifForOutput([]byte("garbage!"), 1, 1, 1); !errors.Is(err, ErrFormat) {
		t.Errorf("garbage: %v", err)
	}
}

func FuzzParseExif(f *testing.F) {
	for _, o := range []testOrder{binary.LittleEndian, binary.BigEndian} {
		f.Add(testExif(o))
	}
	f.Add((&exifBuilder{ifd0: []exifTestEntry{short(0x0112, 3)}, prefix: true}).build())
	f.Add([]byte("II*\x00\x08\x00\x00\x00\xff\xff"))
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := ParseExif(data)
		b, err2 := ParseExif(data)
		if (err == nil) != (err2 == nil) || (err == nil && !reflect.DeepEqual(a, b)) {
			t.Fatal("ParseExif is not deterministic")
		}
		if err != nil {
			if !errors.Is(err, ErrFormat) {
				t.Fatalf("error outside the categories: %v", err)
			}
			return
		}
		// A block that parses can be rewritten for any orientation, and the
		// result parses and keeps the new values.
		for _, o := range []int{1, 6} {
			out, err := ExifForOutput(data, 30, 20, o)
			if err != nil {
				t.Fatalf("parsed but not rewritten: %v", err)
			}
			g, err := ParseExif(out)
			if err != nil {
				t.Fatalf("rewritten block does not parse: %v", err)
			}
			if a.Orientation != 0 && g.Orientation != o {
				t.Fatalf("orientation %d, want %d", g.Orientation, o)
			}
			if a.PixelWidth != 0 && a.PixelWidth == exifPixelXInExifIFD(data) && g.PixelWidth != 30 {
				t.Fatalf("width %d, want 30", g.PixelWidth)
			}
		}
	})
}

// exifPixelXInExifIFD is a's pixel width when it came from the Exif IFD (and
// so is the entry ExifForOutput rewrites), else 0.
func exifPixelXInExifIFD(data []byte) int {
	x, off, err := exifOpen(data)
	if err != nil {
		return 0
	}
	e, ok := exifFind(x.ifd(off), exifTagExifIFD)
	if !ok || e.typ != 4 {
		return 0
	}
	o, ok := x.uint(e)
	if !ok {
		return 0
	}
	if e, ok := exifFind(x.ifd(o), exifTagPixelX); ok && e.count == 1 && (e.typ == 3 || e.typ == 4) {
		v, _ := x.uint(e)
		return v
	}
	return 0
}

func TestMetadataValues(t *testing.T) {
	m := Metadata{ICC: []byte("icc"), Exif: testExif(binary.LittleEndian), XMP: []byte("xmp"), IPTC: []byte("ip"), Orientation: 6,
		Text: []TextEntry{{Keyword: "k", Text: "v"}}}
	if n := m.TotalBytes(); n != 3+len(m.Exif)+3+2 {
		t.Errorf("TotalBytes %d", n)
	}
	s := m.Stripped(false)
	if s.TotalBytes() != 0 || s.Orientation != 6 || len(s.Text) != 0 {
		t.Errorf("stripped: %+v", s)
	}
	if s := m.Stripped(true); string(s.ICC) != "icc" || s.Exif != nil {
		t.Errorf("stripped keeping ICC: %+v", s)
	}
	if _, err := m.WithOrientation(9); !errors.Is(err, ErrOperation) {
		t.Errorf("orientation 9: %v", err)
	}
	if w, err := m.WithOrientation(3); err != nil || w.Orientation != 3 || m.Orientation != 6 {
		t.Errorf("with orientation: %+v %v", w, err)
	}
	if m.WithICC(nil).ICC != nil || string(m.WithICC([]byte("n")).ICC) != "n" {
		t.Error("WithICC")
	}
	if (Metadata{Exif: testExif(binary.LittleEndian)}).EffectiveOrientation() != 6 || (Metadata{}).EffectiveOrientation() != 1 {
		t.Error("EffectiveOrientation")
	}
}

func TestRegistryOrderAndLookup(t *testing.T) {
	png, _ := LookupFormat("PNG")
	all := Format{Name: "all", Sniff: func([]byte) bool { return true }}
	sig, _ := EncodeBytes(NewPixmap(image.Rect(0, 0, 1, 1), NRGBA8), "png", nil)
	r := testRegistry(all, png)
	if f, ok := r.Detect(sig); !ok || f.Name != "all" {
		t.Errorf("earlier registration should win: %v %v", f.Name, ok)
	}
	r = testRegistry(png, all)
	if f, _ := r.Detect(sig); f.Name != "png" {
		t.Errorf("got %v", f.Name)
	}
	if f, ok := r.Detect([]byte("zzzz")); !ok || f.Name != "all" {
		t.Error("catch-all should take the rest")
	}
	if err := r.Add(png); !errors.Is(err, ErrOperation) {
		t.Errorf("duplicate: %v", err)
	}
	if err := r.Add(Format{Name: "x"}); !errors.Is(err, ErrOperation) {
		t.Errorf("no sniff: %v", err)
	}
	if _, ok := testRegistry().Detect(sig); ok {
		t.Error("an empty registry detects nothing")
	}
	for in, want := range map[string]string{"png": "png", ".PNG": "png", "dir/a.b/photo.JPG": "jpeg", "x.webp": "webp", "scan.jpeg": "jpeg"} {
		if f, ok := FormatForExtension(in); !ok || f.Name != want {
			t.Errorf("%q: %v %v", in, f.Name, ok)
		}
	}
	for _, in := range []string{"", ".", "noextension", ".xyz", "a/b"} {
		if _, ok := FormatForExtension(in); ok {
			t.Errorf("%q found", in)
		}
	}
}

func TestRegistryLimits(t *testing.T) {
	data, _ := EncodeBytes(NewPixmap(image.Rect(0, 0, 20, 2), NRGBA8), "png", nil)
	reg := testRegistry()
	png, _ := LookupFormat("png")
	reg.Add(png)
	reg.SetLimits(Limits{MaxDimension: 10})
	if _, err := Open(data, WithRegistry(reg)); !errors.Is(err, ErrLimit) {
		t.Errorf("registry limits: %v", err)
	}
	// Limits given to the call replace the registry's.
	if _, err := Open(data, WithRegistry(reg), WithLimits(Limits{MaxDimension: 30})); err != nil {
		t.Errorf("call limits: %v", err)
	}
	if _, err := Open([]byte("not an image"), WithRegistry(reg)); !errors.Is(err, ErrFormat) {
		t.Errorf("unknown: %v", err)
	}
}

// pngWithOrientation encodes a w by h image carrying an Exif block that says
// the stored pixels need orientation o.
func pngWithOrientation(t *testing.T, w, h, o int) []byte {
	t.Helper()
	pm := NewPixmap(image.Rect(0, 0, w, h), NRGBA8)
	for i := range pm.Pix8 {
		pm.Pix8[i] = byte(i * 7)
	}
	img := NewImage(pm)
	img.Metadata.Exif = (&exifBuilder{ifd0: []exifTestEntry{short(0x0112, o), long(0x8769, 0)},
		exif: []exifTestEntry{short(0xA002, w), short(0xA003, h)}}).build()
	data, err := EncodeBytes(img, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOpenAppliesOrientation(t *testing.T) {
	data := pngWithOrientation(t, 5, 3, 6)
	stored, err := DecodeBytes(data, WithAutoOrient(false))
	if err != nil {
		t.Fatal(err)
	}
	if stored.Width() != 5 || stored.Metadata.Orientation != 6 {
		t.Fatalf("WithAutoOrient(false) keeps the stored pixels: %dx%d orientation %d", stored.Width(), stored.Height(), stored.Metadata.Orientation)
	}
	if def, err := DecodeBytes(data); err != nil || def.Width() != 3 || def.Metadata.Orientation != 1 {
		t.Fatalf("Decode is upright by default: %v %v", def, err)
	}
	if reg, err := DecodeBytes(data, WithRegion(image.Rect(0, 0, 2, 2))); err != nil || reg.Width() != 2 || reg.Metadata.Orientation != 6 {
		t.Fatalf("a region decode stays in the stored frame: %v %v", reg.Metadata.Orientation, err)
	}
	s, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if info := s.Info(); info.Width != 3 || info.Height != 5 || info.Metadata.Orientation != 1 || info.FrameInfo[0].Width != 3 {
		t.Errorf("info %+v", info)
	}
	img, err := s.Image()
	if err != nil || img.Width() != 3 || img.Height() != 5 || img.Metadata.Orientation != 1 {
		t.Fatalf("image %v %v", img, err)
	}
	want, _ := Orient(FromImage(stored.Frames[0].Image), 6)
	if !bytes.Equal(FromImage(img.Frames[0].Image).Pix8, want.Pix8) {
		t.Error("pixels are not the oriented ones")
	}
	// Saved, the Exif block says upright with the upright size.
	out, err := EncodeBytes(img, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	back, _ := DecodeBytes(out)
	if f, err := ParseExif(back.Metadata.Exif); err != nil || f.Orientation != 1 || f.PixelWidth != 3 || f.PixelHeight != 5 {
		t.Errorf("saved exif %+v %v", f, err)
	}
	// Off: stored size and orientation.
	s, _ = Open(data, WithAutoOrient(false))
	if info := s.Info(); info.Width != 5 || info.Metadata.Orientation != 6 {
		t.Errorf("off: %+v", info)
	}
	up, err := Decode(bytes.NewReader(data), WithAutoOrient(true))
	if err != nil || up.Width() != 3 {
		t.Errorf("Decode with WithAutoOrient: %v %v", up, err)
	}
}

func TestSourceRegionEqualsCrop(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 37, 29), NRGBA8)
	for i := range pm.Pix8 {
		pm.Pix8[i] = byte(i*31 + i/7)
	}
	for _, format := range []string{"png", "gif", "webp", "bmp"} {
		data, err := EncodeBytes(pm, format, nil)
		if err != nil {
			t.Fatal(format, err)
		}
		whole, _ := Decode(bytes.NewReader(data))
		full := FromImage(whole.Frames[0].Image)
		for _, r := range []image.Rectangle{image.Rect(0, 0, 37, 29), image.Rect(3, 4, 20, 15), image.Rect(36, 28, 37, 29), image.Rect(0, 10, 37, 11)} {
			s, err := Open(data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.Region(0, r)
			if err != nil {
				t.Fatal(format, r, err)
			}
			if got.Rect != image.Rect(0, 0, r.Dx(), r.Dy()) {
				t.Errorf("%s %v: bounds %v", format, r, got.Rect)
			}
			for y := 0; y < r.Dy(); y++ {
				if !bytes.Equal(got.Row8(y), full.Row8(r.Min.Y + y)[r.Min.X*4:r.Max.X*4]) {
					t.Fatalf("%s %v: row %d differs", format, r, y)
				}
			}
		}
		s, _ := Open(data)
		for _, bad := range []image.Rectangle{image.Rect(-1, 0, 4, 4), image.Rect(30, 0, 40, 4), image.Rect(0, 0, 0, 5), image.Rect(0, 25, 4, 30)} {
			if _, err := s.Region(0, bad); !errors.Is(err, ErrOperation) {
				t.Errorf("%s %v: %v", format, bad, err)
			}
		}
	}
}

// damagedPNG is a 4x4 PNG whose compressed data is damaged, with the chunk
// checksum made right again so only the pixel stream is wrong.
func damagedPNG(t *testing.T) []byte {
	t.Helper()
	pm := NewPixmap(image.Rect(0, 0, 4, 4), NRGBA8)
	data, err := EncodeBytes(pm, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(data, []byte("IDAT"))
	n := int(binary.BigEndian.Uint32(data[i-4:]))
	for k := 4 + 2; k < n; k++ { // past the zlib header: garbage deflate data
		data[i+k] = 0xFF
	}
	binary.BigEndian.PutUint32(data[i+4+n:], crc32.ChecksumIEEE(data[i:i+4+n]))
	return data
}

func TestOpenIsLazyUnlessValidated(t *testing.T) {
	data := damagedPNG(t)
	s, err := Open(data)
	if err != nil {
		t.Fatalf("Open reads the header only: %v", err)
	}
	if s.Info().Width != 4 {
		t.Error("info missing")
	}
	if _, err := s.Frame(0); !errors.Is(err, ErrFormat) {
		t.Errorf("first read: %v", err)
	}
	if _, err := Open(data, WithValidate(true)); !errors.Is(err, ErrFormat) {
		t.Errorf("validate: %v", err)
	}
}

func TestSourceCheck(t *testing.T) {
	data, _ := EncodeBytes(NewPixmap(image.Rect(0, 0, 2, 2), NRGBA8), "png", nil)
	changed := false
	s, err := Open(data, WithSourceCheck(func() error {
		if changed {
			return errors.New("size changed")
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	changed = true
	_, err = s.Frame(0)
	var sc *SourceChangedError
	if !errors.As(err, &sc) || !errors.Is(err, ErrSourceChanged) || !errors.Is(err, ErrOperation) {
		t.Errorf("got %v", err)
	}
}

func TestSourceFrameLimitStopsEarly(t *testing.T) {
	// An animation whose later frames are damaged still gives its first frame.
	pm := NewPixmap(image.Rect(0, 0, 4, 4), NRGBA8)
	img := &Image{Frames: []Frame{{Image: pm}, {Image: pm.Clone()}, {Image: pm.Clone()}}}
	img.Frames[1].Image.(*Pixmap).Pix8[0] = 200
	img.Frames[2].Image.(*Pixmap).Pix8[0] = 100
	data, err := EncodeBytes(img, "gif", nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(data)
	if err != nil || s.NumFrames() != 3 {
		t.Fatalf("%v %v", s, err)
	}
	if _, err := s.Frame(1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Frame(3); !errors.Is(err, ErrOperation) {
		t.Errorf("frame 3 of 3: %v", err)
	}
	full, err := s.Image()
	if err != nil || len(full.Frames) != 3 {
		t.Fatalf("%v %v", full, err)
	}
	s.Release()
	if f, err := s.Frame(2); err != nil || f.Image == nil {
		t.Errorf("after release: %v", err)
	}
}

func TestEncodeCorrectsExifAndDropsBadExif(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 6, 4), NRGBA8)
	img := NewImage(pm)
	img.Metadata.Exif = (&exifBuilder{ifd0: []exifTestEntry{short(0x0112, 6), long(0x8769, 0)},
		exif: []exifTestEntry{short(0xA002, 99), short(0xA003, 99)}}).build()
	img.Metadata.Orientation = 1
	for _, format := range []string{"png", "jpeg", "webp"} {
		data, err := EncodeBytes(img, format, nil)
		if err != nil {
			t.Fatal(format, err)
		}
		back, err := DecodeBytes(data)
		if err != nil {
			t.Fatal(format, err)
		}
		f, err := ParseExif(back.Metadata.Exif)
		if err != nil || f.Orientation != 1 || f.PixelWidth != 6 || f.PixelHeight != 4 {
			t.Errorf("%s: %+v %v", format, f, err)
		}
	}
	// The caller's image is not touched.
	if f, _ := ParseExif(img.Metadata.Exif); f.Orientation != 6 || f.PixelWidth != 99 {
		t.Error("input metadata changed")
	}
	img.Metadata.Exif = []byte("not exif at all")
	data, err := EncodeBytes(img, "png", nil)
	if err != nil {
		t.Fatal(err)
	}
	if back, _ := DecodeBytes(data); len(back.Metadata.Exif) != 0 {
		t.Error("an Exif block that cannot be parsed should be dropped")
	}
}

func TestEncodeLimits(t *testing.T) {
	img := NewPixmap(image.Rect(0, 0, 50, 2), NRGBA8)
	if err := Encode(&bytes.Buffer{}, img, "png", nil, WithLimits(Limits{MaxDimension: 40})); !errors.Is(err, ErrLimit) {
		t.Errorf("wide: %v", err)
	}
	if err := Encode(&bytes.Buffer{}, img, "png", nil, WithLimits(Limits{MaxMetadataBytes: 3})); err != nil {
		t.Errorf("no metadata: %v", err)
	}
	im := NewImage(img)
	im.Metadata.XMP = []byte("12345")
	if err := Encode(&bytes.Buffer{}, im, "png", nil, WithLimits(Limits{MaxMetadataBytes: 3})); !errors.Is(err, ErrLimit) {
		t.Errorf("metadata: %v", err)
	}
}

type plugEncoder struct {
	formats []PixelFormat
	single  bool
	got     *Image
	lim     Limits
}

func (e *plugEncoder) PixelFormats() []PixelFormat { return e.formats }
func (e *plugEncoder) SingleFrame() bool           { return e.single }
func (e *plugEncoder) Encode(w io.Writer, img *Image, opts any) error {
	e.got = img
	return nil
}
func (e *plugEncoder) EncodeLimited(w io.Writer, img *Image, opts any, req *EncodeRequest) error {
	lim := req.Limits
	e.got, e.lim = img, lim
	return nil
}

func TestPluginEncoderNegotiation(t *testing.T) {
	enc := &plugEncoder{formats: []PixelFormat{NRGBA16, NRGBA8}, single: true}
	reg := testRegistry(Format{Name: "plug", Sniff: func([]byte) bool { return false }, Encoder: enc})
	a := NewPixmap(image.Rect(0, 0, 2, 2), NRGBA8)
	b := NewPixmap(image.Rect(0, 0, 2, 2), NRGBA8)
	img := &Image{Frames: []Frame{{Image: a}, {Image: b}}, LoopCount: 3}
	if err := Encode(&bytes.Buffer{}, img, "plug", nil, WithEncodeRegistry(reg), WithLimits(Limits{MaxDimension: 77})); err != nil {
		t.Fatal(err)
	}
	if len(enc.got.Frames) != 1 || enc.got.LoopCount != 0 || FromImage(enc.got.Frames[0].Image).Format != NRGBA8 || enc.lim.MaxDimension != 77 {
		t.Errorf("got %d frames, loops %d, limits %+v", len(enc.got.Frames), enc.got.LoopCount, enc.lim)
	}
	cases := []struct {
		src       PixelFormat
		supported []PixelFormat
		want      PixelFormat
	}{
		{NRGBA8, []PixelFormat{NRGBA16, NRGBA8}, NRGBA8},
		{Gray8, []PixelFormat{RGB8, Gray8, NRGBA8}, Gray8},
		{NRGBA16, []PixelFormat{NRGBA8, NRGBA16}, NRGBA16},
		{RGB8, []PixelFormat{Gray8, RGB8}, RGB8},
		{NRGBA8, []PixelFormat{RGB8, Gray8}, RGB8},
		{Gray8, []PixelFormat{RGB8}, RGB8},
		{RGB16, []PixelFormat{RGB8}, RGB8},
	}
	for _, c := range cases {
		if got, ok := BestFormat(c.src, c.supported); !ok || got != c.want {
			t.Errorf("%v from %v: %v", c.src, c.supported, got)
		}
	}
	if _, ok := BestFormat(RGB8, nil); ok {
		t.Error("nothing supported")
	}
}

func TestCopyRegion(t *testing.T) {
	p := NewPixmap(image.Rect(2, 3, 7, 8), NRGBA16)
	for i := range p.Pix16 {
		p.Pix16[i] = uint16(i * 257)
	}
	r := image.Rect(3, 4, 6, 7)
	row := p.PackedRowBytes(r.Dx())
	if row != 3*4*2 {
		t.Fatalf("row bytes %d", row)
	}
	dst := bytes.Repeat([]byte{0xEE}, 3*(row+4))
	if err := p.CopyRegion(dst, row+4, r); err != nil {
		t.Fatal(err)
	}
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx()*4; x++ {
			want := p.Pix16[(r.Min.Y+y-3)*p.Stride+(r.Min.X-2)*4+x]
			got := binary.BigEndian.Uint16(dst[y*(row+4)+2*x:])
			if got != want {
				t.Fatalf("(%d,%d): %d, want %d", x, y, got, want)
			}
		}
		if y < r.Dy()-1 {
			for _, v := range dst[y*(row+4)+row : (y+1)*(row+4)] {
				if v != 0xEE {
					t.Fatal("padding written")
				}
			}
		}
	}
	for _, c := range []struct {
		name   string
		dst    []byte
		stride int
		r      image.Rectangle
	}{
		{"outside", make([]byte, 999), row, image.Rect(0, 0, 3, 3)},
		{"empty", make([]byte, 999), row, image.Rect(3, 4, 3, 7)},
		{"past the end", make([]byte, 999), row, image.Rect(3, 6, 6, 9)},
		{"short stride", make([]byte, 999), row - 1, r},
		{"small destination", make([]byte, 3*row-1), row, r},
	} {
		if err := p.CopyRegion(c.dst, c.stride, c.r); !errors.Is(err, ErrOperation) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestJPEGCarriesIPTC(t *testing.T) {
	img := NewImage(NewPixmap(image.Rect(0, 0, 8, 8), RGB8))
	img.Metadata.IPTC = []byte("\x1c\x02\x05\x00\x03abc") // odd length: padded in the file
	data, err := EncodeBytes(img, "jpeg", nil)
	if err != nil {
		t.Fatal(err)
	}
	back, err := DecodeBytes(data)
	if err != nil || !bytes.Equal(back.Metadata.IPTC, img.Metadata.IPTC) {
		t.Fatalf("%q %v", back.Metadata.IPTC, err)
	}
	if info, _ := IdentifyBytes(data); !bytes.Equal(info.Metadata.IPTC, img.Metadata.IPTC) {
		t.Error("Identify does not report IPTC")
	}
	// A cut-short or foreign APP13 block gives none instead of a panic.
	for _, b := range [][]byte{nil, []byte("8BIM"), []byte("8BIM\x04\x04\x00\x00\xff\xff\xff\xff"), []byte("8BIM\x03\xed\x00\x00\x00\x00\x00\x02ab")} {
		if got := jpegIPTC(b); got != nil {
			t.Errorf("%q gave %q", b, got)
		}
	}
}

func TestIdentifyFillsFrameFacts(t *testing.T) {
	data := pngWithOrientation(t, 5, 3, 6)
	info, err := IdentifyBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if info.Metadata.Orientation != 6 || len(info.FrameInfo) != 1 || info.FrameInfo[0].Width != 5 || !info.HasExif {
		t.Errorf("%+v", info)
	}
	if _, err := IdentifyBytes(data, WithLimits(Limits{MaxDimension: 4})); !errors.Is(err, ErrLimit) {
		t.Errorf("limits: %v", err)
	}
	if _, err := IdentifyBytes(data, WithLimits(Limits{MaxMetadataBytes: 10})); !errors.Is(err, ErrLimit) {
		t.Errorf("metadata limit: %v", err)
	}
}

func TestUnrestrictedReaderIsRead(t *testing.T) {
	data, _ := EncodeBytes(NewPixmap(image.Rect(0, 0, 3, 3), NRGBA8), "png", nil)
	if _, err := Decode(bytes.NewReader(data), WithLimits(UnrestrictedLimits())); err != nil {
		t.Fatalf("unrestricted limits must not stop the reader: %v", err)
	}
	if _, err := Decode(strings.NewReader(string(data)), WithLimits(Limits{MaxInputBytes: 10})); !errors.Is(err, ErrLimit) {
		t.Errorf("input cap: %v", err)
	}
}

func TestFrameBytesLimit(t *testing.T) {
	l := DefaultLimits().Resolved()
	if err := l.CheckFrameBytes("x", 1<<14, 1<<14, 4); !errors.Is(err, ErrLimit) {
		t.Errorf("a 2^28-pixel RGBA frame: %v", err)
	}
	if err := l.CheckFrameBytes("x", 1<<13, 1<<13, 4); err != nil {
		t.Errorf("2^26 pixels: %v", err)
	}
	if err := UnrestrictedLimits().Resolved().CheckFrameBytes("x", 1<<14, 1<<14, 4); err != nil {
		t.Errorf("unrestricted: %v", err)
	}
}
