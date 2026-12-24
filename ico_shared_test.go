package oneimage_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"runtime"
	"testing"

	"recursiveai.org/go/oneimage"
)

// Entries that name one PNG with a large colour profile cost that PNG once.
func TestICOSharedEntries(t *testing.T) {
	var buf bytes.Buffer
	if err := oneimage.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 16, 16)), "png", nil); err != nil {
		t.Fatal(err)
	}
	plain := buf.Bytes()
	var profile bytes.Buffer
	profile.WriteString("p\x00\x00")
	profile.Write(zlibBytes(make([]byte, 8<<20)))
	chunk := binary.BigEndian.AppendUint32(nil, uint32(profile.Len()))
	body := append([]byte("iCCP"), profile.Bytes()...)
	chunk = binary.BigEndian.AppendUint32(append(chunk, body...), crc32.ChecksumIEEE(body))
	png := append(append(append([]byte(nil), plain[:33]...), chunk...), plain[33:]...)

	const n = 64
	ico := binary.LittleEndian.AppendUint16([]byte{0, 0, 1, 0}, n)
	for range n {
		ico = append(ico, 16, 16, 0, 0, 1, 0, 32, 0)
		ico = binary.LittleEndian.AppendUint32(ico, uint32(len(png)))
		ico = binary.LittleEndian.AppendUint32(ico, 6+16*n)
	}
	ico = append(ico, png...)

	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	img, err := oneimage.DecodeBytes(ico)
	runtime.ReadMemStats(&b)
	if err != nil {
		t.Fatal(err)
	}
	if len(img.Frames) != n || img.Frames[0].Image == img.Frames[1].Image {
		t.Fatalf("%d frames, or two frames share pixels", len(img.Frames))
	}
	if got := b.TotalAlloc - a.TotalAlloc; got > 4<<20 {
		t.Errorf("allocated %d bytes", got)
	}
}

func zlibBytes(p []byte) []byte {
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	_, _ = z.Write(p)
	_ = z.Close()
	return b.Bytes()
}
