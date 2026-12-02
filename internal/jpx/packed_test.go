package jpx

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// tilePartSpan locates one tile-part in a codestream: header (SOT through the
// last marker before SOD) and body (after SOD).
type tilePartSpan struct {
	tile           int
	start          int // SOT
	hdrEnd         int // SOD
	bodyStart, end int
}

func jpxTileParts(t *testing.T, b []byte) (mainEnd int, parts []tilePartSpan) {
	pos := 2
	for pos+4 <= len(b) && !(b[pos] == 0xFF && b[pos+1] == 0x90) {
		pos += 2 + int(binary.BigEndian.Uint16(b[pos+2:]))
	}
	mainEnd = pos
	for pos+12 <= len(b) && b[pos] == 0xFF && b[pos+1] == 0x90 {
		psot := int(binary.BigEndian.Uint32(b[pos+6:]))
		if psot == 0 {
			psot = len(b) - 2 - pos
		}
		p := tilePartSpan{tile: int(binary.BigEndian.Uint16(b[pos+4:])), start: pos, end: pos + psot}
		q := pos + 12
		for !(b[q] == 0xFF && b[q+1] == 0x93) {
			q += 2 + int(binary.BigEndian.Uint16(b[q+2:]))
		}
		p.hdrEnd, p.bodyStart = q, q+2
		parts = append(parts, p)
		pos += psot
	}
	return
}

// packStream rewrites a stream whose tiles each have one tile-part so that the
// packet headers live in PPT segments (usePPM false) or PPM segments of the
// main header (usePPM true), leaving only packet bodies (and SOP markers) in
// the tile data.
func packStream(t *testing.T, b []byte, usePPM bool) []byte {
	_, cs, err := openStream(b, DefaultLimits(), false)
	if err != nil {
		t.Fatal(err)
	}
	mainEnd, parts := jpxTileParts(t, b)
	seen := map[int]bool{}
	var out, ppm []byte
	out = append(out, b[:mainEnd]...)
	var tail []byte
	for _, p := range parts {
		if seen[p.tile] {
			t.Skip("stream has several tile-parts per tile")
		}
		seen[p.tile] = true
		td, err := cs.newTileDecoder(p.tile, cs.tiles[p.tile], 0, true)
		if err != nil {
			t.Fatal(err)
		}
		var hdrs, body []byte
		data := b[p.bodyStart:p.end]
		last := 0
		td.packetSpan = func(hs, he int) {
			body = append(body, data[last:hs]...) // a SOP marker, if any, stays with the body
			hdrs = append(hdrs, data[hs:he]...)
			last = he
		}
		if err := td.readPackets(); err != nil {
			t.Fatal(err)
		}
		// readPackets copies the body bytes after each header; rebuild them from
		// the span gaps: everything between a header end and the next header
		// start (SOP included) is body.
		body = append(body, data[last:]...)
		th := append([]byte{}, b[p.start:p.hdrEnd]...)
		var seg []byte
		if usePPM {
			ppm = binary.BigEndian.AppendUint32(ppm, uint32(len(hdrs)))
			ppm = append(ppm, hdrs...)
		} else {
			for z, rest := 0, hdrs; len(rest) > 0; z++ {
				n := min(len(rest), 30000)
				seg = append(seg, 0xFF, 0x61)
				seg = binary.BigEndian.AppendUint16(seg, uint16(3+n))
				seg = append(seg, byte(z))
				seg = append(seg, rest[:n]...)
				rest = rest[n:]
			}
		}
		th = append(th, seg...)
		th = append(th, 0xFF, 0x93)
		th = append(th, body...)
		binary.BigEndian.PutUint32(th[6:], uint32(len(th)))
		tail = append(tail, th...)
	}
	if usePPM {
		for z, rest := 0, ppm; len(rest) > 0; z++ {
			n := min(len(rest), 30000)
			out = append(out, 0xFF, 0x60)
			out = binary.BigEndian.AppendUint16(out, uint16(3+n))
			out = append(out, byte(z))
			out = append(out, rest[:n]...)
			rest = rest[n:]
		}
	}
	out = append(out, tail...)
	return append(out, 0xFF, 0xD9)
}

// Packed packet headers (PPM in the main header, PPT in tile-part headers)
// decode to the same pixels as headers kept in the tile data.
func TestPackedPacketHeaders(t *testing.T) {
	for _, name := range []string{"layers", "sop-eph-layers", "tiles-32", "precincts", "prog-rpcl-tiles", "style-63-rgb-tiles", "eph", "sop"} {
		data, err := os.ReadFile(filepath.Join("testdata", "gen", name+".j2k"))
		if err != nil {
			t.Fatal(err)
		}
		want, err := Decode(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, ppm := range []bool{false, true} {
			k := "ppt"
			if ppm {
				k = "ppm"
			}
			t.Run(name+"-"+k, func(t *testing.T) {
				packed := packStream(t, data, ppm)
				if dir := os.Getenv("JPX_WRITE_PACKED"); dir != "" {
					os.WriteFile(filepath.Join(dir, name+"-"+k+".j2k"), packed, 0o644)
				}
				got, err := Decode(packed, &Options{Strict: true})
				if err != nil {
					t.Fatal(err)
				}
				for c := range want.Channels {
					if !equalU16(got.Channels[c].Pix, want.Channels[c].Pix) {
						t.Fatalf("channel %d differs", c)
					}
				}
			})
		}
	}
}
