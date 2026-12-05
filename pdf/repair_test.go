package pdf

import (
	"bytes"
	"strings"
	"testing"
)

// damagedLength builds a file whose first object has a /Length that is not a
// number and whose cross-reference table is unusable, so the reader falls back
// to scanning the file for objects. Such a scan must end in an error or an
// empty document, never a panic.
func damagedLength() []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	b.WriteString("F 0 obj\n<<  /Length 6\x05\x05\x05>\nstream\n")
	b.WriteString("q 0 0 8 16 re W* n 0 1 0 rg 0 0 0E 16 re f Q 0 0 0 1 k 4 4 8 8 re f\nendstre00 endobj\n")
	b.WriteString("2 0 obj\n<< /Type /Page /Parent 3 0 R /Me1 >>\nendobj\n")
	b.WriteString("4 0 obj\n<< /Type 1 0 R /Resources <<  >>  >>\nendobj\n")
	b.WriteString("3 0 oQj\n<< /Type /Pages /Kids [2 0 R ] /Count 1 >>\nendobj\n")
	b.WriteString("4 0 obj\n<< /Type /Catalog /Pages 3 0 R >>\nendobj\n")
	b.WriteString("xref\n0 5\n00000000am\n65535 f \n0000000009 00000 n \n0000000127 00000 n \n0000000231 00000 n \n0000000289 00000 n \n")
	b.WriteString("trailer\n<< /Size 5 /Root 4 0 R >>\nstartxref\n338\nG%EOF\n")
	return []byte(b.String())
}

func TestRepairScanSurvivesDamagedLength(t *testing.T) {
	cases := map[string][]byte{
		"damaged":  damagedLength(),
		"no-xref":  []byte("%PDF-1.7\n1 0 obj\n<< /Length x >>\nstream\nabc\nendstream\nendobj\ntrailer\n<< /Root 1 0 R >>\n"),
		"only-obj": []byte("%PDF-1.4\n1 0 obj\n<< /Length 1 0 R >>\nstream\n"),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			// A panic fails the test; an error or a document without pages is fine.
			if doc, err := Open(data, fuzzOptions()...); err == nil && doc != nil {
				_ = doc.NumPages()
			}
			if img, err := Render(bytes.NewReader(data), fuzzOptions()...); err == nil && img == nil {
				t.Fatal("nil image without an error")
			}
		})
	}
}
