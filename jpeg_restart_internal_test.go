package oneimage

import "testing"

func TestJPEGRestartBounds(t *testing.T) {
	// Three intervals: stuffed FF 00 stays inside one, RST0 and RST1 split
	// them, EOI ends the last.
	data := []byte{1, 2, 0xFF, 0, 3, 0xFF, 0xD0, 4, 5, 0xFF, 0xD1, 6, 0xFF, 0xD9}
	st, en, ok := jpegRestartBounds(data, 0, 3)
	if !ok || len(st) != 3 || st[0] != 0 || en[0] != 5 || st[1] != 7 || en[1] != 9 || st[2] != 11 || en[2] != 12 {
		t.Fatalf("bounds = %v %v %v", st, en, ok)
	}
	if _, _, ok := jpegRestartBounds(data, 0, 4); ok {
		t.Fatal("four intervals found in data that holds three")
	}
	bad := []byte{1, 0xFF, 0xD1, 2, 0xFF, 0xD9}
	if _, _, ok := jpegRestartBounds(bad, 0, 2); ok {
		t.Fatal("RST1 accepted where RST0 is due")
	}
}
