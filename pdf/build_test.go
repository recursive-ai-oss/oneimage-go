package pdf

import (
	"bytes"
	"fmt"
)

// docBuilder writes small PDF files for the tests: pages with a content
// stream, resources and further objects, a classic cross-reference table.
type docBuilder struct {
	objs  [][]byte // object bodies, object number = index + 1
	pages []int    // object numbers of the pages
}

// add appends an object body and returns its number.
func (b *docBuilder) add(body string) int {
	b.objs = append(b.objs, []byte(body))
	return len(b.objs)
}

// stream appends a stream object with the dictionary entries dict.
func (b *docBuilder) stream(dict string, data []byte) int {
	body := fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
	return b.add(body)
}

// page appends a page; res is the resource dictionary body and extra further
// page dictionary entries.
func (b *docBuilder) page(media, content, res, extra string) {
	c := b.stream("", []byte(content))
	// The parent is object 1000, patched in bytes().
	p := b.add(fmt.Sprintf("<< /Type /Page /Parent 99999 0 R /MediaBox %s /Contents %d 0 R /Resources << %s >> %s >>", media, c, res, extra))
	b.pages = append(b.pages, p)
}

func (b *docBuilder) bytes() []byte {
	kids := ""
	for _, p := range b.pages {
		kids += fmt.Sprintf("%d 0 R ", p)
	}
	parent := b.add(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, len(b.pages)))
	root := b.add(fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", parent))
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offs := make([]int, len(b.objs))
	for i, o := range b.objs {
		offs[i] = out.Len()
		o = bytes.ReplaceAll(o, []byte("99999 0 R"), []byte(fmt.Sprintf("%d 0 R", parent)))
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(b.objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(b.objs)+1, root, x)
	return out.Bytes()
}

// onePage is a document of one page.
func onePage(media, content, res string) []byte {
	var b docBuilder
	b.page(media, content, res, "")
	return b.bytes()
}
