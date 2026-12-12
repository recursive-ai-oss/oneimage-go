package jbig2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

// seg builds one segment (header and data) with no referred-to segments.
func seg(num uint32, typ byte, page byte, data []byte) []byte {
	b := append(u32(num), typ, 0, page)
	b = append(b, u32(uint32(len(data)))...)
	return append(b, data...)
}

func pageInfo(w, h uint32, flags byte, stripe uint16) []byte {
	b := append(u32(w), u32(h)...)
	b = append(b, 0, 0, 0, 0, 0, 0, 0, 0, flags)
	return binary.BigEndian.AppendUint16(b, stripe)
}

func regionBytes(w, h, x, y uint32, op byte) []byte {
	b := append(u32(w), u32(h)...)
	b = append(b, u32(x)...)
	b = append(b, u32(y)...)
	return append(b, op)
}

func readStream(t *testing.T, name string) (data, globals []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "streams", name+".jb2e"))
	if err != nil {
		t.Fatal(err)
	}
	globals, _ = os.ReadFile(filepath.Join("testdata", "streams", name+".jb2g"))
	return
}

// A standalone file in each organisation decodes to the same page as the
// embedded stream it was built from.
func TestFileOrganisations(t *testing.T) {
	for _, name := range []string{"jbig2-text-region", "jbig2-generic-template-0-typical-prediction",
		"jbig2-huffman-dictionary-and-text-region", "jbig2-halftone-template-0"} {
		data, _ := readStream(t, name)
		want, err := Decode(data, nil, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		lim := DefaultLimits()
		// Sequential: file header, then the segments as they are.
		seq := append(append([]byte{}, fileID...), 0x01, 0, 0, 0, 1)
		seq = append(seq, data...)
		// Random access: all headers, then all data, ending with an end of file segment.
		rnd := append(append([]byte{}, fileID...), 0x00, 0, 0, 0, 1)
		var heads, datas []byte
		pos := 0
		for pos < len(data) {
			s, p, err := parseSegmentHeader(data, pos, &lim)
			if err != nil {
				t.Fatal(err)
			}
			heads = append(heads, data[pos:p]...)
			datas = append(datas, data[p:p+int(s.dataLen)]...)
			pos = p + int(s.dataLen)
		}
		eof := seg(1000, segEndOfFile, 0, nil)
		rnd = append(append(append(rnd, heads...), eof...), datas...)
		for org, file := range map[string][]byte{"sequential": seq, "random": rnd} {
			got, err := DecodeFile(file, 1, nil)
			if err != nil {
				t.Fatalf("%s %s: %v", name, org, err)
			}
			if got.Width != want.Width || got.Height != want.Height || !bytes.Equal(got.Data, want.Data) {
				t.Errorf("%s %s: page differs from the embedded decode", name, org)
			}
		}
	}
}

// Every limit refuses a crafted stream with ErrLimit before the work it
// guards, without allocating in proportion to what the header declares.
func TestLimits(t *testing.T) {
	big := func() []byte { // text region declaring a huge area with no data
		var b []byte
		b = append(b, seg(0, segPageInfo, 1, pageInfo(65535, 65535, 0, 0))...)
		return b
	}
	genericBody := append(regionBytes(40000, 40000, 0, 0, 0), 0)
	genericBody = append(genericBody, 3, 0xFF, 0xFD, 0xFF, 2, 0xFE, 0xFE, 0xFE)
	symdict := func(numNew uint32) []byte {
		b := []byte{0, 0} // flags
		b = append(b, 3, 0xFF, 0xFD, 0xFF, 2, 0xFE, 0xFE, 0xFE)
		b = append(b, u32(numNew)...)
		b = append(b, u32(numNew)...)
		return b
	}
	cases := map[string][]byte{
		"page too large":         big(),
		"region too many pixels": append(seg(0, segPageInfo, 1, pageInfo(100, 100, 0, 0)), seg(1, segImmGen, 1, genericBody)...),
		"symbols":                append(seg(0, segPageInfo, 1, pageInfo(100, 100, 0, 0)), seg(1, segSymbolDict, 1, symdict(1<<30))...),
		"segment count":          bytes.Repeat(seg(1, segExtension, 1, nil), 200000),
	}
	for name, stream := range cases {
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		_, err := Decode(stream, nil, nil)
		runtime.ReadMemStats(&m1)
		if !errors.Is(err, ErrLimit) {
			t.Errorf("%s: want ErrLimit, got %v", name, err)
		}
		if d := m1.TotalAlloc - m0.TotalAlloc; d > 32<<20 {
			t.Errorf("%s: allocated %d bytes before refusing", name, d)
		}
	}
}

// A refinement/aggregate symbol may not name more instances than the stream
// can hold, and decoding must stop at the instance budget.
func TestInstanceBudget(t *testing.T) {
	data, globals := readStream(t, "jbig2-text-many-symbols")
	lim := Limits{MaxInstances: 3}
	if _, err := Decode(data, globals, &lim); !errors.Is(err, ErrLimit) {
		t.Fatalf("want ErrLimit, got %v", err)
	}
}

// A truncated stream is an error or a shorter page, never a panic; cutting
// inside a segment is always an error.
func TestTruncated(t *testing.T) {
	data, globals := readStream(t, "jbig2-huffman-dictionary-and-text-region")
	lim := DefaultLimits()
	bounds := map[int]bool{0: true}
	for pos := 0; pos < len(data); {
		_, p, err := parseSegmentHeader(data, pos, &lim)
		if err != nil {
			t.Fatal(err)
		}
		pos = p + int(be32(data[p-4:]))
		bounds[pos] = true
	}
	for n := 0; n < len(data); n++ {
		_, err := Decode(data[:n], globals, nil)
		if err == nil && !bounds[n] {
			t.Fatalf("truncation inside a segment at %d decoded without error", n)
		}
	}
}

func TestPageSize(t *testing.T) {
	data, globals := readStream(t, "jbig2-generic-region")
	w, h, err := PageSize(data, globals, nil)
	if err != nil || w != 24 || h != 16 {
		t.Fatalf("PageSize = %d, %d, %v", w, h, err)
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join("testdata", "streams", "*.jb2e"))
	for i, name := range files {
		if i%4 != 0 {
			continue
		}
		d, _ := os.ReadFile(name)
		g, _ := os.ReadFile(name[:len(name)-4] + "jb2g")
		f.Add(d, g)
	}
	small := Limits{MaxPagePixels: 1 << 22, MaxDimension: 4096, MaxDecodedPixels: 1 << 24, MaxRetainedBytes: 1 << 24,
		MaxInstances: 1 << 16, MaxSymbols: 1 << 14, MaxHalftoneCells: 1 << 16}
	f.Fuzz(func(t *testing.T, data, globals []byte) {
		p1, err1 := Decode(data, globals, &small)
		p2, err2 := Decode(data, globals, &small)
		if (err1 == nil) != (err2 == nil) || (err1 == nil && !bytes.Equal(p1.Data, p2.Data)) {
			t.Fatal("decoding is not deterministic")
		}
		DecodeFile(append(append([]byte{}, fileID...), 1, 0, 0, 0, 1), 1, &small)
		DecodeFile(append(append(append([]byte{}, fileID...), 1, 0, 0, 0, 1), data...), 1, &small)
	})
}

// T.88 7.4.6.2: bits 5 to 7 of the generic region flags are reserved; a region
// that sets one is refused as unsupported, as is bit 4, the extended template.
func TestGenericReservedFlagBits(t *testing.T) {
	data, globals := readStream(t, "jbig2-generic-region")
	if _, err := Decode(data, globals, nil); err != nil {
		t.Fatal(err)
	}
	lim := DefaultLimits()
	flagAt := -1
	for pos := 0; pos < len(data); {
		s, p, err := parseSegmentHeader(data, pos, &lim)
		if err != nil {
			t.Fatal(err)
		}
		if s.typ == 36 || s.typ == 38 || s.typ == 39 {
			flagAt = p + 17
			break
		}
		pos = p + int(be32(data[p-4:]))
	}
	if flagAt < 0 {
		t.Fatal("no generic region in the sample")
	}
	for bit, want := range map[uint]error{4: ErrUnsupported, 5: ErrUnsupported, 6: ErrUnsupported, 7: ErrUnsupported} {
		bad := append([]byte(nil), data...)
		bad[flagAt] |= 1 << bit
		if _, err := Decode(bad, globals, nil); !errors.Is(err, want) {
			t.Errorf("flag bit %d: got %v, want %v", bit, err, want)
		}
	}
}
