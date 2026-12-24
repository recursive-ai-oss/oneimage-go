package jpx

import (
	"encoding/binary"
	"errors"
	"testing"
)

// pocStream has tiles one sample wide, comps components of which only the
// first has a precinct, 65535 layers, 33 resolutions and poc progression order
// changes, all but the last over resolutions that have no precinct.
func pocStream(tiles, comps, poc int) []byte {
	seg := func(b []byte, marker int, body []byte) []byte {
		b = binary.BigEndian.AppendUint16(b, uint16(marker))
		b = binary.BigEndian.AppendUint16(b, uint16(len(body)+2))
		return append(b, body...)
	}
	siz := []byte{0, 0}
	for _, v := range []uint32{uint32(tiles) + 1, 1, 1, 0, 1, 1, 1, 0} {
		siz = binary.BigEndian.AppendUint32(siz, v)
	}
	siz = binary.BigEndian.AppendUint16(siz, uint16(comps))
	siz = append(siz, 7, 1, 1)
	for range comps - 1 {
		siz = append(siz, 7, 255, 255)
	}
	b := seg([]byte{0xFF, 0x4F}, 0xFF51, siz)
	b = seg(b, 0xFF52, []byte{0, 0, 0xFF, 0xFF, 0, 32, 4, 4, 0, 1})
	b = seg(b, 0xFF53, []byte{0, 0, 0, 4, 4, 0, 1})
	qcd := make([]byte, 98)
	for i := range qcd {
		qcd[i] = 0x40
	}
	b = seg(b, 0xFF5C, qcd)
	var changes []byte
	for i := range poc {
		first := byte(1)
		if i == poc-1 {
			first = 0
		}
		changes = append(changes, first, 0, 0xFF, 0xFF, 33, byte(comps), 0)
	}
	if poc > 0 {
		b = seg(b, 0xFF5F, changes)
	}
	for t := range tiles {
		b = seg(b, 0xFF90, []byte{byte(t >> 8), byte(t), 0, 0, 0, 15, 0, 1})
		b = append(b, 0xFF, 0x93, 0)
	}
	return append(b, 0xFF, 0xD9)
}

// The work of progression order changes follows the precincts there are and
// the layers not yet read, not the layers, resolutions and components declared
// times the number of changes.
func TestWorkProgressionChanges(t *testing.T) {
	for _, c := range []struct{ tiles, poc int }{{1, 1}, {1, 1000}, {5, 1000}} {
		cs, _, err := decodeWork(t, pocStream(c.tiles, 255, c.poc))
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		// 65535 layers of one precinct in each tile, and a turn per change.
		if most := int64(c.tiles) * (2*65535 + int64(c.poc)); cs.steps > most {
			t.Errorf("%+v: %d turns of the progression loops, want at most %d", c, cs.steps, most)
		}
	}
}

// Thousands of tiles of components without a sample are refused before they
// are all set up.
func TestWorkEmptyResolutionsOverTiles(t *testing.T) {
	data := pocStream(1000, 255, 0)
	cs, _, err := decodeWork(t, data)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v, want ErrLimit", err)
	}
	if cs.structLeft < 0 || cs.structLeft > 1<<14 {
		t.Errorf("%d structures left of the allowance", cs.structLeft)
	}
}
