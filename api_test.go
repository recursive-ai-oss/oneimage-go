package oneimage

import (
	"bytes"
	"errors"
	"image"
	"io"
	"testing"
)

// testRegistry builds a registry for a test and panics when a format is bad.
func testRegistry(formats ...Format) *Registry {
	r, err := NewRegistry(formats...)
	if err != nil {
		panic(err)
	}
	return r
}

func TestNewRegistryReportsBadFormats(t *testing.T) {
	png, _ := LookupFormat("png")
	sniff := func([]byte) bool { return false }
	r, err := NewRegistry(png, Format{Name: "", Sniff: sniff}, Format{Name: "png", Sniff: sniff}, Format{Name: "nosniff"})
	if r != nil || !errors.Is(err, ErrOperation) {
		t.Fatalf("got %v, %v", r, err)
	}
	if u, ok := err.(interface{ Unwrap() []error }); !ok || len(u.Unwrap()) != 3 {
		t.Errorf("want 3 joined failures, got %v", err)
	}
	if r, err := NewRegistry(png); err != nil || r == nil {
		t.Errorf("a good registry: %v %v", r, err)
	}
}

func TestCheckMethodsResolveTheReceiver(t *testing.T) {
	var zero Limits
	if err := zero.CheckFrame("x", 100, 100); err != nil {
		t.Errorf("zero limits mean the defaults: %v", err)
	}
	if err := zero.CheckFrame("x", 1<<30, 1); !errors.Is(err, ErrLimit) {
		t.Errorf("zero limits still bound the dimension: %v", err)
	}
	if err := zero.CheckFrames("x", []image.Point{{X: 10, Y: 10}}); err != nil {
		t.Errorf("CheckFrames: %v", err)
	}
	if err := zero.CheckTotal("x", 2, 10, 10); err != nil {
		t.Errorf("CheckTotal: %v", err)
	}
	if err := zero.CheckFrameBytes("x", 10, 10, 4); err != nil {
		t.Errorf("CheckFrameBytes: %v", err)
	}
	if err := zero.CheckMetadataBytes("x", 10); err != nil {
		t.Errorf("CheckMetadataBytes: %v", err)
	}
	if err := (Limits{MaxMetadataBytes: 5}).CheckMetadataBytes("x", 10); !errors.Is(err, ErrLimit) {
		t.Errorf("explicit limit: %v", err)
	}
}

func TestFormatNewOptionsMatchesNilOptions(t *testing.T) {
	pm := NewPixmap(image.Rect(0, 0, 9, 7), NRGBA8)
	for i := range pm.Pix8 {
		pm.Pix8[i] = byte(i * 5)
	}
	n := 0
	for _, f := range Formats() {
		if f.Encoder == nil || f.NewOptions == nil {
			continue
		}
		n++
		a, err := EncodeBytes(pm, f.Name, nil)
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		o := f.NewOptions()
		if o == nil {
			t.Fatalf("%s: NewOptions returned nil", f.Name)
		}
		b, err := EncodeBytes(pm, f.Name, o)
		if err != nil {
			t.Fatalf("%s with zero options: %v", f.Name, err)
		}
		if string(a) != string(b) {
			t.Errorf("%s: zero options and nil options give different bytes", f.Name)
		}
	}
	if n < 7 {
		t.Errorf("only %d built-in encoders offer NewOptions", n)
	}
}

// raDecoder is a plug-in decoder that reads through an io.ReaderAt and counts
// what it asks for.
type raDecoder struct {
	bytesDecodes int
	raDecodes    int
	readBytes    int
}

func (d *raDecoder) Capabilities() Capabilities { return 0 }
func (d *raDecoder) Identify(data []byte, lim Limits) (Info, error) {
	return Info{Width: 2, Height: 2, Frames: 1}, nil
}
func (d *raDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	d.bytesDecodes++
	return NewImage(NewPixmap(image.Rect(0, 0, 2, 2), NRGBA8)), nil
}
func (d *raDecoder) IdentifyReaderAt(r io.ReaderAt, size int64, lim Limits) (Info, error) {
	return Info{Width: 2, Height: 2, Frames: 1}, nil
}
func (d *raDecoder) DecodeReaderAt(r io.ReaderAt, size int64, req *DecodeRequest) (*Image, error) {
	d.raDecodes++
	var b [4]byte
	n, _ := r.ReadAt(b[:], 4)
	d.readBytes += n
	return NewImage(NewPixmap(image.Rect(0, 0, 2, 2), NRGBA8)), nil
}

func TestReaderAtDecoderIsUsedWithoutBuffering(t *testing.T) {
	dec := &raDecoder{}
	reg := testRegistry(Format{Name: "rat", Sniff: func(h []byte) bool { return bytes.HasPrefix(h, []byte("RAT1")) }, Decoder: dec})
	file := append([]byte("RAT1"), make([]byte, 1000)...)
	s, err := OpenReaderAt(bytes.NewReader(file), int64(len(file)), WithRegistry(reg))
	if err != nil {
		t.Fatal(err)
	}
	if s.NumFrames() != 1 {
		t.Fatalf("frames %d", s.NumFrames())
	}
	if _, err := s.Frame(0); err != nil {
		t.Fatal(err)
	}
	if dec.raDecodes != 1 || dec.bytesDecodes != 0 || dec.readBytes != 4 {
		t.Errorf("ReaderAt decodes %d, byte decodes %d, bytes read %d", dec.raDecodes, dec.bytesDecodes, dec.readBytes)
	}
	// A byte source still reaches the plain Decode.
	s2, err := Open(file, WithRegistry(reg))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Frame(0); err != nil || dec.bytesDecodes != 1 {
		t.Errorf("Open: %v, byte decodes %d", err, dec.bytesDecodes)
	}
	// A too-large file is refused before the decoder runs.
	if _, err := OpenReaderAt(bytes.NewReader(file), int64(len(file)), WithRegistry(reg), WithLimits(Limits{MaxInputBytes: 100})); !errors.Is(err, ErrLimit) {
		t.Errorf("input limit: %v", err)
	}
}

func TestDitherSurface(t *testing.T) {
	if _, err := ParseDither("ordered"); err == nil {
		t.Error(`"ordered" is not a dither any more`)
	}
	if Dither(16).Valid() {
		t.Error("DitherOrdered3x3 is the last dither")
	}
	// The dither of a dither op is its argument; WithDither does not reach it.
	pm := NewPixmap(image.Rect(0, 0, 16, 16), NRGBA8)
	for i := range pm.Pix8 {
		pm.Pix8[i] = byte(i * 3)
		if i%4 == 3 {
			pm.Pix8[i] = 255
		}
	}
	a, err := BinaryDither(DitherBayer4x4).Apply(NewImage(pm))
	if err != nil {
		t.Fatal(err)
	}
	b, err := BinaryDither(DitherBayer4x4, WithDither(DitherNone)).Apply(NewImage(pm))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(FromImage(a.Frames[0].Image).Pix8, FromImage(b.Frames[0].Image).Pix8) {
		t.Error("WithDither changed a BinaryDither")
	}
}
