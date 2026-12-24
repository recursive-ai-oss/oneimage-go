package oneimage_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"recursiveai.org/go/oneimage"
)

// sharedStripsTIFF is a 16 x n gray image of n one-row strips that all name
// the same size bytes of PackBits no-ops.
func sharedStripsTIFF(n, size int) []byte {
	le := binary.LittleEndian
	data := []byte{'I', 'I', 42, 0, 0, 0, 0, 0}
	off := len(data)
	for range size {
		data = append(data, 0x80)
	}
	data = append(data, 0xf1, 0)
	count := len(data) - off
	offs := len(data)
	for range n {
		data = le.AppendUint32(data, uint32(off))
	}
	cnts := len(data)
	for range n {
		data = le.AppendUint32(data, uint32(count))
	}
	le.PutUint32(data[4:], uint32(len(data)))
	data = le.AppendUint16(data, 8)
	for _, e := range [][3]int{{256, 1, 16}, {257, 1, n}, {258, 1, 8}, {259, 1, 32773}, {262, 1, 1}, {273, n, offs}, {278, 1, 1}, {279, n, cnts}} {
		data = le.AppendUint16(data, uint16(e[0]))
		data = le.AppendUint16(data, 4)
		data = le.AppendUint32(data, uint32(e[1]))
		data = le.AppendUint32(data, uint32(e[2]))
	}
	return le.AppendUint32(data, 0)
}

// Strips that name the same bytes are read each time, so their sum is bounded.
func TestTIFFSharedStripBytes(t *testing.T) {
	data := sharedStripsTIFF(2000, 100_000)
	_, err := oneimage.DecodeBytes(data)
	var le *oneimage.LimitError
	if !errors.As(err, &le) || le.Limit != "strip bytes" {
		t.Fatalf("error %v", err)
	}
	if _, err := oneimage.DecodeBytes(data, oneimage.WithLimits(oneimage.Limits{MaxExpansionRatio: -1})); err != nil {
		t.Errorf("with the limit off: %v", err)
	}
	if _, err := oneimage.DecodeBytes(sharedStripsTIFF(2000, 100)); err != nil {
		t.Errorf("small shared strips: %v", err)
	}
}

// Directories that lie over each other declare far more entries than the file
// holds.
func TestTIFFOverlappingDirectories(t *testing.T) {
	const pages, count = 100, 60000
	le := binary.LittleEndian
	base := 8
	data := make([]byte, base+2+12*(count+pages+2)+4)
	copy(data, "II*\x00")
	le.PutUint32(data[4:], uint32(base))
	for i := range pages {
		at := base + 12*i
		le.PutUint16(data[at:], count)
		if i+1 < pages {
			le.PutUint32(data[at+2+12*count:], uint32(at+12))
		}
	}
	_, err := oneimage.DecodeBytes(data)
	var lim *oneimage.LimitError
	if !errors.As(err, &lim) || lim.Limit != "directory entries" {
		t.Fatalf("error %v", err)
	}
}
