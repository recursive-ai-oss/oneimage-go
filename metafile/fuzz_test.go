package metafile

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// fuzzLimits keeps one iteration cheap: hostile files must stop at a limit,
// not run for long.
func fuzzLimits() Limits {
	l := DefaultLimits()
	l.MaxFileBytes = 1 << 20
	l.MaxBitmapPixels = 1 << 20
	l.MaxTotalBitmapPixels = 1 << 22
	l.MaxWork = 1 << 22
	return l
}

// fuzzOne parses and renders data: neither may panic or hang, and a second
// parse gives the same commands.
func fuzzOne(t *testing.T, data []byte) {
	doc, err := Parse(data, WithLimits(fuzzLimits()))
	if err != nil {
		return
	}
	doc2, err2 := Parse(data, WithLimits(fuzzLimits()))
	if err2 != nil || len(doc.Commands()) != len(doc2.Commands()) {
		t.Fatalf("second parse differs: %v, %d vs %d commands", err2, len(doc.Commands()), len(doc2.Commands()))
	}
	_, _ = doc.Render(WithRenderSize(32, 32))
}

// testEMFPlus wraps an EMF+ record stream in EMR_COMMENT records after the
// EMF+ header, enough to reach the EMF+ reader.
func testEMFPlus(records ...[]byte) []byte {
	le := binary.LittleEndian
	var body []byte
	// EmfPlusHeader: type 0x4001, flags 1 (dual), size 28, data size 12, version, flags, dpi.
	head := make([]byte, 28)
	le.PutUint16(head, 0x4001)
	le.PutUint16(head[2:], 1)
	le.PutUint32(head[4:], 28)
	le.PutUint32(head[8:], 16)
	le.PutUint32(head[12:], 0xDBC01002)
	le.PutUint32(head[16:], 1)
	le.PutUint32(head[20:], 96)
	le.PutUint32(head[24:], 96)
	body = append(body, head...)
	for _, r := range records {
		body = append(body, r...)
	}
	c := make([]byte, 16+len(body))
	le.PutUint32(c, 70) // EMR_COMMENT
	le.PutUint32(c[4:], uint32(len(c)))
	le.PutUint32(c[8:], uint32(4+len(body)))
	le.PutUint32(c[12:], 0x2B464D45) // "EMF+"
	copy(c[16:], body)
	for len(c)%4 != 0 {
		c = append(c, 0)
	}
	le.PutUint32(c[4:], uint32(len(c)))
	return testEMF(64, 64, c)
}

// plusFillRect is an EmfPlusFillRects record with a solid ARGB colour.
func plusFillRect(argb uint32, x, y, w, h float32) []byte {
	le := binary.LittleEndian
	r := make([]byte, 12+4+4+16)
	le.PutUint16(r, 0x400A)
	le.PutUint16(r[2:], 0x8000) // S flag: solid colour in BrushId
	le.PutUint32(r[4:], uint32(len(r)))
	le.PutUint32(r[8:], uint32(len(r)-12))
	le.PutUint32(r[12:], argb)
	le.PutUint32(r[16:], 1)
	le.PutUint32(r[20:], 0)
	return r
}

func FuzzEMF(f *testing.F) {
	f.Add(testEMF(40, 30))
	f.Add(testEMF(1, 1))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzOne(t, data) })
}

func FuzzEMFPlus(f *testing.F) {
	f.Add(testEMFPlus())
	f.Add(testEMFPlus(plusFillRect(0xff00ff00, 0, 0, 8, 8)))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzOne(t, data) })
}

func FuzzWMF(f *testing.F) {
	f.Add(testWMFEmbedding(testEMF(40, 30), 64))
	f.Add(bytes.Repeat([]byte{0xd7, 0xcd, 0xc6, 0x9a}, 8))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzOne(t, data) })
}
