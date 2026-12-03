// Package pdfbench builds the pages the PDF rendering benchmarks draw and holds
// the benchmarks themselves (see bench_test.go).
//
// The pages are written here, byte for byte reproducible, so a run can be
// repeated with other tools: cmd/pdfcorpus writes them to a directory.
package pdfbench

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"strings"

	"recursiveai.org/go/oneimage"
)

// builder writes a PDF file object by object.
type builder struct{ objs [][]byte }

func (b *builder) reserve() int { b.objs = append(b.objs, nil); return len(b.objs) }

func (b *builder) set(n int, body string) { b.objs[n-1] = []byte(body) }

func (b *builder) add(body string) int { n := b.reserve(); b.set(n, body); return n }

// stream adds a stream object; flate compresses the data with zlib.
func (b *builder) stream(dict string, data []byte, flate bool) int {
	if flate {
		var z bytes.Buffer
		w, _ := zlib.NewWriterLevel(&z, 6)
		w.Write(data)
		w.Close()
		data = z.Bytes()
		dict += " /Filter /FlateDecode"
	}
	var o bytes.Buffer
	fmt.Fprintf(&o, "<< %s /Length %d >>\nstream\n", dict, len(data))
	o.Write(data)
	o.WriteString("\nendstream")
	return b.add(o.String())
}

// file writes the objects with a classic cross-reference table; object 1 is
// the catalog.
func (b *builder) file() []byte {
	var o bytes.Buffer
	o.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	off := make([]int, len(b.objs))
	for i, body := range b.objs {
		off[i] = o.Len()
		fmt.Fprintf(&o, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	x := o.Len()
	fmt.Fprintf(&o, "xref\n0 %d\n0000000000 65535 f \n", len(b.objs)+1)
	for _, p := range off {
		fmt.Fprintf(&o, "%010d 00000 n \n", p)
	}
	fmt.Fprintf(&o, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(b.objs)+1, x)
	return o.Bytes()
}

// onePage lays out catalog, page tree and one US Letter page with the given
// content stream and resources, and returns the builder for more objects.
func onePage(content string, resources func(b *builder) string) []byte {
	var b builder
	b.reserve() // 1: catalog
	b.reserve() // 2: pages
	res := resources(&b)
	c := b.stream("", []byte(content), true)
	page := b.add(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << %s >> /Contents %d 0 R >>", res, c))
	b.set(1, "<< /Type /Catalog /Pages 2 0 R >>")
	b.set(2, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", page))
	return b.file()
}

// lcg is a small deterministic generator, so the pages never depend on the
// Go version's math/rand.
type lcg uint64

func (l *lcg) next() float64 {
	*l = *l*6364136223846793005 + 1442695040888963407
	return float64(*l>>11) / (1 << 53)
}

// Vector is a page of vector art: 1500 filled and stroked Bézier shapes in
// solid colours, a third of them dashed, 300 line segments, and five axial
// gradients each inside a clip.
func Vector() []byte {
	r := lcg(1)
	var s strings.Builder
	for i := 0; i < 1500; i++ {
		x, y := 20+r.next()*540, 20+r.next()*740
		w, h := 8+r.next()*50, 8+r.next()*50
		fmt.Fprintf(&s, "%.2f %.2f %.2f rg %.2f %.2f %.2f RG %.2f w ", r.next(), r.next(), r.next(), r.next()*0.5, r.next()*0.5, r.next()*0.5, 0.3+r.next()*2)
		if i%3 == 0 {
			fmt.Fprintf(&s, "[%.1f %.1f] %.1f d ", 1+r.next()*4, 1+r.next()*3, r.next()*3)
		} else {
			s.WriteString("[] 0 d ")
		}
		fmt.Fprintf(&s, "%.2f %.2f m %.2f %.2f %.2f %.2f %.2f %.2f c %.2f %.2f %.2f %.2f %.2f %.2f c h ",
			x, y,
			x+w, y+h*0.2, x+w*1.1, y+h*0.9, x+w*0.5, y+h,
			x+w*0.1, y+h*1.1, x-w*0.1, y+h*0.3, x, y)
		if i%2 == 0 {
			s.WriteString("B\n")
		} else {
			s.WriteString("f\n")
		}
	}
	s.WriteString("[] 0 d 0.5 w 0 0 0 RG\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&s, "%.2f %.2f m %.2f %.2f l S\n", r.next()*612, r.next()*792, r.next()*612, r.next()*792)
	}
	for i := 0; i < 5; i++ {
		x, y := 30+float64(i)*110, 40+float64(i%2)*300
		fmt.Fprintf(&s, "q %.1f %.1f 100 260 re W n /Sh%d sh Q\n", x, y, i)
	}
	return onePage(s.String(), func(b *builder) string {
		var sh strings.Builder
		sh.WriteString("/Shading << ")
		for i := 0; i < 5; i++ {
			x, y := 30+float64(i)*110, 40+float64(i%2)*300
			f := b.add(fmt.Sprintf("<< /FunctionType 2 /Domain [0 1] /C0 [%.2f %.2f %.2f] /C1 [%.2f %.2f %.2f] /N 1 >>",
				r.next(), r.next(), r.next(), r.next(), r.next(), r.next()))
			fmt.Fprintf(&sh, "/Sh%d << /ShadingType 2 /ColorSpace /DeviceRGB /Coords [%.1f %.1f %.1f %.1f] /Function %d 0 R /Extend [true true] >> ",
				i, x, y, x+100, y+260, f)
		}
		sh.WriteString(">>")
		return sh.String()
	})
}

// sfnt reads the few tables a PDF font needs from a TrueType file.
type sfnt struct {
	data         []byte
	tab          map[string][]byte
	unitsPerEm   int
	bbox         [4]int
	ascent, desc int
	numHM        int
	cmap         map[rune]int
}

func readSfnt(data []byte) (*sfnt, error) {
	be := binary.BigEndian
	if len(data) < 12 {
		return nil, fmt.Errorf("font too short")
	}
	f := &sfnt{data: data, tab: map[string][]byte{}}
	n := int(be.Uint16(data[4:]))
	for i := 0; i < n; i++ {
		e := data[12+16*i:]
		off, ln := int(be.Uint32(e[8:])), int(be.Uint32(e[12:]))
		f.tab[string(e[:4])] = data[off : off+ln]
	}
	head, hhea := f.tab["head"], f.tab["hhea"]
	if head == nil || hhea == nil || f.tab["hmtx"] == nil || f.tab["cmap"] == nil {
		return nil, fmt.Errorf("font lacks a table")
	}
	f.unitsPerEm = int(be.Uint16(head[18:]))
	for i := range f.bbox {
		f.bbox[i] = int(int16(be.Uint16(head[36+2*i:])))
	}
	f.ascent, f.desc = int(int16(be.Uint16(hhea[4:]))), int(int16(be.Uint16(hhea[6:])))
	f.numHM = int(be.Uint16(hhea[34:]))
	f.cmap = map[rune]int{}
	cm := f.tab["cmap"]
	for i := 0; i < int(be.Uint16(cm[2:])); i++ {
		pid, eid, off := be.Uint16(cm[4+8*i:]), be.Uint16(cm[6+8*i:]), int(be.Uint32(cm[8+8*i:]))
		if pid != 3 || eid != 1 || be.Uint16(cm[off:]) != 4 {
			continue
		}
		t := cm[off:]
		sc := int(be.Uint16(t[6:])) / 2
		end, start := t[14:], t[16+2*sc:]
		delta, ro := t[16+4*sc:], t[16+6*sc:]
		for s := 0; s < sc; s++ {
			e, st := int(be.Uint16(end[2*s:])), int(be.Uint16(start[2*s:]))
			for c := st; c <= e && c < 0xffff; c++ {
				var g int
				if r := int(be.Uint16(ro[2*s:])); r == 0 {
					g = (c + int(be.Uint16(delta[2*s:]))) & 0xffff
				} else {
					p := 16 + 6*sc + 2*s + r + 2*(c-st)
					if p+2 > len(t) {
						continue
					}
					if g = int(be.Uint16(t[p:])); g != 0 {
						g = (g + int(be.Uint16(delta[2*s:]))) & 0xffff
					}
				}
				if g != 0 {
					f.cmap[rune(c)] = g
				}
			}
		}
	}
	return f, nil
}

// width is the advance of rune c in 1000 units per em; 0 for a missing glyph.
func (f *sfnt) width(c rune) int {
	g, ok := f.cmap[c]
	if !ok {
		return 0
	}
	hm := f.tab["hmtx"]
	if g >= f.numHM {
		g = f.numHM - 1
	}
	if 4*g+2 > len(hm) {
		return 0
	}
	return int(math.Round(float64(binary.BigEndian.Uint16(hm[4*g:])) * 1000 / float64(f.unitsPerEm)))
}

const words = "the quick brown fox jumps over a lazy dog while seven bright images render across every page in pure Go " +
	"colour profiles pixels vectors glyphs outlines curves strokes dashes clips masks fonts layers frames tiles rows"

// Text is a page of text in a TrueType font the file embeds: a heading and
// 63 lines of body text, about 5,000 glyphs, set in 10 pt with the font's own
// advance widths. font is the font file (the library's Noto Sans test subset
// works).
func Text(font []byte) ([]byte, error) {
	f, err := readSfnt(font)
	if err != nil {
		return nil, err
	}
	ws := make([]string, 0, 95)
	for c := rune(32); c < 127; c++ {
		ws = append(ws, fmt.Sprint(f.width(c)))
	}
	all := strings.Fields(words)
	line := func(size float64, max float64, from int) (string, int) {
		var sb strings.Builder
		w := 0.0
		i := from
		for {
			word := all[i%len(all)]
			ww := 0
			for _, c := range word + " " {
				ww += f.width(c)
			}
			if w+float64(ww)*size/1000 > max && sb.Len() > 0 {
				return strings.TrimSpace(sb.String()), i
			}
			sb.WriteString(word + " ")
			w += float64(ww) * size / 1000
			i++
		}
	}
	var s strings.Builder
	s.WriteString("BT /F1 22 Tf 36 740 Td (Pages, glyphs and outlines) Tj ET\n")
	i := 0
	for l := 0; l < 63; l++ {
		var t string
		t, i = line(10, 540, i)
		fmt.Fprintf(&s, "BT /F1 10 Tf 36 %d Td (%s) Tj ET\n", 715-l*11, t)
	}
	return onePage(s.String(), func(b *builder) string {
		ff := b.stream(fmt.Sprintf("/Length1 %d", len(font)), font, true)
		fd := b.add(fmt.Sprintf("<< /Type /FontDescriptor /FontName /AAAAAA+NotoSans /Flags 32 /FontBBox [%d %d %d %d] /ItalicAngle 0 /Ascent %d /Descent %d /CapHeight 714 /StemV 80 /FontFile2 %d 0 R >>",
			f.bbox[0]*1000/f.unitsPerEm, f.bbox[1]*1000/f.unitsPerEm, f.bbox[2]*1000/f.unitsPerEm, f.bbox[3]*1000/f.unitsPerEm,
			f.ascent*1000/f.unitsPerEm, f.desc*1000/f.unitsPerEm, ff))
		fo := b.add(fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /AAAAAA+NotoSans /FirstChar 32 /LastChar 126 /Widths [%s] /Encoding /WinAnsiEncoding /FontDescriptor %d 0 R >>",
			strings.Join(ws, " "), fd))
		return fmt.Sprintf("/Font << /F1 %d 0 R >>", fo)
	}), nil
}

// Photo returns a w x h smooth-looking test photograph: layered sine fields,
// a few soft discs and fine noise, so a JPEG of it has realistic entropy.
func Photo(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := lcg(7)
	type disc struct{ x, y, rad, cr, cg, cb float64 }
	discs := make([]disc, 12)
	for i := range discs {
		discs[i] = disc{r.next() * float64(w), r.next() * float64(h), 80 + r.next()*300, r.next() * 255, r.next() * 255, r.next() * 255}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			cr := 128 + 90*math.Sin(6*fx+3*fy) + 30*math.Sin(40*fx*fy)
			cg := 128 + 90*math.Sin(5*fy-2*fx+1) + 30*math.Sin(23*fx+9*fy)
			cb := 128 + 90*math.Sin(4*fx+5*fy+2) + 30*math.Cos(31*fy-7*fx)
			for _, d := range discs {
				dx, dy := float64(x)-d.x, float64(y)-d.y
				if t := (dx*dx + dy*dy) / (d.rad * d.rad); t < 1 {
					a := (1 - t) * (1 - t) * 0.7
					cr, cg, cb = cr*(1-a)+d.cr*a, cg*(1-a)+d.cg*a, cb*(1-a)+d.cb*a
				}
			}
			n := (r.next() - 0.5) * 14
			o := img.PixOffset(x, y)
			img.Pix[o] = clamp8(cr + n)
			img.Pix[o+1] = clamp8(cg + n)
			img.Pix[o+2] = clamp8(cb + n)
			img.Pix[o+3] = 255
		}
	}
	return img
}

func clamp8(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v + 0.5)
}

// Image is a page showing a 3000 x 2000 JPEG (quality 85) scaled to
// 500 x 333 points, beside a caption, so the decoder and the reduction to
// 150 dpi dominate.
func Image() ([]byte, error) {
	var jpg bytes.Buffer
	if err := oneimage.EncodeJPEG(&jpg, Photo(3000, 2000), &oneimage.JPEGOptions{Quality: 85}); err != nil {
		return nil, err
	}
	return onePage("q 500 0 0 333.33 56 400 cm /Im Do Q q 250 0 0 166.67 56 200 cm /Im Do Q q 0.9 g 320 200 236 166 re f Q",
		func(b *builder) string {
			im := b.stream("/Type /XObject /Subtype /Image /Width 3000 /Height 2000 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode", jpg.Bytes(), false)
			return fmt.Sprintf("/XObject << /Im %d 0 R >>", im)
		}), nil
}
