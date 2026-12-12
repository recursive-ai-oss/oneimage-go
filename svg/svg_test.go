package svg

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/internal/geom"
)

// px returns the NRGBA of the pixel at (x, y).
func px(t testing.TB, pm *oneimage.Pixmap, x, y int) [4]uint8 {
	t.Helper()
	i := y*pm.Stride + x*4
	return [4]uint8{pm.Pix8[i], pm.Pix8[i+1], pm.Pix8[i+2], pm.Pix8[i+3]}
}

func renderOK(t testing.TB, doc string, w, h int, opts ...Option) *oneimage.Pixmap {
	t.Helper()
	pm, err := Render([]byte(doc), w, h, opts...)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return pm
}

const svgOpen = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="8" height="8">`

func TestXMLEntitiesAndDoctype(t *testing.T) {
	// The five predefined entities and numeric references are read.
	doc := svgOpen + `<rect width="8" height="8" fill="#0f0" id="a&amp;b&#x41;&#66;"/></svg>`
	d, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if d.ids["a&bAB"] == nil {
		t.Errorf("entity references in attribute values were not expanded")
	}
	// A document type declaration, and so any custom entity, is refused.
	bad := `<!DOCTYPE svg [<!ENTITY x "y">]>` + svgOpen + `<text>&x;</text></svg>`
	if _, err := Parse([]byte(bad)); err == nil {
		t.Errorf("a DOCTYPE was accepted")
	}
	// An undeclared entity is an error too, never a silent pass-through.
	if _, err := Parse([]byte(svgOpen + `<text>&nope;</text></svg>`)); err == nil {
		t.Errorf("an undeclared entity was accepted")
	}
}

func TestXMLEncodings(t *testing.T) {
	doc := svgOpen + `<rect width="8" height="8" fill="#00f"/></svg>`
	want := px(t, renderOK(t, doc, 8, 8), 4, 4)
	if want != [4]uint8{0, 0, 255, 255} {
		t.Fatalf("baseline pixel %v", want)
	}
	// UTF-16 with a byte order mark, both orders.
	u := utf16.Encode([]rune(doc))
	for _, le := range []bool{true, false} {
		var b bytes.Buffer
		if le {
			b.Write([]byte{0xFF, 0xFE})
		} else {
			b.Write([]byte{0xFE, 0xFF})
		}
		for _, c := range u {
			if le {
				b.Write([]byte{byte(c), byte(c >> 8)})
			} else {
				b.Write([]byte{byte(c >> 8), byte(c)})
			}
		}
		pm, err := Render(b.Bytes(), 8, 8)
		if err != nil {
			t.Fatalf("utf-16 (le=%v): %v", le, err)
		}
		if got := px(t, pm, 4, 4); got != want {
			t.Errorf("utf-16 (le=%v): pixel %v, want %v", le, got, want)
		}
	}
	// ISO-8859-1 declared in the XML declaration: byte 0xE9 is U+00E9.
	latin := append([]byte(`<?xml version="1.0" encoding="ISO-8859-1"?>`+svgOpen+`<g id="caf`), 0xE9)
	latin = append(latin, []byte(`"><rect width="8" height="8"/></g></svg>`)...)
	d, err := Parse(latin)
	if err != nil {
		t.Fatalf("latin-1: %v", err)
	}
	if d.ids["caf\u00e9"] == nil {
		t.Errorf("latin-1 byte was not decoded to its code point")
	}
}

func TestXMLLimits(t *testing.T) {
	deep := svgOpen + strings.Repeat("<g>", 300) + strings.Repeat("</g>", 300) + "</svg>"
	many := svgOpen + strings.Repeat("<g/>", 100) + "</svg>"
	attrs := svgOpen + `<g a="1" b="2" c="3" d="4" e="5" f="6"/></svg>`
	long := svgOpen + "<" + strings.Repeat("n", 300) + "/></svg>"
	for _, c := range []struct {
		name, doc string
		lim       Limits
	}{
		{"depth", deep, Limits{MaxDepth: 64}},
		{"elements", many, Limits{MaxElements: 50}},
		{"attributes", attrs, Limits{MaxAttributesPerElement: 5}},
		{"name length", long, Limits{MaxNameLength: 64}},
		{"document bytes", many, Limits{MaxDocumentBytes: 64}},
	} {
		_, err := Parse([]byte(c.doc), WithLimits(c.lim))
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if !errors.Is(err, oneimage.ErrLimit) {
			t.Errorf("%s: %v does not match ErrLimit", c.name, err)
		}
	}
}

func TestCSSCascade(t *testing.T) {
	// Specificity: id beats class beats type; !important beats everything;
	// the style attribute beats a style sheet rule; a presentation attribute
	// loses to any rule.
	doc := svgOpen + `<style>
rect { fill: #f00 }
.c { fill: #0f0 }
#i { fill: #00f }
#j { fill: #ff0 !important }
</style>
<rect id="r1" width="2" height="2" fill="#fff"/>
<rect id="r2" class="c" x="2" width="2" height="2" fill="#fff"/>
<rect id="i" class="c" x="4" width="2" height="2"/>
<rect id="j" x="6" width="2" height="2" style="fill:#fff"/>
<rect id="k" y="2" width="2" height="2" class="c" style="fill:#0ff"/>
</svg>`
	pm := renderOK(t, doc, 8, 8)
	for _, c := range []struct {
		x, y int
		want [4]uint8
	}{
		{1, 1, [4]uint8{255, 0, 0, 255}},
		{3, 1, [4]uint8{0, 255, 0, 255}},
		{5, 1, [4]uint8{0, 0, 255, 255}},
		{7, 1, [4]uint8{255, 255, 0, 255}},
		{1, 3, [4]uint8{0, 255, 255, 255}},
	} {
		if got := px(t, pm, c.x, c.y); got != c.want {
			t.Errorf("pixel (%d,%d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

func TestReferenceCycles(t *testing.T) {
	// A use that names its own ancestor, and two uses that name each other,
	// draw nothing and finish.
	doc := svgOpen + `<g id="g"><use xlink:href="#g"/></g>
<use id="u1" xlink:href="#u2"/><use id="u2" xlink:href="#u1"/>
<rect width="8" height="8" fill="#0f0"/></svg>`
	if got := px(t, renderOK(t, doc, 8, 8), 4, 4); got != [4]uint8{0, 255, 0, 255} {
		t.Errorf("pixel %v", got)
	}
	// A pattern whose tile paints with itself.
	doc = svgOpen + `<pattern id="p" width="4" height="4" patternUnits="userSpaceOnUse"><rect width="4" height="4" fill="url(#p) #f00"/></pattern>
<rect width="8" height="8" fill="url(#p)"/></svg>`
	if _, err := Render([]byte(doc), 8, 8); err != nil {
		t.Errorf("self-referencing pattern: %v", err)
	}
}

// A loop of masks is cut at the element that closes it, in document order;
// the other masks keep their links. Here m1 holds a half mask over m2, so a
// shape under m1 is a quarter visible and one under m2 is half visible.
func TestMaskLoopCutsOneLink(t *testing.T) {
	doc := svgOpen + `<mask id="m1"><rect width="8" height="8" fill="#808080" mask="url(#m2)"/></mask>
<mask id="m2"><rect width="8" height="8" fill="#808080" mask="url(#m1)"/></mask>
<rect width="4" height="8" fill="#0f0" mask="url(#m1)"/>
<rect x="4" width="4" height="8" fill="#00f" mask="url(#m2)"/></svg>`
	pm := renderOK(t, doc, 8, 8)
	if got := px(t, pm, 1, 4); got[3] < 61 || got[3] > 67 {
		t.Errorf("shape under the first mask: alpha %d, want about 64", got[3])
	}
	if got := px(t, pm, 6, 4); got[3] < 125 || got[3] > 131 {
		t.Errorf("shape under the second mask: alpha %d, want about 128", got[3])
	}
}

func TestMarkerDirectionsAtReversal(t *testing.T) {
	// Exactly opposite directions bisect at +90 degrees on lines and -180 on
	// curves, as the reference renders do.
	line := mvertex{in: [2]float64{1, 0}, out: [2]float64{-1, 0}, hasIn: true, hasOut: true}
	if a := line.angle(); math.Abs(a-math.Pi/2) > 1e-9 {
		t.Errorf("line reversal angle %v", a)
	}
	curve := mvertex{in: [2]float64{0, -1}, out: [2]float64{0, 1}, hasIn: true, hasOut: true, curved: true}
	if a := curve.angle(); math.Abs(math.Abs(a)-math.Pi) > 1e-9 {
		t.Errorf("curve reversal angle %v", a)
	}
}

// A half-turn arc is two curves, so it has one interior vertex even when
// rounding puts the sweep a hair over 180 degrees.
func TestMarkerVerticesOnHalfTurnArc(t *testing.T) {
	p, err := geom.ParseSVG("M 40 60 A 40 30 20 1 1 150 120")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(pathVertices(p)); n != 3 {
		t.Errorf("%d marker vertices, want 3", n)
	}
}

func TestMarkerClosingVertexFollowedBySubpath(t *testing.T) {
	// The close of a subpath that another one follows gets no mid marker.
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20">
<marker id="m" markerWidth="4" markerHeight="4" refX="2" refY="2" markerUnits="userSpaceOnUse"><rect width="4" height="4" fill="#00f"/></marker>
<path d="M 4 4 L 16 4 L 16 16 Z M 24 10 L 36 10" fill="none" marker-mid="url(#m)"/></svg>`
	pm := renderOK(t, doc, 40, 20)
	if got := px(t, pm, 16, 4); got[3] != 255 {
		t.Errorf("mid marker at the second vertex: %v", got)
	}
	if got := px(t, pm, 24, 10); got[3] != 255 {
		t.Errorf("mid marker at the next subpath's start: %v", got)
	}
	if got := px(t, pm, 4, 4); got[3] != 0 {
		t.Errorf("the closing vertex drew a marker: %v", got)
	}
}

// Rendering at a size and rendering a region of it agree, pixel for pixel.
func TestRegionEqualsWholeRender(t *testing.T) {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" width="100" height="100">
<defs><linearGradient id="g"><stop offset="0" stop-color="#f80"/><stop offset="1" stop-color="#08f"/></linearGradient>
<filter id="b"><feGaussianBlur stdDeviation="3"/></filter>
<clipPath id="c"><circle cx="50" cy="50" r="40"/></clipPath></defs>
<rect width="100" height="100" fill="url(#g)" clip-path="url(#c)"/>
<path d="M10 90 C 30 10 70 10 90 90" fill="none" stroke="#000" stroke-width="5" stroke-linejoin="round" stroke-dasharray="9 4"/>
<circle cx="30" cy="30" r="14" fill="#0a0" opacity=".6" filter="url(#b)"/></svg>`
	d, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{100, 100}, {37, 37}, {160, 160}} {
		w, h := size[0], size[1]
		whole, err := d.Render(w, h)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []image.Rectangle{image.Rect(0, 0, w/2, h/2), image.Rect(w/3, h/4, w-3, h-1), image.Rect(w-5, h-5, w, h)} {
			part, err := d.RenderRegion(w, h, r)
			if err != nil {
				t.Fatal(err)
			}
			for y := 0; y < r.Dy(); y++ {
				a := part.Pix8[y*part.Stride : y*part.Stride+4*r.Dx()]
				o := (r.Min.Y+y)*whole.Stride + 4*r.Min.X
				if !bytes.Equal(a, whole.Pix8[o:o+4*r.Dx()]) {
					t.Fatalf("size %dx%d region %v differs from the whole render in row %d", w, h, r, y)
				}
			}
		}
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	doc := svgOpen + `<filter id="f"><feTurbulence baseFrequency=".2" numOctaves="2" seed="3"/></filter><rect width="8" height="8" filter="url(#f)"/></svg>`
	a := renderOK(t, doc, 32, 32)
	b := renderOK(t, doc, 32, 32)
	if !bytes.Equal(a.Pix8, b.Pix8) {
		t.Errorf("two renders of the same document differ")
	}
}

func TestFilters(t *testing.T) {
	// feFlood fills the filter region; feOffset moves its input.
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16">
<filter id="f" x="0" y="0" width="1" height="1" filterUnits="objectBoundingBox"><feFlood flood-color="#f00"/></filter>
<rect x="4" y="4" width="8" height="8" filter="url(#f)"/></svg>`
	pm := renderOK(t, doc, 16, 16)
	if got := px(t, pm, 8, 8); got != [4]uint8{255, 0, 0, 255} {
		t.Errorf("flood %v", got)
	}
	if got := px(t, pm, 2, 2); got[3] != 0 {
		t.Errorf("outside the filter region %v", got)
	}
	doc = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16">
<filter id="f" x="0" y="0" width="2" height="1" filterUnits="objectBoundingBox"><feOffset dx="8"/></filter>
<rect x="0" y="0" width="8" height="16" fill="#00f" filter="url(#f)"/></svg>`
	pm = renderOK(t, doc, 16, 16)
	if got := px(t, pm, 12, 8); got != [4]uint8{0, 0, 255, 255} {
		t.Errorf("offset %v", got)
	}
	if got := px(t, pm, 3, 8); got[3] != 0 {
		t.Errorf("the source position is empty after the offset: %v", got)
	}
	// A blur conserves the total of the alpha it spreads.
	doc = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64">
<filter id="f" x="-1" y="-1" width="3" height="3"><feGaussianBlur stdDeviation="4"/></filter>
<rect x="24" y="24" width="16" height="16" fill="#000" filter="url(#f)"/></svg>`
	pm = renderOK(t, doc, 64, 64)
	sum := 0.0
	for i := 3; i < len(pm.Pix8); i += 4 {
		sum += float64(pm.Pix8[i]) / 255
	}
	if math.Abs(sum-256) > 4 {
		t.Errorf("blur changed the alpha total to %.1f, want 256", sum)
	}
	// color matrix saturate 0 gives gray.
	doc = `<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4">
<filter id="f" color-interpolation-filters="sRGB"><feColorMatrix type="saturate" values="0"/></filter>
<rect width="4" height="4" fill="#ff0000" filter="url(#f)"/></svg>`
	got := px(t, renderOK(t, doc, 4, 4), 2, 2)
	if got[0] != got[1] || got[1] != got[2] || got[3] != 255 {
		t.Errorf("saturate 0 left colour %v", got)
	}
}

func TestOutputSizeAndLimits(t *testing.T) {
	d, err := Parse([]byte(svgOpen + `<rect width="8" height="8"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Render(-1, 4); err == nil {
		t.Errorf("a negative size was accepted")
	}
	if _, err := d.Render(1<<20, 1<<20); !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("a huge output: %v, want a limit error", err)
	}
	w, h := d.PixelSize()
	if w != 8 || h != 8 {
		t.Errorf("natural size %dx%d", w, h)
	}
}

// Millions of path points must stay cheap: the stroke outline of a long
// zigzag is rasterised without a copy per growth step.
func TestHugePolylineStaysBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates a few hundred megabytes")
	}
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><polygon stroke="black" points="`)
	for range 200000 {
		b.WriteString("1,1 2,2 ")
	}
	b.WriteString(`"/></svg>`)
	pm, err := Render([]byte(b.String()), 100, 100)
	if err != nil {
		var le *oneimage.LimitError
		if !errors.As(err, &le) {
			t.Fatal(err)
		}
		return
	}
	if pm == nil {
		t.Fatal("no image")
	}
	// What the render leaves alive once the garbage is collected stays small:
	// the raster plus the document, not the outline. Total bytes allocated
	// would depend on the platform's allocator and on race instrumentation.
	var live fmtMem
	live.read()
	runtime.KeepAlive(pm)
	if live.heap > 128<<20 {
		t.Errorf("%d MiB live after the render", live.heap>>20)
	}
}

func Example_describe() {
	d, err := Parse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2 1" width="20"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	w, h := d.PixelSize()
	fmt.Println(w, h)
	// Output: 20 10
}

type fmtMem struct{ heap uint64 }

func (m *fmtMem) read() {
	var s runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&s)
	m.heap = s.HeapAlloc
}

// A document that only defines a filter has nothing to measure; it still
// parses, at the default replaced-element size, and can be asked for filters.
func TestParseSizelessFilterOnlyDocument(t *testing.T) {
	d, err := Parse([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><filter id="f"><feFlood flood-color="#00f"/></filter></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	if w, h := d.Size(); w != 300 || h != 150 {
		t.Fatalf("size %gx%g, want 300x150", w, h)
	}
	out, err := d.ApplyFilter("f", solidPixmap(20, 20, [4]uint8{255, 0, 0, 255}))
	if err != nil {
		t.Fatal(err)
	}
	wantPixel(t, out, 10, 10, geoBlue, "flood")
}
