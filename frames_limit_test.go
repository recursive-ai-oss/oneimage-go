package oneimage_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"runtime"
	"testing"

	"recursiveai.org/go/oneimage"
)

// manySameGIF has n one-pixel frames on a side x side canvas.
func manySameGIF(side, n int) []byte {
	le := binary.LittleEndian
	out := []byte("GIF89a")
	out = le.AppendUint16(le.AppendUint16(out, uint16(side)), uint16(side))
	out = append(out, 0x80, 0, 0, 0, 0, 0, 255, 255, 255)
	for range n {
		out = append(out, ',', 0, 0, 0, 0, 1, 0, 1, 0, 0, 2, 2, 0x44, 0x01, 0)
	}
	return append(out, ';')
}

func testPNGChunk(out []byte, kind string, body []byte) []byte {
	out = binary.BigEndian.AppendUint32(out, uint32(len(body)))
	start := len(out)
	out = append(append(out, kind...), body...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[start:]))
}

func testZeros(n int) []byte {
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	block := make([]byte, 1<<16)
	for ; n > 0; n -= len(block) {
		z.Write(block[:min(n, len(block))])
	}
	z.Close()
	return b.Bytes()
}

// manySamePNG is a gray side x side picture, or RGBA with alpha; with frames
// above 1 it is an animation whose later frames are one pixel.
func manySamePNG(side, frames int, rgba bool) []byte {
	be := binary.BigEndian
	ihdr := be.AppendUint32(be.AppendUint32(nil, uint32(side)), uint32(side))
	colour, bpp := byte(0), 1
	if rgba {
		colour, bpp = 6, 4
	}
	out := testPNGChunk([]byte("\x89PNG\r\n\x1a\n"), "IHDR", append(ihdr, 8, colour, 0, 0, 0))
	seq := 0
	fctl := func(s int) {
		b := be.AppendUint32(be.AppendUint32(be.AppendUint32(nil, uint32(seq)), uint32(s)), uint32(s))
		out = testPNGChunk(out, "fcTL", append(b, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 10, 0, 0))
		seq++
	}
	if frames > 1 {
		out = testPNGChunk(out, "acTL", be.AppendUint32(be.AppendUint32(nil, uint32(frames)), 0))
		fctl(side)
	}
	out = testPNGChunk(out, "IDAT", testZeros(side*(1+side*bpp)))
	for range frames - 1 {
		fctl(1)
		out = testPNGChunk(out, "fdAT", append(be.AppendUint32(nil, uint32(seq)), testZeros(1+bpp)...))
		seq++
	}
	return testPNGChunk(out, "IEND", nil)
}

// manySameWebP has n one-pixel lossless frames on a side x side canvas.
func manySameWebP(side, n int) []byte {
	le := binary.LittleEndian
	chunk := func(out []byte, kind string, body []byte) []byte {
		out = le.AppendUint32(append(out, kind...), uint32(len(body)))
		out = append(out, body...)
		return append(out, make([]byte, len(body)&1)...)
	}
	u24 := func(b []byte, v int) []byte { return append(b, byte(v), byte(v>>8), byte(v>>16)) }
	// A 1x1 VP8L stream: no transforms, five simple codes of one symbol.
	vp8l := []byte{0x2f, 0, 0, 0, 0, 0x88, 0x88, 0x08}
	frame := u24(u24(u24(u24(u24(nil, 0), 0), 0), 0), 10)
	frame = chunk(append(frame, 0), "VP8L", vp8l)
	body := chunk([]byte("WEBP"), "VP8X", u24(u24([]byte{2, 0, 0, 0}, side-1), side-1))
	body = chunk(body, "ANIM", make([]byte, 6))
	for range n {
		body = chunk(body, "ANMF", frame)
	}
	return append(le.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
}

// manySameTIFF has n 16-bit gray side x side pages that all use one deflate strip.
func manySameTIFF(side, n int) []byte {
	le := binary.LittleEndian
	strip := testZeros(side * side * 2)
	out := append([]byte("II*\x00\x00\x00\x00\x00"), strip...)
	out = append(out, make([]byte, len(out)&1)...)
	le.PutUint32(out[4:], uint32(len(out)))
	tags := [][2]int{{256, side}, {257, side}, {258, 16}, {259, 8}, {262, 1}, {273, 8}, {277, 1}, {278, side}, {279, len(strip)}}
	for i := range n {
		out = le.AppendUint16(out, uint16(len(tags)))
		for _, t := range tags {
			out = le.AppendUint16(le.AppendUint16(out, uint16(t[0])), 4)
			out = le.AppendUint32(le.AppendUint32(out, 1), uint32(t[1]))
		}
		next := 0
		if i+1 < n {
			next = len(out) + 4
		}
		out = le.AppendUint32(out, uint32(next))
	}
	return out
}

// manySameICO has n directory entries that all point at one PNG.
func manySameICO(png []byte, n int) []byte {
	le := binary.LittleEndian
	out := le.AppendUint16([]byte{0, 0, 1, 0}, uint16(n))
	for range n {
		out = append(out, 0, 0, 0, 0, 1, 0, 32, 0)
		out = le.AppendUint32(le.AppendUint32(out, uint32(len(png))), uint32(6+16*n))
	}
	return append(out, png...)
}

// A file of a few kilobytes can declare gigabytes of frames. It is refused
// before they are made, and its first frame still reads.
func TestFramesTogetherAreBounded(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		// spent bounds the bytes allocated before the refusal.
		spent uint64
	}{
		{"gif", manySameGIF(8000, 6), 1 << 20},
		{"apng", manySamePNG(8000, 6, true), 16 << 20},
		{"webp", manySameWebP(8000, 6), 1 << 20},
		{"tiff", manySameTIFF(8000, 12), 1 << 20},
		{"ico", manySameICO(manySamePNG(4000, 1, true), 1000), 4 << 20},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := oneimage.DecodeBytes(c.data)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, oneimage.ErrLimit) {
			t.Errorf("%s of %d bytes: got %v, want a limit error", c.name, len(c.data), err)
		}
		if n := after.TotalAlloc - before.TotalAlloc; n > c.spent {
			t.Errorf("%s: %d bytes allocated, want at most %d", c.name, n, c.spent)
		}
		runtime.GC()
		// The icon declares more than MaxTotalPixels, which a limit on the
		// frames read does not change.
		im, err := oneimage.DecodeBytes(c.data, oneimage.WithFrameLimit(1))
		if c.name == "ico" {
			if !errors.Is(err, oneimage.ErrLimit) {
				t.Errorf("%s, first frame: got %v, want a limit error", c.name, err)
			}
		} else if err != nil || len(im.Frames) != 1 {
			t.Errorf("%s, first frame: %v", c.name, err)
		}
	}
}

// Every entry of an icon counts at its picture's size, however the entries
// share their data: 1,000 entries of 1036x1036 are within 2^30 pixels and of
// 1037x1037 are not.
func TestIconEntriesCountAgainstTotalPixels(t *testing.T) {
	for _, c := range []struct {
		side int
		ok   bool
	}{{1036, true}, {1037, false}} {
		data := manySameICO(manySamePNG(c.side, 1, true), 1000)
		im, err := oneimage.DecodeBytes(data, oneimage.WithFrameLimit(1))
		var le *oneimage.LimitError
		if c.ok && (err != nil || len(im.Frames) != 1) {
			t.Errorf("1000 entries of %d: %v", c.side, err)
		} else if !c.ok && (!errors.As(err, &le) || le.Limit != "total pixels") {
			t.Errorf("1000 entries of %d: got %v, want the total pixels limit", c.side, err)
		}
	}
}
